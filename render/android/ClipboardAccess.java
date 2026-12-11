package dev.gofastr.nativeui;

import android.content.ClipData;
import android.content.ClipDescription;
import android.content.ClipboardManager;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.os.Build;
import android.util.Base64;
import org.json.JSONObject;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.CharBuffer;
import java.nio.charset.CharacterCodingException;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.concurrent.Executor;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.function.Supplier;
import java.util.zip.CRC32;

/** Explicit clipboard operations. Discovery only checks for the system service. */
final class ClipboardAccess {
    private static final int MAX_TEXT_BYTES = 64 << 10; // sharing.MaxTextBytes
    private static final int MAX_IMAGE_BYTES = 1 << 20; // sharing.MaxImageBytes
    private static final int MAX_IMAGE_DIMENSION = 2048; // sharing.MaxImageDimension
    private static final int MAX_SOURCE_IMAGE_BYTES = 4 << 20;
    private static final int MAX_IMAGE_BASE64_LENGTH = ((MAX_IMAGE_BYTES + 2) / 3) * 4;
    private static final String READ = "read", WRITE = "write", READ_IMAGE = "read-image", WRITE_IMAGE = "write-image";
    private static final String PNG_MEDIA_TYPE = "image/png";
    private static final String CLIPBOARD_PNG_NAME = "clipboard.png";
    private static final String IMAGE_LIMIT_ERROR = "Clipboard image exceeds the transfer limit";
    private static final byte[] PNG_SIGNATURE = new byte[]{(byte) 0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'};
    private static final int CHUNK_IHDR = ('I' << 24) | ('H' << 16) | ('D' << 8) | 'R';
    private static final int CHUNK_IDAT = ('I' << 24) | ('D' << 16) | ('A' << 8) | 'T';
    private static final int CHUNK_IEND = ('I' << 24) | ('E' << 16) | ('N' << 8) | 'D';
    private static final int CHUNK_ACTL = ('a' << 24) | ('c' << 16) | ('T' << 8) | 'L';
    private static final int FOURCC_VP8X = ('V' << 24) | ('P' << 16) | ('8' << 8) | 'X';
    private static final int FOURCC_ANIM = ('A' << 24) | ('N' << 16) | ('I' << 8) | 'M';
    private static final int FOURCC_ANMF = ('A' << 24) | ('N' << 16) | ('M' << 8) | 'F';

    private final Context context;
    private final ClipboardManager manager;
    private final Executor workers;
    private final Executor main;
    private File stagedImage;
    private volatile boolean disposed;

    private enum PngStatus { VALID, INVALID, ANIMATED }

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
        this.manager = context.getSystemService(ClipboardManager.class);
        this.workers = workers;
        this.main = main;
    }

    List<String> operations() {
        return manager == null ? Collections.emptyList() : Arrays.asList(READ, WRITE, READ_IMAGE, WRITE_IMAGE);
    }

    static boolean isRead(JSONObject service) {
        String operation = clipboardOperation(service);
        return READ.equals(operation) || READ_IMAGE.equals(operation);
    }

    static boolean requiresOwner(JSONObject service) {
        String operation = clipboardOperation(service);
        return READ.equals(operation) || READ_IMAGE.equals(operation) || WRITE_IMAGE.equals(operation);
    }

    private static String clipboardOperation(JSONObject service) {
        JSONObject clipboard = service == null ? null : service.optJSONObject("clipboard");
        return clipboard == null ? "" : clipboard.optString("operation");
    }

    void perform(JSONObject request, Owner owner, Consumer<JSONObject> done) {
        switch (request.optString("operation")) {
            case READ:
                if (disposed || owner == null || !owner.ownsWindow()) { done.accept(cancelled()); return; }
                JSONObject result = access(this::readText);
                done.accept(owner.ownsWindow() ? result : cancelled());
                return;
            case "":
            case WRITE:
                done.accept(access(() -> writeText(request.optString("text"))));
                return;
            case READ_IMAGE:
                readImage(owner, done);
                return;
            case WRITE_IMAGE:
                writeImage(request.optJSONObject("image"), owner, done);
                return;
            default:
                done.accept(Services.outcome("unsupported", "This clipboard operation is unavailable."));
        }
    }

    void dispose() {
        disposed = true;
        releaseStagedImage();
    }

    private JSONObject access(Supplier<JSONObject> operation) {
        if (manager == null) return Services.outcome("unsupported", "The clipboard is unavailable.");
        try {
            return operation.get();
        } catch (SecurityException e) {
            return Services.outcome("denied", "Clipboard access was denied.");
        } catch (RuntimeException e) {
            // Clipboard data may appear in an exception. Report only a fixed message.
            return Services.outcome("failed", "The clipboard operation failed.");
        }
    }

    private JSONObject readText() {
        ClipData clip = manager.getPrimaryClip();
        if (clip == null || clip.getItemCount() != 1 || !clip.getDescription().hasMimeType(ClipDescription.MIMETYPE_TEXT_PLAIN)) {
            return noText();
        }
        ClipData.Item item = clip.getItemAt(0);
        if (item.getUri() != null || item.getIntent() != null) return noText();
        CharSequence value = item.getText();
        if (value == null) return noText();
        // Bound the UTF-16 input before copying it or allocating the UTF-8 buffer.
        if (value.length() > MAX_TEXT_BYTES) return oversized();
        String text = value.toString();
        if (text.indexOf('\0') >= 0) return invalidText();
        try {
            if (StandardCharsets.UTF_8.newEncoder().encode(CharBuffer.wrap(text)).remaining() > MAX_TEXT_BYTES) {
                return oversized();
            }
        } catch (CharacterCodingException e) {
            return invalidText();
        }
        return JSON.object("status", "completed", "clipboard", JSON.object("text", text));
    }

    private JSONObject writeText(String text) {
        if (text.isEmpty() && Build.VERSION.SDK_INT >= 28) manager.clearPrimaryClip();
        else manager.setPrimaryClip(ClipData.newPlainText("", text));
        releaseStagedImage();
        return Services.outcome("completed", text.isEmpty() ? "Clipboard cleared." : "Copied to clipboard.");
    }

    private void readImage(Owner owner, Consumer<JSONObject> done) {
        if (disposed || owner == null || !owner.ownsWindow()) {
            done.accept(cancelledForOperation(READ_IMAGE));
            return;
        }
        if (manager == null) {
            done.accept(Services.outcome("unsupported", "The clipboard is unavailable."));
            return;
        }
        ClipData clip;
        try {
            clip = manager.getPrimaryClip();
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
        if (manager == null) {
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
                        JSONObject outcome = access(() -> {
                            ContentResolver resolver = context.getContentResolver();
                            if (resolver == null) return writeImageFailed();
                            ClipData clip = ClipData.newUri(resolver, "Image", uri);
                            manager.setPrimaryClip(clip);
                            replaceStagedImage(candidate);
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

    private void postOwned(Owner owner, Consumer<JSONObject> done, String operation, JSONObject outcome) {
        main.execute(() -> {
            if (disposed) return;
            done.accept(owner.ownsWindow() ? outcome : cancelledForOperation(operation));
        });
    }

    private void replaceStagedImage(File next) {
        File previous = stagedImage;
        stagedImage = next;
        cleanupStagedFile(previous);
    }

    private void releaseStagedImage() {
        File previous = stagedImage;
        stagedImage = null;
        cleanupStagedFile(previous);
    }

    private void cleanupStagedFile(File file) {
        if (file == null) return;
        try {
            context.revokeUriPermission(TransferProvider.uri(context, file), Intent.FLAG_GRANT_READ_URI_PERMISSION);
        } catch (RuntimeException ignored) {
        }
        TransferProvider.remove(file);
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
        return base.trim().toLowerCase(Locale.ROOT);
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

    static JSONObject cancelled() {
        return Services.outcome("cancelled", "Clipboard read cancelled.");
    }

    static JSONObject cancelled(JSONObject service) {
        return cancelledForOperation(clipboardOperation(service));
    }

    private static JSONObject cancelledForOperation(String operation) {
        if (WRITE_IMAGE.equals(operation)) return Services.outcome("cancelled", "Clipboard image write cancelled.");
        if (READ_IMAGE.equals(operation)) return Services.outcome("cancelled", "Clipboard image read cancelled.");
        return cancelled();
    }

    private static JSONObject noText() {
        return Services.outcome("failed", "The clipboard does not contain one plain-text item.");
    }

    private static JSONObject invalidText() {
        return Services.outcome("failed", "The clipboard contains invalid text.");
    }

    private static JSONObject oversized() {
        return Services.outcome("failed", "Clipboard text exceeds 64 KiB.");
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
}
