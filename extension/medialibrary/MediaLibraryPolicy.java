package dev.gofastr.nativeui;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.Comparator;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.Executor;
import java.util.concurrent.Executors;
import java.util.concurrent.FutureTask;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;
import java.util.function.BiPredicate;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.function.Function;
import java.util.function.Predicate;
import java.util.function.Supplier;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/**
 * Pure-Java policy engine for the compiled media library service extension.
 *
 * <p>Owns selection bounds, MIME filtering, per-item and aggregate byte-budget
 * staging with full-batch rollback, honest runtime permission classification
 * (including Android 14+ partial access), HMAC-derived opaque media/album IDs,
 * deterministic pagination, bounded thumbnail export validation, single
 * settlement, and pause/stop/owner-loss/dispose teardown without exposing raw
 * content URIs, OS file paths, or raw I/O exception messages.
 */
final class MediaLibraryPolicy {
    static final String CAPABILITY = "gofastr.medialibrary/v1";

    static final String OP_PICK_MEDIA = "pick-media";
    static final String OP_ACCESS_STATUS = "access-status";
    static final String OP_LIST_ALBUMS = "list-albums";
    static final String OP_BROWSE_ALBUM = "browse-album";
    static final String OP_THUMBNAIL = "thumbnail";
    static final String OP_RELEASE = "release";

    static final List<String> SUPPORTED_OPERATIONS = Collections.unmodifiableList(Arrays.asList(
            OP_ACCESS_STATUS,
            OP_LIST_ALBUMS,
            OP_BROWSE_ALBUM,
            OP_THUMBNAIL,
            OP_PICK_MEDIA,
            OP_RELEASE));

    static final String KIND_PHOTO = "photo";
    static final String KIND_VIDEO = "video";
    static final String KIND_MIXED = "mixed";

    static final String ACCESS_NONE = "none";
    static final String ACCESS_PARTIAL = "partial";
    static final String ACCESS_FULL = "full";
    static final String ACCESS_DENIED = "denied";
    static final String ACCESS_UNAVAILABLE = "unavailable";

    static final String PERM_READ_MEDIA_IMAGES = "android.permission.READ_MEDIA_IMAGES";
    static final String PERM_READ_MEDIA_VIDEO = "android.permission.READ_MEDIA_VIDEO";
    static final String PERM_READ_MEDIA_VISUAL_USER_SELECTED = "android.permission.READ_MEDIA_VISUAL_USER_SELECTED";
    static final String PERM_READ_EXTERNAL_STORAGE = "android.permission.READ_EXTERNAL_STORAGE";

    static final int MAX_ITEMS = 16;
    static final long MAX_ITEM_BYTES = 64L << 20;
    static final long MAX_TOTAL_BYTES = 256L << 20;
    static final int MAX_STAGED_ITEMS = MAX_ITEMS;
    static final long MAX_STAGED_BYTES = MAX_TOTAL_BYTES;
    static final int MAX_ALBUMS = 64;
    static final int MAX_PAGE_SIZE = 32;
    static final int MAX_OFFSET = 10000;
    static final int MIN_THUMBNAIL_DIMENSION = 32;
    static final int MAX_THUMBNAIL_DIMENSION = 512;
    static final int MAX_THUMBNAIL_BYTES = 36 << 10;
    static final int MAX_TITLE_BYTES = 96;
    static final int MAX_NAME_BYTES = 128;

    private static final long ROW_VERIFICATION_TIMEOUT_MS = 100;
    private static final AtomicBoolean ROW_VERIFICATION_RUNNING = new AtomicBoolean();
    private static final AtomicBoolean ROW_VERIFICATION_CANCELLING = new AtomicBoolean();
    private static final Executor ROW_VERIFICATION_CANCELLATIONS = Executors.newSingleThreadExecutor(work -> {
        Thread worker = new Thread(work, "gofastr-media-verification-cancel");
        worker.setDaemon(true);
        return worker;
    });
    private static final int COPY_BUFFER_BYTES = 64 * 1024;
    private static final int MAX_KNOWN_ALBUMS = 256;
    private static final int MAX_KNOWN_ITEMS = 512;
    private static final int SCOPE_NONE = 0;
    private static final int SCOPE_SELECTED = 1;
    private static final int SCOPE_FULL = 2;
    private static final char[] HEX = "0123456789abcdef".toCharArray();

    private static final Set<String> PHOTO_MIMES = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
            "image/jpeg", "image/png", "image/webp", "image/heic", "image/heif")));

    private static final Set<String> VIDEO_MIMES = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
            "video/mp4", "video/webm", "video/quicktime", "video/3gpp")));

    private static final Set<String> THUMBNAIL_MIMES = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
            "image/jpeg", "image/png")));

    static final String[] PHOTO_MIME_ARRAY = {"image/jpeg", "image/png", "image/webp", "image/heic", "image/heif"};
    static final String[] VIDEO_MIME_ARRAY = {"video/mp4", "video/webm", "video/quicktime", "video/3gpp"};
    static final String[] MIXED_MIME_ARRAY = {
            "image/jpeg", "image/png", "image/webp", "image/heic", "image/heif",
            "video/mp4", "video/webm", "video/quicktime", "video/3gpp"
    };

    @FunctionalInterface
    interface StreamOpener {
        InputStream open() throws IOException;
    }

    @FunctionalInterface
    interface ThumbnailLoader {
        ThumbnailData load(StoreItemRef storeRef, StagedAsset staged, int maxDimension, int maxBytes) throws IOException;
    }

    @FunctionalInterface
    interface StoreItemAccess {
        boolean contains(StoreItemRef item);
    }

    static final class PermissionSnapshot {
        final int sdkInt;
        final boolean contentResolverAvailable;
        final boolean declaredReadImages;
        final boolean grantedReadImages;
        final boolean rationaleReadImages;
        final boolean declaredReadVideo;
        final boolean grantedReadVideo;
        final boolean rationaleReadVideo;
        final boolean declaredUserSelected;
        final boolean selectedImages;
        final boolean selectedVideo;
        final boolean declaredReadExternal;
        final boolean grantedReadExternal;
        final boolean rationaleReadExternal;

        PermissionSnapshot(
                int sdkInt,
                boolean contentResolverAvailable,
                boolean declaredReadImages,
                boolean grantedReadImages,
                boolean rationaleReadImages,
                boolean declaredReadVideo,
                boolean grantedReadVideo,
                boolean rationaleReadVideo,
                boolean declaredUserSelected,
                boolean selectedImages,
                boolean selectedVideo,
                boolean declaredReadExternal,
                boolean grantedReadExternal,
                boolean rationaleReadExternal) {
            this.sdkInt = sdkInt;
            this.contentResolverAvailable = contentResolverAvailable;
            this.declaredReadImages = declaredReadImages;
            this.grantedReadImages = grantedReadImages;
            this.rationaleReadImages = rationaleReadImages;
            this.declaredReadVideo = declaredReadVideo;
            this.grantedReadVideo = grantedReadVideo;
            this.rationaleReadVideo = rationaleReadVideo;
            this.declaredUserSelected = declaredUserSelected;
            this.selectedImages = selectedImages;
            this.selectedVideo = selectedVideo;
            this.declaredReadExternal = declaredReadExternal;
            this.grantedReadExternal = grantedReadExternal;
            this.rationaleReadExternal = rationaleReadExternal;
        }

        private int scope(String kind) {
            if (!contentResolverAvailable) {
                return SCOPE_NONE;
            }
            if (sdkInt < 33) {
                return grantedReadExternal ? SCOPE_FULL : SCOPE_NONE;
            }
            boolean photo = KIND_PHOTO.equals(kind);
            boolean full = photo ? grantedReadImages : grantedReadVideo;
            if (full) {
                return SCOPE_FULL;
            }
            return sdkInt >= 34 && (photo ? selectedImages : selectedVideo) ? SCOPE_SELECTED : SCOPE_NONE;
        }

        boolean canRead(String kind) {
            return scope(kind) != SCOPE_NONE;
        }

        boolean grantsStillCover(String kind, Predicate<String> granted) {
            if (sdkInt < 33) {
                return !grantedReadExternal || granted.test(PERM_READ_EXTERNAL_STORAGE);
            }
            return (!matchesKind(kind, KIND_PHOTO) || grantCovers(KIND_PHOTO, PERM_READ_MEDIA_IMAGES, granted))
                    && (!matchesKind(kind, KIND_VIDEO) || grantCovers(KIND_VIDEO, PERM_READ_MEDIA_VIDEO, granted));
        }

        private boolean grantCovers(String kind, String fullPermission, Predicate<String> granted) {
            int scope = scope(kind);
            return scope == SCOPE_NONE || granted.test(fullPermission)
                    || (scope == SCOPE_SELECTED && granted.test(PERM_READ_MEDIA_VISUAL_USER_SELECTED));
        }
    }

    static final class PickedSource {
        final String sourceKey;
        final String displayName;
        final String mediaType;
        final int width;
        final int height;
        final long durationMillis;
        final long createdAtMillis;
        final StreamOpener opener;

        PickedSource(
                String sourceKey,
                String displayName,
                String mediaType,
                int width,
                int height,
                long durationMillis,
                StreamOpener opener) {
            this(sourceKey, displayName, mediaType, width, height, durationMillis, 0L, opener);
        }

        PickedSource(
                String sourceKey,
                String displayName,
                String mediaType,
                int width,
                int height,
                long durationMillis,
                long createdAtMillis,
                StreamOpener opener) {
            this.sourceKey = sourceKey;
            this.displayName = displayName;
            this.mediaType = mediaType;
            this.width = width;
            this.height = height;
            this.durationMillis = durationMillis;
            this.createdAtMillis = createdAtMillis;
            this.opener = opener;
        }
    }

    static final class StoreEntry {
        final String rowKey;
        final String bucketKey;
        final String bucketTitle;
        final String displayName;
        final String mediaType;
        final long sizeBytes;
        final int width;
        final int height;
        final long durationMillis;
        final long dateModifiedSeconds;
        final long createdAtMillis;

        StoreEntry(
                String rowKey,
                String bucketKey,
                String bucketTitle,
                String displayName,
                String mediaType,
                long sizeBytes,
                int width,
                int height,
                long durationMillis,
                long dateModifiedSeconds) {
            this(rowKey, bucketKey, bucketTitle, displayName, mediaType, sizeBytes, width, height, durationMillis,
                    dateModifiedSeconds, dateModifiedSeconds > 0 ? dateModifiedSeconds * 1000L : 0L);
        }

        StoreEntry(
                String rowKey,
                String bucketKey,
                String bucketTitle,
                String displayName,
                String mediaType,
                long sizeBytes,
                int width,
                int height,
                long durationMillis,
                long dateModifiedSeconds,
                long createdAtMillis) {
            this.rowKey = rowKey;
            this.bucketKey = bucketKey;
            this.bucketTitle = bucketTitle;
            this.displayName = displayName;
            this.mediaType = mediaType;
            this.sizeBytes = sizeBytes;
            this.width = width;
            this.height = height;
            this.durationMillis = durationMillis;
            this.dateModifiedSeconds = dateModifiedSeconds;
            this.createdAtMillis = createdAtMillis;
        }
    }

    static final class StoreItemRef {
        final String kind;
        final String rowKey;
        final String mediaType;

        StoreItemRef(String kind, String rowKey, String mediaType) {
            this.kind = kind;
            this.rowKey = rowKey;
            this.mediaType = mediaType;
        }
    }

    static final class StagedAsset {
        final File file;
        final String kind;
        final String mediaType;

        StagedAsset(File file, String kind, String mediaType) {
            this.file = file;
            this.kind = kind;
            this.mediaType = mediaType;
        }
    }

    static final class MediaItem {
        final String id;
        final String name;
        final String kind;
        final String mediaType;
        final long sizeBytes;
        final int width;
        final int height;
        final long durationMillis;
        final long createdAtMillis;

        MediaItem(
                String id,
                String name,
                String kind,
                String mediaType,
                long sizeBytes,
                int width,
                int height,
                long durationMillis,
                long createdAtMillis) {
            this.id = id;
            this.name = name;
            this.kind = kind;
            this.mediaType = mediaType;
            this.sizeBytes = sizeBytes;
            this.width = width;
            this.height = height;
            this.durationMillis = durationMillis;
            this.createdAtMillis = createdAtMillis;
        }
    }

    static final class Album {
        final String id;
        final String title;
        final int itemCount;
        final String kind;

        Album(String id, String title, int itemCount, String kind) {
            this.id = id;
            this.title = title;
            this.itemCount = itemCount;
            this.kind = kind;
        }
    }

    static final class ThumbnailData {
        final String mediaType;
        final int width;
        final int height;
        final byte[] bytes;

        ThumbnailData(String mediaType, int width, int height, byte[] bytes) {
            this.mediaType = mediaType;
            this.width = width;
            this.height = height;
            this.bytes = bytes;
        }
    }

    static final class ThumbnailResult {
        final String assetId;
        final String mediaType;
        final int width;
        final int height;
        final byte[] bytes;

        ThumbnailResult(String assetId, ThumbnailData data) {
            this.assetId = assetId;
            this.mediaType = data.mediaType;
            this.width = data.width;
            this.height = data.height;
            this.bytes = data.bytes;
        }
    }

    static final class Outcome {
        final String status;
        final String message;
        final String operation;
        final String access;
        final List<MediaItem> items;
        final List<Album> albums;
        final boolean hasMore;
        final ThumbnailResult thumbnail;
        final int released;
        private BooleanSupplier verifyScope;
        private BooleanSupplier verifyRows;
        private BooleanSupplier verifyGrants;

        private Outcome(
                String status,
                String message,
                String operation,
                String access,
                List<MediaItem> items,
                List<Album> albums,
                boolean hasMore,
                ThumbnailResult thumbnail,
                int released) {
            this.status = status;
            this.message = message;
            this.operation = operation;
            this.access = access;
            this.items = items;
            this.albums = albums;
            this.hasMore = hasMore;
            this.thumbnail = thumbnail;
            this.released = released;
        }

        static Outcome pickCompleted(List<MediaItem> items) {
            return new Outcome("completed", "", OP_PICK_MEDIA, "", Collections.unmodifiableList(items), null, false, null, 0);
        }

        static Outcome accessStatus(String access) {
            return new Outcome("completed", "", OP_ACCESS_STATUS, access, null, null, false, null, 0);
        }

        static Outcome listAlbums(String access, List<Album> albums) {
            return new Outcome("completed", "", OP_LIST_ALBUMS, access, null, Collections.unmodifiableList(albums), false, null, 0);
        }

        static Outcome browseAlbum(String access, List<MediaItem> items, boolean hasMore) {
            return new Outcome("completed", "", OP_BROWSE_ALBUM, access, Collections.unmodifiableList(items), null, hasMore, null, 0);
        }

        static Outcome thumbnail(ThumbnailResult thumbnail) {
            return new Outcome("completed", "", OP_THUMBNAIL, "", null, null, false, thumbnail, 0);
        }

        static Outcome release(int released) {
            return new Outcome("completed", "", OP_RELEASE, "", null, null, false, null, released);
        }

        static Outcome cancelled(String message) {
            return new Outcome("cancelled", message == null ? "" : message, "", "", null, null, false, null, 0);
        }

        static Outcome denied(String message) {
            return new Outcome("denied", message == null ? "" : message, "", "", null, null, false, null, 0);
        }

        static Outcome unsupported(String message) {
            return new Outcome("unsupported", message == null ? "" : message, "", "", null, null, false, null, 0);
        }

        static Outcome failed(String message) {
            return new Outcome("failed", message == null ? "" : message, "", "", null, null, false, null, 0);
        }
    }

    static final class OperationHandle {
        final long generation;
        final String operation;
        final Object owner;
        private final Consumer<Outcome> callback;
        private final Consumer<Runnable> post;
        private final Consumer<Runnable> execute;
        private final Predicate<String> hasPermission;
        private final BooleanSupplier ownerResumed;
        private Outcome pendingOutcome;
        private boolean cancellationQueued;
        private volatile boolean settled;
        volatile boolean awaitingSystemUi;
        volatile boolean awaitingPicker;
        volatile boolean pickerObservedPause;
        volatile boolean cancelled;
        private volatile Runnable onCancel;

        OperationHandle(long generation, String operation, Object owner, boolean awaitingPicker,
                Consumer<Runnable> post, Consumer<Runnable> execute,
                Predicate<String> hasPermission, BooleanSupplier ownerResumed, Consumer<Outcome> callback) {
            this.generation = generation;
            this.operation = operation;
            this.owner = owner;
            this.awaitingPicker = awaitingPicker;
            this.awaitingSystemUi = awaitingPicker;
            this.post = post;
            this.execute = execute;
            this.hasPermission = hasPermission;
            this.ownerResumed = ownerResumed;
            this.callback = callback;
        }

        boolean isCancelled() {
            return cancelled || settled;
        }

        void setCancelAction(Runnable action) {
            this.onCancel = action;
            if (isCancelled() && action != null) {
                runQuietly(action);
            }
        }

        void invokeCancelAction() {
            Runnable action = this.onCancel;
            this.onCancel = null;
            if (action != null) {
                runQuietly(action);
            }
        }

        private static void runQuietly(Runnable action) {
            try {
                action.run();
            } catch (RuntimeException ignored) {
                // Cancellation hooks must never abort teardown.
            }
        }
    }

    private final File stagingDir;
    private final byte[] hmacKey;
    private final AtomicLong sequence = new AtomicLong(0);
    private final Map<String, StagedAsset> stagedAssets = new LinkedHashMap<>();
    private final Map<String, String> knownAlbums = new LinkedHashMap<>();
    private final Map<String, StoreItemRef> knownStoreItems = new LinkedHashMap<>();
    private OperationHandle activeOperation;
    private final Set<String> observedPermissionGroups = new HashSet<>();
    private final AtomicBoolean stagingInProgress = new AtomicBoolean();
    private PermissionSnapshot lastPermissions;
    private boolean disposed;

    MediaLibraryPolicy(File stagingDir) {
        this(stagingDir, randomKey());
    }

    MediaLibraryPolicy(File stagingDir, byte[] hmacKey) {
        if (stagingDir == null) {
            throw new IllegalArgumentException("stagingDir is required");
        }
        if (hmacKey == null || hmacKey.length < 16) {
            throw new IllegalArgumentException("hmacKey must be at least 16 bytes");
        }
        this.stagingDir = stagingDir;
        this.hmacKey = Arrays.copyOf(hmacKey, hmacKey.length);
    }

    private static byte[] randomKey() {
        byte[] key = new byte[32];
        new SecureRandom().nextBytes(key);
        return key;
    }

    static Map<String, String> capabilities(boolean available) {
        return Collections.singletonMap(CAPABILITY, available ? "available" : "unavailable");
    }

    static Map<String, List<String>> supportedOperations(boolean available) {
        if (!available) {
            return Collections.emptyMap();
        }
        return Collections.singletonMap(CAPABILITY, SUPPORTED_OPERATIONS);
    }

    synchronized void cleanStagingDirectory() {
        File[] files = stagingDir.listFiles();
        if (files != null) {
            for (File file : files) {
                if (file.isFile()) {
                    file.delete();
                }
            }
        }
    }

    static int effectivePickerLimit(int requestedMaxItems, int platformMaxLimit) {
        int clampedRequested = Math.max(1, Math.min(requestedMaxItems, MAX_ITEMS));
        int clampedPlatform = Math.max(1, platformMaxLimit);
        return Math.min(clampedRequested, clampedPlatform);
    }

    static boolean isValidKind(String kind) {
        return KIND_PHOTO.equals(kind) || KIND_VIDEO.equals(kind) || KIND_MIXED.equals(kind);
    }

    static boolean isValidAssetId(String id) {
        return isHexPrefixedId(id, "media-");
    }

    static boolean isValidAlbumId(String id) {
        return isHexPrefixedId(id, "album-");
    }

    private static boolean isHexPrefixedId(String id, String prefix) {
        if (id == null || id.length() != prefix.length() + 32 || !id.startsWith(prefix)) {
            return false;
        }
        for (int i = prefix.length(); i < id.length(); i++) {
            char c = id.charAt(i);
            if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) {
                return false;
            }
        }
        return true;
    }

    synchronized String[] permissionsToPrompt(String kind, PermissionSnapshot snapshot) {
        List<String> needed = new ArrayList<>(3);
        if (snapshot.sdkInt >= 33) {
            if (matchesKind(kind, KIND_PHOTO) && snapshot.declaredReadImages
                    && !snapshot.canRead(KIND_PHOTO)
                    && !wasAsked(PERM_READ_MEDIA_IMAGES, snapshot.rationaleReadImages)) {
                needed.add(PERM_READ_MEDIA_IMAGES);
            }
            if (matchesKind(kind, KIND_VIDEO) && snapshot.declaredReadVideo
                    && !snapshot.canRead(KIND_VIDEO)
                    && !wasAsked(PERM_READ_MEDIA_VIDEO, snapshot.rationaleReadVideo)) {
                needed.add(PERM_READ_MEDIA_VIDEO);
            }
            if (snapshot.sdkInt >= 34 && snapshot.declaredUserSelected && !needed.isEmpty()) {
                needed.add(PERM_READ_MEDIA_VISUAL_USER_SELECTED);
            }
        } else if (snapshot.declaredReadExternal && !snapshot.grantedReadExternal
                && !wasAsked(PERM_READ_EXTERNAL_STORAGE, snapshot.rationaleReadExternal)) {
            needed.add(PERM_READ_EXTERNAL_STORAGE);
        }
        return needed.toArray(new String[0]);
    }

    static String normalizeMediaType(String raw) {
        if (raw == null) {
            return null;
        }
        String value = raw;
        int semi = value.indexOf(';');
        if (semi >= 0) {
            value = value.substring(0, semi);
        }
        value = value.trim().toLowerCase(Locale.ROOT);
        if ("image/jpg".equals(value)) {
            value = "image/jpeg";
        }
        if (PHOTO_MIMES.contains(value) || VIDEO_MIMES.contains(value)) {
            return value;
        }
        return null;
    }

    static String classifyKind(String canonicalMime) {
        if (canonicalMime == null) {
            return null;
        }
        if (PHOTO_MIMES.contains(canonicalMime)) {
            return KIND_PHOTO;
        }
        if (VIDEO_MIMES.contains(canonicalMime)) {
            return KIND_VIDEO;
        }
        return null;
    }

    static boolean matchesKind(String requestedKind, String itemKind) {
        if (itemKind == null) {
            return false;
        }
        if (KIND_MIXED.equals(requestedKind)) {
            return KIND_PHOTO.equals(itemKind) || KIND_VIDEO.equals(itemKind);
        }
        return requestedKind != null && requestedKind.equals(itemKind);
    }

    static String sanitizeName(String raw, String canonicalMime) {
        String fallback = defaultNameForMime(canonicalMime);
        if (raw == null) {
            return fallback;
        }
        String cleaned = stripControls(raw).trim();
        if (cleaned.isEmpty() || cleaned.contains("://")) {
            return fallback;
        }
        cleaned = cleaned.replace('/', '_').replace('\\', '_');
        while (cleaned.contains("..")) {
            cleaned = cleaned.replace("..", "_");
        }
        cleaned = cleaned.trim();
        if (cleaned.isEmpty() || ".".equals(cleaned) || "..".equals(cleaned)) {
            return fallback;
        }
        String truncated = truncateUtf8(cleaned, MAX_NAME_BYTES).trim();
        while (truncated.contains("..")) {
            truncated = truncated.replace("..", "_").trim();
        }
        if (truncated.isEmpty() || ".".equals(truncated) || "..".equals(truncated)) {
            return fallback;
        }
        return truncated;
    }

    static String sanitizeTitle(String raw) {
        if (raw == null) {
            return "Album";
        }
        String cleaned = stripControls(raw).trim();
        if (cleaned.isEmpty() || cleaned.contains("://")) {
            return "Album";
        }
        cleaned = cleaned.replace('/', '_').replace('\\', '_');
        while (cleaned.contains("..")) {
            cleaned = cleaned.replace("..", "_");
        }
        cleaned = cleaned.trim();
        if (cleaned.isEmpty()) {
            return "Album";
        }
        String truncated = truncateUtf8(cleaned, MAX_TITLE_BYTES).trim();
        return truncated.isEmpty() ? "Album" : truncated;
    }

    private static String defaultNameForMime(String mime) {
        if ("image/jpeg".equals(mime)) return "photo.jpg";
        if ("image/png".equals(mime)) return "photo.png";
        if ("image/webp".equals(mime)) return "photo.webp";
        if ("image/heic".equals(mime)) return "photo.heic";
        if ("image/heif".equals(mime)) return "photo.heif";
        if ("video/mp4".equals(mime)) return "video.mp4";
        if ("video/webm".equals(mime)) return "video.webm";
        if ("video/quicktime".equals(mime)) return "video.mov";
        if ("video/3gpp".equals(mime)) return "video.3gp";
        return "media.bin";
    }

    private static String stripControls(String value) {
        StringBuilder out = new StringBuilder(value.length());
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            i += Character.charCount(cp);
            if (!Character.isISOControl(cp) && Character.getType(cp) != Character.CONTROL) {
                out.appendCodePoint(cp);
            }
        }
        return out.toString();
    }

    private static String truncateUtf8(String value, int maxBytes) {
        byte[] bytes = value.getBytes(StandardCharsets.UTF_8);
        if (bytes.length <= maxBytes) {
            return value;
        }
        StringBuilder out = new StringBuilder();
        int used = 0;
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            String chunk = new String(Character.toChars(cp));
            int chunkLen = chunk.getBytes(StandardCharsets.UTF_8).length;
            if (used + chunkLen > maxBytes) {
                break;
            }
            out.append(chunk);
            used += chunkLen;
            i += Character.charCount(cp);
        }
        return out.toString();
    }

    private static boolean validThumbnailHeader(String mediaType, byte[] data) {
        if ("image/jpeg".equals(mediaType)) {
            return data.length >= 3
                    && (data[0] & 0xff) == 0xff
                    && (data[1] & 0xff) == 0xd8
                    && (data[2] & 0xff) == 0xff;
        }
        if ("image/png".equals(mediaType)) {
            return data.length >= 8
                    && (data[0] & 0xff) == 0x89
                    && (data[1] & 0xff) == 0x50
                    && (data[2] & 0xff) == 0x4e
                    && (data[3] & 0xff) == 0x47
                    && (data[4] & 0xff) == 0x0d
                    && (data[5] & 0xff) == 0x0a
                    && (data[6] & 0xff) == 0x1a
                    && (data[7] & 0xff) == 0x0a;
        }
        return false;
    }

    String opaqueAssetId(String rawKey) {
        return "media-" + hmacHex("asset:" + (rawKey == null ? "" : rawKey));
    }

    String opaqueAlbumId(String rawBucketKey) {
        String normalized = (rawBucketKey == null || rawBucketKey.isEmpty()) ? "default" : rawBucketKey;
        return "album-" + hmacHex("album:" + normalized);
    }

    private String hmacHex(String input) {
        try {
            Mac mac = Mac.getInstance("HmacSHA256");
            mac.init(new SecretKeySpec(hmacKey, "HmacSHA256"));
            byte[] digest = mac.doFinal(input.getBytes(StandardCharsets.UTF_8));
            char[] chars = new char[32];
            for (int i = 0; i < 16; i++) {
                int v = digest[i] & 0xff;
                chars[i * 2] = HEX[v >>> 4];
                chars[i * 2 + 1] = HEX[v & 0x0f];
            }
            return new String(chars);
        } catch (Exception e) {
            throw new IllegalStateException("HMAC-SHA256 unavailable", e);
        }
    }

    synchronized void recordPermissionPrompted(String[] permissions) {
        Collections.addAll(observedPermissionGroups, permissions);
    }

    private boolean wasAsked(String permission, boolean rationale) {
        return rationale || observedPermissionGroups.contains(permission);
    }

    synchronized String classifyAccess(String requestedKind, PermissionSnapshot snapshot) {
        if (snapshot == null || !snapshot.contentResolverAvailable) {
            clearStoreHandles();
            lastPermissions = null;
            return ACCESS_UNAVAILABLE;
        }
        if (!isValidKind(requestedKind)) {
            return ACCESS_UNAVAILABLE;
        }
        if (lastPermissions != null && scopeNarrowed(KIND_MIXED, lastPermissions, snapshot)) {
            clearStoreHandles();
        }
        lastPermissions = snapshot;

        if (snapshot.sdkInt < 33) {
            if (snapshot.grantedReadExternal) {
                observedPermissionGroups.add(PERM_READ_EXTERNAL_STORAGE);
                return ACCESS_FULL;
            }
            return wasAsked(PERM_READ_EXTERNAL_STORAGE, snapshot.rationaleReadExternal) ? ACCESS_DENIED : ACCESS_NONE;
        }

        int photo = snapshot.scope(KIND_PHOTO);
        int video = snapshot.scope(KIND_VIDEO);
        boolean wantsPhoto = matchesKind(requestedKind, KIND_PHOTO);
        boolean wantsVideo = matchesKind(requestedKind, KIND_VIDEO);
        if (photo != SCOPE_NONE) {
            observedPermissionGroups.add(PERM_READ_MEDIA_IMAGES);
        }
        if (video != SCOPE_NONE) {
            observedPermissionGroups.add(PERM_READ_MEDIA_VIDEO);
        }
        if ((!wantsPhoto || photo == SCOPE_FULL) && (!wantsVideo || video == SCOPE_FULL)) {
            return ACCESS_FULL;
        }
        if ((wantsPhoto && photo != SCOPE_NONE) || (wantsVideo && video != SCOPE_NONE)) {
            return ACCESS_PARTIAL;
        }
        if ((wantsPhoto && snapshot.declaredReadImages && !wasAsked(PERM_READ_MEDIA_IMAGES, snapshot.rationaleReadImages))
                || (wantsVideo && snapshot.declaredReadVideo && !wasAsked(PERM_READ_MEDIA_VIDEO, snapshot.rationaleReadVideo))) {
            return ACCESS_NONE;
        }
        return ((wantsPhoto && wasAsked(PERM_READ_MEDIA_IMAGES, snapshot.rationaleReadImages))
                || (wantsVideo && wasAsked(PERM_READ_MEDIA_VIDEO, snapshot.rationaleReadVideo))) ? ACCESS_DENIED : ACCESS_NONE;
    }

    private static boolean scopeNarrowed(String kind, PermissionSnapshot before, PermissionSnapshot after) {
        return after == null
                || (matchesKind(kind, KIND_PHOTO) && before.scope(KIND_PHOTO) > after.scope(KIND_PHOTO))
                || (matchesKind(kind, KIND_VIDEO) && before.scope(KIND_VIDEO) > after.scope(KIND_VIDEO));
    }

    synchronized String classifyAccess(OperationHandle handle, String kind, PermissionSnapshot snapshot) {
        return isInactive(handle) ? ACCESS_UNAVAILABLE : classifyAccess(kind, snapshot);
    }

    private boolean canPublishRead(
            OperationHandle handle, String kind, PermissionSnapshot before, Supplier<PermissionSnapshot> afterCheck) {
        PermissionSnapshot after = afterCheck.get();
        classifyAccess(handle, kind, after);
        return !scopeNarrowed(kind, before, after);
    }

    private Outcome guardPublication(
            OperationHandle handle, Outcome outcome, String kind, PermissionSnapshot before,
            Supplier<PermissionSnapshot> afterCheck, BooleanSupplier selectedRowsVisible) {
        if (afterCheck != null) {
            outcome.verifyScope = () -> canPublishRead(handle, kind, before, afterCheck);
        }
        outcome.verifyRows = selectedRowsVisible;
        if (handle.hasPermission != null) {
            outcome.verifyGrants = () -> before.grantsStillCover(kind, handle.hasPermission);
        }
        return outcome;
    }

    private static void trackSelectedRow(
            Map<String, Set<String>> rows, PermissionSnapshot before, String kind, String rowKey) {
        if (before.scope(kind) == SCOPE_SELECTED) {
            rows.computeIfAbsent(kind, key -> new HashSet<>()).add(rowKey);
        }
    }

    private static boolean selectedRowsVisible(
            Map<String, Set<String>> rows, BiPredicate<String, Set<String>> visible) {
        for (Map.Entry<String, Set<String>> kind : rows.entrySet()) {
            if (visible == null || !visible.test(kind.getKey(), kind.getValue())) {
                return false;
            }
        }
        return true;
    }

    OperationHandle beginOperation(String operation, boolean awaitingPicker, Consumer<Outcome> callback) {
        return beginOperation(operation, null, awaitingPicker, callback);
    }

    OperationHandle beginOperation(String operation, Object owner, boolean awaitingPicker, Consumer<Outcome> callback) {
        return beginOperation(operation, owner, awaitingPicker, Runnable::run, Runnable::run, null, null, callback);
    }

    OperationHandle beginOperation(String operation, Object owner, boolean awaitingPicker,
            Consumer<Runnable> post, Consumer<Runnable> execute, Predicate<String> hasPermission,
            BooleanSupplier ownerResumed, Consumer<Outcome> callback) {
        OperationHandle handle;
        boolean busy = false;
        boolean wasDisposed = false;
        synchronized (this) {
            if (disposed) {
                wasDisposed = true;
                handle = null;
            } else if (activeOperation != null) {
                busy = true;
                handle = null;
            } else {
                handle = new OperationHandle(sequence.incrementAndGet(), operation, owner, awaitingPicker,
                        post, execute, hasPermission, ownerResumed, callback);
                activeOperation = handle;
            }
        }
        if (wasDisposed) {
            return null;
        }
        if (busy) {
            if (callback != null) {
                post.accept(() -> callback.accept(Outcome.failed("Another media library operation is already in progress.")));
            }
            return null;
        }
        return handle;
    }

    void setAwaitingSystemUi(OperationHandle handle, boolean awaiting) {
        if (handle == null) {
            return;
        }
        synchronized (this) {
            if (activeOperation == handle) {
                handle.awaitingSystemUi = awaiting;
            }
        }
    }

    synchronized boolean markPickerReturned(OperationHandle handle) {
        if (isInactive(handle) || !handle.awaitingPicker) {
            return false;
        }
        handle.awaitingPicker = false;
        handle.awaitingSystemUi = false;
        handle.pickerObservedPause = false;
        return true;
    }

    void onPickerCancelled(OperationHandle handle) {
        if (handle == null) {
            return;
        }
        handle.invokeCancelAction();
        settle(handle, Outcome.cancelled("Media selection cancelled."));
    }

    void onOwnerResumed(Object owner) {
        OperationHandle orphanedPicker = null;
        synchronized (this) {
            if (activeOperation != null
                    && activeOperation.owner == owner
                    && activeOperation.awaitingPicker
                    && activeOperation.pickerObservedPause) {
                orphanedPicker = activeOperation;
                orphanedPicker.cancelled = true;
            }
        }
        if (orphanedPicker != null) {
            onPickerCancelled(orphanedPicker);
        }
    }

    void failOperation(OperationHandle handle, Outcome outcome) {
        if (handle == null) {
            return;
        }
        handle.invokeCancelAction();
        settle(handle, outcome);
    }

    void stagePickedMedia(
            OperationHandle handle,
            String requestedKind,
            int maxItems,
            long maxItemBytes,
            long maxTotalBytes,
            List<PickedSource> sources) {
        if (handle == null) {
            return;
        }
        if (!isValidKind(requestedKind)
                || maxItems < 1 || maxItems > MAX_ITEMS
                || maxItemBytes < 1 || maxItemBytes > MAX_ITEM_BYTES
                || maxTotalBytes < maxItemBytes || maxTotalBytes > MAX_TOTAL_BYTES) {
            settle(handle, Outcome.failed("Invalid media selection request."));
            return;
        }
        if (sources == null || sources.isEmpty()) {
            settle(handle, Outcome.cancelled("Media selection cancelled."));
            return;
        }
        if (sources.size() > maxItems) {
            settle(handle, Outcome.failed("Selected items exceed the requested item limit."));
            return;
        }
        if (isInactive(handle)) {
            return;
        }
        if (!stagingInProgress.compareAndSet(false, true)) {
            settle(handle, Outcome.failed("Previous media staging is still being cleaned up."));
            return;
        }

        List<File> targets = new ArrayList<>(sources.size());
        Map<String, StagedAsset> batch = new LinkedHashMap<>();
        Outcome outcome;
        boolean committed = false;
        try {
            outcome = stageBatch(handle, requestedKind, maxItemBytes, maxTotalBytes, sources, targets, batch);
            if (outcome.items != null) {
                synchronized (this) {
                    if (queueOutcome(handle, outcome)) {
                        stagedAssets.putAll(batch);
                        committed = true;
                    }
                }
            }
        } catch (SecurityException error) {
            outcome = Outcome.denied("Access to selected media was denied.");
        } catch (IOException | RuntimeException error) {
            outcome = Outcome.failed("Selected media could not be staged.");
        } finally {
            if (!committed) {
                for (File target : targets) {
                    target.delete();
                }
            }
            stagingInProgress.set(false);
        }
        if (committed) {
            postOutcome(handle, outcome);
        } else if (outcome.items == null) {
            settle(handle, outcome);
        }
    }

    private Outcome stageBatch(
            OperationHandle handle,
            String requestedKind,
            long maxItemBytes,
            long maxTotalBytes,
            List<PickedSource> sources,
            List<File> targets,
            Map<String, StagedAsset> batch) throws IOException {
        if (!stagingDir.isDirectory() && !stagingDir.mkdirs()) {
            return Outcome.failed("Private media staging directory could not be created.");
        }

        // Count files still on disk, including any that could not be deleted.
        File[] cached = stagingDir.listFiles();
        if (cached == null) {
            return Outcome.failed("Private media staging directory could not be read.");
        }
        long cacheBytesRemaining = MAX_STAGED_BYTES;
        for (File file : cached) {
            cacheBytesRemaining -= file.length();
            if (cacheBytesRemaining <= 0) {
                break;
            }
        }
        if (cached.length > MAX_STAGED_ITEMS - sources.size() || cacheBytesRemaining <= 0) {
            return Outcome.failed("Private media staging cache is full.");
        }

        List<MediaItem> items = new ArrayList<>(sources.size());
        byte[] buffer = new byte[COPY_BUFFER_BYTES];
        long totalBytes = 0L;
        for (PickedSource source : sources) {
            if (isInactive(handle)) {
                return Outcome.cancelled("Media selection cancelled.");
            }
            if (source == null || source.opener == null) {
                return Outcome.failed("Selected media item could not be opened.");
            }
            String mime = normalizeMediaType(source.mediaType);
            String kind = classifyKind(mime);
            if (!matchesKind(requestedKind, kind)) {
                return Outcome.failed("Selected media type is not allowed.");
            }

            File target = File.createTempFile("stage-", ".tmp", stagingDir);
            targets.add(target);
            long itemBytes = 0;
            try (InputStream in = source.opener.open(); FileOutputStream out = new FileOutputStream(target)) {
                if (in == null) {
                    return Outcome.failed("Selected media item could not be read.");
                }
                while (!isInactive(handle)) {
                    int read = in.read(buffer);
                    if (isInactive(handle)) {
                        return Outcome.cancelled("Media selection cancelled.");
                    }
                    if (read == -1) {
                        break;
                    }
                    if (itemBytes > maxItemBytes - read) {
                        return Outcome.failed("Selected media item exceeds the per-item byte limit.");
                    }
                    itemBytes += read;
                    if (itemBytes > maxTotalBytes - totalBytes) {
                        return Outcome.failed("Selected media exceeds the total byte limit.");
                    }
                    if (itemBytes > cacheBytesRemaining - totalBytes) {
                        return Outcome.failed("Private media staging cache is full.");
                    }
                    out.write(buffer, 0, read);
                }
            }

            if (isInactive(handle)) {
                return Outcome.cancelled("Media selection cancelled.");
            }
            if (itemBytes == 0) {
                return Outcome.failed("Selected media item is empty.");
            }
            totalBytes += itemBytes;
            String assetId = opaqueAssetId((source.sourceKey == null ? "" : source.sourceKey) + "#" + sequence.incrementAndGet());
            batch.put(assetId, new StagedAsset(target, kind, mime));
            items.add(new MediaItem(assetId, sanitizeName(source.displayName, mime), kind, mime, itemBytes,
                    Math.max(0, source.width), Math.max(0, source.height),
                    KIND_PHOTO.equals(kind) ? 0L : Math.max(0L, source.durationMillis),
                    Math.max(0L, source.createdAtMillis)));
        }
        return Outcome.pickCompleted(items);
    }

    void completeAccessStatus(OperationHandle handle, String requestedKind, PermissionSnapshot snapshot) {
        if (handle == null) {
            return;
        }
        if (!isValidKind(requestedKind)) {
            settle(handle, Outcome.failed("Invalid media kind."));
            return;
        }
        if (isInactive(handle)) {
            return;
        }
        String access = classifyAccess(handle, requestedKind, snapshot);
        settle(handle, Outcome.accessStatus(access));
    }

    void completeListAlbums(
            OperationHandle handle,
            String requestedKind,
            int maxAlbums,
            PermissionSnapshot before,
            Supplier<List<StoreEntry>> query,
            Supplier<PermissionSnapshot> afterCheck,
            BiPredicate<String, Set<String>> visible) {
        if (handle == null) {
            return;
        }
        if (!isValidKind(requestedKind) || maxAlbums < 1 || maxAlbums > MAX_ALBUMS) {
            settle(handle, Outcome.failed("Invalid list-albums request."));
            return;
        }
        String access = classifyAccess(handle, requestedKind, before);
        if (ACCESS_UNAVAILABLE.equals(access)) {
            settle(handle, Outcome.unsupported("Media library is unavailable."));
            return;
        }
        if (!ACCESS_FULL.equals(access) && !ACCESS_PARTIAL.equals(access)) {
            settle(handle, Outcome.denied("Media library read permission is not granted."));
            return;
        }
        if (isInactive(handle)) {
            return;
        }

        List<StoreEntry> entries;
        try {
            entries = query == null ? Collections.emptyList() : query.get();
        } catch (SecurityException e) {
            clearStoreHandles();
            settle(handle, Outcome.denied("Media library permission was revoked."));
            return;
        } catch (Exception e) {
            if (isInactive(handle)) {
                return;
            }
            settle(handle, Outcome.failed("Media library albums could not be read."));
            return;
        }

        if (isInactive(handle)) {
            return;
        }

        Map<String, AlbumAccumulator> byBucket = new LinkedHashMap<>();
        Map<String, Set<String>> selectedRows = new LinkedHashMap<>();
        if (entries != null) {
            for (StoreEntry entry : entries) {
                if (entry == null) {
                    continue;
                }
                String canonicalMime = normalizeMediaType(entry.mediaType);
                String itemKind = classifyKind(canonicalMime);
                if (!matchesKind(requestedKind, itemKind) || !before.canRead(itemKind)) {
                    continue;
                }
                String bucketKey = (entry.bucketKey == null || entry.bucketKey.isEmpty()) ? "default" : entry.bucketKey;
                AlbumAccumulator acc = byBucket.get(bucketKey);
                if (acc == null) {
                    acc = new AlbumAccumulator(bucketKey, opaqueAlbumId(bucketKey), sanitizeTitle(entry.bucketTitle));
                    byBucket.put(bucketKey, acc);
                }
                acc.add(itemKind);
                // Counts and sort order depend on all eligible rows.
                trackSelectedRow(selectedRows, before, itemKind, entry.rowKey);
            }
        }

        List<AlbumAccumulator> sorted = new ArrayList<>(byBucket.values());
        sorted.sort(Comparator
                .comparingInt((AlbumAccumulator a) -> a.count).reversed()
                .thenComparing(a -> a.title)
                .thenComparing(a -> a.id));

        int limit = Math.min(maxAlbums, sorted.size());
        List<Album> albums = new ArrayList<>(limit);
        Map<String, String> refreshed = new LinkedHashMap<>();
        for (int i = 0; i < limit; i++) {
            AlbumAccumulator acc = sorted.get(i);
            albums.add(new Album(acc.id, acc.title, acc.count, acc.kind()));
            refreshed.put(acc.id, acc.bucketKey);
        }

        if (isInactive(handle)) {
            return;
        }
        if (afterCheck != null && !canPublishRead(handle, requestedKind, before, afterCheck)) {
            settle(handle, Outcome.denied("Media library permission was revoked."));
            return;
        }

        synchronized (this) {
            if (disposed || activeOperation != handle || handle.isCancelled()) {
                return;
            }
            for (Map.Entry<String, String> e : refreshed.entrySet()) {
                if (knownAlbums.size() >= MAX_KNOWN_ALBUMS && !knownAlbums.containsKey(e.getKey())) {
                    String oldest = knownAlbums.keySet().iterator().next();
                    knownAlbums.remove(oldest);
                }
                knownAlbums.put(e.getKey(), e.getValue());
            }
        }
        settle(handle, guardPublication(handle, Outcome.listAlbums(access, albums), requestedKind, before, afterCheck,
                selectedRows.isEmpty() ? null : () -> selectedRowsVisible(selectedRows, visible)));
    }

    void completeBrowseAlbum(
            OperationHandle handle,
            String albumId,
            String requestedKind,
            int limit,
            int offset,
            PermissionSnapshot before,
            Function<String, List<StoreEntry>> queryByBucket,
            Supplier<PermissionSnapshot> afterCheck,
            BiPredicate<String, Set<String>> visible) {
        if (handle == null) {
            return;
        }
        if (!isValidAlbumId(albumId)
                || !isValidKind(requestedKind)
                || limit < 1 || limit > MAX_PAGE_SIZE
                || offset < 0 || offset > MAX_OFFSET) {
            settle(handle, Outcome.failed("Invalid browse-album request."));
            return;
        }
        String access = classifyAccess(handle, requestedKind, before);
        if (ACCESS_UNAVAILABLE.equals(access)) {
            settle(handle, Outcome.unsupported("Media library is unavailable."));
            return;
        }
        if (!ACCESS_FULL.equals(access) && !ACCESS_PARTIAL.equals(access)) {
            settle(handle, Outcome.denied("Media library read permission is not granted."));
            return;
        }

        String bucketKey;
        synchronized (this) {
            bucketKey = knownAlbums.get(albumId);
        }
        if (bucketKey == null) {
            settle(handle, Outcome.failed("Album is not available; refresh the album list."));
            return;
        }
        if (isInactive(handle)) {
            return;
        }

        List<StoreEntry> entries;
        try {
            entries = queryByBucket == null ? Collections.emptyList() : queryByBucket.apply(bucketKey);
        } catch (SecurityException e) {
            clearStoreHandles();
            settle(handle, Outcome.denied("Media library permission was revoked."));
            return;
        } catch (Exception e) {
            if (isInactive(handle)) {
                return;
            }
            settle(handle, Outcome.failed("Album items could not be read."));
            return;
        }

        if (isInactive(handle)) {
            return;
        }

        List<IndexedEntry> filtered = new ArrayList<>();
        Map<String, Set<String>> selectedRows = new LinkedHashMap<>();
        Set<String> seenIds = new HashSet<>();
        if (entries != null) {
            for (StoreEntry entry : entries) {
                if (entry == null) {
                    continue;
                }
                String canonicalMime = normalizeMediaType(entry.mediaType);
                String itemKind = classifyKind(canonicalMime);
                if (!matchesKind(requestedKind, itemKind) || !before.canRead(itemKind)) {
                    continue;
                }
                String rowKey = entry.rowKey == null ? "" : entry.rowKey;
                String assetId = opaqueAssetId("store:" + itemKind + ":" + rowKey);
                if (!seenIds.add(assetId)) {
                    continue;
                }
                // Offset and hasMore depend on rows outside the requested page.
                trackSelectedRow(selectedRows, before, itemKind, rowKey);
                MediaItem item = new MediaItem(
                        assetId,
                        sanitizeName(entry.displayName, canonicalMime),
                        itemKind,
                        canonicalMime,
                        Math.max(0L, entry.sizeBytes),
                        Math.max(0, entry.width),
                        Math.max(0, entry.height),
                        KIND_PHOTO.equals(itemKind) ? 0L : Math.max(0L, entry.durationMillis),
                        Math.max(0L, entry.createdAtMillis));
                filtered.add(new IndexedEntry(entry.dateModifiedSeconds, rowKey, item, new StoreItemRef(itemKind, rowKey, canonicalMime)));
            }
        }

        filtered.sort(Comparator
                .comparingLong((IndexedEntry e) -> e.dateModifiedSeconds).reversed()
                .thenComparing(e -> e.rowKey, Comparator.reverseOrder())
                .thenComparing(e -> e.item.id));

        List<MediaItem> page;
        Map<String, StoreItemRef> pageRefs = new LinkedHashMap<>();
        boolean hasMore;
        if (offset >= filtered.size()) {
            page = Collections.emptyList();
            hasMore = false;
        } else {
            int end = Math.min(offset + limit, filtered.size());
            page = new ArrayList<>(end - offset);
            for (int i = offset; i < end; i++) {
                IndexedEntry indexed = filtered.get(i);
                page.add(indexed.item);
                pageRefs.put(indexed.item.id, indexed.ref);
            }
            hasMore = end < filtered.size();
        }

        if (isInactive(handle)) {
            return;
        }
        if (afterCheck != null && !canPublishRead(handle, requestedKind, before, afterCheck)) {
            settle(handle, Outcome.denied("Media library permission was revoked."));
            return;
        }

        synchronized (this) {
            if (disposed || activeOperation != handle || handle.isCancelled()) {
                return;
            }
            for (Map.Entry<String, StoreItemRef> e : pageRefs.entrySet()) {
                if (knownStoreItems.size() >= MAX_KNOWN_ITEMS && !knownStoreItems.containsKey(e.getKey())) {
                    String oldest = knownStoreItems.keySet().iterator().next();
                    knownStoreItems.remove(oldest);
                }
                knownStoreItems.put(e.getKey(), e.getValue());
            }
        }
        settle(handle, guardPublication(handle, Outcome.browseAlbum(access, page, hasMore), requestedKind, before, afterCheck,
                selectedRows.isEmpty() ? null : () -> selectedRowsVisible(selectedRows, visible)));
    }

    void completeThumbnail(
            OperationHandle handle,
            String assetId,
            int maxDimension,
            int maxBytes,
            Supplier<PermissionSnapshot> beforeCheck,
            ThumbnailLoader loader,
            Supplier<PermissionSnapshot> afterCheck,
            StoreItemAccess selectedItems) {
        if (handle == null) {
            return;
        }
        if (!isValidAssetId(assetId)
                || maxDimension < MIN_THUMBNAIL_DIMENSION || maxDimension > MAX_THUMBNAIL_DIMENSION
                || maxBytes < 1 || maxBytes > MAX_THUMBNAIL_BYTES) {
            settle(handle, Outcome.failed("Invalid thumbnail request."));
            return;
        }
        StagedAsset staged;
        StoreItemRef storeRef;
        synchronized (this) {
            staged = stagedAssets.get(assetId);
            storeRef = staged == null ? knownStoreItems.get(assetId) : null;
        }
        if (staged == null && storeRef == null) {
            settle(handle, Outcome.failed("Media item is not available; refresh the album items."));
            return;
        }
        PermissionSnapshot before = null;
        if (storeRef != null) {
            before = beforeCheck == null ? null : beforeCheck.get();
            String access = classifyAccess(handle, storeRef.kind, before);
            if (ACCESS_UNAVAILABLE.equals(access)) {
                settle(handle, Outcome.unsupported("Media library is unavailable."));
                return;
            }
            if (!ACCESS_FULL.equals(access) && !ACCESS_PARTIAL.equals(access)) {
                settle(handle, Outcome.denied("Media library read permission is not granted."));
                return;
            }
        }
        if (storeRef != null && !hasStoreHandle(assetId, storeRef)) {
            settle(handle, Outcome.denied("Media library permission was revoked."));
            return;
        }
        if (isInactive(handle)) {
            return;
        }

        ThumbnailData data;
        try {
            if (storeRef != null && before.scope(storeRef.kind) == SCOPE_SELECTED
                    && (selectedItems == null || !selectedItems.contains(storeRef))) {
                throw new SecurityException();
            }
            if (isInactive(handle)) {
                return;
            }
            data = loader == null ? null : loader.load(storeRef, staged, maxDimension, maxBytes);
            if (storeRef != null && afterCheck != null && !isInactive(handle)) {
                PermissionSnapshot after = afterCheck.get();
                classifyAccess(handle, storeRef.kind, after);
                if (scopeNarrowed(storeRef.kind, before, after)
                        || (after.scope(storeRef.kind) == SCOPE_SELECTED
                                && (selectedItems == null || !selectedItems.contains(storeRef)))) {
                    throw new SecurityException();
                }
            }
        } catch (SecurityException e) {
            if (storeRef != null) {
                clearStoreHandles();
            }
            settle(handle, Outcome.denied("Media library permission was revoked."));
            return;
        } catch (Exception e) {
            if (isInactive(handle)) {
                return;
            }
            settle(handle, Outcome.failed("Media thumbnail could not be generated."));
            return;
        }

        if (isInactive(handle)) {
            return;
        }
        if (data == null
                || data.bytes == null
                || data.bytes.length < 1
                || data.bytes.length > maxBytes
                || !THUMBNAIL_MIMES.contains(data.mediaType)
                || data.width < 1 || data.width > maxDimension
                || data.height < 1 || data.height > maxDimension
                || !validThumbnailHeader(data.mediaType, data.bytes)) {
            settle(handle, Outcome.failed("Media thumbnail exceeded bounds or was invalid."));
            return;
        }
        Outcome outcome = Outcome.thumbnail(new ThumbnailResult(assetId, data));
        boolean selected = storeRef != null && before.scope(storeRef.kind) == SCOPE_SELECTED;
        settle(handle, storeRef == null ? outcome : guardPublication(handle, outcome, storeRef.kind, before, afterCheck,
                selected ? () -> selectedItems != null && selectedItems.contains(storeRef) : null));
    }

    private synchronized boolean hasStoreHandle(String assetId, StoreItemRef ref) {
        return knownStoreItems.get(assetId) == ref;
    }

    void completeRelease(OperationHandle handle, String assetId) {
        if (handle == null) {
            return;
        }
        if (assetId != null && !assetId.isEmpty() && !isValidAssetId(assetId)) {
            settle(handle, Outcome.failed("Invalid release request."));
            return;
        }
        List<File> toDelete = new ArrayList<>();
        synchronized (this) {
            if (disposed || activeOperation != handle || handle.isCancelled()) {
                return;
            }
            if (assetId == null || assetId.isEmpty()) {
                for (StagedAsset asset : stagedAssets.values()) {
                    toDelete.add(asset.file);
                }
                stagedAssets.clear();
            } else {
                StagedAsset removed = stagedAssets.remove(assetId);
                if (removed != null) {
                    toDelete.add(removed.file);
                }
            }
        }
        for (File file : toDelete) {
            file.delete();
        }
        settle(handle, Outcome.release(toDelete.size()));
    }

    /**
     * Cancels in-flight non-system-UI work when the host pauses. An external
     * system picker or runtime permission dialog pauses the host activity while
     * open, so those operations remain armed until completion, owner loss, or
     * activity destruction.
     */
    void pause() {
        pauseOwner(null, false);
    }

    void pauseOwner(Object owner) {
        pauseOwner(owner, true);
    }

    private void pauseOwner(Object owner, boolean matchOwner) {
        OperationHandle toCancel = null;
        synchronized (this) {
            if (activeOperation != null && (!matchOwner || activeOperation.owner == owner)) {
                if (activeOperation.awaitingPicker) {
                    activeOperation.pickerObservedPause = true;
                }
                if (!activeOperation.awaitingSystemUi) {
                    toCancel = activeOperation;
                    toCancel.cancelled = true;
                }
            }
        }
        if (toCancel != null) {
            toCancel.invokeCancelAction();
            settle(toCancel, Outcome.cancelled("Media library operation cancelled on pause."));
        }
    }

    /**
     * Cancels non-picker work when the owning activity stops. A full-screen
     * system picker stops the hosting activity behind it, so picker-awaiting
     * operations stay armed until the picker returns or the activity destroys.
     */
    void stopOwner(Object owner) {
        OperationHandle toCancel = null;
        synchronized (this) {
            if (activeOperation != null
                    && activeOperation.owner == owner
                    && !activeOperation.awaitingPicker) {
                toCancel = activeOperation;
                toCancel.cancelled = true;
            }
        }
        if (toCancel != null) {
            toCancel.invokeCancelAction();
            settle(toCancel, Outcome.cancelled("Media library operation cancelled on stop."));
        }
    }

    /**
     * Cancels any active operation owned by a destroyed activity while keeping
     * process-scoped opaque IDs and staged files alive across activity
     * recreation.
     */
    void destroyOwner(Object owner) {
        OperationHandle toCancel = null;
        synchronized (this) {
            if (activeOperation != null && activeOperation.owner == owner) {
                toCancel = activeOperation;
                toCancel.cancelled = true;
            }
        }
        if (toCancel != null) {
            toCancel.invokeCancelAction();
            settle(toCancel, Outcome.cancelled("Media library operation cancelled because the activity closed."));
        }
    }

    /**
     * Cancels any active operation (including an open picker) and drops cached
     * store handles when the initiating screen owner is lost.
     */
    void ownerLost() {
        OperationHandle toCancel;
        synchronized (this) {
            knownAlbums.clear();
            knownStoreItems.clear();
            toCancel = activeOperation;
            if (toCancel != null) {
                toCancel.cancelled = true;
            }
        }
        if (toCancel != null) {
            toCancel.invokeCancelAction();
            settle(toCancel, Outcome.cancelled("Media library operation cancelled because the screen left."));
        }
    }

    /**
     * Permanently tears down the policy, suppressing any late callbacks and
     * deleting all staged and in-progress private files.
     */
    void dispose() {
        OperationHandle toCancel;
        List<File> stagedToDelete = new ArrayList<>();
        synchronized (this) {
            disposed = true;
            knownAlbums.clear();
            knownStoreItems.clear();
            for (StagedAsset asset : stagedAssets.values()) {
                stagedToDelete.add(asset.file);
            }
            stagedAssets.clear();
            toCancel = activeOperation;
            activeOperation = null;
            if (toCancel != null) {
                toCancel.cancelled = true;
                toCancel.settled = true;
            }
        }
        if (toCancel != null) {
            toCancel.invokeCancelAction();
        }
        for (File file : stagedToDelete) {
            file.delete();
        }
    }

    synchronized int stagedCount() {
        return stagedAssets.size();
    }

    synchronized File stagedFile(String assetId) {
        StagedAsset asset = stagedAssets.get(assetId);
        return asset == null ? null : asset.file;
    }

    synchronized int knownAlbumCount() {
        return knownAlbums.size();
    }

    synchronized int knownStoreItemCount() {
        return knownStoreItems.size();
    }

    synchronized boolean isBusy() {
        return activeOperation != null;
    }

    synchronized boolean isDisposed() {
        return disposed;
    }

    private synchronized void clearStoreHandles() {
        knownAlbums.clear();
        knownStoreItems.clear();
    }

    private synchronized boolean isInactive(OperationHandle handle) {
        return disposed || activeOperation != handle || handle.isCancelled();
    }

    // Called under the policy lock so staging commit and cancellation cannot race.
    private boolean queueOutcome(OperationHandle handle, Outcome outcome) {
        if (handle == null || disposed || activeOperation != handle) {
            return false;
        }
        if ("cancelled".equals(outcome.status)) {
            if (handle.cancellationQueued) {
                return false;
            }
            handle.cancellationQueued = true;
            handle.cancelled = true;
        } else {
            if (handle.cancelled || handle.pendingOutcome != null) {
                return false;
            }
            handle.pendingOutcome = outcome;
        }
        return true;
    }

    private void settle(OperationHandle handle, Outcome outcome) {
        synchronized (this) {
            if (!queueOutcome(handle, outcome)) {
                return;
            }
        }
        postOutcome(handle, outcome);
    }

    private void postOutcome(OperationHandle handle, Outcome outcome) {
        handle.post.accept(() -> {
            if (outcome.verifyScope == null) {
                publish(handle, outcome, true);
                return;
            }
            if (isInactive(handle)) {
                return;
            }
            // Revalidate after the first delivery post. Provider work must stay off main.
            try {
                handle.execute.accept(() -> {
                    if (isInactive(handle)) {
                        return;
                    }
                    boolean verified = verify(outcome.verifyScope);
                    handle.post.accept(() -> publish(handle, outcome, verified));
                });
            } catch (RuntimeException error) {
                publish(handle, outcome, false);
            }
        });
    }

    private static boolean verify(BooleanSupplier check) {
        try {
            return check == null || check.getAsBoolean();
        } catch (RuntimeException error) {
            return false;
        }
    }

    private boolean verifyRowsAtDelivery(OperationHandle handle, BooleanSupplier check) {
        if (check == null) {
            return true;
        }
        AtomicBoolean started = new AtomicBoolean();
        // Start the worker in the delivery turn so a result cannot age in the main queue.
        FutureTask<Boolean> verification = new FutureTask<>(() -> {
            // A timed-out provider can keep running after its Future is cancelled.
            if (!ROW_VERIFICATION_RUNNING.compareAndSet(false, true)) {
                return false;
            }
            try {
                if (ROW_VERIFICATION_CANCELLING.get() || isInactive(handle)) {
                    return false;
                }
                started.set(true);
                return !Thread.currentThread().isInterrupted() && check.getAsBoolean();
            } finally {
                ROW_VERIFICATION_RUNNING.set(false);
            }
        });
        try {
            handle.execute.accept(verification);
            return verification.get(ROW_VERIFICATION_TIMEOUT_MS, TimeUnit.MILLISECONDS);
        } catch (InterruptedException error) {
            Thread.currentThread().interrupt();
            return false;
        } catch (ExecutionException | TimeoutException | RuntimeException error) {
            return false;
        } finally {
            if (verification.cancel(true) && started.get() && ROW_VERIFICATION_CANCELLING.compareAndSet(false, true)) {
                // CancellationSignal can block while the provider handles cancellation.
                ROW_VERIFICATION_CANCELLATIONS.execute(() -> {
                    try {
                        handle.invokeCancelAction();
                    } finally {
                        ROW_VERIFICATION_CANCELLING.set(false);
                    }
                });
            }
        }
    }

    private void publish(OperationHandle handle, Outcome outcome, boolean verified) {
        boolean cancelled = "cancelled".equals(outcome.status);
        if (!cancelled && isInactive(handle)) {
            return;
        }
        boolean authorized = true;
        if ("completed".equals(outcome.status)) {
            boolean resumed = verify(handle.ownerResumed);
            authorized = resumed && verified && verifyRowsAtDelivery(handle, outcome.verifyRows)
                    && verify(outcome.verifyGrants);
            if (!resumed || !verify(handle.ownerResumed)) {
                outcome = Outcome.cancelled("Media library operation requires a resumed foreground activity.");
                cancelled = true;
            }
        }
        List<File> discard = Collections.emptyList();
        synchronized (this) {
            if (disposed || activeOperation != handle || (handle.cancelled && !cancelled)) {
                return;
            }
            if (!cancelled && !authorized) {
                clearStoreHandles();
                outcome = Outcome.denied("Media library access could not be verified.");
            }
            Outcome pending = handle.pendingOutcome;
            if (cancelled && pending != null && OP_PICK_MEDIA.equals(pending.operation)) {
                discard = new ArrayList<>();
                for (MediaItem item : pending.items) {
                    discard.add(stagedAssets.remove(item.id).file);
                }
            }
            handle.pendingOutcome = null;
            handle.settled = true;
            activeOperation = null;
        }
        for (File file : discard) {
            file.delete();
        }
        if (handle.callback != null) {
            handle.callback.accept(outcome);
        }
    }

    private static final class AlbumAccumulator {
        final String bucketKey;
        final String id;
        final String title;
        int count;
        boolean hasPhoto;
        boolean hasVideo;

        AlbumAccumulator(String bucketKey, String id, String title) {
            this.bucketKey = bucketKey;
            this.id = id;
            this.title = title;
        }

        void add(String itemKind) {
            count++;
            if (KIND_PHOTO.equals(itemKind)) {
                hasPhoto = true;
            } else if (KIND_VIDEO.equals(itemKind)) {
                hasVideo = true;
            }
        }

        String kind() {
            if (hasPhoto && hasVideo) {
                return KIND_MIXED;
            }
            return hasVideo ? KIND_VIDEO : KIND_PHOTO;
        }
    }

    private static final class IndexedEntry {
        final long dateModifiedSeconds;
        final String rowKey;
        final MediaItem item;
        final StoreItemRef ref;

        IndexedEntry(long dateModifiedSeconds, String rowKey, MediaItem item, StoreItemRef ref) {
            this.dateModifiedSeconds = dateModifiedSeconds;
            this.rowKey = rowKey;
            this.item = item;
            this.ref = ref;
        }
    }
}
