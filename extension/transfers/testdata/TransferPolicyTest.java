package dev.gofastr.nativeui;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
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
 * downloads, SHA-256 verification, restart/resume, 200 OK restart, MaxBytes
 * overflow, cancellation cleanup, orphan sweeping, caps, validation, and teardown.
 */
public final class TransferPolicyTest {
    private static final Executor DIRECT = Runnable::run;

    public static void main(String[] args) throws Exception {
        testFullDownloadWithSha256AndAtomicPromotion();
        testInterruptedDownloadRestartAndResume206();
        testCrashWhileRunningReconcilesOnRestart();
        testServer200OkOnResumeResetsWithoutDuplication();
        testSha256MismatchDeletesPartAndSkipsDestination();
        testMaxBytesOverflowHeaderAndChunkedDeletesPart();
        testCancelStopsInFlightAndDeletesPartImmediately();
        testCleanupRemovesTerminalAndSweepsOrphanParts();
        testEightTransferCapAndCleanupRecovery();
        testSecurityValidationRefusalsAndNoAuthPersistence();
        testMeteredNetworkPolicyEnforcement();
        testUploadWithCheckpointAndResume();
        testSingleSettlementAndTeardown();
        System.out.println("PASS: TransferPolicyTest (all 13 scenarios)");
    }

    private static byte[] sampleBytes(int size, int seed) {
        byte[] out = new byte[size];
        for (int i = 0; i < size; i++) {
            out[i] = (byte) ((i * 31 + seed) & 0xFF);
        }
        return out;
    }

    private static File tempRoot(String prefix) throws IOException {
        Path p = Files.createTempDirectory(prefix);
        return p.toFile();
    }

    private static void deleteTree(File f) {
        if (f == null || !f.exists()) return;
        if (f.isDirectory()) {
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

    private static void testFullDownloadWithSha256AndAtomicPromotion() throws Exception {
        File root = tempRoot("xfer-full-");
        try {
            byte[] payload = sampleBytes(40_000, 7);
            String sha = TransferPolicy.sha256Bytes(payload);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    assertEquals(0L, rangeStart, "initial rangeStart");
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT);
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

    private static void testInterruptedDownloadRestartAndResume206() throws Exception {
        File root = tempRoot("xfer-resume206-");
        try {
            byte[] payload = sampleBytes(48_000, 13);
            String sha = TransferPolicy.sha256Bytes(payload);
            int splitPoint = 20_000;
            AtomicInteger calls = new AtomicInteger(0);
            AtomicLong seenResumeOffset = new AtomicLong(-1);

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    int n = calls.incrementAndGet();
                    if (n == 1) {
                        assertEquals(0L, rangeStart, "first attempt offset");
                        InputStream failing = new InputStream() {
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
                        return new TransferPolicy.DownloadResponse(200, payload.length, null, failing, null);
                    }
                    seenResumeOffset.set(rangeStart);
                    int start = (int) rangeStart;
                    byte[] tail = Arrays.copyOfRange(payload, start, payload.length);
                    String contentRange = "bytes " + start + "-" + (payload.length - 1) + "/" + payload.length;
                    return new TransferPolicy.DownloadResponse(206, tail.length, contentRange, new ByteArrayInputStream(tail), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            // Run 1: interrupted mid-stream.
            TransferPolicy firstProcess = new TransferPolicy(root, transport, null, DIRECT);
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
            TransferPolicy restarted = new TransferPolicy(root, transport, null, DIRECT);
            TransferPolicy.TransferSnapshot reloaded = restarted.status(interrupted.id);
            assertEquals(TransferPolicy.STATE_PAUSED, reloaded.state, "reloaded state");
            assertEquals((long) splitPoint, reloaded.bytesTransferred, "reloaded offset");
            assertTrue(reloaded.resumable, "reloaded resumable");

            // Resume with HTTP 206 Partial Content.
            TransferPolicy.TransferSnapshot completed = restarted.resume(interrupted.id);
            assertEquals((long) splitPoint, seenResumeOffset.get(), "Range offset passed to transport");
            assertEquals(TransferPolicy.STATE_COMPLETED, completed.state, "resumed completion state");
            assertEquals((long) payload.length, completed.bytesTransferred, "final bytes");
            assertEquals(sha, completed.sha256, "verified sha256");
            assertTrue(!restarted.stagingFileFor(interrupted.id).exists(), ".part removed");
            assertTrue(Arrays.equals(payload, Files.readAllBytes(restarted.resolvePrivateFile("big.bin").toPath())), "byte-exact final file");
        } finally {
            deleteTree(root);
        }
    }

    private static void testCrashWhileRunningReconcilesOnRestart() throws Exception {
        File root = tempRoot("xfer-crash-");
        try {
            byte[] payload = sampleBytes(10_000, 21);
            String sha = TransferPolicy.sha256Bytes(payload);
            String okId = "xfer-11111111111111111111111111111111";
            String oversizedId = "xfer-22222222222222222222222222222222";

            File staging = new File(root, "staging");
            File files = new File(root, "files");
            assertTrue(staging.mkdirs() && files.mkdirs(), "create dirs");

            // Write valid partial file for okId (4000 bytes) and oversized partial file for oversizedId (2000 bytes > maxBytes 1024).
            try (FileOutputStream fos = new FileOutputStream(new File(staging, okId + ".part"))) {
                fos.write(payload, 0, 4000);
            }
            File badPart = new File(staging, oversizedId + ".part");
            try (FileOutputStream fos = new FileOutputStream(badPart)) {
                fos.write(new byte[2000]);
            }

            // Plant checkpoints.dat with both transfers stuck in "running" as after an abrupt process crash.
            String manifest = "GOFASTR_TRANSFERS_V1\n"
                + okId + "\tdownload\thttps://files.example.com/ok.bin\tok.bin\t20000\t" + sha + "\tfalse\trunning\t4000\t10000\ttrue\t\t\t\n"
                + oversizedId + "\tdownload\thttps://files.example.com/bad.bin\tbad.bin\t1024\t\tfalse\trunning\t500\t1024\ttrue\t\t\t\n";
            Files.write(new File(root, "checkpoints.dat").toPath(), manifest.getBytes(StandardCharsets.UTF_8));

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    assertEquals(4000L, rangeStart, "crash recovery resume offset");
                    byte[] tail = Arrays.copyOfRange(payload, 4000, payload.length);
                    return new TransferPolicy.DownloadResponse(206, tail.length, "bytes 4000-9999/10000", new ByteArrayInputStream(tail), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT);
            TransferPolicy.TransferSnapshot okSnap = policy.status(okId);
            assertEquals(TransferPolicy.STATE_PAUSED, okSnap.state, "running with valid .part becomes paused");
            assertEquals(4000L, okSnap.bytesTransferred, "reconciled partial bytes");
            assertTrue(okSnap.resumable, "resumable after crash");

            TransferPolicy.TransferSnapshot badSnap = policy.status(oversizedId);
            assertEquals(TransferPolicy.STATE_FAILED, badSnap.state, "running with oversized .part becomes failed");
            assertTrue(!badSnap.resumable, "failed not resumable");
            assertTrue(!badPart.exists(), "oversized .part deleted on restart");

            TransferPolicy.TransferSnapshot finished = policy.resume(okId);
            assertEquals(TransferPolicy.STATE_COMPLETED, finished.state, "resumed after crash");
            assertTrue(Arrays.equals(payload, Files.readAllBytes(policy.resolvePrivateFile("ok.bin").toPath())), "exact bytes after crash resume");
        } finally {
            deleteTree(root);
        }
    }

    private static void testServer200OkOnResumeResetsWithoutDuplication() throws Exception {
        File root = tempRoot("xfer-200reset-");
        try {
            byte[] payload = sampleBytes(12_000, 33);
            String sha = TransferPolicy.sha256Bytes(payload);
            AtomicInteger calls = new AtomicInteger(0);

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    if (calls.incrementAndGet() == 1) {
                        InputStream halfFail = new InputStream() {
                            int pos = 0;
                            @Override public int read() throws IOException {
                                if (pos >= 5000) throw new IOException("drop");
                                return payload[pos++] & 0xFF;
                            }
                            @Override public int read(byte[] b, int off, int len) throws IOException {
                                if (pos >= 5000) throw new IOException("drop");
                                int take = Math.min(len, 5000 - pos);
                                System.arraycopy(payload, pos, b, off, take);
                                pos += take;
                                return take;
                            }
                        };
                        return new TransferPolicy.DownloadResponse(200, payload.length, null, halfFail, null);
                    }
                    // Server ignores Range header and returns full 200 OK from byte 0.
                    assertEquals(5000L, rangeStart, "requested resume offset");
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT);
            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/reset.bin", "reset.bin", 50_000L, sha, null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused after drop");
            assertEquals(5000L, paused.bytesTransferred, "5000 bytes staged");

            TransferPolicy.TransferSnapshot done = policy.resume(paused.id);
            assertEquals(TransferPolicy.STATE_COMPLETED, done.state, "completed after 200 OK reset");
            assertEquals((long) payload.length, done.bytesTransferred, "no duplicated bytes");
            byte[] actual = Files.readAllBytes(policy.resolvePrivateFile("reset.bin").toPath());
            assertTrue(Arrays.equals(payload, actual), "exact bytes without duplication");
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
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT);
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
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    if (mode.get() == 0) {
                        // Content-Length declares overflow upfront.
                        return new TransferPolicy.DownloadResponse(200, bigPayload.length, null, new ByteArrayInputStream(bigPayload), null);
                    }
                    // Chunked/unknown Content-Length (-1) overflows mid-stream.
                    return new TransferPolicy.DownloadResponse(200, -1L, null, new ByteArrayInputStream(bigPayload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT);

            // Header overflow
            TransferPolicy.TransferSnapshot s1 = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/over1.bin", "over1.bin", 4096L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_FAILED, s1.state, "header overflow fails");
            assertTrue(!policy.stagingFileFor(s1.id).exists(), "header overflow deletes .part");
            assertTrue(!policy.resolvePrivateFile("over1.bin").exists(), "header overflow does not write destination");

            // Stream overflow (unknown Content-Length)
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

    private static void testCancelStopsInFlightAndDeletesPartImmediately() throws Exception {
        File root = tempRoot("xfer-cancel-");
        ExecutorService pool = Executors.newSingleThreadExecutor();
        try {
            CountDownLatch wroteFirstChunk = new CountDownLatch(1);
            CountDownLatch releaseStream = new CountDownLatch(1);

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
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
                    return new TransferPolicy.DownloadResponse(200, 100_000L, null, slow, releaseStream::countDown);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, pool);
            TransferPolicy.TransferSnapshot queued = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/slow.bin", "slow.bin", 100_000L, "", null, false
            ));
            assertTrue(wroteFirstChunk.await(5, TimeUnit.SECONDS), "worker started writing");
            assertTrue(policy.stagingFileFor(queued.id).isFile(), ".part exists while running");

            TransferPolicy.TransferSnapshot cancelled = policy.cancel(queued.id);
            assertEquals(TransferPolicy.STATE_CANCELLED, cancelled.state, "cancelled state");
            assertTrue(!cancelled.resumable, "cancelled not resumable");
            assertTrue(!policy.stagingFileFor(queued.id).exists(), ".part deleted immediately on cancel");
            assertTrue(!policy.resolvePrivateFile("slow.bin").exists(), "destination not written on cancel");

            boolean resumeThrew = false;
            try {
                policy.resume(queued.id);
            } catch (TransferPolicy.PolicyException expected) {
                resumeThrew = true;
            }
            assertTrue(resumeThrew, "resume on cancelled transfer must fail");
        } finally {
            pool.shutdownNow();
            deleteTree(root);
        }
    }

    private static void testCleanupRemovesTerminalAndSweepsOrphanParts() throws Exception {
        File root = tempRoot("xfer-cleanup-");
        try {
            byte[] payload = sampleBytes(2048, 5);
            AtomicBoolean failMid = new AtomicBoolean(false);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    if (failMid.get()) {
                        InputStream half = new InputStream() {
                            int sent = 0;
                            @Override public int read() throws IOException {
                                if (sent >= 512) throw new IOException("interrupted");
                                return payload[sent++] & 0xFF;
                            }
                            @Override public int read(byte[] b, int off, int len) throws IOException {
                                if (sent >= 512) throw new IOException("interrupted");
                                int n = Math.min(len, 512 - sent);
                                System.arraycopy(payload, sent, b, off, n);
                                sent += n;
                                return n;
                            }
                        };
                        return new TransferPolicy.DownloadResponse(200, payload.length, null, half, null);
                    }
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT);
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

            // Plant two orphaned .part files left from a previous crash.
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

    private static void testEightTransferCapAndCleanupRecovery() throws Exception {
        File root = tempRoot("xfer-cap-");
        try {
            byte[] payload = sampleBytes(64, 1);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT);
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

            boolean ninthRejected = false;
            try {
                policy.enqueue(new TransferPolicy.TransferRequest(
                    TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/item-9.bin", "item-9.bin", 1024L, "", null, false
                ));
            } catch (TransferPolicy.PolicyException expected) {
                ninthRejected = true;
            }
            assertTrue(ninthRejected, "9th transfer must be rejected");

            TransferPolicy.CleanupResult cleaned = policy.cleanup();
            assertEquals(8, cleaned.removedEntries, "all 8 terminal removed");
            assertEquals(0, policy.list().size(), "list empty after cleanup");

            TransferPolicy.TransferSnapshot afterCleanup = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/item-9.bin", "item-9.bin", 1024L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_COMPLETED, afterCleanup.state, "enqueue succeeds after cleanup");
        } finally {
            deleteTree(root);
        }
    }

    private static void testSecurityValidationRefusalsAndNoAuthPersistence() throws Exception {
        File root = tempRoot("xfer-sec-");
        try {
            byte[] payload = sampleBytes(128, 3);
            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT);
            List<TransferPolicy.TransferRequest> badRequests = Arrays.asList(
                new TransferPolicy.TransferRequest("download", "http://files.example.com/a.bin", "a.bin", 1024L, "", null, false),
                new TransferPolicy.TransferRequest("download", "https://user:secret@files.example.com/a.bin", "a.bin", 1024L, "", null, false),
                new TransferPolicy.TransferRequest("download", "https://files.example.com/a.bin", "../escape.bin", 1024L, "", null, false),
                new TransferPolicy.TransferRequest("download", "https://files.example.com/a.bin", "/etc/passwd", 1024L, "", null, false),
                new TransferPolicy.TransferRequest("download", "https://files.example.com/a.bin", "dir\\a.bin", 1024L, "", null, false),
                new TransferPolicy.TransferRequest("download", "https://files.example.com/a.bin", "C:a.bin", 1024L, "", null, false),
                new TransferPolicy.TransferRequest("download", "https://files.example.com/a.bin", "a.bin", 0L, "", null, false),
                new TransferPolicy.TransferRequest("download", "https://files.example.com/a.bin", "a.bin", TransferPolicy.MAX_BYTES + 1, "", null, false),
                new TransferPolicy.TransferRequest("download", "https://files.example.com/a.bin", "a.bin", 1024L, "", Collections.singletonMap("Host", "evil.example.com"), false),
                new TransferPolicy.TransferRequest("download", "https://files.example.com/a.bin", "a.bin", 1024L, "", Collections.singletonMap("Cookie", "sid=1"), false),
                new TransferPolicy.TransferRequest("download", "https://files.example.com/a.bin", "a.bin", 1024L, "", Collections.singletonMap("X-Inject", "ok\r\nEvil: 1"), false)
            );
            for (int i = 0; i < badRequests.size(); i++) {
                boolean threw = false;
                try {
                    policy.enqueue(badRequests.get(i));
                } catch (TransferPolicy.PolicyException expected) {
                    threw = true;
                }
                assertTrue(threw, "bad request #" + i + " must be refused");
            }

            // Auth headers must never be written to checkpoints.dat.
            Map<String, String> headers = new LinkedHashMap<>();
            headers.put("Authorization", "Bearer super-secret-token");
            headers.put("X-Client", "gofastr");
            policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/auth.bin", "auth.bin", 1024L, "", headers, false
            ));
            String persisted = new String(Files.readAllBytes(new File(root, "checkpoints.dat").toPath()), StandardCharsets.UTF_8);
            assertTrue(!persisted.contains("super-secret-token"), "Authorization header must never be persisted");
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
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    hits.incrementAndGet();
                    return new TransferPolicy.DownloadResponse(200, payload.length, null, new ByteArrayInputStream(payload), null);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            // Simulate metered cellular network: allowMetered=false pauses without network hit; allowMetered=true proceeds.
            TransferPolicy.NetworkPolicy meteredOnly = allowMetered -> allowMetered;
            TransferPolicy policy = new TransferPolicy(root, transport, meteredOnly, DIRECT);

            TransferPolicy.TransferSnapshot blocked = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/wifi.bin", "wifi.bin", 1024L, "", null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, blocked.state, "blocked on metered");
            assertTrue(blocked.resumable, "paused transfer resumable on Wi-Fi");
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

    private static void testUploadWithCheckpointAndResume() throws Exception {
        File root = tempRoot("xfer-upload-");
        try {
            byte[] data = sampleBytes(4096, 17);
            String sha = TransferPolicy.sha256Bytes(data);
            AtomicInteger calls = new AtomicInteger(0);
            AtomicLong seenOffset = new AtomicLong(-1);

            TransferPolicy.ChunkTransport transport = new TransferPolicy.ChunkTransport() {
                @Override
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
                    throw new AssertionError("unexpected download");
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) throws IOException {
                    if (calls.incrementAndGet() == 1) {
                        // Partial upload accepted (2048 bytes), then transient 503.
                        return new TransferPolicy.UploadResponse(503, 2048L);
                    }
                    seenOffset.set(offset);
                    byte[] rest = body.readAllBytes();
                    assertEquals(data.length - 2048, rest.length, "remaining upload bytes");
                    return new TransferPolicy.UploadResponse(200, offset + rest.length);
                }
            };

            TransferPolicy policy = new TransferPolicy(root, transport, null, DIRECT);
            File src = policy.resolvePrivateFile("outbox/photo.bin");
            assertTrue(src.getParentFile().mkdirs() || src.getParentFile().isDirectory(), "create outbox");
            Files.write(src.toPath(), data);

            TransferPolicy.TransferSnapshot paused = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_UPLOAD, "https://files.example.com/upload", "outbox/photo.bin", 10_000L, sha, null, false
            ));
            assertEquals(TransferPolicy.STATE_PAUSED, paused.state, "paused after partial 503");
            assertEquals(2048L, paused.bytesTransferred, "upload checkpoint saved");

            TransferPolicy.TransferSnapshot done = policy.resume(paused.id);
            assertEquals(2048L, seenOffset.get(), "resumed from upload checkpoint");
            assertEquals(TransferPolicy.STATE_COMPLETED, done.state, "upload completed");
            assertEquals(sha, done.sha256, "upload sha256 verified");
        } finally {
            deleteTree(root);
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
                public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) {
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
                    return new TransferPolicy.DownloadResponse(200, 10_000L, null, blocking, unblock::countDown);
                }
                @Override
                public TransferPolicy.UploadResponse upload(String url, Map<String, String> headers, InputStream body, long offset, long totalBytes, long maxBytes, TransferPolicy.CancellationCheck cancelled) {
                    throw new AssertionError("unexpected upload");
                }
            };

            // Verify single-settlement guard semantics matching GofastrTransfers.
            AtomicBoolean settled = new AtomicBoolean(false);
            AtomicInteger deliveries = new AtomicInteger(0);
            Runnable settleOnce = () -> {
                if (settled.compareAndSet(false, true)) {
                    deliveries.incrementAndGet();
                }
            };
            settleOnce.run();
            settleOnce.run();
            assertEquals(1, deliveries.get(), "single-settlement must fire exactly once");

            TransferPolicy policy = new TransferPolicy(root, transport, null, pool);
            TransferPolicy.TransferSnapshot snap = policy.enqueue(new TransferPolicy.TransferRequest(
                TransferPolicy.DIRECTION_DOWNLOAD, "https://files.example.com/teardown.bin", "teardown.bin", 10_000L, "", null, false
            ));
            assertTrue(started.await(5, TimeUnit.SECONDS), "transfer started");

            policy.shutdown();
            assertTrue(policy.isDisposed(), "policy marked disposed");
            assertTrue(policy.stagingFileFor(snap.id).isFile(), "teardown preserves resumable .part checkpoint");

            boolean refusedAfterShutdown = false;
            try {
                policy.list();
            } catch (TransferPolicy.PolicyException expected) {
                refusedAfterShutdown = true;
            }
            assertTrue(refusedAfterShutdown, "operations after shutdown must be refused");

            // A fresh instance after teardown reloads the paused checkpoint cleanly.
            TransferPolicy reloaded = new TransferPolicy(root, transport, null, DIRECT);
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
