package dev.gofastr.nativeui;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStreamWriter;
import java.net.URL;
import java.net.URLConnection;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.security.cert.Certificate;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Properties;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executor;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicLong;
import java.util.concurrent.atomic.AtomicReference;
import javax.net.ssl.HttpsURLConnection;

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
        testFetchHttpsTileGuards();
        testBusyGuard(new File(base, "busy"));
        testCancelAfterLastTilePreventsCommit(new File(base, "precommit-cancel"));
        testCancelAfterCommitIsRefused(new File(base, "postcommit-cancel"));
        testCommitTimeMaxPacksRecheck(new File(base, "commit-maxpacks"));
        testReadMetadataIntegrity(new File(base, "metadata-integrity"));
        testSafeMessageAndPathSanitization(new File(base, "sanitize"));
        testDependencyExceptionUsesFixedMessage(new File(base, "dependency-failure"));
        testInvalidPackIdTraversalRefused(new File(base, "traversal"));
        testConcurrentTileDownloadPool(new File(base, "concurrent"));
        System.out.println("OfflineMapsPolicyTest PASS");
    }

    private static OfflineMapsPolicy newPolicy(File root, OfflineMapsPolicy.TileFetcher fetcher,
            OfflineMapsPolicy.NetworkPolicy network) {
        return new OfflineMapsPolicy(root, fetcher, network, OfflineMapsPolicyTest::isDirectoryWithoutFollowingLinks);
    }

    private static OfflineMapsPolicy newPolicy(File root, OfflineMapsPolicy.TileFetcher fetcher,
            OfflineMapsPolicy.NetworkPolicy network, OfflineMapsPolicy.Clock clock, OfflineMapsPolicy.IdGenerator ids) {
        return new OfflineMapsPolicy(root, fetcher, network, OfflineMapsPolicyTest::isDirectoryWithoutFollowingLinks,
                clock, ids);
    }

    private static boolean isDirectoryWithoutFollowingLinks(File file) {
        return Files.isDirectory(file.toPath(), LinkOption.NOFOLLOW_LINKS);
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
        List<String> requestedUrls = java.util.Collections.synchronizedList(new ArrayList<>());
        AtomicInteger tileSeq = new AtomicInteger(0);
        OfflineMapsPolicy.TileFetcher fetcher = (url, maxBytes, cancelled) -> {
            requestedUrls.add(url);
            int idx = tileSeq.incrementAndGet() % 3;
            return idx == 1 ? PNG_TILE : (idx == 2 ? JPEG_TILE : WEBP_TILE);
        };
        OfflineMapsPolicy.NetworkPolicy unmetered = fixedNetwork(true, false);
        OfflineMapsPolicy policy = newPolicy(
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
        OfflineMapsPolicy restarted = newPolicy(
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
        OfflineMapsPolicy htmlPolicy = newPolicy(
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
        OfflineMapsPolicy bigTilePolicy = newPolicy(root, (url, max, cancelled) -> oversizedTile, unmetered);
        OfflineMapsPolicy.Outcome bigTileOut = runSingle(sink -> bigTilePolicy.performDownload(req, "o", DIRECT, sink));
        assertEq("failed", bigTileOut.status, "oversized tile rejected");
        assertEq(0, countTmpEntries(root), "oversized tile cleans tmp dir");

        // 3. Oversized pack (> req.maxBytes).
        OfflineMapsPolicy.DownloadRequest tinyBudget = new OfflineMapsPolicy.DownloadRequest(
                "Tiny Budget", VALID_URL, "© Example", bounds, 0, 1, PNG_TILE.length * 2L, false);
        OfflineMapsPolicy budgetPolicy = newPolicy(root, (url, max, cancelled) -> PNG_TILE, unmetered);
        OfflineMapsPolicy.Outcome budgetOut = runSingle(sink -> budgetPolicy.performDownload(tinyBudget, "o", DIRECT, sink));
        assertEq("failed", budgetOut.status, "pack over maxBytes rejected");
        assertEq(0, countTmpEntries(root), "over-budget cleans tmp dir");
        assertEq(0, countPackEntries(root), "over-budget commits no pack");

        // 4. > 512 tiles refused BEFORE any network fetch.
        AtomicInteger fetches = new AtomicInteger(0);
        OfflineMapsPolicy hugePolicy = newPolicy(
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
        OfflineMapsPolicy policy = newPolicy(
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

            OfflineMapsPolicy policy = newPolicy(
                    modeRoot,
                    (url, max, cancelled) -> {
                        int n = tileCalls.incrementAndGet();
                        if (n == 2) {
                            switch (mode) {
                                case "cancel":
                                    ref.get().cancel(owner, "Cancelled.");
                                    break;
                                case "pause":
                                    ref.get().cancel(owner, "Paused.");
                                    break;
                                case "ownerLost":
                                    // Unrelated owner must NOT cancel.
                                    assertTrue(!ref.get().cancel(new Object(), "Cancelled."), "unrelated owner should not cancel");
                                    assertTrue(ref.get().cancel(owner, "Cancelled."), "matching owner should cancel");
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
        OfflineMapsPolicy policy = newPolicy(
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

    private static void testFetchHttpsTileGuards() throws Exception {
        // 1. Non-HTTPS URL rejected before opening connection.
        AtomicBoolean opened = new AtomicBoolean(false);
        expectException(OfflineMapsPolicy.PolicyMessageException.class, () ->
                OfflineMapsPolicy.fetchHttpsTile("http://tiles.example.com/0/0/0.png", 1024, () -> false, url -> {
                    opened.set(true);
                    throw new AssertionError("should not open non-https URL");
                }), "http scheme rejected");
        assertTrue(!opened.get(), "non-https URL must not open connection");

        // 2. Non-HttpsURLConnection rejected.
        expectException(OfflineMapsPolicy.PolicyMessageException.class, () ->
                OfflineMapsPolicy.fetchHttpsTile("https://tiles.example.com/0/0/0.png", 1024, () -> false,
                        url -> new URLConnection(new URL(url)) {
                            @Override public void connect() {}
                        }), "non-HttpsURLConnection rejected");

        // 3. Redirect disabled + non-200 status (302 and 404) rejected.
        FakeHttpsConnection redirectConn = new FakeHttpsConnection("https://tiles.example.com/0/0/0.png", 302, PNG_TILE.length,
                new ByteArrayInputStream(PNG_TILE));
        OfflineMapsPolicy.PolicyMessageException redirErr = expectException(
                OfflineMapsPolicy.PolicyMessageException.class,
                () -> OfflineMapsPolicy.fetchHttpsTile("https://tiles.example.com/0/0/0.png", 1024, () -> false, url -> redirectConn),
                "302 redirect rejected");
        assertTrue(redirErr.getMessage().contains("302"), "302 message includes status");
        assertTrue(redirectConn.followRedirectsExplicitlyDisabled, "setInstanceFollowRedirects(false) must be called");
        assertTrue(redirectConn.disconnected, "connection disconnected on 302");

        FakeHttpsConnection notFoundConn = new FakeHttpsConnection("https://tiles.example.com/0/0/0.png", 404, 0,
                new ByteArrayInputStream(new byte[0]));
        expectException(OfflineMapsPolicy.PolicyMessageException.class,
                () -> OfflineMapsPolicy.fetchHttpsTile("https://tiles.example.com/0/0/0.png", 1024, () -> false, url -> notFoundConn),
                "404 rejected");
        assertTrue(notFoundConn.disconnected, "connection disconnected on 404");

        // 4. Declared Content-Length > maxBytes rejected without reading body.
        AtomicBoolean streamOpened = new AtomicBoolean(false);
        FakeHttpsConnection declaredTooBig = new FakeHttpsConnection("https://tiles.example.com/0/0/0.png", 200,
                OfflineMapsPolicy.MAX_TILE_BYTES + 1L, new ByteArrayInputStream(PNG_TILE)) {
            @Override public InputStream getInputStream() {
                streamOpened.set(true);
                return super.getInputStream();
            }
        };
        expectException(OfflineMapsPolicy.TileTooLargeException.class,
                () -> OfflineMapsPolicy.fetchHttpsTile("https://tiles.example.com/0/0/0.png",
                        OfflineMapsPolicy.MAX_TILE_BYTES, () -> false, url -> declaredTooBig),
                "declared Content-Length > 256 KiB rejected");
        assertTrue(!streamOpened.get(), "declared-length cap must reject before reading stream");
        assertTrue(declaredTooBig.disconnected, "connection disconnected on declared-length cap");

        // 5. Streaming body > 256 KiB with Content-Length == -1 rejected.
        byte[] streamingOversized = new byte[OfflineMapsPolicy.MAX_TILE_BYTES + 1];
        System.arraycopy(PNG_TILE, 0, streamingOversized, 0, PNG_TILE.length);
        FakeHttpsConnection streamTooBig = new FakeHttpsConnection("https://tiles.example.com/0/0/0.png", 200, -1L,
                new ByteArrayInputStream(streamingOversized));
        expectException(OfflineMapsPolicy.TileTooLargeException.class,
                () -> OfflineMapsPolicy.fetchHttpsTile("https://tiles.example.com/0/0/0.png",
                        OfflineMapsPolicy.MAX_TILE_BYTES, () -> false, url -> streamTooBig),
                "streaming > 256 KiB rejected");
        assertTrue(streamTooBig.disconnected, "connection disconnected on streaming cap");

        // 6. Mid-stream cancellation throws CancelledException.
        AtomicBoolean cancelled = new AtomicBoolean(false);
        InputStream cancellingStream = new InputStream() {
            int calls = 0;
            @Override public int read() { return -1; }
            @Override public int read(byte[] b, int off, int len) {
                calls++;
                if (calls == 1) {
                    System.arraycopy(PNG_TILE, 0, b, off, PNG_TILE.length);
                    cancelled.set(true);
                    return PNG_TILE.length;
                }
                return -1;
            }
        };
        FakeHttpsConnection cancelConn = new FakeHttpsConnection("https://tiles.example.com/0/0/0.png", 200, -1L, cancellingStream);
        expectException(OfflineMapsPolicy.CancelledException.class,
                () -> OfflineMapsPolicy.fetchHttpsTile("https://tiles.example.com/0/0/0.png",
                        OfflineMapsPolicy.MAX_TILE_BYTES, cancelled::get, url -> cancelConn),
                "mid-stream cancel throws CancelledException");
        assertTrue(cancelConn.disconnected, "connection disconnected on cancel");

        // 7. Valid 200 response returns exact bytes and keeps connection alive for HTTP/TLS reuse.
        FakeHttpsConnection okConn = new FakeHttpsConnection("https://tiles.example.com/0/0/0.png", 200, PNG_TILE.length,
                new ByteArrayInputStream(PNG_TILE));
        byte[] fetched = OfflineMapsPolicy.fetchHttpsTile("https://tiles.example.com/0/0/0.png",
                OfflineMapsPolicy.MAX_TILE_BYTES, () -> false, url -> okConn);
        assertTrue(Arrays.equals(PNG_TILE, fetched), "fetched tile bytes match");
        assertTrue(okConn.followRedirectsExplicitlyDisabled, "redirects disabled on 200");
        assertTrue(!okConn.disconnected, "healthy drained 200 keeps connection alive for reuse");
    }

    private static void testBusyGuard(File root) throws Exception {
        CountDownLatch inFetch = new CountDownLatch(1);
        CountDownLatch releaseFetch = new CountDownLatch(1);
        CountDownLatch firstDone = new CountDownLatch(1);
        AtomicReference<OfflineMapsPolicy.Outcome> firstOutcome = new AtomicReference<>();

        OfflineMapsPolicy policy = newPolicy(
                root,
                (url, max, cancelled) -> {
                    inFetch.countDown();
                    try {
                        releaseFetch.await(5, TimeUnit.SECONDS);
                    } catch (InterruptedException ignored) {}
                    return PNG_TILE;
                },
                fixedNetwork(true, false));

        OfflineMapsPolicy.Bounds b = new OfflineMapsPolicy.Bounds(0, 0, 0, 0);
        OfflineMapsPolicy.DownloadRequest req = new OfflineMapsPolicy.DownloadRequest(
                "Busy Test", VALID_URL, "© Example", b, 0, 0, 1024, false);

        ExecutorService bg = Executors.newSingleThreadExecutor();
        try {
            policy.performDownload(req, "o1", bg, outcome -> {
                firstOutcome.set(outcome);
                firstDone.countDown();
            });
            assertTrue(inFetch.await(5, TimeUnit.SECONDS), "first download reached fetcher");

            OfflineMapsPolicy.Outcome busyList = runSingle(sink -> policy.performList("o2", DIRECT, sink));
            assertEq("failed", busyList.status, "overlapping list rejected as busy");
            assertEq("Another offline map operation is already running.", busyList.message, "busy message");

            releaseFetch.countDown();
            assertTrue(firstDone.await(5, TimeUnit.SECONDS), "first download completed");
            assertEq("completed", firstOutcome.get().status, "first download succeeded");
        } finally {
            bg.shutdownNow();
        }
    }

    private static void testCancelAfterCommitIsRefused(File root) {
        OfflineMapsPolicy policy = newPolicy(
                root,
                (url, max, cancelled) -> PNG_TILE,
                fixedNetwork(true, false),
                () -> 1_700_000_000_000L,
                () -> sequentialId(1));
        AtomicReference<Boolean> cancelResult = new AtomicReference<>();
        // A pause after the pack is renamed into place but before the task finishes must not
        // report the download as cancelled: the pack is already stored.
        policy.afterCommitForTests = () -> cancelResult.set(policy.cancel("o", "Cancelled."));

        OfflineMapsPolicy.Bounds b = new OfflineMapsPolicy.Bounds(0, 0, 0, 0);
        OfflineMapsPolicy.DownloadRequest req = new OfflineMapsPolicy.DownloadRequest(
                "Late Cancel", VALID_URL, "© Example", b, 0, 0, 1024, false);

        OfflineMapsPolicy.Outcome out = runSingle(sink -> policy.performDownload(req, "o", DIRECT, sink));
        assertEq(Boolean.FALSE, cancelResult.get(), "cancel after commit is refused");
        assertEq("completed", out.status, "cancel after commit keeps the completed result");
        assertEq(1, countPackEntries(root), "cancel after commit keeps the stored pack");
    }

    private static void testCancelAfterLastTilePreventsCommit(File root) {
        AtomicReference<OfflineMapsPolicy> ref = new AtomicReference<>();
        OfflineMapsPolicy policy = newPolicy(
                root,
                (url, max, cancelled) -> PNG_TILE,
                fixedNetwork(true, false),
                () -> {
                    // Cancel after the final tile has been written, right before metadata/commit.
                    ref.get().cancel("o", "Cancelled.");
                    return 1_700_000_000_000L;
                },
                () -> sequentialId(1));
        ref.set(policy);

        OfflineMapsPolicy.Bounds b = new OfflineMapsPolicy.Bounds(0, 0, 0, 0);
        OfflineMapsPolicy.DownloadRequest req = new OfflineMapsPolicy.DownloadRequest(
                "Late Cancel", VALID_URL, "© Example", b, 0, 0, 1024, false);

        OfflineMapsPolicy.Outcome out = runSingle(sink -> policy.performDownload(req, "o", DIRECT, sink));
        assertEq("cancelled", out.status, "post-last-tile cancel status");
        assertEq(0, countPackEntries(root), "post-last-tile cancel must NOT commit pack");
        assertEq(0, countTmpEntries(root), "post-last-tile cancel must delete tmp dir");
    }

    private static void testCommitTimeMaxPacksRecheck(File root) throws IOException {
        AtomicInteger idSeq = new AtomicInteger(0);
        OfflineMapsPolicy.Bounds b = new OfflineMapsPolicy.Bounds(0, 0, 0, 0);
        OfflineMapsPolicy seeder = newPolicy(
                root,
                (url, max, cancelled) -> PNG_TILE,
                fixedNetwork(true, false),
                () -> 1_700_000_000_000L + idSeq.get(),
                () -> sequentialId(idSeq.incrementAndGet()));
        for (int i = 1; i <= OfflineMapsPolicy.MAX_PACKS - 1; i++) {
            OfflineMapsPolicy.DownloadRequest r = new OfflineMapsPolicy.DownloadRequest(
                    "Pack " + i, VALID_URL, "© Example", b, 0, 0, 1024, false);
            assertEq("completed", runSingle(sink -> seeder.performDownload(r, "o", DIRECT, sink)).status, "seed " + i);
        }
        assertEq(OfflineMapsPolicy.MAX_PACKS - 1, countPackEntries(root), "7 packs seeded");

        // While download #8 is fetching its tile, another pack fills slot #8 on disk.
        OfflineMapsPolicy racing = newPolicy(
                root,
                (url, max, cancelled) -> {
                    writeSyntheticPack(root, sequentialId(99), "Concurrent Pack", "© Example",
                            0, 0, 0, 0, 0, 0, 1, PNG_TILE.length, true, 1_700_000_000_099L);
                    return PNG_TILE;
                },
                fixedNetwork(true, false),
                () -> 1_700_000_000_100L,
                () -> sequentialId(100));
        OfflineMapsPolicy.DownloadRequest eighth = new OfflineMapsPolicy.DownloadRequest(
                "Pack 8", VALID_URL, "© Example", b, 0, 0, 1024, false);
        OfflineMapsPolicy.Outcome outcome = runSingle(sink -> racing.performDownload(eighth, "o", DIRECT, sink));
        assertEq("failed", outcome.status, "commit-time MAX_PACKS recheck refuses 9th pack");
        assertEq(OfflineMapsPolicy.MAX_PACKS, countPackEntries(root), "exactly 8 packs on disk");
        assertEq(0, countTmpEntries(root), "refused pack cleans tmp dir");
    }

    private static void testReadMetadataIntegrity(File root) throws IOException {
        // Write 1 valid pack plus 9 tampered packs, each violating a distinct readMetadata guard.
        String validId = sequentialId(1);
        writeSyntheticPack(root, validId, "Valid Pack", "© Example", 0, 0, 0, 0, 0, 0, 1, 16, true, 1_700_000_000_001L);

        // 1. id != directory name
        writeSyntheticPackDir(root, sequentialId(2), sequentialId(200), "Bad ID", "© Example", 0, 0, 0, 0, 0, 0, 1, 16, true, 1000L);
        // 2. non-plain-text name (control char)
        writeSyntheticPack(root, sequentialId(3), "Bad\u0007Name", "© Example", 0, 0, 0, 0, 0, 0, 1, 16, true, 1000L);
        // 3. Unicode-whitespace-only name
        writeSyntheticPack(root, sequentialId(4), "\u00A0\u2003", "© Example", 0, 0, 0, 0, 0, 0, 1, 16, true, 1000L);
        // 4. non-plain-text attribution
        writeSyntheticPack(root, sequentialId(5), "Ok", "Bad\nAttr", 0, 0, 0, 0, 0, 0, 1, 16, true, 1000L);
        // 5. complete = false
        writeSyntheticPack(root, sequentialId(6), "Incomplete", "© Example", 0, 0, 0, 0, 0, 0, 1, 16, false, 1000L);
        // 6. wrong tileCount
        writeSyntheticPack(root, sequentialId(7), "Wrong Tiles", "© Example", 0, 0, 0, 0, 0, 0, 42, 16, true, 1000L);
        // 7. bytesStored == 0
        writeSyntheticPack(root, sequentialId(8), "Zero Bytes", "© Example", 0, 0, 0, 0, 0, 0, 1, 0, true, 1000L);
        // 8. bytesStored > MAX_PACK_BYTES
        writeSyntheticPack(root, sequentialId(9), "Huge Bytes", "© Example", 0, 0, 0, 0, 0, 0, 1, OfflineMapsPolicy.MAX_PACK_BYTES + 1, true, 1000L);
        // 9. createdAtMillis <= 0
        writeSyntheticPack(root, sequentialId(10), "Zero Time", "© Example", 0, 0, 0, 0, 0, 0, 1, 16, true, 0L);

        OfflineMapsPolicy policy = newPolicy(
                root, (url, max, cancelled) -> { throw new AssertionError("no network"); }, fixedNetwork(true, false));

        OfflineMapsPolicy.Outcome listed = runSingle(sink -> policy.performList("o", DIRECT, sink));
        assertEq("completed", listed.status, "list ignores tampered metadata");
        assertEq(1, listed.packs.size(), "only the single valid pack is returned");
        assertEq(validId, listed.packs.get(0).id, "valid pack returned");

        for (int i = 2; i <= 10; i++) {
            String badId = sequentialId(i);
            OfflineMapsPolicy.Outcome st = runSingle(sink -> policy.performStatus(badId, "o", DIRECT, sink));
            assertEq("completed", st.status, "status for tampered pack " + i);
            assertTrue(!st.found && st.pack == null, "tampered pack " + i + " must not be reported as found");
        }
    }

    private static void testSafeMessageAndPathSanitization(File root) {
        // safeMessage rejects ://, control chars, >512 bytes, and passes safe text.
        assertEq("fallback", OfflineMapsPolicy.safeMessage("Failed https://tiles.example.com/k?api_key=SECRET", "fallback"),
                ":// filtered");
        assertEq("fallback", OfflineMapsPolicy.safeMessage("Bad\u0007control", "fallback"), "control filtered");
        StringBuilder longMsg = new StringBuilder();
        for (int i = 0; i < 600; i++) longMsg.append('a');
        assertEq("fallback", OfflineMapsPolicy.safeMessage(longMsg.toString(), "fallback"), ">512 filtered");
        assertEq("Tile provider returned HTTP 404.",
                OfflineMapsPolicy.safeMessage("Tile provider returned HTTP 404.", "fallback"), "safe message kept");

        // Force a real tile-write IOException whose exception message contains the OS path and tile coords.
        String packId = sequentialId(55);
        OfflineMapsPolicy policy = newPolicy(
                root,
                (url, max, cancelled) -> {
                    // Create the target tile file path as a directory so FileOutputStream throws an OS-path IOException.
                    File collision = new File(root, packId + ".tmp/tiles/0/0/0.png");
                    assertTrue(collision.mkdirs(), "create directory at tile file path");
                    return PNG_TILE;
                },
                fixedNetwork(true, false),
                () -> 1_700_000_000_000L,
                () -> packId);

        OfflineMapsPolicy.Bounds b = new OfflineMapsPolicy.Bounds(0, 0, 0, 0);
        OfflineMapsPolicy.DownloadRequest req = new OfflineMapsPolicy.DownloadRequest(
                "IO Failure", VALID_URL, "© Example", b, 0, 0, 1024, false);

        OfflineMapsPolicy.Outcome out = runSingle(sink -> policy.performDownload(req, "o", DIRECT, sink));
        assertEq("failed", out.status, "tile-write IOException fails download");
        assertEq("Offline map download failed.", out.message, "fixed message returned on IOException");
        assertTrue(!out.message.contains(root.getName()), "outcome message must not contain root path");
        assertTrue(!out.message.contains(packId), "outcome message must not contain pack id/tmp path");
        assertTrue(!out.message.contains("tiles"), "outcome message must not contain tile path");
        assertTrue(!out.message.contains("0.png"), "outcome message must not contain tile coords");
        assertEq(0, countTmpEntries(root), "IOException cleans tmp dir");
    }

    private static void testDependencyExceptionUsesFixedMessage(File root) {
        OfflineMapsPolicy policy = newPolicy(
                root,
                (url, max, cancelled) -> {
                    throw new IllegalArgumentException("/data/private/tiles/0/0/0.png");
                },
                fixedNetwork(true, false));
        OfflineMapsPolicy.DownloadRequest req = new OfflineMapsPolicy.DownloadRequest(
                "Dependency Failure", VALID_URL, "Example", new OfflineMapsPolicy.Bounds(0, 0, 0, 0),
                0, 0, 1024, false);
        OfflineMapsPolicy.Outcome out = runSingle(sink -> policy.performDownload(req, "o", DIRECT, sink));
        assertEq("failed", out.status, "dependency exception fails download");
        assertEq("Offline map download failed.", out.message, "dependency exception uses fixed message");
        assertEq(0, countTmpEntries(root), "dependency exception cleans tmp dir");
    }

    private static void testInvalidPackIdTraversalRefused(File root) throws IOException {
        File nestedRoot = new File(root, "packs");
        assertTrue(nestedRoot.mkdirs(), "create nested packs root");
        File sibling = new File(root, "escape");
        assertTrue(sibling.mkdirs(), "create sibling escape dir");
        writeSyntheticPackDir(root, "escape", "../escape", "Secret", "© Example", 0, 0, 0, 0, 0, 0, 1, 16, true, 1000L);

        OfflineMapsPolicy policy = newPolicy(
                nestedRoot, (url, max, cancelled) -> { throw new AssertionError("no network"); }, fixedNetwork(true, false));

        OfflineMapsPolicy.Outcome st = runSingle(sink -> policy.performStatus("../escape", "o", DIRECT, sink));
        assertEq("failed", st.status, "traversal status refused");
        assertEq("Invalid packId.", st.message, "traversal status message");

        OfflineMapsPolicy.Outcome del = runSingle(sink -> policy.performDelete("../escape", "o", DIRECT, sink));
        assertEq("failed", del.status, "traversal delete refused");
        assertEq("Invalid packId.", del.message, "traversal delete message");
        assertTrue(sibling.isDirectory(), "traversal delete must not remove sibling directory");
    }

    private static void testConcurrentTileDownloadPool(File root) {
        AtomicInteger inFlight = new AtomicInteger(0);
        AtomicInteger peak = new AtomicInteger(0);
        CountDownLatch parallelReached = new CountDownLatch(2);
        OfflineMapsPolicy.TileFetcher fetcher = (url, max, cancelled) -> {
            int cur = inFlight.incrementAndGet();
            peak.accumulateAndGet(cur, Math::max);
            parallelReached.countDown();
            try {
                parallelReached.await(500, TimeUnit.MILLISECONDS);
            } catch (InterruptedException ignored) {
                Thread.currentThread().interrupt();
            } finally {
                inFlight.decrementAndGet();
            }
            return PNG_TILE;
        };
        OfflineMapsPolicy policy = newPolicy(
                root, fetcher, fixedNetwork(true, false), () -> 1_700_000_000_000L, () -> sequentialId(77));
        OfflineMapsPolicy.Bounds world = new OfflineMapsPolicy.Bounds(-85.0511, -180.0, 85.0511, 180.0);
        OfflineMapsPolicy.DownloadRequest req = new OfflineMapsPolicy.DownloadRequest(
                "Concurrent Pack", VALID_URL, "© Example", world, 0, 2, 1 << 20, false);

        OfflineMapsPolicy.Outcome out = runSingle(sink -> policy.performDownload(req, "o", DIRECT, sink));
        assertEq("completed", out.status, "concurrent download completed");
        assertEq(21, out.pack.tileCount, "21 tiles downloaded");
        assertEq(21L * PNG_TILE.length, out.pack.bytesStored, "exact byte total under concurrency");
        assertTrue(peak.get() >= 2 && peak.get() <= OfflineMapsPolicy.DOWNLOAD_CONCURRENCY,
                "expected bounded concurrency in [2.." + OfflineMapsPolicy.DOWNLOAD_CONCURRENCY + "], got " + peak.get());
    }

    private static void writeSyntheticPack(File root, String id, String name, String attribution,
            double south, double west, double north, double east,
            int minZoom, int maxZoom, int tileCount, long bytesStored,
            boolean complete, long createdAtMillis) throws IOException {
        writeSyntheticPackDir(root, id, id, name, attribution, south, west, north, east,
                minZoom, maxZoom, tileCount, bytesStored, complete, createdAtMillis);
    }

    private static void writeSyntheticPackDir(File root, String dirName, String idProp, String name, String attribution,
            double south, double west, double north, double east,
            int minZoom, int maxZoom, int tileCount, long bytesStored,
            boolean complete, long createdAtMillis) throws IOException {
        File dir = new File(root, dirName);
        if (!dir.isDirectory() && !dir.mkdirs()) {
            throw new IOException("mkdirs failed");
        }
        Properties props = new Properties();
        props.setProperty("id", idProp);
        props.setProperty("name", name);
        props.setProperty("attribution", attribution);
        props.setProperty("south", Double.toString(south));
        props.setProperty("west", Double.toString(west));
        props.setProperty("north", Double.toString(north));
        props.setProperty("east", Double.toString(east));
        props.setProperty("minZoom", Integer.toString(minZoom));
        props.setProperty("maxZoom", Integer.toString(maxZoom));
        props.setProperty("tileCount", Integer.toString(tileCount));
        props.setProperty("bytesStored", Long.toString(bytesStored));
        props.setProperty("complete", Boolean.toString(complete));
        props.setProperty("createdAtMillis", Long.toString(createdAtMillis));
        try (OutputStreamWriter writer = new OutputStreamWriter(
                new FileOutputStream(new File(dir, "pack.meta")), StandardCharsets.UTF_8)) {
            props.store(writer, null);
        }
    }

    @FunctionalInterface
    private interface ThrowingRunnable {
        void run() throws Exception;
    }

    private static <T extends Throwable> T expectException(Class<T> type, ThrowingRunnable work, String label) {
        try {
            work.run();
        } catch (Throwable error) {
            if (type.isInstance(error)) {
                return type.cast(error);
            }
            throw new AssertionError(label + ": expected " + type.getSimpleName() + ", got " + error, error);
        }
        throw new AssertionError(label + ": expected " + type.getSimpleName() + " but succeeded");
    }

    private static class FakeHttpsConnection extends HttpsURLConnection {
        final int statusCode;
        final long contentLength;
        final InputStream stream;
        boolean followRedirectsExplicitlyDisabled;
        boolean disconnected;

        FakeHttpsConnection(String rawUrl, int statusCode, long contentLength, InputStream stream) throws IOException {
            super(new URL(rawUrl));
            this.statusCode = statusCode;
            this.contentLength = contentLength;
            this.stream = stream;
        }

        @Override public void setInstanceFollowRedirects(boolean followRedirects) {
            super.setInstanceFollowRedirects(followRedirects);
            if (!followRedirects) {
                followRedirectsExplicitlyDisabled = true;
            }
        }

        @Override public int getResponseCode() { return statusCode; }
        @Override public long getContentLengthLong() { return contentLength; }
        @Override public InputStream getInputStream() { return stream; }
        @Override public void disconnect() { disconnected = true; }
        @Override public boolean usingProxy() { return false; }
        @Override public void connect() {}
        @Override public String getCipherSuite() { return ""; }
        @Override public Certificate[] getLocalCertificates() { return null; }
        @Override public Certificate[] getServerCertificates() { return null; }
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
