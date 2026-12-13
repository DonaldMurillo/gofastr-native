package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.res.AssetFileDescriptor;
import android.database.Cursor;
import android.media.MediaMetadataRetriever;
import android.net.Uri;
import android.os.Build;
import android.os.CancellationSignal;
import android.os.OperationCanceledException;
import android.os.ParcelFileDescriptor;
import android.provider.MediaStore;
import android.provider.OpenableColumns;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.Closeable;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.concurrent.Executor;
import java.util.function.Consumer;

/** Bounded multi-select mixed photo and video picker backed by Go stream transfers. */
final class MediaPicker {
    static final String CAPABILITY = PhotoLibrary.CAPABILITY;
    static final String OPERATION = PhotoLibrary.PICK_MEDIA;
    static final String PROGRESS_TITLE = "Importing media\u2026";
    static final String KIND_PHOTO = "photo";
    static final String KIND_VIDEO = "video";
    static final int MAX_ITEMS = 10;
    static final long MAX_ITEM_BYTES = 64L << 20;
    static final long MAX_TOTAL_BYTES = 256L << 20;
    static final int MAX_IMAGE_DIMENSION = 2048;
    static final int MAX_MEDIA_DIMENSION = 16384;
    static final long MAX_DURATION_MILLIS = 24L * 60L * 60L * 1000L;
    static final int MAX_NAME_BYTES = 200;
    private static final int SNIFF_HEADER_BYTES = 64;

    static final class VideoMetadata {
        final int width;
        final int height;
        final long durationMillis;

        VideoMetadata(int width, int height, long durationMillis) {
            this.width = width;
            this.height = height;
            this.durationMillis = durationMillis;
        }
    }

    interface Host {
        void launchPicker(Intent intent) throws Exception;
        boolean canCopyFor(Object owner);
        Runnable showProgress(String title, Runnable onCancel);
        ContentResolver contentResolver();
        String cacheDirectory();
        void runOnWorker(Runnable task);
        void runOnMain(Runnable task);
        default int sdkInt() { return Build.VERSION.SDK_INT; }
        default int pickImagesMaxLimit() { return sdkInt() >= 33 ? Api33.pickImagesMaxLimit() : 0; }
        default boolean photoPickerAvailable() { return false; }
        default VideoMetadata probeVideoMetadata(Uri uri) { return null; }
    }

    private static final class Api33 {
        static int pickImagesMaxLimit() {
            return MediaStore.getPickImagesMaxLimit();
        }
    }

    static final class Request {
        final String title;
        final boolean allowPhoto;
        final boolean allowVideo;
        final int maxItems;
        final long maxItemBytes;
        final long maxTotalBytes;
        final int maxImageDimension;

        Request(String title, boolean allowPhoto, boolean allowVideo, int maxItems,
                long maxItemBytes, long maxTotalBytes, int maxImageDimension) {
            this.title = title;
            this.allowPhoto = allowPhoto;
            this.allowVideo = allowVideo;
            this.maxItems = maxItems;
            this.maxItemBytes = maxItemBytes;
            this.maxTotalBytes = maxTotalBytes;
            this.maxImageDimension = maxImageDimension;
        }

        boolean allowsKind(String kind) {
            return (KIND_PHOTO.equals(kind) && allowPhoto) || (KIND_VIDEO.equals(kind) && allowVideo);
        }

        static Request parse(JSONObject raw) {
            if (raw == null) return null;
            String title = raw.optString("title", "");
            if (title.trim().isEmpty() || title.getBytes(StandardCharsets.UTF_8).length > MAX_NAME_BYTES
                    || hasControlChar(title)) {
                return null;
            }
            JSONArray rawKinds = JSON.array(raw, "kinds");
            if (rawKinds.length() < 1 || rawKinds.length() > 2) return null;
            boolean allowPhoto = false;
            boolean allowVideo = false;
            for (int i = 0; i < rawKinds.length(); i++) {
                String kind = rawKinds.optString(i, "");
                if (KIND_PHOTO.equals(kind)) {
                    if (allowPhoto) return null;
                    allowPhoto = true;
                } else if (KIND_VIDEO.equals(kind)) {
                    if (allowVideo) return null;
                    allowVideo = true;
                } else {
                    return null;
                }
            }
            long maxItems = raw.optLong("maxItems", 0L);
            long maxItemBytes = raw.optLong("maxItemBytes", 0L);
            long maxTotalBytes = raw.optLong("maxTotalBytes", 0L);
            long maxImageDimension = raw.optLong("maxImageDimension", 0L);
            if (maxItems < 1 || maxItems > MAX_ITEMS
                    || maxItemBytes < 1 || maxItemBytes > MAX_ITEM_BYTES
                    || maxTotalBytes < maxItemBytes || maxTotalBytes > MAX_TOTAL_BYTES
                    || maxImageDimension < 0 || maxImageDimension > MAX_IMAGE_DIMENSION) {
                return null;
            }
            if (maxImageDimension > 0 && !allowPhoto) return null;
            return new Request(title, allowPhoto, allowVideo, (int) maxItems,
                    maxItemBytes, maxTotalBytes, (int) maxImageDimension);
        }
    }

    private enum Phase { IDLE, PICKING, WAITING_FOR_RESUME, COPYING }

    private final StreamFiles.Bridge bridge;
    private final Host host;

    private Phase phase = Phase.IDLE;
    private String activeId;
    private Object activeOwner;
    private Request activeRequest;
    private Consumer<JSONObject> activeCallback;
    private List<Uri> selectedUris;
    private BatchTransfer activeTransfer;
    private Runnable dismissDialog;

    private String settlingId;
    private Object settlingOwner;
    private boolean disposed;

    MediaPicker(StreamFiles.Bridge bridge, Host host) {
        this.bridge = bridge;
        this.host = host;
    }

    static boolean photoPickerAvailable(Context context) {
        if (context == null || Build.VERSION.SDK_INT < 33) return false;
        try {
            PackageManager pm = context.getPackageManager();
            if (pm == null) return false;
            return new Intent(MediaStore.ACTION_PICK_IMAGES).resolveActivity(pm) != null;
        } catch (RuntimeException ignored) {
            return false;
        }
    }

    static boolean getContentAvailable(Context context) {
        if (context == null) return false;
        try {
            PackageManager pm = context.getPackageManager();
            if (pm == null) return false;
            Intent probe = new Intent(Intent.ACTION_GET_CONTENT)
                    .addCategory(Intent.CATEGORY_OPENABLE)
                    .setType("*/*");
            probe.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
            return probe.resolveActivity(pm) != null;
        } catch (RuntimeException ignored) {
            return false;
        }
    }

    static boolean available(Context context) {
        return photoPickerAvailable(context) || getContentAvailable(context);
    }

    static Intent pickerIntent(Request request, int sdkInt, int pickImagesMaxLimit, boolean usePhotoPicker) {
        if (sdkInt >= 33 && usePhotoPicker) {
            Intent intent = new Intent(MediaStore.ACTION_PICK_IMAGES);
            if (request.allowPhoto && !request.allowVideo) {
                intent.setType("image/*");
            } else if (!request.allowPhoto && request.allowVideo) {
                intent.setType("video/*");
            }
            if (request.maxItems > 1) {
                int limit = pickImagesMaxLimit > 0
                        ? Math.min(request.maxItems, pickImagesMaxLimit)
                        : request.maxItems;
                if (limit > 1) {
                    intent.putExtra(MediaStore.EXTRA_PICK_IMAGES_MAX, limit);
                }
            }
            return intent;
        }
        Intent intent = new Intent(Intent.ACTION_GET_CONTENT)
                .addCategory(Intent.CATEGORY_OPENABLE);
        if (request.maxItems > 1) {
            intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
        }
        intent.putExtra(Intent.EXTRA_TITLE, request.title);
        if (request.allowPhoto && request.allowVideo) {
            intent.setType("*/*");
            intent.putExtra(Intent.EXTRA_MIME_TYPES, new String[]{"image/*", "video/*"});
        } else if (request.allowPhoto) {
            intent.setType("image/*");
            intent.putExtra(Intent.EXTRA_MIME_TYPES, new String[]{"image/*"});
        } else {
            intent.setType("video/*");
            intent.putExtra(Intent.EXTRA_MIME_TYPES, new String[]{"video/*"});
        }
        return intent;
    }

    static VideoMetadata extractVideoMetadata(Context context, Uri uri) {
        if (context == null || uri == null) return null;
        MediaMetadataRetriever retriever = new MediaMetadataRetriever();
        try {
            retriever.setDataSource(context, uri);
            int width = parsePositiveInt(retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_WIDTH));
            int height = parsePositiveInt(retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_HEIGHT));
            int rotation = parsePositiveInt(retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_ROTATION));
            if ((rotation == 90 || rotation == 270) && width > 0 && height > 0) {
                int tmp = width;
                width = height;
                height = tmp;
            }
            if (width <= 0 || height <= 0 || width > MAX_MEDIA_DIMENSION || height > MAX_MEDIA_DIMENSION) {
                width = 0;
                height = 0;
            }
            long duration = parsePositiveLong(retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_DURATION));
            if (duration < 0 || duration > MAX_DURATION_MILLIS) {
                duration = 0;
            }
            if (width == 0 && duration == 0) return null;
            return new VideoMetadata(width, height, duration);
        } catch (RuntimeException ignored) {
            return null;
        } finally {
            try { retriever.release(); } catch (Exception ignored) {}
        }
    }

    private static int parsePositiveInt(String value) {
        if (value == null || value.isEmpty()) return 0;
        try {
            int parsed = Integer.parseInt(value.trim());
            return Math.max(0, parsed);
        } catch (NumberFormatException ignored) {
            return 0;
        }
    }

    private static long parsePositiveLong(String value) {
        if (value == null || value.isEmpty()) return 0;
        try {
            long parsed = Long.parseLong(value.trim());
            return Math.max(0L, parsed);
        } catch (NumberFormatException ignored) {
            return 0L;
        }
    }

    static String sniffMediaType(byte[] data, int len) {
        if (data == null || len <= 0) return null;
        if (len >= 3
                && (data[0] & 0xFF) == 0xFF
                && (data[1] & 0xFF) == 0xD8
                && (data[2] & 0xFF) == 0xFF) {
            return "image/jpeg";
        }
        if (len >= 8
                && (data[0] & 0xFF) == 0x89
                && data[1] == 'P'
                && data[2] == 'N'
                && data[3] == 'G'
                && (data[4] & 0xFF) == 0x0D
                && (data[5] & 0xFF) == 0x0A
                && (data[6] & 0xFF) == 0x1A
                && (data[7] & 0xFF) == 0x0A) {
            return "image/png";
        }
        if (len >= 12
                && data[0] == 'R' && data[1] == 'I' && data[2] == 'F' && data[3] == 'F'
                && data[8] == 'W' && data[9] == 'E' && data[10] == 'B' && data[11] == 'P') {
            return "image/webp";
        }
        String isoType = sniffIsoFtyp(data, len);
        if (isoType != null) {
            return isoType;
        }
        if (isWebMHeader(data, len)) {
            return "video/webm";
        }
        return null;
    }

    private static String sniffIsoFtyp(byte[] data, int len) {
        if (len < 16) return null;
        if (data[4] != 'f' || data[5] != 't' || data[6] != 'y' || data[7] != 'p') return null;
        long boxSize = ((data[0] & 0xFFL) << 24)
                | ((data[1] & 0xFFL) << 16)
                | ((data[2] & 0xFFL) << 8)
                | (data[3] & 0xFFL);
        if (boxSize < 16L || boxSize > len || ((boxSize - 16L) % 4L) != 0L) return null;
        if (!isPrintableBrand(data, 8)) return null;
        String major = brandString(data, 8);
        int end = (int) boxSize;
        for (int off = 16; off < end; off += 4) {
            if (data[off] == 0 && data[off + 1] == 0 && data[off + 2] == 0 && data[off + 3] == 0) {
                continue;
            }
            if (!isPrintableBrand(data, off)) return null;
            if (isRejectedIsoBmffBrand(brandString(data, off))) return null;
        }
        if ("qt  ".equals(major)) return "video/quicktime";
        if (isRejectedIsoBmffBrand(major)) return null;
        if (isMp4VideoBrand(major)) return "video/mp4";
        return null;
    }

    private static boolean isPrintableBrand(byte[] data, int off) {
        for (int i = off; i < off + 4; i++) {
            int b = data[i] & 0xFF;
            if (b < 0x20 || b > 0x7E) return false;
        }
        return true;
    }

    private static String brandString(byte[] data, int off) {
        return new String(data, off, 4, StandardCharsets.US_ASCII);
    }

    private static boolean isRejectedIsoBmffBrand(String brand) {
        switch (brand) {
            case "heic":
            case "heix":
            case "hevc":
            case "hevx":
            case "heim":
            case "heis":
            case "hevm":
            case "hevs":
            case "mif1":
            case "msf1":
            case "miaf":
            case "avif":
            case "avis":
            case "M4A ":
            case "m4a ":
            case "M4B ":
            case "m4b ":
            case "M4P ":
            case "m4p ":
            case "f4a ":
            case "f4b ":
            case "F4A ":
            case "F4B ":
            case "jp2 ":
            case "jpx ":
            case "jpm ":
            case "jxl ":
                return true;
            default:
                return false;
        }
    }

    private static boolean isMp4VideoBrand(String brand) {
        switch (brand) {
            case "isom":
            case "iso2":
            case "iso3":
            case "iso4":
            case "iso5":
            case "iso6":
            case "iso7":
            case "iso8":
            case "iso9":
            case "mp41":
            case "mp42":
            case "avc1":
            case "M4V ":
            case "m4v ":
            case "f4v ":
            case "F4V ":
            case "3gp4":
            case "3gp5":
            case "3gp6":
            case "3gp7":
            case "3g2a":
            case "mp71":
            case "dash":
            case "msdh":
            case "msix":
            case "msnv":
            case "MSNV":
            case "ndas":
            case "ndsc":
            case "ndsh":
            case "ndsm":
            case "ndsp":
            case "ndss":
            case "ndxc":
            case "ndxh":
            case "ndxm":
            case "ndxp":
            case "ndxs":
                return true;
            default:
                return false;
        }
    }

    private static boolean isWebMHeader(byte[] data, int len) {
        if (len < 6
                || (data[0] & 0xFF) != 0x1A
                || (data[1] & 0xFF) != 0x45
                || (data[2] & 0xFF) != 0xDF
                || (data[3] & 0xFF) != 0xA3) {
            return false;
        }
        long[] headerSizeOut = new long[2];
        if (!readEbmlVintSize(data, 4, len, headerSizeOut)) return false;
        long headerSize = headerSizeOut[0];
        int pos = (int) headerSizeOut[1];
        if (headerSize <= 0L || headerSize > (len - pos)) return false;
        int headerEnd = pos + (int) headerSize;
        boolean sawDocType = false;
        long[] idOut = new long[2];
        long[] sizeOut = new long[2];
        while (pos < headerEnd) {
            if (!readEbmlElementId(data, pos, headerEnd, idOut)) return false;
            int elemId = (int) idOut[0];
            int afterId = (int) idOut[1];
            if (!readEbmlVintSize(data, afterId, headerEnd, sizeOut)) return false;
            long elemSize = sizeOut[0];
            int afterSize = (int) sizeOut[1];
            if (elemSize < 0L || elemSize > (headerEnd - afterSize)) return false;
            int payloadEnd = afterSize + (int) elemSize;
            if (elemId == 0x4282) {
                if (sawDocType
                        || elemSize != 4L
                        || data[afterSize] != 'w'
                        || data[afterSize + 1] != 'e'
                        || data[afterSize + 2] != 'b'
                        || data[afterSize + 3] != 'm') {
                    return false;
                }
                sawDocType = true;
            }
            pos = payloadEnd;
        }
        return pos == headerEnd && sawDocType;
    }

    private static boolean readEbmlElementId(byte[] data, int pos, int limit, long[] out) {
        if (pos >= limit) return false;
        int first = data[pos] & 0xFF;
        int width;
        if ((first & 0x80) != 0) width = 1;
        else if ((first & 0x40) != 0) width = 2;
        else if ((first & 0x20) != 0) width = 3;
        else if ((first & 0x10) != 0) width = 4;
        else return false;
        if (pos + width > limit) return false;
        int id = 0;
        for (int i = 0; i < width; i++) {
            id = (id << 8) | (data[pos + i] & 0xFF);
        }
        int dataMask = (1 << (7 * width)) - 1;
        if ((id & dataMask) == 0 || (id & dataMask) == dataMask) return false;
        out[0] = id;
        out[1] = pos + width;
        return true;
    }

    private static boolean readEbmlVintSize(byte[] data, int pos, int limit, long[] out) {
        if (pos >= limit) return false;
        int first = data[pos] & 0xFF;
        if (first == 0) return false;
        int width = 1;
        int mask = 0x80;
        while ((first & mask) == 0) {
            mask >>= 1;
            width++;
        }
        if (pos + width > limit) return false;
        long val = first & (mask - 1);
        for (int i = 1; i < width; i++) {
            val = (val << 8) | (data[pos + i] & 0xFFL);
        }
        long unknown = (1L << (7 * width)) - 1L;
        if (val == unknown) return false;
        out[0] = val;
        out[1] = pos + width;
        return true;
    }

    static String kindForMediaType(String mediaType) {
        if ("image/jpeg".equals(mediaType) || "image/png".equals(mediaType) || "image/webp".equals(mediaType)) {
            return KIND_PHOTO;
        }
        if ("video/mp4".equals(mediaType) || "video/quicktime".equals(mediaType) || "video/webm".equals(mediaType)) {
            return KIND_VIDEO;
        }
        return null;
    }

    static String canonicalExtension(String mediaType) {
        if ("image/jpeg".equals(mediaType)) return ".jpg";
        if ("image/png".equals(mediaType)) return ".png";
        if ("image/webp".equals(mediaType)) return ".webp";
        if ("video/mp4".equals(mediaType)) return ".mp4";
        if ("video/quicktime".equals(mediaType)) return ".mov";
        if ("video/webm".equals(mediaType)) return ".webm";
        return "";
    }

    static boolean extensionMatches(String name, String mediaType) {
        if (name == null) return false;
        int dot = name.lastIndexOf('.');
        if (dot <= 0) return false;
        String ext = name.substring(dot).toLowerCase(Locale.ROOT);
        if ("image/jpeg".equals(mediaType)) return ".jpg".equals(ext) || ".jpeg".equals(ext);
        if ("image/png".equals(mediaType)) return ".png".equals(ext);
        if ("image/webp".equals(mediaType)) return ".webp".equals(ext);
        if ("video/mp4".equals(mediaType)) return ".mp4".equals(ext) || ".m4v".equals(ext);
        if ("video/quicktime".equals(mediaType)) return ".mov".equals(ext) || ".qt".equals(ext);
        if ("video/webm".equals(mediaType)) return ".webm".equals(ext);
        return false;
    }

    static String sanitizeDisplayName(String rawName, String kind, String mediaType, int index) {
        String ext = canonicalExtension(mediaType);
        if (validPlainName(rawName)) {
            int dot = rawName.lastIndexOf('.');
            if (dot > 0 && extensionMatches(rawName, mediaType)) {
                return rawName;
            }
            if (dot < 0 && !ext.isEmpty()) {
                String candidate = rawName + ext;
                if (candidate.getBytes(StandardCharsets.UTF_8).length <= MAX_NAME_BYTES) {
                    return candidate;
                }
            }
        }
        return kind + "-" + (index + 1) + ext;
    }

    private static boolean validPlainName(String name) {
        if (name == null || name.isEmpty() || !name.equals(name.trim())) return false;
        if (name.getBytes(StandardCharsets.UTF_8).length > MAX_NAME_BYTES) return false;
        if (".".equals(name) || "..".equals(name) || name.contains("..") || name.startsWith(".")
                || name.indexOf('/') >= 0 || name.indexOf('\\') >= 0
                || name.indexOf(':') >= 0 || name.indexOf('\0') >= 0) {
            return false;
        }
        return !hasControlChar(name);
    }

    static int[] parseImageDimensions(byte[] data, int len, String mediaType) {
        if (data == null || len < 12) return null;
        int w = 0;
        int h = 0;
        if ("image/png".equals(mediaType)) {
            if (len >= 33 && int32BE(data, 8) == 13
                    && data[12] == 'I' && data[13] == 'H' && data[14] == 'D' && data[15] == 'R') {
                w = int32BE(data, 16);
                h = int32BE(data, 20);
            }
        } else if ("image/webp".equals(mediaType)) {
            if (len >= 30 && data[12] == 'V' && data[13] == 'P' && data[14] == '8' && data[15] == 'X') {
                w = 1 + ((data[24] & 0xFF) | ((data[25] & 0xFF) << 8) | ((data[26] & 0xFF) << 16));
                h = 1 + ((data[27] & 0xFF) | ((data[28] & 0xFF) << 8) | ((data[29] & 0xFF) << 16));
            } else if (len >= 25 && data[12] == 'V' && data[13] == 'P' && data[14] == '8' && data[15] == 'L'
                    && (data[20] & 0xFF) == 0x2F) {
                int bits = int32LE(data, 21);
                w = (bits & 0x3FFF) + 1;
                h = ((bits >>> 14) & 0x3FFF) + 1;
            } else if (len >= 30 && data[12] == 'V' && data[13] == 'P' && data[14] == '8' && data[15] == ' '
                    && (data[23] & 0xFF) == 0x9D && (data[24] & 0xFF) == 0x01 && (data[25] & 0xFF) == 0x2A) {
                w = ((data[26] & 0xFF) | ((data[27] & 0xFF) << 8)) & 0x3FFF;
                h = ((data[28] & 0xFF) | ((data[29] & 0xFF) << 8)) & 0x3FFF;
            }
        } else if ("image/jpeg".equals(mediaType)) {
            int pos = 2;
            while (pos + 1 < len) {
                while (pos < len && (data[pos] & 0xFF) != 0xFF) pos++;
                while (pos < len && (data[pos] & 0xFF) == 0xFF) pos++;
                if (pos >= len) break;
                int marker = data[pos++] & 0xFF;
                if (marker == 0xD9 || marker == 0xDA) break;
                if (marker == 0x01 || (marker >= 0xD0 && marker <= 0xD8)) continue;
                if (pos + 1 >= len) break;
                int segLen = ((data[pos] & 0xFF) << 8) | (data[pos + 1] & 0xFF);
                if (segLen < 2 || pos + segLen > len) break;
                boolean isSof = marker >= 0xC0 && marker <= 0xCF
                        && marker != 0xC4 && marker != 0xC8 && marker != 0xCC;
                if (isSof && segLen >= 7) {
                    h = ((data[pos + 3] & 0xFF) << 8) | (data[pos + 4] & 0xFF);
                    w = ((data[pos + 5] & 0xFF) << 8) | (data[pos + 6] & 0xFF);
                    break;
                }
                pos += segLen;
            }
        }
        if (w < 1 || h < 1 || w > MAX_MEDIA_DIMENSION || h > MAX_MEDIA_DIMENSION) return null;
        return new int[]{w, h};
    }

    private static int int32BE(byte[] b, int off) {
        return ((b[off] & 0xFF) << 24)
                | ((b[off + 1] & 0xFF) << 16)
                | ((b[off + 2] & 0xFF) << 8)
                | (b[off + 3] & 0xFF);
    }

    private static int int32LE(byte[] b, int off) {
        return (b[off] & 0xFF)
                | ((b[off + 1] & 0xFF) << 8)
                | ((b[off + 2] & 0xFF) << 16)
                | ((b[off + 3] & 0xFF) << 24);
    }

    /** Streaming JPEG SOF0..SOF15 dimension parser that works across arbitrary chunk sizes and large EXIF headers. */
    static final class JpegDimensionScanner {
        private static final int S_SOI0 = 0, S_SOI1 = 1, S_FIND_FF = 2, S_MARKER = 3,
                S_LEN_HI = 4, S_LEN_LO = 5, S_SKIP = 6, S_SOF = 7, S_DONE = 8;
        private int state = S_SOI0;
        private boolean inSof;
        private int remaining;
        private int sofPos;
        private final byte[] sof = new byte[5];
        int width;
        int height;

        boolean failed() {
            return state == S_DONE && (width < 1 || height < 1);
        }

        void feed(byte[] buf, int off, int len) {
            int end = off + len;
            for (int i = off; i < end && state != S_DONE; i++) {
                int b = buf[i] & 0xFF;
                switch (state) {
                    case S_SOI0:
                        state = (b == 0xFF) ? S_SOI1 : S_DONE;
                        break;
                    case S_SOI1:
                        state = (b == 0xD8) ? S_FIND_FF : S_DONE;
                        break;
                    case S_FIND_FF:
                        if (b == 0xFF) state = S_MARKER;
                        break;
                    case S_MARKER:
                        if (b == 0xFF) break;
                        if (b == 0x00) { state = S_FIND_FF; break; }
                        if (b == 0xD9 || b == 0xDA) { state = S_DONE; break; }
                        if (b == 0x01 || (b >= 0xD0 && b <= 0xD8)) { state = S_FIND_FF; break; }
                        inSof = b >= 0xC0 && b <= 0xCF && b != 0xC4 && b != 0xC8 && b != 0xCC;
                        state = S_LEN_HI;
                        break;
                    case S_LEN_HI:
                        remaining = b << 8;
                        state = S_LEN_LO;
                        break;
                    case S_LEN_LO:
                        remaining |= b;
                        if (remaining < 2) { state = S_DONE; break; }
                        remaining -= 2;
                        if (inSof) {
                            if (remaining < 5) { state = S_DONE; break; }
                            sofPos = 0;
                            state = S_SOF;
                        } else {
                            state = remaining == 0 ? S_FIND_FF : S_SKIP;
                        }
                        break;
                    case S_SKIP:
                        if (--remaining == 0) state = S_FIND_FF;
                        break;
                    case S_SOF:
                        sof[sofPos++] = (byte) b;
                        if (sofPos == 5) {
                            int h = ((sof[1] & 0xFF) << 8) | (sof[2] & 0xFF);
                            int w = ((sof[3] & 0xFF) << 8) | (sof[4] & 0xFF);
                            if (w >= 1 && h >= 1 && w <= MAX_MEDIA_DIMENSION && h <= MAX_MEDIA_DIMENSION) {
                                width = w;
                                height = h;
                            }
                            state = S_DONE;
                        }
                        break;
                    default:
                        state = S_DONE;
                        break;
                }
            }
        }
    }

    private static boolean hasControlChar(String value) {
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            if (Character.isISOControl(cp)) return true;
            i += Character.charCount(cp);
        }
        return false;
    }

    boolean busy() {
        return phase != Phase.IDLE;
    }

    void start(String id, JSONObject pickJson, boolean admittedForeground, Object owner, Consumer<JSONObject> callback) {
        if (disposed) return;
        if (bridge == null || id == null || id.isEmpty()) {
            callback.accept(JSON.object("status", "unsupported"));
            return;
        }
        if (!admittedForeground || owner == null || !host.canCopyFor(owner)) {
            bridge.release(id);
            callback.accept(JSON.object("status", "cancelled"));
            return;
        }
        if (phase != Phase.IDLE) {
            bridge.release(id);
            callback.accept(JSON.object("status", "failed"));
            return;
        }
        Request request = Request.parse(pickJson);
        if (request == null) {
            bridge.cancel(id);
            bridge.release(id);
            callback.accept(JSON.object("status", "failed"));
            return;
        }
        phase = Phase.PICKING;
        activeId = id;
        activeOwner = owner;
        activeRequest = request;
        activeCallback = callback;
        try {
            int sdk = host.sdkInt();
            boolean usePhotoPicker = sdk >= 33 && host.photoPickerAvailable();
            int maxLimit = usePhotoPicker ? host.pickImagesMaxLimit() : 0;
            host.launchPicker(pickerIntent(request, sdk, maxLimit, usePhotoPicker));
        } catch (ActivityNotFoundException e) {
            abortActive("unsupported");
        } catch (SecurityException e) {
            abortActive("denied");
        } catch (Exception e) {
            abortActive("failed");
        }
    }

    boolean onActivityResult(int resultCode, Intent data) {
        if (disposed || phase != Phase.PICKING) return false;
        if (resultCode != Activity.RESULT_OK) {
            abortActive("cancelled");
            return true;
        }
        List<Uri> uris = MultiImport.extractUris(data);
        if (uris == null) {
            abortActive("failed");
            return true;
        }
        if (uris.isEmpty()) {
            abortActive("cancelled");
            return true;
        }
        if (uris.size() > activeRequest.maxItems) {
            abortActive("failed");
            return true;
        }
        selectedUris = uris;
        phase = Phase.WAITING_FOR_RESUME;
        return true;
    }

    void resume() {
        if (disposed || phase != Phase.WAITING_FOR_RESUME) return;
        if (!host.canCopyFor(activeOwner)) {
            abortActive("cancelled");
            return;
        }
        final List<Uri> uris = selectedUris;
        selectedUris = null;
        phase = Phase.COPYING;
        final String id = activeId;
        final BatchTransfer transfer = new BatchTransfer(bridge, host, id, activeRequest);
        activeTransfer = transfer;
        try {
            dismissDialog = host.showProgress(PROGRESS_TITLE, this::cancelCopy);
            final ContentResolver resolver = host.contentResolver();
            final String cacheDir = host.cacheDirectory();
            host.runOnWorker(() -> {
                JSONObject outcome = transfer.transfer(resolver, uris, cacheDir);
                host.runOnMain(() -> onWorkerDone(transfer, id, outcome));
            });
        } catch (RuntimeException ignored) {
            activeTransfer = null;
            abortActive("failed");
        }
    }

    private void onWorkerDone(BatchTransfer transfer, String id, JSONObject outcome) {
        if (disposed || phase != Phase.COPYING || activeTransfer != transfer || !id.equals(activeId)) {
            if (bridge != null && id != null) bridge.release(id);
            return;
        }
        if (!host.canCopyFor(activeOwner)) {
            abortActive("cancelled");
            return;
        }
        Runnable dismiss = dismissDialog;
        Consumer<JSONObject> callback = activeCallback;
        Object owner = activeOwner;
        phase = Phase.IDLE;
        activeId = null;
        activeOwner = null;
        activeRequest = null;
        activeCallback = null;
        activeTransfer = null;
        dismissDialog = null;
        if (dismiss != null) dismiss.run();
        String status = outcome == null ? "failed" : outcome.optString("status", "failed");
        if ("completed".equals(status)) {
            settlingId = id;
            settlingOwner = owner;
            if (callback != null) callback.accept(outcome);
        } else {
            bridge.cancel(id);
            bridge.release(id);
            if (callback != null) callback.accept(JSON.object("status", status));
        }
    }

    boolean cancelCopy() {
        if (disposed || (phase != Phase.COPYING && phase != Phase.WAITING_FOR_RESUME)) return false;
        abortActive("cancelled");
        return true;
    }

    void pause() {
        if (phase == Phase.COPYING) {
            abortActive("cancelled");
        }
    }

    void ownerLost(Object owner) {
        if (owner == null) return;
        if (phase != Phase.IDLE && activeOwner == owner) {
            abortActive("cancelled");
        }
        if (settlingId != null && settlingOwner == owner) {
            String id = settlingId;
            settlingId = null;
            settlingOwner = null;
            if (bridge != null) bridge.release(id);
        }
    }

    void settled(String id) {
        if (settlingId != null && settlingId.equals(id)) {
            settlingId = null;
            settlingOwner = null;
        }
    }

    void dispose() {
        disposed = true;
        Runnable dismiss = dismissDialog;
        BatchTransfer transfer = activeTransfer;
        String id = activeId;
        String pendingSettlement = settlingId;
        phase = Phase.IDLE;
        activeId = null;
        activeOwner = null;
        activeRequest = null;
        activeCallback = null;
        selectedUris = null;
        activeTransfer = null;
        dismissDialog = null;
        settlingId = null;
        settlingOwner = null;
        if (dismiss != null) dismiss.run();
        if (transfer != null) transfer.cancel(host::runOnWorker);
        if (id != null && bridge != null) {
            bridge.cancel(id);
            bridge.release(id);
        }
        if (pendingSettlement != null && bridge != null) {
            bridge.release(pendingSettlement);
        }
    }

    private void abortActive(String status) {
        String id = activeId;
        BatchTransfer transfer = activeTransfer;
        Runnable dismiss = dismissDialog;
        Consumer<JSONObject> callback = activeCallback;
        phase = Phase.IDLE;
        activeId = null;
        activeOwner = null;
        activeRequest = null;
        activeCallback = null;
        selectedUris = null;
        activeTransfer = null;
        dismissDialog = null;
        if (dismiss != null) dismiss.run();
        if (transfer != null) transfer.cancel(host::runOnWorker);
        if (id != null && bridge != null) {
            bridge.cancel(id);
            bridge.release(id);
        }
        if (!disposed && callback != null) {
            callback.accept(JSON.object("status", status));
        }
    }

    private static final class SourceMeta {
        final Uri uri;
        final String displayName;
        final long declaredSize;

        SourceMeta(Uri uri, String displayName, long declaredSize) {
            this.uri = uri;
            this.displayName = displayName;
            this.declaredSize = declaredSize;
        }
    }

    static final class BatchTransfer {
        private final StreamFiles.Bridge bridge;
        private final Host host;
        private final String id;
        private final Request request;
        private final CancellationSignal signal = new CancellationSignal();
        private Closeable active;
        private volatile boolean cancelled;

        BatchTransfer(StreamFiles.Bridge bridge, Host host, String id, Request request) {
            this.bridge = bridge;
            this.host = host;
            this.id = id;
            this.request = request;
        }

        void cancel(Executor cleanup) {
            Closeable opened;
            synchronized (this) {
                if (cancelled) return;
                cancelled = true;
                opened = active;
            }
            bridge.cancel(id);
            bridge.release(id);
            cleanup.execute(() -> {
                signal.cancel();
                if (opened != null) closeQuietly(opened);
            });
        }

        private void checkCancelled() {
            if (cancelled) throw new OperationCanceledException();
        }

        private synchronized void track(Closeable opened) {
            checkCancelled();
            active = opened;
        }

        private synchronized void untrack(Closeable opened) {
            if (active == opened) active = null;
        }

        private static void closeQuietly(Closeable opened) {
            try { opened.close(); } catch (IOException ignored) {}
        }

        private List<SourceMeta> precheckSources(ContentResolver resolver, List<Uri> uris) throws IOException {
            List<SourceMeta> sources = new ArrayList<>(uris.size());
            long declaredTotal = 0;
            for (Uri uri : uris) {
                checkCancelled();
                if (uri == null || !ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) {
                    throw new IOException("Provider content URI required");
                }
                String displayName = null;
                long declaredSize = -1L;
                try (Cursor cursor = resolver.query(uri,
                        new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE},
                        null, null, null, signal)) {
                    if (cursor != null && cursor.moveToFirst()) {
                        int nameIndex = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                        if (nameIndex < 0) nameIndex = 0;
                        displayName = cursor.getString(nameIndex);
                        int sizeIndex = cursor.getColumnIndex(OpenableColumns.SIZE);
                        if (sizeIndex >= 0 && !cursor.isNull(sizeIndex)) {
                            declaredSize = cursor.getLong(sizeIndex);
                        }
                    }
                }
                if (declaredSize == 0) {
                    throw new IOException("Selected media item is empty");
                }
                if (declaredSize > 0) {
                    if (declaredSize > request.maxItemBytes || declaredSize > request.maxTotalBytes - declaredTotal) {
                        throw new IOException("Selected media exceeds byte limit");
                    }
                    declaredTotal += declaredSize;
                }
                sources.add(new SourceMeta(uri, displayName, declaredSize));
            }
            return sources;
        }

        JSONObject transfer(ContentResolver resolver, List<Uri> uris, String directory) {
            try {
                checkCancelled();
                if (resolver == null || uris == null || uris.isEmpty() || uris.size() > request.maxItems) {
                    throw new IOException("Invalid media selection");
                }
                int chunkSize = bridge.chunkSize();
                if (chunkSize < 1) throw new IOException("Invalid stream chunk size");

                List<SourceMeta> sources = precheckSources(resolver, uris);
                long totalBytes = 0;
                byte[] buffer = new byte[chunkSize];
                byte[] sniff = new byte[SNIFF_HEADER_BYTES];
                JSONArray items = new JSONArray();

                for (int i = 0; i < sources.size(); i++) {
                    checkCancelled();
                    SourceMeta source = sources.get(i);
                    AssetFileDescriptor asset = resolver.openAssetFileDescriptor(source.uri, "r", signal);
                    if (asset == null) throw new IOException("No provider input");
                    String kind;
                    String mediaType;
                    String name;
                    long fileBytes = 0;
                    int width = 0;
                    int height = 0;
                    long durationMillis = 0;
                    try {
                        long descriptorLength = asset.getDeclaredLength();
                        long expectedBytes = descriptorLength == AssetFileDescriptor.UNKNOWN_LENGTH
                                ? source.declaredSize : descriptorLength;
                        if (descriptorLength < AssetFileDescriptor.UNKNOWN_LENGTH
                                || expectedBytes == 0
                                || expectedBytes > request.maxItemBytes
                                || expectedBytes > request.maxTotalBytes - totalBytes) {
                            throw new IOException("Selected media exceeds byte limit");
                        }
                        try (InputStream input = asset.createInputStream()) {
                            if (input == null) throw new IOException("No provider input stream");
                            track(input);
                            try {
                                int sniffLen = 0;
                                boolean eof = false;
                                while (sniffLen < SNIFF_HEADER_BYTES) {
                                    checkCancelled();
                                    int maxRead = (int) Math.min(SNIFF_HEADER_BYTES - sniffLen,
                                            Math.min(request.maxItemBytes - fileBytes, request.maxTotalBytes - totalBytes));
                                    if (maxRead <= 0) {
                                        if (input.read() != -1) {
                                            throw new IOException("Selected media exceeds byte limit");
                                        }
                                        eof = true;
                                        break;
                                    }
                                    int n = input.read(sniff, sniffLen, maxRead);
                                    if (n == -1) {
                                        eof = true;
                                        break;
                                    }
                                    if (n == 0) throw new IOException("Provider made no progress");
                                    sniffLen += n;
                                    fileBytes += n;
                                    totalBytes += n;
                                }
                                if (sniffLen == 0) throw new IOException("Selected media item is empty");
                                mediaType = sniffMediaType(sniff, sniffLen);
                                kind = kindForMediaType(mediaType);
                                if (mediaType == null || kind == null || !request.allowsKind(kind)) {
                                    throw new IOException("Unsupported or disallowed media content");
                                }
                                JpegDimensionScanner jpegScanner = "image/jpeg".equals(mediaType)
                                        ? new JpegDimensionScanner() : null;
                                if (KIND_PHOTO.equals(kind)) {
                                    if (jpegScanner != null) {
                                        jpegScanner.feed(sniff, 0, sniffLen);
                                        if (jpegScanner.failed()) {
                                            throw new IOException("Selected photo header or dimensions are invalid");
                                        }
                                        if (request.maxImageDimension > 0 && jpegScanner.width > 0
                                                && (jpegScanner.width > request.maxImageDimension
                                                        || jpegScanner.height > request.maxImageDimension)) {
                                            throw new IOException("Selected photo exceeds dimension limit");
                                        }
                                    } else {
                                        int[] dims = parseImageDimensions(sniff, sniffLen, mediaType);
                                        if (dims == null) {
                                            throw new IOException("Selected photo header or dimensions are invalid");
                                        }
                                        width = dims[0];
                                        height = dims[1];
                                        if (request.maxImageDimension > 0
                                                && (width > request.maxImageDimension
                                                        || height > request.maxImageDimension)) {
                                            throw new IOException("Selected photo exceeds dimension limit");
                                        }
                                    }
                                }
                                name = sanitizeDisplayName(source.displayName, kind, mediaType, i);
                                bridge.beginImport(id, directory, name, mediaType);
                                for (int off = 0; off < sniffLen; off += chunkSize) {
                                    int part = Math.min(chunkSize, sniffLen - off);
                                    System.arraycopy(sniff, off, buffer, 0, part);
                                    bridge.writeImport(id, buffer, part);
                                }
                                if (!eof) {
                                    int count;
                                    while ((count = input.read(buffer)) != -1) {
                                        checkCancelled();
                                        if (count == 0) throw new IOException("Provider made no progress");
                                        if (count > request.maxItemBytes - fileBytes
                                                || count > request.maxTotalBytes - totalBytes) {
                                            throw new IOException("Selected media exceeds byte limit");
                                        }
                                        if (jpegScanner != null) {
                                            jpegScanner.feed(buffer, 0, count);
                                            if (jpegScanner.failed()) {
                                                throw new IOException("Selected photo header or dimensions are invalid");
                                            }
                                            if (request.maxImageDimension > 0 && jpegScanner.width > 0
                                                    && (jpegScanner.width > request.maxImageDimension
                                                            || jpegScanner.height > request.maxImageDimension)) {
                                                throw new IOException("Selected photo exceeds dimension limit");
                                            }
                                        }
                                        bridge.writeImport(id, buffer, count);
                                        fileBytes += count;
                                        totalBytes += count;
                                    }
                                }
                                checkCancelled();
                                if (expectedBytes >= 0 && fileBytes != expectedBytes) {
                                    throw new IOException("Provider input length changed");
                                }
                                if (KIND_PHOTO.equals(kind)) {
                                    if (jpegScanner != null) {
                                        width = jpegScanner.width;
                                        height = jpegScanner.height;
                                    }
                                    if (width < 1 || height < 1
                                            || width > MAX_MEDIA_DIMENSION
                                            || height > MAX_MEDIA_DIMENSION) {
                                        throw new IOException("Selected photo header or dimensions are invalid");
                                    }
                                    if (request.maxImageDimension > 0
                                            && (width > request.maxImageDimension
                                                    || height > request.maxImageDimension)) {
                                        throw new IOException("Selected photo exceeds dimension limit");
                                    }
                                }
                                ParcelFileDescriptor descriptor = asset.getParcelFileDescriptor();
                                if (descriptor != null) descriptor.checkError();
                            } finally {
                                untrack(input);
                            }
                        }
                    } finally {
                        asset.close();
                    }
                    checkCancelled();
                    bridge.finishImport(id);
                    if (KIND_VIDEO.equals(kind)) {
                        checkCancelled();
                        VideoMetadata videoMeta = host.probeVideoMetadata(source.uri);
                        checkCancelled();
                        if (videoMeta != null) {
                            if (videoMeta.width > 0 && videoMeta.height > 0
                                    && videoMeta.width <= MAX_MEDIA_DIMENSION
                                    && videoMeta.height <= MAX_MEDIA_DIMENSION) {
                                width = videoMeta.width;
                                height = videoMeta.height;
                            }
                            if (videoMeta.durationMillis > 0 && videoMeta.durationMillis <= MAX_DURATION_MILLIS) {
                                durationMillis = videoMeta.durationMillis;
                            }
                        }
                    }
                    JSONObject item = JSON.object(
                            "kind", kind,
                            "name", name,
                            "mediaType", mediaType,
                            "size", fileBytes);
                    if (width > 0 && height > 0) {
                        item.put("width", width);
                        item.put("height", height);
                    }
                    if (KIND_VIDEO.equals(kind) && durationMillis > 0) {
                        item.put("durationMillis", durationMillis);
                    }
                    items.put(item);
                }

                checkCancelled();
                bridge.finishMultiImport(id);
                checkCancelled();
                return JSON.object("status", "completed", "media", JSON.object("items", items));
            } catch (Exception error) {
                String status = cancelled || error instanceof OperationCanceledException ? "cancelled"
                        : error instanceof SecurityException ? "denied" : "failed";
                bridge.cancel(id);
                bridge.release(id);
                return JSON.object("status", status);
            }
        }
    }
}
