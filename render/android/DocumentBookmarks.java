package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.content.UriPermission;
import android.database.Cursor;
import android.net.Uri;
import android.provider.OpenableColumns;
import android.system.ErrnoException;
import android.system.Os;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.ByteArrayOutputStream;
import java.io.Closeable;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileNotFoundException;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.Executor;
import java.util.concurrent.RejectedExecutionException;
import java.util.function.Consumer;
import java.util.regex.Pattern;

/** Persistent Storage Access Framework document bookmarks with opaque IDs. */
final class DocumentBookmarks {
    static final String OPERATION = "bookmarks";
    static final int MAX_BOOKMARKS = 32;
    static final int PICK_REQUEST_CODE = 420;
    private static final String STORE_FILE = "document_bookmarks.json";
    private static final int MAX_STORE_BYTES = 256 << 10;
    private static final Pattern BOOKMARK_ID = Pattern.compile("^[a-z0-9][a-z0-9._-]{0,63}$");
    private static final Pattern MEDIA_TYPE = Pattern.compile("[A-Za-z0-9!#$&^_.+-]+/[A-Za-z0-9!#$&^_.+-]+(?:;[^\\r\\n\\x00-\\x1f]*)?");
    private static final SecureRandom RANDOM = new SecureRandom();
    // Activity instances share the app's bookmark store and OS grants.
    private static final Object STORE_LOCK = new Object();
    private static long storeVersion;

    private final Activity host;
    private final StreamFiles.Bridge bridge;
    private final Executor worker;
    private final File storeFile;
    private final File cacheDir;
    // The UI thread owns picker results, cancellation, and final publication.
    private PendingPick pendingPick;
    private ActiveReopen activeReopen;
    private volatile boolean disposed;

    DocumentBookmarks(Activity host, StreamFiles.Bridge bridge, Executor worker) {
        this(host, bridge, worker, new File(host.getFilesDir(), STORE_FILE), host.getCacheDir());
    }

    DocumentBookmarks(Activity host, StreamFiles.Bridge bridge, Executor worker, File storeFile, File cacheDir) {
        this.host = host;
        this.bridge = bridge;
        this.worker = worker;
        this.storeFile = storeFile;
        this.cacheDir = cacheDir;
    }

    static Intent openDocumentIntent(String mimeType) {
        return new Intent(Intent.ACTION_OPEN_DOCUMENT)
                .addCategory(Intent.CATEGORY_OPENABLE)
                .setType(mimeType == null || mimeType.isEmpty() ? "*/*" : mimeType)
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION);
    }

    static boolean available(Context host) {
        try {
            return openDocumentIntent("*/*").resolveActivity(host.getPackageManager()) != null;
        } catch (SecurityException e) {
            return false;
        }
    }

    static boolean handles(JSONObject request) {
        return request != null && (request.has("pickBookmark") || request.has("reopenBookmark")
                || request.has("forgetBookmark") || request.has("listBookmarks"));
    }

    static boolean isValidBookmarkId(String id) {
        return id != null && BOOKMARK_ID.matcher(id).matches();
    }

    void perform(String id, JSONObject request, boolean admittedAction, Object owner, Consumer<JSONObject> settle) {
        if (disposed) return;
        if (bridge == null) {
            settle.accept(JSON.object("status", "unsupported"));
            return;
        }
        if (!admittedAction) {
            if (request.has("reopenBookmark") && id != null && !id.isEmpty()) bridge.release(id);
            settle.accept(JSON.object("status", "cancelled"));
            return;
        }
        if (request.has("pickBookmark")) {
            startPick(request.optJSONObject("pickBookmark"), owner, settle);
        } else if (request.has("reopenBookmark")) {
            startReopen(id, request.optJSONObject("reopenBookmark"), owner, settle);
        } else if (request.has("listBookmarks")) {
            startList(settle);
        } else if (request.has("forgetBookmark")) {
            startForget(request.optJSONObject("forgetBookmark"), settle);
        } else {
            settle.accept(JSON.object("status", "unsupported"));
        }
    }

    private void startPick(JSONObject pick, Object owner, Consumer<JSONObject> settle) {
        if (pick == null || pendingPick != null) {
            settle.accept(JSON.object("status", "failed"));
            return;
        }
        String title = pick.optString("title");
        long maxBytes = pick.optLong("maxBytes", 0L);
        if (title == null || title.isEmpty() || maxBytes < 1L) {
            settle.accept(JSON.object("status", "failed"));
            return;
        }
        synchronized (STORE_LOCK) {
            if (loadEntriesLocked().size() >= MAX_BOOKMARKS) {
                settle.accept(JSON.object("status", "failed"));
                return;
            }
        }
        Intent intent = openDocumentIntent("*/*");
        intent.putExtra(Intent.EXTRA_TITLE, title);
        try {
            if (intent.resolveActivity(host.getPackageManager()) == null) {
                settle.accept(JSON.object("status", "unsupported"));
                return;
            }
        } catch (SecurityException e) {
            settle.accept(JSON.object("status", "denied"));
            return;
        }
        List<String> extensions = readExtensions(pick.optJSONArray("extensions"));
        PendingPick pending = new PendingPick(owner, extensions, maxBytes, settle);
        pendingPick = pending;
        try {
            host.startActivityForResult(intent, PICK_REQUEST_CODE);
        } catch (ActivityNotFoundException e) {
            finishPick(pending, JSON.object("status", "unsupported"));
        } catch (SecurityException e) {
            finishPick(pending, JSON.object("status", "denied"));
        } catch (RuntimeException e) {
            finishPick(pending, JSON.object("status", "failed"));
        }
    }

    boolean activityResult(int code, int status, Intent data) {
        if (code != PICK_REQUEST_CODE || pendingPick == null) return false;
        PendingPick active = pendingPick;
        if (active.resultReceived) return true;
        active.resultReceived = true;
        if (active.cancelled) {
            pendingPick = null;
            return true;
        }
        if (status != Activity.RESULT_OK) {
            finishPick(active, JSON.object("status", "cancelled"));
            return true;
        }
        Uri uri = data == null ? null : data.getData();
        if (uri == null || !ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) {
            finishPick(active, JSON.object("status", "failed"));
            return true;
        }
        try {
            worker.execute(() -> completePick(active, uri));
        } catch (RejectedExecutionException e) {
            finishPick(active, JSON.object("status", "failed"));
        }
        return true;
    }

    private void completePick(PendingPick active, Uri uri) {
        if (disposed || active.cancelled) return;
        Entry saved;
        File staged;
        long version;
        try {
            // The picker supplies temporary read access for metadata validation.
            Metadata metadata = queryMetadata(host.getContentResolver(), uri, null);
            if (metadata == null || !acceptExtension(active.extensions, metadata.name)
                    || (metadata.size >= 0L && metadata.size > active.maxBytes)) {
                throw new IOException("Document does not meet bookmark bounds");
            }
            if (disposed || active.cancelled) return;
            Map<String, Entry> entries;
            synchronized (STORE_LOCK) {
                entries = loadEntriesLocked();
                version = storeVersion;
            }
            if (entries.size() >= MAX_BOOKMARKS) throw new IOException("Bookmark store is full");
            String bookmarkId = newBookmarkId();
            while (entries.containsKey(bookmarkId)) bookmarkId = newBookmarkId();
            saved = new Entry(bookmarkId, uri.toString(), metadata.name, metadata.mediaType, Math.max(0L, metadata.size));
            entries.put(bookmarkId, saved);
            staged = stageEntries(entries);
        } catch (SecurityException e) {
            host.runOnUiThread(() -> finishPick(active, JSON.object("status", "denied", "grantStatus", "revoked")));
            return;
        } catch (Exception e) {
            host.runOnUiThread(() -> finishPick(active, JSON.object("status", "failed")));
            return;
        }
        host.runOnUiThread(() -> {
            try {
                // Publish the grant and store on the same thread that settles the picker.
                if (pendingPick == active && !active.cancelled) {
                    finishPick(active, publishPick(uri, saved, staged, version));
                }
            } finally {
                staged.delete();
            }
        });
    }

    private JSONObject publishPick(Uri uri, Entry saved, File staged, long version) {
        synchronized (STORE_LOCK) {
            if (version != storeVersion) return JSON.object("status", "failed");
            ContentResolver resolver = host.getContentResolver();
            boolean releaseGrant = false;
            try {
                boolean alreadyHeld = hasPersistedReadGrant(resolver, uri);
                resolver.takePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION);
                releaseGrant = !alreadyHeld;
                if (!hasPersistedReadGrant(resolver, uri)) {
                    return JSON.object("status", "denied", "grantStatus", "revoked");
                }
                replaceEntriesLocked(staged);
                releaseGrant = false;
                return JSON.object("status", "completed", "grantStatus", "active", "bookmark", saved.toJSON("active"));
            } catch (SecurityException e) {
                return JSON.object("status", "denied", "grantStatus", "revoked");
            } catch (UnsupportedOperationException e) {
                return JSON.object("status", "unsupported");
            } catch (IOException | RuntimeException e) {
                return JSON.object("status", "failed");
            } finally {
                if (releaseGrant) releaseQuietly(resolver, uri);
            }
        }
    }

    private void finishPick(PendingPick active, JSONObject outcome) {
        if (pendingPick != active || active.cancelled) return;
        pendingPick = null;
        active.settle.accept(outcome);
    }

    private boolean cancelPick() {
        PendingPick active = pendingPick;
        if (active == null || active.cancelled) return false;
        active.cancelled = true;
        // Consume a late result before reusing the request code.
        if (active.resultReceived) pendingPick = null;
        active.settle.accept(JSON.object("status", "cancelled"));
        return true;
    }

    private void startReopen(String id, JSONObject reopen, Object owner, Consumer<JSONObject> settle) {
        if (reopen == null || id == null || id.isEmpty()) {
            if (id != null && !id.isEmpty()) bridge.release(id);
            settle.accept(JSON.object("status", "failed"));
            return;
        }
        String bookmarkId = reopen.optString("bookmarkId");
        long maxBytes = reopen.optLong("maxBytes", 0L);
        if (!isValidBookmarkId(bookmarkId) || maxBytes < 1L) {
            bridge.release(id);
            settle.accept(JSON.object("status", "failed"));
            return;
        }
        ActiveReopen task = new ActiveReopen(id, owner, settle);
        activeReopen = task;
        worker.execute(() -> runReopen(task, bookmarkId, maxBytes));
    }

    private void runReopen(ActiveReopen task, String bookmarkId, long maxBytes) {
        InputStream input = null;
        boolean beganImport = false;
        try {
            if (disposed || task.cancelled) {
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "cancelled"));
                return;
            }
            Entry entry;
            synchronized (STORE_LOCK) {
                entry = loadEntriesLocked().get(bookmarkId);
            }
            if (entry == null) {
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "failed", "grantStatus", "expired"));
                return;
            }
            Uri uri = Uri.parse(entry.uri);
            if (!ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) {
                removeEntry(bookmarkId);
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "failed", "grantStatus", "expired"));
                return;
            }
            ContentResolver resolver = host.getContentResolver();
            if (!hasPersistedReadGrant(resolver, uri)) {
                removeEntry(bookmarkId);
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "denied", "grantStatus", "revoked"));
                return;
            }
            Metadata metadata;
            try {
                metadata = queryMetadata(resolver, uri, entry);
            } catch (SecurityException e) {
                removeEntry(bookmarkId);
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "denied", "grantStatus", "revoked"));
                return;
            } catch (FileNotFoundException e) {
                removeEntry(bookmarkId);
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "failed", "grantStatus", "expired"));
                return;
            }
            if (metadata == null) {
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "failed"));
                return;
            }
            if (metadata.size >= 0L && metadata.size > maxBytes) {
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "failed"));
                return;
            }
            if (disposed || task.cancelled) {
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "cancelled"));
                return;
            }
            // Open the provider stream before beginImport so revoked or deleted documents
            // never open a half-written snapshot.
            try {
                input = resolver.openInputStream(uri);
            } catch (SecurityException e) {
                removeEntry(bookmarkId);
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "denied", "grantStatus", "revoked"));
                return;
            } catch (FileNotFoundException e) {
                removeEntry(bookmarkId);
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "failed", "grantStatus", "expired"));
                return;
            }
            if (input == null) {
                removeEntry(bookmarkId);
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "failed", "grantStatus", "expired"));
                return;
            }
            if (!task.track(input)) {
                closeQuietly(input);
                input = null;
                releaseBridge(task);
                task.settleOnce(JSON.object("status", "cancelled"));
                return;
            }
            bridge.beginImport(task.id, cacheDir.getAbsolutePath(), metadata.name, metadata.mediaType);
            beganImport = true;
            int chunkSize = Math.max(1, bridge.chunkSize());
            byte[] buffer = new byte[chunkSize];
            long total = 0L;
            int count;
            while ((count = input.read(buffer)) != -1) {
                if (disposed || task.cancelled) throw new CancelledException();
                if (count == 0) throw new IOException("Provider made no progress");
                if (count > maxBytes - total) throw new OversizedException();
                bridge.writeImport(task.id, buffer, count);
                total += count;
            }
            InputStream closing = input;
            input = null;
            closing.close();
            if (disposed || task.cancelled) throw new CancelledException();
            bridge.finishImport(task.id);
            task.complete();
            Entry updated = updateEntryMetadata(bookmarkId, metadata.name, metadata.mediaType, total, entry);
            task.settleOnce(JSON.object("status", "completed", "grantStatus", "active", "bookmark", updated.toJSON("active")));
        } catch (CancelledException e) {
            closeQuietly(input);
            if (beganImport) bridge.cancel(task.id);
            releaseBridge(task);
            task.settleOnce(JSON.object("status", "cancelled"));
        } catch (OversizedException e) {
            closeQuietly(input);
            if (beganImport) bridge.cancel(task.id);
            releaseBridge(task);
            task.settleOnce(JSON.object("status", "failed"));
        } catch (SecurityException e) {
            closeQuietly(input);
            if (beganImport) bridge.cancel(task.id);
            releaseBridge(task);
            removeEntry(bookmarkId);
            task.settleOnce(JSON.object("status", "denied", "grantStatus", "revoked"));
        } catch (FileNotFoundException e) {
            closeQuietly(input);
            if (beganImport) bridge.cancel(task.id);
            releaseBridge(task);
            removeEntry(bookmarkId);
            task.settleOnce(JSON.object("status", "failed", "grantStatus", "expired"));
        } catch (Exception e) {
            closeQuietly(input);
            if (beganImport) bridge.cancel(task.id);
            releaseBridge(task);
            task.settleOnce(JSON.object("status", task.cancelled ? "cancelled" : "failed"));
        } finally {
            synchronized (this) {
                if (activeReopen == task) activeReopen = null;
            }
        }
    }

    private void startList(Consumer<JSONObject> settle) {
        worker.execute(() -> {
            if (disposed) return;
            try {
                Set<Uri> persisted;
                List<Entry> entries;
                synchronized (STORE_LOCK) {
                    persisted = persistedReadUris(host.getContentResolver());
                    entries = new ArrayList<>(loadEntriesLocked().values());
                }
                JSONArray list = new JSONArray();
                for (Entry entry : entries) {
                    Uri uri = Uri.parse(entry.uri);
                    String status = persisted.contains(uri) ? "active" : "revoked";
                    list.put(entry.toJSON(status));
                }
                settle.accept(JSON.object("status", "completed", "bookmarks", list));
            } catch (SecurityException e) {
                settle.accept(JSON.object("status", "denied"));
            } catch (Exception e) {
                settle.accept(JSON.object("status", "failed"));
            }
        });
    }

    private void startForget(JSONObject forget, Consumer<JSONObject> settle) {
        if (forget == null) {
            settle.accept(JSON.object("status", "failed"));
            return;
        }
        String bookmarkId = forget.optString("bookmarkId");
        if (!isValidBookmarkId(bookmarkId)) {
            settle.accept(JSON.object("status", "failed"));
            return;
        }
        worker.execute(() -> {
            if (disposed) return;
            if (!removeEntry(bookmarkId)) {
                settle.accept(JSON.object("status", "failed"));
                return;
            }
            settle.accept(JSON.object("status", "completed", "grantStatus", "revoked"));
        });
    }

    boolean cancel() {
        ActiveReopen reopen;
        synchronized (this) {
            reopen = activeReopen;
        }
        boolean handled = cancelPick();
        if (reopen != null) {
            reopen.cancel(bridge, worker);
            reopen.settleOnce(JSON.object("status", "cancelled"));
            handled = true;
        }
        return handled;
    }

    void pause() {
        ActiveReopen reopen;
        synchronized (this) {
            reopen = activeReopen;
        }
        if (reopen != null) {
            reopen.cancel(bridge, worker);
            reopen.settleOnce(JSON.object("status", "cancelled"));
        }
    }

    void ownerLost(Object owner) {
        if (owner == null) return;
        ActiveReopen reopen = null;
        synchronized (this) {
            if (activeReopen != null && activeReopen.owner == owner) reopen = activeReopen;
        }
        if (pendingPick != null && pendingPick.owner == owner) cancelPick();
        if (reopen != null) {
            reopen.cancel(bridge, worker);
            reopen.settleOnce(JSON.object("status", "cancelled"));
        }
    }

    void dispose() {
        disposed = true;
        ActiveReopen reopen;
        synchronized (this) {
            reopen = activeReopen;
            activeReopen = null;
        }
        if (pendingPick != null) pendingPick.cancelled = true;
        pendingPick = null;
        if (reopen != null) {
            reopen.cancel(bridge, worker);
            releaseBridge(reopen);
        }
    }

    private void releaseBridge(ActiveReopen task) {
        if (bridge != null && task != null && task.id != null && !task.id.isEmpty()) {
            bridge.release(task.id);
        }
    }

    private static Set<Uri> persistedReadUris(ContentResolver resolver) {
        Set<Uri> uris = new HashSet<>();
        List<UriPermission> permissions = resolver.getPersistedUriPermissions();
        if (permissions == null) return uris;
        for (UriPermission permission : permissions) {
            if (permission != null && permission.isReadPermission() && permission.getUri() != null) {
                uris.add(permission.getUri());
            }
        }
        return uris;
    }

    private static boolean hasPersistedReadGrant(ContentResolver resolver, Uri uri) {
        return persistedReadUris(resolver).contains(uri);
    }

    private static void releaseQuietly(ContentResolver resolver, Uri uri) {
        try {
            resolver.releasePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION);
        } catch (SecurityException | IllegalArgumentException ignored) {
            // Already revoked or never persisted.
        }
    }

    private static Metadata queryMetadata(ContentResolver resolver, Uri uri, Entry fallback) throws FileNotFoundException {
        String rawName = null;
        long size = -1L;
        try (Cursor cursor = resolver.query(uri, new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE}, null, null, null)) {
            if (cursor != null && cursor.moveToFirst()) {
                int nameIndex = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                if (nameIndex >= 0 && !cursor.isNull(nameIndex)) rawName = cursor.getString(nameIndex);
                int sizeIndex = cursor.getColumnIndex(OpenableColumns.SIZE);
                if (sizeIndex >= 0 && !cursor.isNull(sizeIndex)) size = cursor.getLong(sizeIndex);
            }
        }
        String name = rawName == null || rawName.isEmpty()
                ? (fallback != null ? fallback.name : "document")
                : canonicalLeafName(rawName);
        if (name == null) return null;
        String type = resolver.getType(uri);
        if (type == null || type.isEmpty()) {
            type = fallback != null ? fallback.mediaType : "application/octet-stream";
        }
        if (!isValidMediaType(type)) return null;
        return new Metadata(name, type, size);
    }

    static String canonicalLeafName(String raw) {
        if (raw == null || raw.isEmpty()) return "document";
        int slash = Math.max(raw.lastIndexOf('/'), raw.lastIndexOf('\\'));
        String leaf = slash >= 0 ? raw.substring(slash + 1) : raw;
        if (!isValidLeafName(leaf)) return null;
        return leaf;
    }

    private static boolean isValidLeafName(String name) {
        if (name == null || name.isEmpty() || ".".equals(name) || "..".equals(name)) return false;
        if (name.getBytes(StandardCharsets.UTF_8).length > 200) return false;
        if (name.indexOf('/') >= 0 || name.indexOf('\\') >= 0) return false;
        for (int i = 0; i < name.length(); i++) {
            if (Character.isISOControl(name.charAt(i))) return false;
        }
        return true;
    }

    private static boolean isValidMediaType(String mediaType) {
        return mediaType != null && mediaType.length() <= 128 && MEDIA_TYPE.matcher(mediaType).matches();
    }

    private static List<String> readExtensions(JSONArray array) {
        List<String> out = new ArrayList<>();
        if (array == null) return out;
        for (int i = 0; i < array.length(); i++) {
            String ext = array.optString(i);
            if (ext != null && !ext.isEmpty()) out.add(ext.toLowerCase(Locale.ROOT));
        }
        return out;
    }

    private static boolean acceptExtension(List<String> extensions, String name) {
        if (extensions.isEmpty()) return true;
        String lower = name.toLowerCase(Locale.ROOT);
        for (String ext : extensions) {
            if (lower.endsWith(ext)) return true;
        }
        return false;
    }

    private static String newBookmarkId() {
        byte[] bytes = new byte[16];
        RANDOM.nextBytes(bytes);
        StringBuilder out = new StringBuilder(35);
        out.append("bm-");
        for (byte b : bytes) {
            out.append(Character.forDigit((b >>> 4) & 0xf, 16));
            out.append(Character.forDigit(b & 0xf, 16));
        }
        return out.toString();
    }

    private boolean removeEntry(String bookmarkId) {
        synchronized (STORE_LOCK) {
            Map<String, Entry> entries = loadEntriesLocked();
            Entry removed = entries.remove(bookmarkId);
            if (removed == null) return true;
            try {
                saveEntriesLocked(entries);
            } catch (IOException e) {
                return false;
            }
            if (!containsUriLocked(entries, removed.uri)) {
                releaseQuietly(host.getContentResolver(), Uri.parse(removed.uri));
            }
            return true;
        }
    }

    private Entry updateEntryMetadata(String bookmarkId, String name, String mediaType, long size, Entry fallback) {
        Entry updated = new Entry(bookmarkId, fallback.uri, name, mediaType, Math.max(0L, size));
        synchronized (STORE_LOCK) {
            Map<String, Entry> entries = loadEntriesLocked();
            if (entries.containsKey(bookmarkId)) {
                entries.put(bookmarkId, updated);
                try {
                    saveEntriesLocked(entries);
                } catch (IOException ignored) {
                }
            }
        }
        return updated;
    }

    private static boolean containsUriLocked(Map<String, Entry> entries, String uriString) {
        for (Entry entry : entries.values()) {
            if (uriString.equals(entry.uri)) return true;
        }
        return false;
    }

    private Map<String, Entry> loadEntriesLocked() {
        Map<String, Entry> entries = new LinkedHashMap<>();
        if (storeFile == null || !storeFile.isFile()) return entries;
        try {
            byte[] raw = readBounded(storeFile, MAX_STORE_BYTES);
            if (raw == null || raw.length == 0) return entries;
            JSONObject root = new JSONObject(new String(raw, StandardCharsets.UTF_8));
            JSONArray array = root.optJSONArray("bookmarks");
            if (array == null) return entries;
            for (int i = 0; i < array.length() && entries.size() < MAX_BOOKMARKS; i++) {
                JSONObject item = array.optJSONObject(i);
                if (item == null) continue;
                String id = item.optString("id");
                String uri = item.optString("uri");
                String name = item.optString("name");
                String mediaType = item.optString("mediaType");
                long size = item.optLong("size", 0L);
                if (!isValidBookmarkId(id) || uri == null || !uri.startsWith("content://")
                        || !isValidLeafName(name) || !isValidMediaType(mediaType) || size < 0L) {
                    continue;
                }
                entries.put(id, new Entry(id, uri, name, mediaType, size));
            }
        } catch (Exception ignored) {
            return new LinkedHashMap<>();
        }
        return entries;
    }

    private void saveEntriesLocked(Map<String, Entry> entries) throws IOException {
        File staged = stageEntries(entries);
        try {
            replaceEntriesLocked(staged);
        } finally {
            staged.delete();
        }
    }

    private File stageEntries(Map<String, Entry> entries) throws IOException {
        File parent = storeFile.getAbsoluteFile().getParentFile();
        if (!parent.exists() && !parent.mkdirs() && !parent.isDirectory()) {
            throw new IOException("Could not create bookmark storage directory");
        }
        JSONArray array = new JSONArray();
        for (Entry entry : entries.values()) {
            JSONObject item = new JSONObject();
            try {
                item.put("id", entry.id);
                item.put("uri", entry.uri);
                item.put("name", entry.name);
                item.put("mediaType", entry.mediaType);
                item.put("size", entry.size);
            } catch (Exception e) {
                throw new IOException("Could not encode bookmark", e);
            }
            array.put(item);
        }
        JSONObject root = JSON.object("bookmarks", array);
        byte[] encoded = root.toString().getBytes(StandardCharsets.UTF_8);
        if (encoded.length > MAX_STORE_BYTES) throw new IOException("Bookmark store exceeds its byte limit");
        File staged = File.createTempFile("document-bookmarks-", ".tmp", parent);
        boolean ready = false;
        try {
            try (FileOutputStream out = new FileOutputStream(staged)) {
                out.write(encoded);
                out.getFD().sync();
            }
            ready = true;
            return staged;
        } finally {
            if (!ready) staged.delete();
        }
    }

    private void replaceEntriesLocked(File staged) throws IOException {
        try {
            Os.rename(staged.getAbsolutePath(), storeFile.getAbsolutePath());
            storeVersion++;
        } catch (ErrnoException e) {
            throw new IOException("Could not replace bookmark store", e);
        }
    }

    private static byte[] readBounded(File file, int maxBytes) throws IOException {
        try (InputStream input = new FileInputStream(file)) {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buffer = new byte[4096];
            int total = 0;
            int count;
            while ((count = input.read(buffer)) != -1) {
                total += count;
                if (total > maxBytes) return null;
                out.write(buffer, 0, count);
            }
            return out.toByteArray();
        }
    }

    private static void closeQuietly(Closeable closeable) {
        if (closeable == null) return;
        try {
            closeable.close();
        } catch (IOException ignored) {
        }
    }

    private static final class Entry {
        final String id;
        final String uri;
        final String name;
        final String mediaType;
        final long size;

        Entry(String id, String uri, String name, String mediaType, long size) {
            this.id = id;
            this.uri = uri;
            this.name = name;
            this.mediaType = mediaType;
            this.size = size;
        }

        JSONObject toJSON(String status) {
            return JSON.object("id", id, "name", name, "mediaType", mediaType, "size", size, "status", status);
        }
    }

    private static final class Metadata {
        final String name;
        final String mediaType;
        final long size;

        Metadata(String name, String mediaType, long size) {
            this.name = name;
            this.mediaType = mediaType;
            this.size = size;
        }
    }

    private static final class PendingPick {
        final Object owner;
        final List<String> extensions;
        final long maxBytes;
        final Consumer<JSONObject> settle;
        volatile boolean cancelled;
        boolean resultReceived;

        PendingPick(Object owner, List<String> extensions, long maxBytes, Consumer<JSONObject> settle) {
            this.owner = owner;
            this.extensions = extensions;
            this.maxBytes = maxBytes;
            this.settle = settle;
        }
    }

    private static final class ActiveReopen {
        final String id;
        final Object owner;
        final Consumer<JSONObject> settle;
        private Closeable stream;
        volatile boolean cancelled;
        private boolean completed;
        private boolean settled;

        ActiveReopen(String id, Object owner, Consumer<JSONObject> settle) {
            this.id = id;
            this.owner = owner;
            this.settle = settle;
        }

        synchronized boolean track(Closeable opened) {
            if (cancelled) return false;
            stream = opened;
            return true;
        }

        synchronized void complete() {
            completed = true;
            stream = null;
        }

        void cancel(StreamFiles.Bridge bridge, Executor cleanup) {
            Closeable opened;
            synchronized (this) {
                if (cancelled || completed) return;
                cancelled = true;
                opened = stream;
                stream = null;
            }
            if (bridge != null && id != null && !id.isEmpty()) bridge.cancel(id);
            if (opened != null) cleanup.execute(() -> closeQuietly(opened));
        }

        void settleOnce(JSONObject outcome) {
            synchronized (this) {
                if (settled) return;
                settled = true;
            }
            settle.accept(outcome);
        }
    }

    private static final class CancelledException extends Exception {}
    private static final class OversizedException extends Exception {}
}
