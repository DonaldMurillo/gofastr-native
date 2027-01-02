package dev.gofastr.nativeui;

import java.io.BufferedOutputStream;
import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.Closeable;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URI;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.security.SecureRandom;
import java.text.ParsePosition;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.Date;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.TimeZone;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executor;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Pure-Java state machine for bounded, resumable in-process file transfers.
 *
 * <p>Owns strict request validation, durable checkpoint persistence and reload
 * across restarts, atomic {@code .part} staging with SHA-256 verification and
 * promotion, conditional HTTP {@code 206 Partial Content} resume with
 * {@code If-Range} validation vs {@code 200 OK} restart, honest restart-from-0
 * upload retries, {@code MaxBytes} enforcement, cancellation cleanup, orphaned
 * {@code .part} crash-recovery sweeps, and HTTPS-only HTTP redirect/header
 * transport handling.
 */
public final class TransferPolicy {
    public static final int MAX_ACTIVE_TRANSFERS = 8;
    public static final long MAX_BYTES = 64L * 1024L * 1024L; // 64 MiB
    public static final int MAX_HEADERS = 8;
    public static final int MAX_URL_LENGTH = 2048;
    public static final int MAX_LOCAL_PATH_LENGTH = 256;
    public static final int MAX_HEADER_NAME_LENGTH = 64;
    public static final int MAX_HEADER_VALUE_LENGTH = 1024;
    public static final int MAX_ERROR_LENGTH = 256;
    public static final int MAX_VALIDATOR_LENGTH = 256;

    static final int CHUNK_SIZE = 16 * 1024;
    static final int WRITE_BUFFER_SIZE = 256 * 1024;
    static final long CHECKPOINT_INTERVAL_BYTES = 64L * 1024L;
    static final long PROGRESS_UPDATE_INTERVAL_NS = 50_000_000L;

    public static final String DIRECTION_DOWNLOAD = "download";
    public static final String DIRECTION_UPLOAD = "upload";

    public static final String STATE_QUEUED = "queued";
    public static final String STATE_RUNNING = "running";
    public static final String STATE_PAUSED = "paused";
    public static final String STATE_COMPLETED = "completed";
    public static final String STATE_CANCELLED = "cancelled";
    public static final String STATE_FAILED = "failed";

    private static final String MANIFEST_HEADER = "GOFASTR_TRANSFERS_V1";
    private static final long DEFAULT_AWAIT_WORKER_MS = 2_000L;
    private static final long HTTP_DATE_SKEW_MARGIN_MS = 60_000L;

    private static final Pattern TRANSFER_ID_PATTERN = Pattern.compile("^xfer-[0-9a-f]{32}$");
    private static final Pattern SHA256_PATTERN = Pattern.compile("^[0-9a-f]{64}$");
    private static final Pattern HEADER_NAME_PATTERN = Pattern.compile("^[A-Za-z][A-Za-z0-9-]{0,63}$");
    private static final Pattern CONTENT_RANGE_PATTERN = Pattern.compile("^bytes\\s+(\\d+)-(\\d+)/(\\d+|\\*)$");

    private static final Set<String> FORBIDDEN_HEADERS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "host",
        "content-length",
        "transfer-encoding",
        "connection",
        "cookie",
        "range",
        "if-range",
        "content-range",
        "keep-alive",
        "proxy-connection",
        "te",
        "trailer",
        "upgrade"
    )));

    private static final Set<String> SENSITIVE_HEADERS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "authorization",
        "proxy-authorization"
    )));

    /** Typed validation or state error with a sanitized plain message. */
    public static final class PolicyException extends Exception {
        public PolicyException(String message) {
            super(message);
        }
    }

    /** Validated enqueue request parameters. */
    public static final class TransferRequest {
        public final String direction;
        public final String url;
        public final String localPath;
        public final long maxBytes;
        public final String expectedSha256;
        public final Map<String, String> headers;
        public final boolean allowMetered;

        public TransferRequest(
                String direction,
                String url,
                String localPath,
                long maxBytes,
                String expectedSha256,
                Map<String, String> headers,
                boolean allowMetered) {
            this.direction = direction;
            this.url = url;
            this.localPath = localPath;
            this.maxBytes = maxBytes;
            this.expectedSha256 = expectedSha256 == null ? "" : expectedSha256;
            this.headers = headers == null
                ? Collections.emptyMap()
                : Collections.unmodifiableMap(new LinkedHashMap<>(headers));
            this.allowMetered = allowMetered;
        }
    }

    /** Immutable transfer metadata safe to serialize to Go (no OS paths, URLs, or headers). */
    public static final class TransferSnapshot {
        public final String id;
        public final String direction;
        public final String localPath;
        public final String state;
        public final long bytesTransferred;
        public final long totalBytes;
        public final boolean resumable;
        public final boolean allowMetered;
        public final String sha256;
        public final String error;

        public TransferSnapshot(
                String id,
                String direction,
                String localPath,
                String state,
                long bytesTransferred,
                long totalBytes,
                boolean resumable,
                boolean allowMetered,
                String sha256,
                String error) {
            this.id = id;
            this.direction = direction;
            this.localPath = localPath;
            this.state = state;
            this.bytesTransferred = bytesTransferred;
            this.totalBytes = totalBytes;
            this.resumable = resumable;
            this.allowMetered = allowMetered;
            this.sha256 = sha256 == null ? "" : sha256;
            this.error = error == null ? "" : error;
        }
    }

    /** Summary returned by {@link #cleanup()}. */
    public static final class CleanupResult {
        public final int removedEntries;
        public final int removedPartFiles;

        public CleanupResult(int removedEntries, int removedPartFiles) {
            this.removedEntries = removedEntries;
            this.removedPartFiles = removedPartFiles;
        }
    }

    /** Response returned by {@link ChunkTransport#openDownload}. */
    public static final class DownloadResponse implements Closeable {
        public final int statusCode;
        public final long contentLength;
        public final String contentRange;
        public final String etag;
        public final String lastModified;
        public final String date;
        public final String effectiveUrl;
        public final InputStream stream;
        private final Closeable closer;

        public DownloadResponse(
                int statusCode,
                long contentLength,
                String contentRange,
                String etag,
                String lastModified,
                String date,
                String effectiveUrl,
                InputStream stream,
                Closeable closer) {
            this.statusCode = statusCode;
            this.contentLength = contentLength;
            this.contentRange = contentRange;
            this.etag = etag;
            this.lastModified = lastModified;
            this.date = date;
            this.effectiveUrl = effectiveUrl;
            this.stream = stream;
            this.closer = closer;
        }

        @Override
        public void close() throws IOException {
            IOException first = null;
            if (stream != null) {
                try {
                    stream.close();
                } catch (IOException e) {
                    first = e;
                }
            }
            if (closer != null) {
                try {
                    closer.close();
                } catch (IOException e) {
                    if (first == null) first = e;
                }
            }
            if (first != null) throw first;
        }
    }

    /** Response returned by {@link ChunkTransport#upload}. */
    public static final class UploadResponse {
        public final int statusCode;
        public final long bytesAccepted;

        public UploadResponse(int statusCode, long bytesAccepted) {
            this.statusCode = statusCode;
            this.bytesAccepted = bytesAccepted;
        }
    }

    /** Cooperative cancellation/pause check passed to streaming uploads. */
    @FunctionalInterface
    public interface CancellationCheck {
        boolean shouldStop();
    }

    /** Injectable network transport seam for deterministic resume/interruption tests. */
    public interface ChunkTransport {
        DownloadResponse openDownload(
            String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource
        ) throws IOException;
        UploadResponse upload(
            String url,
            Map<String, String> headers,
            InputStream body,
            long offset,
            long totalBytes,
            long maxBytes,
            CancellationCheck cancelled) throws IOException;
    }

    /** Evaluates whether current connectivity permits a transfer with {@code allowMetered}. */
    @FunctionalInterface
    public interface NetworkPolicy {
        boolean isAllowed(boolean allowMetered);
    }

    interface FileStorage {
        /** Renames a file over its destination in one filesystem operation. */
        void replace(File source, File target) throws IOException;
        File realPath(File file) throws IOException;
        boolean isSymbolicLink(File file) throws IOException;
    }

    /** Opens an {@link HttpURLConnection} for a validated HTTPS URL. */
    @FunctionalInterface
    public interface ConnectionOpener {
        HttpURLConnection open(URL url) throws IOException;
    }

    /**
     * Pure-Java {@link HttpURLConnection} transport enforcing HTTPS-only requests,
     * strict redirect target re-validation, stripping all caller-supplied headers
     * on cross-origin redirects, conditional {@code Range}/{@code If-Range} download
     * resumes, and full-body byte-0 {@code PUT} uploads.
     */
    public static final class HttpChunkTransport implements ChunkTransport {
        public static final int CONNECT_TIMEOUT_MS = 15_000;
        public static final int READ_TIMEOUT_MS = 30_000;
        public static final int MAX_REDIRECTS = 3;
        private static final int UPLOAD_BUFFER_BYTES = 16 * 1024;

        private final ConnectionOpener opener;

        public HttpChunkTransport() {
            this(url -> (HttpURLConnection) url.openConnection());
        }

        public HttpChunkTransport(ConnectionOpener opener) {
            if (opener == null) {
                throw new IllegalArgumentException("opener is required");
            }
            this.opener = opener;
        }

        @Override
        public DownloadResponse openDownload(
                String url, Map<String, String> headers, long rangeStart, String ifRange, String validatorResource
        ) throws IOException {
            String currentUrl = url;
            Map<String, String> currentHeaders = headers == null
                ? new LinkedHashMap<>()
                : new LinkedHashMap<>(headers);
            for (int redirect = 0; redirect <= MAX_REDIRECTS; redirect++) {
                validateHttpsOrThrow(currentUrl);
                HttpURLConnection conn = opener.open(new URL(currentUrl));
                conn.setInstanceFollowRedirects(false);
                conn.setConnectTimeout(CONNECT_TIMEOUT_MS);
                conn.setReadTimeout(READ_TIMEOUT_MS);
                conn.setRequestMethod("GET");
                // An explicit encoding disables transparent decompression so offsets count representation bytes.
                conn.setRequestProperty("Accept-Encoding", "identity");
                for (Map.Entry<String, String> entry : currentHeaders.entrySet()) {
                    conn.setRequestProperty(entry.getKey(), entry.getValue());
                }
                if (rangeStart > 0 && validatorResource.equals(downloadResourceKey(currentUrl))) {
                    conn.setRequestProperty("Range", "bytes=" + rangeStart + "-");
                    conn.setRequestProperty("If-Range", ifRange);
                }
                int code = conn.getResponseCode();
                if (isRedirect(code)) {
                    String location = conn.getHeaderField("Location");
                    conn.disconnect();
                    if (redirect >= MAX_REDIRECTS) {
                        throw new IOException("Too many redirects");
                    }
                    if (location == null || location.isEmpty()) {
                        throw new IOException("Redirect without location");
                    }
                    URI base;
                    URI next;
                    try {
                        base = URI.create(currentUrl);
                        next = base.resolve(location);
                    } catch (IllegalArgumentException e) {
                        throw new IOException("Invalid redirect location");
                    }
                    String nextUrl = next.toString();
                    validateHttpsOrThrow(nextUrl);
                    if (!sameOrigin(base, next)) {
                        // Strip ALL caller-supplied headers across origin boundaries.
                        currentHeaders.clear();
                    }
                    currentUrl = nextUrl;
                    continue;
                }
                long contentLength = conn.getContentLengthLong();
                String contentRange = conn.getHeaderField("Content-Range");
                String etag = conn.getHeaderField("ETag");
                String lastModified = conn.getHeaderField("Last-Modified");
                InputStream stream = (code >= 200 && code < 300) ? conn.getInputStream() : conn.getErrorStream();
                return new DownloadResponse(
                    code, contentLength, contentRange, etag, lastModified, conn.getHeaderField("Date"),
                    currentUrl, stream, conn::disconnect
                );
            }
            throw new IOException("Too many redirects");
        }

        @Override
        public UploadResponse upload(
                String url,
                Map<String, String> headers,
                InputStream body,
                long offset,
                long totalBytes,
                long maxBytes,
                CancellationCheck cancelled) throws IOException {
            validateHttpsOrThrow(url);
            if (offset != 0L) {
                throw new IOException("Uploads must start from byte 0");
            }
            if (totalBytes < 0L || totalBytes > maxBytes) {
                throw new IOException("Upload exceeds maxBytes");
            }
            HttpURLConnection conn = opener.open(new URL(url));
            conn.setInstanceFollowRedirects(false);
            conn.setConnectTimeout(CONNECT_TIMEOUT_MS);
            conn.setReadTimeout(READ_TIMEOUT_MS);
            conn.setRequestMethod("PUT");
            conn.setDoOutput(true);
            if (headers != null) {
                for (Map.Entry<String, String> entry : headers.entrySet()) {
                    conn.setRequestProperty(entry.getKey(), entry.getValue());
                }
            }
            conn.setFixedLengthStreamingMode(totalBytes);
            long sent = 0L;
            try {
                try (OutputStream out = conn.getOutputStream()) {
                    byte[] buffer = new byte[UPLOAD_BUFFER_BYTES];
                    long left = totalBytes;
                    while (left > 0) {
                        if (cancelled != null && cancelled.shouldStop()) {
                            return new UploadResponse(499, 0L);
                        }
                        int want = (int) Math.min(buffer.length, left);
                        int read = body.read(buffer, 0, want);
                        if (read == -1) {
                            break;
                        }
                        out.write(buffer, 0, read);
                        sent += read;
                        left -= read;
                    }
                    out.flush();
                }
                int code = conn.getResponseCode();
                if (code >= 200 && code < 300) {
                    return new UploadResponse(code, sent);
                }
                // Non-2xx PUT has no server offset-query protocol; report 0 acknowledged bytes.
                return new UploadResponse(code, 0L);
            } finally {
                conn.disconnect();
            }
        }

        private static void validateHttpsOrThrow(String raw) throws IOException {
            try {
                TransferPolicy.validateUrl(raw);
            } catch (PolicyException e) {
                throw new IOException(e.getMessage());
            }
        }

        static boolean isRedirect(int code) {
            return code == 301 || code == 302 || code == 303 || code == 307 || code == 308;
        }

        static boolean sameOrigin(URI a, URI b) {
            int portA = a.getPort() == -1 ? 443 : a.getPort();
            int portB = b.getPort() == -1 ? 443 : b.getPort();
            return "https".equals(a.getScheme())
                && "https".equals(b.getScheme())
                && a.getHost() != null
                && a.getHost().equalsIgnoreCase(b.getHost())
                && portA == portB;
        }
    }

    private static final class ActiveRun {
        final long generation;
        final AtomicBoolean started = new AtomicBoolean(false);
        final AtomicBoolean pauseRequested = new AtomicBoolean(false);
        final AtomicBoolean cancelRequested = new AtomicBoolean(false);
        final CountDownLatch finished = new CountDownLatch(1);
        volatile Closeable connection;

        ActiveRun(long generation) {
            this.generation = generation;
        }

        void closeConnectionQuietly() {
            Closeable current = connection;
            if (current != null) {
                try {
                    current.close();
                } catch (IOException ignored) {
                }
            }
        }
    }

    private static final class TransferRecord {
        final String id;
        final String direction;
        final String url;
        final String localPath;
        final long maxBytes;
        final String expectedSha256;
        final boolean allowMetered;
        final Map<String, String> headers;
        String state;
        long bytesTransferred;
        long totalBytes;
        boolean resumable;
        String sha256;
        String error;
        String validator;
        String validatorResource = "";
        long generation;
        ActiveRun activeRun;
        ActiveRun unwindingRun;

        TransferRecord(
                String id,
                String direction,
                String url,
                String localPath,
                long maxBytes,
                String expectedSha256,
                boolean allowMetered,
                Map<String, String> headers,
                String state,
                long bytesTransferred,
                long totalBytes,
                boolean resumable,
                String sha256,
                String error,
                String validator) {
            this.id = id;
            this.direction = direction;
            this.url = url;
            this.localPath = localPath;
            this.maxBytes = maxBytes;
            this.expectedSha256 = expectedSha256 == null ? "" : expectedSha256;
            this.allowMetered = allowMetered;
            this.headers = new LinkedHashMap<>(headers);
            this.state = state;
            this.bytesTransferred = bytesTransferred;
            this.totalBytes = totalBytes;
            this.resumable = resumable;
            this.sha256 = sha256 == null ? "" : sha256;
            this.error = error == null ? "" : error;
            this.validator = validator == null ? "" : validator;
        }

        TransferSnapshot snapshot() {
            return new TransferSnapshot(
                id, direction, localPath, state,
                bytesTransferred, totalBytes, resumable,
                allowMetered, sha256, error
            );
        }
    }

    private final Object lock = new Object();
    private final File rootDir;
    private final File filesDir;
    private final File stagingDir;
    private final File manifestFile;
    private final File manifestTempFile;
    private final ChunkTransport transport;
    private final NetworkPolicy networkPolicy;
    private final Executor executor;
    private final FileStorage storage;
    private final SecureRandom random = new SecureRandom();
    private final Map<String, TransferRecord> records = new LinkedHashMap<>();
    private boolean disposed;

    // Package-private test seams (defaults keep production behavior deterministic and zero-overhead).
    volatile long awaitWorkerTimeoutMs = DEFAULT_AWAIT_WORKER_MS;
    volatile Runnable beforePromoteHook;
    volatile Runnable beforeUploadCompleteHook;

    TransferPolicy(
            File rootDir, ChunkTransport transport, NetworkPolicy networkPolicy, Executor executor, FileStorage storage
    ) throws IOException {
        if (rootDir == null || transport == null || executor == null || storage == null) {
            throw new IllegalArgumentException("rootDir, transport, executor, and storage are required");
        }
        this.rootDir = rootDir.getAbsoluteFile();
        this.filesDir = new File(this.rootDir, "files");
        this.stagingDir = new File(this.rootDir, "staging");
        this.manifestFile = new File(this.rootDir, "checkpoints.dat");
        this.manifestTempFile = new File(this.rootDir, "checkpoints.dat.tmp");
        this.transport = transport;
        this.networkPolicy = networkPolicy != null ? networkPolicy : allowMetered -> true;
        this.executor = executor;
        this.storage = storage;
        ensureDirectories();
        loadAndRecoverCheckpoints();
    }

    /** Returns the resolved app-private file for a validated relative path (for tests and upload reads). */
    public File resolvePrivateFile(String localPath) throws PolicyException {
        validateLocalPath(localPath);
        return resolveUnderFilesDir(localPath);
    }

    /** Returns the staging {@code .part} file for a validated transfer ID. */
    public File stagingFileFor(String transferId) throws PolicyException {
        validateTransferId(transferId);
        return new File(stagingDir, transferId + ".part");
    }

    public TransferSnapshot enqueue(TransferRequest request) throws PolicyException, IOException {
        if (request == null) {
            throw new PolicyException("Transfer request is required.");
        }
        validateDirection(request.direction);
        validateUrl(request.url);
        validateLocalPath(request.localPath);
        if (request.maxBytes < 1 || request.maxBytes > MAX_BYTES) {
            throw new PolicyException("Transfer maxBytes must be between 1 and 67108864.");
        }
        if (!request.expectedSha256.isEmpty()) {
            validateSha256(request.expectedSha256);
        }
        validateHeaders(request.headers);

        String id;
        long generation;
        ActiveRun run;
        synchronized (lock) {
            ensureNotDisposed();
            if (records.size() >= MAX_ACTIVE_TRANSFERS) {
                throw new PolicyException("Maximum tracked transfers reached; run cleanup first.");
            }
            for (TransferRecord existing : records.values()) {
                if (!existing.localPath.equals(request.localPath) || !isActiveState(existing.state)) {
                    continue;
                }
                if (DIRECTION_DOWNLOAD.equals(request.direction)) {
                    throw new PolicyException("An active transfer already targets this local path.");
                }
                if (DIRECTION_DOWNLOAD.equals(existing.direction)) {
                    throw new PolicyException("An active download already targets this local path.");
                }
            }
            long initialTotal = 0;
            if (DIRECTION_UPLOAD.equals(request.direction)) {
                File source = resolveUnderFilesDir(request.localPath);
                if (!isRegularFileInside(source, filesDir)) {
                    throw new PolicyException("Upload source file does not exist in private storage.");
                }
                long len = source.length();
                if (len > request.maxBytes) {
                    throw new PolicyException("Upload source file exceeds maxBytes.");
                }
                initialTotal = len;
            }
            id = generateTransferId();
            TransferRecord record = new TransferRecord(
                id,
                request.direction,
                request.url,
                request.localPath,
                request.maxBytes,
                request.expectedSha256,
                request.allowMetered,
                request.headers,
                STATE_QUEUED,
                0L,
                initialTotal,
                true,
                "",
                "",
                ""
            );
            record.generation = 1L;
            run = new ActiveRun(record.generation);
            record.activeRun = run;
            generation = record.generation;
            records.put(id, record);
            saveCheckpointsLocked();
        }

        scheduleRun(id, generation, run);
        synchronized (lock) {
            TransferRecord current = records.get(id);
            if (current == null) {
                throw new PolicyException("Transfer no longer exists.");
            }
            return current.snapshot();
        }
    }

    public TransferSnapshot status(String transferId) throws PolicyException {
        validateTransferId(transferId);
        synchronized (lock) {
            ensureNotDisposed();
            TransferRecord record = records.get(transferId);
            if (record == null) {
                throw new PolicyException("Unknown transfer identifier.");
            }
            return record.snapshot();
        }
    }

    public List<TransferSnapshot> list() throws PolicyException {
        synchronized (lock) {
            ensureNotDisposed();
            List<TransferSnapshot> out = new ArrayList<>(records.size());
            for (TransferRecord record : records.values()) {
                out.add(record.snapshot());
            }
            return Collections.unmodifiableList(out);
        }
    }

    public TransferSnapshot pause(String transferId) throws PolicyException, IOException {
        validateTransferId(transferId);
        ActiveRun previousRun = null;
        synchronized (lock) {
            ensureNotDisposed();
            TransferRecord record = records.get(transferId);
            if (record == null) {
                throw new PolicyException("Unknown transfer identifier.");
            }
            if (isTerminalState(record.state) || STATE_PAUSED.equals(record.state)) {
                return record.snapshot();
            }
            previousRun = record.activeRun;
            if (previousRun != null) {
                previousRun.pauseRequested.set(true);
                record.unwindingRun = previousRun;
            }
            record.generation++;
            record.activeRun = null;
            record.state = STATE_PAUSED;
            record.resumable = true;
            record.error = "";
            if (DIRECTION_DOWNLOAD.equals(record.direction)) {
                File part = partFile(record.id);
                if (part.isFile()) {
                    long len = part.length();
                    if (len <= record.maxBytes) {
                        record.bytesTransferred = len;
                    }
                }
            } else {
                // Plain PUT has no server offset-query protocol; reset upload progress to byte 0.
                record.bytesTransferred = 0L;
            }
            saveCheckpointsLocked();
        }
        if (previousRun != null) {
            previousRun.closeConnectionQuietly();
            if (previousRun.started.get()) {
                awaitQuietly(previousRun.finished, awaitWorkerTimeoutMs);
            }
            synchronized (lock) {
                ensureNotDisposed();
                TransferRecord record = records.get(transferId);
                if (record != null) {
                    if (record.unwindingRun == previousRun && previousRun.finished.getCount() == 0) {
                        record.unwindingRun = null;
                    }
                    if (STATE_PAUSED.equals(record.state) && DIRECTION_DOWNLOAD.equals(record.direction)) {
                        File part = partFile(record.id);
                        if (part.isFile() && part.length() <= record.maxBytes) {
                            record.bytesTransferred = part.length();
                            saveCheckpointsLocked();
                        }
                    }
                    return record.snapshot();
                }
            }
        }
        synchronized (lock) {
            TransferRecord record = records.get(transferId);
            if (record == null) {
                throw new PolicyException("Unknown transfer identifier.");
            }
            return record.snapshot();
        }
    }

    public TransferSnapshot resume(String transferId) throws PolicyException, IOException {
        validateTransferId(transferId);
        ActiveRun unwinding;
        synchronized (lock) {
            ensureNotDisposed();
            TransferRecord record = records.get(transferId);
            if (record == null) {
                throw new PolicyException("Unknown transfer identifier.");
            }
            unwinding = record.unwindingRun;
        }
        if (unwinding != null && unwinding.started.get() && unwinding.finished.getCount() > 0) {
            awaitQuietly(unwinding.finished, awaitWorkerTimeoutMs);
        }

        long generation;
        ActiveRun run;
        synchronized (lock) {
            ensureNotDisposed();
            TransferRecord record = records.get(transferId);
            if (record == null) {
                throw new PolicyException("Unknown transfer identifier.");
            }
            if (record.unwindingRun != null) {
                if (record.unwindingRun.started.get() && record.unwindingRun.finished.getCount() > 0) {
                    throw new PolicyException("Previous transfer worker is still stopping.");
                }
                record.unwindingRun = null;
            }
            if (STATE_QUEUED.equals(record.state) || STATE_RUNNING.equals(record.state)) {
                return record.snapshot();
            }
            if (!STATE_PAUSED.equals(record.state)) {
                throw new PolicyException("Only paused transfers can be resumed.");
            }
            if (DIRECTION_DOWNLOAD.equals(record.direction)) {
                File part = partFile(record.id);
                if (part.exists()) {
                    if (!isRegularFileInside(part, stagingDir) || part.length() > record.maxBytes) {
                        deleteQuietly(part);
                        record.state = STATE_FAILED;
                        record.resumable = false;
                        record.bytesTransferred = 0;
                        record.validator = "";
                        record.error = "Staged partial file exceeded limits.";
                        saveCheckpointsLocked();
                        return record.snapshot();
                    }
                    if (part.length() > 0 && record.validator.isEmpty()) {
                        // No persisted strong ETag or Last-Modified validator: restart cleanly from byte 0.
                        deleteQuietly(part);
                        record.bytesTransferred = 0;
                        record.totalBytes = 0;
                    } else {
                        record.bytesTransferred = part.length();
                    }
                } else {
                    record.bytesTransferred = 0;
                    record.validator = "";
                }
            } else {
                File source = resolveUnderFilesDir(record.localPath);
                if (!isRegularFileInside(source, filesDir) || source.length() > record.maxBytes) {
                    record.state = STATE_FAILED;
                    record.resumable = false;
                    record.bytesTransferred = 0;
                    record.error = "Upload source file is unavailable or oversized.";
                    saveCheckpointsLocked();
                    return record.snapshot();
                }
                record.totalBytes = source.length();
                // Always restart uploads cleanly from byte 0 until a server offset-query protocol exists.
                record.bytesTransferred = 0L;
            }
            record.state = STATE_QUEUED;
            record.resumable = true;
            record.error = "";
            record.generation++;
            generation = record.generation;
            run = new ActiveRun(generation);
            record.activeRun = run;
            saveCheckpointsLocked();
        }

        scheduleRun(transferId, generation, run);
        synchronized (lock) {
            TransferRecord current = records.get(transferId);
            if (current == null) {
                throw new PolicyException("Unknown transfer identifier.");
            }
            return current.snapshot();
        }
    }

    public TransferSnapshot cancel(String transferId) throws PolicyException, IOException {
        validateTransferId(transferId);
        ActiveRun previousRun;
        synchronized (lock) {
            ensureNotDisposed();
            TransferRecord record = records.get(transferId);
            if (record == null) {
                throw new PolicyException("Unknown transfer identifier.");
            }
            previousRun = record.activeRun;
            if (previousRun != null) {
                previousRun.cancelRequested.set(true);
            }
            record.generation++;
            record.activeRun = null;
            record.unwindingRun = null;
            record.headers.clear();
            record.state = STATE_CANCELLED;
            record.resumable = false;
            record.bytesTransferred = 0;
            record.sha256 = "";
            record.error = "";
            record.validator = "";
            deleteQuietly(partFile(transferId));
            saveCheckpointsLocked();
        }
        if (previousRun != null) {
            previousRun.closeConnectionQuietly();
            if (previousRun.started.get()) {
                awaitQuietly(previousRun.finished, awaitWorkerTimeoutMs);
            }
        }
        synchronized (lock) {
            if (previousRun != null && !disposed) {
                deleteQuietly(partFile(transferId));
            }
            TransferRecord record = records.get(transferId);
            if (record == null) {
                throw new PolicyException("Unknown transfer identifier.");
            }
            return record.snapshot();
        }
    }

    public CleanupResult cleanup() throws PolicyException, IOException {
        synchronized (lock) {
            ensureNotDisposed();
            int removedEntries = 0;
            Set<String> activeIds = new HashSet<>();
            List<String> toRemove = new ArrayList<>();
            for (TransferRecord record : records.values()) {
                if (isTerminalState(record.state)) {
                    toRemove.add(record.id);
                    removedEntries++;
                } else {
                    activeIds.add(record.id);
                }
            }
            for (String id : toRemove) {
                records.remove(id);
            }
            int removedParts = 0;
            File[] staged = stagingDir.listFiles();
            if (staged != null) {
                for (File candidate : staged) {
                    String name = candidate.getName();
                    if (!name.endsWith(".part")) {
                        continue;
                    }
                    String ownerId = name.substring(0, name.length() - ".part".length());
                    if (!activeIds.contains(ownerId)) {
                        if (deleteRecursiveQuietly(candidate)) {
                            removedParts++;
                        }
                    }
                }
            }
            deleteQuietly(manifestTempFile);
            saveCheckpointsLocked();
            return new CleanupResult(removedEntries, removedParts);
        }
    }

    /** Stops in-flight workers cleanly on teardown while preserving resumable checkpoints. */
    public void shutdown() {
        List<ActiveRun> runs = new ArrayList<>();
        synchronized (lock) {
            if (disposed) {
                return;
            }
            disposed = true;
            for (TransferRecord record : records.values()) {
                if (record.activeRun != null) {
                    record.activeRun.pauseRequested.set(true);
                    runs.add(record.activeRun);
                    record.activeRun = null;
                }
                if (record.unwindingRun != null) {
                    runs.add(record.unwindingRun);
                    record.unwindingRun = null;
                }
                if (STATE_QUEUED.equals(record.state) || STATE_RUNNING.equals(record.state)) {
                    record.generation++;
                    record.state = STATE_PAUSED;
                    record.resumable = true;
                    if (DIRECTION_DOWNLOAD.equals(record.direction)) {
                        File part = partFile(record.id);
                        if (part.isFile() && part.length() <= record.maxBytes) {
                            record.bytesTransferred = part.length();
                        }
                    } else {
                        record.bytesTransferred = 0L;
                    }
                }
            }
            try {
                saveCheckpointsLocked();
            } catch (IOException ignored) {
            }
        }
        for (ActiveRun run : runs) {
            run.closeConnectionQuietly();
            if (run.started.get()) {
                awaitQuietly(run.finished, awaitWorkerTimeoutMs);
            }
        }
    }

    public boolean isDisposed() {
        synchronized (lock) {
            return disposed;
        }
    }

    private void scheduleRun(String transferId, long generation, ActiveRun run) {
        executor.execute(() -> executeTransfer(transferId, generation, run));
    }

    private void executeTransfer(String transferId, long generation, ActiveRun run) {
        String direction;
        String url;
        String localPath;
        long maxBytes;
        String expectedSha256;
        Map<String, String> headers;
        long startOffset;
        long knownTotal;
        String storedValidator;
        String validatorResource;

        try {
            synchronized (lock) {
                TransferRecord record = records.get(transferId);
                if (disposed || record == null || record.generation != generation || run.cancelRequested.get() || run.pauseRequested.get()) {
                    return;
                }
                if (!networkPolicy.isAllowed(record.allowMetered)) {
                    record.state = STATE_PAUSED;
                    record.resumable = true;
                    record.activeRun = null;
                    saveCheckpointsQuietlyLocked();
                    return;
                }
                run.started.set(true);
                record.state = STATE_RUNNING;
                record.resumable = true;
                record.error = "";
                direction = record.direction;
                url = record.url;
                localPath = record.localPath;
                maxBytes = record.maxBytes;
                expectedSha256 = record.expectedSha256;
                headers = new LinkedHashMap<>(record.headers);
                knownTotal = record.totalBytes;
                storedValidator = record.validator == null ? "" : record.validator;
                validatorResource = record.validatorResource;
                if (DIRECTION_DOWNLOAD.equals(direction)) {
                    File part = partFile(transferId);
                    long partLen = part.isFile() ? part.length() : 0L;
                    if (partLen > 0 && (storedValidator.isEmpty() || (knownTotal > 0 && partLen >= knownTotal))) {
                        // Restart when a range cannot be validated or starts at the end of the file.
                        deleteQuietly(part);
                        partLen = 0L;
                        knownTotal = 0L;
                        record.totalBytes = 0L;
                    }
                    startOffset = partLen;
                    record.bytesTransferred = startOffset;
                } else {
                    startOffset = 0L;
                    record.bytesTransferred = 0L;
                }
                saveCheckpointsQuietlyLocked();
            }

            if (DIRECTION_DOWNLOAD.equals(direction)) {
                executeDownload(
                    transferId, generation, run, url, localPath, maxBytes,
                    expectedSha256, headers, startOffset, knownTotal, storedValidator, validatorResource
                );
            } else {
                executeUpload(transferId, generation, run, url, localPath, maxBytes, expectedSha256, headers);
            }
        } finally {
            run.finished.countDown();
            if (run.cancelRequested.get()) {
                deleteQuietly(partFile(transferId));
            }
        }
    }

    private void executeDownload(
            String transferId,
            long generation,
            ActiveRun run,
            String url,
            String localPath,
            long maxBytes,
            String expectedSha256,
            Map<String, String> headers,
            long startOffset,
            long knownTotal,
            String storedValidator,
            String validatorResource) {
        File part = partFile(transferId);
        if (startOffset > maxBytes) {
            deleteQuietly(part);
            failTransfer(transferId, generation, "Transfer exceeded maximum byte limit.", true);
            return;
        }

        DownloadResponse response = null;
        OutputStream out = null;
        try {
            long currentStart = startOffset;
            long currentKnownTotal = knownTotal;
            String currentValidator = storedValidator;
            String currentResource = validatorResource;
            int status;
            long expectedTotal = -1L;
            long rangeEndExclusive = -1L;
            boolean append;
            long written;

            while (true) {
                String ifRangeToSend = currentStart > 0 ? currentValidator : "";
                response = transport.openDownload(
                    url, Collections.unmodifiableMap(headers), currentStart, ifRangeToSend, currentResource
                );
                if (response == null) {
                    pauseTransfer(transferId, generation, part, maxBytes);
                    return;
                }
                run.connection = response;
                if (run.cancelRequested.get()) {
                    return;
                }
                if (run.pauseRequested.get()) {
                    pauseTransfer(transferId, generation, part, maxBytes);
                    return;
                }

                status = response.statusCode;
                if (status == 206) {
                    ContentRange range = parseContentRange(response.contentRange);
                    boolean representationChanged = currentStart > 0
                        && (!currentResource.equals(downloadResourceKey(response.effectiveUrl))
                            || !validatorMatchesOnPartial(currentValidator, response.etag, response.lastModified)
                            || (range != null && range.total >= 0 && currentKnownTotal > 0
                                && range.total != currentKnownTotal));
                    if (representationChanged) {
                        closeQuietly(response);
                        response = null;
                        run.connection = null;
                        currentStart = 0L;
                        currentKnownTotal = 0L;
                        currentValidator = "";
                        currentResource = "";
                        continue;
                    }
                    if (range == null || currentStart == 0 || range.start != currentStart) {
                        failTransfer(transferId, generation, "Server returned an invalid Content-Range response.", true);
                        return;
                    }
                    expectedTotal = range.total >= 0 ? range.total : currentKnownTotal;
                    if (expectedTotal > maxBytes || range.end >= maxBytes) {
                        failTransfer(transferId, generation, "Transfer exceeded maximum byte limit.", true);
                        return;
                    }
                    rangeEndExclusive = range.end + 1;
                    if ((expectedTotal > 0 && rangeEndExclusive > expectedTotal)
                            || (response.contentLength >= 0 && response.contentLength != rangeEndExclusive - currentStart)) {
                        failTransfer(transferId, generation, "Server returned an invalid Content-Range response.", true);
                        return;
                    }
                    append = true;
                    written = currentStart;
                    break;
                } else if (status == 200) {
                    if (response.contentLength > maxBytes) {
                        deleteQuietly(part);
                        failTransfer(transferId, generation, "Transfer exceeded maximum byte limit.", true);
                        return;
                    }
                    expectedTotal = response.contentLength >= 0 ? response.contentLength : -1L;
                    rangeEndExclusive = expectedTotal;
                    append = false;
                    written = 0L;
                    currentResource = downloadResourceKey(response.effectiveUrl);
                    currentValidator = currentResource.isEmpty()
                        ? "" : selectValidator(response.etag, response.lastModified, response.date);
                    break;
                } else if (status >= 400 && status < 500 && status != 429) {
                    deleteQuietly(part);
                    failTransfer(transferId, generation, "Remote server rejected transfer with HTTP " + status + ".", true);
                    return;
                } else {
                    // Transient 5xx or 429: keep checkpoint and pause for explicit resume.
                    pauseTransfer(transferId, generation, part, maxBytes);
                    return;
                }
            }

            ensureDirectories();
            if (storage.isSymbolicLink(part) || (append && (!part.isFile() || part.length() != written))) {
                throw new PolicyException("Staged partial file is unavailable.");
            }
            out = new BufferedOutputStream(new FileOutputStream(part, append), WRITE_BUFFER_SIZE);
            MessageDigest streamDigest = null;
            if (!append && written == 0L) {
                try {
                    streamDigest = MessageDigest.getInstance("SHA-256");
                } catch (NoSuchAlgorithmException e) {
                    throw new IllegalStateException("SHA-256 unavailable", e);
                }
            }
            updateDownloadValidator(
                transferId, generation, currentValidator, currentResource, written, Math.max(0L, expectedTotal)
            );
            byte[] buffer = new byte[CHUNK_SIZE];
            long sinceCheckpoint = 0L;
            long sinceProgressBytes = 0L;
            long lastProgressNs = System.nanoTime();
            boolean firstChunkPersisted = false;
            InputStream stream = response.stream;
            if (stream == null) {
                throw new IOException("Empty response body");
            }

            while (true) {
                if (run.cancelRequested.get()) {
                    closeQuietly(out);
                    out = null;
                    deleteQuietly(part);
                    return;
                }
                if (run.pauseRequested.get()) {
                    out.flush();
                    closeQuietly(out);
                    out = null;
                    pauseTransfer(transferId, generation, part, maxBytes);
                    return;
                }

                int read = stream.read(buffer);
                if (read == -1) {
                    break;
                }
                if (read == 0) {
                    continue;
                }
                if (written + read > maxBytes) {
                    closeQuietly(out);
                    out = null;
                    deleteQuietly(part);
                    failTransfer(transferId, generation, "Transfer exceeded maximum byte limit.", true);
                    return;
                }
                if (rangeEndExclusive >= 0 && written + read > rangeEndExclusive) {
                    closeQuietly(out);
                    out = null;
                    deleteQuietly(part);
                    failTransfer(transferId, generation, "Transfer response exceeded declared length.", true);
                    return;
                }
                out.write(buffer, 0, read);
                if (streamDigest != null) {
                    streamDigest.update(buffer, 0, read);
                }
                written += read;
                sinceCheckpoint += read;
                sinceProgressBytes += read;
                if (!firstChunkPersisted || sinceCheckpoint >= CHECKPOINT_INTERVAL_BYTES) {
                    out.flush();
                    firstChunkPersisted = true;
                    sinceCheckpoint = 0L;
                    sinceProgressBytes = 0L;
                    lastProgressNs = System.nanoTime();
                    updateProgress(transferId, generation, written, Math.max(0L, expectedTotal), true);
                } else {
                    long nowNs = System.nanoTime();
                    if (sinceProgressBytes >= CHUNK_SIZE || (nowNs - lastProgressNs) >= PROGRESS_UPDATE_INTERVAL_NS) {
                        sinceProgressBytes = 0L;
                        lastProgressNs = nowNs;
                        updateProgress(transferId, generation, written, Math.max(0L, expectedTotal), false);
                    }
                }
            }

            out.flush();
            closeQuietly(out);
            out = null;

            if (run.cancelRequested.get()) {
                deleteQuietly(part);
                return;
            }
            if (run.pauseRequested.get()) {
                pauseTransfer(transferId, generation, part, maxBytes);
                return;
            }

            // A partial response proves completion only if the body fills the range and reaches a known total.
            if ((rangeEndExclusive >= 0 && written != rangeEndExclusive)
                    || (status == 206 && written != expectedTotal)) {
                pauseTransfer(transferId, generation, part, maxBytes);
                return;
            }

            String actualSha256 = streamDigest != null
                ? toHexLower(streamDigest.digest())
                : sha256File(part);
            if (!expectedSha256.isEmpty() && !expectedSha256.equals(actualSha256)) {
                deleteQuietly(part);
                failTransfer(transferId, generation, "SHA-256 checksum mismatch.", true);
                return;
            }

            Runnable hook = beforePromoteHook;
            if (hook != null) {
                hook.run();
            }

            synchronized (lock) {
                TransferRecord record = records.get(transferId);
                if (disposed || record == null || record.generation != generation || run.cancelRequested.get()) {
                    if (run.cancelRequested.get()) {
                        deleteQuietly(part);
                    }
                    return;
                }
                File target = resolveUnderFilesDir(localPath);
                File parent = target.getParentFile();
                if (parent != null && !parent.exists() && !parent.mkdirs()) {
                    throw new IOException("Could not create destination directory");
                }
                if (!isDirectoryInside(parent, filesDir) || storage.isSymbolicLink(target)) {
                    deleteQuietly(part);
                    throw new PolicyException("Destination path escapes app-private storage.");
                }
                storage.replace(part, target);
                record.state = STATE_COMPLETED;
                record.resumable = false;
                record.bytesTransferred = written;
                record.totalBytes = written;
                record.sha256 = actualSha256;
                record.error = "";
                record.validator = "";
                record.activeRun = null;
                saveCheckpointsLocked();
            }
        } catch (IOException e) {
            closeQuietly(out);
            out = null;
            if (run.cancelRequested.get()) {
                deleteQuietly(part);
                return;
            }
            pauseTransfer(transferId, generation, part, maxBytes);
        } catch (PolicyException e) {
            closeQuietly(out);
            out = null;
            deleteQuietly(part);
            failTransfer(transferId, generation, sanitizeError(e.getMessage()), true);
        } finally {
            closeQuietly(out);
            closeQuietly(response);
            run.connection = null;
        }
    }

    private void executeUpload(
            String transferId,
            long generation,
            ActiveRun run,
            String url,
            String localPath,
            long maxBytes,
            String expectedSha256,
            Map<String, String> headers) {
        FileInputStream input = null;
        try {
            File source = resolveUnderFilesDir(localPath);
            if (!isRegularFileInside(source, filesDir)) {
                failTransfer(transferId, generation, "Upload source file is unavailable.", false);
                return;
            }
            long totalLength = source.length();
            if (totalLength > maxBytes) {
                failTransfer(transferId, generation, "Upload source file exceeds maximum byte limit.", false);
                return;
            }
            String actualSha256 = sha256File(source);
            if (!expectedSha256.isEmpty() && !expectedSha256.equals(actualSha256)) {
                failTransfer(transferId, generation, "SHA-256 checksum mismatch.", false);
                return;
            }

            // Always stream the full local file from byte 0; plain PUT has no server offset-query protocol.
            input = new FileInputStream(source);
            UploadResponse response = transport.upload(
                url,
                Collections.unmodifiableMap(headers),
                input,
                0L,
                totalLength,
                maxBytes,
                () -> run.cancelRequested.get() || run.pauseRequested.get()
            );

            if (run.cancelRequested.get()) {
                return;
            }
            if (run.pauseRequested.get()) {
                pauseUpload(transferId, generation, 0L, totalLength);
                return;
            }
            if (response == null) {
                pauseUpload(transferId, generation, 0L, totalLength);
                return;
            }
            if (response.statusCode >= 200 && response.statusCode < 300) {
                if (response.bytesAccepted >= 0 && response.bytesAccepted < totalLength) {
                    // Never mark a truncated upload as completed; reset to byte 0 for clean retry.
                    pauseUpload(transferId, generation, 0L, totalLength);
                    return;
                }
                Runnable hook = beforeUploadCompleteHook;
                if (hook != null) {
                    hook.run();
                }
                synchronized (lock) {
                    TransferRecord record = records.get(transferId);
                    if (disposed || record == null || record.generation != generation || run.cancelRequested.get()) {
                        return;
                    }
                    record.state = STATE_COMPLETED;
                    record.resumable = false;
                    record.bytesTransferred = totalLength;
                    record.totalBytes = totalLength;
                    record.sha256 = actualSha256;
                    record.error = "";
                    record.activeRun = null;
                    saveCheckpointsLocked();
                }
            } else if (response.statusCode >= 400 && response.statusCode < 500 && response.statusCode != 429) {
                failTransfer(transferId, generation, "Remote server rejected upload with HTTP " + response.statusCode + ".", false);
            } else {
                // Non-2xx transient error (5xx / 429 / 3xx): do NOT treat client socket bytes as server progress.
                pauseUpload(transferId, generation, 0L, totalLength);
            }
        } catch (IOException e) {
            if (run.cancelRequested.get()) {
                return;
            }
            pauseUpload(transferId, generation, 0L, -1L);
        } catch (PolicyException e) {
            failTransfer(transferId, generation, sanitizeError(e.getMessage()), false);
        } finally {
            closeQuietly(input);
        }
    }

    private void updateDownloadValidator(
            String transferId,
            long generation,
            String validator,
            String validatorResource,
            long bytesTransferred,
            long totalBytes) throws IOException {
        synchronized (lock) {
            TransferRecord record = records.get(transferId);
            if (disposed || record == null || record.generation != generation) {
                return;
            }
            record.validator = validator == null ? "" : validator;
            record.validatorResource = validatorResource;
            record.bytesTransferred = Math.max(0L, Math.min(bytesTransferred, record.maxBytes));
            if (totalBytes >= 0) {
                record.totalBytes = Math.min(totalBytes, record.maxBytes);
            }
            // The new representation's bytes must not reach disk under the previous validator.
            saveCheckpointsLocked();
        }
    }

    private void updateProgress(String transferId, long generation, long bytesTransferred, long totalBytes, boolean persist) {
        synchronized (lock) {
            TransferRecord record = records.get(transferId);
            if (disposed || record == null || record.generation != generation) {
                return;
            }
            record.bytesTransferred = Math.max(0L, Math.min(bytesTransferred, record.maxBytes));
            if (totalBytes >= 0) {
                record.totalBytes = Math.min(totalBytes, record.maxBytes);
            }
            if (persist) {
                saveCheckpointsQuietlyLocked();
            }
        }
    }

    private void pauseTransfer(String transferId, long generation, File part, long maxBytes) {
        synchronized (lock) {
            TransferRecord record = records.get(transferId);
            if (disposed || record == null || record.generation != generation) {
                return;
            }
            long len = (part != null && part.isFile()) ? part.length() : 0L;
            if (len > maxBytes) {
                deleteQuietly(part);
                record.state = STATE_FAILED;
                record.resumable = false;
                record.bytesTransferred = 0;
                record.validator = "";
                record.error = "Transfer exceeded maximum byte limit.";
            } else {
                record.state = STATE_PAUSED;
                record.resumable = true;
                record.bytesTransferred = len;
                record.error = "";
            }
            record.activeRun = null;
            saveCheckpointsQuietlyLocked();
        }
    }

    private void pauseUpload(String transferId, long generation, long offset, long totalLength) {
        synchronized (lock) {
            TransferRecord record = records.get(transferId);
            if (disposed || record == null || record.generation != generation) {
                return;
            }
            record.state = STATE_PAUSED;
            record.resumable = true;
            // Always reset upload offset to 0 until a server offset-query protocol exists.
            record.bytesTransferred = 0L;
            if (totalLength >= 0) {
                record.totalBytes = Math.min(totalLength, record.maxBytes);
            }
            record.error = "";
            record.activeRun = null;
            saveCheckpointsQuietlyLocked();
        }
    }

    private void failTransfer(String transferId, long generation, String message, boolean deletePart) {
        if (deletePart) {
            deleteQuietly(partFile(transferId));
        }
        synchronized (lock) {
            TransferRecord record = records.get(transferId);
            if (disposed || record == null || record.generation != generation) {
                return;
            }
            record.state = STATE_FAILED;
            record.resumable = false;
            record.bytesTransferred = 0;
            record.sha256 = "";
            record.validator = "";
            record.error = sanitizeError(message);
            record.activeRun = null;
            saveCheckpointsQuietlyLocked();
        }
    }

    private void loadAndRecoverCheckpoints() throws IOException {
        synchronized (lock) {
            if (!manifestFile.isFile()) {
                return;
            }
            try (BufferedReader reader = new BufferedReader(
                    new InputStreamReader(new FileInputStream(manifestFile), StandardCharsets.UTF_8))) {
                if (!MANIFEST_HEADER.equals(reader.readLine())) {
                    return;
                }
                String line;
                while (records.size() < MAX_ACTIVE_TRANSFERS && (line = reader.readLine()) != null) {
                    if (line.isEmpty()) continue;
                    TransferRecord record = parseRecordLine(line);
                    if (record == null || records.containsKey(record.id)) continue;
                    reconcileOnRestart(record);
                    records.put(record.id, record);
                }
            }
            saveCheckpointsLocked();
        }
    }

    private void reconcileOnRestart(TransferRecord record) {
        File part = partFile(record.id);
        if (STATE_RUNNING.equals(record.state) || STATE_QUEUED.equals(record.state) || STATE_PAUSED.equals(record.state)) {
            if (DIRECTION_DOWNLOAD.equals(record.direction)) {
                if (part.exists()) {
                    if (!isRegularFileInside(part, stagingDir)
                            || part.length() > record.maxBytes
                            || (record.totalBytes > 0 && part.length() > record.totalBytes)) {
                        deleteRecursiveQuietly(part);
                        record.state = STATE_FAILED;
                        record.resumable = false;
                        record.bytesTransferred = 0;
                        record.validator = "";
                        record.error = "Interrupted transfer exceeded limits and was cleaned up.";
                    } else {
                        record.state = STATE_PAUSED;
                        record.resumable = true;
                        record.bytesTransferred = part.length();
                        record.error = "";
                    }
                } else if (record.bytesTransferred == 0) {
                    record.state = STATE_PAUSED;
                    record.resumable = true;
                    record.error = "";
                } else {
                    record.state = STATE_FAILED;
                    record.resumable = false;
                    record.bytesTransferred = 0;
                    record.validator = "";
                    record.error = "Staged partial file missing after restart.";
                }
            } else {
                try {
                    File source = resolveUnderFilesDir(record.localPath);
                    if (isRegularFileInside(source, filesDir) && source.length() <= record.maxBytes) {
                        record.state = STATE_PAUSED;
                        record.resumable = true;
                        record.totalBytes = source.length();
                        record.bytesTransferred = 0L;
                        record.error = "";
                    } else {
                        record.state = STATE_FAILED;
                        record.resumable = false;
                        record.bytesTransferred = 0;
                        record.error = "Upload source file unavailable after restart.";
                    }
                } catch (PolicyException e) {
                    record.state = STATE_FAILED;
                    record.resumable = false;
                    record.bytesTransferred = 0;
                    record.error = "Invalid upload path after restart.";
                }
            }
        } else {
            // Terminal states must never retain a staged .part file or remain resumable.
            deleteRecursiveQuietly(part);
            record.resumable = false;
            record.validator = "";
            if (!STATE_FAILED.equals(record.state)) {
                record.error = "";
            }
        }
    }

    private void saveCheckpointsQuietlyLocked() {
        try {
            saveCheckpointsLocked();
        } catch (IOException ignored) {
        }
    }

    private void saveCheckpointsLocked() throws IOException {
        ensureDirectories();
        StringBuilder sb = new StringBuilder();
        sb.append(MANIFEST_HEADER).append('\n');
        for (TransferRecord r : records.values()) {
            sb.append(encodeField(r.id)).append('\t')
              .append(encodeField(r.direction)).append('\t')
              .append(encodeField(r.url)).append('\t')
              .append(encodeField(r.localPath)).append('\t')
              .append(r.maxBytes).append('\t')
              .append(encodeField(r.expectedSha256)).append('\t')
              .append(r.allowMetered).append('\t')
              .append(encodeField(r.state)).append('\t')
              .append(r.bytesTransferred).append('\t')
              .append(r.totalBytes).append('\t')
              .append(r.resumable).append('\t')
              .append(encodeField(r.sha256)).append('\t')
              .append(encodeField(r.error)).append('\t')
              .append(encodePersistableHeaders(r.headers)).append('\t')
              .append(encodeField(r.validator)).append('\t')
              .append(encodeField(r.validator.isEmpty() ? "" : r.validatorResource)).append('\n');
        }
        byte[] data = sb.toString().getBytes(StandardCharsets.UTF_8);
        try (FileOutputStream fos = new FileOutputStream(manifestTempFile, false)) {
            fos.write(data);
            fos.flush();
            try {
                fos.getFD().sync();
            } catch (IOException ignored) {
            }
        }
        storage.replace(manifestTempFile, manifestFile);
    }

    private TransferRecord parseRecordLine(String line) {
        String[] parts = line.split("\t", -1);
        if (parts.length != 15 && parts.length != 16) {
            return null;
        }
        try {
            String id = decodeField(parts[0]);
            String direction = decodeField(parts[1]);
            String url = decodeField(parts[2]);
            String localPath = decodeField(parts[3]);
            long maxBytes = Long.parseLong(parts[4]);
            String expectedSha256 = decodeField(parts[5]);
            boolean allowMetered = Boolean.parseBoolean(parts[6]);
            String state = decodeField(parts[7]);
            long bytesTransferred = Long.parseLong(parts[8]);
            long totalBytes = Long.parseLong(parts[9]);
            boolean resumable = Boolean.parseBoolean(parts[10]);
            String sha256 = decodeField(parts[11]);
            String error = sanitizeError(decodeField(parts[12]));
            Map<String, String> headers = decodePersistableHeaders(parts[13]);
            // Old checkpoints cannot prove which effective URL the validator came from.
            String validator = parts.length == 16 ? decodeField(parts[14]) : "";
            String validatorResource = parts.length == 16 ? decodeField(parts[15]) : "";
            if (parts.length == 15) {
                headers.keySet().removeIf(name -> "If-Range".equalsIgnoreCase(name));
            }

            validateTransferId(id);
            validateDirection(direction);
            validateUrl(url);
            validateLocalPath(localPath);
            if (maxBytes < 1 || maxBytes > MAX_BYTES) return null;
            if (!expectedSha256.isEmpty()) validateSha256(expectedSha256);
            if (!sha256.isEmpty()) validateSha256(sha256);
            if (!isValidState(state)) return null;
            if (bytesTransferred < 0 || bytesTransferred > maxBytes) bytesTransferred = 0;
            if (totalBytes < 0 || totalBytes > maxBytes) totalBytes = 0;
            validateHeaders(headers);
            if (!validator.isEmpty() && ((!isStrongEtag(validator) && parseHttpDate(validator) == null)
                    || !SHA256_PATTERN.matcher(validatorResource).matches())) {
                return null;
            }

            TransferRecord record = new TransferRecord(
                id, direction, url, localPath, maxBytes, expectedSha256,
                allowMetered, headers, state, bytesTransferred, totalBytes,
                resumable, sha256, STATE_FAILED.equals(state) ? error : "",
                validator
            );
            record.validatorResource = validatorResource;
            return record;
        } catch (Exception ignored) {
            return null;
        }
    }

    private void ensureDirectories() throws IOException {
        if (!rootDir.exists() && !rootDir.mkdirs()) {
            throw new IOException("Could not create transfer storage root");
        }
        if (!filesDir.exists() && !filesDir.mkdirs()) {
            throw new IOException("Could not create transfer files directory");
        }
        if (!stagingDir.exists() && !stagingDir.mkdirs()) {
            throw new IOException("Could not create transfer staging directory");
        }
    }

    private void ensureNotDisposed() throws PolicyException {
        if (disposed) {
            throw new PolicyException("Transfer manager has been shut down.");
        }
    }

    private File partFile(String transferId) {
        return new File(stagingDir, transferId + ".part");
    }

    private File resolveUnderFilesDir(String localPath) throws PolicyException {
        validateLocalPath(localPath);
        return new File(filesDir, localPath);
    }

    private boolean isDirectoryInside(File candidateDir, File baseDir) {
        return candidateDir != null && candidateDir.isDirectory() && isInside(candidateDir, baseDir);
    }

    private boolean isRegularFileInside(File candidate, File baseDir) {
        return candidate.isFile() && isInside(candidate, baseDir);
    }

    private boolean isInside(File candidate, File baseDir) {
        try {
            File base = storage.realPath(baseDir);
            for (File parent = storage.realPath(candidate); parent != null; parent = parent.getParentFile()) {
                if (parent.equals(base)) {
                    return true;
                }
            }
        } catch (IOException e) {
            return false;
        }
        return false;
    }

    private String generateTransferId() {
        byte[] bytes = new byte[16];
        for (int attempt = 0; attempt < 16; attempt++) {
            random.nextBytes(bytes);
            String candidate = "xfer-" + toHexLower(bytes);
            if (!records.containsKey(candidate)) {
                return candidate;
            }
        }
        throw new IllegalStateException("Could not allocate unique transfer identifier");
    }

    // --- Validator helpers ---

    /**
     * Selects an RFC 9110 {@code If-Range} validator from download response headers,
     * preferring a strong ETag and using a modification date only with no ETag
     * and enough separation from the response Date to allow for clock skew.
     */
    static String selectValidator(String etag, String lastModified, String date) {
        if (etag != null) {
            return !hasControlChars(etag) && isStrongEtag(etag.trim()) ? etag.trim() : "";
        }
        Date modifiedAt = parseHttpDate(lastModified);
        Date responseAt = parseHttpDate(date);
        return modifiedAt != null && responseAt != null
            && responseAt.getTime() - modifiedAt.getTime() >= HTTP_DATE_SKEW_MARGIN_MS
            ? lastModified : "";
    }

    static boolean isStrongEtag(String value) {
        if (value == null || value.length() < 2 || value.length() > MAX_VALIDATOR_LENGTH) {
            return false;
        }
        if (value.charAt(0) != '"' || value.charAt(value.length() - 1) != '"') {
            return false;
        }
        for (int i = 1; i < value.length() - 1; i++) {
            char c = value.charAt(i);
            if (c != 0x21 && (c < 0x23 || c > 0xff || c == 0x7f)) {
                return false;
            }
        }
        return true;
    }

    private static Date parseHttpDate(String value) {
        if (value == null || value.length() != 29) {
            return null;
        }
        SimpleDateFormat formatter = new SimpleDateFormat("EEE, dd MMM yyyy HH:mm:ss 'GMT'", Locale.US);
        formatter.setTimeZone(TimeZone.getTimeZone("GMT"));
        formatter.setLenient(false);
        Date parsed = formatter.parse(value, new ParsePosition(0));
        return parsed != null && formatter.format(parsed).equals(value) ? parsed : null;
    }

    static String downloadResourceKey(String effectiveUrl) {
        if (effectiveUrl == null || effectiveUrl.isEmpty()) {
            return "";
        }
        // Store the identity without persisting signed redirect URLs.
        return sha256Bytes(effectiveUrl.getBytes(StandardCharsets.UTF_8));
    }

    static boolean validatorMatchesOnPartial(String storedValidator, String responseEtag, String responseLastModified) {
        if (storedValidator == null || storedValidator.isEmpty()) {
            return false;
        }
        if (isStrongEtag(storedValidator)) {
            if (responseEtag != null && !responseEtag.trim().isEmpty()) {
                return storedValidator.equals(responseEtag.trim());
            }
            return true;
        }
        if (responseLastModified != null && !responseLastModified.trim().isEmpty()) {
            return storedValidator.equals(responseLastModified.trim());
        }
        return true;
    }

    // --- Validation helpers ---

    public static void validateTransferId(String id) throws PolicyException {
        if (id == null || !TRANSFER_ID_PATTERN.matcher(id).matches()) {
            throw new PolicyException("Invalid transferId.");
        }
    }

    public static void validateDirection(String direction) throws PolicyException {
        if (!DIRECTION_DOWNLOAD.equals(direction) && !DIRECTION_UPLOAD.equals(direction)) {
            throw new PolicyException("Invalid transfer direction.");
        }
    }

    public static void validateUrl(String raw) throws PolicyException {
        if (raw == null || raw.isEmpty() || raw.getBytes(StandardCharsets.UTF_8).length > MAX_URL_LENGTH) {
            throw new PolicyException("URL must be between 1 and 2048 bytes.");
        }
        if (raw.indexOf('\\') >= 0 || hasControlOrSpace(raw)) {
            throw new PolicyException("URL contains forbidden characters.");
        }
        if (!raw.startsWith("https://")) {
            throw new PolicyException("URL must use https://.");
        }
        URI uri;
        try {
            uri = URI.create(raw);
        } catch (IllegalArgumentException e) {
            throw new PolicyException("Invalid https:// URL.");
        }
        if (!"https".equals(uri.getScheme())
                || uri.isOpaque()
                || uri.getRawUserInfo() != null
                || uri.getHost() == null
                || uri.getHost().isEmpty()) {
            throw new PolicyException("URL must be an absolute https:// URL without userinfo.");
        }
        String rawAuth = uri.getRawAuthority();
        if (rawAuth == null || rawAuth.indexOf('@') >= 0) {
            throw new PolicyException("URL must not contain credentials.");
        }
        int port = uri.getPort();
        if (port != -1 && (port < 1 || port > 65535)) {
            throw new PolicyException("URL has an invalid port.");
        }
    }

    public static void validateLocalPath(String localPath) throws PolicyException {
        if (localPath == null || localPath.isEmpty() || localPath.getBytes(StandardCharsets.UTF_8).length > MAX_LOCAL_PATH_LENGTH) {
            throw new PolicyException("localPath must be between 1 and 256 bytes.");
        }
        if (localPath.startsWith("/") || localPath.endsWith("/") || localPath.indexOf('\\') >= 0 || localPath.indexOf(':') >= 0) {
            throw new PolicyException("localPath must be an app-private relative path.");
        }
        if (hasControlChars(localPath)) {
            throw new PolicyException("localPath contains control characters.");
        }
        String[] segments = localPath.split("/", -1);
        for (String seg : segments) {
            if (seg.isEmpty() || ".".equals(seg) || "..".equals(seg) || !seg.trim().equals(seg)) {
                throw new PolicyException("localPath must not traverse directories.");
            }
        }
    }

    public static void validateSha256(String hex) throws PolicyException {
        if (hex == null || !SHA256_PATTERN.matcher(hex).matches()) {
            throw new PolicyException("expectedSha256 must be 64 lowercase hex characters.");
        }
    }

    public static void validateHeaders(Map<String, String> headers) throws PolicyException {
        if (headers == null || headers.isEmpty()) {
            return;
        }
        if (headers.size() > MAX_HEADERS) {
            throw new PolicyException("At most 8 custom headers are allowed.");
        }
        Set<String> seen = new HashSet<>();
        for (Map.Entry<String, String> entry : headers.entrySet()) {
            String name = entry.getKey();
            String value = entry.getValue();
            if (name == null || name.isEmpty() || name.length() > MAX_HEADER_NAME_LENGTH || !HEADER_NAME_PATTERN.matcher(name).matches()) {
                throw new PolicyException("Invalid custom header name.");
            }
            String lower = name.toLowerCase(Locale.ROOT);
            if (FORBIDDEN_HEADERS.contains(lower)) {
                throw new PolicyException("Forbidden custom header.");
            }
            if (!seen.add(lower)) {
                throw new PolicyException("Duplicate custom header.");
            }
            if (value == null || value.isEmpty() || value.getBytes(StandardCharsets.UTF_8).length > MAX_HEADER_VALUE_LENGTH) {
                throw new PolicyException("Invalid custom header value length.");
            }
            if (hasControlChars(value) || value.trim().isEmpty()) {
                throw new PolicyException("Custom header value contains forbidden characters.");
            }
        }
    }

    public static String sanitizeError(String message) {
        if (message == null || message.isEmpty()) {
            return "Transfer failed.";
        }
        String cleaned = message.replace('\r', ' ').replace('\n', ' ').trim();
        if (cleaned.isEmpty() || hasControlChars(cleaned) || looksLikeOSPath(cleaned)) {
            return "Transfer failed.";
        }
        byte[] utf8 = cleaned.getBytes(StandardCharsets.UTF_8);
        if (utf8.length > MAX_ERROR_LENGTH) {
            return new String(utf8, 0, MAX_ERROR_LENGTH, StandardCharsets.UTF_8).trim();
        }
        return cleaned;
    }

    private static boolean looksLikeOSPath(String text) {
        String lower = text.toLowerCase(Locale.ROOT);
        return lower.contains("/data/")
            || lower.contains("/storage/")
            || lower.contains("/sdcard/")
            || lower.contains("/var/")
            || lower.contains("/tmp/")
            || lower.contains("/users/")
            || lower.contains("/home/")
            || lower.contains("c:\\")
            || lower.contains("d:\\");
    }

    private static boolean hasControlChars(String s) {
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < 0x20 || c == 0x7f) return true;
        }
        return false;
    }

    private static boolean hasControlOrSpace(String s) {
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c <= 0x20 || c == 0x7f) return true;
        }
        return false;
    }

    private static boolean isActiveState(String state) {
        return STATE_QUEUED.equals(state) || STATE_RUNNING.equals(state) || STATE_PAUSED.equals(state);
    }

    private static boolean isTerminalState(String state) {
        return STATE_COMPLETED.equals(state) || STATE_CANCELLED.equals(state) || STATE_FAILED.equals(state);
    }

    private static boolean isValidState(String state) {
        return isActiveState(state) || isTerminalState(state);
    }

    // --- Content-Range & crypto helpers ---

    static final class ContentRange {
        final long start;
        final long end;
        final long total; // -1 if '*'

        ContentRange(long start, long end, long total) {
            this.start = start;
            this.end = end;
            this.total = total;
        }
    }

    static ContentRange parseContentRange(String header) {
        if (header == null) return null;
        Matcher m = CONTENT_RANGE_PATTERN.matcher(header.trim());
        if (!m.matches()) return null;
        try {
            long start = Long.parseLong(m.group(1));
            long end = Long.parseLong(m.group(2));
            String totalRaw = m.group(3);
            long total = "*".equals(totalRaw) ? -1L : Long.parseLong(totalRaw);
            if (start < 0 || end < start) return null;
            if (total >= 0 && end >= total) return null;
            return new ContentRange(start, end, total);
        } catch (NumberFormatException e) {
            return null;
        }
    }

    public static String sha256File(File file) throws IOException {
        MessageDigest digest;
        try {
            digest = MessageDigest.getInstance("SHA-256");
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("SHA-256 unavailable", e);
        }
        byte[] buffer = new byte[CHUNK_SIZE];
        try (FileInputStream in = new FileInputStream(file)) {
            int read;
            while ((read = in.read(buffer)) != -1) {
                digest.update(buffer, 0, read);
            }
        }
        return toHexLower(digest.digest());
    }

    public static String sha256Bytes(byte[] bytes) {
        try {
            MessageDigest digest = MessageDigest.getInstance("SHA-256");
            return toHexLower(digest.digest(bytes));
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("SHA-256 unavailable", e);
        }
    }

    private static String toHexLower(byte[] bytes) {
        char[] hex = new char[bytes.length * 2];
        final char[] digits = "0123456789abcdef".toCharArray();
        for (int i = 0; i < bytes.length; i++) {
            int v = bytes[i] & 0xFF;
            hex[i * 2] = digits[v >>> 4];
            hex[i * 2 + 1] = digits[v & 0x0F];
        }
        return new String(hex);
    }

    // --- File & encoding helpers ---

    private static void closeQuietly(Closeable c) {
        if (c == null) return;
        try {
            c.close();
        } catch (IOException ignored) {
        }
    }

    private static void deleteQuietly(File file) {
        if (file == null || !file.exists()) return;
        file.delete();
    }

    private boolean deleteRecursiveQuietly(File file) {
        if (file == null) return false;
        try {
            if (storage.isSymbolicLink(file)) {
                return file.delete();
            }
        } catch (IOException e) {
            return false;
        }
        if (file.isDirectory()) {
            File[] children = file.listFiles();
            if (children != null) {
                for (File child : children) {
                    deleteRecursiveQuietly(child);
                }
            }
        }
        return file.delete();
    }

    private static void awaitQuietly(CountDownLatch latch, long timeoutMs) {
        try {
            latch.await(Math.max(0L, timeoutMs), TimeUnit.MILLISECONDS);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }
    }

    private static String encodePersistableHeaders(Map<String, String> headers) {
        if (headers == null || headers.isEmpty()) return "";
        StringBuilder sb = new StringBuilder();
        boolean first = true;
        for (Map.Entry<String, String> entry : headers.entrySet()) {
            String lower = entry.getKey().toLowerCase(Locale.ROOT);
            if (SENSITIVE_HEADERS.contains(lower)) {
                continue;
            }
            if (!first) sb.append(';');
            first = false;
            sb.append(encodeField(entry.getKey())).append('=').append(encodeField(entry.getValue()));
        }
        return sb.toString();
    }

    private static Map<String, String> decodePersistableHeaders(String encoded) throws PolicyException {
        Map<String, String> map = new LinkedHashMap<>();
        if (encoded == null || encoded.isEmpty()) return map;
        String[] entries = encoded.split(";", -1);
        for (String item : entries) {
            if (item.isEmpty()) continue;
            int eq = item.indexOf('=');
            if (eq <= 0) throw new PolicyException("Corrupt persisted header");
            String k = decodeField(item.substring(0, eq));
            String v = decodeField(item.substring(eq + 1));
            map.put(k, v);
        }
        return map;
    }

    private static String encodeField(String value) {
        if (value == null || value.isEmpty()) return "";
        byte[] bytes = value.getBytes(StandardCharsets.UTF_8);
        StringBuilder sb = new StringBuilder(bytes.length);
        final char[] digits = "0123456789ABCDEF".toCharArray();
        for (byte b : bytes) {
            int c = b & 0xFF;
            if (c == '%' || c == '\t' || c == '\n' || c == '\r' || c == ';' || c == '=' || c < 0x20 || c >= 0x7f) {
                sb.append('%').append(digits[c >>> 4]).append(digits[c & 0x0F]);
            } else {
                sb.append((char) c);
            }
        }
        return sb.toString();
    }

    private static String decodeField(String encoded) throws PolicyException {
        if (encoded == null || encoded.isEmpty()) return "";
        ByteArrayOutputStream out = new ByteArrayOutputStream(encoded.length());
        for (int i = 0; i < encoded.length(); i++) {
            char c = encoded.charAt(i);
            if (c == '%') {
                if (i + 2 >= encoded.length()) {
                    throw new PolicyException("Invalid percent encoding");
                }
                int hi = Character.digit(encoded.charAt(i + 1), 16);
                int lo = Character.digit(encoded.charAt(i + 2), 16);
                if (hi < 0 || lo < 0) {
                    throw new PolicyException("Invalid percent encoding");
                }
                out.write((hi << 4) | lo);
                i += 2;
            } else {
                out.write((byte) c);
            }
        }
        return new String(out.toByteArray(), StandardCharsets.UTF_8);
    }
}
