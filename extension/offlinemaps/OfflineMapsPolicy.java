package dev.gofastr.nativeui;

import java.io.BufferedReader;
import java.io.BufferedWriter;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStreamWriter;
import java.net.HttpURLConnection;
import java.net.URI;
import java.net.URL;
import java.net.URLConnection;
import javax.net.ssl.HttpsURLConnection;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.List;
import java.util.Objects;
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
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.function.Predicate;
import java.util.regex.Pattern;

/**
 * Pure-Java offline map tile-pack policy, storage, validation, and lifecycle
 * state machine. Uses only Java 11 / Android API 24+ standard library classes
 * with no Android framework or JSON library dependencies so it can be verified
 * directly on a standard JVM.
 */
final class OfflineMapsPolicy {
    static final String CAPABILITY = "gofastr.offlinemaps/v1";
    static final int MAX_PACKS = 8;
    static final int MAX_TILES_PER_PACK = 512;
    static final long MAX_PACK_BYTES = 32L << 20;
    static final int MAX_TILE_BYTES = 256 << 10;
    static final int MAX_ZOOM = 18;
    static final int MAX_NAME_BYTES = 96;
    static final int MAX_TEMPLATE_BYTES = 512;
    static final int MAX_ATTRIBUTION_BYTES = 128;
    static final double MAX_LATITUDE = 85.0511;
    static final int MAX_SWEPT_TEMP_COUNT = 1024;
    static final int CONNECT_TIMEOUT_MS = 5_000;
    static final int READ_TIMEOUT_MS = 5_000;
    static final int DOWNLOAD_CONCURRENCY = 6;
    static final String OP_DOWNLOAD = "download";
    static final String OP_LIST = "list";
    static final String OP_STATUS = "status";
    static final String OP_DELETE = "delete";
    static final String OP_CLEAR = "clear";

    private static final String META_FILE = "pack.meta";
    private static final String TMP_SUFFIX = ".tmp";
    private static final Pattern PACK_ID_PATTERN = Pattern.compile("^mappack-[0-9a-f]{32}$");
    private static final char[] HEX = "0123456789abcdef".toCharArray();

    interface TileFetcher {
        byte[] fetch(String tileUrl, int maxBytes, BooleanSupplier cancelled) throws IOException;
    }

    interface ConnectionOpener {
        URLConnection open(String tileUrl) throws IOException;
    }

    interface NetworkPolicy {
        boolean isConnected();
        boolean isMetered();
    }

    interface Clock {
        long nowMillis();
    }

    interface IdGenerator {
        String nextId();
    }

    static final class CancelledException extends IOException {
        CancelledException() { super("Offline map operation cancelled."); }
    }

    static final class TileTooLargeException extends IOException {
        TileTooLargeException() { super("Tile exceeds the 256 KiB limit."); }
    }

    static final class PolicyMessageException extends IOException {
        private PolicyMessageException(String message) { super(message); }
    }

    private static final class ValidationException extends IllegalArgumentException {
        ValidationException(String message) { super(message); }
    }

    static final class Bounds {
        final double south;
        final double west;
        final double north;
        final double east;

        Bounds(double south, double west, double north, double east) {
            this.south = south;
            this.west = west;
            this.north = north;
            this.east = east;
        }

        void validate() {
            if (!Double.isFinite(south) || !Double.isFinite(west)
                    || !Double.isFinite(north) || !Double.isFinite(east)) {
                throw new ValidationException("Bounds coordinates must be finite.");
            }
            if (south < -MAX_LATITUDE || north > MAX_LATITUDE || south > north) {
                throw new ValidationException("Latitude bounds must satisfy -85.0511 <= south <= north <= 85.0511.");
            }
            if (west < -180.0 || east > 180.0 || west > east) {
                throw new ValidationException("Longitude bounds must satisfy -180 <= west <= east <= 180.");
            }
        }
    }

    static final class TileCoord {
        final int z;
        final int x;
        final int y;

        TileCoord(int z, int x, int y) {
            this.z = z;
            this.x = x;
            this.y = y;
        }

        @Override public boolean equals(Object other) {
            if (!(other instanceof TileCoord)) return false;
            TileCoord tile = (TileCoord) other;
            return z == tile.z && x == tile.x && y == tile.y;
        }

        @Override public int hashCode() {
            return Objects.hash(z, x, y);
        }

        @Override public String toString() {
            return z + "/" + x + "/" + y;
        }
    }

    static final class DownloadRequest {
        final String name;
        final String tileTemplate;
        final String attribution;
        final Bounds bounds;
        final int minZoom;
        final int maxZoom;
        final long maxBytes;
        final boolean allowMetered;

        DownloadRequest(String name, String tileTemplate, String attribution,
                Bounds bounds, int minZoom, int maxZoom, long maxBytes, boolean allowMetered) {
            this.name = name;
            this.tileTemplate = tileTemplate;
            this.attribution = attribution;
            this.bounds = bounds;
            this.minZoom = minZoom;
            this.maxZoom = maxZoom;
            this.maxBytes = maxBytes;
            this.allowMetered = allowMetered;
        }

        void validate() {
            if (!isPlainText(name, MAX_NAME_BYTES)) {
                throw new ValidationException("Download requires a plain UTF-8 name of 1 to 96 bytes.");
            }
            validateTileTemplate(tileTemplate);
            if (!isPlainText(attribution, MAX_ATTRIBUTION_BYTES)) {
                throw new ValidationException("Download requires plain UTF-8 attribution of 1 to 128 bytes.");
            }
            if (bounds == null) {
                throw new ValidationException("Download requires bounds.");
            }
            long count = tileCount(bounds, minZoom, maxZoom);
            if (count < 1 || count > MAX_TILES_PER_PACK) {
                throw new ValidationException("Tile count exceeds the maximum of " + MAX_TILES_PER_PACK + " tiles.");
            }
            if (maxBytes < 1 || maxBytes > MAX_PACK_BYTES) {
                throw new ValidationException("maxBytes must be between 1 and " + MAX_PACK_BYTES + ".");
            }
        }
    }

    static final class PackMetadata {
        final String id;
        final String name;
        final String attribution;
        final Bounds bounds;
        final int minZoom;
        final int maxZoom;
        final int tileCount;
        final long bytesStored;
        final boolean complete;
        final long createdAtMillis;

        PackMetadata(String id, String name, String attribution, Bounds bounds,
                int minZoom, int maxZoom, int tileCount, long bytesStored,
                boolean complete, long createdAtMillis) {
            this.id = id;
            this.name = name;
            this.attribution = attribution;
            this.bounds = bounds;
            this.minZoom = minZoom;
            this.maxZoom = maxZoom;
            this.tileCount = tileCount;
            this.bytesStored = bytesStored;
            this.complete = complete;
            this.createdAtMillis = createdAtMillis;
        }
    }

    static final class Outcome {
        final String status;
        final String message;
        final String operation;
        final PackMetadata pack;
        final List<PackMetadata> packs;
        final long totalBytesStored;
        final String packId;
        final boolean found;
        final boolean deleted;
        final int deletedCount;
        final int sweptTempCount;

        private Outcome(String status, String message, String operation, PackMetadata pack,
                List<PackMetadata> packs, long totalBytesStored, String packId,
                boolean found, boolean deleted, int deletedCount, int sweptTempCount) {
            this.status = status;
            this.message = message == null ? "" : message;
            this.operation = operation == null ? "" : operation;
            this.pack = pack;
            this.packs = packs == null ? Collections.emptyList() : Collections.unmodifiableList(packs);
            this.totalBytesStored = totalBytesStored;
            this.packId = packId == null ? "" : packId;
            this.found = found;
            this.deleted = deleted;
            this.deletedCount = deletedCount;
            this.sweptTempCount = sweptTempCount;
        }

        static Outcome downloadCompleted(PackMetadata pack) {
            return new Outcome("completed", "", OP_DOWNLOAD, pack, null, 0, "", false, false, 0, 0);
        }

        static Outcome listCompleted(List<PackMetadata> packs, long totalBytes) {
            return new Outcome("completed", "", OP_LIST, null, new ArrayList<>(packs), totalBytes, "", false, false, 0, 0);
        }

        static Outcome statusCompleted(String packId, PackMetadata pack) {
            return new Outcome("completed", "", OP_STATUS, pack, null, 0, packId, pack != null, false, 0, 0);
        }

        static Outcome deleteCompleted(String packId, boolean deleted) {
            return new Outcome("completed", "", OP_DELETE, null, null, 0, packId, false, deleted, 0, 0);
        }

        static Outcome clearCompleted(int deletedCount, int sweptTempCount) {
            return new Outcome("completed", "", OP_CLEAR, null, null, 0, "", false, false, deletedCount, sweptTempCount);
        }

        static Outcome error(String status, String message) {
            return new Outcome(status, message, "", null, null, 0, "", false, false, 0, 0);
        }
    }

    private interface TaskWork {
        Outcome run(ActiveTask task) throws IOException;
    }

    private static final class ActiveTask {
        final Object owner;
        final Consumer<Outcome> sink;
        final AtomicBoolean settled = new AtomicBoolean(false);
        volatile Outcome cancellation;
        boolean committed;
        boolean finished;
        Thread workerThread;

        ActiveTask(Object owner, Consumer<Outcome> sink) {
            this.owner = owner;
            this.sink = sink;
        }

        boolean isCancelled() {
            return cancellation != null;
        }

        boolean cancel(String message) {
            synchronized (this) {
                if (committed || finished || isCancelled()) {
                    return false;
                }
                cancellation = Outcome.error("cancelled", message);
                Thread worker = workerThread;
                if (worker != null && worker != Thread.currentThread()) {
                    worker.interrupt();
                }
            }
            settle(cancellation);
            return true;
        }

        void settle(Outcome outcome) {
            if (settled.compareAndSet(false, true)) {
                sink.accept(outcome);
            }
        }
    }

    private final File rootDir;
    private final TileFetcher fetcher;
    private final NetworkPolicy networkPolicy;
    private final Clock clock;
    private final IdGenerator idGenerator;
    private final Predicate<File> isDirectoryWithoutFollowingLinks;
    private final Object stateLock = new Object();
    private final Object storageLock = new Object();
    private ActiveTask activeTask;
    private boolean disposed;
    /** Test seam: runs on the worker after a pack is committed and before the task finishes. */
    volatile Runnable afterCommitForTests;

    OfflineMapsPolicy(File rootDir, TileFetcher fetcher, NetworkPolicy networkPolicy,
            Predicate<File> isDirectoryWithoutFollowingLinks) {
        this(rootDir, fetcher, networkPolicy, isDirectoryWithoutFollowingLinks,
                System::currentTimeMillis, OfflineMapsPolicy::randomPackId);
    }

    OfflineMapsPolicy(File rootDir, TileFetcher fetcher, NetworkPolicy networkPolicy,
            Predicate<File> isDirectoryWithoutFollowingLinks, Clock clock, IdGenerator idGenerator) {
        this.rootDir = Objects.requireNonNull(rootDir, "rootDir");
        this.fetcher = Objects.requireNonNull(fetcher, "fetcher");
        this.networkPolicy = Objects.requireNonNull(networkPolicy, "networkPolicy");
        this.clock = Objects.requireNonNull(clock, "clock");
        this.idGenerator = Objects.requireNonNull(idGenerator, "idGenerator");
        this.isDirectoryWithoutFollowingLinks = Objects.requireNonNull(
                isDirectoryWithoutFollowingLinks, "isDirectoryWithoutFollowingLinks");
    }

    static String randomPackId() {
        byte[] raw = new byte[16];
        new SecureRandom().nextBytes(raw);
        char[] out = new char[32];
        for (int i = 0; i < raw.length; i++) {
            int value = raw[i] & 0xFF;
            out[i * 2] = HEX[value >>> 4];
            out[i * 2 + 1] = HEX[value & 0x0F];
        }
        return "mappack-" + new String(out);
    }

    static boolean isValidPackId(String id) {
        return id != null && PACK_ID_PATTERN.matcher(id).matches();
    }

    static boolean isPlainText(String value, int maxBytes) {
        if (value == null || value.isEmpty()) {
            return false;
        }
        byte[] utf8 = value.getBytes(StandardCharsets.UTF_8);
        if (utf8.length == 0 || utf8.length > maxBytes) {
            return false;
        }
        boolean hasNonWhitespace = false;
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            if (Character.isISOControl(cp)) {
                return false;
            }
            if (!Character.isWhitespace(cp) && !Character.isSpaceChar(cp)) {
                hasNonWhitespace = true;
            }
            i += Character.charCount(cp);
        }
        return hasNonWhitespace;
    }

    static void validateTileTemplate(String template) {
        if (template == null || template.isEmpty()) {
            throw new ValidationException("tileTemplate is required.");
        }
        if (template.getBytes(StandardCharsets.UTF_8).length > MAX_TEMPLATE_BYTES) {
            throw new ValidationException("tileTemplate exceeds 512 bytes.");
        }
        for (int i = 0; i < template.length(); ) {
            int cp = template.codePointAt(i);
            if (Character.isISOControl(cp) || Character.isWhitespace(cp) || cp == '\\' || cp == '#') {
                throw new ValidationException("tileTemplate contains disallowed characters.");
            }
            i += Character.charCount(cp);
        }
        if (!template.startsWith("https://")) {
            throw new ValidationException("tileTemplate must use HTTPS.");
        }
        String withoutScheme = template.substring("https://".length());
        int queryIdx = withoutScheme.indexOf('?');
        String withoutQuery = queryIdx >= 0 ? withoutScheme.substring(0, queryIdx) : withoutScheme;
        String query = queryIdx >= 0 ? withoutScheme.substring(queryIdx + 1) : "";
        int slashIdx = withoutQuery.indexOf('/');
        if (slashIdx <= 0) {
            throw new ValidationException("tileTemplate must include a host and path.");
        }
        String authority = withoutQuery.substring(0, slashIdx);
        String rawPath = withoutQuery.substring(slashIdx);
        if (authority.indexOf('@') >= 0 || authority.indexOf('{') >= 0 || authority.indexOf('}') >= 0) {
            throw new ValidationException("tileTemplate authority must be credential-free and static.");
        }
        if (query.indexOf('{') >= 0 || query.indexOf('}') >= 0) {
            throw new ValidationException("tileTemplate placeholders are only allowed in the path.");
        }
        for (String segment : rawPath.split("/", -1)) {
            if (".".equals(segment) || "..".equals(segment)) {
                throw new ValidationException("tileTemplate path must not contain dot segments.");
            }
        }
        if (countOccurrences(rawPath, "{z}") != 1
                || countOccurrences(rawPath, "{x}") != 1
                || countOccurrences(rawPath, "{y}") != 1) {
            throw new ValidationException("tileTemplate path must contain {z}, {x}, and {y} once each.");
        }
        String sample = template.replace("{z}", "0").replace("{x}", "0").replace("{y}", "0");
        if (sample.indexOf('{') >= 0 || sample.indexOf('}') >= 0) {
            throw new ValidationException("tileTemplate contains unsupported placeholders.");
        }
        URI uri;
        try {
            uri = URI.create(sample);
        } catch (IllegalArgumentException error) {
            throw new ValidationException("tileTemplate is not a valid HTTPS URL.");
        }
        if (!"https".equals(uri.getScheme()) || uri.getRawUserInfo() != null
                || uri.getHost() == null || uri.getHost().isEmpty()
                || uri.isOpaque() || uri.getFragment() != null) {
            throw new ValidationException("tileTemplate must be a valid credential-free HTTPS URL.");
        }
    }

    static String expandTemplate(String template, TileCoord coord) {
        return template
                .replace("{z}", Integer.toString(coord.z))
                .replace("{x}", Integer.toString(coord.x))
                .replace("{y}", Integer.toString(coord.y));
    }

    static int lonToTileX(double lon, int zoom) {
        int n = 1 << zoom;
        double raw = Math.floor(((lon + 180.0) / 360.0) * n);
        return clampTile(raw, n);
    }

    static int latToTileY(double lat, int zoom) {
        int n = 1 << zoom;
        double rad = lat * Math.PI / 180.0;
        double sin = Math.sin(rad);
        double mercY = 0.5 - Math.log((1.0 + sin) / (1.0 - sin)) / (4.0 * Math.PI);
        double raw = Math.floor(mercY * n);
        return clampTile(raw, n);
    }

    private static int clampTile(double raw, int n) {
        if (raw < 0) return 0;
        if (raw >= n) return n - 1;
        return (int) raw;
    }

    static long tileCount(Bounds bounds, int minZoom, int maxZoom) {
        if (bounds == null) {
            throw new ValidationException("Bounds are required.");
        }
        bounds.validate();
        if (minZoom < 0 || maxZoom < minZoom || maxZoom > MAX_ZOOM) {
            throw new ValidationException("Zoom range must satisfy 0 <= minZoom <= maxZoom <= " + MAX_ZOOM + ".");
        }
        long total = 0;
        for (int z = minZoom; z <= maxZoom; z++) {
            int xMin = lonToTileX(bounds.west, z);
            int xMax = lonToTileX(bounds.east, z);
            int yMin = latToTileY(bounds.north, z);
            int yMax = latToTileY(bounds.south, z);
            total += (long) (xMax - xMin + 1) * (long) (yMax - yMin + 1);
        }
        return total;
    }

    static List<TileCoord> enumerateTiles(Bounds bounds, int minZoom, int maxZoom) {
        long count = tileCount(bounds, minZoom, maxZoom);
        if (count < 1 || count > MAX_TILES_PER_PACK) {
            throw new ValidationException("Tile count " + count + " exceeds maximum " + MAX_TILES_PER_PACK + ".");
        }
        List<TileCoord> tiles = new ArrayList<>((int) count);
        for (int z = minZoom; z <= maxZoom; z++) {
            int xMin = lonToTileX(bounds.west, z);
            int xMax = lonToTileX(bounds.east, z);
            int yMin = latToTileY(bounds.north, z);
            int yMax = latToTileY(bounds.south, z);
            for (int x = xMin; x <= xMax; x++) {
                for (int y = yMin; y <= yMax; y++) {
                    tiles.add(new TileCoord(z, x, y));
                }
            }
        }
        return tiles;
    }

    static String detectImageFormat(byte[] data) {
        if (data == null) return null;
        if (data.length >= 8
                && (data[0] & 0xFF) == 0x89 && data[1] == 0x50 && data[2] == 0x4E && data[3] == 0x47
                && data[4] == 0x0D && data[5] == 0x0A && data[6] == 0x1A && data[7] == 0x0A) {
            return "png";
        }
        if (data.length >= 3
                && (data[0] & 0xFF) == 0xFF && (data[1] & 0xFF) == 0xD8 && (data[2] & 0xFF) == 0xFF) {
            return "jpg";
        }
        if (data.length >= 12
                && data[0] == 'R' && data[1] == 'I' && data[2] == 'F' && data[3] == 'F'
                && data[8] == 'W' && data[9] == 'E' && data[10] == 'B' && data[11] == 'P') {
            return "webp";
        }
        return null;
    }

    static byte[] fetchHttpsTile(String tileUrl, int maxBytes, BooleanSupplier cancelled) throws IOException {
        return fetchHttpsTile(tileUrl, maxBytes, cancelled, url -> new URL(url).openConnection());
    }

    static byte[] fetchHttpsTile(String tileUrl, int maxBytes, BooleanSupplier cancelled,
            ConnectionOpener opener) throws IOException {
        if (cancelled.getAsBoolean()) {
            throw new CancelledException();
        }
        if (tileUrl == null || !tileUrl.startsWith("https://")) {
            throw new PolicyMessageException("Tile URL must use HTTPS.");
        }
        URLConnection raw = opener.open(tileUrl);
        if (!(raw instanceof HttpsURLConnection)) {
            throw new PolicyMessageException("Tile URL must use HTTPS.");
        }
        HttpsURLConnection connection = (HttpsURLConnection) raw;
        connection.setInstanceFollowRedirects(false);
        connection.setConnectTimeout(CONNECT_TIMEOUT_MS);
        connection.setReadTimeout(READ_TIMEOUT_MS);
        connection.setRequestMethod("GET");
        connection.setUseCaches(false);
        boolean keepAlive = false;
        try {
            if (cancelled.getAsBoolean()) {
                throw new CancelledException();
            }
            int code = connection.getResponseCode();
            if (code != HttpURLConnection.HTTP_OK) {
                throw new PolicyMessageException("Tile provider returned HTTP " + code + ".");
            }
            long declaredLength = connection.getContentLengthLong();
            if (declaredLength > maxBytes) {
                throw new TileTooLargeException();
            }
            try (InputStream input = connection.getInputStream()) {
                if (input == null) {
                    throw new PolicyMessageException("Tile response had no body.");
                }
                int initialCapacity = (declaredLength > 0 && declaredLength <= maxBytes)
                        ? (int) declaredLength
                        : 4096;
                ByteArrayOutputStream output = new ByteArrayOutputStream(initialCapacity);
                byte[] buffer = new byte[4096];
                int total = 0;
                int read;
                while ((read = input.read(buffer)) != -1) {
                    if (cancelled.getAsBoolean()) {
                        throw new CancelledException();
                    }
                    total += read;
                    if (total > maxBytes) {
                        throw new TileTooLargeException();
                    }
                    output.write(buffer, 0, read);
                }
                keepAlive = true;
                return output.toByteArray();
            }
        } finally {
            if (!keepAlive) {
                connection.disconnect();
            }
        }
    }

    void performDownload(DownloadRequest request, Object owner, Executor executor, Consumer<Outcome> sink) {
        perform(owner, executor, sink, task -> executeDownload(request, task), "Offline map download failed.");
    }

    void performList(Object owner, Executor executor, Consumer<Outcome> sink) {
        perform(owner, executor, sink, task -> executeList(), "Could not list offline map packs.");
    }

    void performStatus(String packId, Object owner, Executor executor, Consumer<Outcome> sink) {
        perform(owner, executor, sink, task -> executeStatus(packId), "Could not read offline map pack status.");
    }

    void performDelete(String packId, Object owner, Executor executor, Consumer<Outcome> sink) {
        perform(owner, executor, sink, task -> executeDelete(packId), "Could not delete offline map pack.");
    }

    void performClear(Object owner, Executor executor, Consumer<Outcome> sink) {
        perform(owner, executor, sink, task -> executeClear(), "Could not clear offline map packs.");
    }

    private void perform(Object owner, Executor executor, Consumer<Outcome> sink,
            TaskWork work, String failureMessage) {
        ActiveTask task = beginTask(owner, sink);
        if (task == null) return;
        try {
            executor.execute(() -> {
                synchronized (task) {
                    task.workerThread = Thread.currentThread();
                }
                Outcome outcome;
                try {
                    outcome = task.isCancelled() ? task.cancellation : work.run(task);
                } catch (PolicyMessageException error) {
                    outcome = Outcome.error("failed", safeMessage(error.getMessage(), failureMessage));
                } catch (Exception error) {
                    outcome = Outcome.error("failed", failureMessage);
                } finally {
                    finishTask(task);
                }
                task.settle(task.isCancelled() ? task.cancellation : outcome);
            });
        } catch (RuntimeException error) {
            finishTask(task);
            task.settle(task.isCancelled() ? task.cancellation
                    : Outcome.error("failed", "Could not start offline map operation."));
        }
    }

    boolean cancel(Object owner, String message) {
        ActiveTask current;
        synchronized (stateLock) {
            current = activeTask;
        }
        return current != null && current.owner == owner && current.cancel(message);
    }

    void dispose() {
        ActiveTask current;
        synchronized (stateLock) {
            disposed = true;
            current = activeTask;
        }
        if (current != null) {
            current.cancel("Offline map service disposed.");
        }
    }

    private ActiveTask beginTask(Object owner, Consumer<Outcome> sink) {
        Objects.requireNonNull(sink, "sink");
        synchronized (stateLock) {
            if (disposed) {
                sink.accept(Outcome.error("cancelled", "Offline map service is disposed."));
                return null;
            }
            if (activeTask != null) {
                sink.accept(Outcome.error("failed", "Another offline map operation is already running."));
                return null;
            }
            activeTask = new ActiveTask(owner, sink);
            return activeTask;
        }
    }

    private void finishTask(ActiveTask task) {
        synchronized (task) {
            task.workerThread = null;
            task.finished = true;
        }
        synchronized (stateLock) {
            if (activeTask == task) {
                activeTask = null;
            }
        }
    }

    private Outcome executeDownload(DownloadRequest request, ActiveTask task) throws IOException {
        if (request == null) {
            return Outcome.error("failed", "Download request is missing.");
        }
        try {
            request.validate();
        } catch (ValidationException error) {
            return Outcome.error("failed", safeMessage(error.getMessage(), "Invalid offline map download request."));
        }
        List<TileCoord> tiles = enumerateTiles(request.bounds, request.minZoom, request.maxZoom);
        synchronized (storageLock) {
            if (countCommittedPacksLocked() >= MAX_PACKS) {
                return Outcome.error("failed", "Maximum of " + MAX_PACKS + " offline map packs already stored.");
            }
        }
        if (!networkPolicy.isConnected()) {
            return Outcome.error("failed", "No network connection is available for offline map download.");
        }
        if (!request.allowMetered && networkPolicy.isMetered()) {
            return Outcome.error("denied", "Offline map download requires an unmetered network.");
        }
        if (task.isCancelled()) {
            return Outcome.error("cancelled", "Offline map download cancelled.");
        }
        String packId = idGenerator.nextId();
        if (!isValidPackId(packId)) {
            return Outcome.error("failed", "Generated pack identifier is invalid.");
        }
        ensureDir(rootDir);
        File finalDir = new File(rootDir, packId);
        File tmpDir = new File(rootDir, packId + TMP_SUFFIX);
        boolean committed = false;
        try {
            deleteRecursively(tmpDir);
            if (!tmpDir.mkdir()) {
                return Outcome.error("failed", "Could not create offline map staging directory.");
            }
            File tilesRoot = new File(tmpDir, "tiles");
            ensureDir(tilesRoot);
            AtomicLong bytesStored = new AtomicLong(0);
            long byteLimit = Math.min(request.maxBytes, MAX_PACK_BYTES);
            Outcome downloadError = downloadTiles(request, tiles, tilesRoot, byteLimit, bytesStored, task);
            if (downloadError != null) {
                return downloadError;
            }
            long createdAt = Math.max(1L, clock.nowMillis());
            PackMetadata metadata = new PackMetadata(
                    packId,
                    request.name,
                    request.attribution,
                    request.bounds,
                    request.minZoom,
                    request.maxZoom,
                    tiles.size(),
                    bytesStored.get(),
                    true,
                    createdAt);
            writeMetadata(new File(tmpDir, META_FILE), metadata);
            synchronized (storageLock) {
                synchronized (task) {
                    if (task.isCancelled() || Thread.currentThread().isInterrupted()) {
                        return Outcome.error("cancelled", "Offline map download cancelled.");
                    }
                    if (countCommittedPacksLocked() >= MAX_PACKS) {
                        return Outcome.error("failed", "Maximum of " + MAX_PACKS + " offline map packs already stored.");
                    }
                    if (finalDir.exists()) {
                        return Outcome.error("failed", "Pack identifier collision occurred.");
                    }
                    moveDirectoryAtomically(tmpDir, finalDir);
                    task.committed = true;
                    committed = true;
                }
            }
            Runnable afterCommit = afterCommitForTests;
            if (afterCommit != null) {
                afterCommit.run();
            }
            return Outcome.downloadCompleted(metadata);
        } finally {
            if (!committed) {
                deleteRecursively(tmpDir);
            }
        }
    }

    private Outcome downloadTiles(DownloadRequest request, List<TileCoord> tiles, File tilesRoot,
            long byteLimit, AtomicLong bytesStored, ActiveTask task) throws IOException {
        if (tiles.size() == 1) {
            return downloadTile(request, tiles.get(0), tilesRoot, byteLimit, bytesStored,
                    () -> task.isCancelled() || Thread.currentThread().isInterrupted());
        }
        int workerCount = Math.min(DOWNLOAD_CONCURRENCY, tiles.size());
        AtomicInteger nextIndex = new AtomicInteger(0);
        AtomicBoolean abort = new AtomicBoolean(false);
        AtomicReference<Outcome> failureOutcome = new AtomicReference<>();
        AtomicReference<IOException> failureIO = new AtomicReference<>();
        AtomicReference<RuntimeException> failureRuntime = new AtomicReference<>();
        CountDownLatch done = new CountDownLatch(workerCount);
        ExecutorService pool = Executors.newFixedThreadPool(workerCount, runnable -> {
            Thread thread = new Thread(runnable, "gofastr-offlinemaps-tile");
            thread.setDaemon(true);
            return thread;
        });
        BooleanSupplier workerCancelled = () -> abort.get() || task.isCancelled() || Thread.currentThread().isInterrupted();
        try {
            for (int w = 0; w < workerCount; w++) {
                pool.execute(() -> {
                    try {
                        while (!workerCancelled.getAsBoolean()) {
                            int idx = nextIndex.getAndIncrement();
                            if (idx >= tiles.size()) {
                                return;
                            }
                            Outcome error = downloadTile(request, tiles.get(idx), tilesRoot, byteLimit, bytesStored, workerCancelled);
                            if (error != null) {
                                if (!"cancelled".equals(error.status) || !abort.get()) {
                                    failureOutcome.compareAndSet(null, error);
                                    abort.set(true);
                                }
                                return;
                            }
                        }
                    } catch (IOException error) {
                        failureIO.compareAndSet(null, error);
                        abort.set(true);
                    } catch (RuntimeException error) {
                        failureRuntime.compareAndSet(null, error);
                        abort.set(true);
                    } finally {
                        done.countDown();
                    }
                });
            }
            boolean interrupted = false;
            try {
                done.await();
            } catch (InterruptedException error) {
                interrupted = true;
                abort.set(true);
                pool.shutdownNow();
                boolean finished = false;
                while (!finished) {
                    try {
                        done.await();
                        finished = true;
                    } catch (InterruptedException ignored) {
                        interrupted = true;
                    }
                }
            } finally {
                if (interrupted && !task.isCancelled()) {
                    Thread.currentThread().interrupt();
                }
            }
        } finally {
            pool.shutdownNow();
            try {
                pool.awaitTermination(5, TimeUnit.SECONDS);
            } catch (InterruptedException ignored) {
                if (!task.isCancelled()) {
                    Thread.currentThread().interrupt();
                }
            }
        }
        if (task.isCancelled() || Thread.currentThread().isInterrupted()) {
            return Outcome.error("cancelled", "Offline map download cancelled.");
        }
        if (failureOutcome.get() != null) {
            return failureOutcome.get();
        }
        if (failureIO.get() != null) {
            throw failureIO.get();
        }
        if (failureRuntime.get() != null) {
            throw failureRuntime.get();
        }
        return null;
    }

    private Outcome downloadTile(DownloadRequest request, TileCoord tile, File tilesRoot,
            long byteLimit, AtomicLong bytesStored, BooleanSupplier cancelled) throws IOException {
        if (cancelled.getAsBoolean()) {
            return Outcome.error("cancelled", "Offline map download cancelled.");
        }
        String url = expandTemplate(request.tileTemplate, tile);
        byte[] data;
        try {
            data = fetcher.fetch(url, MAX_TILE_BYTES, cancelled);
        } catch (CancelledException error) {
            return Outcome.error("cancelled", "Offline map download cancelled.");
        } catch (TileTooLargeException tooLarge) {
            return Outcome.error("failed", "Fetched tile exceeds the 256 KiB per-tile limit.");
        }
        if (cancelled.getAsBoolean()) {
            return Outcome.error("cancelled", "Offline map download cancelled.");
        }
        if (data == null || data.length == 0) {
            return Outcome.error("failed", "Tile provider returned an empty tile.");
        }
        if (data.length > MAX_TILE_BYTES) {
            return Outcome.error("failed", "Fetched tile exceeds the 256 KiB per-tile limit.");
        }
        String format = detectImageFormat(data);
        if (format == null) {
            return Outcome.error("failed", "Tile provider returned invalid raster image data.");
        }
        while (true) {
            long prev = bytesStored.get();
            long next = prev + data.length;
            if (next > byteLimit) {
                return Outcome.error("failed", "Offline map pack exceeded its maximum byte budget.");
            }
            if (bytesStored.compareAndSet(prev, next)) {
                break;
            }
        }
        File tileDir = new File(new File(tilesRoot, Integer.toString(tile.z)), Integer.toString(tile.x));
        ensureDir(tileDir);
        writeBytes(new File(tileDir, tile.y + "." + format), data);
        return null;
    }

    private Outcome executeList() {
        synchronized (storageLock) {
            List<PackMetadata> packs = readAllPacksLocked();
            long totalBytes = 0;
            for (PackMetadata pack : packs) {
                totalBytes += pack.bytesStored;
            }
            return Outcome.listCompleted(packs, totalBytes);
        }
    }

    private Outcome executeStatus(String packId) {
        if (!isValidPackId(packId)) {
            return Outcome.error("failed", "Invalid packId.");
        }
        synchronized (storageLock) {
            File packDir = new File(rootDir, packId);
            if (!packDir.isDirectory()) {
                return Outcome.statusCompleted(packId, null);
            }
            PackMetadata metadata = readMetadata(new File(packDir, META_FILE), packId);
            return Outcome.statusCompleted(packId, metadata);
        }
    }

    private Outcome executeDelete(String packId) throws IOException {
        if (!isValidPackId(packId)) {
            return Outcome.error("failed", "Invalid packId.");
        }
        synchronized (storageLock) {
            File packDir = new File(rootDir, packId);
            if (!packDir.isDirectory()) {
                return Outcome.deleteCompleted(packId, false);
            }
            File trashDir = new File(rootDir, packId + ".delete-" + System.nanoTime() + TMP_SUFFIX);
            moveDirectoryAtomically(packDir, trashDir);
            deleteRecursively(trashDir);
            return Outcome.deleteCompleted(packId, true);
        }
    }

    private Outcome executeClear() {
        synchronized (storageLock) {
            if (!rootDir.isDirectory()) {
                return Outcome.clearCompleted(0, 0);
            }
            File[] entries = rootDir.listFiles();
            if (entries == null) {
                return Outcome.clearCompleted(0, 0);
            }
            int deletedCount = 0;
            int sweptTempCount = 0;
            for (File entry : entries) {
                String name = entry.getName();
                if (isValidPackId(name) && entry.isDirectory()) {
                    File trashDir = new File(rootDir, name + ".clear-" + System.nanoTime() + TMP_SUFFIX);
                    if (entry.renameTo(trashDir)) {
                        deleteRecursively(trashDir);
                    } else {
                        deleteRecursively(entry);
                    }
                    if (deletedCount < MAX_PACKS) {
                        deletedCount++;
                    }
                } else if (name.endsWith(TMP_SUFFIX)) {
                    if (deleteRecursively(entry) && sweptTempCount < MAX_SWEPT_TEMP_COUNT) {
                        sweptTempCount++;
                    }
                }
            }
            return Outcome.clearCompleted(deletedCount, sweptTempCount);
        }
    }

    private int countCommittedPacksLocked() {
        return readAllPacksLocked().size();
    }

    private List<PackMetadata> readAllPacksLocked() {
        List<PackMetadata> packs = new ArrayList<>();
        if (!rootDir.isDirectory()) {
            return packs;
        }
        File[] entries = rootDir.listFiles();
        if (entries == null) {
            return packs;
        }
        for (File entry : entries) {
            String name = entry.getName();
            if (!isValidPackId(name) || !entry.isDirectory()) {
                continue;
            }
            PackMetadata metadata = readMetadata(new File(entry, META_FILE), name);
            if (metadata != null) {
                packs.add(metadata);
            }
        }
        packs.sort(Comparator.comparingLong((PackMetadata p) -> p.createdAtMillis).thenComparing(p -> p.id));
        if (packs.size() > MAX_PACKS) {
            return new ArrayList<>(packs.subList(0, MAX_PACKS));
        }
        return packs;
    }

    private static void ensureDir(File dir) throws IOException {
        if (!dir.isDirectory() && !dir.mkdirs() && !dir.isDirectory()) {
            throw new IOException("Could not create offline map storage directory.");
        }
    }

    private static void writeBytes(File file, byte[] data) throws IOException {
        try (FileOutputStream out = new FileOutputStream(file)) {
            out.write(data);
        }
    }

    private static void writeMetadata(File metaFile, PackMetadata pack) throws IOException {
        Properties props = new Properties();
        props.setProperty("id", pack.id);
        props.setProperty("name", pack.name);
        props.setProperty("attribution", pack.attribution);
        props.setProperty("south", Double.toString(pack.bounds.south));
        props.setProperty("west", Double.toString(pack.bounds.west));
        props.setProperty("north", Double.toString(pack.bounds.north));
        props.setProperty("east", Double.toString(pack.bounds.east));
        props.setProperty("minZoom", Integer.toString(pack.minZoom));
        props.setProperty("maxZoom", Integer.toString(pack.maxZoom));
        props.setProperty("tileCount", Integer.toString(pack.tileCount));
        props.setProperty("bytesStored", Long.toString(pack.bytesStored));
        props.setProperty("complete", Boolean.toString(pack.complete));
        props.setProperty("createdAtMillis", Long.toString(pack.createdAtMillis));
        try (BufferedWriter writer = new BufferedWriter(
                new OutputStreamWriter(new FileOutputStream(metaFile), StandardCharsets.UTF_8))) {
            props.store(writer, null);
        }
    }

    private static PackMetadata readMetadata(File metaFile, String expectedId) {
        if (!metaFile.isFile()) {
            return null;
        }
        Properties props = new Properties();
        try (BufferedReader reader = new BufferedReader(
                new InputStreamReader(new FileInputStream(metaFile), StandardCharsets.UTF_8))) {
            props.load(reader);
            String id = props.getProperty("id", "");
            String name = props.getProperty("name", "");
            String attribution = props.getProperty("attribution", "");
            double south = Double.parseDouble(props.getProperty("south"));
            double west = Double.parseDouble(props.getProperty("west"));
            double north = Double.parseDouble(props.getProperty("north"));
            double east = Double.parseDouble(props.getProperty("east"));
            int minZoom = Integer.parseInt(props.getProperty("minZoom"));
            int maxZoom = Integer.parseInt(props.getProperty("maxZoom"));
            int tileCount = Integer.parseInt(props.getProperty("tileCount"));
            long bytesStored = Long.parseLong(props.getProperty("bytesStored"));
            boolean complete = Boolean.parseBoolean(props.getProperty("complete"));
            long createdAtMillis = Long.parseLong(props.getProperty("createdAtMillis"));
            if (!expectedId.equals(id) || !isValidPackId(id)) return null;
            if (!isPlainText(name, MAX_NAME_BYTES) || !isPlainText(attribution, MAX_ATTRIBUTION_BYTES)) return null;
            Bounds bounds = new Bounds(south, west, north, east);
            long expectedTiles = tileCount(bounds, minZoom, maxZoom);
            if (!complete || tileCount != expectedTiles || tileCount < 1 || tileCount > MAX_TILES_PER_PACK) return null;
            if (bytesStored < 1 || bytesStored > MAX_PACK_BYTES || createdAtMillis <= 0) return null;
            return new PackMetadata(id, name, attribution, bounds, minZoom, maxZoom, tileCount, bytesStored, true, createdAtMillis);
        } catch (Exception ignored) {
            return null;
        }
    }

    private static void moveDirectoryAtomically(File source, File target) throws IOException {
        if (!source.renameTo(target)) {
            throw new IOException("Could not commit offline map pack directory.");
        }
    }

    private boolean deleteRecursively(File target) {
        if (isDirectoryWithoutFollowingLinks.test(target)) {
            File[] children = target.listFiles();
            if (children != null) {
                for (File child : children) {
                    deleteRecursively(child);
                }
            }
        }
        return target.delete();
    }

    private static int countOccurrences(String haystack, String needle) {
        int count = 0;
        int from = 0;
        while ((from = haystack.indexOf(needle, from)) >= 0) {
            count++;
            from += needle.length();
        }
        return count;
    }

    static String safeMessage(String message, String fallback) {
        if (message == null || message.trim().isEmpty()) {
            return fallback;
        }
        String singleLine = message.replace('\r', ' ').replace('\n', ' ').trim();
        if (singleLine.isEmpty() || singleLine.contains("://")) {
            return fallback;
        }
        byte[] bytes = singleLine.getBytes(StandardCharsets.UTF_8);
        if (bytes.length > 512) {
            return fallback;
        }
        for (int i = 0; i < singleLine.length(); ) {
            int cp = singleLine.codePointAt(i);
            if (Character.isISOControl(cp)) {
                return fallback;
            }
            i += Character.charCount(cp);
        }
        return singleLine;
    }
}
