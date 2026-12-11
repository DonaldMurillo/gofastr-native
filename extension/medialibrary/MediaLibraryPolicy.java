package dev.gofastr.nativeui;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.Collections;
import java.util.Comparator;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;
import java.util.function.Consumer;
import java.util.function.Function;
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
    static final int MAX_ALBUMS = 64;
    static final int MAX_PAGE_SIZE = 32;
    static final int MAX_OFFSET = 10000;
    static final int MIN_THUMBNAIL_DIMENSION = 32;
    static final int MAX_THUMBNAIL_DIMENSION = 512;
    static final int MAX_THUMBNAIL_BYTES = 36 << 10;
    static final int MAX_TITLE_BYTES = 96;
    static final int MAX_NAME_BYTES = 128;

    private static final int COPY_BUFFER_BYTES = 64 * 1024;
    private static final int MAX_KNOWN_ALBUMS = 256;
    private static final int MAX_KNOWN_ITEMS = 512;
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
        final boolean grantedUserSelected;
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
                boolean grantedUserSelected,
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
            this.grantedUserSelected = grantedUserSelected;
            this.declaredReadExternal = declaredReadExternal;
            this.grantedReadExternal = grantedReadExternal;
            this.rationaleReadExternal = rationaleReadExternal;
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
        final int sizeBytes;
        final String dataBase64;

        ThumbnailResult(String assetId, String mediaType, int width, int height, int sizeBytes, String dataBase64) {
            this.assetId = assetId;
            this.mediaType = mediaType;
            this.width = width;
            this.height = height;
            this.sizeBytes = sizeBytes;
            this.dataBase64 = dataBase64;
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
        private final AtomicBoolean settled = new AtomicBoolean(false);
        volatile boolean awaitingSystemUi;
        volatile boolean awaitingPicker;
        volatile boolean pickerObservedPause;
        volatile boolean cancelled;
        private volatile Runnable onCancel;
        private final List<File> inProgressBatch = new ArrayList<>();

        OperationHandle(long generation, String operation, Object owner, boolean awaitingPicker, Consumer<Outcome> callback) {
            this.generation = generation;
            this.operation = operation;
            this.owner = owner;
            this.awaitingPicker = awaitingPicker;
            this.awaitingSystemUi = awaitingPicker;
            this.callback = callback;
        }

        boolean isCancelled() {
            return cancelled || settled.get();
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
    private boolean observedGrant;
    private boolean observedPrompt;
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

    static String[] missingDeclaredPermissions(String requestedKind, PermissionSnapshot snapshot) {
        if (snapshot == null || !isValidKind(requestedKind)) {
            return new String[0];
        }
        List<String> needed = new ArrayList<>(3);
        if (snapshot.sdkInt >= 34) {
            if ((KIND_PHOTO.equals(requestedKind) || KIND_MIXED.equals(requestedKind))
                    && snapshot.declaredReadImages && !snapshot.grantedReadImages) {
                needed.add(PERM_READ_MEDIA_IMAGES);
            }
            if ((KIND_VIDEO.equals(requestedKind) || KIND_MIXED.equals(requestedKind))
                    && snapshot.declaredReadVideo && !snapshot.grantedReadVideo) {
                needed.add(PERM_READ_MEDIA_VIDEO);
            }
            if (snapshot.declaredUserSelected && !snapshot.grantedUserSelected && !needed.isEmpty()) {
                needed.add(PERM_READ_MEDIA_VISUAL_USER_SELECTED);
            }
        } else if (snapshot.sdkInt == 33) {
            if ((KIND_PHOTO.equals(requestedKind) || KIND_MIXED.equals(requestedKind))
                    && snapshot.declaredReadImages && !snapshot.grantedReadImages) {
                needed.add(PERM_READ_MEDIA_IMAGES);
            }
            if ((KIND_VIDEO.equals(requestedKind) || KIND_MIXED.equals(requestedKind))
                    && snapshot.declaredReadVideo && !snapshot.grantedReadVideo) {
                needed.add(PERM_READ_MEDIA_VIDEO);
            }
        } else {
            if (snapshot.declaredReadExternal && !snapshot.grantedReadExternal) {
                needed.add(PERM_READ_EXTERNAL_STORAGE);
            }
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

    synchronized void recordPermissionPrompted() {
        observedPrompt = true;
    }

    synchronized String classifyAccess(String requestedKind, PermissionSnapshot snapshot) {
        if (snapshot == null || !snapshot.contentResolverAvailable) {
            knownAlbums.clear();
            knownStoreItems.clear();
            return ACCESS_UNAVAILABLE;
        }
        if (!isValidKind(requestedKind)) {
            return ACCESS_UNAVAILABLE;
        }

        String level;
        if (snapshot.sdkInt >= 34) {
            boolean full;
            boolean partial;
            boolean rationale;
            if (KIND_PHOTO.equals(requestedKind)) {
                full = snapshot.grantedReadImages;
                partial = snapshot.grantedUserSelected;
                rationale = snapshot.rationaleReadImages;
            } else if (KIND_VIDEO.equals(requestedKind)) {
                full = snapshot.grantedReadVideo;
                partial = snapshot.grantedUserSelected;
                rationale = snapshot.rationaleReadVideo;
            } else {
                full = snapshot.grantedReadImages && snapshot.grantedReadVideo;
                partial = snapshot.grantedUserSelected || snapshot.grantedReadImages || snapshot.grantedReadVideo;
                rationale = snapshot.rationaleReadImages || snapshot.rationaleReadVideo;
            }
            if (full) {
                level = ACCESS_FULL;
            } else if (partial) {
                level = ACCESS_PARTIAL;
            } else if (observedGrant || observedPrompt || rationale) {
                level = ACCESS_DENIED;
            } else {
                level = ACCESS_NONE;
            }
        } else if (snapshot.sdkInt == 33) {
            boolean full;
            boolean partial;
            boolean rationale;
            if (KIND_PHOTO.equals(requestedKind)) {
                full = snapshot.grantedReadImages;
                partial = false;
                rationale = snapshot.rationaleReadImages;
            } else if (KIND_VIDEO.equals(requestedKind)) {
                full = snapshot.grantedReadVideo;
                partial = false;
                rationale = snapshot.rationaleReadVideo;
            } else {
                full = snapshot.grantedReadImages && snapshot.grantedReadVideo;
                partial = snapshot.grantedReadImages || snapshot.grantedReadVideo;
                rationale = snapshot.rationaleReadImages || snapshot.rationaleReadVideo;
            }
            if (full) {
                level = ACCESS_FULL;
            } else if (partial) {
                level = ACCESS_PARTIAL;
            } else if (observedGrant || observedPrompt || rationale) {
                level = ACCESS_DENIED;
            } else {
                level = ACCESS_NONE;
            }
        } else {
            if (snapshot.grantedReadExternal) {
                level = ACCESS_FULL;
            } else if (observedGrant || observedPrompt || snapshot.rationaleReadExternal) {
                level = ACCESS_DENIED;
            } else {
                level = ACCESS_NONE;
            }
        }

        if (ACCESS_FULL.equals(level) || ACCESS_PARTIAL.equals(level)) {
            observedGrant = true;
        } else {
            knownAlbums.clear();
            knownStoreItems.clear();
        }
        return level;
    }

    OperationHandle beginOperation(String operation, boolean awaitingPicker, Consumer<Outcome> callback) {
        return beginOperation(operation, null, awaitingPicker, callback);
    }

    OperationHandle beginOperation(String operation, Object owner, boolean awaitingPicker, Consumer<Outcome> callback) {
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
                handle = new OperationHandle(sequence.incrementAndGet(), operation, owner, awaitingPicker, callback);
                activeOperation = handle;
            }
        }
        if (wasDisposed) {
            return null;
        }
        if (busy) {
            if (callback != null) {
                callback.accept(Outcome.failed("Another media library operation is already in progress."));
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

    void markPickerReturned(OperationHandle handle) {
        if (handle == null) {
            return;
        }
        synchronized (this) {
            if (activeOperation == handle) {
                handle.awaitingPicker = false;
                handle.awaitingSystemUi = false;
                handle.pickerObservedPause = false;
            }
        }
    }

    void onPickerCancelled(OperationHandle handle) {
        if (handle == null) {
            return;
        }
        handle.invokeCancelAction();
        deleteBatchFiles(handle);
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
        deleteBatchFiles(handle);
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
            deleteBatchFiles(handle);
            return;
        }
        if (!stagingDir.exists() && !stagingDir.mkdirs() && !stagingDir.isDirectory()) {
            settle(handle, Outcome.failed("Private media staging directory could not be created."));
            return;
        }

        List<MediaItem> items = new ArrayList<>(sources.size());
        Map<String, StagedAsset> stagedBatch = new LinkedHashMap<>();
        byte[] buffer = new byte[COPY_BUFFER_BYTES];
        long totalBytes = 0;

        try {
            for (PickedSource source : sources) {
                if (isInactive(handle)) {
                    rollbackBatch(handle, stagedBatch);
                    settle(handle, Outcome.cancelled("Media selection cancelled."));
                    return;
                }
                if (source == null || source.opener == null) {
                    rollbackBatch(handle, stagedBatch);
                    settle(handle, Outcome.failed("Selected media item could not be opened."));
                    return;
                }
                String canonicalMime = normalizeMediaType(source.mediaType);
                String itemKind = classifyKind(canonicalMime);
                if (canonicalMime == null || !matchesKind(requestedKind, itemKind)) {
                    rollbackBatch(handle, stagedBatch);
                    settle(handle, Outcome.failed("Selected media type is not allowed."));
                    return;
                }

                long token = sequence.incrementAndGet();
                File target = new File(stagingDir, "stage-" + token + ".tmp");
                trackBatchFile(handle, target);

                long itemBytes = 0;
                Outcome abortOutcome = null;
                try (InputStream in = source.opener.open(); FileOutputStream out = new FileOutputStream(target)) {
                    if (in == null) {
                        abortOutcome = Outcome.failed("Selected media item could not be read.");
                    } else {
                        int read;
                        while ((read = in.read(buffer)) != -1) {
                            if (isInactive(handle)) {
                                abortOutcome = Outcome.cancelled("Media selection cancelled.");
                                break;
                            }
                            if (read == 0) {
                                continue;
                            }
                            if (itemBytes > maxItemBytes - read) {
                                abortOutcome = Outcome.failed("Selected media item exceeds the per-item byte limit.");
                                break;
                            }
                            itemBytes += read;
                            if (itemBytes > maxTotalBytes - totalBytes) {
                                abortOutcome = Outcome.failed("Selected media exceeds the total byte limit.");
                                break;
                            }
                            out.write(buffer, 0, read);
                        }
                        if (abortOutcome == null) {
                            out.flush();
                        }
                    }
                }
                if (abortOutcome != null) {
                    rollbackBatch(handle, stagedBatch);
                    settle(handle, abortOutcome);
                    return;
                }

                if (itemBytes == 0) {
                    rollbackBatch(handle, stagedBatch);
                    settle(handle, Outcome.failed("Selected media item is empty."));
                    return;
                }

                totalBytes += itemBytes;
                String assetId = opaqueAssetId((source.sourceKey == null ? "" : source.sourceKey) + "#" + token);
                String safeName = sanitizeName(source.displayName, canonicalMime);
                int width = Math.max(0, source.width);
                int height = Math.max(0, source.height);
                long duration = KIND_PHOTO.equals(itemKind) ? 0L : Math.max(0L, source.durationMillis);
                long createdAt = Math.max(0L, source.createdAtMillis);
                stagedBatch.put(assetId, new StagedAsset(target, itemKind, canonicalMime));
                items.add(new MediaItem(assetId, safeName, itemKind, canonicalMime, itemBytes, width, height, duration, createdAt));
            }

            boolean committed = false;
            synchronized (this) {
                if (!disposed && activeOperation == handle && !handle.isCancelled()) {
                    stagedAssets.putAll(stagedBatch);
                    handle.inProgressBatch.clear();
                    committed = true;
                }
            }
            if (!committed) {
                rollbackBatch(handle, stagedBatch);
                settle(handle, Outcome.cancelled("Media selection cancelled."));
                return;
            }
            settle(handle, Outcome.pickCompleted(items));
        } catch (SecurityException e) {
            rollbackBatch(handle, stagedBatch);
            settle(handle, Outcome.denied("Access to selected media was denied."));
        } catch (Exception e) {
            rollbackBatch(handle, stagedBatch);
            settle(handle, Outcome.failed("Selected media could not be staged."));
        }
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
        String access = classifyAccess(requestedKind, snapshot);
        settle(handle, Outcome.accessStatus(access));
    }

    void completeListAlbums(
            OperationHandle handle,
            String requestedKind,
            int maxAlbums,
            PermissionSnapshot before,
            Supplier<List<StoreEntry>> query,
            Supplier<PermissionSnapshot> afterCheck) {
        if (handle == null) {
            return;
        }
        if (!isValidKind(requestedKind) || maxAlbums < 1 || maxAlbums > MAX_ALBUMS) {
            settle(handle, Outcome.failed("Invalid list-albums request."));
            return;
        }
        String access = classifyAccess(requestedKind, before);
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

        if (afterCheck != null) {
            String afterAccess = classifyAccess(requestedKind, afterCheck.get());
            if (!ACCESS_FULL.equals(afterAccess) && !ACCESS_PARTIAL.equals(afterAccess)) {
                settle(handle, Outcome.denied("Media library permission was revoked."));
                return;
            }
            access = afterAccess;
        }
        if (isInactive(handle)) {
            return;
        }

        Map<String, AlbumAccumulator> byBucket = new LinkedHashMap<>();
        if (entries != null) {
            for (StoreEntry entry : entries) {
                if (entry == null) {
                    continue;
                }
                String canonicalMime = normalizeMediaType(entry.mediaType);
                String itemKind = classifyKind(canonicalMime);
                if (canonicalMime == null || !matchesKind(requestedKind, itemKind)) {
                    continue;
                }
                String bucketKey = (entry.bucketKey == null || entry.bucketKey.isEmpty()) ? "default" : entry.bucketKey;
                AlbumAccumulator acc = byBucket.get(bucketKey);
                if (acc == null) {
                    acc = new AlbumAccumulator(bucketKey, opaqueAlbumId(bucketKey), sanitizeTitle(entry.bucketTitle));
                    byBucket.put(bucketKey, acc);
                }
                acc.add(itemKind);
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
        settle(handle, Outcome.listAlbums(access, albums));
    }

    void completeBrowseAlbum(
            OperationHandle handle,
            String albumId,
            String requestedKind,
            int limit,
            int offset,
            PermissionSnapshot before,
            Function<String, List<StoreEntry>> queryByBucket,
            Supplier<PermissionSnapshot> afterCheck) {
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
        String access = classifyAccess(requestedKind, before);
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

        if (afterCheck != null) {
            String afterAccess = classifyAccess(requestedKind, afterCheck.get());
            if (!ACCESS_FULL.equals(afterAccess) && !ACCESS_PARTIAL.equals(afterAccess)) {
                settle(handle, Outcome.denied("Media library permission was revoked."));
                return;
            }
            access = afterAccess;
        }
        if (isInactive(handle)) {
            return;
        }

        List<IndexedEntry> filtered = new ArrayList<>();
        Set<String> seenIds = new HashSet<>();
        if (entries != null) {
            for (StoreEntry entry : entries) {
                if (entry == null) {
                    continue;
                }
                String canonicalMime = normalizeMediaType(entry.mediaType);
                String itemKind = classifyKind(canonicalMime);
                if (canonicalMime == null || !matchesKind(requestedKind, itemKind)) {
                    continue;
                }
                String rowKey = entry.rowKey == null ? "" : entry.rowKey;
                String assetId = opaqueAssetId("store:" + itemKind + ":" + rowKey);
                if (!seenIds.add(assetId)) {
                    continue;
                }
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
        settle(handle, Outcome.browseAlbum(access, page, hasMore));
    }

    void completeThumbnail(
            OperationHandle handle,
            String assetId,
            int maxDimension,
            int maxBytes,
            Supplier<PermissionSnapshot> beforeCheck,
            ThumbnailLoader loader,
            Supplier<PermissionSnapshot> afterCheck) {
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
        if (storeRef != null) {
            PermissionSnapshot before = beforeCheck == null ? null : beforeCheck.get();
            String access = classifyAccess(storeRef.kind, before);
            if (ACCESS_UNAVAILABLE.equals(access)) {
                settle(handle, Outcome.unsupported("Media library is unavailable."));
                return;
            }
            if (!ACCESS_FULL.equals(access) && !ACCESS_PARTIAL.equals(access)) {
                settle(handle, Outcome.denied("Media library read permission is not granted."));
                return;
            }
        }
        if (isInactive(handle)) {
            return;
        }

        ThumbnailData data;
        try {
            data = loader == null ? null : loader.load(storeRef, staged, maxDimension, maxBytes);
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

        if (storeRef != null && afterCheck != null) {
            String afterAccess = classifyAccess(storeRef.kind, afterCheck.get());
            if (!ACCESS_FULL.equals(afterAccess) && !ACCESS_PARTIAL.equals(afterAccess)) {
                settle(handle, Outcome.denied("Media library permission was revoked."));
                return;
            }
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
        String encoded = Base64.getEncoder().encodeToString(data.bytes);
        settle(handle, Outcome.thumbnail(new ThumbnailResult(
                assetId,
                data.mediaType,
                data.width,
                data.height,
                data.bytes.length,
                encoded)));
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
            deleteBatchFiles(toCancel);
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
            deleteBatchFiles(toCancel);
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
            deleteBatchFiles(toCancel);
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
            deleteBatchFiles(toCancel);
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
                toCancel.settled.set(true);
            }
        }
        if (toCancel != null) {
            toCancel.invokeCancelAction();
            deleteBatchFiles(toCancel);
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

    private void trackBatchFile(OperationHandle handle, File file) {
        synchronized (handle.inProgressBatch) {
            handle.inProgressBatch.add(file);
        }
    }

    private void rollbackBatch(OperationHandle handle, Map<String, StagedAsset> stagedBatch) {
        for (StagedAsset asset : stagedBatch.values()) {
            asset.file.delete();
        }
        stagedBatch.clear();
        deleteBatchFiles(handle);
    }

    private void deleteBatchFiles(OperationHandle handle) {
        List<File> files;
        synchronized (handle.inProgressBatch) {
            files = new ArrayList<>(handle.inProgressBatch);
            handle.inProgressBatch.clear();
        }
        for (File file : files) {
            file.delete();
        }
    }

    private void settle(OperationHandle handle, Outcome outcome) {
        if (handle == null || !handle.settled.compareAndSet(false, true)) {
            return;
        }
        boolean deliver;
        synchronized (this) {
            if (activeOperation == handle) {
                activeOperation = null;
            }
            deliver = !disposed;
        }
        if (deliver && handle.callback != null) {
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
