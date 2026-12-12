package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.res.AssetFileDescriptor;
import android.database.Cursor;
import android.net.Uri;
import android.os.CancellationSignal;
import android.os.OperationCanceledException;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;
import android.webkit.MimeTypeMap;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.Closeable;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import java.util.function.Function;
import java.util.regex.Pattern;

/** Multi-file and folder SAF import backed by bounded Go stream transfers. */
final class MultiImport {
    static final String CAPABILITY = "files/v1";
    static final String STREAM_OPERATION = "stream";
    static final String OPERATION = "multi-import";
    static final String PROGRESS_TITLE = "Importing files\u2026";
    static final int MAX_FILES = 32;

    private static final int MAX_EXTENSIONS = 16;
    static final int MAX_NAME_BYTES = 200;
    private static final int MAX_MEDIA_TYPE_LEN = 128;
    private static final Pattern MEDIA_TYPE_PATTERN = Pattern.compile(
            "[A-Za-z0-9!#$&^_.+-]+/[A-Za-z0-9!#$&^_.+-]+(?:;[^\\r\\n\\x00-\\x1f]*)?");
    private static final Map<String, String> FALLBACK_MIME_TYPES;

    static {
        Map<String, String> defaults = new HashMap<>();
        defaults.put("txt", "text/plain");
        defaults.put("md", "text/markdown");
        defaults.put("markdown", "text/markdown");
        defaults.put("pdf", "application/pdf");
        defaults.put("json", "application/json");
        defaults.put("csv", "text/csv");
        defaults.put("xml", "application/xml");
        defaults.put("html", "text/html");
        defaults.put("htm", "text/html");
        defaults.put("png", "image/png");
        defaults.put("jpg", "image/jpeg");
        defaults.put("jpeg", "image/jpeg");
        defaults.put("gif", "image/gif");
        defaults.put("webp", "image/webp");
        defaults.put("svg", "image/svg+xml");
        defaults.put("zip", "application/zip");
        defaults.put("mp3", "audio/mpeg");
        defaults.put("m4a", "audio/mp4");
        defaults.put("wav", "audio/wav");
        defaults.put("mp4", "video/mp4");
        FALLBACK_MIME_TYPES = Collections.unmodifiableMap(defaults);
    }

    interface Host {
        void launchPicker(Intent intent) throws Exception;
        boolean canCopyFor(Object owner);
        Runnable showProgress(String title, Runnable onCancel);
        ContentResolver contentResolver();
        String cacheDirectory();
        void runOnWorker(Runnable task);
        void runOnMain(Runnable task);
    }

    static final class Request {
        final String title;
        final List<String> extensions;
        final int maxFiles;
        final long maxBytes;
        final long maxTotalBytes;
        final boolean folder;
        final boolean recursive;

        Request(String title, List<String> extensions, int maxFiles, long maxBytes, long maxTotalBytes,
                boolean folder, boolean recursive) {
            this.folder = folder;
            this.recursive = recursive;
            this.title = title;
            this.extensions = extensions;
            this.maxFiles = maxFiles;
            this.maxBytes = maxBytes;
            this.maxTotalBytes = maxTotalBytes;
        }

        static Request parse(JSONObject raw) {
            return parse(raw, false);
        }

        static Request parse(JSONObject raw, boolean folder) {
            if (raw == null) return null;
            String title = raw.optString("title");
            if (title == null || title.isEmpty() || title.getBytes(StandardCharsets.UTF_8).length > MAX_NAME_BYTES) {
                return null;
            }
            long maxFiles = raw.optLong("maxFiles", 0L);
            long maxBytes = raw.optLong("maxBytes", 0L);
            long maxTotalBytes = raw.optLong("maxTotalBytes", 0L);
            if (maxFiles < 1 || maxFiles > MAX_FILES || maxBytes < 1 || maxTotalBytes < 1) {
                return null;
            }
            if (folder && (maxBytes > (64L << 20) || maxTotalBytes < maxBytes || maxTotalBytes > (256L << 20)
                    || title.trim().isEmpty() || hasControlChar(title))) return null;
            JSONArray rawExtensions = JSON.array(raw, "extensions");
            if (rawExtensions.length() > MAX_EXTENSIONS) return null;
            List<String> extensions = new ArrayList<>(rawExtensions.length());
            for (int i = 0; i < rawExtensions.length(); i++) {
                String ext = rawExtensions.optString(i);
                if (!validExtension(ext) || (folder && !ext.equals(ext.toLowerCase(Locale.ROOT)))) return null;
                extensions.add(ext.toLowerCase(Locale.ROOT));
            }
            return new Request(title, Collections.unmodifiableList(extensions), (int) maxFiles, maxBytes, maxTotalBytes,
                    folder, folder && raw.optBoolean("recursive"));
        }
    }

    private enum Phase { IDLE, PICKING, WAITING_FOR_RESUME, COPYING }

    private final StreamFiles.Bridge bridge;
    private final Host host;
    private final Function<String, String> mimeLookup;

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

    MultiImport(StreamFiles.Bridge bridge, Host host) {
        this(bridge, host, MultiImport::systemMimeType);
    }

    MultiImport(StreamFiles.Bridge bridge, Host host, Function<String, String> mimeLookup) {
        this.bridge = bridge;
        this.host = host;
        this.mimeLookup = mimeLookup;
    }

    static boolean available(Context context) {
        if (context == null) return false;
        try {
            Intent probe = new Intent(Intent.ACTION_OPEN_DOCUMENT)
                    .addCategory(Intent.CATEGORY_OPENABLE)
                    .setType("*/*");
            probe.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
            PackageManager pm = context.getPackageManager();
            return pm != null && probe.resolveActivity(pm) != null;
        } catch (RuntimeException ignored) {
            return false;
        }
    }

    static List<String> operations(Context context, StreamFiles.Bridge bridge) {
        if (bridge == null) return Collections.emptyList();
        return available(context)
                ? Arrays.asList(STREAM_OPERATION, OPERATION)
                : Collections.singletonList(STREAM_OPERATION);
    }

    private static String systemMimeType(String extension) {
        MimeTypeMap map = MimeTypeMap.getSingleton();
        return map == null ? null : map.getMimeTypeFromExtension(extension);
    }

    static String[] mimeTypes(List<String> extensions, Function<String, String> lookup) {
        if (extensions == null || extensions.isEmpty()) return null;
        LinkedHashSet<String> types = new LinkedHashSet<>();
        for (String ext : extensions) {
            if (!validExtension(ext)) return null;
            String bare = ext.substring(1).toLowerCase(Locale.ROOT);
            String mapped = lookup == null ? null : lookup.apply(bare);
            if (mapped == null || mapped.isEmpty()) {
                mapped = FALLBACK_MIME_TYPES.get(bare);
            }
            if (mapped == null || mapped.isEmpty()) {
                // Leave the picker unfiltered when any allowed extension has no known MIME mapping.
                return null;
            }
            String normalized = Intent.normalizeMimeType(mapped);
            if (normalized == null || !validMediaType(normalized)) return null;
            types.add(normalized);
        }
        return types.isEmpty() ? null : types.toArray(new String[0]);
    }

    static Intent pickerIntent(Request request) {
        return pickerIntent(request, MultiImport::systemMimeType);
    }

    static Intent pickerIntent(Request request, Function<String, String> lookup) {
        Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT)
                .addCategory(Intent.CATEGORY_OPENABLE)
                .setType("*/*");
        intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
        intent.putExtra(Intent.EXTRA_TITLE, request.title);
        String[] mimes = mimeTypes(request.extensions, lookup);
        if (mimes != null && mimes.length > 0) {
            intent.putExtra(Intent.EXTRA_MIME_TYPES, mimes);
        }
        return intent;
    }

    static List<Uri> extractUris(Intent data) {
        if (data == null) return Collections.emptyList();
        ClipData clip = data.getClipData();
        if (clip != null && clip.getItemCount() > 0) {
            ArrayList<Uri> uris = new ArrayList<>(clip.getItemCount());
            for (int i = 0; i < clip.getItemCount(); i++) {
                ClipData.Item item = clip.getItemAt(i);
                Uri uri = item == null ? null : item.getUri();
                if (uri == null) return null;
                uris.add(uri);
            }
            return uris;
        }
        Uri single = data.getData();
        if (single != null) return Collections.singletonList(single);
        return Collections.emptyList();
    }

    static boolean validLeafName(String name) {
        if (name == null || name.isEmpty() || ".".equals(name) || "..".equals(name)) return false;
        if (name.indexOf('/') >= 0 || name.indexOf('\\') >= 0) return false;
        if (hasControlChar(name)) return false;
        return name.getBytes(StandardCharsets.UTF_8).length <= MAX_NAME_BYTES;
    }

    static boolean allowedExtension(List<String> extensions, String name) {
        if (extensions == null || extensions.isEmpty()) return true;
        int dot = name.lastIndexOf('.');
        if (dot < 0) return false;
        String suffix = name.substring(dot).toLowerCase(Locale.ROOT);
        return extensions.contains(suffix);
    }

    static boolean validMediaType(String mediaType) {
        return mediaType != null && !mediaType.isEmpty()
                && mediaType.length() <= MAX_MEDIA_TYPE_LEN
                && MEDIA_TYPE_PATTERN.matcher(mediaType).matches();
    }

    private static boolean validExtension(String ext) {
        if (ext == null || ext.length() < 2 || ext.charAt(0) != '.') return false;
        if (ext.getBytes(StandardCharsets.UTF_8).length > 16 || hasControlChar(ext)) return false;
        for (int i = 1; i < ext.length(); i++) {
            char c = ext.charAt(i);
            if (c == '.' || c == '/' || c == '\\' || c == ',' || c == ';' || c == ' ') return false;
        }
        return true;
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
        start(id, Request.parse(pickJson), admittedForeground, owner, callback);
    }

    void startFolder(String id, JSONObject pickJson, boolean admittedForeground, Object owner, Consumer<JSONObject> callback) {
        start(id, Request.parse(pickJson, true), admittedForeground, owner, callback);
    }

    private void start(String id, Request request, boolean admittedForeground, Object owner, Consumer<JSONObject> callback) {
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
            host.launchPicker(request.folder
                    ? new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE).putExtra(Intent.EXTRA_TITLE, request.title)
                    : pickerIntent(request, mimeLookup));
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
        List<Uri> uris;
        if (activeRequest.folder) {
            Uri tree = data == null ? null : data.getData();
            uris = tree == null || data.getClipData() != null ? null : Collections.singletonList(tree);
        } else {
            uris = extractUris(data);
        }
        if (uris == null || uris.isEmpty() || uris.size() > activeRequest.maxFiles) {
            abortActive("failed");
            return true;
        }
        // Android delivers the picker result before the activity resumes.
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
        final BatchTransfer transfer = new BatchTransfer(bridge, id, activeRequest);
        activeTransfer = transfer;
        try {
            dismissDialog = host.showProgress(PROGRESS_TITLE, this::cancelCopy);
            final ContentResolver resolver = host.contentResolver();
            final String cacheDir = host.cacheDirectory();
            host.runOnWorker(() -> {
                String status = transfer.transfer(resolver, uris, cacheDir);
                host.runOnMain(() -> onWorkerDone(transfer, id, status));
            });
        } catch (RuntimeException ignored) {
            activeTransfer = null;
            abortActive("failed");
        }
    }

    private void onWorkerDone(BatchTransfer transfer, String id, String status) {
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
        if ("completed".equals(status)) {
            settlingId = id;
            settlingOwner = owner;
            if (callback != null) callback.accept(JSON.object("status", "completed"));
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
        // Android pauses the activity while the system SAF picker is on screen.
        // Only an active file copy is cancelled on pause.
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

    static final class FileMeta {
        final Uri uri;
        final String name;
        final String mediaType;
        final long providerSize;

        FileMeta(Uri uri, String name, String mediaType, long providerSize) {
            this.uri = uri;
            this.name = name;
            this.mediaType = mediaType;
            this.providerSize = providerSize;
        }
    }

    static final class BatchTransfer {
        private final StreamFiles.Bridge bridge;
        private final String id;
        private final Request request;
        private final CancellationSignal signal = new CancellationSignal();
        private Closeable active;
        private volatile boolean cancelled;

        BatchTransfer(StreamFiles.Bridge bridge, String id, Request request) {
            this.bridge = bridge;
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

        private List<FileMeta> selectedFiles(ContentResolver resolver, List<Uri> uris) throws IOException {
            List<FileMeta> entries = new ArrayList<>(uris.size());
            long declaredTotal = 0;
            for (Uri uri : uris) {
                checkCancelled();
                if (uri == null || !ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) {
                    throw new IOException("Provider content URI required");
                }
                String name = null;
                long declaredSize = -1L;
                try (Cursor cursor = resolver.query(uri,
                        new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE},
                        null, null, null, signal)) {
                    if (cursor != null && cursor.moveToFirst()) {
                        int nameIndex = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                        if (nameIndex < 0) nameIndex = 0;
                        name = cursor.getString(nameIndex);
                        int sizeIndex = cursor.getColumnIndex(OpenableColumns.SIZE);
                        if (sizeIndex >= 0 && !cursor.isNull(sizeIndex)) {
                            declaredSize = cursor.getLong(sizeIndex);
                        }
                    }
                }
                if (!validLeafName(name)) throw new IOException("Invalid provider display name");
                if (!allowedExtension(request.extensions, name)) throw new IOException("File extension not allowed");
                String mediaType = resolver.getType(uri);
                if (mediaType == null || mediaType.isEmpty()) mediaType = "application/octet-stream";
                if (!validMediaType(mediaType)) throw new IOException("Invalid provider media type");
                if (declaredSize >= 0) {
                    if (declaredSize > request.maxBytes || declaredSize > request.maxTotalBytes - declaredTotal) {
                        throw new IOException("Selected files exceed byte limit");
                    }
                    declaredTotal += declaredSize;
                }
                entries.add(new FileMeta(uri, name, mediaType, declaredSize));
            }
            return entries;
        }

        String transfer(ContentResolver resolver, List<Uri> uris, String directory) {
            try {
                checkCancelled();
                if (resolver == null || uris == null || uris.isEmpty() || uris.size() > request.maxFiles) {
                    throw new IOException("Invalid file selection");
                }
                int chunkSize = bridge.chunkSize();
                if (chunkSize < 1) throw new IOException("Invalid stream chunk size");

                List<FileMeta> entries = request.folder
                        ? new FolderImport(resolver, uris.get(0), request, signal, this::checkCancelled).scan()
                        : selectedFiles(resolver, uris);
                long totalBytes = 0;
                byte[] buffer = new byte[chunkSize];
                for (FileMeta entry : entries) {
                    checkCancelled();
                    bridge.beginImport(id, directory, entry.name, entry.mediaType);
                    AssetFileDescriptor asset = resolver.openAssetFileDescriptor(entry.uri, "r", signal);
                    if (asset == null) throw new IOException("No provider input");
                    try {
                        long descriptorLength = asset.getDeclaredLength();
                        long expectedBytes = descriptorLength == AssetFileDescriptor.UNKNOWN_LENGTH
                                ? entry.providerSize : descriptorLength;
                        if (request.folder && entry.providerSize >= 0 && entry.providerSize != expectedBytes) {
                            throw new IOException("Folder document size changed");
                        }
                        if (descriptorLength < AssetFileDescriptor.UNKNOWN_LENGTH
                                || expectedBytes > request.maxBytes || expectedBytes > request.maxTotalBytes - totalBytes) {
                            throw new IOException("Selected file exceeds byte limit");
                        }
                        long fileBytes = 0;
                        try (InputStream input = asset.createInputStream()) {
                            if (input == null) throw new IOException("No provider input stream");
                            track(input);
                            try {
                                int count;
                                while ((count = input.read(buffer)) != -1) {
                                    checkCancelled();
                                    if (count == 0) throw new IOException("Provider made no progress");
                                    if (count > request.maxBytes - fileBytes || count > request.maxTotalBytes - totalBytes) {
                                        throw new IOException("Selected file exceeds byte limit");
                                    }
                                    bridge.writeImport(id, buffer, count);
                                    fileBytes += count;
                                    totalBytes += count;
                                }
                                checkCancelled();
                                if (expectedBytes >= 0 && fileBytes != expectedBytes) {
                                    throw new IOException("Provider input length changed");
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
                }

                checkCancelled();
                bridge.finishMultiImport(id);
                checkCancelled();
                return "completed";
            } catch (Exception error) {
                String status = cancelled || error instanceof OperationCanceledException ? "cancelled"
                        : error instanceof SecurityException ? "denied" : "failed";
                bridge.cancel(id);
                bridge.release(id);
                return status;
            }
        }
    }
}
