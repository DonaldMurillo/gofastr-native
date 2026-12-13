package dev.gofastr.nativeui;

import android.content.ClipData;
import android.content.ClipDescription;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.database.Cursor;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.provider.OpenableColumns;
import android.util.Base64;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.concurrent.Executor;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.zip.CRC32;

/** Explicit clipboard operations. Discovery only checks for the system service. */
final class ClipboardAccess {
    static final int MAX_FILES = 4; // sharing.MaxFiles
    static final int MAX_FILES_BYTES = 1 << 20; // sharing.MaxBytes
    static final int MAX_FILENAME_BYTES = 200; // files.Document name limit
    static final int MAX_MEDIA_TYPE_BYTES = 128; // sharing mediaType limit
    private static final int MAX_IMAGE_BYTES = 1 << 20; // sharing.MaxImageBytes
    private static final int MAX_IMAGE_DIMENSION = 2048; // sharing.MaxImageDimension
    private static final int MAX_SOURCE_IMAGE_BYTES = 4 << 20;
    private static final int MAX_IMAGE_BASE64_LENGTH = ((MAX_IMAGE_BYTES + 2) / 3) * 4;
    private static final int MAX_FILES_BASE64_LENGTH = ((MAX_FILES_BYTES + 2) / 3) * 4;
    private static final int MAX_CLIP_SCAN = 32;
    private static final String READ = "read", WRITE = "write", READ_IMAGE = "read-image", WRITE_IMAGE = "write-image", READ_FILES = "read-files", WRITE_FILES = "write-files";
    private static final String PNG_MEDIA_TYPE = "image/png";
    private static final String DEFAULT_MEDIA_TYPE = "application/octet-stream";
    private static final String CLIPBOARD_PNG_NAME = "clipboard.png";
    private static final String IMAGE_LIMIT_ERROR = "Clipboard image exceeds the transfer limit";
    private static final String FILE_LIMIT_ERROR = "Clipboard files exceed the transfer limit";
    private static final byte[] PNG_SIGNATURE = new byte[]{(byte) 0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'};
    private static final int CHUNK_IHDR = ('I' << 24) | ('H' << 16) | ('D' << 8) | 'R';
    private static final int CHUNK_IDAT = ('I' << 24) | ('D' << 16) | ('A' << 8) | 'T';
    private static final int CHUNK_IEND = ('I' << 24) | ('E' << 16) | ('N' << 8) | 'D';
    private static final int CHUNK_ACTL = ('a' << 24) | ('c' << 16) | ('T' << 8) | 'L';
    private static final int FOURCC_VP8X = ('V' << 24) | ('P' << 16) | ('8' << 8) | 'X';
    private static final int FOURCC_ANIM = ('A' << 24) | ('N' << 16) | ('I' << 8) | 'M';
    private static final int FOURCC_ANMF = ('A' << 24) | ('N' << 16) | ('M' << 8) | 'F';

    private final Context context;
    private final ClipboardText textClipboard;
    private final Executor workers;
    private final Executor main;
    private List<File> stagedFiles = Collections.emptyList();
    private volatile boolean disposed;

    private enum PngStatus { VALID, INVALID, ANIMATED }

    private static final class FileSpec {
        final String name;
        final String mediaType;
        final String encoded;

        FileSpec(String name, String mediaType, String encoded) {
            this.name = name;
            this.mediaType = mediaType;
            this.encoded = encoded;
        }
    }

    private static final class DecodedFile {
        final String name;
        final String mediaType;
        final byte[] bytes;

        DecodedFile(String name, String mediaType, byte[] bytes) {
            this.name = name;
            this.mediaType = mediaType;
            this.bytes = bytes;
        }
    }

    static final class Owner {
        private final BooleanSupplier generationCurrent;
        private final BooleanSupplier windowFocused;

        Owner(BooleanSupplier generationCurrent, BooleanSupplier windowFocused) {
            this.generationCurrent = generationCurrent;
            this.windowFocused = windowFocused;
        }

        // The generation comes from the activity's volatile field. Workers must only read that field.
        boolean isCurrent() { return generationCurrent.getAsBoolean(); }

        // The focus check reads Android view state and runs on the main thread.
        boolean ownsWindow() { return isCurrent() && windowFocused.getAsBoolean(); }
    }

    ClipboardAccess(Context context, Executor workers, Executor main) {
        this.context = context;
        this.textClipboard = new ClipboardText(context);
        this.workers = workers;
        this.main = main;
    }

    List<String> operations() {
        if (textClipboard.manager == null) return Collections.emptyList();
        List<String> ops = new ArrayList<>();
        ops.add(READ);
        ops.add(WRITE);
        ops.add(READ_IMAGE);
        ops.add(WRITE_IMAGE);
        if (context.getContentResolver() != null) {
            ops.add(READ_FILES);
            if (TransferProvider.available(context)) {
                ops.add(WRITE_FILES);
            }
        }
        return Collections.unmodifiableList(ops);
    }

    static boolean isRead(JSONObject service) {
        String operation = clipboardOperation(service);
        return READ.equals(operation) || READ_IMAGE.equals(operation) || READ_FILES.equals(operation);
    }

    static boolean requiresOwner(JSONObject service) {
        String operation = clipboardOperation(service);
        return READ.equals(operation) || READ_IMAGE.equals(operation) || WRITE_IMAGE.equals(operation)
            || READ_FILES.equals(operation) || WRITE_FILES.equals(operation);
    }

    private static String clipboardOperation(JSONObject service) {
        JSONObject clipboard = service == null ? null : service.optJSONObject("clipboard");
        return clipboard == null ? "" : clipboard.optString("operation");
    }

    void perform(JSONObject request, Owner owner, Consumer<JSONObject> done) {
        switch (request.optString("operation")) {
            case READ:
                done.accept(textClipboard.perform(request, disposed || owner == null ? null : owner::ownsWindow));
                return;
            case "":
            case WRITE:
                JSONObject result = textClipboard.perform(request, null);
                if ("completed".equals(result.optString("status"))) releaseStagedFiles();
                done.accept(result);
                return;
            case READ_IMAGE:
                readImage(owner, done);
                return;
            case WRITE_IMAGE:
                writeImage(request.optJSONObject("image"), owner, done);
                return;
            case READ_FILES:
                readFiles(owner, done);
                return;
            case WRITE_FILES:
                writeFiles(request.optJSONArray("files"), owner, done);
                return;
            default:
                done.accept(Services.outcome("unsupported", "This clipboard operation is unavailable."));
        }
    }

    void dispose() {
        disposed = true;
        releaseStagedFiles();
    }

    private void readImage(Owner owner, Consumer<JSONObject> done) {
        if (disposed || owner == null || !owner.ownsWindow()) {
            done.accept(cancelledForOperation(READ_IMAGE));
            return;
        }
        if (textClipboard.manager == null) {
            done.accept(Services.outcome("unsupported", "The clipboard is unavailable."));
            return;
        }
        ClipData clip;
        try {
            clip = textClipboard.manager.getPrimaryClip();
        } catch (SecurityException e) {
            done.accept(Services.outcome("denied", "Clipboard access was denied."));
            return;
        } catch (RuntimeException e) {
            done.accept(readImageFailed());
            return;
        }
        if (disposed || !owner.ownsWindow()) {
            done.accept(cancelledForOperation(READ_IMAGE));
            return;
        }
        if (clip == null || clip.getItemCount() != 1) {
            done.accept(noImage());
            return;
        }
        ClipData.Item item = clip.getItemAt(0);
        Uri uri = item == null ? null : item.getUri();
        if (uri == null || item.getIntent() != null || !ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) {
            done.accept(noImage());
            return;
        }
        ContentResolver resolver = context.getContentResolver();
        if (resolver == null) {
            done.accept(readImageFailed());
            return;
        }
        ClipDescription description = clip.getDescription();
        try {
            workers.execute(() -> {
                if (disposed) return;
                JSONObject outcome = decodeClipboardImage(owner, resolver, description, uri);
                postOwned(owner, done, READ_IMAGE, outcome);
            });
        } catch (RuntimeException e) {
            done.accept(readImageFailed());
        }
    }

    private JSONObject decodeClipboardImage(Owner owner, ContentResolver resolver, ClipDescription description, Uri uri) {
        if (!owner.isCurrent()) return cancelledForOperation(READ_IMAGE);
        String mimeType;
        try {
            mimeType = resolveImageMimeType(description, resolver, uri);
        } catch (SecurityException e) {
            return Services.outcome("denied", "Clipboard access was denied.");
        } catch (RuntimeException e) {
            return readImageFailed();
        }
        if (mimeType == null) return noImage();
        if (disposed || !owner.isCurrent()) return cancelledForOperation(READ_IMAGE);
        byte[] raw;
        try {
            InputStream input = resolver.openInputStream(uri);
            if (input == null) return readImageFailed();
            raw = Bounded.read(input, MAX_SOURCE_IMAGE_BYTES, IMAGE_LIMIT_ERROR);
        } catch (SecurityException e) {
            return Services.outcome("denied", "Clipboard access was denied.");
        } catch (IOException e) {
            return IMAGE_LIMIT_ERROR.equals(e.getMessage()) ? invalidImage() : readImageFailed();
        } catch (RuntimeException e) {
            return readImageFailed();
        }
        if (raw.length == 0) return invalidImage();
        byte[] png;
        if (isPNGSignature(raw)) {
            if (raw.length > MAX_IMAGE_BYTES) return invalidImage();
            PngStatus status = validatePNG(raw);
            if (status == PngStatus.ANIMATED) return animatedImage();
            if (status != PngStatus.VALID || !decodesAsBoundedBitmap(raw)) return invalidImage();
            png = raw;
        } else if (isJPEGSignature(raw) || isWebPSignature(raw)) {
            if (isWebPSignature(raw) && isAnimatedWebP(raw)) return animatedImage();
            png = transcodeToBoundedPNG(raw);
            if (png == null) return invalidImage();
        } else if (isGIFSignature(raw)) {
            return noImage();
        } else {
            return "image/*".equals(mimeType) ? noImage() : invalidImage();
        }
        String encoded = Base64.encodeToString(png, Base64.NO_WRAP);
        return JSON.object(
            "status", "completed",
            "message", "Read a PNG image from the clipboard.",
            "clipboard", JSON.object("image", JSON.object("mediaType", PNG_MEDIA_TYPE, "data", encoded))
        );
    }

    private void writeImage(JSONObject image, Owner owner, Consumer<JSONObject> done) {
        if (disposed || owner == null || !owner.ownsWindow()) {
            done.accept(cancelledForOperation(WRITE_IMAGE));
            return;
        }
        if (textClipboard.manager == null) {
            done.accept(Services.outcome("unsupported", "The clipboard is unavailable."));
            return;
        }
        if (image == null || !PNG_MEDIA_TYPE.equals(image.optString("mediaType"))) {
            done.accept(invalidImage());
            return;
        }
        String encoded = image.optString("data");
        if (encoded.isEmpty() || encoded.length() > MAX_IMAGE_BASE64_LENGTH) {
            done.accept(invalidImage());
            return;
        }
        try {
            workers.execute(() -> {
                if (disposed) return;
                byte[] png;
                try {
                    png = Base64.decode(encoded, Base64.NO_WRAP);
                } catch (IllegalArgumentException e) {
                    postOwned(owner, done, WRITE_IMAGE, invalidImage());
                    return;
                }
                if (png == null || png.length == 0 || png.length > MAX_IMAGE_BYTES
                    || validatePNG(png) != PngStatus.VALID || !decodesAsBoundedBitmap(png)) {
                    postOwned(owner, done, WRITE_IMAGE, invalidImage());
                    return;
                }
                if (disposed) return;
                File staged = null;
                try {
                    staged = TransferProvider.create(context, CLIPBOARD_PNG_NAME);
                    try (FileOutputStream out = new FileOutputStream(staged)) {
                        out.write(png);
                    }
                    Uri uri = TransferProvider.uri(context, staged);
                    File candidate = staged;
                    staged = null;
                    main.execute(() -> {
                        if (disposed || !owner.ownsWindow()) {
                            TransferProvider.remove(candidate);
                            if (!disposed) done.accept(cancelledForOperation(WRITE_IMAGE));
                            return;
                        }
                        JSONObject outcome = textClipboard.access(() -> {
                            ContentResolver resolver = context.getContentResolver();
                            if (resolver == null) return writeImageFailed();
                            ClipData clip = ClipData.newUri(resolver, "Image", uri);
                            textClipboard.manager.setPrimaryClip(clip);
                            replaceStagedFiles(Collections.singletonList(candidate));
                            return Services.outcome("completed", "Copied the PNG image to the clipboard.");
                        });
                        if (!"completed".equals(outcome.optString("status"))) {
                            TransferProvider.remove(candidate);
                        }
                        done.accept(outcome);
                    });
                } catch (IOException | RuntimeException e) {
                    TransferProvider.remove(staged);
                    postOwned(owner, done, WRITE_IMAGE, writeImageFailed());
                }
            });
        } catch (RuntimeException e) {
            done.accept(writeImageFailed());
        }
    }

    private void readFiles(Owner owner, Consumer<JSONObject> done) {
        if (disposed || owner == null || !owner.ownsWindow()) {
            done.accept(cancelledForOperation(READ_FILES));
            return;
        }
        ContentResolver resolver = context.getContentResolver();
        if (textClipboard.manager == null || resolver == null) {
            done.accept(Services.outcome("unsupported", "Clipboard file transfer is unavailable."));
            return;
        }
        ClipData clip;
        try {
            clip = textClipboard.manager.getPrimaryClip();
        } catch (SecurityException e) {
            done.accept(Services.outcome("denied", "Clipboard access was denied."));
            return;
        } catch (RuntimeException e) {
            done.accept(readFilesFailed());
            return;
        }
        if (disposed || !owner.ownsWindow()) {
            done.accept(cancelledForOperation(READ_FILES));
            return;
        }
        if (clip == null || clip.getItemCount() == 0) {
            done.accept(noFiles());
            return;
        }
        int count = clip.getItemCount();
        int scanLimit = Math.min(count, MAX_CLIP_SCAN);
        List<Uri> uris = new ArrayList<>(Math.min(count, MAX_FILES));
        boolean sawUri = false;
        boolean invalidItem = false;
        for (int i = 0; i < scanLimit; i++) {
            ClipData.Item item = clip.getItemAt(i);
            Uri uri = item == null ? null : item.getUri();
            if (uri == null) {
                if (sawUri) {
                    invalidItem = true;
                    break;
                }
                continue;
            }
            sawUri = true;
            if (item.getIntent() != null || !ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) {
                invalidItem = true;
                break;
            }
            if (uris.size() == MAX_FILES) {
                invalidItem = true;
                break;
            }
            uris.add(uri);
        }
        if (!sawUri) {
            done.accept(noFiles());
            return;
        }
        if (invalidItem || count > scanLimit || uris.size() != count) {
            done.accept(invalidFiles());
            return;
        }
        ClipDescription description = clip.getDescription();
        List<Uri> batch = Collections.unmodifiableList(uris);
        try {
            workers.execute(() -> {
                if (disposed) return;
                JSONObject outcome = decodeClipboardFiles(owner, resolver, description, batch);
                postOwned(owner, done, READ_FILES, outcome);
            });
        } catch (RuntimeException e) {
            done.accept(readFilesFailed());
        }
    }

    private JSONObject decodeClipboardFiles(Owner owner, ContentResolver resolver, ClipDescription description, List<Uri> uris) {
        int remaining = MAX_FILES_BYTES;
        JSONArray documents = new JSONArray();
        for (int i = 0; i < uris.size(); i++) {
            if (disposed || !owner.isCurrent()) return cancelledForOperation(READ_FILES);
            if (remaining <= 0) return invalidFiles();
            Uri uri = uris.get(i);
            String resolvedType;
            try {
                resolvedType = resolver.getType(uri);
            } catch (SecurityException e) {
                return Services.outcome("denied", "Clipboard access was denied.");
            } catch (RuntimeException e) {
                return readFilesFailed();
            }
            if (disposed || !owner.isCurrent()) return cancelledForOperation(READ_FILES);
            String rawName = null;
            try (Cursor cursor = resolver.query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
                if (cursor != null && cursor.moveToFirst()) {
                    int nameColumn = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                    if (nameColumn >= 0 && !cursor.isNull(nameColumn)) {
                        rawName = cursor.getString(nameColumn);
                    }
                }
            } catch (SecurityException e) {
                return Services.outcome("denied", "Clipboard access was denied.");
            } catch (RuntimeException ignored) {
                rawName = null;
            }
            if (rawName == null || rawName.isEmpty()) {
                rawName = uri.getLastPathSegment();
            }
            String name = sanitizeFilename(rawName, i);
            String mediaType = resolveFileMimeType(resolvedType, description, uris.size());
            if (disposed || !owner.isCurrent()) return cancelledForOperation(READ_FILES);
            byte[] data;
            try {
                InputStream input = resolver.openInputStream(uri);
                if (input == null) return readFilesFailed();
                data = Bounded.read(input, remaining, FILE_LIMIT_ERROR);
            } catch (SecurityException e) {
                return Services.outcome("denied", "Clipboard access was denied.");
            } catch (IOException e) {
                return FILE_LIMIT_ERROR.equals(e.getMessage()) ? invalidFiles() : readFilesFailed();
            } catch (RuntimeException e) {
                return readFilesFailed();
            }
            if (data.length == 0) return invalidFiles();
            remaining -= data.length;
            documents.put(JSON.object(
                "name", name,
                "mediaType", mediaType,
                "data", Base64.encodeToString(data, Base64.NO_WRAP)
            ));
        }
        if (disposed || !owner.isCurrent()) return cancelledForOperation(READ_FILES);
        return JSON.object(
            "status", "completed",
            "message", "Read files from the clipboard.",
            "clipboard", JSON.object("files", documents)
        );
    }

    private void writeFiles(JSONArray files, Owner owner, Consumer<JSONObject> done) {
        if (disposed || owner == null || !owner.ownsWindow()) {
            done.accept(cancelledForOperation(WRITE_FILES));
            return;
        }
        if (textClipboard.manager == null || context.getContentResolver() == null || !TransferProvider.available(context)) {
            done.accept(Services.outcome("unsupported", "Clipboard file transfer is unavailable."));
            return;
        }
        if (files == null || files.length() < 1 || files.length() > MAX_FILES) {
            done.accept(invalidFiles());
            return;
        }
        List<FileSpec> specs = new ArrayList<>(files.length());
        for (int i = 0; i < files.length(); i++) {
            JSONObject doc = files.optJSONObject(i);
            if (doc == null) {
                done.accept(invalidFiles());
                return;
            }
            String name = doc.optString("name");
            String mediaType = doc.optString("mediaType");
            String encoded = doc.optString("data");
            if (!isValidClipboardFilename(name) || !isValidMediaType(mediaType) || !isStrictBase64(encoded, MAX_FILES_BASE64_LENGTH)) {
                done.accept(invalidFiles());
                return;
            }
            specs.add(new FileSpec(name, mediaType, encoded));
        }
        try {
            workers.execute(() -> {
                if (disposed) return;
                if (!owner.isCurrent()) {
                    postOwned(owner, done, WRITE_FILES, cancelledForOperation(WRITE_FILES));
                    return;
                }
                List<DecodedFile> decoded = new ArrayList<>(specs.size());
                int totalBytes = 0;
                for (FileSpec spec : specs) {
                    byte[] bytes;
                    try {
                        bytes = Base64.decode(spec.encoded, Base64.NO_WRAP);
                    } catch (IllegalArgumentException e) {
                        postOwned(owner, done, WRITE_FILES, invalidFiles());
                        return;
                    }
                    if (bytes == null || bytes.length == 0 || bytes.length > MAX_FILES_BYTES || totalBytes > MAX_FILES_BYTES - bytes.length) {
                        postOwned(owner, done, WRITE_FILES, invalidFiles());
                        return;
                    }
                    totalBytes += bytes.length;
                    decoded.add(new DecodedFile(spec.name, spec.mediaType, bytes));
                }
                List<File> staged = new ArrayList<>(decoded.size());
                List<Uri> uris = new ArrayList<>(decoded.size());
                try {
                    for (DecodedFile doc : decoded) {
                        if (disposed) {
                            removeStagedFiles(staged);
                            return;
                        }
                        if (!owner.isCurrent()) {
                            removeStagedFiles(staged);
                            postOwned(owner, done, WRITE_FILES, cancelledForOperation(WRITE_FILES));
                            return;
                        }
                        File file = TransferProvider.createClipboard(context, doc.name, normalizeMime(doc.mediaType));
                        staged.add(file);
                        try (FileOutputStream out = new FileOutputStream(file)) {
                            out.write(doc.bytes);
                        }
                        uris.add(TransferProvider.uri(context, file));
                    }
                    List<File> candidates = Collections.unmodifiableList(new ArrayList<>(staged));
                    List<Uri> clipUris = Collections.unmodifiableList(uris);
                    String[] mimeTypes = collectMimeTypes(decoded);
                    staged.clear();
                    main.execute(() -> {
                        if (disposed || !owner.ownsWindow()) {
                            removeStagedFiles(candidates);
                            if (!disposed) done.accept(cancelledForOperation(WRITE_FILES));
                            return;
                        }
                        JSONObject outcome = textClipboard.access(() -> {
                            ContentResolver resolver = context.getContentResolver();
                            if (resolver == null) return writeFilesFailed();
                            ClipData clip = new ClipData("Files", mimeTypes, new ClipData.Item(clipUris.get(0)));
                            for (int i = 1; i < clipUris.size(); i++) {
                                clip.addItem(new ClipData.Item(clipUris.get(i)));
                            }
                            textClipboard.manager.setPrimaryClip(clip);
                            replaceStagedFiles(candidates);
                            return Services.outcome("completed", "Copied files to the clipboard.");
                        });
                        if (!"completed".equals(outcome.optString("status"))) {
                            removeStagedFiles(candidates);
                        }
                        done.accept(outcome);
                    });
                } catch (IOException | RuntimeException e) {
                    removeStagedFiles(staged);
                    if (!disposed) postOwned(owner, done, WRITE_FILES, writeFilesFailed());
                }
            });
        } catch (RuntimeException e) {
            done.accept(writeFilesFailed());
        }
    }

    private void postOwned(Owner owner, Consumer<JSONObject> done, String operation, JSONObject outcome) {
        main.execute(() -> {
            if (disposed) return;
            done.accept(owner.ownsWindow() ? outcome : cancelledForOperation(operation));
        });
    }

    private void replaceStagedFiles(List<File> next) {
        List<File> previous;
        synchronized (this) {
            previous = stagedFiles;
            stagedFiles = next == null ? Collections.emptyList() : next;
        }
        cleanupStagedFiles(previous);
    }

    private void releaseStagedFiles() {
        List<File> previous;
        synchronized (this) {
            previous = stagedFiles;
            stagedFiles = Collections.emptyList();
        }
        cleanupStagedFiles(previous);
    }

    private void cleanupStagedFiles(List<File> files) {
        if (files == null) return;
        for (File file : files) {
            cleanupStagedFile(file);
        }
    }

    private static void removeStagedFiles(List<File> files) {
        if (files == null) return;
        for (File file : files) {
            TransferProvider.remove(file);
        }
    }

    private void cleanupStagedFile(File file) {
        if (file == null) return;
        try {
            context.revokeUriPermission(TransferProvider.uri(context, file), Intent.FLAG_GRANT_READ_URI_PERMISSION);
        } catch (RuntimeException ignored) {
        }
        TransferProvider.remove(file);
    }

    private static String[] collectMimeTypes(List<DecodedFile> files) {
        Set<String> unique = new LinkedHashSet<>();
        for (DecodedFile doc : files) {
            String normalized = normalizeMime(doc.mediaType);
            if (!normalized.isEmpty()) unique.add(normalized);
        }
        if (unique.isEmpty()) unique.add(DEFAULT_MEDIA_TYPE);
        return unique.toArray(new String[0]);
    }

    private static String resolveFileMimeType(String resolvedType, ClipDescription description, int uriCount) {
        String candidate = normalizeConcreteMime(resolvedType);
        if (candidate != null) return candidate;
        if (uriCount == 1 && description != null && description.getMimeTypeCount() == 1) {
            String fromDescription = normalizeConcreteMime(description.getMimeType(0));
            if (fromDescription != null) return fromDescription;
        }
        return DEFAULT_MEDIA_TYPE;
    }

    private static String normalizeConcreteMime(String value) {
        if (value == null || value.isEmpty() || !isPlainText(value, MAX_MEDIA_TYPE_BYTES)) return null;
        String base = normalizeMime(value);
        if (base.isEmpty() || base.contains("*") || "text/uri-list".equals(base)) return null;
        return isValidBaseMediaType(base) ? base : null;
    }

    private static boolean isValidClipboardFilename(String name) {
        if (ClipboardText.isBlankName(name)) return false;
        if (".".equals(name) || "..".equals(name)) return false;
        if (name.indexOf('/') >= 0 || name.indexOf('\\') >= 0 || name.indexOf(':') >= 0) return false;
        return isPlainText(name, MAX_FILENAME_BYTES);
    }

    private static boolean isValidMediaType(String value) {
        if (value == null || value.isEmpty() || !isPlainText(value, MAX_MEDIA_TYPE_BYTES)) return false;
        int semi = value.indexOf(';');
        String base = ClipboardText.trimUnicodeSpace(semi >= 0 ? value.substring(0, semi) : value);
        if (!isValidBaseMediaType(base)) return false;
        if (semi < 0) return true;
        int len = value.length();
        int i = semi;
        while (i < len) {
            if (value.charAt(i) != ';') return false;
            i++;
            i = ClipboardText.skipUnicodeSpace(value, i);
            if (i >= len) return false;
            int nameStart = i;
            while (i < len && isMimeTokenChar(value.charAt(i))) i++;
            if (i == nameStart) return false;
            i = ClipboardText.skipUnicodeSpace(value, i);
            if (i >= len || value.charAt(i) != '=') return false;
            i++;
            i = ClipboardText.skipUnicodeSpace(value, i);
            if (i >= len) return false;
            if (value.charAt(i) == '"') {
                i++;
                boolean closed = false;
                while (i < len) {
                    char c = value.charAt(i++);
                    if (c == '\\') {
                        if (i >= len) return false;
                        i++;
                    } else if (c == '"') {
                        closed = true;
                        break;
                    }
                }
                if (!closed) return false;
            } else {
                int valStart = i;
                while (i < len && isMimeTokenChar(value.charAt(i))) i++;
                if (i == valStart) return false;
            }
            i = ClipboardText.skipUnicodeSpace(value, i);
        }
        return true;
    }

    private static boolean isValidBaseMediaType(String base) {
        if (base == null || base.isEmpty()) return false;
        int slash = base.indexOf('/');
        if (slash <= 0 || slash >= base.length() - 1 || base.indexOf('/', slash + 1) >= 0) return false;
        return isMimeToken(base.substring(0, slash)) && isMimeToken(base.substring(slash + 1));
    }

    private static boolean isMimeTokenChar(char c) {
        return c > 0x20 && c < 0x7F && "()<>@,;:\\\"/[]?=".indexOf(c) < 0;
    }

    private static boolean isMimeToken(String token) {
        if (token.isEmpty()) return false;
        for (int i = 0; i < token.length(); i++) {
            if (!isMimeTokenChar(token.charAt(i))) return false;
        }
        return true;
    }

    private static boolean isPlainText(String value, int maxUtf8Bytes) {
        if (value == null) return false;
        int utf8Bytes = 0;
        for (int i = 0; i < value.length(); ) {
            char c = value.charAt(i);
            int cp;
            if (Character.isHighSurrogate(c)) {
                if (i + 1 >= value.length() || !Character.isLowSurrogate(value.charAt(i + 1))) return false;
                cp = Character.toCodePoint(c, value.charAt(i + 1));
                utf8Bytes += 4;
                i += 2;
            } else if (Character.isLowSurrogate(c)) {
                return false;
            } else {
                cp = c;
                utf8Bytes += c < 0x80 ? 1 : (c < 0x800 ? 2 : 3);
                i++;
            }
            if (Character.isISOControl(cp) || utf8Bytes > maxUtf8Bytes) return false;
        }
        return true;
    }

    private static boolean isStrictBase64(String encoded, int maxLength) {
        if (encoded == null || encoded.isEmpty() || encoded.length() > maxLength || (encoded.length() & 3) != 0) {
            return false;
        }
        int len = encoded.length();
        int pad = 0;
        if (encoded.charAt(len - 1) == '=') {
            pad++;
            if (encoded.charAt(len - 2) == '=') pad++;
        }
        int bodyEnd = len - pad;
        for (int i = 0; i < bodyEnd; i++) {
            char c = encoded.charAt(i);
            boolean ok = (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/';
            if (!ok) return false;
        }
        return true;
    }

    private static String sanitizeFilename(String raw, int index) {
        String fallback = "file-" + (index + 1);
        if (raw == null || raw.isEmpty()) return fallback;
        int slash = Math.max(raw.lastIndexOf('/'), raw.lastIndexOf('\\'));
        String base = slash >= 0 ? raw.substring(slash + 1) : raw;
        StringBuilder clean = new StringBuilder(base.length());
        for (int i = 0; i < base.length(); ) {
            char c = base.charAt(i);
            if (Character.isHighSurrogate(c)) {
                if (i + 1 < base.length() && Character.isLowSurrogate(base.charAt(i + 1))) {
                    int cp = Character.toCodePoint(c, base.charAt(i + 1));
                    if (!Character.isISOControl(cp)) {
                        clean.append(c).append(base.charAt(i + 1));
                    }
                    i += 2;
                } else {
                    i++;
                }
            } else if (Character.isLowSurrogate(c)) {
                i++;
            } else {
                if (!Character.isISOControl(c)) {
                    clean.append(c == ':' ? '_' : c);
                }
                i++;
            }
        }
        String trimmed = ClipboardText.trimUnicodeSpace(clean.toString());
        if (trimmed.isEmpty() || ".".equals(trimmed) || "..".equals(trimmed)) return fallback;
        String bounded = ClipboardText.trimUnicodeSpace(boundFilenameUtf8(trimmed, MAX_FILENAME_BYTES));
        if (!isValidClipboardFilename(bounded)) return fallback;
        return bounded;
    }

    private static String boundFilenameUtf8(String value, int maxBytes) {
        if (value.getBytes(StandardCharsets.UTF_8).length <= maxBytes) return value;
        String ext = "";
        int dot = value.lastIndexOf('.');
        if (dot > 0 && dot < value.length() - 1) {
            String candidate = value.substring(dot);
            int extBytes = candidate.getBytes(StandardCharsets.UTF_8).length;
            if (extBytes <= 16 && candidate.indexOf(' ') < 0 && extBytes < maxBytes) {
                ext = candidate;
            }
        }
        int stemLimit = maxBytes - ext.getBytes(StandardCharsets.UTF_8).length;
        String stem = truncateUtf8(ext.isEmpty() ? value : value.substring(0, dot), stemLimit);
        return stem + ext;
    }

    private static String truncateUtf8(String value, int maxBytes) {
        StringBuilder out = new StringBuilder();
        int used = 0;
        for (int i = 0; i < value.length(); ) {
            char c = value.charAt(i);
            int step = Character.isHighSurrogate(c) && i + 1 < value.length() && Character.isLowSurrogate(value.charAt(i + 1)) ? 2 : 1;
            int bytes = step == 2 ? 4 : (c < 0x80 ? 1 : (c < 0x800 ? 2 : 3));
            if (used + bytes > maxBytes) break;
            out.append(value, i, i + step);
            used += bytes;
            i += step;
        }
        return out.toString();
    }

    private static String resolveImageMimeType(ClipDescription description, ContentResolver resolver, Uri uri) {
        String resolverType = normalizeMime(resolver.getType(uri));
        if (isSupportedImageMime(resolverType)) return resolverType;
        if (!resolverType.isEmpty() && !"application/octet-stream".equals(resolverType) && !"*/*".equals(resolverType)) {
            return null;
        }
        if (description == null) return null;
        if (description.hasMimeType(PNG_MEDIA_TYPE)) return PNG_MEDIA_TYPE;
        if (description.hasMimeType("image/jpeg")) return "image/jpeg";
        if (description.hasMimeType("image/webp")) return "image/webp";
        if (description.hasMimeType("image/*")
            && !description.hasMimeType("image/gif")
            && !description.hasMimeType("image/svg+xml")) {
            return "image/*";
        }
        return null;
    }

    private static String normalizeMime(String value) {
        if (value == null) return "";
        int semi = value.indexOf(';');
        String base = semi >= 0 ? value.substring(0, semi) : value;
        return ClipboardText.trimUnicodeSpace(base).toLowerCase(Locale.ROOT);
    }

    private static boolean isSupportedImageMime(String type) {
        return PNG_MEDIA_TYPE.equals(type) || "image/jpeg".equals(type) || "image/jpg".equals(type) || "image/webp".equals(type);
    }

    private static boolean isPNGSignature(byte[] bytes) {
        if (bytes.length < PNG_SIGNATURE.length) return false;
        for (int i = 0; i < PNG_SIGNATURE.length; i++) {
            if (bytes[i] != PNG_SIGNATURE[i]) return false;
        }
        return true;
    }

    private static boolean isJPEGSignature(byte[] bytes) {
        return bytes.length >= 3
            && (bytes[0] & 0xFF) == 0xFF
            && (bytes[1] & 0xFF) == 0xD8
            && (bytes[2] & 0xFF) == 0xFF;
    }

    private static boolean isWebPSignature(byte[] bytes) {
        return bytes.length >= 12
            && bytes[0] == 'R' && bytes[1] == 'I' && bytes[2] == 'F' && bytes[3] == 'F'
            && bytes[8] == 'W' && bytes[9] == 'E' && bytes[10] == 'B' && bytes[11] == 'P';
    }

    private static boolean isGIFSignature(byte[] bytes) {
        return bytes.length >= 6
            && bytes[0] == 'G' && bytes[1] == 'I' && bytes[2] == 'F' && bytes[3] == '8'
            && (bytes[4] == '7' || bytes[4] == '9') && bytes[5] == 'a';
    }

    private static boolean isAnimatedWebP(byte[] bytes) {
        int offset = 12;
        while (offset <= bytes.length - 8) {
            int fourcc = int32BE(bytes, offset);
            long size = int32LE(bytes, offset + 4) & 0xFFFFFFFFL;
            if (size > bytes.length - offset - 8) return false;
            if (fourcc == FOURCC_VP8X && size >= 1 && (bytes[offset + 8] & 0x02) != 0) return true;
            if (fourcc == FOURCC_ANIM || fourcc == FOURCC_ANMF) return true;
            long padded = size + (size & 1L);
            if (padded > bytes.length - offset - 8) break;
            offset += 8 + (int) padded;
        }
        return false;
    }

    private static PngStatus validatePNG(byte[] bytes) {
        if (bytes == null || bytes.length < 33 || bytes.length > MAX_IMAGE_BYTES || !isPNGSignature(bytes)) {
            return PngStatus.INVALID;
        }
        boolean seenIHDR = false;
        boolean seenIDAT = false;
        int offset = 8;
        CRC32 crc = new CRC32();
        while (offset <= bytes.length - 12) {
            int length = int32BE(bytes, offset);
            if (length < 0 || length > bytes.length - offset - 12) return PngStatus.INVALID;
            for (int i = 0; i < 4; i++) {
                byte c = bytes[offset + 4 + i];
                if (!((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z'))) return PngStatus.INVALID;
            }
            crc.reset();
            crc.update(bytes, offset + 4, 4 + length);
            if ((int) crc.getValue() != int32BE(bytes, offset + 8 + length)) return PngStatus.INVALID;
            int type = int32BE(bytes, offset + 4);
            if (offset == 8) {
                if (type != CHUNK_IHDR || length != 13) return PngStatus.INVALID;
                int width = int32BE(bytes, offset + 8);
                int height = int32BE(bytes, offset + 12);
                if (width < 1 || height < 1 || width > MAX_IMAGE_DIMENSION || height > MAX_IMAGE_DIMENSION) {
                    return PngStatus.INVALID;
                }
                int bitDepth = bytes[offset + 16] & 0xFF;
                int colorType = bytes[offset + 17] & 0xFF;
                int compression = bytes[offset + 18] & 0xFF;
                int filter = bytes[offset + 19] & 0xFF;
                int interlace = bytes[offset + 20] & 0xFF;
                if (!validPNGHeader(bitDepth, colorType, compression, filter, interlace)) return PngStatus.INVALID;
                seenIHDR = true;
            } else if (type == CHUNK_IHDR) {
                return PngStatus.INVALID;
            } else if (type == CHUNK_ACTL) {
                return PngStatus.ANIMATED;
            } else if (type == CHUNK_IDAT) {
                seenIDAT = true;
            } else if (type == CHUNK_IEND) {
                if (length != 0 || offset + 12 != bytes.length || !seenIHDR || !seenIDAT) return PngStatus.INVALID;
                return PngStatus.VALID;
            }
            offset += 12 + length;
        }
        return PngStatus.INVALID;
    }

    private static boolean validPNGHeader(int bitDepth, int colorType, int compression, int filter, int interlace) {
        if (compression != 0 || filter != 0 || (interlace != 0 && interlace != 1)) return false;
        switch (colorType) {
            case 0: return bitDepth == 1 || bitDepth == 2 || bitDepth == 4 || bitDepth == 8 || bitDepth == 16;
            case 2:
            case 4:
            case 6: return bitDepth == 8 || bitDepth == 16;
            case 3: return bitDepth == 1 || bitDepth == 2 || bitDepth == 4 || bitDepth == 8;
            default: return false;
        }
    }

    private static boolean decodesAsBoundedBitmap(byte[] bytes) {
        Bitmap bitmap = decodeBoundedBitmap(bytes);
        if (bitmap == null) return false;
        bitmap.recycle();
        return true;
    }

    private static Bitmap decodeBoundedBitmap(byte[] bytes) {
        try {
            BitmapFactory.Options bounds = new BitmapFactory.Options();
            bounds.inJustDecodeBounds = true;
            BitmapFactory.decodeByteArray(bytes, 0, bytes.length, bounds);
            if (bounds.outWidth < 1 || bounds.outHeight < 1
                || bounds.outWidth > MAX_IMAGE_DIMENSION || bounds.outHeight > MAX_IMAGE_DIMENSION) {
                return null;
            }
            Bitmap bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.length);
            if (bitmap == null) return null;
            if (bitmap.getWidth() < 1 || bitmap.getHeight() < 1
                || bitmap.getWidth() > MAX_IMAGE_DIMENSION || bitmap.getHeight() > MAX_IMAGE_DIMENSION) {
                bitmap.recycle();
                return null;
            }
            return bitmap;
        } catch (OutOfMemoryError | RuntimeException e) {
            return null;
        }
    }

    private static byte[] transcodeToBoundedPNG(byte[] raw) {
        Bitmap bitmap = decodeBoundedBitmap(raw);
        if (bitmap == null) return null;
        try {
            BoundedByteOutput out = new BoundedByteOutput(MAX_IMAGE_BYTES);
            if (!bitmap.compress(Bitmap.CompressFormat.PNG, 100, out) || out.overflow || out.size() == 0) {
                return null;
            }
            byte[] png = out.toByteArray();
            return validatePNG(png) == PngStatus.VALID ? png : null;
        } catch (OutOfMemoryError | RuntimeException e) {
            return null;
        } finally {
            bitmap.recycle();
        }
    }

    private static int int32BE(byte[] bytes, int offset) {
        return ((bytes[offset] & 0xFF) << 24)
            | ((bytes[offset + 1] & 0xFF) << 16)
            | ((bytes[offset + 2] & 0xFF) << 8)
            | (bytes[offset + 3] & 0xFF);
    }

    private static int int32LE(byte[] bytes, int offset) {
        return (bytes[offset] & 0xFF)
            | ((bytes[offset + 1] & 0xFF) << 8)
            | ((bytes[offset + 2] & 0xFF) << 16)
            | ((bytes[offset + 3] & 0xFF) << 24);
    }

    private static final class BoundedByteOutput extends OutputStream {
        private final ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        private final int limit;
        boolean overflow;

        BoundedByteOutput(int limit) { this.limit = limit; }

        @Override public void write(int b) throws IOException {
            if (buffer.size() + 1 > limit) { overflow = true; throw new IOException(IMAGE_LIMIT_ERROR); }
            buffer.write(b);
        }

        @Override public void write(byte[] b, int off, int len) throws IOException {
            if (len < 0 || off < 0 || off > b.length - len) throw new IndexOutOfBoundsException();
            if (buffer.size() + len > limit) { overflow = true; throw new IOException(IMAGE_LIMIT_ERROR); }
            buffer.write(b, off, len);
        }

        int size() { return buffer.size(); }
        byte[] toByteArray() { return buffer.toByteArray(); }
    }

    static JSONObject cancelled(JSONObject service) {
        return cancelledForOperation(clipboardOperation(service));
    }

    private static JSONObject cancelledForOperation(String operation) {
        if (WRITE_IMAGE.equals(operation)) return Services.outcome("cancelled", "Clipboard image write cancelled.");
        if (READ_IMAGE.equals(operation)) return Services.outcome("cancelled", "Clipboard image read cancelled.");
        if (WRITE_FILES.equals(operation)) return Services.outcome("cancelled", "Clipboard file write cancelled.");
        if (READ_FILES.equals(operation)) return Services.outcome("cancelled", "Clipboard file read cancelled.");
        return ClipboardText.cancelled();
    }

    private static JSONObject noImage() {
        return Services.outcome("unsupported", "The clipboard contains no supported image.");
    }

    private static JSONObject animatedImage() {
        return Services.outcome("unsupported", "Animated clipboard images are not supported.");
    }

    private static JSONObject invalidImage() {
        return Services.outcome("failed", "The clipboard image is invalid or exceeds the PNG limits.");
    }

    private static JSONObject readImageFailed() {
        return Services.outcome("failed", "Could not read the clipboard image.");
    }

    private static JSONObject writeImageFailed() {
        return Services.outcome("failed", "Could not copy the image to the clipboard.");
    }

    private static JSONObject noFiles() {
        return Services.outcome("unsupported", "The clipboard contains no files.");
    }

    private static JSONObject invalidFiles() {
        return Services.outcome("failed", "The clipboard files are invalid or exceed the transfer limits.");
    }

    private static JSONObject readFilesFailed() {
        return Services.outcome("failed", "Could not read the clipboard files.");
    }

    private static JSONObject writeFilesFailed() {
        return Services.outcome("failed", "Could not copy the files to the clipboard.");
    }
}
