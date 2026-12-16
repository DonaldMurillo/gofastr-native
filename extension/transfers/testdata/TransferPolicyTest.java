package dev.gofastr.nativeui;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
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
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executor;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicLong;
import java.util.concurrent.atomic.AtomicReference;

/**
 * Controlled JVM tests exercising unmodified TransferPolicy.java across
 * downloads, If-Range representation validation, honest byte-0 upload retries,
 * HTTP redirect/header handling, concurrency & stale-generation fences,
 * symlink confinement, checkpoint reload validation, restart reconciliation,
 * and static validators.
 */
public final class TransferPolicyTest {
    private static final Executor DIRECT = Runnable::run;
    private static File testBaseDir;
    private static final String LAST_MODIFIED = "Wed, 21 Oct 2026 07:28:00 GMT";
    private static final String RESPONSE_DATE = "Wed, 21 Oct 2026 07:29:00 GMT";

    public static void main(String[] args) throws Exception {
        if (args.length > 0 && args[0] != null && !args[0].isEmpty()) {
            testBaseDir = new File(args[0]);
            if (!testBaseDir.exists() && !testBaseDir.mkdirs()) {
                throw new IOException("Could not create test base dir");
            }
        } else {
            testBaseDir = Files.createTempDirectory("xfer-policy-test-").toFile();
        }

        testFullDownloadWithSha256AndAtomicPromotion();
        testInterruptedDownloadRestartAndResume206WithIfRange();
        testDownloadSpliceAttack200OkAndMismatched206AndMissingValidator();
        testDownloadLastModifiedValidatorFallback();
        testDownloadContentRangeGuardsAndOverlongAndShortBody();
        testResumeWithUnknownRangeTotal();
        testDownloadAndUploadHttp4xxAnd429();
        testCrashWhileRunningReconcilesAllBranches();
        testCheckpointReloadValidationSkipsMalformedLines();
        testSha256MismatchDeletesPartAndSkipsDestination();
        testMaxBytesOverflowHeaderAndChunkedDeletesPart();
        testCancelStopsInFlightDeletesPartAndClearsHeaders();
        testInLoopCancelAndPauseChecks();
        testCleanupRemovesTerminalAndSweepsOrphanParts();
        testEightTransferCapAndSamePathConflicts();
        testSecurityValidationRefusalsAndStaticValidators();
        testMeteredNetworkPolicyEnforcement();
        testUpload503AfterFullBodyRestartsCleanlyFromZero();
        testUploadPauseAndTruncated2xxAndShaMismatch();
        testSymlinkConfinementForUploadsAndDownloads();
        testHttpChunkTransportRedirectsAndAllHeaderStripping();
        testConcurrencyAndAllStaleGenerationFences();
        testSingleSettlementAndTeardown();
        System.out.println("PASS: TransferPolicyTest");
    }

    private static byte[] sampleBytes(int size, int seed) {
        byte[] out = new byte[size];
        for (int i = 0; i < size; i++) {
            out[i] = (byte) ((i * 31 + seed) & 0xFF);
        }
        return out;
    }

    private static File tempRoot(String prefix) throws IOException {
        Path p = Files.createTempDirectory(testBaseDir.toPath(), prefix);
        return p.toFile();
    }

    private static final TransferPolicy.FileStorage STORAGE = new TransferPolicy.FileStorage() {
        @Override public void replace(File source, File target) throws IOException {
            TestFileMoves.replace(source.toPath(), target.toPath());
        }

        @Override public File realPath(File file) throws IOException {
            return file.toPath().toRealPath().toFile();
        }

        @Override public boolean isSymbolicLink(File file) {
            return Files.isSymbolicLink(file.toPath());
        }
    };

    private static void deleteTree(File f) {
        if (f == null || !f.exists()) return;
        if (f.isDirectory() && !Files.isSymbolicLink(f.toPath())) {
            File[] kids = f.listFiles();
            if (kids != null) {
                for (File k : kids) deleteTree(k);
            }
        }
        f.delete();
    }

    private static void assertTrue(boolean cond, String msg) {
        if (!cond) throw new AssertionError(msg);
    }

    private static void assertEquals(Object expected, Object actual, String msg) {
        if (expected == null ? actual != null : !expected.equals(actual)) {
            throw new AssertionError(msg + ": expected=" + expected + " actual=" + actual);
        }
    }

    private static void assertThrowsPolicy(ThrowingRunnable r, String msg) throws Exception {
        try {
            r.run();
        } catch (TransferPolicy.PolicyException expected) {
            return;
        }
        throw new AssertionError("Expected PolicyException: " + msg);
    }

    private static void assertThrowsIO(ThrowingRunnable r, String msg) throws Exception {
        try {
            r.run();
        } catch (IOException expected) {
            return;
        }
        throw new AssertionError("Expected IOException: " + msg);
    }

    @FunctionalInterface
    private interface ThrowingRunnable {
        void run() throws Exception;
    }

    private static InputStream failingPrefixStream(byte[] payload, int splitPoint) {
        return new InputStream() {
            int pos = 0;
            @Override
            public int read() throws IOException {
                if (pos >= splitPoint) throw new IOException("simulated network drop");
                return payload[pos++] & 0xFF;
            }
            @Override
            public int read(byte[] b, int off, int len) throws IOException {
                if (pos >= splitPoint) throw new IOException("simulated network drop");
                int take = Math.min(len, splitPoint - pos);
                System.arraycopy(payload, pos, b, off, take);
                pos += take;
                return take;
            }
        };
    }

    private static void testFullDownloadWithSha256AndAtomicPromotion() throws Exception {
        File root = tempRoot("xfer-full-");
        try {
            byte[] payload = sampleBytes(40_000, 7);
            String sha = TransferPolicy.sha256Bytes(payload);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    assertEquals(0L, rangeStart, "initial rangeStart");
                    assertEquals("", ifRange, "initial ifRange empty");
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"v1\"", null, null, url, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot snap = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD,
                "https://files.example.com/archive/full.bin",
                "nested/dir/full.bin",
                100_000L,
                sha,
                Collections.singletonMap("X-Client", "test"),
                false
            ));

            assertEquals(TransferPolicy.STATE_COMPLETED, snap.state, "completed state");
            assertEquals((long) payload.length, snap.bytesTransferred, "bytesTransferred");
            assertEquals((long) payload.length, snap.totalBytes, "totalBytes");
            assertEquals(sha, snap.sha256, "sha256");
            assertTrue(!snap.resumable, "completed transfer must not be resumable");
            assertTrue(!policy.stagingFileFor(snap.id).exists(), ".part file must be removed after promotion");

            File dest = policy.resolvePrivateFile("nested/dir/full.bin");
            assertTrue(dest.isFile(), "destination file must exist");
            assertTrue(Arrays.equals(payload, Files.readAllBytes(dest.toPath())), "destination bytes must match exactly");
        } finally {
            deleteTree(root);
        }
    }

    private static void testInterruptedDownloadRestartAndResume206WithIfRange() throws Exception {
        File root = tempRoot("xfer-resume206-");
        try {
            byte[] payload = sampleBytes(48_000, 13);
            String sha = TransferPolicy.sha256Bytes(payload);
            int splitPoint = 20_000;
            AtomicInteger calls = new AtomicInteger(0);
            AtomicLong seenResumeOffset = new AtomicLong(-1);
            AtomicReference<String> seenIfRange = new AtomicReference<>("");

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    int n = calls.incrementAndGet();
                    if (n == 1) {
                        assertEquals(0L, rangeStart, "first attempt offset");
                        return new TransferPolicy.DownloadResponse(
                            200, payload.length, null, "\"etag-48k\"", LAST_MODIFIED, RESPONSE_DATE, url,
                            failingPrefixStream(payload, splitPoint), null
                        );
                    }
                    seenResumeOffset.set(rangeStart);
                    seenIfRange.set(ifRange);
                    int start = (int) rangeStart;
                    byte[] tail = Arrays.copyOfRange(payload, start, payload.length);
                    String contentRange = "bytes " + start + "-" + (payload.length - 1) + "/" + payload.length;
                    return new TransferPolicy.DownloadResponse(206, tail.length, contentRange, "\"etag-48k\"", null, null, url, new ByteArrayInputStream(tail), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            // Run 1: interrupted mid-stream.
            TransferPolicy firstProcess = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot interrupted = firstProcess.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD,
                "https://files.example.com/big.bin",
                "big.bin",
                100_000L,
                sha,
                Collections.singletonMap("X-Trace", "abc"),
                false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, interrupted.state, "interrupted state");
            assertTrue(interrupted.resumable, "interrupted transfer must be resumable");
            assertEquals((long) splitPoint, interrupted.bytesTransferred, "partial bytes saved");
            assertTrue(firstProcess.stagingFileFor(interrupted.id).isFile(), ".part must exist");
            assertTrue(!firstProcess.resolvePrivateFile("big.bin").exists(), "destination must not exist yet");

            // Simulate process restart: new TransferPolicy instance on same rootDir.
            TransferPolicy restarted = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot reloaded = restarted.status(interrupted.id);
            assertEquals(TransferPolicy.STATE_PAUSED, reloaded.state, "reloaded state");
            assertEquals((long) splitPoint, reloaded.bytesTransferred, "reloaded offset");
            assertTrue(reloaded.resumable, "reloaded resumable");

            // Resume with HTTP 206 Partial Content + If-Range strong ETag.
            TransferPolicy.TransferSnapshot completed = restarted.resume(interrupted.id);
            assertEquals((long) splitPoint, seenResumeOffset.get(), "Range offset passed to transport");
            assertEquals("\"etag-48k\"", seenIfRange.get(), "If-Range strong ETag sent on resume");
            assertEquals(TransferPolicy.STATE_COMPLETED, completed.state, "resumed completion state");
            assertEquals((long) payload.length, completed.bytesTransferred, "final bytes");
            assertEquals(sha, completed.sha256, "verified sha256");
            assertTrue(!restarted.stagingFileFor(interrupted.id).exists(), ".part removed");
            assertTrue(Arrays.equals(payload, Files.readAllBytes(restarted.resolvePrivateFile("big.bin").toPath())), "byte-exact final file");
        } finally {
            deleteTree(root);
        }
    }

    private static void testDownloadSpliceAttack200OkAndMismatched206AndMissingValidator() throws Exception {
        // Case 1: 400 bytes of Version A ("v1") -> drop -> resume sends If-Range: "v1" -> server returns 200 OK with Version B -> pure Version B!
        File root1 = tempRoot("xfer-splice-200-");
        try {
            byte[] versionA = new byte[1000];
            Arrays.fill(versionA, (byte) 'A');
            byte[] versionB = new byte[1000];
            Arrays.fill(versionB, (byte) 'B');
            AtomicInteger calls = new AtomicInteger(0);
            AtomicReference<String> seenIfRange = new AtomicReference<>("");
            AtomicLong seenOffset = new AtomicLong(-1);

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    if (calls.incrementAndGet() == 1) {
                        return new TransferPolicy.DownloadResponse(200, versionA.length, null, "\"v1\"", null, null, url, failingPrefixStream(versionA, 400), null);
                    }
                    seenOffset.set(rangeStart);
                    seenIfRange.set(ifRange);
                    // Server sees If-Range: "v1" != "v2" and responds 200 OK with Version B.
                    return new TransferPolicy.DownloadResponse(200, versionB.length, null, "\"v2\"", null, null, url, new ByteArrayInputStream(versionB), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root1, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/ver.bin", "ver.bin", 5000L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused after 400 bytes of A");
            assertEquals(400L, paused.bytesTransferred, "400 bytes staged");

            TransferPolicy.TransferSnapshot done = policy.resume(paused.id);
            assertEquals(400L, seenOffset.get(), "resume requested offset 400");
            assertEquals("\"v1\"", seenIfRange.get(), "resume sent If-Range \"v1\"");
            assertEquals(TransferPolicy.STATE_COMPLETED, done.state, "completed with pure B");
            byte[] actual = Files.readAllBytes(policy.resolvePrivateFile("ver.bin").toPath());
            assertTrue(Arrays.equals(versionB, actual), "final file must be pure Version B, never 400A+600B");
        } finally {
            deleteTree(root1);
        }

        // Case 2: Buggy server ignores If-Range and returns 206 with mismatched ETag "v2" -> policy rejects 206, truncates .part, restarts from 0 -> pure Version B!
        File root2 = tempRoot("xfer-splice-206-");
        try {
            byte[] versionA = new byte[1000];
            Arrays.fill(versionA, (byte) 'A');
            byte[] versionB = new byte[1000];
            Arrays.fill(versionB, (byte) 'B');
            AtomicInteger calls = new AtomicInteger(0);
            List<Long> offsets = new ArrayList<>();

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    offsets.add(rangeStart);
                    int n = calls.incrementAndGet();
                    if (n == 1) {
                        return new TransferPolicy.DownloadResponse(200, versionA.length, null, "\"v1\"", null, null, url, failingPrefixStream(versionA, 400), null);
                    }
                    if (n == 2) {
                        assertEquals(400L, rangeStart, "first resume attempts offset 400");
                        assertEquals("\"v1\"", ifRange, "first resume sends If-Range \"v1\"");
                        // Buggy server returns 206 for Version B with mismatched ETag "v2"!
                        byte[] tailB = Arrays.copyOfRange(versionB, 400, 1000);
                        return new TransferPolicy.DownloadResponse(206, tailB.length, "bytes 400-999/1000", "\"v2\"", null, null, url, new ByteArrayInputStream(tailB), null);
                    }
                    // Restarted clean request from byte 0!
                    assertEquals(0L, rangeStart, "restarted request must be offset 0");
                    assertEquals("", ifRange, "restarted request must have empty If-Range");
                    return new TransferPolicy.DownloadResponse(200, versionB.length, null, "\"v2\"", null, null, url, new ByteArrayInputStream(versionB), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root2, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/ver206.bin", "ver206.bin", 5000L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused after 400A");

            TransferPolicy.TransferSnapshot done = policy.resume(paused.id);
            assertEquals(TransferPolicy.STATE_COMPLETED, done.state, "completed cleanly after restart");
            assertEquals(Arrays.asList(0L, 400L, 0L), offsets, "offset sequence 0 -> 400 (mismatched 206) -> 0");
            byte[] actual = Files.readAllBytes(policy.resolvePrivateFile("ver206.bin").toPath());
            assertTrue(Arrays.equals(versionB, actual), "final file must be pure Version B");
        } finally {
            deleteTree(root2);
        }

        // Case 2b: The 206 carries no ETag or Last-Modified, so the validator comparison has
        // nothing to reject. Its Content-Range total (900) differs from the checkpointed total
        // (1000): that alone must restart from byte 0 instead of splicing 400 A + 500 B.
        File root2b = tempRoot("xfer-splice-206-total-");
        try {
            byte[] versionA = new byte[1000];
            Arrays.fill(versionA, (byte) 'A');
            byte[] versionB = new byte[900];
            Arrays.fill(versionB, (byte) 'B');
            AtomicInteger calls = new AtomicInteger(0);
            List<Long> offsets = new ArrayList<>();

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    offsets.add(rangeStart);
                    int n = calls.incrementAndGet();
                    if (n == 1) {
                        return new TransferPolicy.DownloadResponse(200, versionA.length, null, "\"v1\"", null, null, url, failingPrefixStream(versionA, 400), null);
                    }
                    if (n == 2) {
                        assertEquals(400L, rangeStart, "resume attempts offset 400");
                        assertEquals("\"v1\"", ifRange, "resume sends If-Range \"v1\"");
                        byte[] tailB = Arrays.copyOfRange(versionB, 400, 900);
                        return new TransferPolicy.DownloadResponse(206, tailB.length, "bytes 400-899/900", null, null, null, url, new ByteArrayInputStream(tailB), null);
                    }
                    assertEquals(0L, rangeStart, "restarted request must be offset 0");
                    assertEquals("", ifRange, "restarted request must have empty If-Range");
                    return new TransferPolicy.DownloadResponse(200, versionB.length, null, null, null, null, url, new ByteArrayInputStream(versionB), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root2b, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/total206.bin", "total206.bin", 5000L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused after 400A");

            TransferPolicy.TransferSnapshot done = policy.resume(paused.id);
            assertEquals(Arrays.asList(0L, 400L, 0L), offsets, "offset sequence 0 -> 400 (206 with a different total) -> 0");
            assertEquals(TransferPolicy.STATE_COMPLETED, done.state, "completed cleanly after restart");
            byte[] actual = Files.readAllBytes(policy.resolvePrivateFile("total206.bin").toPath());
            assertTrue(Arrays.equals(versionB, actual), "final file must be pure Version B, not a splice");
        } finally {
            deleteTree(root2b);
        }

        // Case 2c: The stored validator is a Last-Modified date (no ETag; Date is 60 s later, so the
        // date counts as strong). A server that ignores If-Range returns a 206 with no ETag, a
        // different Last-Modified and the same total. Only the Last-Modified comparison can see the
        // change: it must restart from byte 0 instead of splicing 400 A + 600 B.
        File root2c = tempRoot("xfer-splice-206-lastmod-");
        try {
            byte[] versionA = new byte[1000];
            Arrays.fill(versionA, (byte) 'A');
            byte[] versionB = new byte[1000];
            Arrays.fill(versionB, (byte) 'B');
            String newLastModified = "Wed, 21 Oct 2026 09:00:00 GMT";
            String newDate = "Wed, 21 Oct 2026 09:05:00 GMT";
            AtomicInteger calls = new AtomicInteger(0);
            List<Long> offsets = new ArrayList<>();
            List<String> ifRanges = new ArrayList<>();

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    offsets.add(rangeStart);
                    ifRanges.add(ifRange);
                    int n = calls.incrementAndGet();
                    if (n == 1) {
                        return new TransferPolicy.DownloadResponse(200, versionA.length, null, null, LAST_MODIFIED, RESPONSE_DATE, url, failingPrefixStream(versionA, 400), null);
                    }
                    if (n == 2) {
                        byte[] tailB = Arrays.copyOfRange(versionB, 400, 1000);
                        return new TransferPolicy.DownloadResponse(206, tailB.length, "bytes 400-999/1000", null, newLastModified, newDate, url, new ByteArrayInputStream(tailB), null);
                    }
                    return new TransferPolicy.DownloadResponse(200, versionB.length, null, null, newLastModified, newDate, url, new ByteArrayInputStream(versionB), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root2c, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/lastmod206.bin", "lastmod206.bin", 5000L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused after 400A");
            assertEquals(400L, paused.bytesTransferred, "400 bytes staged");

            TransferPolicy.TransferSnapshot done = policy.resume(paused.id);
            assertEquals(Arrays.asList(0L, 400L, 0L), offsets, "offset sequence 0 -> 400 (206 with a different Last-Modified) -> 0");
            assertEquals(Arrays.asList("", LAST_MODIFIED, ""), ifRanges, "If-Range: none, stored Last-Modified, none after restart");
            assertEquals(TransferPolicy.STATE_COMPLETED, done.state, "completed cleanly after restart");
            byte[] actual = Files.readAllBytes(policy.resolvePrivateFile("lastmod206.bin").toPath());
            assertTrue(Arrays.equals(versionB, actual), "final file must be pure Version B, not 400 A + 600 B");
        } finally {
            deleteTree(root2c);
        }

        // Case 2d: The whole known total (1000 bytes, strong ETag) is staged, but the connection
        // drops before end of stream, so the transfer pauses at 1000/1000. Resume must restart from
        // byte 0 without If-Range instead of asking for a range that starts at the end of the file.
        File root2d = tempRoot("xfer-staged-full-");
        try {
            byte[] payload = sampleBytes(1000, 11);
            AtomicInteger calls = new AtomicInteger(0);
            List<Long> offsets = new ArrayList<>();
            List<String> ifRanges = new ArrayList<>();

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    offsets.add(rangeStart);
                    ifRanges.add(ifRange);
                    if (calls.incrementAndGet() == 1) {
                        return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"full\"", null, null, url, failingPrefixStream(payload, payload.length), null);
                    }
                    if (rangeStart > 0) {
                        // A range that starts at the end of the representation is unsatisfiable.
                        return new TransferPolicy.DownloadResponse(416, 0, "bytes */1000", "\"full\"", null, null, url, new ByteArrayInputStream(new byte[0]), null);
                    }
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"full\"", null, null, url, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root2d, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/staged.bin", "staged.bin", 5000L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused with the whole body staged");
            assertEquals(1000L, paused.bytesTransferred, "1000 bytes staged");
            assertEquals(1000L, paused.totalBytes, "known total checkpointed");

            TransferPolicy.TransferSnapshot done = policy.resume(paused.id);
            assertEquals(Arrays.asList(0L, 0L), offsets, "fully staged resume restarts from 0");
            assertEquals(Arrays.asList("", ""), ifRanges, "restart sends no If-Range");
            assertEquals(TransferPolicy.STATE_COMPLETED, done.state, "completed after restart");
            assertTrue(Arrays.equals(payload, Files.readAllBytes(policy.resolvePrivateFile("staged.bin").toPath())), "byte-exact final file");
        } finally {
            deleteTree(root2d);
        }

        // Case 3: Missing validator (and weak ETag W/"v1" with no Last-Modified) forces restart from byte 0 on resume!
        File root3 = tempRoot("xfer-novalidator-");
        try {
            byte[] versionA = new byte[1000];
            Arrays.fill(versionA, (byte) 'A');
            byte[] versionB = new byte[1000];
            Arrays.fill(versionB, (byte) 'B');

            for (String firstEtag : Arrays.asList(null, "W/\"weak-v1\"")) {
                AtomicInteger calls = new AtomicInteger(0);
                AtomicLong resumeOffset = new AtomicLong(-1);
                AtomicReference<String> resumeIfRange = new AtomicReference<>("unset");

                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override
                    public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                        if (calls.incrementAndGet() == 1) {
                            return new TransferPolicy.DownloadResponse(200, versionA.length, null, firstEtag, null, null, url, failingPrefixStream(versionA, 400), null);
                        }
                        resumeOffset.set(rangeStart);
                        resumeIfRange.set(ifRange);
                        return new TransferPolicy.DownloadResponse(200, versionB.length, null, null, null, null, url, new ByteArrayInputStream(versionB), null);
                    }
                    @Override
                    public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                        throw new AssertionError("unexpected upload");
                    }
                };

                File subRoot = new File(root3, firstEtag == null ? "none" : "weak");
                TransferPolicy policy = new TransferPolicy(subRoot, transport, null, DIRECT, STORAGE);
                TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                    TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/noval.bin", "noval.bin", 5000L, "", null, false
                ));
                assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused without validator");

                TransferPolicy.TransferSnapshot done = policy.resume(paused.id);
                assertEquals(0L, resumeOffset.get(), "missing/weak validator must force restart from offset 0");
                assertEquals("", resumeIfRange.get(), "missing/weak validator sends empty If-Range");
                assertEquals(TransferPolicy.STATE_COMPLETED, done.state, "completed after restart from 0");
                assertTrue(Arrays.equals(versionB, Files.readAllBytes(policy.resolvePrivateFile("noval.bin").toPath())), "pure Version B");
            }
        } finally {
            deleteTree(root3);
        }
    }

    private static void testDownloadLastModifiedValidatorFallback() throws Exception {
        File root = tempRoot("xfer-lastmod-");
        try {
            byte[] payload = sampleBytes(2000, 41);
            AtomicInteger calls = new AtomicInteger(0);
            AtomicReference<String> seenIfRange = new AtomicReference<>("");

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    if (calls.incrementAndGet() == 1) {
                        return new TransferPolicy.DownloadResponse(200, payload.length, null, null, LAST_MODIFIED, RESPONSE_DATE, url, failingPrefixStream(payload, 800), null);
                    }
                    seenIfRange.set(ifRange);
                    byte[] tail = Arrays.copyOfRange(payload, 800, payload.length);
                    return new TransferPolicy.DownloadResponse(206, tail.length, "bytes 800-1999/2000", null, LAST_MODIFIED, RESPONSE_DATE, url, new ByteArrayInputStream(tail), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/lm.bin", "lm.bin", 5000L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused with Last-Modified");

            TransferPolicy.TransferSnapshot done = policy.resume(paused.id);
            assertEquals(LAST_MODIFIED, seenIfRange.get(), "If-Range used Last-Modified fallback");
            assertEquals(TransferPolicy.STATE_COMPLETED, done.state, "completed with Last-Modified 206");
            assertTrue(Arrays.equals(payload, Files.readAllBytes(policy.resolvePrivateFile("lm.bin").toPath())), "exact payload");
        } finally {
            deleteTree(root);
        }
    }

    private static void testDownloadContentRangeGuardsAndOverlongAndShortBody() throws Exception {
        File root = tempRoot("xfer-range-guards-");
        try {
            byte[] payload = sampleBytes(1000, 11);

            // 1. Wrong Content-Range start offset on 206 -> fails & deletes .part.
            {
                AtomicInteger calls = new AtomicInteger(0);
                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override
                    public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                        if (calls.incrementAndGet() == 1) {
                            return new TransferPolicy.DownloadResponse(200, 1000, null, "\"v1\"", null, null, url, failingPrefixStream(payload, 400), null);
                        }
                        return new TransferPolicy.DownloadResponse(206, 600, "bytes 100-699/1000", "\"v1\"", null, null, url, new ByteArrayInputStream(new byte[600]), null);
                    }
                    @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
                };
                TransferPolicy p = new TransferPolicy(new File(root, "badstart"), transport, null, DIRECT, STORAGE);
                TransferPolicy.TransferSnapshot s = p.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/a.bin", "a.bin", 5000L, "", null, false));
                TransferPolicy.TransferSnapshot res = p.resume(s.id);
                assertEquals(TransferPolicy.STATE_FAILED, res.state, "mismatched Content-Range start must fail");
                assertTrue(!p.stagingFileFor(s.id).exists(), ".part deleted on bad Content-Range start");
            }

            // 1b. Wrong start with no Content-Length and no earlier total: the range end and its
            // total line up with the staged prefix, so only the start check stops a splice.
            {
                AtomicInteger calls = new AtomicInteger(0);
                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override
                    public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                        if (calls.incrementAndGet() == 1) {
                            return new TransferPolicy.DownloadResponse(200, -1L, null, "\"v1\"", null, null, url, failingPrefixStream(payload, 400), null);
                        }
                        assertEquals(400L, rangeStart, "resume asks for the staged offset");
                        return new TransferPolicy.DownloadResponse(206, -1L, "bytes 300-899/900", "\"v1\"", null, null, url, new ByteArrayInputStream(payload, 300, 500), null);
                    }
                    @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
                };
                TransferPolicy p = new TransferPolicy(new File(root, "badstart-unknown"), transport, null, DIRECT, STORAGE);
                TransferPolicy.TransferSnapshot s = p.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/b.bin", "b.bin", 5000L, "", null, false));
                assertEquals(TransferPolicy.STATE_PAUSED, s.state, "prefix staged before resume");
                TransferPolicy.TransferSnapshot res = p.resume(s.id);
                assertEquals(TransferPolicy.STATE_FAILED, res.state, "206 starting before the staged offset must fail");
                assertTrue(!p.resolvePrivateFile("b.bin").exists(), "misaligned 206 must not promote");
                assertTrue(!p.stagingFileFor(s.id).exists(), ".part deleted on misaligned 206");
            }

            // 2. Short body on 200 OK (Content-Length: 1000, clean EOF at 400, no checksum) -> must PAUSE, not promote!
            {
                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override
                    public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                        return new TransferPolicy.DownloadResponse(200, 1000, null, "\"v1\"", null, null, url, new ByteArrayInputStream(Arrays.copyOf(payload, 400)), null);
                    }
                    @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
                };
                TransferPolicy p = new TransferPolicy(new File(root, "shortbody"), transport, null, DIRECT, STORAGE);
                TransferPolicy.TransferSnapshot s = p.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/short.bin", "short.bin", 5000L, "", null, false));
                assertEquals(TransferPolicy.STATE_PAUSED, s.state, "truncated stream must pause, not complete");
                assertEquals(400L, s.bytesTransferred, "400 bytes staged");
                assertTrue(!p.resolvePrivateFile("short.bin").exists(), "truncated download must never promote");
            }

            // 3. Over-long body beyond declared Content-Range total (total 1000, streams 700 after 400 = 1100 <= maxBytes 5000) -> fails!
            {
                AtomicInteger calls = new AtomicInteger(0);
                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override
                    public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                        if (calls.incrementAndGet() == 1) {
                            return new TransferPolicy.DownloadResponse(200, 1000, null, "\"v1\"", null, null, url, failingPrefixStream(payload, 400), null);
                        }
                        return new TransferPolicy.DownloadResponse(206, 600, "bytes 400-999/1000", "\"v1\"", null, null, url, new ByteArrayInputStream(new byte[700]), null);
                    }
                    @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
                };
                TransferPolicy p = new TransferPolicy(new File(root, "overlong206"), transport, null, DIRECT, STORAGE);
                TransferPolicy.TransferSnapshot s = p.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/over206.bin", "over206.bin", 5000L, "", null, false));
                TransferPolicy.TransferSnapshot res = p.resume(s.id);
                assertEquals(TransferPolicy.STATE_FAILED, res.state, "over-long 206 body must fail");
                assertTrue(!p.stagingFileFor(s.id).exists(), ".part deleted on over-long 206");
                assertTrue(!p.resolvePrivateFile("over206.bin").exists(), "over-long 206 must not promote");
            }

            // 4. Over-long body on 200 OK (Content-Length 500, streams 600 <= maxBytes 5000) -> fails!
            {
                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override
                    public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                        return new TransferPolicy.DownloadResponse(200, 500, null, "\"v1\"", null, null, url, new ByteArrayInputStream(new byte[600]), null);
                    }
                    @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
                };
                TransferPolicy p = new TransferPolicy(new File(root, "overlong200"), transport, null, DIRECT, STORAGE);
                TransferPolicy.TransferSnapshot s = p.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/over200.bin", "over200.bin", 5000L, "", null, false));
                assertEquals(TransferPolicy.STATE_FAILED, s.state, "over-long 200 body must fail");
                assertTrue(!p.resolvePrivateFile("over200.bin").exists(), "over-long 200 must not promote");
            }

            // 5. Bounds on resumed ranges and consistency with Content-Length.
            for (String rangeHeader : Arrays.asList("bytes 400-499/6000", "bytes 400-5999/*", "bytes 400-499/*", "bytes 400-9223372036854775807/*")) {
                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override
                    public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                        if (rangeStart == 0) {
                            return new TransferPolicy.DownloadResponse(200, -1, null, "\"v1\"", null, null, url, failingPrefixStream(payload, 400), null);
                        }
                        long cl = "bytes 400-499/*".equals(rangeHeader) ? 101L : -1L;
                        return new TransferPolicy.DownloadResponse(206, cl, rangeHeader, "\"v1\"", null, null, url, new ByteArrayInputStream(new byte[100]), null);
                    }
                    @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
                };
                TransferPolicy p = new TransferPolicy(new File(root, "max-" + rangeHeader.hashCode()), transport, null, DIRECT, STORAGE);
                TransferPolicy.TransferSnapshot s = p.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/max.bin", "max.bin", 5000L, "", null, false));
                assertEquals(TransferPolicy.STATE_PAUSED, s.state, "prefix staged before resume");
                assertEquals(TransferPolicy.STATE_FAILED, p.resume(s.id).state, "invalid 206 fails: " + rangeHeader);
            }
        } finally {
            deleteTree(root);
        }
    }

    private static void testResumeWithUnknownRangeTotal() throws Exception {
        File root = tempRoot("xfer-unknown-range-");
        try {
            byte[] payload = sampleBytes(1000, 47);
            for (long initialTotal : new long[]{1000L, -1L}) {
                for (int resumedBytes : new int[]{200, 600}) {
                    TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                        @Override
                        public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long offset, String ifRange, String resource) {
                            if (offset == 0) {
                                return new TransferPolicy.DownloadResponse(
                                    200, initialTotal, null, "\"v1\"", null, null, url, failingPrefixStream(payload, 400), null
                                );
                            }
                            assertEquals(400L, offset, "staged offset");
                            assertEquals("\"v1\"", ifRange, "matching strong validator");
                            return new TransferPolicy.DownloadResponse(
                                206, -1L, "bytes 400-999/*", "\"v1\"", null, null, url,
                                new ByteArrayInputStream(payload, 400, resumedBytes), null
                            );
                        }
                        @Override
                        public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) {
                            throw new AssertionError();
                        }
                    };
                    File caseDir = new File(root, initialTotal + "-" + resumedBytes);
                    TransferPolicy policy = new TransferPolicy(caseDir, transport, null, DIRECT, STORAGE);
                    TransferPolicy.TransferSnapshot initial = policy.enqueue(new TransferPolicy.TransferRequest(
                        "download", "https://files.example.com/range", "file.bin", 4096, "", null, false
                    ));
                    assertEquals(TransferPolicy.STATE_PAUSED, initial.state, "prefix staged before resume");
                    TransferPolicy.TransferSnapshot resumed = policy.resume(initial.id);
                    boolean complete = initialTotal == 1000 && resumedBytes == 600;
                    assertEquals(complete ? TransferPolicy.STATE_COMPLETED : TransferPolicy.STATE_PAUSED, resumed.state, "promotion requires exact range and known total");
                    assertEquals(Math.max(0L, initialTotal), resumed.totalBytes, "unknown range total preserves the checkpoint total");
                    assertEquals(400L + resumedBytes, resumed.bytesTransferred, "confirmed prefix length");
                    assertEquals(complete, policy.resolvePrivateFile("file.bin").exists(), "destination exists only after proven completion");
                }
            }
        } finally {
            deleteTree(root);
        }
    }

    private static void testDownloadAndUploadHttp4xxAnd429() throws Exception {
        File root = tempRoot("xfer-4xx-");
        try {
            AtomicInteger statusToReturn = new AtomicInteger(404);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    return new TransferPolicy.DownloadResponse(statusToReturn.get(), 0, null, null, null, null, url, new ByteArrayInputStream(new byte[0]), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    return new TransferPolicy.UploadResponse(statusToReturn.get(), 0L);
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            File src = policy.resolvePrivateFile("up.bin");
            Files.write(src.toPath(), sampleBytes(256, 2));

            // Download 404 -> failed, non-resumable
            statusToReturn.set(404);
            TransferPolicy.TransferSnapshot d404 = policy.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/missing.bin", "missing.bin", 1024L, "", null, false));
            assertEquals(TransferPolicy.STATE_FAILED, d404.state, "download 404 fails");
            assertTrue(!d404.resumable, "download 404 not resumable");
            assertTrue(d404.error.contains("404"), "download 404 error code");

            // Upload 403 -> failed, non-resumable
            statusToReturn.set(403);
            TransferPolicy.TransferSnapshot u403 = policy.enqueue(new TransferPolicy.TransferRequest("upload", "https://files.example.com/up", "up.bin", 1024L, "", null, false));
            assertEquals(TransferPolicy.STATE_FAILED, u403.state, "upload 403 fails");
            assertTrue(!u403.resumable, "upload 403 not resumable");
            assertTrue(u403.error.contains("403"), "upload 403 error code");

            // Download 429 -> paused (transient)
            statusToReturn.set(429);
            TransferPolicy.TransferSnapshot d429 = policy.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/rate.bin", "rate.bin", 1024L, "", null, false));
            assertEquals(TransferPolicy.STATE_PAUSED, d429.state, "download 429 pauses");
            assertTrue(d429.resumable, "download 429 resumable");

            // Upload 429 -> paused with bytesTransferred=0
            TransferPolicy.TransferSnapshot u429 = policy.enqueue(new TransferPolicy.TransferRequest("upload", "https://files.example.com/up429", "up.bin", 1024L, "", null, false));
            assertEquals(TransferPolicy.STATE_PAUSED, u429.state, "upload 429 pauses");
            assertEquals(0L, u429.bytesTransferred, "upload 429 resets bytesTransferred to 0");
        } finally {
            deleteTree(root);
        }
    }

    private static void testCrashWhileRunningReconcilesAllBranches() throws Exception {
        File root = tempRoot("xfer-crash-");
        try {
            byte[] payload = sampleBytes(10_000, 21);
            String sha = TransferPolicy.sha256Bytes(payload);
            String okId = "xfer-11111111111111111111111111111111";
            String oversizedId = "xfer-22222222222222222222222222222222";
            String missingZeroId = "xfer-33333333333333333333333333333333";
            String missingNonZeroId = "xfer-44444444444444444444444444444444";
            String uploadOkId = "xfer-55555555555555555555555555555555";
            String uploadMissingId = "xfer-66666666666666666666666666666666";
            String terminalPartId = "xfer-77777777777777777777777777777777";

            File staging = new File(root, "staging");
            File files = new File(root, "files");
            assertTrue(staging.mkdirs() && files.mkdirs(), "create dirs");

            Files.write(new File(staging, okId + ".part").toPath(), Arrays.copyOf(payload, 4000));
            File badPart = new File(staging, oversizedId + ".part");
            Files.write(badPart.toPath(), new byte[2000]);
            File terminalPart = new File(staging, terminalPartId + ".part");
            Files.write(terminalPart.toPath(), new byte[128]);
            Files.write(new File(files, "upok.bin").toPath(), sampleBytes(512, 9));

            String manifest = "GOFASTR_TRANSFERS_V1\n"
                + okId + "\tdownload\thttps://files.example.com/ok.bin\tok.bin\t20000\t" + sha + "\tfalse\trunning\t4000\t10000\ttrue\t\t\t\t\"etag-ok\"\t"
                + TransferPolicy.downloadResourceKey("https://files.example.com/ok.bin") + "\n"
                + oversizedId + "\tdownload\thttps://files.example.com/bad.bin\tbad.bin\t1024\t\tfalse\trunning\t500\t1024\ttrue\t\t\t\t\"etag-bad\"\n"
                + missingZeroId + "\tdownload\thttps://files.example.com/z.bin\tz.bin\t4096\t\tfalse\tqueued\t0\t0\ttrue\t\t\t\t\n"
                + missingNonZeroId + "\tdownload\thttps://files.example.com/m.bin\tm.bin\t4096\t\tfalse\trunning\t500\t4096\ttrue\t\t\t\t\"etag-m\"\n"
                + uploadOkId + "\tupload\thttps://files.example.com/u1\tupok.bin\t4096\t\tfalse\trunning\t256\t512\ttrue\t\t\t\t\n"
                + uploadMissingId + "\tupload\thttps://files.example.com/u2\tupmissing.bin\t4096\t\tfalse\trunning\t0\t512\ttrue\t\t\t\t\n"
                + terminalPartId + "\tdownload\thttps://files.example.com/done.bin\tdone.bin\t4096\t\tfalse\tcompleted\t128\t128\ttrue\t" + sha + "\tstale error\t\t\n";
            Files.write(new File(root, "checkpoints.dat").toPath(), manifest.getBytes(StandardCharsets.UTF_8));

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    assertEquals(4000L, rangeStart, "crash recovery resume offset");
                    assertEquals("\"etag-ok\"", ifRange, "crash recovery If-Range validator persisted");
                    byte[] tail = Arrays.copyOfRange(payload, 4000, payload.length);
                    return new TransferPolicy.DownloadResponse(206, tail.length, "bytes 4000-9999/10000", "\"etag-ok\"", null, null, url, new ByteArrayInputStream(tail), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot okSnap = policy.status(okId);
            assertEquals(TransferPolicy.STATE_PAUSED, okSnap.state, "running with valid .part becomes paused");
            assertEquals(4000L, okSnap.bytesTransferred, "reconciled partial bytes");
            assertTrue(okSnap.resumable, "resumable after crash");

            TransferPolicy.TransferSnapshot badSnap = policy.status(oversizedId);
            assertEquals(TransferPolicy.STATE_FAILED, badSnap.state, "running with oversized .part becomes failed");
            assertTrue(!badSnap.resumable, "failed not resumable");
            assertTrue(!badPart.exists(), "oversized .part deleted on restart");

            TransferPolicy.TransferSnapshot zeroSnap = policy.status(missingZeroId);
            assertEquals(TransferPolicy.STATE_PAUSED, zeroSnap.state, "queued with 0 bytes and no .part becomes paused");
            assertTrue(zeroSnap.resumable, "zeroSnap resumable");

            TransferPolicy.TransferSnapshot missSnap = policy.status(missingNonZeroId);
            assertEquals(TransferPolicy.STATE_FAILED, missSnap.state, "running with missing .part and >0 bytes becomes failed");
            assertTrue(!missSnap.resumable, "missSnap not resumable");

            TransferPolicy.TransferSnapshot upOkSnap = policy.status(uploadOkId);
            assertEquals(TransferPolicy.STATE_PAUSED, upOkSnap.state, "running upload with valid source becomes paused");
            assertEquals(0L, upOkSnap.bytesTransferred, "reconciled upload resets bytesTransferred to 0");
            assertEquals(512L, upOkSnap.totalBytes, "reconciled upload totalBytes");

            TransferPolicy.TransferSnapshot upMissSnap = policy.status(uploadMissingId);
            assertEquals(TransferPolicy.STATE_FAILED, upMissSnap.state, "running upload with missing source fails");
            assertTrue(!upMissSnap.resumable, "upMissSnap not resumable");

            TransferPolicy.TransferSnapshot termSnap = policy.status(terminalPartId);
            assertEquals(TransferPolicy.STATE_COMPLETED, termSnap.state, "terminal stays completed");
            assertTrue(!termSnap.resumable, "terminal resumable forced false");
            assertEquals("", termSnap.error, "completed error cleared");
            assertTrue(!terminalPart.exists(), "terminal leftover .part deleted");

            TransferPolicy.TransferSnapshot finished = policy.resume(okId);
            assertEquals(TransferPolicy.STATE_COMPLETED, finished.state, "resumed after crash");
            assertTrue(Arrays.equals(payload, Files.readAllBytes(policy.resolvePrivateFile("ok.bin").toPath())), "exact bytes after crash resume");
        } finally {
            deleteTree(root);
        }
    }

    private static void testCheckpointReloadValidationSkipsMalformedLines() throws Exception {
        File root = tempRoot("xfer-reload-val-");
        try {
            File staging = new File(root, "staging");
            File files = new File(root, "files");
            assertTrue(staging.mkdirs() && files.mkdirs(), "create dirs");

            String validId = "xfer-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
            String manifest = "GOFASTR_TRANSFERS_V1\n"
                // Wrong field count (14 instead of 15)
                + "xfer-11111111111111111111111111111111\tdownload\thttps://files.example.com/a\ta.bin\t1024\t\tfalse\tpaused\t0\t0\ttrue\t\t\t\n"
                // Bad transferId
                + "bad-id\tdownload\thttps://files.example.com/a\ta.bin\t1024\t\tfalse\tpaused\t0\t0\ttrue\t\t\t\t\n"
                // Bad direction
                + "xfer-11111111111111111111111111111112\tsync\thttps://files.example.com/a\ta.bin\t1024\t\tfalse\tpaused\t0\t0\ttrue\t\t\t\t\n"
                // Bad URL (http://)
                + "xfer-11111111111111111111111111111113\tdownload\thttp://files.example.com/a\ta.bin\t1024\t\tfalse\tpaused\t0\t0\ttrue\t\t\t\t\n"
                // Bad localPath (traversal)
                + "xfer-11111111111111111111111111111114\tdownload\thttps://files.example.com/a\t../escape.bin\t1024\t\tfalse\tpaused\t0\t0\ttrue\t\t\t\t\n"
                // Bad maxBytes (0)
                + "xfer-11111111111111111111111111111115\tdownload\thttps://files.example.com/a\ta.bin\t0\t\tfalse\tpaused\t0\t0\ttrue\t\t\t\t\n"
                // Bad expectedSha256
                + "xfer-11111111111111111111111111111116\tdownload\thttps://files.example.com/a\ta.bin\t1024\tBADSHA\tfalse\tpaused\t0\t0\ttrue\t\t\t\t\n"
                // Bad state
                + "xfer-11111111111111111111111111111117\tdownload\thttps://files.example.com/a\ta.bin\t1024\t\tfalse\tstalled\t0\t0\ttrue\t\t\t\t\n"
                // Forbidden header in persisted headers
                + "xfer-11111111111111111111111111111118\tdownload\thttps://files.example.com/a\ta.bin\t1024\t\tfalse\tpaused\t0\t0\ttrue\t\t\tHost=evil.com\t\n"
                // Corrupt header entry (no '=')
                + "xfer-11111111111111111111111111111119\tdownload\thttps://files.example.com/a\ta.bin\t1024\t\tfalse\tpaused\t0\t0\ttrue\t\t\tCorruptHeader\t\n"
                // Invalid validator (weak ETag)
                + "xfer-1111111111111111111111111111111a\tdownload\thttps://files.example.com/a\ta.bin\t1024\t\tfalse\tpaused\t0\t0\ttrue\t\t\t\tW/\"weak\"\t"
                + TransferPolicy.downloadResourceKey("https://files.example.com/a") + "\n"
                // Corrupt percent encoding
                + "xfer-1111111111111111111111111111111b\tdownload\thttps://files.example.com/a\ta%ZZ.bin\t1024\t\tfalse\tpaused\t0\t0\ttrue\t\t\t\t\n"
                // Valid line
                + validId + "\tdownload\thttps://files.example.com/good.bin\tgood.bin\t1024\t\tfalse\tpaused\t0\t0\ttrue\t\t\tX-Good=1\t\"good\"\n";
            Files.write(new File(root, "checkpoints.dat").toPath(), manifest.getBytes(StandardCharsets.UTF_8));

            TransferPolicy.ChunkTransport noop = new TransferPolicy.ChunkTransport() {
                @Override public TransferPolicy.DownloadResponse openDownload(String u, Map<String, String> h, long r, String i, String key) { throw new AssertionError(); }
                @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
            };
            TransferPolicy policy = new TransferPolicy(root, noop, null, DIRECT, STORAGE);
            List<TransferPolicy.TransferSnapshot> loaded = policy.list();
            assertEquals(1, loaded.size(), "only the single valid checkpoint record should load");
            assertEquals(validId, loaded.get(0).id, "valid record id");
        } finally {
            deleteTree(root);
        }
    }

    private static void testSha256MismatchDeletesPartAndSkipsDestination() throws Exception {
        File root = tempRoot("xfer-badsha-");
        try {
            byte[] payload = sampleBytes(4096, 55);
            String wrongSha = "0000000000000000000000000000000000000000000000000000000000000000";
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"v1\"", null, null, url, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot snap = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/corrupt.bin", "corrupt.bin", 10_000L, wrongSha, null, false
            ));
            assertEquals(TransferPolicy.STATE_FAILED, snap.state, "mismatch fails");
            assertTrue(!snap.resumable, "mismatch not resumable");
            assertTrue(snap.error.contains("SHA-256"), "error mentions SHA-256");
            assertTrue(!policy.stagingFileFor(snap.id).exists(), ".part deleted on checksum mismatch");
            assertTrue(!policy.resolvePrivateFile("corrupt.bin").exists(), "destination never written on mismatch");
        } finally {
            deleteTree(root);
        }
    }

    private static void testMaxBytesOverflowHeaderAndChunkedDeletesPart() throws Exception {
        File root = tempRoot("xfer-overflow-");
        try {
            byte[] bigPayload = sampleBytes(8192, 99);
            AtomicInteger mode = new AtomicInteger(0);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    if (mode.get() == 0) {
                        return new TransferPolicy.DownloadResponse(200, bigPayload.length, null, "\"v1\"", null, null, url, new ByteArrayInputStream(bigPayload), null);
                    }
                    return new TransferPolicy.DownloadResponse(200, -1L, null, "\"v1\"", null, null, url, new ByteArrayInputStream(bigPayload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);

            TransferPolicy.TransferSnapshot s1 = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/over1.bin", "over1.bin", 4096L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_FAILED, s1.state, "header overflow fails");
            assertTrue(!policy.stagingFileFor(s1.id).exists(), "header overflow deletes .part");
            assertTrue(!policy.resolvePrivateFile("over1.bin").exists(), "header overflow does not write destination");

            mode.set(1);
            TransferPolicy.TransferSnapshot s2 = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/over2.bin", "over2.bin", 4096L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_FAILED, s2.state, "stream overflow fails");
            assertTrue(!policy.stagingFileFor(s2.id).exists(), "stream overflow deletes .part");
            assertTrue(!policy.resolvePrivateFile("over2.bin").exists(), "stream overflow does not write destination");
        } finally {
            deleteTree(root);
        }
    }

    private static void testCancelStopsInFlightDeletesPartAndClearsHeaders() throws Exception {
        File root = tempRoot("xfer-cancel-");
        ExecutorService pool = Executors.newSingleThreadExecutor();
        try {
            CountDownLatch wroteFirstChunk = new CountDownLatch(1);
            CountDownLatch releaseStream = new CountDownLatch(1);

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    InputStream slow = new InputStream() {
                        boolean sentFirst = false;
                        @Override public int read() throws IOException {
                            byte[] one = new byte[1];
                            int n = read(one, 0, 1);
                            return n == -1 ? -1 : (one[0] & 0xFF);
                        }
                        @Override public int read(byte[] b, int off, int len) throws IOException {
                            if (!sentFirst) {
                                sentFirst = true;
                                Arrays.fill(b, off, off + Math.min(len, 1024), (byte) 42);
                                return Math.min(len, 1024);
                            }
                            wroteFirstChunk.countDown();
                            try {
                                releaseStream.await(5, TimeUnit.SECONDS);
                            } catch (InterruptedException e) {
                                Thread.currentThread().interrupt();
                            }
                            throw new IOException("closed");
                        }
                    };
                    return new TransferPolicy.DownloadResponse(200, 100_000L, null, "\"v1\"", null, null, url, slow, releaseStream::countDown);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, pool, STORAGE);
            TransferPolicy.TransferSnapshot queued = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD,
                "https://files.example.com/slow.bin",
                "slow.bin",
                100_000L,
                "",
                Collections.singletonMap("X-Custom-Cancel-Test", "persist-me-until-cancel"),
                false
            ));
            assertTrue(wroteFirstChunk.await(5, TimeUnit.SECONDS), "worker started writing");
            assertTrue(policy.stagingFileFor(queued.id).isFile(), ".part exists while running");
            String beforeCancel = new String(Files.readAllBytes(new File(root, "checkpoints.dat").toPath()), StandardCharsets.UTF_8);
            assertTrue(beforeCancel.contains("persist-me-until-cancel"), "custom header present before cancel");

            TransferPolicy.TransferSnapshot cancelled = policy.cancel(queued.id);
            assertEquals(TransferPolicy.STATE_CANCELLED, cancelled.state, "cancelled state");
            assertTrue(!cancelled.resumable, "cancelled not resumable");
            assertTrue(!policy.stagingFileFor(queued.id).exists(), ".part deleted immediately on cancel");
            assertTrue(!policy.resolvePrivateFile("slow.bin").exists(), "destination not written on cancel");

            String afterCancel = new String(Files.readAllBytes(new File(root, "checkpoints.dat").toPath()), StandardCharsets.UTF_8);
            assertTrue(!afterCancel.contains("persist-me-until-cancel"), "record.headers.clear() must purge headers on cancel");

            assertThrowsPolicy(() -> policy.resume(queued.id), "resume on cancelled transfer must fail");
        } finally {
            pool.shutdownNow();
            deleteTree(root);
        }
    }

    private static void testInLoopCancelAndPauseChecks() throws Exception {
        // Test in-loop pause check and in-loop cancel check when stream returns cleanly (does NOT throw IOException).
        for (boolean doCancel : new boolean[]{false, true}) {
            File root = tempRoot(doCancel ? "xfer-inloop-cancel-" : "xfer-inloop-pause-");
            ExecutorService pool = Executors.newSingleThreadExecutor();
            try {
                CountDownLatch chunk1Done = new CountDownLatch(1);
                CountDownLatch allowChunk2 = new CountDownLatch(1);
                AtomicInteger reads = new AtomicInteger(0);

                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override
                    public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                        InputStream cooperative = new InputStream() {
                            @Override public int read() { return -1; }
                            @Override public int read(byte[] b, int off, int len) {
                                int n = reads.incrementAndGet();
                                if (n == 1) {
                                    Arrays.fill(b, off, off + Math.min(len, 512), (byte) 1);
                                    return Math.min(len, 512);
                                }
                                if (n == 2) {
                                    chunk1Done.countDown();
                                    try { allowChunk2.await(5, TimeUnit.SECONDS); } catch (InterruptedException ignored) {}
                                    // Return bytes cleanly without throwing IOException.
                                    Arrays.fill(b, off, off + Math.min(len, 512), (byte) 2);
                                    return Math.min(len, 512);
                                }
                                // Loop must exit via in-loop pauseRequested/cancelRequested BEFORE reaching read #3!
                                throw new AssertionError("in-loop check failed to stop worker before read #3");
                            }
                        };
                        return new TransferPolicy.DownloadResponse(200, 10_000L, null, "\"v1\"", null, null, url, cooperative, allowChunk2::countDown);
                    }
                    @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
                };

                TransferPolicy policy = new TransferPolicy(root, transport, null, pool, STORAGE);
                TransferPolicy.TransferSnapshot q = policy.enqueue(new TransferPolicy.TransferRequest(
                    "download", "https://files.example.com/loop.bin", "loop.bin", 20_000L, "", null, false
                ));
                assertTrue(chunk1Done.await(5, TimeUnit.SECONDS), "chunk 1 written");
                TransferPolicy.TransferSnapshot snap = doCancel ? policy.cancel(q.id) : policy.pause(q.id);
                assertEquals(doCancel ? TransferPolicy.STATE_CANCELLED : TransferPolicy.STATE_PAUSED, snap.state, "in-loop stop state");
                assertEquals(2, reads.get(), "worker stopped on in-loop check after chunk 2");
            } finally {
                pool.shutdownNow();
                deleteTree(root);
            }
        }
    }

    private static void testCleanupRemovesTerminalAndSweepsOrphanParts() throws Exception {
        File root = tempRoot("xfer-cleanup-");
        try {
            byte[] payload = sampleBytes(2048, 5);
            AtomicBoolean failMid = new AtomicBoolean(false);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    if (failMid.get()) {
                        return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"v1\"", null, null, url, failingPrefixStream(payload, 512), null);
                    }
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"v1\"", null, null, url, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot completed = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/done.bin", "done.bin", 10_000L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_COMPLETED, completed.state, "completed");

            failMid.set(true);
            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/paused.bin", "paused.bin", 10_000L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused");

            TransferPolicy.TransferSnapshot cancelled = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/cancelme.bin", "cancelme.bin", 10_000L, "", null, false
            ));
            policy.cancel(cancelled.id);

            File orphan1 = new File(new File(root, "staging"), "xfer-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.part");
            File orphan2 = new File(new File(root, "staging"), "xfer-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.part");
            Files.write(orphan1.toPath(), new byte[128]);
            Files.write(orphan2.toPath(), new byte[256]);

            TransferPolicy.CleanupResult cleaned = policy.cleanup();
            assertEquals(2, cleaned.removedEntries, "completed + cancelled removed");
            assertEquals(2, cleaned.removedPartFiles, "two orphan .part files swept");
            assertTrue(!orphan1.exists() && !orphan2.exists(), "orphans deleted");
            assertTrue(policy.stagingFileFor(paused.id).isFile(), "active paused .part preserved");
            assertEquals(1, policy.list().size(), "only active paused transfer remains");
        } finally {
            deleteTree(root);
        }
    }

    private static void testEightTransferCapAndSamePathConflicts() throws Exception {
        File root = tempRoot("xfer-cap-");
        try {
            byte[] payload = sampleBytes(64, 1);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"v1\"", null, null, url, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    return new TransferPolicy.UploadResponse(503, 0L);
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            for (int i = 0; i < TransferPolicy.MAX_ACTIVE_TRANSFERS; i++) {
                TransferPolicy.TransferSnapshot snap = policy.enqueue(new TransferPolicy.TransferRequest(
                    TransferPolicy.DIRECTION_DOWNLOAD,
                    "https://files.example.com/item-" + i + ".bin",
                    "item-" + i + ".bin",
                    1024L,
                    "",
                    null,
                    false
                ));
                assertEquals(TransferPolicy.STATE_COMPLETED, snap.state, "item " + i);
            }
            assertEquals(8, policy.list().size(), "8 tracked");

            assertThrowsPolicy(() -> policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/item-9.bin", "item-9.bin", 1024L, "", null, false
            )), "9th transfer must be rejected");

            TransferPolicy.CleanupResult cleaned = policy.cleanup();
            assertEquals(8, cleaned.removedEntries, "all 8 terminal removed");
            assertEquals(0, policy.list().size(), "list empty after cleanup");

            // Active upload on item-0.bin (paused via 503) blocks concurrent download to item-0.bin!
            TransferPolicy.TransferSnapshot up = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_UPLOAD, "https://files.example.com/up", "item-0.bin", 1024L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, up.state, "upload paused");
            assertThrowsPolicy(() -> policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/dl", "item-0.bin", 1024L, "", null, false
            )), "download must not target a file with an active upload");
        } finally {
            deleteTree(root);
        }
    }

    private static void testSecurityValidationRefusalsAndStaticValidators() throws Exception {
        // Static validators exhaustive checks
        assertThrowsPolicy(() -> TransferPolicy.validateTransferId(null), "null id");
        assertThrowsPolicy(() -> TransferPolicy.validateTransferId("xfer-SHORT"), "short/upper id");
        TransferPolicy.validateTransferId("xfer-0123456789abcdef0123456789abcdef");

        assertThrowsPolicy(() -> TransferPolicy.validateDirection(null), "null dir");
        assertThrowsPolicy(() -> TransferPolicy.validateDirection("sync"), "bad dir");

        assertThrowsPolicy(() -> TransferPolicy.validateSha256(null), "null sha");
        assertThrowsPolicy(() -> TransferPolicy.validateSha256("ABCD"), "short/upper sha");
        assertThrowsPolicy(() -> TransferPolicy.validateSha256("zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"), "non-hex sha");
        TransferPolicy.validateSha256("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef");

        // URL validator checks
        StringBuilder longUrl = new StringBuilder("https://files.example.com/");
        for (int i = 0; i < TransferPolicy.MAX_URL_LENGTH; i++) longUrl.append('a');
        for (String badUrl : Arrays.asList(
            null,
            "",
            longUrl.toString(),
            "http://files.example.com/a.bin",
            "https://files.example.com/a\\b",
            "https://files.example.com/a b",
            "https://files.example.com/a\r\nb",
            "https://files.example.com/a\u0000b",
            "https://files.example.com/a\u007fb",
            "https://user:pass@files.example.com/a.bin",
            "https://user@files.example.com/a.bin",
            "https:///nohost",
            "https:opaque",
            "https://files.example.com:0/a.bin",
            "https://files.example.com:65536/a.bin",
            "https://files.example.com:abc/a.bin"
        )) {
            assertThrowsPolicy(() -> TransferPolicy.validateUrl(badUrl), "bad url: " + badUrl);
        }
        TransferPolicy.validateUrl("https://files.example.com:8443/ok.bin");

        // LocalPath validator checks
        StringBuilder longPath = new StringBuilder();
        for (int i = 0; i <= TransferPolicy.MAX_LOCAL_PATH_LENGTH; i++) longPath.append('a');
        for (String badPath : Arrays.asList(
            null, "", longPath.toString(), "/etc/passwd", "dir/", "dir\\a.bin", "C:a.bin",
            "a\nb.bin", ".", "../escape.bin", "a/./b", "a/../b", "a//b", "a/ b.bin"
        )) {
            assertThrowsPolicy(() -> TransferPolicy.validateLocalPath(badPath), "bad localPath: " + badPath);
        }
        TransferPolicy.validateLocalPath("nested/ok.bin");

        // Header validator checks
        Map<String, String> tooMany = new LinkedHashMap<>();
        for (int i = 0; i <= TransferPolicy.MAX_HEADERS; i++) tooMany.put("X-H" + i, "v");
        assertThrowsPolicy(() -> TransferPolicy.validateHeaders(tooMany), ">8 headers");

        StringBuilder longName = new StringBuilder("X-");
        for (int i = 0; i < TransferPolicy.MAX_HEADER_NAME_LENGTH; i++) longName.append('a');
        assertThrowsPolicy(() -> TransferPolicy.validateHeaders(Collections.singletonMap(longName.toString(), "v")), "long header name");
        assertThrowsPolicy(() -> TransferPolicy.validateHeaders(Collections.singletonMap("1-Bad", "v")), "bad header name");
        assertThrowsPolicy(() -> TransferPolicy.validateHeaders(Collections.singletonMap("", "v")), "empty header name");

        for (String forbidden : Arrays.asList(
            "Host", "Content-Length", "Transfer-Encoding", "Connection", "Cookie",
            "Range", "Content-Range", "Keep-Alive", "Proxy-Connection", "TE", "Trailer", "Upgrade"
        )) {
            assertThrowsPolicy(() -> TransferPolicy.validateHeaders(Collections.singletonMap(forbidden, "1")), "forbidden header " + forbidden);
        }

        Map<String, String> dup = new LinkedHashMap<>();
        dup.put("X-Dup", "1");
        dup.put("x-dup", "2");
        assertThrowsPolicy(() -> TransferPolicy.validateHeaders(dup), "duplicate case-insensitive header");

        StringBuilder longVal = new StringBuilder();
        for (int i = 0; i <= TransferPolicy.MAX_HEADER_VALUE_LENGTH; i++) longVal.append('v');
        assertThrowsPolicy(() -> TransferPolicy.validateHeaders(Collections.singletonMap("X-Test", "")), "empty header value");
        assertThrowsPolicy(() -> TransferPolicy.validateHeaders(Collections.singletonMap("X-Test", "   ")), "whitespace header value");
        assertThrowsPolicy(() -> TransferPolicy.validateHeaders(Collections.singletonMap("X-Test", longVal.toString())), "long header value");
        assertThrowsPolicy(() -> TransferPolicy.validateHeaders(Collections.singletonMap("X-Test", "ok\r\nEvil: 1")), "CRLF header value");
        assertThrowsPolicy(() -> TransferPolicy.validateHeaders(Collections.singletonMap("X-Test", "ok\u007f")), "DEL header value");

        // sanitizeError checks (OS path filtering, control chars, truncation, null/empty)
        assertEquals("Transfer failed.", TransferPolicy.sanitizeError(null), "null sanitize");
        assertEquals("Transfer failed.", TransferPolicy.sanitizeError(""), "empty sanitize");
        assertEquals("Transfer failed.", TransferPolicy.sanitizeError("bad\u0000msg"), "ctrl sanitize");
        for (String pathMsg : Arrays.asList(
            "err /data/user/0/app/f", "err /storage/emulated/0/f", "err /sdcard/f",
            "err /var/tmp/f", "err /tmp/f", "err /Users/you/f", "err /home/you/f",
            "err C:\\Users\\you\\f", "err D:\\work\\f"
        )) {
            assertEquals("Transfer failed.", TransferPolicy.sanitizeError(pathMsg), "OS path filtered: " + pathMsg);
        }
        StringBuilder longErr = new StringBuilder();
        for (int i = 0; i < 400; i++) longErr.append('e');
        assertEquals(TransferPolicy.MAX_ERROR_LENGTH, TransferPolicy.sanitizeError(longErr.toString()).length(), "error truncated to max");

        // parseContentRange bounds
        assertEquals(null, TransferPolicy.parseContentRange(null), "null content-range");
        assertEquals(null, TransferPolicy.parseContentRange("items 0-5/10"), "non-bytes range");
        assertEquals(null, TransferPolicy.parseContentRange("bytes 10-5/20"), "end < start");
        assertEquals(null, TransferPolicy.parseContentRange("bytes 0-20/20"), "end >= total");
        assertEquals(null, TransferPolicy.parseContentRange("bytes 0-99999999999999999999999/10"), "overflow");
        TransferPolicy.ContentRange star = TransferPolicy.parseContentRange("bytes 0-99/*");
        assertTrue(star != null && star.start == 0 && star.end == 99 && star.total == -1, "star total parsed");

        // selectValidator checks
        assertEquals("\"strong\"", TransferPolicy.selectValidator("\"strong\"", LAST_MODIFIED, RESPONSE_DATE), "prefer strong ETag");
        assertEquals(LAST_MODIFIED, TransferPolicy.selectValidator(null, LAST_MODIFIED, RESPONSE_DATE), "sufficiently old Last-Modified");
        assertEquals("", TransferPolicy.selectValidator("W/\"weak\"", LAST_MODIFIED, RESPONSE_DATE), "date fallback requires no ETag");
        assertEquals("", TransferPolicy.selectValidator(null, LAST_MODIFIED, null), "no Date to establish strength");
        assertEquals("", TransferPolicy.selectValidator(null, LAST_MODIFIED, "Wed, 21 Oct 2026 07:28:59 GMT"), "Date too close to Last-Modified");
        assertEquals("", TransferPolicy.selectValidator(null, LAST_MODIFIED, "Wed, 21 Oct 2026 07:27:00 GMT"), "Last-Modified after Date");
        assertEquals("", TransferPolicy.selectValidator(null, "Wed, 99 Oct 2026 07:28:00 GMT", RESPONSE_DATE), "invalid date");
        assertEquals("", TransferPolicy.selectValidator("\"bad\r\n\"", "bad\n", RESPONSE_DATE), "control chars rejected");

        // Auth headers must never be written to checkpoints.dat.
        File root = tempRoot("xfer-sec-");
        try {
            byte[] payload = sampleBytes(128, 3);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"v1\"", null, null, url, new ByteArrayInputStream(payload), null);
                }
                @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
            };
            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            Map<String, String> headers = new LinkedHashMap<>();
            headers.put("Authorization", "Bearer super-secret-token");
            headers.put("Proxy-Authorization", "Basic proxy-secret");
            headers.put("X-Client", "gofastr");
            policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/auth.bin", "auth.bin", 1024L, "", headers, false
            ));
            String persisted = new String(Files.readAllBytes(new File(root, "checkpoints.dat").toPath()), StandardCharsets.UTF_8);
            assertTrue(!persisted.contains("super-secret-token"), "Authorization header must never be persisted");
            assertTrue(!persisted.contains("proxy-secret"), "Proxy-Authorization header must never be persisted");
            assertTrue(persisted.contains("X-Client"), "non-sensitive custom header preserved");
        } finally {
            deleteTree(root);
        }
    }

    private static void testMeteredNetworkPolicyEnforcement() throws Exception {
        File root = tempRoot("xfer-metered-");
        try {
            byte[] payload = sampleBytes(256, 7);
            AtomicInteger hits = new AtomicInteger(0);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    hits.incrementAndGet();
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"v1\"", null, null, url, new ByteArrayInputStream(payload), null);
                }
                @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
            };

            TransferPolicy.NetworkPolicy meteredOnly = allowMetered -> allowMetered;
            TransferPolicy policy = new TransferPolicy(root, transport, meteredOnly, DIRECT, STORAGE);

            TransferPolicy.TransferSnapshot blocked = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/wifi.bin", "wifi.bin", 1024L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, blocked.state, "blocked on metered");
            assertTrue(blocked.resumable, "paused transfer resumable");
            assertEquals(0, hits.get(), "no network call made when metered blocked");

            TransferPolicy.TransferSnapshot allowed = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/cell.bin", "cell.bin", 1024L, "", null, true
            ));
            assertEquals(TransferPolicy.STATE_COMPLETED, allowed.state, "allowMetered=true proceeds");
            assertEquals(1, hits.get(), "network call made when allowMetered=true");
        } finally {
            deleteTree(root);
        }
    }

    private static void testUpload503AfterFullBodyRestartsCleanlyFromZero() throws Exception {
        // Blocking 1 reproduction: first PUT writes full 1000 bytes and receives 503 ->
        // state paused, bytesTransferred == 0; subsequent resume sends offset=0 with FULL 1000-byte body!
        File root = tempRoot("xfer-upload-503-");
        try {
            byte[] data = sampleBytes(1000, 17);
            String sha = TransferPolicy.sha256Bytes(data);
            AtomicInteger calls = new AtomicInteger(0);
            List<Long> seenOffsets = new ArrayList<>();
            List<Integer> seenBodyLengths = new ArrayList<>();

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    throw new AssertionError("unexpected download");
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) throws IOException {
                    int n = calls.incrementAndGet();
                    seenOffsets.add(offset);
                    byte[] received = body.readAllBytes();
                    seenBodyLengths.add(received.length);
                    assertTrue(Arrays.equals(data, received), "attempt " + n + " must receive full local file bytes");
                    if (n == 1) {
                        // Even if transport reported 1000 bytes written to socket on 503, policy MUST reset to 0!
                        return new TransferPolicy.UploadResponse(503, 1000L);
                    }
                    return new TransferPolicy.UploadResponse(201, received.length);
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            File src = policy.resolvePrivateFile("outbox/photo.bin");
            assertTrue(src.getParentFile().mkdirs() || src.getParentFile().isDirectory(), "create outbox");
            Files.write(src.toPath(), data);

            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_UPLOAD, "https://files.example.com/upload", "outbox/photo.bin", 10_000L, sha, null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused after 503");
            assertEquals(0L, paused.bytesTransferred, "503 after full body MUST reset bytesTransferred to 0");
            assertTrue(paused.resumable, "upload paused is resumable");

            TransferPolicy.TransferSnapshot done = policy.resume(paused.id);
            assertEquals(TransferPolicy.STATE_COMPLETED, done.state, "upload completed on resume");
            assertEquals(1000L, done.bytesTransferred, "final upload bytesTransferred");
            assertEquals(sha, done.sha256, "upload sha256 verified");
            assertEquals(Arrays.asList(0L, 0L), seenOffsets, "both PUT attempts started from offset 0");
            assertEquals(Arrays.asList(1000, 1000), seenBodyLengths, "both PUT attempts sent full 1000-byte body");
        } finally {
            deleteTree(root);
        }
    }

    private static void testUploadPauseAndTruncated2xxAndShaMismatch() throws Exception {
        File root = tempRoot("xfer-upload-edge-");
        try {
            byte[] data = sampleBytes(512, 29);
            String wrongSha = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff";
            AtomicInteger transportCalls = new AtomicInteger(0);
            AtomicInteger mode = new AtomicInteger(0);

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override public TransferPolicy.DownloadResponse openDownload(String u, Map<String, String> h, long r, String i, String key) { throw new AssertionError(); }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) throws IOException {
                    transportCalls.incrementAndGet();
                    assertEquals(0L, offset, "upload offset always 0");
                    if (mode.get() == 1) {
                        // Truncated 2xx (bytesAccepted < totalBytes) must NOT mark completed!
                        return new TransferPolicy.UploadResponse(200, 100L);
                    }
                    throw new IOException("socket reset mid-upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            File src = policy.resolvePrivateFile("edge.bin");
            Files.write(src.toPath(), data);

            // 1. Upload SHA-256 mismatch fails before transport call.
            TransferPolicy.TransferSnapshot badSha = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_UPLOAD, "https://files.example.com/up", "edge.bin", 1024L, wrongSha, null, false
            ));
            assertEquals(TransferPolicy.STATE_FAILED, badSha.state, "upload sha mismatch fails");
            assertTrue(badSha.error.contains("SHA-256"), "upload sha error mentions SHA-256");
            assertEquals(0, transportCalls.get(), "no upload HTTP call on local sha mismatch");

            // 2. Truncated 2xx reverts to paused with bytesTransferred=0.
            mode.set(1);
            TransferPolicy.TransferSnapshot trunc = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_UPLOAD, "https://files.example.com/up", "edge.bin", 1024L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, trunc.state, "truncated 2xx must pause, not complete");
            assertEquals(0L, trunc.bytesTransferred, "truncated 2xx resets bytesTransferred to 0");

            // 3. IOException mid-upload pauses with bytesTransferred=0.
            mode.set(2);
            TransferPolicy.TransferSnapshot ioPaused = policy.resume(trunc.id);
            assertEquals(TransferPolicy.STATE_PAUSED, ioPaused.state, "IOException pauses upload");
            assertEquals(0L, ioPaused.bytesTransferred, "IOException resets upload bytesTransferred to 0");
        } finally {
            deleteTree(root);
        }
    }

    private static void testSymlinkConfinementForUploadsAndDownloads() throws Exception {
        File root = tempRoot("xfer-symlink-");
        File outsideDir = tempRoot("xfer-outside-");
        try {
            File outsideFile = new File(outsideDir, "secret.txt");
            Files.write(outsideFile.toPath(), "TOP_SECRET".getBytes(StandardCharsets.UTF_8));

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    byte[] payload = "hello".getBytes(StandardCharsets.UTF_8);
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"v1\"", null, null, url, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    return new TransferPolicy.UploadResponse(503, 0L);
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            File filesDir = new File(root, "files");
            File linkInFiles = new File(filesDir, "escape.bin");
            boolean symlinksSupported = true;
            try {
                Files.createSymbolicLink(linkInFiles.toPath(), outsideFile.toPath());
            } catch (UnsupportedOperationException | IOException | SecurityException e) {
                symlinksSupported = false;
            }
            if (!symlinksSupported) {
                return;
            }

            // 1. enqueue refuses upload source symlink pointing outside files/.
            assertThrowsPolicy(() -> policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_UPLOAD, "https://files.example.com/up", "escape.bin", 1024L, "", null, false
            )), "enqueue must refuse upload symlink escaping files/");

            // 2. Replace a valid upload file with a symlink between enqueue (paused) and executeUpload (resume).
            File swapFile = new File(filesDir, "swap.bin");
            Files.write(swapFile.toPath(), "legit".getBytes(StandardCharsets.UTF_8));
            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_UPLOAD, "https://files.example.com/up", "swap.bin", 1024L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "legit upload paused");
            assertTrue(swapFile.delete(), "delete legit file");
            Files.createSymbolicLink(swapFile.toPath(), outsideFile.toPath());
            TransferPolicy.TransferSnapshot failed = policy.resume(paused.id);
            assertEquals(TransferPolicy.STATE_FAILED, failed.state, "resume must fail when source replaced by escaping symlink");

            // 2b. Swap the source after enqueue has checked it but before the worker reads it.
            List<Runnable> deferred = new ArrayList<>();
            AtomicInteger uploads = new AtomicInteger(0);
            TransferPolicy.ChunkTransport counting = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    throw new AssertionError("no download expected");
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    uploads.incrementAndGet();
                    return new TransferPolicy.UploadResponse(201, totalBytes);
                }
            };
            File lateRoot = tempRoot("xfer-symlink-late-");
            try {
                TransferPolicy late = new TransferPolicy(lateRoot, counting, null, deferred::add, STORAGE);
                File lateFile = new File(new File(lateRoot, "files"), "late.bin");
                Files.write(lateFile.toPath(), "legit".getBytes(StandardCharsets.UTF_8));
                TransferPolicy.TransferSnapshot queued = late.enqueue(new TransferPolicy.TransferRequest(
                    TransferPolicy.DIRECTION_UPLOAD, "https://files.example.com/up", "late.bin", 1024L, "", null, false
                ));
                assertEquals(TransferPolicy.STATE_QUEUED, queued.state, "upload waits for the worker");
                assertTrue(lateFile.delete(), "delete legit file");
                Files.createSymbolicLink(lateFile.toPath(), outsideFile.toPath());
                for (Runnable r : new ArrayList<>(deferred)) {
                    r.run();
                }
                assertEquals(TransferPolicy.STATE_FAILED, late.status(queued.id).state, "worker refuses a source swapped for an escaping symlink");
                assertEquals(0, uploads.get(), "no bytes from outside private storage are uploaded");
            } finally {
                deleteTree(lateRoot);
            }

            // 3. Download promotion refuses symlinked intermediate directory escaping files/.
            File linkSubdir = new File(filesDir, "linkeddir");
            Files.createSymbolicLink(linkSubdir.toPath(), outsideDir.toPath());
            TransferPolicy.TransferSnapshot dlEscape = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/dl", "linkeddir/pwn.bin", 1024L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_FAILED, dlEscape.state, "download promotion must refuse escaping symlinked directory");
            assertTrue(!new File(outsideDir, "pwn.bin").exists(), "file must not be written outside files/");
        } finally {
            deleteTree(root);
            deleteTree(outsideDir);
        }
    }

    private static void testHttpChunkTransportRedirectsAndAllHeaderStripping() throws Exception {
        // Fake HttpURLConnection recording request headers and serving controlled redirects/responses.
        class FakeConn extends HttpURLConnection {
            final Map<String, String> sentHeaders = new LinkedHashMap<>();
            final int status;
            final Map<String, String> respHeaders;
            final byte[] body;
            final ByteArrayOutputStream uploaded = new ByteArrayOutputStream();
            boolean disconnected;

            FakeConn(URL u, int status, Map<String, String> respHeaders, byte[] body) {
                super(u);
                this.status = status;
                this.respHeaders = respHeaders == null ? Collections.emptyMap() : respHeaders;
                this.body = body == null ? new byte[0] : body;
            }
            @Override public void connect() {}
            @Override public void disconnect() { disconnected = true; }
            @Override public boolean usingProxy() { return false; }
            @Override public void setRequestProperty(String key, String value) { sentHeaders.put(key, value); }
            @Override public int getResponseCode() { return status; }
            @Override public String getHeaderField(String name) {
                for (Map.Entry<String, String> e : respHeaders.entrySet()) {
                    if (e.getKey().equalsIgnoreCase(name)) return e.getValue();
                }
                return null;
            }
            @Override public long getContentLengthLong() { return body.length; }
            @Override public InputStream getInputStream() { return new ByteArrayInputStream(body); }
            @Override public InputStream getErrorStream() { return new ByteArrayInputStream(body); }
            @Override public OutputStream getOutputStream() { return uploaded; }
        }

        // 1. Cross-origin redirect (host change) strips ALL caller headers (Authorization, X-Api-Key, X-Custom-Token).
        {
            List<FakeConn> conns = new ArrayList<>();
            TransferPolicy.HttpChunkTransport http = new TransferPolicy.HttpChunkTransport(u -> {
                FakeConn c;
                if (conns.isEmpty()) {
                    c = new FakeConn(u, 302, Collections.singletonMap("Location", "https://cdn.other.example/file.bin"), null);
                } else {
                    Map<String, String> rh = new LinkedHashMap<>();
                    rh.put("ETag", "\"cdn-v1\"");
                    rh.put("Content-Range", "bytes 100-104/105");
                    c = new FakeConn(u, 206, rh, "hello".getBytes(StandardCharsets.UTF_8));
                }
                conns.add(c);
                return c;
            });

            Map<String, String> callerHeaders = new LinkedHashMap<>();
            callerHeaders.put("Authorization", "Bearer top-secret");
            callerHeaders.put("Proxy-Authorization", "Basic p");
            callerHeaders.put("X-Api-Key", "api-key-123");
            callerHeaders.put("X-Custom-Token", "tok-456");

            String resource = TransferPolicy.downloadResourceKey("https://cdn.other.example/file.bin");
            try (TransferPolicy.DownloadResponse resp = http.openDownload("https://api.example.com/dl", callerHeaders, 100L, "\"v1\"", resource)) {
                assertEquals(206, resp.statusCode, "final 206 after cross-origin redirect");
                assertEquals("\"cdn-v1\"", resp.etag, "etag parsed from response");
                assertEquals("https://cdn.other.example/file.bin", resp.effectiveUrl, "effective URL reported");
            }
            assertEquals(2, conns.size(), "2 hops");
            assertEquals("Bearer top-secret", conns.get(0).sentHeaders.get("Authorization"), "hop 1 has Authorization");
            assertEquals("api-key-123", conns.get(0).sentHeaders.get("X-Api-Key"), "hop 1 has X-Api-Key");
            assertEquals("tok-456", conns.get(0).sentHeaders.get("X-Custom-Token"), "hop 1 has X-Custom-Token");
            assertEquals(null, conns.get(0).sentHeaders.get("Range"), "redirector has no Range");
            assertEquals(null, conns.get(0).sentHeaders.get("If-Range"), "redirector has no If-Range");

            assertTrue(!conns.get(1).sentHeaders.containsKey("Authorization"), "hop 2 stripped Authorization");
            assertTrue(!conns.get(1).sentHeaders.containsKey("Proxy-Authorization"), "hop 2 stripped Proxy-Authorization");
            assertTrue(!conns.get(1).sentHeaders.containsKey("X-Api-Key"), "hop 2 stripped X-Api-Key");
            assertTrue(!conns.get(1).sentHeaders.containsKey("X-Custom-Token"), "hop 2 stripped X-Custom-Token");
            assertEquals("bytes=100-", conns.get(1).sentHeaders.get("Range"), "hop 2 still sends Range");
            assertEquals("\"v1\"", conns.get(1).sentHeaders.get("If-Range"), "hop 2 still sends If-Range");
            assertEquals("identity", conns.get(1).sentHeaders.get("Accept-Encoding"), "range offsets count representation bytes");
        }

        // 2. Cross-origin redirect (effective port change 443 -> 8443) strips ALL caller headers.
        {
            List<FakeConn> conns = new ArrayList<>();
            TransferPolicy.HttpChunkTransport http = new TransferPolicy.HttpChunkTransport(u -> {
                FakeConn c = conns.isEmpty()
                    ? new FakeConn(u, 307, Collections.singletonMap("Location", "https://api.example.com:8443/b"), null)
                    : new FakeConn(u, 200, null, "ok".getBytes(StandardCharsets.UTF_8));
                conns.add(c);
                return c;
            });
            try (TransferPolicy.DownloadResponse resp = http.openDownload("https://api.example.com/a", Collections.singletonMap("X-Api-Key", "k"), 0L, "", "")) {
                assertEquals(200, resp.statusCode, "port redirect completed");
            }
            assertTrue(!conns.get(1).sentHeaders.containsKey("X-Api-Key"), "different port is cross-origin and strips X-Api-Key");
        }

        // 2b. A redirect chain that leaves the origin and comes back does not get the headers back.
        {
            List<FakeConn> conns = new ArrayList<>();
            TransferPolicy.HttpChunkTransport http = new TransferPolicy.HttpChunkTransport(u -> {
                FakeConn c;
                if (conns.isEmpty()) {
                    c = new FakeConn(u, 302, Collections.singletonMap("Location", "https://cdn.other.example/hop"), null);
                } else if (conns.size() == 1) {
                    c = new FakeConn(u, 302, Collections.singletonMap("Location", "https://api.example.com/back"), null);
                } else {
                    c = new FakeConn(u, 200, null, "ok".getBytes(StandardCharsets.UTF_8));
                }
                conns.add(c);
                return c;
            });
            Map<String, String> headers = new LinkedHashMap<>();
            headers.put("Authorization", "Bearer top-secret");
            headers.put("X-Api-Key", "api-key-123");
            try (TransferPolicy.DownloadResponse resp = http.openDownload("https://api.example.com/start", headers, 0L, "", "")) {
                assertEquals(200, resp.statusCode, "round-trip redirect completed");
            }
            assertEquals(3, conns.size(), "3 hops");
            for (int hop = 1; hop < 3; hop++) {
                assertTrue(!conns.get(hop).sentHeaders.containsKey("Authorization"), "hop " + hop + " has no Authorization");
                assertTrue(!conns.get(hop).sentHeaders.containsKey("X-Api-Key"), "hop " + hop + " has no X-Api-Key");
            }
        }

        // 3. Same-origin redirect (including explicit :443 equivalence) preserves caller headers.
        {
            List<FakeConn> conns = new ArrayList<>();
            TransferPolicy.HttpChunkTransport http = new TransferPolicy.HttpChunkTransport(u -> {
                FakeConn c = conns.isEmpty()
                    ? new FakeConn(u, 301, Collections.singletonMap("Location", "https://api.example.com:443/next"), null)
                    : new FakeConn(u, 200, null, "ok".getBytes(StandardCharsets.UTF_8));
                conns.add(c);
                return c;
            });
            Map<String, String> headers = new LinkedHashMap<>();
            headers.put("Authorization", "Bearer same");
            headers.put("X-Api-Key", "same-key");
            try (TransferPolicy.DownloadResponse resp = http.openDownload("https://api.example.com/start", headers, 0L, "", "")) {
                assertEquals(200, resp.statusCode, "same-origin redirect completed");
            }
            assertEquals("Bearer same", conns.get(1).sentHeaders.get("Authorization"), "same-origin keeps Authorization");
            assertEquals("same-key", conns.get(1).sentHeaders.get("X-Api-Key"), "same-origin keeps X-Api-Key");
        }

        // 4. Unsafe redirect targets rejected (http downgrade, credentials, missing Location, too many redirects).
        // The fake would answer the target with 200, so a missing check shows up as a second
        // connection that carries the caller's credentials over plain HTTP.
        for (String badLocation : Arrays.asList(
                "http://api.example.com/plain", "http://api.example.com:443/plain", "http://cdn.other.example/plain",
                "https://user:pass@api.example.com/cred", "")) {
            List<FakeConn> conns = new ArrayList<>();
            TransferPolicy.HttpChunkTransport http = new TransferPolicy.HttpChunkTransport(u -> {
                FakeConn c = conns.isEmpty()
                    ? new FakeConn(u, 302, badLocation.isEmpty() ? Collections.emptyMap() : Collections.singletonMap("Location", badLocation), null)
                    : new FakeConn(u, 200, null, "plain".getBytes(StandardCharsets.UTF_8));
                conns.add(c);
                return c;
            });
            Map<String, String> secrets = new LinkedHashMap<>();
            secrets.put("Authorization", "Bearer top-secret");
            secrets.put("X-Api-Key", "api-key-123");
            assertThrowsIO(() -> http.openDownload("https://api.example.com/a", secrets, 0L, "", ""), "bad redirect: " + badLocation);
            assertEquals(1, conns.size(), "no request follows an unsafe redirect: " + badLocation);
            assertEquals("https", conns.get(0).getURL().getProtocol(), "only the HTTPS origin was contacted");
        }
        {
            TransferPolicy.HttpChunkTransport tooMany = new TransferPolicy.HttpChunkTransport(u ->
                new FakeConn(u, 302, Collections.singletonMap("Location", "https://api.example.com/loop"), null)
            );
            assertThrowsIO(() -> tooMany.openDownload("https://api.example.com/loop", Collections.emptyMap(), 0L, "", ""), "too many redirects");
        }

        // 5. HttpChunkTransport.upload: sends PUT from byte 0 with NO Content-Range, rejects offset>0, reports 0 on 503.
        {
            AtomicReference<FakeConn> lastConn = new AtomicReference<>();
            AtomicInteger code = new AtomicInteger(503);
            TransferPolicy.HttpChunkTransport http = new TransferPolicy.HttpChunkTransport(u -> {
                FakeConn c = new FakeConn(u, code.get(), null, null);
                lastConn.set(c);
                return c;
            });
            byte[] body = "upload-payload".getBytes(StandardCharsets.UTF_8);

            assertThrowsIO(() -> http.upload("https://api.example.com/up", Collections.emptyMap(), new ByteArrayInputStream(body), 5L, body.length, 1024L, () -> false), "offset > 0 rejected");
            assertThrowsIO(() -> http.upload("https://api.example.com/up", Collections.emptyMap(), new ByteArrayInputStream(body), 0L, 2048L, 1024L, () -> false), "totalBytes > maxBytes rejected");

            TransferPolicy.UploadResponse r503 = http.upload("https://api.example.com/up", Collections.singletonMap("X-Key", "v"), new ByteArrayInputStream(body), 0L, body.length, 1024L, () -> false);
            assertEquals(503, r503.statusCode, "503 status");
            assertEquals(0L, r503.bytesAccepted, "503 reports 0 accepted bytes");
            assertTrue(!lastConn.get().sentHeaders.containsKey("Content-Range"), "PUT must not send Content-Range");
            assertTrue(Arrays.equals(body, lastConn.get().uploaded.toByteArray()), "PUT streamed full body");

            code.set(201);
            TransferPolicy.UploadResponse r201 = http.upload("https://api.example.com/up", Collections.emptyMap(), new ByteArrayInputStream(body), 0L, body.length, 1024L, () -> false);
            assertEquals(201, r201.statusCode, "201 status");
            assertEquals((long) body.length, r201.bytesAccepted, "201 reports full sent bytes");
        }

        // A different resource can reuse the same ETag, even at the same origin.
        File root = tempRoot("xfer-redirect-change-");
        try {
            String entryUrl = "https://api.example.com/start";
            String firstUrl = "https://cdn.example.com/file?version=1";
            String secondUrl = "https://cdn.example.com/file?version=2";
            byte[] first = sampleBytes(1000, 7);
            byte[] second = sampleBytes(1000, 8);
            Map<String, String> etag = Collections.singletonMap("ETag", "\"reused\"");
            List<FakeConn> targetConnections = new ArrayList<>();
            AtomicBoolean redirectChanged = new AtomicBoolean(false);
            TransferPolicy.HttpChunkTransport transport = new TransferPolicy.HttpChunkTransport(url -> {
                if (entryUrl.equals(url.toString())) {
                    return new FakeConn(url, 302, Collections.singletonMap("Location",
                        redirectChanged.get() ? secondUrl : firstUrl), null);
                }
                FakeConn target;
                if (firstUrl.equals(url.toString())) {
                    target = new FakeConn(url, 200, etag, first) {
                        @Override public InputStream getInputStream() {
                            return failingPrefixStream(first, 400);
                        }
                    };
                } else if (targetConnections.size() == 1) {
                    target = new FakeConn(url, 206, Map.of("ETag", "\"reused\"", "Content-Range", "bytes 400-999/1000"),
                        Arrays.copyOfRange(second, 400, second.length));
                } else {
                    target = new FakeConn(url, 200, etag, second);
                }
                targetConnections.add(target);
                return target;
            });
            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                "download", entryUrl, "redirected.bin", 4096, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "version 1 prefix staged");
            policy.shutdown();
            assertTrue(!Files.readString(new File(root, "checkpoints.dat").toPath()).contains(firstUrl),
                "effective redirect URL stays out of the checkpoint");
            redirectChanged.set(true);
            TransferPolicy restarted = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            assertEquals(TransferPolicy.STATE_COMPLETED, restarted.resume(paused.id).state, "changed target downloads a fresh body");
            assertEquals(3, targetConnections.size(), "unconditional partial response was discarded and retried");
            assertEquals(null, targetConnections.get(1).sentHeaders.get("If-Range"), "changed target receives no old validator");
            assertEquals(null, targetConnections.get(1).sentHeaders.get("Range"), "changed target receives no range");
            assertTrue(Arrays.equals(second, Files.readAllBytes(restarted.resolvePrivateFile("redirected.bin").toPath())),
                "destination contains version 2 only");
        } finally {
            deleteTree(root);
        }
    }

    private static void testConcurrencyAndAllStaleGenerationFences() throws Exception {
        // Fence 1: executeTransfer start check (queued runnable runs AFTER pause/cancel incremented generation).
        {
            File root = tempRoot("xfer-fence-start-");
            try {
                List<Runnable> pending = new ArrayList<>();
                AtomicInteger transportHits = new AtomicInteger(0);
                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override public TransferPolicy.DownloadResponse openDownload(String u, Map<String, String> h, long r, String i, String key) {
                        transportHits.incrementAndGet();
                        return new TransferPolicy.DownloadResponse(200, 4, null, "\"v1\"", null, null, u, new ByteArrayInputStream(new byte[4]), null);
                    }
                    @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
                };
                TransferPolicy policy = new TransferPolicy(root, transport, null, pending::add, STORAGE);
                TransferPolicy.TransferSnapshot q = policy.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/a", "a.bin", 1024L, "", null, false));
                assertEquals(1, pending.size(), "runnable queued");
                policy.pause(q.id);
                // Execute stale gen-1 runnable after pause incremented generation.
                pending.get(0).run();
                assertEquals(0, transportHits.get(), "stale queued worker must not hit transport");
                assertEquals(TransferPolicy.STATE_PAUSED, policy.status(q.id).state, "state must stay paused");
            } finally {
                deleteTree(root);
            }
        }

        // Fences 2, 3, 4: updateProgress, pauseTransfer, failTransfer stale-generation fences via real ExecutorService!
        // Pattern: gen 1 blocks in stream.read(); main calls pause() (detaching activeRun, gen=2, short await timeout)
        // then cancel() (gen=3, state=CANCELLED, gen1.cancelRequested still false!). Then gen 1 unblocks and hits
        // updateProgress / pauseTransfer / failTransfer with stale gen=1 -> MUST NOT overwrite CANCELLED state or bytes!
        for (String mode : Arrays.asList("updateProgress", "pauseTransfer", "failTransfer")) {
            File root = tempRoot("xfer-fence-" + mode + "-");
            ExecutorService pool = Executors.newSingleThreadExecutor();
            try {
                CountDownLatch inRead = new CountDownLatch(1);
                CountDownLatch releaseRead = new CountDownLatch(1);
                CountDownLatch workerExited = new CountDownLatch(1);

                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override
                    public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                        InputStream stream = new InputStream() {
                            boolean delivered = false;
                            @Override public int read() { return -1; }
                            @Override public int read(byte[] b, int off, int len) throws IOException {
                                if (!delivered) {
                                    delivered = true;
                                    inRead.countDown();
                                    try { releaseRead.await(5, TimeUnit.SECONDS); } catch (InterruptedException ignored) {}
                                    if ("pauseTransfer".equals(mode)) {
                                        throw new IOException("late network drop");
                                    }
                                    if ("failTransfer".equals(mode)) {
                                        // Return more bytes than maxBytes (500) to trigger failTransfer(id, gen1, ...)
                                        int n = Math.min(len, 600);
                                        Arrays.fill(b, off, off + n, (byte) 7);
                                        return n;
                                    }
                                    // updateProgress: return 200 bytes (<= maxBytes 500)
                                    int n = Math.min(len, 200);
                                    Arrays.fill(b, off, off + n, (byte) 5);
                                    return n;
                                }
                                return -1;
                            }
                        };
                        return new TransferPolicy.DownloadResponse(200, -1L, null, "\"v1\"", null, null, url, stream, workerExited::countDown);
                    }
                    @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
                };

                TransferPolicy policy = new TransferPolicy(root, transport, null, pool, STORAGE);
                policy.awaitWorkerTimeoutMs = 30L;
                TransferPolicy.TransferSnapshot q = policy.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/f", "f.bin", 500L, "", null, false));
                assertTrue(inRead.await(5, TimeUnit.SECONDS), mode + ": worker entered read");

                // pause() returns after 30ms timeout while gen 1 is still blocked; then cancel() sets gen=3 and CANCELLED.
                policy.pause(q.id);
                policy.cancel(q.id);
                releaseRead.countDown();
                assertTrue(workerExited.await(5, TimeUnit.SECONDS), mode + ": stale worker finished");
                // Wait briefly for worker's finally block to finish.
                pool.shutdown();
                assertTrue(pool.awaitTermination(5, TimeUnit.SECONDS), mode + ": pool terminated");

                TransferPolicy.TransferSnapshot after = policy.status(q.id);
                assertEquals(TransferPolicy.STATE_CANCELLED, after.state, mode + ": stale worker must not overwrite CANCELLED state");
                assertEquals(0L, after.bytesTransferred, mode + ": stale worker must not overwrite bytesTransferred");
            } finally {
                pool.shutdownNow();
                deleteTree(root);
            }
        }

        // Fence 5: pauseUpload stale-generation fence via real ExecutorService!
        {
            File root = tempRoot("xfer-fence-pauseUpload-");
            ExecutorService pool = Executors.newSingleThreadExecutor();
            try {
                CountDownLatch inUpload = new CountDownLatch(1);
                CountDownLatch releaseUpload = new CountDownLatch(1);

                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override public TransferPolicy.DownloadResponse openDownload(String u, Map<String, String> h, long r, String i, String key) { throw new AssertionError(); }
                    @Override
                    public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                        inUpload.countDown();
                        try { releaseUpload.await(5, TimeUnit.SECONDS); } catch (InterruptedException ignored) {}
                        return new TransferPolicy.UploadResponse(503, 0L);
                    }
                };

                TransferPolicy policy = new TransferPolicy(root, transport, null, pool, STORAGE);
                policy.awaitWorkerTimeoutMs = 30L;
                File src = policy.resolvePrivateFile("u.bin");
                Files.write(src.toPath(), sampleBytes(128, 3));

                TransferPolicy.TransferSnapshot q = policy.enqueue(new TransferPolicy.TransferRequest("upload", "https://files.example.com/up", "u.bin", 1024L, "", null, false));
                assertTrue(inUpload.await(5, TimeUnit.SECONDS), "upload worker started");
                policy.pause(q.id);
                policy.cancel(q.id);
                releaseUpload.countDown();
                pool.shutdown();
                assertTrue(pool.awaitTermination(5, TimeUnit.SECONDS), "upload pool terminated");

                TransferPolicy.TransferSnapshot after = policy.status(q.id);
                assertEquals(TransferPolicy.STATE_CANCELLED, after.state, "stale pauseUpload must not overwrite CANCELLED");
            } finally {
                pool.shutdownNow();
                deleteTree(root);
            }
        }

        // Fence 6: Download promotion fence before moveAtomically!
        {
            File root = tempRoot("xfer-fence-promote-");
            ExecutorService pool = Executors.newSingleThreadExecutor();
            try {
                CountDownLatch atPromote = new CountDownLatch(1);
                CountDownLatch releasePromote = new CountDownLatch(1);
                byte[] payload = sampleBytes(256, 8);

                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override
                    public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                        return new TransferPolicy.DownloadResponse(200, payload.length, null, "\"v1\"", null, null, url, new ByteArrayInputStream(payload), null);
                    }
                    @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
                };

                TransferPolicy policy = new TransferPolicy(root, transport, null, pool, STORAGE);
                policy.awaitWorkerTimeoutMs = 30L;
                policy.beforePromoteHook = () -> {
                    atPromote.countDown();
                    try { releasePromote.await(5, TimeUnit.SECONDS); } catch (InterruptedException ignored) {}
                };

                TransferPolicy.TransferSnapshot q = policy.enqueue(new TransferPolicy.TransferRequest("download", "https://files.example.com/p.bin", "p.bin", 1024L, "", null, false));
                assertTrue(atPromote.await(5, TimeUnit.SECONDS), "worker reached promotion fence");
                // pause() sets gen=2 (note: run.cancelRequested stays false; ONLY record.generation != generation blocks promotion!).
                policy.pause(q.id);
                releasePromote.countDown();
                pool.shutdown();
                assertTrue(pool.awaitTermination(5, TimeUnit.SECONDS), "promote pool terminated");

                TransferPolicy.TransferSnapshot after = policy.status(q.id);
                assertEquals(TransferPolicy.STATE_PAUSED, after.state, "stale promotion must not mark COMPLETED");
                assertTrue(!policy.resolvePrivateFile("p.bin").exists(), "stale promotion must not move .part to destination");
            } finally {
                pool.shutdownNow();
                deleteTree(root);
            }
        }

        // Fence 7: Upload completion fence!
        {
            File root = tempRoot("xfer-fence-upcomplete-");
            ExecutorService pool = Executors.newSingleThreadExecutor();
            try {
                CountDownLatch atComplete = new CountDownLatch(1);
                CountDownLatch releaseComplete = new CountDownLatch(1);

                TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                    @Override public TransferPolicy.DownloadResponse openDownload(String u, Map<String, String> h, long r, String i, String key) { throw new AssertionError(); }
                    @Override
                    public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                        return new TransferPolicy.UploadResponse(200, totalBytes);
                    }
                };

                TransferPolicy policy = new TransferPolicy(root, transport, null, pool, STORAGE);
                policy.awaitWorkerTimeoutMs = 30L;
                policy.beforeUploadCompleteHook = () -> {
                    atComplete.countDown();
                    try { releaseComplete.await(5, TimeUnit.SECONDS); } catch (InterruptedException ignored) {}
                };
                File src = policy.resolvePrivateFile("uc.bin");
                Files.write(src.toPath(), sampleBytes(128, 4));

                TransferPolicy.TransferSnapshot q = policy.enqueue(new TransferPolicy.TransferRequest("upload", "https://files.example.com/uc", "uc.bin", 1024L, "", null, false));
                assertTrue(atComplete.await(5, TimeUnit.SECONDS), "worker reached upload completion fence");
                policy.pause(q.id);
                releaseComplete.countDown();
                pool.shutdown();
                assertTrue(pool.awaitTermination(5, TimeUnit.SECONDS), "upload complete pool terminated");

                TransferPolicy.TransferSnapshot after = policy.status(q.id);
                assertEquals(TransferPolicy.STATE_PAUSED, after.state, "stale upload completion must not mark COMPLETED");
            } finally {
                pool.shutdownNow();
                deleteTree(root);
            }
        }
    }

    private static void testSingleSettlementAndTeardown() throws Exception {
        File root = tempRoot("xfer-teardown-");
        ExecutorService pool = Executors.newSingleThreadExecutor();
        try {
            CountDownLatch started = new CountDownLatch(1);
            CountDownLatch unblock = new CountDownLatch(1);

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource) {
                    InputStream blocking = new InputStream() {
                        boolean first = true;
                        @Override public int read() throws IOException {
                            byte[] b = new byte[1];
                            int n = read(b, 0, 1);
                            return n == -1 ? -1 : (b[0] & 0xFF);
                        }
                        @Override public int read(byte[] b, int off, int len) throws IOException {
                            if (first) {
                                first = false;
                                Arrays.fill(b, off, off + Math.min(len, 512), (byte) 9);
                                return Math.min(len, 512);
                            }
                            started.countDown();
                            try {
                                unblock.await(5, TimeUnit.SECONDS);
                            } catch (InterruptedException e) {
                                Thread.currentThread().interrupt();
                            }
                            throw new IOException("shutdown");
                        }
                    };
                    return new TransferPolicy.DownloadResponse(200, 10_000L, null, "\"v1\"", null, null, url, blocking, unblock::countDown);
                }
                @Override public TransferPolicy.UploadResponse upload(String u, Map<String, String> h, InputStream b, long o, long t, long m, TransferPolicy.CancellationCheck c) { throw new AssertionError(); }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, pool, STORAGE);
            TransferPolicy.TransferSnapshot snap = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/teardown.bin", "teardown.bin", 10_000L, "", null, false
            ));
            assertTrue(started.await(5, TimeUnit.SECONDS), "transfer started");

            policy.shutdown();
            assertTrue(policy.isDisposed(), "policy marked disposed");
            assertTrue(policy.stagingFileFor(snap.id).isFile(), "teardown preserves resumable .part checkpoint");

            assertThrowsPolicy(policy::list, "operations after shutdown must be refused");

            TransferPolicy reloaded = new TransferPolicy(root, transport, null, DIRECT, STORAGE);
            TransferPolicy.TransferSnapshot recovered = reloaded.status(snap.id);
            assertEquals(TransferPolicy.STATE_PAUSED, recovered.state, "reloaded paused after shutdown");
            assertTrue(recovered.resumable, "reloaded resumable after shutdown");
            assertEquals(512L, recovered.bytesTransferred, "reloaded partial offset");
        } finally {
            pool.shutdownNow();
            deleteTree(root);
        }
    }
}
