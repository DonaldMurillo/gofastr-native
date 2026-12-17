package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import java.io.File;
import java.util.ArrayDeque;
import java.util.List;
import java.util.Map;
import java.util.Queue;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executor;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * JVM fixture compiling and executing unmodified GofastrOfflineMaps.java and
 * OfflineMapsPolicy.java against minimal Android stubs.
 */
public final class GofastrOfflineMapsAdapterTest {
    private static final String VALID_URL = "https://tiles.example.com/v1/{z}/{x}/{y}.png";
    private static final byte[] PNG_TILE = new byte[] {
            (byte) 0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
            0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52
    };

    public static void main(String[] args) throws Exception {
        if (args.length < 1) {
            throw new IllegalArgumentException("Expected temp root directory argument");
        }
        if ("--clear-symlinks".equals(args[0])) {
            testClearSymlinks(new File(args[1]));
            return;
        }
        File base = new File(args[0]);
        testStaleLifecycleCallbacks(new File(base, "stale-lifecycle"));
        testCapabilitiesAndInvalidRequests(new File(base, "caps"));
        testBoundsKeyValidation(new File(base, "bounds"));
        testExecutorExceptionUsesFixedMessage(new File(base, "executor"));
        testTileWriteFailureHidesStoragePath(new File(base, "write-failure"));
        testAndroidNetworkPolicyMeteredAndOffline(new File(base, "network"));
        testSingleSettleSink(new File(base, "sink"));
        testLifecyclePauseStopDestroyFiltering(new File(base, "lifecycle"));
        testProcessWidePolicySharing(new File(base, "shared-policy"));
        testResumedActivityGate(new File(base, "resumed-gate"));
        testAdmittedActionGate(new File(base, "admitted-gate"));
        System.out.println("GofastrOfflineMapsAdapterTest PASS");
    }

    private static void testClearSymlinks(File filesDir) throws Exception {
        TestEnv env = new TestEnv(filesDir, true, false);
        GofastrOfflineMaps adapter = new GofastrOfflineMaps((url, max, cancelled) -> PNG_TILE);
        JSONObject clearRequest = new JSONObject().put("operation", "clear");
        JSONObject out = performSync(adapter, env.host, clearRequest);
        assertEq("completed", out.optString("status", ""), "clear with symlinks succeeds");
        assertEq(2, out.optJSONObject("result").getInt("sweptTempCount"), "clear sweeps both links");
        JSONObject again = performSync(adapter, env.host, clearRequest);
        assertEq(0, again.optJSONObject("result").getInt("sweptTempCount"), "second clear has nothing to sweep");
    }

    private static void testCapabilitiesAndInvalidRequests(File root) throws Exception {
        GofastrOfflineMaps.resetForTests();
        TestEnv env = new TestEnv(root, true, false);
        GofastrOfflineMaps adapter = new GofastrOfflineMaps((url, max, cancelled) -> PNG_TILE);

        Map<String, String> caps = adapter.capabilities(env.host);
        assertEq("available", caps.get(OfflineMapsPolicy.CAPABILITY), "capability advertised");
        Map<String, List<String>> ops = adapter.supportedOperations(env.host);
        List<String> list = ops.get(OfflineMapsPolicy.CAPABILITY);
        assertTrue(list != null && list.size() == 5 && list.contains("download") && list.contains("clear"),
                "all 5 operations advertised");

        JSONObject nullOut = performSync(adapter, env.host, null);
        assertEq("failed", nullOut.optString("status", ""), "null request fails");

        JSONObject badOp = performSync(adapter, env.host, new JSONObject().put("operation", "export"));
        assertEq("failed", badOp.optString("status", ""), "unknown operation fails");
    }

    private static void testBoundsKeyValidation(File root) throws Exception {
        GofastrOfflineMaps.resetForTests();
        TestEnv env = new TestEnv(root, true, false);
        env.resume();
        GofastrOfflineMaps adapter = new GofastrOfflineMaps((url, max, cancelled) -> PNG_TILE);

        // Missing bounds object
        JSONObject missingBounds = validDownloadJson();
        missingBounds.remove("bounds");
        assertEq("failed", performSync(adapter, env.host, missingBounds).optString("status", ""), "missing bounds rejected");

        // Each missing bounds key must be rejected individually.
        for (String key : new String[] { "south", "west", "north", "east" }) {
            JSONObject req = validDownloadJson();
            req.optJSONObject("bounds").remove(key);
            JSONObject out = performSync(adapter, env.host, req);
            assertEq("failed", out.optString("status", ""), "missing bounds." + key + " rejected");
            assertEq("Bounds require south, west, north, and east.", out.optString("message", ""),
                    "missing bounds." + key + " uses the bounds-key message");
        }

        // Missing zoom/maxBytes keys
        for (String key : new String[] { "minZoom", "maxZoom", "maxBytes" }) {
            JSONObject req = validDownloadJson();
            req.remove(key);
            JSONObject out = performSync(adapter, env.host, req);
            assertEq("failed", out.optString("status", ""), "missing " + key + " rejected");
            assertEq("Download requires minZoom, maxZoom, and maxBytes.", out.optString("message", ""),
                    "missing " + key + " uses the required-key message");
        }

        JSONObject malformedBounds = validDownloadJson();
        malformedBounds.optJSONObject("bounds").put("south", "/data/private/location");
        JSONObject malformed = performSync(adapter, env.host, malformedBounds);
        assertEq("failed", malformed.optString("status", ""), "malformed bounds rejected");
        assertEq("Invalid offline maps request.", malformed.optString("message", ""),
                "bounds type error uses fixed message");
    }

    private static void testExecutorExceptionUsesFixedMessage(File root) throws Exception {
        GofastrOfflineMaps.resetForTests();
        AtomicInteger attempts = new AtomicInteger();
        TestEnv env = new TestEnv(root, true, false, work -> {
            if (attempts.incrementAndGet() == 1) {
                throw new IllegalArgumentException("/data/private/worker");
            }
            work.run();
        });
        env.resume();
        GofastrOfflineMaps adapter = new GofastrOfflineMaps((url, max, cancelled) -> PNG_TILE);
        JSONObject failed = performSync(adapter, env.host, validDownloadJson());
        assertEq("failed", failed.optString("status", ""), "executor exception fails download");
        assertEq("Could not start offline map operation.", failed.optString("message", ""),
                "executor exception uses fixed message");
        assertEq("completed", performSync(adapter, env.host, validDownloadJson()).optString("status", ""),
                "executor exception releases policy slot");
    }

    private static void testTileWriteFailureHidesStoragePath(File root) throws Exception {
        GofastrOfflineMaps.resetForTests();
        TestEnv env = new TestEnv(root, true, false);
        env.resume();
        File storage = new File(root, "gofastr-offlinemaps");
        GofastrOfflineMaps adapter = new GofastrOfflineMaps((url, max, cancelled) -> {
            // Put a directory where the tile file goes, so the tile write
            // fails with an IOException naming the private storage path.
            File[] staging = storage.listFiles((dir, name) -> name.endsWith(".tmp"));
            assertTrue(staging != null && staging.length == 1, "one staging directory exists");
            assertTrue(new File(staging[0], "tiles/0/0/0.png").mkdirs(), "create directory at tile path");
            return PNG_TILE;
        });
        JSONObject out = performSync(adapter, env.host, validDownloadJson());
        assertEq("failed", out.optString("status", ""), "tile write failure fails download");
        String message = out.optString("message", "");
        assertEq("Offline map download failed.", message, "tile write failure uses fixed message");
        for (String secret : new String[] {
                root.getPath(), root.getName(), "gofastr-offlinemaps", "mappack-", ".tmp", "tiles", "0.png" }) {
            assertTrue(!message.contains(secret), "settled message must not contain " + secret);
        }
        String[] left = storage.list();
        assertEq(0, left == null ? 0 : left.length, "tile write failure leaves no staging or pack");
    }

    private static void testAndroidNetworkPolicyMeteredAndOffline(File root) throws Exception {
        // 1. Metered via isActiveNetworkMetered() -> denied with zero fetches.
        GofastrOfflineMaps.resetForTests();
        AtomicInteger fetches = new AtomicInteger(0);
        TestEnv meteredFlag = new TestEnv(new File(root, "m1"), true, true);
        meteredFlag.resume();
        GofastrOfflineMaps adapter1 = new GofastrOfflineMaps((url, max, cancelled) -> {
            fetches.incrementAndGet();
            return PNG_TILE;
        });
        JSONObject denied1 = performSync(adapter1, meteredFlag.host, validDownloadJson());
        assertEq("denied", denied1.optString("status", ""), "isActiveNetworkMetered denied");
        assertEq(0, fetches.get(), "metered denial performs zero fetches");

        // 2. Metered via missing NET_CAPABILITY_NOT_METERED (isActiveNetworkMetered=false) -> denied.
        GofastrOfflineMaps.resetForTests();
        TestEnv missingNotMetered = new TestEnv(new File(root, "m2"), true, false);
        missingNotMetered.connectivity.capabilities.setCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED, false);
        missingNotMetered.resume();
        GofastrOfflineMaps adapter2 = new GofastrOfflineMaps((url, max, cancelled) -> {
            fetches.incrementAndGet();
            return PNG_TILE;
        });
        JSONObject denied2 = performSync(adapter2, missingNotMetered.host, validDownloadJson());
        assertEq("denied", denied2.optString("status", ""), "missing NOT_METERED denied");
        assertEq(0, fetches.get(), "missing NOT_METERED performs zero fetches");

        // 3. Disconnected (no NET_CAPABILITY_INTERNET) -> failed with zero fetches.
        GofastrOfflineMaps.resetForTests();
        TestEnv offline = new TestEnv(new File(root, "m3"), false, false);
        offline.resume();
        GofastrOfflineMaps adapter3 = new GofastrOfflineMaps((url, max, cancelled) -> {
            fetches.incrementAndGet();
            return PNG_TILE;
        });
        JSONObject failed = performSync(adapter3, offline.host, validDownloadJson());
        assertEq("failed", failed.optString("status", ""), "offline fails");
        assertEq(0, fetches.get(), "offline performs zero fetches");
    }

    private static void testSingleSettleSink(File root) throws Exception {
        GofastrOfflineMaps.resetForTests();
        TestEnv env = new TestEnv(root, true, false);
        Application.ActivityLifecycleCallbacks dummy = new Application.ActivityLifecycleCallbacks() {
            @Override public void onActivityCreated(Activity a, android.os.Bundle s) {}
            @Override public void onActivityStarted(Activity a) {}
            @Override public void onActivityResumed(Activity a) {}
            @Override public void onActivityPaused(Activity a) {}
            @Override public void onActivityStopped(Activity a) {}
            @Override public void onActivitySaveInstanceState(Activity a, android.os.Bundle s) {}
            @Override public void onActivityDestroyed(Activity a) {}
        };
        env.app.registerActivityLifecycleCallbacks(dummy);
        AtomicInteger deliveries = new AtomicInteger(0);
        AtomicReference<JSONObject> first = new AtomicReference<>();
        Consumer<OfflineMapsPolicy.Outcome> sink = GofastrOfflineMaps.singleSettleSink(
                env.host, env.app, dummy, payload -> {
                    deliveries.incrementAndGet();
                    first.set(payload);
                });
        sink.accept(OfflineMapsPolicy.Outcome.error("cancelled", "first"));
        sink.accept(OfflineMapsPolicy.Outcome.error("failed", "second"));
        assertEq(1, deliveries.get(), "singleSettleSink must deliver exactly once");
        assertEq("cancelled", first.get().optString("status", ""), "first outcome wins");
        assertEq(1, env.app.unregisterCount, "lifecycle callbacks unregistered once");
    }

    private static void testLifecyclePauseStopDestroyFiltering(File root) throws Exception {
        for (String event : new String[] { "pause", "stop", "destroy" }) {
            GofastrOfflineMaps.resetForTests();
            File sub = new File(root, event);
            CountDownLatch inFetch = new CountDownLatch(1);
            CountDownLatch releaseFetch = new CountDownLatch(1);
            CountDownLatch settled = new CountDownLatch(1);
            AtomicReference<JSONObject> outRef = new AtomicReference<>();
            ExecutorService bg = Executors.newSingleThreadExecutor();
            try {
                TestEnv env = new TestEnv(sub, true, false, bg);
                env.resume();
                Activity otherActivity = new Activity(env.app, sub, env.connectivity);
                GofastrOfflineMaps adapter = new GofastrOfflineMaps((url, max, cancelled) -> {
                    inFetch.countDown();
                    try {
                        releaseFetch.await(5, TimeUnit.SECONDS);
                    } catch (InterruptedException ignored) {}
                    return PNG_TILE;
                });
                adapter.perform(env.host, validDownloadJson(), true, null, payload -> {
                    outRef.set(payload);
                    settled.countDown();
                });
                assertTrue(inFetch.await(5, TimeUnit.SECONDS), event + ": reached fetcher");

                // Unrelated activity lifecycle event must NOT cancel or settle!
                if ("pause".equals(event)) {
                    env.app.dispatchPaused(otherActivity);
                } else if ("stop".equals(event)) {
                    env.app.dispatchStopped(otherActivity);
                } else {
                    env.app.dispatchDestroyed(otherActivity);
                }
                assertEq(1L, settled.getCount(), event + ": unrelated activity must not cancel");

                // Hosting activity lifecycle event MUST cancel and settle.
                if ("pause".equals(event)) {
                    env.app.dispatchPaused(env.activity);
                } else if ("stop".equals(event)) {
                    env.app.dispatchStopped(env.activity);
                } else {
                    env.app.dispatchDestroyed(env.activity);
                }
                assertTrue(settled.await(5, TimeUnit.SECONDS), event + ": hosting activity cancels download");
                assertEq("cancelled", outRef.get().optString("status", ""), event + ": cancelled status");
                releaseFetch.countDown();
            } finally {
                bg.shutdownNow();
                bg.awaitTermination(5, TimeUnit.SECONDS);
            }
        }
    }

    private static void testProcessWidePolicySharing(File root) throws Exception {
        GofastrOfflineMaps.resetForTests();
        File canonicalRoot = new File(root, "app-files");
        File aliasRoot = new File(canonicalRoot, "sub/..");
        new File(canonicalRoot, "sub").mkdirs();

        CountDownLatch inFetch = new CountDownLatch(1);
        CountDownLatch releaseFetch = new CountDownLatch(1);
        CountDownLatch firstDone = new CountDownLatch(1);
        AtomicReference<JSONObject> firstOut = new AtomicReference<>();
        ExecutorService bg = Executors.newSingleThreadExecutor();
        try {
            TestEnv env1 = new TestEnv(canonicalRoot, true, false, bg);
            TestEnv env2 = new TestEnv(aliasRoot, true, false, Runnable::run);
            env1.resume();
            env2.resume();

            // Two distinct adapter instances (simulating Activity recreation / CompiledExtensions.install).
            GofastrOfflineMaps adapter1 = new GofastrOfflineMaps((url, max, cancelled) -> {
                inFetch.countDown();
                try {
                    releaseFetch.await(5, TimeUnit.SECONDS);
                } catch (InterruptedException ignored) {}
                return PNG_TILE;
            });
            GofastrOfflineMaps adapter2 = new GofastrOfflineMaps((url, max, cancelled) -> PNG_TILE);

            adapter1.perform(env1.host, validDownloadJson(), true, null, payload -> {
                firstOut.set(payload);
                firstDone.countDown();
            });
            assertTrue(inFetch.await(5, TimeUnit.SECONDS), "adapter1 reached fetcher");

            // adapter2 must share the exact same process-wide OfflineMapsPolicy and reject as busy!
            JSONObject busy = performSync(adapter2, env2.host, validDownloadJson());
            assertEq("failed", busy.optString("status", ""), "second adapter shares busy lock");
            assertEq("Another offline map operation is already running.", busy.optString("message", ""), "shared busy message");

            releaseFetch.countDown();
            assertTrue(firstDone.await(5, TimeUnit.SECONDS), "adapter1 finished");
            assertEq("completed", firstOut.get().optString("status", ""), "adapter1 completed");

            // Fill remaining 7 packs across alternating adapter instances, then 9th must fail.
            for (int i = 2; i <= OfflineMapsPolicy.MAX_PACKS; i++) {
                GofastrOfflineMaps next = (i % 2 == 0) ? adapter2 : adapter1;
                TestEnv nextEnv = (i % 2 == 0) ? env2 : env1;
                JSONObject ok = performSync(next, nextEnv.host, validDownloadJson());
                assertEq("completed", ok.optString("status", ""), "pack " + i + " completes");
            }
            JSONObject ninth = performSync(new GofastrOfflineMaps((url, max, cancelled) -> PNG_TILE),
                    env2.host, validDownloadJson());
            assertEq("failed", ninth.optString("status", ""), "9th pack refused across recreated adapter");
        } finally {
            bg.shutdownNow();
            bg.awaitTermination(5, TimeUnit.SECONDS);
        }
    }

    private static void testStaleLifecycleCallbacks(File root) throws Exception {
        for (String event : new String[] { "pause", "stop", "destroy" }) {
            GofastrOfflineMaps.resetForTests();
            File filesDir = new File(root, event);
            Queue<Runnable> firstPosts = new ArrayDeque<>();
            Queue<Runnable> secondWork = new ArrayDeque<>();
            TestEnv first = new TestEnv(filesDir, true, false, Runnable::run, firstPosts::add);
            Activity secondActivity = new Activity(first.app, filesDir, first.connectivity);
            ExtensionHost second = new ExtensionHost() {
                @Override public Activity activity() { return secondActivity; }
                @Override public void execute(Runnable work) { secondWork.add(work); }
                @Override public void post(Runnable work) { work.run(); }
            };
            first.resume();
            first.app.dispatchResumed(secondActivity);

            GofastrOfflineMaps adapter = new GofastrOfflineMaps((url, max, cancelled) -> PNG_TILE);
            AtomicReference<JSONObject> firstOut = new AtomicReference<>();
            AtomicReference<JSONObject> secondOut = new AtomicReference<>();
            adapter.perform(first.host, validDownloadJson(), true, null, firstOut::set);
            assertEq(2, firstPosts.size(), event + ": removal and delivery still queued for first activity");
            adapter.perform(second, validDownloadJson(), true, null, secondOut::set);
            assertEq(1, secondWork.size(), event + ": second activity acquired the shared policy slot");

            if ("pause".equals(event)) {
                first.app.dispatchPaused(first.activity);
            } else if ("stop".equals(event)) {
                first.app.dispatchStopped(first.activity);
            } else {
                first.app.dispatchDestroyed(first.activity);
            }
            assertEq(null, secondOut.get(), event + ": stale callback must not cancel the second download");
            secondWork.remove().run();
            assertEq("completed", secondOut.get().optString("status", ""), event + ": second download completes");
            while (!firstPosts.isEmpty()) {
                firstPosts.remove().run();
            }
            assertEq("completed", firstOut.get().optString("status", ""), event + ": first download completes");
        }
    }

    private static void testResumedActivityGate(File root) throws Exception {
        GofastrOfflineMaps.resetForTests();
        AtomicInteger fetches = new AtomicInteger(0);
        TestEnv env = new TestEnv(root, true, false);
        GofastrOfflineMaps adapter = new GofastrOfflineMaps((url, max, cancelled) -> {
            fetches.incrementAndGet();
            return PNG_TILE;
        });

        // 1. Not resumed and no window focus -> refused as cancelled with 0 fetches.
        env.activity.windowFocus = false;
        JSONObject notResumed = performSync(adapter, env.host, validDownloadJson());
        assertEq("cancelled", notResumed.optString("status", ""), "unresumed activity refuses download");
        assertEq(0, fetches.get(), "unresumed activity performs zero fetches");

        // 2. Resumed -> succeeds.
        env.resume();
        JSONObject resumedOk = performSync(adapter, env.host, validDownloadJson());
        assertEq("completed", resumedOk.optString("status", ""), "resumed activity allows download");
        assertEq(1, fetches.get(), "resumed activity fetches tile");

        // 3. Paused after resume (even if windowFocus is still true) -> refused with 0 fetches.
        env.activity.windowFocus = true;
        env.app.dispatchPaused(env.activity);
        JSONObject pausedOut = performSync(adapter, env.host, validDownloadJson());
        assertEq("cancelled", pausedOut.optString("status", ""), "paused activity refuses download");
        assertEq(1, fetches.get(), "paused activity performs zero fetches");

        // 4. Stopped after resume -> refused with 0 fetches.
        env.app.dispatchStopped(env.activity);
        JSONObject stoppedOut = performSync(adapter, env.host, validDownloadJson());
        assertEq("cancelled", stoppedOut.optString("status", ""), "stopped activity refuses download");
        assertEq(1, fetches.get(), "stopped activity performs zero fetches");

        // 5. Finishing even while state was RESUMED -> refused with 0 fetches.
        env.resume();
        env.activity.finishing = true;
        JSONObject finishingOut = performSync(adapter, env.host, validDownloadJson());
        assertEq("cancelled", finishingOut.optString("status", ""), "finishing activity refuses download");
        assertEq(1, fetches.get(), "finishing activity performs zero fetches");
        env.activity.finishing = false;

        // 6. Destroyed -> refused with 0 fetches.
        env.activity.destroyed = true;
        JSONObject destroyedOut = performSync(adapter, env.host, validDownloadJson());
        assertEq("cancelled", destroyedOut.optString("status", ""), "destroyed activity refuses download");
        assertEq(1, fetches.get(), "destroyed activity performs zero fetches");
    }

    private static void testAdmittedActionGate(File root) throws Exception {
        GofastrOfflineMaps.resetForTests();
        AtomicInteger fetches = new AtomicInteger(0);
        TestEnv env = new TestEnv(root, true, false);
        env.resume();
        GofastrOfflineMaps adapter = new GofastrOfflineMaps((url, max, cancelled) -> {
            fetches.incrementAndGet();
            return PNG_TILE;
        });
        String refusal = "Offline map download requires a user action.";

        // 1. Renderer overload with admittedAction=false on a resumed activity -> cancelled, no fetch.
        JSONObject notAdmitted = performSync(adapter, env.host, validDownloadJson(), false);
        assertEq("cancelled", notAdmitted.optString("status", ""), "unadmitted download is cancelled");
        assertEq(refusal, notAdmitted.optString("message", ""), "unadmitted download uses the fixed message");
        assertEq(0, fetches.get(), "unadmitted download performs zero fetches");

        // 2. The 4-argument overload forwards the flag.
        CountDownLatch fourArg = new CountDownLatch(1);
        AtomicReference<JSONObject> fourOut = new AtomicReference<>();
        adapter.perform(env.host, validDownloadJson(), false, payload -> {
            fourOut.set(payload);
            fourArg.countDown();
        });
        assertTrue(fourArg.await(5, TimeUnit.SECONDS), "4-argument perform settled");
        assertEq("cancelled", fourOut.get().optString("status", ""), "4-argument unadmitted download is cancelled");
        assertEq(0, fetches.get(), "4-argument unadmitted download performs zero fetches");

        // 3. The 3-argument overload carries no flag and is treated as not admitted.
        CountDownLatch threeArg = new CountDownLatch(1);
        AtomicReference<JSONObject> threeOut = new AtomicReference<>();
        adapter.perform(env.host, validDownloadJson(), payload -> {
            threeOut.set(payload);
            threeArg.countDown();
        });
        assertTrue(threeArg.await(5, TimeUnit.SECONDS), "3-argument perform settled");
        assertEq("cancelled", threeOut.get().optString("status", ""), "3-argument download is cancelled");
        assertEq(0, fetches.get(), "3-argument download performs zero fetches");

        // 4. Reads and deletes do not need an admitted action.
        JSONObject list = performSync(adapter, env.host, new JSONObject().put("operation", "list"), false);
        assertEq("completed", list.optString("status", ""), "unadmitted list completes");

        // 5. Admitted and resumed -> download runs.
        JSONObject admitted = performSync(adapter, env.host, validDownloadJson(), true);
        assertEq("completed", admitted.optString("status", ""), "admitted download completes");
        assertEq(1, fetches.get(), "admitted download fetches the tile");
    }

    private static JSONObject validDownloadJson() throws JSONException {
        return new JSONObject()
                .put("operation", "download")
                .put("name", "Downtown")
                .put("tileTemplate", VALID_URL)
                .put("attribution", "© OpenStreetMap contributors")
                .put("bounds", new JSONObject()
                        .put("south", 0.0)
                        .put("west", 0.0)
                        .put("north", 0.0)
                        .put("east", 0.0))
                .put("minZoom", 0)
                .put("maxZoom", 0)
                .put("maxBytes", 1024L)
                .put("allowMetered", false);
    }

    /** Calls the overload the renderer uses, with an admitted foreground action. */
    private static JSONObject performSync(GofastrOfflineMaps adapter, ExtensionHost host, JSONObject req) throws Exception {
        return performSync(adapter, host, req, true);
    }

    private static JSONObject performSync(GofastrOfflineMaps adapter, ExtensionHost host, JSONObject req,
                                          boolean admittedAction) throws Exception {
        CountDownLatch latch = new CountDownLatch(1);
        AtomicReference<JSONObject> out = new AtomicReference<>();
        adapter.perform(host, req, admittedAction, new Object(), payload -> {
            out.set(payload);
            latch.countDown();
        });
        assertTrue(latch.await(5, TimeUnit.SECONDS), "perform settled");
        return out.get();
    }

    private static final class TestEnv {
        final Application app = new Application();
        final ConnectivityManager connectivity;
        final Activity activity;
        final ExtensionHost host;

        TestEnv(File filesDir, boolean connected, boolean metered) {
            this(filesDir, connected, metered, Runnable::run);
        }

        TestEnv(File filesDir, boolean connected, boolean metered, Executor executor) {
            this(filesDir, connected, metered, executor, Runnable::run);
        }

        TestEnv(File filesDir, boolean connected, boolean metered, Executor executor, Executor poster) {
            NetworkCapabilities caps = new NetworkCapabilities();
            caps.setCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET, connected);
            caps.setCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED, !metered);
            this.connectivity = new ConnectivityManager(connected ? new Network() : null, caps, metered);
            this.activity = new Activity(app, filesDir, connectivity);
            this.host = new ExtensionHost() {
                @Override public Activity activity() { return activity; }
                @Override public void execute(Runnable work) { executor.execute(work); }
                @Override public void post(Runnable work) { poster.execute(work); }
            };
        }

        void resume() {
            new GofastrOfflineMaps().capabilities(host);
            activity.windowFocus = true;
            app.dispatchResumed(activity);
        }
    }

    private static void assertTrue(boolean cond, String message) {
        if (!cond) throw new AssertionError(message);
    }

    private static void assertEq(Object expected, Object actual, String message) {
        if (!java.util.Objects.equals(expected, actual)) {
            throw new AssertionError(message + ": expected=" + expected + " actual=" + actual);
        }
    }
}
