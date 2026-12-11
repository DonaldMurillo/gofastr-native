package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.content.Context;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.Uri;
import android.view.View;
import android.widget.TextView;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.Consumer;

/**
 * Executable JVM fixture exercising unmodified GofastrTransfers.java and
 * TransferPolicy.java against minimal Android SDK stubs (no Android SDK
 * required in CI).
 */
public final class GofastrTransfersAdapterTest {
    private static File testBaseDir;

    public static void main(String[] args) throws Exception {
        if (args.length > 0 && args[0] != null && !args[0].isEmpty()) {
            testBaseDir = new File(args[0]);
            if (!testBaseDir.exists() && !testBaseDir.mkdirs()) {
                throw new IOException("Could not create test base dir");
            }
        } else {
            testBaseDir = Files.createTempDirectory("xfer-adapter-test-").toFile();
        }

        try {
            testCapabilitiesAndSupportedOperations();
            testNullRequestNullActivityAndSingleSettlement();
            testRejectEnqueueFieldsAndOperationValidation();
            testIsNetworkAllowedStates();
            testProcessWideSharedPolicyAcrossFactoriesAndNonCanonicalAlias();
            testRedirectsAndAllCallerHeaderStrippingThroughAdapter();
            testLifecycleNonFinishingRecreationAndFinishingTeardown();
            System.out.println("PASS: GofastrTransfersAdapterTest (all 7 scenarios)");
        } finally {
            GofastrTransfers.shutdownAllPoliciesForTest();
        }
    }

    private static File tempDir(String prefix) throws IOException {
        return Files.createTempDirectory(testBaseDir.toPath(), prefix).toFile();
    }

    private static void assertTrue(boolean cond, String msg) {
        if (!cond) throw new AssertionError(msg);
    }

    private static void assertEquals(Object expected, Object actual, String msg) {
        if (expected == null ? actual != null : !expected.equals(actual)) {
            throw new AssertionError(msg + ": expected=" + expected + " actual=" + actual);
        }
    }

    private static final class StubHost implements ExtensionHost {
        final Activity act;
        final AtomicInteger postCount = new AtomicInteger(0);

        StubHost(Activity act) {
            this.act = act;
        }

        @Override public Activity activity() { return act; }
        @Override public void execute(Runnable work) { work.run(); }
        @Override public void post(Runnable work) {
            postCount.incrementAndGet();
            work.run();
        }
        @Override public void postDelayed(Runnable work, long delayMillis) { work.run(); }
        @Override public void removeCallbacks(Runnable work) {}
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
    }

    private static JSONObject performSync(GofastrTransfers adapter, StubHost host, JSONObject req) throws Exception {
        AtomicInteger deliveries = new AtomicInteger(0);
        AtomicReference<JSONObject> out = new AtomicReference<>();
        adapter.perform(host, req, res -> {
            deliveries.incrementAndGet();
            out.set(res);
        });
        assertEquals(1, deliveries.get(), "perform must settle exactly once");
        return out.get();
    }

    private static void waitForState(GofastrTransfers adapter, StubHost host, String id, String wantState) throws Exception {
        long deadline = System.currentTimeMillis() + 5000L;
        while (System.currentTimeMillis() < deadline) {
            JSONObject resp = performSync(adapter, host, new JSONObject().put("operation", "status").put("transferId", id));
            if ("completed".equals(resp.optString("status", ""))) {
                JSONObject tr = resp.optJSONObject("result").optJSONObject("transfer");
                if (wantState.equals(tr.optString("state", ""))) {
                    return;
                }
            }
            Thread.sleep(15);
        }
        JSONObject last = performSync(adapter, host, new JSONObject().put("operation", "status").put("transferId", id));
        throw new AssertionError("Timed out waiting for state=" + wantState + "; last=" + last);
    }

    private static void testCapabilitiesAndSupportedOperations() {
        GofastrTransfers adapter = new GofastrTransfers();
        StubHost host = new StubHost(null);
        assertEquals(Collections.singletonMap(GofastrTransfers.NAME, "available"), adapter.capabilities(host), "capabilities");
        assertEquals(
            Arrays.asList("enqueue", "status", "pause", "resume", "cancel", "cleanup"),
            adapter.supportedOperations(host).get(GofastrTransfers.NAME),
            "supportedOperations"
        );
    }

    private static void testNullRequestNullActivityAndSingleSettlement() throws Exception {
        GofastrTransfers adapter = new GofastrTransfers();

        // Null request -> failed once on host.post.
        StubHost hostWithNullAct = new StubHost(null);
        JSONObject nullReqRes = performSync(adapter, hostWithNullAct, null);
        assertEquals("failed", nullReqRes.optString("status", ""), "null request fails");
        assertEquals(1, hostWithNullAct.postCount.get(), "posted once for null request");

        // Null activity -> failed once on host.post.
        StubHost host2 = new StubHost(null);
        JSONObject nullActRes = performSync(adapter, host2, new JSONObject().put("operation", "status"));
        assertEquals("failed", nullActRes.optString("status", ""), "null activity fails");
        assertEquals(1, host2.postCount.get(), "posted once for null activity");
    }

    private static void testRejectEnqueueFieldsAndOperationValidation() throws Exception {
        File dir = tempDir("adapter-reject-");
        Application app = new Application();
        ConnectivityManager cm = new ConnectivityManager(new Network(), new NetworkCapabilities(true, true));
        Activity act = new Activity(app, dir, cm);
        StubHost host = new StubHost(act);

        TransferPolicy.ChunkTransport noop = new TransferPolicy.ChunkTransport() {
            @Override public TransferPolicy.DownloadResponse openDownload(String u, Map<String, String> h, long r, String i, String key) {
                return new TransferPolicy.DownloadResponse(200, 4, null, "\"v1\"", null, null, u, new ByteArrayInputStream(new byte[4]), null);
            }
            @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) {
                return new TransferPolicy.UploadResponse(200, t);
            }
        };
        GofastrTransfers adapter = new GofastrTransfers(noop);

        try {
            String validId = "xfer-0123456789abcdef0123456789abcdef";

            // Unsupported operation
            JSONObject unsup = performSync(adapter, host, new JSONObject().put("operation", "delete"));
            assertEquals("failed", unsup.optString("status", ""), "unsupported op fails");

            // enqueue with transferId rejected
            JSONObject enqWithId = performSync(adapter, host, new JSONObject()
                .put("operation", "enqueue")
                .put("transferId", validId)
                .put("direction", "download")
                .put("url", "https://files.example.com/a.bin")
                .put("localPath", "a.bin")
                .put("maxBytes", 1024L));
            assertEquals("failed", enqWithId.optString("status", ""), "enqueue with transferId fails");

            // enqueue with non-string header value rejected
            JSONObject badHeaderVal = performSync(adapter, host, new JSONObject()
                .put("operation", "enqueue")
                .put("direction", "download")
                .put("url", "https://files.example.com/a.bin")
                .put("localPath", "a.bin")
                .put("maxBytes", 1024L)
                .put("headers", new JSONObject().put("X-Num", 123)));
            assertEquals("failed", badHeaderVal.optString("status", ""), "non-string header value fails");

            // cleanup with transferId rejected
            JSONObject cleanWithId = performSync(adapter, host, new JSONObject()
                .put("operation", "cleanup")
                .put("transferId", validId));
            assertEquals("failed", cleanWithId.optString("status", ""), "cleanup with transferId fails");

            // Every enqueue field rejected on non-enqueue ops (status, pause, resume, cancel, cleanup).
            List<JSONObject> badOps = Arrays.asList(
                new JSONObject().put("operation", "status").put("direction", "download"),
                new JSONObject().put("operation", "status").put("url", "https://files.example.com/a"),
                new JSONObject().put("operation", "pause").put("transferId", validId).put("localPath", "a.bin"),
                new JSONObject().put("operation", "resume").put("transferId", validId).put("maxBytes", 1024L),
                new JSONObject().put("operation", "cancel").put("transferId", validId).put("expectedSha256", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"),
                new JSONObject().put("operation", "cleanup").put("headers", new JSONObject().put("X-A", "1")),
                new JSONObject().put("operation", "cleanup").put("allowMetered", true)
            );
            for (int i = 0; i < badOps.size(); i++) {
                JSONObject res = performSync(adapter, host, badOps.get(i));
                assertEquals("failed", res.optString("status", ""), "rejectEnqueueFields case #" + i + " must fail");
            }
        } finally {
            GofastrTransfers.shutdownAllPoliciesForTest();
        }
    }

    private static void testIsNetworkAllowedStates() throws Exception {
        File dir = tempDir("adapter-net-");
        Application app = new Application();

        // 1. Null ConnectivityManager -> false
        Context noCm = new Activity(app, dir, null);
        assertTrue(!GofastrTransfers.isNetworkAllowed(noCm, false), "null CM blocks unmetered");
        assertTrue(!GofastrTransfers.isNetworkAllowed(noCm, true), "null CM blocks metered");

        // 2. Null active Network (offline) -> false
        Context offline = new Activity(app, dir, new ConnectivityManager(null, null));
        assertTrue(!GofastrTransfers.isNetworkAllowed(offline, false), "offline blocks unmetered");
        assertTrue(!GofastrTransfers.isNetworkAllowed(offline, true), "offline blocks metered");

        // 3. Null NetworkCapabilities -> false
        Context noCaps = new Activity(app, dir, new ConnectivityManager(new Network(), null));
        assertTrue(!GofastrTransfers.isNetworkAllowed(noCaps, true), "null caps blocks");

        // 4. Missing NET_CAPABILITY_INTERNET -> false
        Context noInternet = new Activity(app, dir, new ConnectivityManager(new Network(), new NetworkCapabilities(false, true)));
        assertTrue(!GofastrTransfers.isNetworkAllowed(noInternet, true), "no internet blocks");

        // 5. Metered (INTERNET=true, NOT_METERED=false): allowMetered=false blocked, allowMetered=true allowed
        Context metered = new Activity(app, dir, new ConnectivityManager(new Network(), new NetworkCapabilities(true, false)));
        assertTrue(!GofastrTransfers.isNetworkAllowed(metered, false), "metered blocks allowMetered=false");
        assertTrue(GofastrTransfers.isNetworkAllowed(metered, true), "metered allows allowMetered=true");

        // 6. Unmetered (INTERNET=true, NOT_METERED=true): both allowed
        Context unmetered = new Activity(app, dir, new ConnectivityManager(new Network(), new NetworkCapabilities(true, true)));
        assertTrue(GofastrTransfers.isNetworkAllowed(unmetered, false), "unmetered allows allowMetered=false");
        assertTrue(GofastrTransfers.isNetworkAllowed(unmetered, true), "unmetered allows allowMetered=true");
    }

    private static void testProcessWideSharedPolicyAcrossFactoriesAndNonCanonicalAlias() throws Exception {
        // Blocking 3 reproduction & verification:
        // Two GofastrTransfers instances on the same root (including a non-canonical path alias
        // root/sub/..) MUST share ONE TransferPolicy, and enqueuing one.bin (A), two.bin (B),
        // three.bin (A) preserves all three in checkpoints.dat!
        File dir = tempDir("adapter-shared-");
        File sub = new File(dir, "sub");
        assertTrue(sub.mkdirs(), "create sub");
        File aliasDir = new File(dir, "sub" + File.separator + "..");

        Application app = new Application();
        ConnectivityManager cm = new ConnectivityManager(new Network(), new NetworkCapabilities(true, true));
        Activity actA = new Activity(app, dir, cm);
        Activity actB = new Activity(app, aliasDir, cm);
        StubHost hostA = new StubHost(actA);
        StubHost hostB = new StubHost(actB);

        TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
            @Override
            public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                byte[] b = url.getBytes(StandardCharsets.UTF_8);
                return new TransferPolicy.DownloadResponse(200, b.length, null, "\"v1\"", null, null, url, new ByteArrayInputStream(b), null);
            }
            @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) {
                throw new AssertionError();
            }
        };

        GofastrTransfers factoryA = new GofastrTransfers(transport);
        GofastrTransfers factoryB = new GofastrTransfers(transport);

        try {
            TransferPolicy policyA = factoryA.ensurePolicy(actA);
            TransferPolicy policyB = factoryB.ensurePolicy(actB);
            assertTrue(policyA == policyB, "two factories on canonical & non-canonical root aliases MUST share exact same TransferPolicy");

            JSONObject r1 = performSync(factoryA, hostA, new JSONObject()
                .put("operation", "enqueue").put("direction", "download")
                .put("url", "https://files.example.com/one.bin").put("localPath", "one.bin").put("maxBytes", 4096L));
            assertEquals("completed", r1.optString("status", ""), "enqueue one.bin");
            String id1 = r1.optJSONObject("result").optJSONObject("transfer").optString("id", "");

            JSONObject r2 = performSync(factoryB, hostB, new JSONObject()
                .put("operation", "enqueue").put("direction", "download")
                .put("url", "https://files.example.com/two.bin").put("localPath", "two.bin").put("maxBytes", 4096L));
            assertEquals("completed", r2.optString("status", ""), "enqueue two.bin");
            String id2 = r2.optJSONObject("result").optJSONObject("transfer").optString("id", "");

            JSONObject r3 = performSync(factoryA, hostA, new JSONObject()
                .put("operation", "enqueue").put("direction", "download")
                .put("url", "https://files.example.com/three.bin").put("localPath", "three.bin").put("maxBytes", 4096L));
            assertEquals("completed", r3.optString("status", ""), "enqueue three.bin");
            String id3 = r3.optJSONObject("result").optJSONObject("transfer").optString("id", "");

            waitForState(factoryA, hostA, id1, "completed");
            waitForState(factoryB, hostB, id2, "completed");
            waitForState(factoryA, hostA, id3, "completed");

            JSONObject listResp = performSync(factoryB, hostB, new JSONObject().put("operation", "status"));
            JSONArray transfers = listResp.optJSONObject("result").optJSONArray("transfers");
            assertEquals(3, transfers.length(), "all three transfers present in shared policy");

            // Reload checkpoints.dat from scratch and verify all three entries survived!
            File checkpointFile = new File(new File(dir, "gofastr-transfers"), "checkpoints.dat");
            String content = new String(Files.readAllBytes(checkpointFile.toPath()), StandardCharsets.UTF_8);
            assertTrue(content.contains("one.bin"), "checkpoints.dat preserves one.bin");
            assertTrue(content.contains("two.bin"), "checkpoints.dat preserves two.bin");
            assertTrue(content.contains("three.bin"), "checkpoints.dat preserves three.bin");
        } finally {
            GofastrTransfers.shutdownAllPoliciesForTest();
        }
    }

    private static void testRedirectsAndAllCallerHeaderStrippingThroughAdapter() throws Exception {
        File dir = tempDir("adapter-redirect-");
        Application app = new Application();
        ConnectivityManager cm = new ConnectivityManager(new Network(), new NetworkCapabilities(true, true));
        Activity act = new Activity(app, dir, cm);
        StubHost host = new StubHost(act);

        List<Map<String, String>> observedHeaders = Collections.synchronizedList(new ArrayList<>());
        byte[] payload = "redirected-body".getBytes(StandardCharsets.UTF_8);
        String expectedSha = TransferPolicy.sha256Bytes(payload);

        TransferPolicy.HttpChunkTransport http = new TransferPolicy.HttpChunkTransport(url -> new HttpURLConnection(url) {
            final Map<String, String> sent = new LinkedHashMap<>();
            @Override public void connect() {}
            @Override public void disconnect() {}
            @Override public boolean usingProxy() { return false; }
            @Override public void setRequestProperty(String k, String v) { sent.put(k, v); }
            @Override public int getResponseCode() {
                observedHeaders.add(new LinkedHashMap<>(sent));
                if ("api.example.com".equals(url.getHost())) {
                    return 302;
                }
                return 200;
            }
            @Override public String getHeaderField(String name) {
                if ("api.example.com".equals(url.getHost()) && "Location".equalsIgnoreCase(name)) {
                    return "https://cdn.other.example/object.bin";
                }
                if ("ETag".equalsIgnoreCase(name)) {
                    return "\"cdn-obj\"";
                }
                return null;
            }
            @Override public long getContentLengthLong() { return payload.length; }
            @Override public InputStream getInputStream() { return new ByteArrayInputStream(payload); }
            @Override public InputStream getErrorStream() { return new ByteArrayInputStream(new byte[0]); }
            @Override public OutputStream getOutputStream() { return new ByteArrayOutputStream(); }
        });

        GofastrTransfers adapter = new GofastrTransfers(http);
        try {
            JSONObject headers = new JSONObject()
                .put("Authorization", "Bearer secret-auth")
                .put("X-Api-Key", "secret-api-key")
                .put("X-Custom-Token", "secret-custom");
            JSONObject enq = performSync(adapter, host, new JSONObject()
                .put("operation", "enqueue")
                .put("direction", "download")
                .put("url", "https://api.example.com/start")
                .put("localPath", "redir.bin")
                .put("maxBytes", 4096L)
                .put("expectedSha256", expectedSha)
                .put("headers", headers));
            assertEquals("completed", enq.optString("status", ""), "enqueue succeeded");
            String id = enq.optJSONObject("result").optJSONObject("transfer").optString("id", "");
            waitForState(adapter, host, id, "completed");

            assertEquals(2, observedHeaders.size(), "followed 1 redirect (2 HTTP requests)");
            assertEquals("Bearer secret-auth", observedHeaders.get(0).get("Authorization"), "hop 1 had Authorization");
            assertEquals("secret-api-key", observedHeaders.get(0).get("X-Api-Key"), "hop 1 had X-Api-Key");
            assertEquals("secret-custom", observedHeaders.get(0).get("X-Custom-Token"), "hop 1 had X-Custom-Token");

            assertTrue(!observedHeaders.get(1).containsKey("Authorization"), "cross-origin stripped Authorization");
            assertTrue(!observedHeaders.get(1).containsKey("X-Api-Key"), "cross-origin stripped X-Api-Key");
            assertTrue(!observedHeaders.get(1).containsKey("X-Custom-Token"), "cross-origin stripped X-Custom-Token");
        } finally {
            GofastrTransfers.shutdownAllPoliciesForTest();
        }
    }

    private static void testLifecycleNonFinishingRecreationAndFinishingTeardown() throws Exception {
        File dir = tempDir("adapter-lifecycle-");
        CountDownLatch unregistering = new CountDownLatch(1);
        CountDownLatch allowUnregister = new CountDownLatch(1);
        Application app = new Application() {
            @Override public void unregisterActivityLifecycleCallbacks(ActivityLifecycleCallbacks hook) {
                unregistering.countDown();
                awaitRelease(allowUnregister);
                super.unregisterActivityLifecycleCallbacks(hook);
            }
        };
        ConnectivityManager cm = new ConnectivityManager(new Network(), new NetworkCapabilities(true, true));
        Activity act1 = new Activity(app, dir, cm);
        Activity act2 = new Activity(app, dir, cm);
        StubHost host1 = new StubHost(act1);
        CountDownLatch started = new CountDownLatch(1);
        CountDownLatch connectionClosed = new CountDownLatch(1);
        CountDownLatch release = new CountDownLatch(1);
        AtomicBoolean blockFirst = new AtomicBoolean(true);

        TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
            @Override
            public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                if (blockFirst.compareAndSet(true, false)) {
                    InputStream slow = new InputStream() {
                        boolean first = true;
                        @Override public int read() { return -1; }
                        @Override public int read(byte[] b, int off, int len) throws IOException {
                            if (first) {
                                first = false;
                                Arrays.fill(b, off, off + Math.min(len, 256), (byte) 1);
                                return Math.min(len, 256);
                            }
                            started.countDown();
                            awaitRelease(release);
                            throw new IOException("paused on teardown");
                        }
                    };
                    return new TransferPolicy.DownloadResponse(200, 4096L, null, "\"v1\"", null, null, url, slow, connectionClosed::countDown);
                }
                byte[] tail = new byte[4096 - 256];
                return new TransferPolicy.DownloadResponse(206, tail.length, "bytes 256-4095/4096", "\"v1\"", null, null, url, new ByteArrayInputStream(tail), null);
            }
            @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) {
                throw new AssertionError();
            }
        };

        GofastrTransfers factory1 = new GofastrTransfers(transport);
        GofastrTransfers factory2 = new GofastrTransfers(transport);
        ExecutorService replacementWorker = Executors.newSingleThreadExecutor();

        try {
            JSONObject enq = performSync(factory1, host1, new JSONObject()
                .put("operation", "enqueue").put("direction", "download")
                .put("url", "https://files.example.com/life.bin").put("localPath", "life.bin").put("maxBytes", 8192L));
            String id = enq.optJSONObject("result").optJSONObject("transfer").optString("id", "");
            assertTrue(started.await(5, TimeUnit.SECONDS), "in-flight download started");
            assertEquals(1, app.registeredCallbackCount(), "one lifecycle callback registered");

            TransferPolicy policyBeforeConfigChange = factory1.ensurePolicy(act1);

            // 1. Non-finishing destroy (config change): MUST NOT tear down shared policy!
            act1.setFinishing(false);
            app.dispatchActivityDestroyed(act1);
            assertTrue(!policyBeforeConfigChange.isDisposed(), "non-finishing destroy must NOT dispose shared policy");
            assertEquals(1, app.registeredCallbackCount(), "callback remains registered across config change");

            // Recreated activity attaches to the exact same live policy.
            TransferPolicy policyAfterConfigChange = factory2.ensurePolicy(act2);
            assertTrue(policyBeforeConfigChange == policyAfterConfigChange, "recreated activity reuses same live TransferPolicy");

            // 2. Finishing destroy of last active activity: MUST tear down policy, unregister callback, preserve .part!
            policyAfterConfigChange.awaitWorkerTimeoutMs = 30L;
            act2.setFinishing(true);
            Thread finishing = new Thread(() -> app.dispatchActivityDestroyed(act2));
            finishing.setDaemon(true);
            finishing.start();
            assertTrue(unregistering.await(5, TimeUnit.SECONDS), "teardown started while old worker is active");

            // 3. An activity arriving during teardown must wait for cleanup on this root.
            Activity act3 = new Activity(app, dir, cm);
            StubHost host3 = new StubHost(act3);
            GofastrTransfers factory3 = new GofastrTransfers(transport);
            CountDownLatch replacing = new CountDownLatch(1);
            Future<TransferPolicy> replacement = replacementWorker.submit(() -> {
                replacing.countDown();
                return factory3.ensurePolicy(act3);
            });
            assertTrue(replacing.await(5, TimeUnit.SECONDS), "replacement requested");
            assertWaiting(replacement, "replacement overlapped finishing teardown");
            allowUnregister.countDown();
            assertTrue(connectionClosed.await(5, TimeUnit.SECONDS), "shutdown closed the old connection");
            assertWaiting(replacement, "replacement started before the old worker exited");
            release.countDown();
            TransferPolicy reloadedPolicy = replacement.get(5, TimeUnit.SECONDS);
            assertTrue(reloadedPolicy != policyAfterConfigChange, "replacement created a fresh policy");
            assertTrue(policyAfterConfigChange.isDisposed(), "finishing last activity disposes policy");
            assertEquals(1, app.registeredCallbackCount(), "only replacement lifecycle callback remains");

            JSONObject reloaded = performSync(factory3, host3, new JSONObject().put("operation", "status").put("transferId", id));
            assertEquals("completed", reloaded.optString("status", ""), "reloaded status ok");
            JSONObject tr = reloaded.optJSONObject("result").optJSONObject("transfer");
            assertEquals("paused", tr.optString("state", ""), "reloaded state is paused");
            assertEquals(256L, tr.optLong("bytesTransferred", -1L), "reloaded offset preserved");

            JSONObject resumed = performSync(factory3, host3, new JSONObject().put("operation", "resume").put("transferId", id));
            assertEquals("completed", resumed.optString("status", ""), "resume call ok");
            waitForState(factory3, host3, id, "completed");
        } finally {
            allowUnregister.countDown();
            release.countDown();
            replacementWorker.shutdownNow();
            GofastrTransfers.shutdownAllPoliciesForTest();
        }
    }

    private static void assertWaiting(Future<?> replacement, String message) throws Exception {
        try {
            replacement.get(200, TimeUnit.MILLISECONDS);
            throw new AssertionError(message);
        } catch (TimeoutException expected) {
            // The old policy still owns the root.
        }
    }

    private static void awaitRelease(CountDownLatch latch) {
        boolean interrupted = false;
        try {
            while (true) {
                try {
                    assertTrue(latch.await(10, TimeUnit.SECONDS), "test did not release teardown gate");
                    return;
                } catch (InterruptedException e) {
                    interrupted = true;
                }
            }
        } finally {
            if (interrupted) {
                Thread.currentThread().interrupt();
            }
        }
    }
}
