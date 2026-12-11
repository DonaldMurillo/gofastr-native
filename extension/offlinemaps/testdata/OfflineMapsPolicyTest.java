package dev.gofastr.nativeui;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.concurrent.Executor;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicLong;
import java.util.concurrent.atomic.AtomicReference;

/** JVM fixture verifying unmodified OfflineMapsPolicy.java against controlled doubles. */
public final class OfflineMapsPolicyTest {
    private static final String VALID_URL = "https://tiles.example.com/v1/{z}/{x}/{y}.png";
    private static final Executor DIRECT = Runnable::run;

    private static final byte[] PNG_TILE = new byte[] {
            (byte) 0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
            0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52
    };
    private static final byte[] JPEG_TILE = new byte[] {
            (byte) 0xFF, (byte) 0xD8, (byte) 0xFF, (byte) 0xE0, 0x00, 0x10, 0x4A, 0x46, 0x49, 0x46
    };
    private static final byte[] WEBP_TILE = new byte[] {
            'R', 'I', 'F', 'F', 0x14, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' '
    };

    public static void main(String[] args) throws Exception {
        if (args.length < 1) {
            throw new IllegalArgumentException("Expected temp root directory argument");
        }
        File base = new File(args[0]);
        verifyGoTileCountAgreement(Arrays.copyOfRange(args, 1, args.length));
        testSlippyMapEnumeration();
        testDownloadRestartStatusListDelete(new File(base, "lifecycle"));
        testRejectInvalidImagesAndBudgets(new File(base, "budgets"));
        testMaxPacksAndMeteredPolicy(new File(base, "limits"));
        testCancelPauseOwnerLossDisposeCleanup(new File(base, "cancel"));
        testClearSweepsPacksAndOrphanTemps(new File(base, "clear"));
        System.out.println("OfflineMapsPolicyTest PASS");
    }

    private static void verifyGoTileCountAgreement(String[] vectors) {
        for (String vector : vectors) {
            String[] parts = vector.split(",");
            if (parts.length != 7) {
                throw new AssertionError("Malformed tile vector: " + vector);
            }
            OfflineMapsPolicy.Bounds bounds = new OfflineMapsPolicy.Bounds(
                    Double.parseDouble(parts[0]),
                    Double.parseDouble(parts[1]),
                    Double.parseDouble(parts[2]),
                    Double.parseDouble(parts[3]));
            int minZoom = Integer.parseInt(parts[4]);
            int maxZoom = Integer.parseInt(parts[5]);
            long expected = Long.parseLong(parts[6]);
            long actual = OfflineMapsPolicy.tileCount(bounds, minZoom, maxZoom);
            assertEq(expected, actual, "TileCount mismatch for " + vector);
            if (expected <= OfflineMapsPolicy.MAX_TILES_PER_PACK) {
                List<OfflineMapsPolicy.TileCoord> coords = OfflineMapsPolicy.enumerateTiles(bounds, minZoom, maxZoom);
                assertEq((int) expected, coords.size(), "enumerateTiles size mismatch for " + vector);
            }
        }
    }

    private static void testSlippyMapEnumeration() {
        OfflineMapsPolicy.Bounds world = new OfflineMapsPolicy.Bounds(-85.0511, -180.0, 85.0511, 180.0);
        List<OfflineMapsPolicy.TileCoord> z0To1 = OfflineMapsPolicy.enumerateTiles(world, 0, 1);
        assertEq(5, z0To1.size(), "world z0..z1 count");
        assertEq(new OfflineMapsPolicy.TileCoord(0, 0, 0), z0To1.get(0), "z0 tile");
        assertEq(new OfflineMapsPolicy.TileCoord(1, 0, 0), z0To1.get(1), "z1 (0,0)");
        assertEq(new OfflineMapsPolicy.TileCoord(1, 0, 1), z0To1.get(2), "z1 (0,1)");
        assertEq(new OfflineMapsPolicy.TileCoord(1, 1, 0), z0To1.get(3), "z1 (1,0)");
        assertEq(new OfflineMapsPolicy.TileCoord(1, 1, 1), z0To1.get(4), "z1 (1,1)");

        boolean rejected513 = false;
        try {
            OfflineMapsPolicy.enumerateTiles(new OfflineMapsPolicy.Bounds(-1.0, -180.0, 85.0511, 180.0), 5, 5);
        } catch (IllegalArgumentException expected) {
            rejected513 = true;
        }
        assertTrue(rejected513, "expected >512 tiles refusal");
    }

    private static void testDownloadRestartStatusListDelete(File root) {
        AtomicInteger counter = new AtomicInteger(0);
        AtomicLong clock = new AtomicLong(1_700_000_000_000L);
        List<String> requestedUrls = new ArrayList<>();
        OfflineMapsPolicy.TileFetcher fetcher = (url, maxBytes, cancelled) -> {
            requestedUrls.add(url);
            int idx = requestedUrls.size() % 3;
            return idx == 1 ? PNG_TILE : (idx == 2 ? JPEG_TILE : WEBP_TILE);
        };
        OfflineMapsPolicy.NetworkPolicy unmetered = fixedNetwork(true, false);
        OfflineMapsPolicy policy = new OfflineMapsPolicy(
                root, fetcher, unmetered, clock::incrementAndGet, () -> sequentialId(counter.incrementAndGet()));

        OfflineMapsPolicy.Bounds bounds = new OfflineMapsPolicy.Bounds(37.75, -122.45, 37.80, -122.40);
        OfflineMapsPolicy.DownloadRequest req = new OfflineMapsPolicy.DownloadRequest(
                "Downtown SF", VALID_URL, "© OpenStreetMap contributors", bounds, 10, 12, 1 << 20, false);

        OfflineMapsPolicy.Outcome dl = runSingle(sink -> policy.performDownload(req, "screen-1", DIRECT, sink));
        assertEq("completed", dl.status, "download status");
        assertEq(OfflineMapsPolicy.OP_DOWNLOAD, dl.operation, "download op");
        assertTrue(dl.pack != null && OfflineMapsPolicy.isValidPackId(dl.pack.id), "valid pack id");
        assertEq(6, dl.pack.tileCount, "sf z10..12 tile count");
        assertEq(6, requestedUrls.size(), "fetched tile count");
        long expectedBytes = (PNG_TILE.length + JPEG_TILE.length + WEBP_TILE.length) * 2L;
        assertEq(expectedBytes, dl.pack.bytesStored, "bytes stored");
        assertTrue(dl.pack.complete, "pack complete");
        assertEq(0, countTmpEntries(root), "no leftover tmp dirs");

        File packDir = new File(root, dl.pack.id);
        assertTrue(packDir.isDirectory(), "pack dir exists");
        assertTrue(new File(packDir, "pack.meta").isFile(), "pack.meta exists");

        // Simulated restart with a brand new OfflineMapsPolicy on the same root directory.
        OfflineMapsPolicy restarted = new OfflineMapsPolicy(
                root, (url, max, cancelled) -> { throw new AssertionError("no network on list/status/delete"); }, unmetered);

        OfflineMapsPolicy.Outcome listed = runSingle(sink -> restarted.performList("screen-2", DIRECT, sink));
        assertEq("completed", listed.status, "list status");
        assertEq(1, listed.packs.size(), "listed pack count");
        assertEq(dl.pack.id, listed.packs.get(0).id, "listed pack id");
        assertEq(expectedBytes, listed.totalBytesStored, "total bytes stored");

        OfflineMapsPolicy.Outcome statusFound = runSingle(sink -> restarted.performStatus(dl.pack.id, "screen-2", DIRECT, sink));
        assertEq("completed", statusFound.status, "status status");
        assertTrue(statusFound.found && statusFound.pack != null, "status found");
        assertEq("Downtown SF", statusFound.pack.name, "status name");

        OfflineMapsPolicy.Outcome deleted = runSingle(sink -> restarted.performDelete(dl.pack.id, "screen-2", DIRECT, sink));
        assertEq("completed", deleted.status, "delete status");
        assertTrue(deleted.deleted, "deleted true");
        assertTrue(!packDir.exists(), "pack dir deleted from disk");
        assertEq(0, countTmpEntries(root), "no tmp dir left after delete");

        OfflineMapsPolicy.Outcome statusMissing = runSingle(sink -> restarted.performStatus(dl.pack.id, "screen-2", DIRECT, sink));
        assertEq("completed", statusMissing.status, "missing status");
        assertTrue(!statusMissing.found && statusMissing.pack == null, "pack no longer found");

        OfflineMapsPolicy.Outcome deletedAgain = runSingle(sink -> restarted.performDelete(dl.pack.id, "screen-2", DIRECT, sink));
        assertEq("completed", deletedAgain.status, "second delete status");
        assertTrue(!deletedAgain.deleted, "second delete returns false");
    }

    private static void testRejectInvalidImagesAndBudgets(File root) {
        OfflineMapsPolicy.Bounds bounds = new OfflineMapsPolicy.Bounds(-10, -10, 10, 10);
        OfflineMapsPolicy.NetworkPolicy unmetered = fixedNetwork(true, false);

        // 1. HTML error page instead of raster tile image.
        OfflineMapsPolicy htmlPolicy = new OfflineMapsPolicy(
                root,
                (url, max, cancelled) -> "<!DOCTYPE html><html><body>502 Bad Gateway</body></html>".getBytes(StandardCharsets.UTF_8),
                unmetered);
        OfflineMapsPolicy.DownloadRequest req = new OfflineMapsPolicy.DownloadRequest(
                "Bad Tile", VALID_URL, "© Example", bounds, 0, 1, 1 << 20, false);
        OfflineMapsPolicy.Outcome htmlOut = runSingle(sink -> htmlPolicy.performDownload(req, "o", DIRECT, sink));
        assertEq("failed", htmlOut.status, "HTML rejected");
        assertEq(0, countTmpEntries(root), "HTML failure cleans tmp dir");
        assertEq(0, countPackEntries(root), "HTML failure commits no pack");

        // 2. Oversized single tile (> 256 KiB).
        byte[] oversizedTile = new byte[OfflineMapsPolicy.MAX_TILE_BYTES + 1];
        System.arraycopy(PNG_TILE, 0, oversizedTile, 0, PNG_TILE.length);
        OfflineMapsPolicy bigTilePolicy = new OfflineMapsPolicy(root, (url, max, cancelled) -> oversizedTile, unmetered);
        OfflineMapsPolicy.Outcome bigTileOut = runSingle(sink -> bigTilePolicy.performDownload(req, "o", DIRECT, sink));
        assertEq("failed", bigTileOut.status, "oversized tile rejected");
        assertEq(0, countTmpEntries(root), "oversized tile cleans tmp dir");

        // 3. Oversized pack (> req.maxBytes).
        OfflineMapsPolicy.DownloadRequest tinyBudget = new OfflineMapsPolicy.DownloadRequest(
                "Tiny Budget", VALID_URL, "© Example", bounds, 0, 1, PNG_TILE.length * 2L, false);
        OfflineMapsPolicy budgetPolicy = new OfflineMapsPolicy(root, (url, max, cancelled) -> PNG_TILE, unmetered);
        OfflineMapsPolicy.Outcome budgetOut = runSingle(sink -> budgetPolicy.performDownload(tinyBudget, "o", DIRECT, sink));
        assertEq("failed", budgetOut.status, "pack over maxBytes rejected");
        assertEq(0, countTmpEntries(root), "over-budget cleans tmp dir");
        assertEq(0, countPackEntries(root), "over-budget commits no pack");

        // 4. > 512 tiles refused BEFORE any network fetch.
        AtomicInteger fetches = new AtomicInteger(0);
        OfflineMapsPolicy hugePolicy = new OfflineMapsPolicy(
                root,
                (url, max, cancelled) -> {
                    fetches.incrementAndGet();
                    return PNG_TILE;
                },
                unmetered);
        OfflineMapsPolicy.DownloadRequest hugeReq = new OfflineMapsPolicy.DownloadRequest(
                "Whole World", VALID_URL, "© Example",
                new OfflineMapsPolicy.Bounds(-85.0511, -180, 85.0511, 180), 5, 5, 1 << 20, false);
        OfflineMapsPolicy.Outcome hugeOut = runSingle(sink -> hugePolicy.performDownload(hugeReq, "o", DIRECT, sink));
        assertEq("failed", hugeOut.status, ">512 tiles rejected");
        assertEq(0, fetches.get(), ">512 tiles must perform zero fetches");
    }

    private static void testMaxPacksAndMeteredPolicy(File root) {
        AtomicInteger fetches = new AtomicInteger(0);
        AtomicBoolean connected = new AtomicBoolean(true);
        AtomicBoolean metered = new AtomicBoolean(true);
        AtomicInteger idSeq = new AtomicInteger(0);

        OfflineMapsPolicy.NetworkPolicy dynamicNet = new OfflineMapsPolicy.NetworkPolicy() {
            @Override public boolean isConnected() { return connected.get(); }
            @Override public boolean isMetered() { return metered.get(); }
        };
        OfflineMapsPolicy policy = new OfflineMapsPolicy(
                root,
                (url, max, cancelled) -> {
                    fetches.incrementAndGet();
                    return PNG_TILE;
                },
                dynamicNet,
                () -> 1_700_000_000_000L + idSeq.get(),
                () -> sequentialId(idSeq.incrementAndGet()));

        OfflineMapsPolicy.Bounds b = new OfflineMapsPolicy.Bounds(0, 0, 0, 0);

        // Metered refusal when allowMetered=false.
        OfflineMapsPolicy.DownloadRequest noMetered = new OfflineMapsPolicy.DownloadRequest(
                "Pack", VALID_URL, "© Example", b, 0, 0, 1024, false);
        OfflineMapsPolicy.Outcome denied = runSingle(sink -> policy.performDownload(noMetered, "o", DIRECT, sink));
        assertEq("denied", denied.status, "metered refusal status");
        assertEq(0, fetches.get(), "metered refusal performs zero fetches");

        // Disconnected refusal.
        connected.set(false);
        OfflineMapsPolicy.DownloadRequest allowMetered = new OfflineMapsPolicy.DownloadRequest(
                "Pack", VALID_URL, "© Example", b, 0, 0, 1024, true);
        OfflineMapsPolicy.Outcome offline = runSingle(sink -> policy.performDownload(allowMetered, "o", DIRECT, sink));
        assertEq("failed", offline.status, "offline refusal status");
        assertEq(0, fetches.get(), "offline refusal performs zero fetches");

        // Connected + metered + allowMetered=true succeeds up to MAX_PACKS (8).
        connected.set(true);
        for (int i = 1; i <= OfflineMapsPolicy.MAX_PACKS; i++) {
            OfflineMapsPolicy.DownloadRequest r = new OfflineMapsPolicy.DownloadRequest(
                    "Pack " + i, VALID_URL, "© Example", b, 0, 0, 1024, true);
            OfflineMapsPolicy.Outcome ok = runSingle(sink -> policy.performDownload(r, "o", DIRECT, sink));
            assertEq("completed", ok.status, "pack " + i + " should succeed");
        }
        assertEq(OfflineMapsPolicy.MAX_PACKS, countPackEntries(root), "8 packs stored");

        // 9th pack refused before any network fetch.
        int fetchesBeforeNinth = fetches.get();
        OfflineMapsPolicy.DownloadRequest ninth = new OfflineMapsPolicy.DownloadRequest(
                "Pack 9", VALID_URL, "© Example", b, 0, 0, 1024, true);
        OfflineMapsPolicy.Outcome tooMany = runSingle(sink -> policy.performDownload(ninth, "o", DIRECT, sink));
        assertEq("failed", tooMany.status, "9th pack refused");
        assertEq(fetchesBeforeNinth, fetches.get(), "9th pack performs zero fetches");
    }

    private static void testCancelPauseOwnerLossDisposeCleanup(File root) {
        OfflineMapsPolicy.Bounds b = new OfflineMapsPolicy.Bounds(-85.0511, -180, 85.0511, 180);
        OfflineMapsPolicy.DownloadRequest req = new OfflineMapsPolicy.DownloadRequest(
                "Interrupted", VALID_URL, "© Example", b, 0, 1, 1 << 20, false);

        String[] modes = { "cancel", "pause", "ownerLost", "dispose", "ioError" };
        for (String mode : modes) {
            File modeRoot = new File(root, mode);
            AtomicReference<OfflineMapsPolicy> ref = new AtomicReference<>();
            AtomicInteger tileCalls = new AtomicInteger(0);
            AtomicInteger settlements = new AtomicInteger(0);
            AtomicReference<OfflineMapsPolicy.Outcome> outcomeRef = new AtomicReference<>();
            Object owner = new Object();

            OfflineMapsPolicy policy = new OfflineMapsPolicy(
                    modeRoot,
                    (url, max, cancelled) -> {
                        int n = tileCalls.incrementAndGet();
                        if (n == 2) {
                            switch (mode) {
                                case "cancel":
                                    ref.get().cancel();
                                    break;
                                case "pause":
                                    ref.get().pause();
                                    break;
                                case "ownerLost":
                                    // Unrelated owner must NOT cancel.
                                    assertTrue(!ref.get().ownerLost(new Object()), "unrelated owner should not cancel");
                                    assertTrue(ref.get().ownerLost(owner), "matching owner should cancel");
                                    break;
                                case "dispose":
                                    ref.get().dispose();
                                    break;
                                case "ioError":
                                    throw new IOException("Simulated network drop");
                                default:
                                    throw new AssertionError(mode);
                            }
                        }
                        return PNG_TILE;
                    },
                    fixedNetwork(true, false));
            ref.set(policy);

            policy.performDownload(req, owner, DIRECT, outcome -> {
                settlements.incrementAndGet();
                outcomeRef.set(outcome);
            });

            assertEq(1, settlements.get(), mode + " must settle exactly once");
            String expectedStatus = "ioError".equals(mode) ? "failed" : "cancelled";
            assertEq(expectedStatus, outcomeRef.get().status, mode + " status");
            assertEq(0, countTmpEntries(modeRoot), mode + " must delete partial .tmp directory");
            assertEq(0, countPackEntries(modeRoot), mode + " must commit no pack");
        }
    }

    private static void testClearSweepsPacksAndOrphanTemps(File root) throws IOException {
        AtomicInteger idSeq = new AtomicInteger(0);
        OfflineMapsPolicy policy = new OfflineMapsPolicy(
                root,
                (url, max, cancelled) -> PNG_TILE,
                fixedNetwork(true, false),
                () -> 1_700_000_000_000L + idSeq.get(),
                () -> sequentialId(idSeq.incrementAndGet()));
        OfflineMapsPolicy.Bounds b = new OfflineMapsPolicy.Bounds(0, 0, 0, 0);

        for (int i = 0; i < 2; i++) {
            OfflineMapsPolicy.DownloadRequest req = new OfflineMapsPolicy.DownloadRequest(
                    "Pack " + i, VALID_URL, "© Example", b, 0, 0, 1024, false);
            OfflineMapsPolicy.Outcome ok = runSingle(sink -> policy.performDownload(req, "o", DIRECT, sink));
            assertEq("completed", ok.status, "pack download for clear test");
        }

        // Simulate two orphaned .tmp directories left from interrupted crashes.
        for (String orphanName : new String[] { "mappack-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.tmp", "crash-orphan.tmp" }) {
            File orphan = new File(root, orphanName);
            File nested = new File(orphan, "tiles/0/0");
            assertTrue(nested.mkdirs(), "create orphan tmp dir");
            try (FileOutputStream out = new FileOutputStream(new File(nested, "0.png"))) {
                out.write(PNG_TILE);
            }
        }
        assertEq(2, countPackEntries(root), "2 packs before clear");
        assertEq(2, countTmpEntries(root), "2 orphan tmp dirs before clear");

        OfflineMapsPolicy.Outcome cleared = runSingle(sink -> policy.performClear("o", DIRECT, sink));
        assertEq("completed", cleared.status, "clear status");
        assertEq(OfflineMapsPolicy.OP_CLEAR, cleared.operation, "clear op");
        assertEq(2, cleared.deletedCount, "clear deletedCount");
        assertEq(2, cleared.sweptTempCount, "clear sweptTempCount");
        assertEq(0, countPackEntries(root), "0 packs after clear");
        assertEq(0, countTmpEntries(root), "0 tmp dirs after clear");
    }

    private interface Runner {
        void run(java.util.function.Consumer<OfflineMapsPolicy.Outcome> sink);
    }

    private static OfflineMapsPolicy.Outcome runSingle(Runner runner) {
        AtomicInteger count = new AtomicInteger(0);
        AtomicReference<OfflineMapsPolicy.Outcome> ref = new AtomicReference<>();
        runner.run(outcome -> {
            count.incrementAndGet();
            ref.set(outcome);
        });
        assertEq(1, count.get(), "single-settlement violated");
        return ref.get();
    }

    private static OfflineMapsPolicy.NetworkPolicy fixedNetwork(boolean connected, boolean metered) {
        return new OfflineMapsPolicy.NetworkPolicy() {
            @Override public boolean isConnected() { return connected; }
            @Override public boolean isMetered() { return metered; }
        };
    }

    private static String sequentialId(int n) {
        return String.format("mappack-%032x", n);
    }

    private static int countTmpEntries(File dir) {
        if (!dir.isDirectory()) return 0;
        File[] files = dir.listFiles();
        if (files == null) return 0;
        int count = 0;
        for (File f : files) {
            if (f.getName().endsWith(".tmp")) count++;
        }
        return count;
    }

    private static int countPackEntries(File dir) {
        if (!dir.isDirectory()) return 0;
        File[] files = dir.listFiles();
        if (files == null) return 0;
        int count = 0;
        for (File f : files) {
            if (OfflineMapsPolicy.isValidPackId(f.getName()) && f.isDirectory()) count++;
        }
        return count;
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
