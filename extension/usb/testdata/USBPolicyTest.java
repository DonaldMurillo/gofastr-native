package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.Consumer;
import javax.crypto.spec.SecretKeySpec;

/** Exercises USB policy with controlled USB devices and worker scheduling. */
public final class USBPolicyTest {
    public static void main(String[] args) {
        if (args.length > 0) {
            for (String scenario : args) {
                switch (scenario) {
                    case "policy":
                        runDefaultPolicy();
                        break;
                    case "pauseClosesSessions": testPauseClosesSessionsDuringPermission(); break;
                    case "grantWaitsForResume": testGrantWaitsForResume(); break;
                    case "cancelledWorker": testCancelledWorkerSkipsDevice(); break;
                    default: throw new AssertionError(scenario);
                }
            }
            return;
        }
        runDefaultPolicy();
    }

    private static void runDefaultPolicy() {
        testUnavailable();
        testDiscoveryFiltersSanitizationAndOpaqueIDs();
        testOpenWriteReadCloseLifecycle();
        testPermissionDeniedAndTimeoutSingleSettlement();
        testFourSessionCap();
        testDeviceDetachCleansSessionAndInFlightTransfer();
        testPauseStopDisposeAndLateWorkerCleanup();
        testBase64AndRequestBounds();
        System.out.println("USBPolicyTest: all checks passed");
    }

    private static void check(boolean cond, String message) {
        if (!cond) throw new AssertionError(message);
    }

    private static final class FakeConnection implements USBPolicy.ConnectionHandle {
        final USBPolicy.EndpointInfo endpoints;
        int writeReturn = -1;
        byte[] readReturn = new byte[0];
        boolean failWrite;
        boolean failRead;
        final AtomicInteger closeCalls = new AtomicInteger();

        FakeConnection(int inSize, int outSize) {
            this.endpoints = new USBPolicy.EndpointInfo(inSize, outSize);
        }

        @Override public USBPolicy.EndpointInfo endpoints() { return endpoints; }

        @Override public int bulkWrite(byte[] data, int timeoutMillis) throws Exception {
            if (failWrite) throw new RuntimeException("io error");
            return writeReturn >= 0 ? writeReturn : data.length;
        }

        @Override public byte[] bulkRead(int maxBytes, int timeoutMillis) throws Exception {
            if (failRead) throw new RuntimeException("io error");
            return readReturn;
        }

        @Override public void close() {
            closeCalls.incrementAndGet();
        }
    }

    private static final class FakeTransport implements USBPolicy.Transport {
        boolean available = true;
        final Map<String, USBPolicy.DeviceInfo> devices = new LinkedHashMap<>();
        final Set<String> permissions = new LinkedHashSet<>();
        final Map<String, FakeConnection> nextConnections = new LinkedHashMap<>();
        final List<FakeConnection> openedConnections = new ArrayList<>();
        int permissionRequests;
        int permissionCancels;
        boolean detachMonitoring;
        int detachToggleCount;
        boolean deferBackground;
        boolean deferMain;
        final List<Runnable> pendingBackground = new ArrayList<>();
        final List<Runnable> pendingMain = new ArrayList<>();
        Consumer<Boolean> pendingPermissionCallback;
        Runnable scheduledTimeout;
        long lastTimeoutDelay;

        void attach(String systemKey, int vid, int pid, int cls, int ifaces, boolean permitted, String productName) {
            devices.put(systemKey, new USBPolicy.DeviceInfo(systemKey, vid, pid, cls, ifaces, permitted, productName));
            if (permitted) permissions.add(systemKey);
            else permissions.remove(systemKey);
        }

        void detach(String systemKey) {
            devices.remove(systemKey);
        }

        void runAllBackground() {
            while (!pendingBackground.isEmpty()) {
                Runnable r = pendingBackground.remove(0);
                r.run();
            }
        }

        void runAllMain() {
            while (!pendingMain.isEmpty()) pendingMain.remove(0).run();
        }

        @Override public boolean isAvailable() { return available; }

        @Override public List<USBPolicy.DeviceInfo> listDevices() {
            List<USBPolicy.DeviceInfo> list = new ArrayList<>();
            for (USBPolicy.DeviceInfo dev : devices.values()) {
                list.add(new USBPolicy.DeviceInfo(
                    dev.systemKey, dev.vendorID, dev.productID, dev.deviceClass,
                    dev.interfaceCount, permissions.contains(dev.systemKey), dev.productName
                ));
            }
            return list;
        }

        @Override public boolean hasPermission(String systemKey) {
            return devices.containsKey(systemKey) && permissions.contains(systemKey);
        }

        @Override public void requestPermission(String systemKey, Consumer<Boolean> callback) {
            permissionRequests++;
            pendingPermissionCallback = callback;
        }

        @Override public void cancelPermissionRequest() {
            permissionCancels++;
            pendingPermissionCallback = null;
        }

        @Override public void setDetachMonitoring(boolean active) {
            detachMonitoring = active;
            detachToggleCount++;
        }

        @Override public USBPolicy.ConnectionHandle openConnection(String systemKey, int interfaceIndex,
                                                                  USBPolicy.OpenCancellation cancellation) {
            FakeConnection conn = nextConnections.remove(systemKey);
            if (conn == null) conn = new FakeConnection(64, 64);
            openedConnections.add(conn);
            return conn;
        }

        @Override public void runBackground(Runnable work) {
            if (deferBackground) pendingBackground.add(work);
            else work.run();
        }

        @Override public void runMain(Runnable work) {
            if (deferMain) pendingMain.add(work);
            else work.run();
        }

        @Override public void scheduleTimeout(Runnable work, long delayMillis) {
            scheduledTimeout = work;
            lastTimeoutDelay = delayMillis;
        }

        @Override public void cancelTimeout(Runnable work) {
            if (scheduledTimeout == work) scheduledTimeout = null;
        }
    }

    private static USBPolicy.Outcome performOnce(USBPolicy policy, USBPolicy.Request req) {
        List<USBPolicy.Outcome> outcomes = new ArrayList<>();
        policy.perform(req, outcomes::add);
        check(outcomes.size() == 1, "expected exactly 1 outcome, got " + outcomes.size());
        return outcomes.get(0);
    }

    private static void testUnavailable() {
        FakeTransport transport = new FakeTransport();
        transport.available = false;
        USBPolicy policy = new USBPolicy(transport);
        USBPolicy.Outcome out = performOnce(policy, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(0x0403, 0, 0))
        ));
        check("unsupported".equals(out.status), "expected unsupported, got " + out.status);
        check(transport.permissionRequests == 0, "unavailable must never prompt");
    }

    private static void testDiscoveryFiltersSanitizationAndOpaqueIDs() {
        FakeTransport transport = new FakeTransport();
        // Attach 20 matching devices plus 2 non-matching devices to test 16-device cap & filtering.
        transport.attach("/dev/bus/usb/001/001", 0x0403, 0x6001, 0, 1, false, "  FT232R\n\t\u0000UART  ");
        String longUtf8 = "Serial-" + repeat("é", 80); // 7 + 160 = 167 UTF-8 bytes
        transport.attach("/dev/bus/usb/001/002", 0x10C4, 0xEA60, 2, 2, true, longUtf8);
        transport.attach("/dev/bus/usb/001/003", 0x9999, 0x0001, 8, 1, false, "Mass Storage");
        for (int i = 4; i <= 22; i++) {
            transport.attach("/dev/bus/usb/001/" + String.format("%03d", i), 0x0403, 0x6015, 0, 1, false, "Device " + i);
        }

        byte[] keyBytes1 = new byte[32];
        byte[] keyBytes2 = new byte[32];
        Arrays.fill(keyBytes1, (byte) 0x11);
        Arrays.fill(keyBytes2, (byte) 0x22);
        USBPolicy policy1 = new USBPolicy(transport, new SecretKeySpec(keyBytes1, "HmacSHA256"), new SecureRandom());
        USBPolicy policy2 = new USBPolicy(transport, new SecretKeySpec(keyBytes2, "HmacSHA256"), new SecureRandom());

        USBPolicy.Outcome out = performOnce(policy1, USBPolicy.Request.discover(Arrays.asList(
            new USBPolicy.Filter(0x0403, 0, 0),
            new USBPolicy.Filter(0, 0, 2)
        )));
        check("completed".equals(out.status), "discover failed: " + out.status);
        check(transport.permissionRequests == 0, "discover must never prompt for permission");
        check(!transport.detachMonitoring, "discover alone should not register detach receiver");
        check(out.devices.size() == USBPolicy.MAX_DEVICES, "expected 16 capped devices, got " + out.devices.size());

        USBPolicy.DeviceSummary first = out.devices.get(0);
        check(USBPolicy.DEVICE_ID_PATTERN.matcher(first.id).matches(), "invalid opaque device id: " + first.id);
        check(!first.id.contains("/dev/bus/usb"), "device id leaked system path");
        check("FT232RUART".equals(first.productName), "product name not sanitized: " + first.productName);
        check(!first.hasPermission, "expected hasPermission=false");

        USBPolicy.DeviceSummary second = out.devices.get(1);
        check(second.hasPermission, "expected hasPermission=true");
        check(second.productName.getBytes(StandardCharsets.UTF_8).length <= USBPolicy.MAX_PRODUCT_NAME_BYTES,
            "productName exceeded 128 UTF-8 bytes");
        check(second.productName.startsWith("Serial-"), "unexpected truncated productName: " + second.productName);

        // Deterministic within same process key, distinct across process keys.
        USBPolicy.Outcome outAgain = performOnce(policy1, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(0x0403, 0x6001, 0))
        ));
        check(outAgain.devices.size() == 1 && first.id.equals(outAgain.devices.get(0).id),
            "opaque device id should be stable within a process");

        USBPolicy.Outcome outOtherProcess = performOnce(policy2, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(0x0403, 0x6001, 0))
        ));
        check(outOtherProcess.devices.size() == 1 && !first.id.equals(outOtherProcess.devices.get(0).id),
            "opaque device id should differ across process keys");
    }

    private static void testOpenWriteReadCloseLifecycle() {
        FakeTransport transport = new FakeTransport();
        transport.attach("/dev/bus/usb/002/001", 0x0403, 0x6001, 0, 2, false, "FTDI Cable");
        FakeConnection fakeConn = new FakeConnection(64, 512);
        fakeConn.readReturn = "OK\r\n".getBytes(StandardCharsets.UTF_8);
        transport.nextConnections.put("/dev/bus/usb/002/001", fakeConn);

        USBPolicy policy = new USBPolicy(transport);
        USBPolicy.Outcome disc = performOnce(policy, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(0x0403, 0, 0))
        ));
        String deviceID = disc.devices.get(0).id;

        List<USBPolicy.Outcome> openOutcomes = new ArrayList<>();
        policy.perform(USBPolicy.Request.open(deviceID, 0, 0), openOutcomes::add);
        check(openOutcomes.isEmpty(), "open should wait for permission");
        check(transport.permissionRequests == 1, "expected permission request");
        check(transport.lastTimeoutDelay == USBPolicy.DEFAULT_TIMEOUT_MILLIS, "expected default 2000ms timeout");
        check(transport.detachMonitoring, "detach monitoring should be active while opening");

        // Pause during permission dialog must NOT cancel the open!
        policy.onPause();
        check(openOutcomes.isEmpty(), "onPause during permission dialog must not cancel open");

        // Grant permission.
        transport.permissions.add("/dev/bus/usb/002/001");
        Consumer<Boolean> permCb = transport.pendingPermissionCallback;
        transport.pendingPermissionCallback = null;
        permCb.accept(true);
        check(openOutcomes.isEmpty() && transport.openedConnections.isEmpty(), "grant must wait for resume");
        policy.onResume();

        check(openOutcomes.size() == 1 && "completed".equals(openOutcomes.get(0).status), "open did not complete");
        String sessionID = openOutcomes.get(0).sessionID;
        check(USBPolicy.SESSION_ID_PATTERN.matcher(sessionID).matches(), "invalid session id: " + sessionID);
        check(openOutcomes.get(0).maxPacketSizeIn == 64 && openOutcomes.get(0).maxPacketSizeOut == 512, "wrong packet sizes");
        check(policy.openSessionCount() == 1, "expected 1 open session");

        // Write
        USBPolicy.Outcome writeOut = performOnce(policy, USBPolicy.Request.write(sessionID, "AT\r\n".getBytes(StandardCharsets.UTF_8), 1000));
        check("completed".equals(writeOut.status) && writeOut.bytesTransferred == 4, "write failed");

        // Read
        USBPolicy.Outcome readOut = performOnce(policy, USBPolicy.Request.read(sessionID, 32, 1000));
        check("completed".equals(readOut.status) && "OK\r\n".equals(new String(readOut.data, StandardCharsets.UTF_8)), "read failed");

        // Empty 0-byte read is valid
        fakeConn.readReturn = new byte[0];
        USBPolicy.Outcome emptyRead = performOnce(policy, USBPolicy.Request.read(sessionID, 32, 1000));
        check("completed".equals(emptyRead.status) && emptyRead.data.length == 0, "empty read failed");

        // Close
        USBPolicy.Outcome closeOut = performOnce(policy, USBPolicy.Request.close(sessionID));
        check("completed".equals(closeOut.status) && closeOut.closed, "close failed");
        check(fakeConn.closeCalls.get() == 1, "connection not closed");
        check(policy.openSessionCount() == 0, "session still tracked");
        check(!transport.detachMonitoring, "detach monitoring should turn off when idle");

        // Second close fails cleanly
        USBPolicy.Outcome closeAgain = performOnce(policy, USBPolicy.Request.close(sessionID));
        check("failed".equals(closeAgain.status), "closing already closed session should fail");
    }

    private static void testPermissionDeniedAndTimeoutSingleSettlement() {
        FakeTransport transport = new FakeTransport();
        transport.attach("/dev/bus/usb/002/002", 0x0403, 0x6001, 0, 1, false, "Serial");
        USBPolicy policy = new USBPolicy(transport);
        String deviceID = performOnce(policy, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(0x0403, 0, 0))
        )).devices.get(0).id;

        // Denial
        List<USBPolicy.Outcome> denied = new ArrayList<>();
        policy.perform(USBPolicy.Request.open(deviceID, 0, 1500), denied::add);
        Consumer<Boolean> cb = transport.pendingPermissionCallback;
        cb.accept(false);
        cb.accept(true); // duplicate late callback must be ignored!
        check(denied.size() == 1 && "denied".equals(denied.get(0).status), "expected single denied outcome");
        check(!transport.detachMonitoring, "detach monitoring must disable after denial");

        // Timeout followed by late permission callback
        List<USBPolicy.Outcome> timedOut = new ArrayList<>();
        policy.perform(USBPolicy.Request.open(deviceID, 0, 1200), timedOut::add);
        Consumer<Boolean> lateCb = transport.pendingPermissionCallback;
        Runnable timeout = transport.scheduledTimeout;
        check(timeout != null && transport.lastTimeoutDelay == 1200, "timeout not scheduled");
        timeout.run();
        lateCb.accept(true); // late grant must NOT settle again or open a connection!
        check(timedOut.size() == 1 && "failed".equals(timedOut.get(0).status), "expected single timeout failure");
        check(transport.openedConnections.isEmpty(), "late grant must not open connection");
        check(transport.permissionCancels >= 1, "timeout must cancel permission receiver");
    }

    private static void testFourSessionCap() {
        FakeTransport transport = new FakeTransport();
        for (int i = 1; i <= 5; i++) {
            transport.attach("/dev/bus/usb/003/00" + i, 0x0403, 0x6001, 0, 1, true, "Dev " + i);
        }
        USBPolicy policy = new USBPolicy(transport);
        USBPolicy.Outcome disc = performOnce(policy, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(0x0403, 0, 0))
        ));
        check(disc.devices.size() == 5, "expected 5 devices");

        Set<String> sessionIDs = new LinkedHashSet<>();
        for (int i = 0; i < USBPolicy.MAX_SESSIONS; i++) {
            USBPolicy.Outcome out = performOnce(policy, USBPolicy.Request.open(disc.devices.get(i).id, 0, 1000));
            check("completed".equals(out.status), "session " + i + " failed");
            check(sessionIDs.add(out.sessionID), "duplicate session ID");
        }
        check(policy.openSessionCount() == 4, "expected 4 open sessions");

        // 5th open must fail cleanly
        USBPolicy.Outcome fifth = performOnce(policy, USBPolicy.Request.open(disc.devices.get(4).id, 0, 1000));
        check("failed".equals(fifth.status), "5th session should fail");
        check(policy.openSessionCount() == 4, "session count changed after rejected 5th open");

        // Closing one frees a slot
        String firstSession = sessionIDs.iterator().next();
        check("completed".equals(performOnce(policy, USBPolicy.Request.close(firstSession)).status), "close failed");
        USBPolicy.Outcome reopened = performOnce(policy, USBPolicy.Request.open(disc.devices.get(4).id, 0, 1000));
        check("completed".equals(reopened.status), "open after freeing slot failed");
        check(policy.openSessionCount() == 4, "expected 4 sessions after reopen");
    }

    private static void testDeviceDetachCleansSessionAndInFlightTransfer() {
        FakeTransport transport = new FakeTransport();
        transport.attach("/dev/bus/usb/004/001", 0x0403, 0x6001, 0, 1, true, "Probe");
        FakeConnection fakeConn = new FakeConnection(64, 64);
        fakeConn.readReturn = new byte[]{1, 2, 3};
        transport.nextConnections.put("/dev/bus/usb/004/001", fakeConn);

        USBPolicy policy = new USBPolicy(transport);
        String deviceID = performOnce(policy, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(0x0403, 0, 0))
        )).devices.get(0).id;
        String sessionID = performOnce(policy, USBPolicy.Request.open(deviceID, 0, 1000)).sessionID;

        // Defer background worker so read is in flight when device detaches.
        transport.deferBackground = true;
        List<USBPolicy.Outcome> readOutcomes = new ArrayList<>();
        policy.perform(USBPolicy.Request.read(sessionID, 64, 2000), readOutcomes::add);
        check(readOutcomes.isEmpty(), "read should be in flight");

        // Detach fires!
        transport.detach("/dev/bus/usb/004/001");
        policy.onDeviceDetached("/dev/bus/usb/004/001");
        check(readOutcomes.size() == 1 && "failed".equals(readOutcomes.get(0).status), "in-flight read should fail on detach");
        check(fakeConn.closeCalls.get() == 1, "detach must close connection");
        check(policy.openSessionCount() == 0, "detach must remove session");
        check(!transport.detachMonitoring, "detach monitoring should turn off when no sessions remain");

        // Worker later finishes -> must NOT settle twice!
        transport.runAllBackground();
        check(readOutcomes.size() == 1, "worker completion after detach caused double settlement");

        // Subsequent write on detached session fails cleanly.
        transport.deferBackground = false;
        USBPolicy.Outcome afterDetach = performOnce(policy, USBPolicy.Request.write(sessionID, new byte[]{1}, 1000));
        check("failed".equals(afterDetach.status), "write after detach must fail");
    }

    private static void testPauseStopDisposeAndLateWorkerCleanup() {
        FakeTransport transport = new FakeTransport();
        transport.attach("/dev/bus/usb/005/001", 0x0403, 0x6001, 0, 1, true, "Adapter");
        FakeConnection conn1 = new FakeConnection(64, 64);
        transport.nextConnections.put("/dev/bus/usb/005/001", conn1);

        USBPolicy policy = new USBPolicy(transport);
        String deviceID = performOnce(policy, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(0x0403, 0, 0))
        )).devices.get(0).id;
        performOnce(policy, USBPolicy.Request.open(deviceID, 0, 1000));
        check(policy.openSessionCount() == 1, "expected open session");

        // onPause without permission dialog closes all sessions and disables detach monitoring.
        policy.onPause();
        check(policy.openSessionCount() == 0, "onPause must close open sessions");
        check(conn1.closeCalls.get() == 1, "onPause must close connection handle");
        check(!transport.detachMonitoring, "onPause must disable detach monitoring");
        policy.onResume();

        // Let the worker open a handle, then stop before the result is delivered.
        FakeConnection conn2 = new FakeConnection(64, 64);
        transport.nextConnections.put("/dev/bus/usb/005/001", conn2);
        transport.deferMain = true;
        List<USBPolicy.Outcome> openOutcomes = new ArrayList<>();
        policy.perform(USBPolicy.Request.open(deviceID, 0, 1000), openOutcomes::add);
        check(transport.openedConnections.contains(conn2) && openOutcomes.isEmpty(), "expected an undelivered handle");
        policy.onStop();
        check(openOutcomes.size() == 1 && "cancelled".equals(openOutcomes.get(0).status), "onStop must cancel in-flight open");

        // A late result must close the handle and leave the open settled.
        transport.runAllMain();
        check(conn2.closeCalls.get() == 1, "late openConnection handle leaked instead of closing");
        check(openOutcomes.size() == 1, "late openConnection double-settled");
        check(policy.openSessionCount() == 0, "late openConnection must not add session");

        // Dispose cancels pending permission and rejects future requests.
        transport.deferMain = false;
        policy.onResume();
        transport.permissions.remove("/dev/bus/usb/005/001");
        List<USBPolicy.Outcome> permOpen = new ArrayList<>();
        policy.perform(USBPolicy.Request.open(deviceID, 0, 1000), permOpen::add);
        policy.dispose();
        check(permOpen.size() == 1 && "cancelled".equals(permOpen.get(0).status), "dispose must cancel pending permission");
        USBPolicy.Outcome afterDispose = performOnce(policy, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(0x0403, 0, 0))
        ));
        check("cancelled".equals(afterDispose.status), "request after dispose must settle cancelled");
    }

    private static void testBase64AndRequestBounds() {
        // Round-trip base64 across lengths 0, 1, 2, 3, 4096.
        for (int len : new int[]{0, 1, 2, 3, 17, USBPolicy.MAX_TRANSFER_BYTES}) {
            byte[] data = new byte[len];
            for (int i = 0; i < len; i++) data[i] = (byte) (i * 31 + 7);
            String encoded = USBPolicy.encodeBase64(data);
            byte[] decoded = USBPolicy.decodeBase64(encoded, USBPolicy.MAX_TRANSFER_BYTES);
            check(Arrays.equals(data, decoded), "base64 roundtrip failed for len " + len);
        }
        // Invalid base64 must throw.
        for (String bad : new String[]{"abc", "ab=c", "ab==", "@@@@", USBPolicy.encodeBase64(new byte[USBPolicy.MAX_TRANSFER_BYTES + 1])}) {
            boolean threw = false;
            try {
                USBPolicy.decodeBase64(bad, USBPolicy.MAX_TRANSFER_BYTES);
            } catch (IllegalArgumentException expected) {
                threw = true;
            }
            check(threw, "accepted invalid base64: " + bad);
        }

        // Invalid Filter / Request bounds must throw.
        expectThrows(() -> new USBPolicy.Filter(0, 0, 0));
        expectThrows(() -> new USBPolicy.Filter(0x10000, 0, 0));
        expectThrows(() -> new USBPolicy.Filter(0, 0, 0x100));
        expectThrows(() -> USBPolicy.Request.discover(Collections.emptyList()));
        expectThrows(() -> USBPolicy.Request.discover(Arrays.asList(
            new USBPolicy.Filter(1, 0, 0), new USBPolicy.Filter(1, 0, 0)
        )));
        expectThrows(() -> USBPolicy.Request.open("/dev/bus/usb/001/001", 0, 1000));
        expectThrows(() -> USBPolicy.Request.open("usb-0123456789abcdef0123456789abcdef", -1, 1000));
        expectThrows(() -> USBPolicy.Request.open("usb-0123456789abcdef0123456789abcdef", 0, 5001));
        expectThrows(() -> USBPolicy.Request.write("usbs-0123456789abcdef0123456789abcdef", new byte[0], 1000));
        expectThrows(() -> USBPolicy.Request.write("usbs-0123456789abcdef0123456789abcdef", new byte[4097], 1000));
        expectThrows(() -> USBPolicy.Request.write("usbs-0123456789abcdef0123456789abcdef", new byte[1], 0));
        expectThrows(() -> USBPolicy.Request.read("usbs-0123456789abcdef0123456789abcdef", 0, 1000));
        expectThrows(() -> USBPolicy.Request.read("usbs-0123456789abcdef0123456789abcdef", 4097, 1000));
        expectThrows(() -> USBPolicy.Request.read("usbs-0123456789abcdef0123456789abcdef", 16, 5001));
        expectThrows(() -> USBPolicy.Request.close("usb-0123456789abcdef0123456789abcdef"));
    }

    private static void testPauseClosesSessionsDuringPermission() {
        FakeTransport transport = new FakeTransport();
        transport.attach("ready", 1, 1, 0, 1, true, "Ready");
        transport.attach("waiting", 1, 2, 0, 1, false, "Waiting");
        USBPolicy policy = new USBPolicy(transport);
        List<USBPolicy.DeviceSummary> devices = performOnce(policy, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(1, 0, 0))
        )).devices;
        String session = performOnce(policy, USBPolicy.Request.open(devices.get(0).id, 0, 1000)).sessionID;
        transport.deferBackground = true;
        List<USBPolicy.Outcome> read = new ArrayList<>();
        policy.perform(USBPolicy.Request.read(session, 1, 1000), read::add);
        List<USBPolicy.Outcome> open = new ArrayList<>();
        policy.perform(USBPolicy.Request.open(devices.get(1).id, 0, 1000), open::add);
        policy.onPause();
        check(policy.openSessionCount() == 0 && transport.openedConnections.get(0).closeCalls.get() == 1,
            "pause kept an established session open during a permission prompt");
        check(read.size() == 1 && "cancelled".equals(read.get(0).status), "pause did not settle the transfer");
        check(open.isEmpty() && transport.pendingPermissionCallback != null && transport.detachMonitoring,
            "pause cancelled the pending permission request");
        transport.runAllBackground();
        check(read.size() == 1, "worker resettled a cancelled transfer");
    }

    private static void testGrantWaitsForResume() {
        FakeTransport transport = new FakeTransport();
        transport.attach("waiting", 1, 1, 0, 1, false, "Waiting");
        USBPolicy policy = new USBPolicy(transport);
        String id = performOnce(policy, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(1, 0, 0))
        )).devices.get(0).id;
        List<USBPolicy.Outcome> open = new ArrayList<>();
        policy.perform(USBPolicy.Request.open(id, 0, 1000), open::add);
        policy.onPause();
        transport.permissions.add("waiting");
        transport.pendingPermissionCallback.accept(true);
        check(open.isEmpty() && transport.openedConnections.isEmpty(), "grant opened the device while paused");
        policy.onStop();
        check(open.size() == 1 && "cancelled".equals(open.get(0).status), "stop did not settle the deferred open");
        check(transport.openedConnections.isEmpty(), "stopped policy opened the device");
    }

    private static void testCancelledWorkerSkipsDevice() {
        FakeTransport transport = new FakeTransport();
        transport.attach("ready", 1, 1, 0, 1, true, "Ready");
        USBPolicy policy = new USBPolicy(transport);
        String id = performOnce(policy, USBPolicy.Request.discover(
            Collections.singletonList(new USBPolicy.Filter(1, 0, 0))
        )).devices.get(0).id;
        transport.deferBackground = true;
        List<USBPolicy.Outcome> open = new ArrayList<>();
        policy.perform(USBPolicy.Request.open(id, 0, 1000), open::add);
        policy.onPause();
        transport.runAllBackground();
        check(transport.openedConnections.isEmpty(), "cancelled worker touched the USB device");
        check(open.size() == 1 && "cancelled".equals(open.get(0).status), "open did not settle once on pause");
    }

    private static void expectThrows(Runnable r) {
        boolean threw = false;
        try {
            r.run();
        } catch (IllegalArgumentException expected) {
            threw = true;
        }
        check(threw, "expected IllegalArgumentException");
    }

    private static String repeat(String s, int count) {
        StringBuilder sb = new StringBuilder(s.length() * count);
        for (int i = 0; i < count; i++) sb.append(s);
        return sb.toString();
    }
}
