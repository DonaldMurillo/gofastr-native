package dev.gofastr.nativeui;

import android.content.ContentResolver;
import android.content.ContentValues;
import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.provider.MediaStore;
import android.util.Base64;
import android.util.Log;
import java.io.IOException;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Future;
import java.util.concurrent.RejectedExecutionException;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Consumer;
import org.json.JSONObject;

/** Scoped MediaStore photo-library save on Android 10+ (API 29+) without broad storage permission. */
final class PhotoLibrary {
    static final String CAPABILITY = "photos/v1";
    static final String LIBRARY = "library";
    static final String SAVE = "save";
    static final String PICK_MEDIA = "pick-media";
    static final int MAX_BYTES = 1 << 20;
    static final int MAX_DIMENSION = 2048;
    private static final int MAX_ENCODED_CHARS = ((MAX_BYTES + 2) / 3) * 4 + 1024;
    private static final int WRITE_CHUNK = 16384;

    private final Context context;
    private final ExecutorService workers;
    private final AtomicBoolean disposed = new AtomicBoolean(false);
    private final Object lock = new Object();
    private AtomicBoolean activeCancel;
    private Future<?> activeTask;

    PhotoLibrary(Context context, ExecutorService workers) {
        this.context = context;
        this.workers = workers;
    }

    static boolean saveAvailable() {
        return Build.VERSION.SDK_INT >= 29;
    }

    static List<String> mergeOperations(List<String> existing, boolean includeLibrary, boolean includeSave) {
        return mergeOperations(existing, includeLibrary, includeSave, false);
    }

    static List<String> mergeOperations(List<String> existing, boolean includeLibrary, boolean includeSave,
            boolean includePickMedia) {
        List<String> merged = existing == null ? new ArrayList<>() : new ArrayList<>(existing);
        if (includeLibrary && !merged.contains(LIBRARY)) merged.add(LIBRARY);
        if (includeSave && !merged.contains(SAVE)) merged.add(SAVE);
        if (includePickMedia && !merged.contains(PICK_MEDIA)) merged.add(PICK_MEDIA);
        return merged;
    }

    void save(JSONObject request, boolean admitted, Consumer<JSONObject> callback) {
        if (!saveAvailable()) {
            callback.accept(Services.outcome("unsupported", "Saving to the photo library requires Android 10 or later."));
            return;
        }
        if (!admitted) {
            callback.accept(Services.outcome("cancelled", "Photo save cancelled."));
            return;
        }
        // Activity teardown owns disposal; omit late settlement once disposed.
        if (disposed.get()) return;
        if (request == null) {
            callback.accept(Services.outcome("failed", "The photo save request is invalid."));
            return;
        }
        String name = request.optString("name", "");
        String mediaType = request.optString("mediaType", "");
        String encoded = request.optString("data", "");
        if (!validNameAndType(name, mediaType) || encoded.isEmpty() || encoded.length() > MAX_ENCODED_CHARS) {
            callback.accept(Services.outcome("failed", "The photo save request is invalid."));
            return;
        }
        AtomicBoolean cancelled = new AtomicBoolean(false);
        Future<?>[] holder = new Future<?>[1];
        Runnable job = () -> {
            JSONObject outcome;
            try {
                outcome = writePhoto(name, mediaType, encoded, cancelled);
            } finally {
                synchronized (lock) {
                    if (activeCancel == cancelled) {
                        activeCancel = null;
                        activeTask = null;
                    }
                }
            }
            if (!disposed.get()) callback.accept(outcome);
        };
        synchronized (lock) {
            if (disposed.get()) return;
            if (activeCancel != null) {
                callback.accept(Services.outcome("failed", "A photo save is already running."));
                return;
            }
            activeCancel = cancelled;
            try {
                holder[0] = workers.submit(job);
                activeTask = holder[0];
            } catch (RejectedExecutionException e) {
                activeCancel = null;
                activeTask = null;
                callback.accept(Services.outcome("failed", "The photo could not be saved to the photo library."));
            }
        }
    }

    private JSONObject writePhoto(String name, String mediaType, String encoded, AtomicBoolean cancelled) {
        if (isStopped(cancelled)) return Services.outcome("cancelled", "Photo save cancelled.");
        byte[] bytes;
        try {
            bytes = Base64.decode(encoded, Base64.DEFAULT);
        } catch (IllegalArgumentException e) {
            return Services.outcome("failed", "The photo image data is invalid.");
        }
        if (bytes == null || bytes.length < 1 || bytes.length > MAX_BYTES || !matchesHeader(bytes, mediaType)) {
            return Services.outcome("failed", "The photo image is invalid or exceeds the size limit.");
        }
        BitmapFactory.Options bounds = new BitmapFactory.Options();
        bounds.inJustDecodeBounds = true;
        BitmapFactory.decodeByteArray(bytes, 0, bytes.length, bounds);
        if (bounds.outWidth < 1 || bounds.outHeight < 1
                || bounds.outWidth > MAX_DIMENSION || bounds.outHeight > MAX_DIMENSION) {
            return Services.outcome("failed", "The photo image is invalid or exceeds the size limit.");
        }
        if (bounds.outMimeType != null && !mediaType.equals(bounds.outMimeType)) {
            return Services.outcome("failed", "The photo content does not match its declared media type.");
        }
        Bitmap decoded = BitmapFactory.decodeByteArray(bytes, 0, bytes.length);
        if (decoded == null) {
            return Services.outcome("failed", "The photo content could not be decoded.");
        }
        int width = decoded.getWidth();
        int height = decoded.getHeight();
        decoded.recycle();
        if (width < 1 || height < 1 || width > MAX_DIMENSION || height > MAX_DIMENSION) {
            return Services.outcome("failed", "The photo dimensions exceed the size limit.");
        }
        if (isStopped(cancelled)) return Services.outcome("cancelled", "Photo save cancelled.");

        ContentResolver resolver = context.getContentResolver();
        if (resolver == null) {
            return Services.outcome("failed", "The photo library is unavailable.");
        }
        ContentValues values = new ContentValues();
        values.put(MediaStore.Images.Media.DISPLAY_NAME, name);
        values.put(MediaStore.Images.Media.MIME_TYPE, mediaType);
        values.put(MediaStore.Images.Media.RELATIVE_PATH, Environment.DIRECTORY_PICTURES);
        values.put(MediaStore.Images.Media.IS_PENDING, 1);

        Uri uri = null;
        boolean committed = false;
        try {
            if (isStopped(cancelled)) return Services.outcome("cancelled", "Photo save cancelled.");
            uri = resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values);
            if (uri == null) {
                return Services.outcome("failed", "The photo library could not create an entry.");
            }
            if (isStopped(cancelled)) return Services.outcome("cancelled", "Photo save cancelled.");
            try (OutputStream output = resolver.openOutputStream(uri)) {
                if (output == null) {
                    throw new IOException("No photo library output stream");
                }
                int offset = 0;
                while (offset < bytes.length) {
                    if (isStopped(cancelled)) return Services.outcome("cancelled", "Photo save cancelled.");
                    int chunk = Math.min(WRITE_CHUNK, bytes.length - offset);
                    output.write(bytes, offset, chunk);
                    offset += chunk;
                }
                output.flush();
            }
            if (isStopped(cancelled)) return Services.outcome("cancelled", "Photo save cancelled.");
            ContentValues publish = new ContentValues();
            publish.put(MediaStore.Images.Media.IS_PENDING, 0);
            int updated = resolver.update(uri, publish, null, null);
            if (updated < 1) {
                throw new IOException("Could not publish the photo library entry");
            }
            committed = true;
            return JSON.object("status", "completed", "savePhoto", JSON.object("saved", true));
        } catch (SecurityException e) {
            Log.e("gofastr-native", "photo library save denied");
            return Services.outcome("denied", "Photo library access was denied.");
        } catch (Exception e) {
            Log.e("gofastr-native", "photo library save failed");
            return Services.outcome("failed", "The photo could not be saved to the photo library.");
        } finally {
            if (uri != null && !committed) {
                try {
                    resolver.delete(uri, null, null);
                } catch (Exception ignored) {
                }
            }
        }
    }

    private boolean isStopped(AtomicBoolean cancelled) {
        return cancelled.get() || disposed.get() || Thread.currentThread().isInterrupted();
    }

    static boolean validNameAndType(String name, String mediaType) {
        if (name == null || name.isEmpty() || !name.equals(name.trim())) return false;
        if (name.getBytes(StandardCharsets.UTF_8).length > 200) return false;
        if (name.equals(".") || name.equals("..") || name.contains("..")
                || name.contains("/") || name.contains("\\") || name.contains(":") || name.indexOf('\0') >= 0) {
            return false;
        }
        if (name.codePoints().anyMatch(Character::isISOControl)) return false;
        String lower = name.toLowerCase(Locale.ROOT);
        int dot = lower.lastIndexOf('.');
        if (dot <= 0 || name.startsWith(".")) return false;
        String ext = lower.substring(dot);
        if ("image/jpeg".equals(mediaType)) return ".jpg".equals(ext) || ".jpeg".equals(ext);
        if ("image/png".equals(mediaType)) return ".png".equals(ext);
        return false;
    }

    static boolean matchesHeader(byte[] bytes, String mediaType) {
        if ("image/jpeg".equals(mediaType)) {
            return bytes.length >= 3
                    && (bytes[0] & 0xFF) == 0xFF
                    && (bytes[1] & 0xFF) == 0xD8
                    && (bytes[2] & 0xFF) == 0xFF;
        }
        if ("image/png".equals(mediaType)) {
            return bytes.length >= 8
                    && (bytes[0] & 0xFF) == 0x89
                    && bytes[1] == 'P'
                    && bytes[2] == 'N'
                    && bytes[3] == 'G'
                    && bytes[4] == 0x0D
                    && bytes[5] == 0x0A
                    && bytes[6] == 0x1A
                    && bytes[7] == 0x0A;
        }
        return false;
    }

    void dispose() {
        disposed.set(true);
        AtomicBoolean cancel;
        Future<?> task;
        synchronized (lock) {
            cancel = activeCancel;
            task = activeTask;
            activeCancel = null;
            activeTask = null;
        }
        if (cancel != null) cancel.set(true);
        if (task != null) task.cancel(true);
    }
}
