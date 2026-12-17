package dev.gofastr.nativeui;

import android.Manifest;
import android.app.Activity;
import android.app.Application;
import android.content.ContentResolver;
import android.content.ContentUris;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.media.MediaMetadataRetriever;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.os.OperationCanceledException;
import android.provider.MediaStore;
import android.provider.OpenableColumns;
import android.util.Base64;
import android.util.Size;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Compiled Android service adapter for {@code gofastr.medialibrary/v1} (adapter
 * API 2), using only {@link ExtensionHost} and standard Android API 24+
 * {@link ContentResolver} / {@link MediaStore} APIs.
 *
 * <p>Shares one process-wide {@link MediaLibraryPolicy} so activity recreation
 * preserves opaque media/album ID lookup and concurrency bounds. Tracks hosting
 * activity foreground state through {@link Application.ActivityLifecycleCallbacks}
 * and cancels active queries on pause, stop, or destroy.
 *
 * <p>Reads the explicit-action flag that adapter API 2 passes to
 * {@link Extensions.ServiceFactory#perform}. Without an admitted action,
 * {@code pick-media} settles as {@code cancelled} before opening the system
 * picker, and {@code list-albums} settles as {@code cancelled} instead of
 * showing a permission prompt; it still lists albums when access is already
 * granted. {@code access-status}, {@code browse-album}, {@code thumbnail} and
 * {@code release} never show UI or prompts and run without an admitted action.
 * The overloads without the flag count as not admitted.
 * {@link ExtensionHost#choose} delivers one {@link Uri} per system picker launch.
 */
public final class GofastrMediaLibrary implements Extensions.ServiceFactory {
    private static final int MAX_SCANNED_ROWS = 4096;
    private static final int MAX_VISIBILITY_QUERY_IDS = 900;
    private static final int MAX_THUMBNAIL_SOURCE_BYTES = 16 << 20;
    private static final long MAX_SOURCE_PIXELS = 100_000_000L;
    private static final int[] JPEG_QUALITIES = {85, 70, 55, 40, 25};

    private static final String ACTION_PICK_IMAGES = "android.provider.action.PICK_IMAGES";

    private static final Map<String, Set<String>> ALLOWED_REQUEST_KEYS;
    static {
        Map<String, Set<String>> keys = new HashMap<>();
        keys.put(MediaLibraryPolicy.OP_PICK_MEDIA, setOf("operation", "kind", "maxItems", "maxItemBytes", "maxTotalBytes"));
        keys.put(MediaLibraryPolicy.OP_ACCESS_STATUS, setOf("operation", "kind"));
        keys.put(MediaLibraryPolicy.OP_LIST_ALBUMS, setOf("operation", "kind", "maxAlbums"));
        keys.put(MediaLibraryPolicy.OP_BROWSE_ALBUM, setOf("operation", "albumId", "kind", "limit", "offset"));
        keys.put(MediaLibraryPolicy.OP_THUMBNAIL, setOf("operation", "assetId", "maxDimension", "maxBytes"));
        keys.put(MediaLibraryPolicy.OP_RELEASE, setOf("operation", "assetId"));
        ALLOWED_REQUEST_KEYS = Collections.unmodifiableMap(keys);
    }

    private enum LifecycleState {
        CREATED,
        STARTED,
        RESUMED,
        PAUSED,
        STOPPED
    }

    private static final Object PROCESS_LOCK = new Object();
    private static MediaLibraryPolicy sharedPolicy;
    private static File sharedStagingDir;
    private static final IdentityHashMap<Application, Application.ActivityLifecycleCallbacks> REGISTERED_APPS =
            new IdentityHashMap<>();
    private static final IdentityHashMap<Activity, LifecycleState> ACTIVITY_STATES = new IdentityHashMap<>();

    public GofastrMediaLibrary() {}

    @Override
    public Map<String, String> capabilities(ExtensionHost host) {
        Activity activity = host == null ? null : host.activity();
        ensureLifecycleRegistered(activity);
        return MediaLibraryPolicy.capabilities(isContentResolverAvailable(activity));
    }

    @Override
    public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        Activity activity = host == null ? null : host.activity();
        ensureLifecycleRegistered(activity);
        return MediaLibraryPolicy.supportedOperations(isContentResolverAvailable(activity));
    }

    /** Direct calls without the admission flag are treated as not admitted. */
    @Override
    public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) {
        perform(host, request, false, null, result);
    }

    @Override
    public void perform(ExtensionHost host, JSONObject request, boolean admittedAction, Consumer<JSONObject> result) {
        perform(host, request, admittedAction, null, result);
    }

    /**
     * Runs a request. {@code admittedAction} is true only for a current foreground
     * user action. {@code pick-media} opens the system picker only when it is true,
     * and {@code list-albums} shows a permission prompt only when it is true.
     */
    @Override
    public void perform(ExtensionHost host, JSONObject request, boolean admittedAction, Object owner,
                        Consumer<JSONObject> result) {
        if (result == null) {
            return;
        }
        if (host == null) {
            result.accept(encodeOutcome(MediaLibraryPolicy.Outcome.failed("Media library host is unavailable.")));
            return;
        }
        Consumer<MediaLibraryPolicy.Outcome> sink = outcome -> result.accept(encodeOutcome(outcome));

        ParsedRequest parsed;
        try {
            parsed = parseRequest(request);
        } catch (IllegalArgumentException | JSONException error) {
            host.post(() -> sink.accept(MediaLibraryPolicy.Outcome.failed("Invalid media library request.")));
            return;
        }

        if (MediaLibraryPolicy.OP_PICK_MEDIA.equals(parsed.operation) && !admittedAction) {
            host.post(() -> sink.accept(MediaLibraryPolicy.Outcome.cancelled(
                    "Media picker requires a user action.")));
            return;
        }

        Activity activity = host.activity();
        ensureLifecycleRegistered(activity);
        if (!isActivityResumed(activity)) {
            host.post(() -> sink.accept(MediaLibraryPolicy.Outcome.cancelled(
                    "Media library operation requires a resumed foreground activity.")));
            return;
        }
        if (!isContentResolverAvailable(activity)) {
            host.post(() -> sink.accept(MediaLibraryPolicy.Outcome.unsupported("Media library is unavailable.")));
            return;
        }

        MediaLibraryPolicy policy = policyFor(activity);
        MediaLibraryPolicy.OperationHandle handle = policy.beginOperation(parsed.operation, activity,
                MediaLibraryPolicy.OP_PICK_MEDIA.equals(parsed.operation), host::post, host::execute,
                permission -> hasPermission(activity, permission), () -> isActivityResumed(activity), sink);
        if (handle == null) {
            return;
        }
        switch (parsed.operation) {
            case MediaLibraryPolicy.OP_ACCESS_STATUS: {
                CancellationSignal signal = new CancellationSignal();
                handle.setCancelAction(signal::cancel);
                executeOperation(host, policy, handle, () -> policy.completeAccessStatus(
                        handle, parsed.kind, snapshotPermissions(activity, signal)));
                return;
            }
            case MediaLibraryPolicy.OP_LIST_ALBUMS:
                performListAlbums(host, policy, handle, activity, parsed, admittedAction);
                return;
            case MediaLibraryPolicy.OP_BROWSE_ALBUM:
                performBrowseAlbum(host, policy, handle, activity, parsed);
                return;
            case MediaLibraryPolicy.OP_THUMBNAIL:
                performThumbnail(host, policy, handle, activity, parsed);
                return;
            case MediaLibraryPolicy.OP_PICK_MEDIA:
                performPickMedia(host, policy, handle, activity, parsed);
                return;
            case MediaLibraryPolicy.OP_RELEASE:
                executeOperation(host, policy, handle, () -> policy.completeRelease(handle, parsed.assetId));
                return;
            default:
                policy.failOperation(handle, MediaLibraryPolicy.Outcome.failed("Unsupported media library operation."));
        }
    }

    private void performListAlbums(
            ExtensionHost host,
            MediaLibraryPolicy policy,
            MediaLibraryPolicy.OperationHandle handle,
            Activity activity,
            ParsedRequest parsed,
            boolean admittedAction) {
        CancellationSignal signal = new CancellationSignal();
        handle.setCancelAction(signal::cancel);
        executeOperation(host, policy, handle,
                () -> listAlbums(host, policy, handle, activity, parsed, signal, true, admittedAction));
    }

    private void listAlbums(
            ExtensionHost host,
            MediaLibraryPolicy policy,
            MediaLibraryPolicy.OperationHandle handle,
            Activity activity,
            ParsedRequest parsed,
            CancellationSignal signal,
            boolean mayPrompt,
            boolean admittedAction) {
        MediaLibraryPolicy.PermissionSnapshot before = snapshotPermissions(activity, signal);
        String access = policy.classifyAccess(handle, parsed.kind, before);
        if (MediaLibraryPolicy.ACCESS_UNAVAILABLE.equals(access)) {
            policy.failOperation(handle, MediaLibraryPolicy.Outcome.unsupported("Media library is unavailable."));
            return;
        }
        if (mayPrompt && MediaLibraryPolicy.ACCESS_NONE.equals(access)) {
            String[] missing = policy.permissionsToPrompt(parsed.kind, before);
            if (missing.length == 0) {
                policy.failOperation(handle, MediaLibraryPolicy.Outcome.denied("Media library read permission is not declared."));
                return;
            }
            if (!admittedAction) {
                policy.failOperation(handle, MediaLibraryPolicy.Outcome.cancelled(
                        "Media library access prompt requires a user action."));
                return;
            }
            host.post(() -> requestListPermissions(host, policy, handle, activity, parsed, signal, missing));
            return;
        }
        if (!MediaLibraryPolicy.ACCESS_FULL.equals(access) && !MediaLibraryPolicy.ACCESS_PARTIAL.equals(access)) {
            policy.failOperation(handle, MediaLibraryPolicy.Outcome.denied("Media library read permission is not granted."));
            return;
        }
        ContentResolver resolver = activity.getContentResolver();
        policy.completeListAlbums(
                handle,
                parsed.kind,
                parsed.maxAlbums,
                before,
                () -> queryStoreEntries(resolver, parsed.kind, before, null, signal, handle),
                () -> snapshotPermissions(activity, signal),
                (kind, ids) -> areStoreRowsVisible(resolver, kind, ids, signal));
    }

    private void requestListPermissions(
            ExtensionHost host,
            MediaLibraryPolicy policy,
            MediaLibraryPolicy.OperationHandle handle,
            Activity activity,
            ParsedRequest parsed,
            CancellationSignal signal,
            String[] missing) {
        if (handle.isCancelled()) {
            return;
        }
        if (!isActivityResumed(activity)) {
            policy.failOperation(handle, MediaLibraryPolicy.Outcome.cancelled("Media library operation cancelled."));
            return;
        }
        policy.setAwaitingSystemUi(handle, true);
        try {
            host.requestExtensionPermissions(missing, grants -> {
                policy.setAwaitingSystemUi(handle, false);
                policy.recordPermissionPrompted(missing);
                if (handle.isCancelled()) {
                    return;
                }
                if (activity.isFinishing() || activity.isDestroyed()) {
                    policy.failOperation(handle, MediaLibraryPolicy.Outcome.cancelled("Media library operation cancelled."));
                    return;
                }
                executeOperation(host, policy, handle,
                        () -> listAlbums(host, policy, handle, activity, parsed, signal, false, true));
            });
        } catch (RuntimeException error) {
            policy.setAwaitingSystemUi(handle, false);
            policy.failOperation(handle, MediaLibraryPolicy.Outcome.denied("Media library read permission could not be requested."));
        }
    }

    private void performBrowseAlbum(
            ExtensionHost host,
            MediaLibraryPolicy policy,
            MediaLibraryPolicy.OperationHandle handle,
            Activity activity,
            ParsedRequest parsed) {
        CancellationSignal signal = new CancellationSignal();
        handle.setCancelAction(signal::cancel);
        ContentResolver resolver = activity.getContentResolver();
        executeOperation(host, policy, handle, () -> {
            MediaLibraryPolicy.PermissionSnapshot before = snapshotPermissions(activity, signal);
            policy.completeBrowseAlbum(
                    handle,
                    parsed.albumId,
                    parsed.kind,
                    parsed.limit,
                    parsed.offset,
                    before,
                    bucketKey -> queryStoreEntries(resolver, parsed.kind, before, bucketKey, signal, handle),
                    () -> snapshotPermissions(activity, signal),
                    (kind, ids) -> areStoreRowsVisible(resolver, kind, ids, signal));
        });
    }

    private void performThumbnail(
            ExtensionHost host,
            MediaLibraryPolicy policy,
            MediaLibraryPolicy.OperationHandle handle,
            Activity activity,
            ParsedRequest parsed) {
        CancellationSignal signal = new CancellationSignal();
        handle.setCancelAction(signal::cancel);
        ContentResolver resolver = activity.getContentResolver();
        Context appContext = activity.getApplicationContext();
        executeOperation(host, policy, handle, () -> policy.completeThumbnail(
                handle,
                parsed.assetId,
                parsed.maxDimension,
                parsed.maxBytes,
                () -> snapshotPermissions(activity, signal),
                (storeRef, staged, maxDimension, maxBytes) ->
                        loadThumbnail(appContext, resolver, storeRef, staged, maxDimension, maxBytes, signal),
                () -> snapshotPermissions(activity, signal),
                storeRef -> isStoreItemVisible(resolver, storeRef, signal)));
    }

    private void performPickMedia(
            ExtensionHost host,
            MediaLibraryPolicy policy,
            MediaLibraryPolicy.OperationHandle handle,
            Activity activity,
            ParsedRequest parsed) {
        try {
            Intent pickerIntent = buildPickerIntent(activity, parsed.kind);
            host.choose(pickerIntent, uri -> {
                if (!policy.markPickerReturned(handle)) {
                    return;
                }
                if (uri == null) {
                    policy.onPickerCancelled(handle);
                    return;
                }
                CancellationSignal signal = new CancellationSignal();
                handle.setCancelAction(signal::cancel);
                executeOperation(host, policy, handle, () -> {
                    try {
                        if (!"content".equals(uri.getScheme()) || uri.getAuthority() == null
                                || uri.getAuthority().isEmpty()) {
                            policy.failOperation(handle, MediaLibraryPolicy.Outcome.failed("Selected media URI is invalid."));
                            return;
                        }
                        ContentResolver resolver = activity.getContentResolver();
                        MediaLibraryPolicy.PickedSource source = inspectPickedUri(resolver, uri, signal, handle);
                        if (!handle.isCancelled()) {
                            policy.stagePickedMedia(
                                    handle,
                                    parsed.kind,
                                    parsed.maxItems,
                                    parsed.maxItemBytes,
                                    parsed.maxTotalBytes,
                                    Collections.singletonList(source));
                        }
                    } catch (SecurityException error) {
                        policy.failOperation(handle, MediaLibraryPolicy.Outcome.denied("Access to selected media was denied."));
                    } catch (RuntimeException error) {
                        policy.failOperation(handle, MediaLibraryPolicy.Outcome.failed("Selected media could not be inspected."));
                    }
                });
            });
        } catch (RuntimeException error) {
            policy.failOperation(handle, MediaLibraryPolicy.Outcome.failed("Media picker could not be opened."));
        }
    }

    private static void executeOperation(
            ExtensionHost host,
            MediaLibraryPolicy policy,
            MediaLibraryPolicy.OperationHandle handle,
            Runnable operation) {
        try {
            host.execute(() -> {
                if (handle.isCancelled()) {
                    return;
                }
                try {
                    operation.run();
                } catch (RuntimeException error) {
                    policy.failOperation(handle, MediaLibraryPolicy.Outcome.failed("Media library operation failed."));
                }
            });
        } catch (RuntimeException error) {
            policy.failOperation(handle, MediaLibraryPolicy.Outcome.failed("Media library work could not be scheduled."));
        }
    }

    private static Intent buildPickerIntent(Activity activity, String kind) {
        if (Build.VERSION.SDK_INT >= 33) {
            Intent photoPicker = new Intent(ACTION_PICK_IMAGES);
            if (MediaLibraryPolicy.KIND_PHOTO.equals(kind)) {
                photoPicker.setType("image/*");
            } else if (MediaLibraryPolicy.KIND_VIDEO.equals(kind)) {
                photoPicker.setType("video/*");
            }
            PackageManager pm = activity.getPackageManager();
            if (pm != null && photoPicker.resolveActivity(pm) != null) {
                return photoPicker;
            }
        }
        Intent openDoc = new Intent(Intent.ACTION_OPEN_DOCUMENT)
                .addCategory(Intent.CATEGORY_OPENABLE);
        if (MediaLibraryPolicy.KIND_PHOTO.equals(kind)) {
            openDoc.setType("image/*");
            openDoc.putExtra(Intent.EXTRA_MIME_TYPES, MediaLibraryPolicy.PHOTO_MIME_ARRAY);
        } else if (MediaLibraryPolicy.KIND_VIDEO.equals(kind)) {
            openDoc.setType("video/*");
            openDoc.putExtra(Intent.EXTRA_MIME_TYPES, MediaLibraryPolicy.VIDEO_MIME_ARRAY);
        } else {
            openDoc.setType("*/*");
            openDoc.putExtra(Intent.EXTRA_MIME_TYPES, MediaLibraryPolicy.MIXED_MIME_ARRAY);
        }
        return openDoc;
    }

    private static MediaLibraryPolicy.PickedSource inspectPickedUri(
            ContentResolver resolver, Uri uri, CancellationSignal signal, MediaLibraryPolicy.OperationHandle handle) {
        if (handle.isCancelled()) {
            return null;
        }
        String mimeType = resolver.getType(uri);
        if (handle.isCancelled()) {
            return null;
        }
        String displayName = null;
        String[] projection = {OpenableColumns.DISPLAY_NAME};
        try (Cursor cursor = resolver.query(uri, projection, null, null, null, signal)) {
            if (!handle.isCancelled() && cursor != null && cursor.moveToFirst()) {
                int nameIndex = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                if (!handle.isCancelled() && nameIndex >= 0 && !cursor.isNull(nameIndex)) {
                    displayName = cursor.getString(nameIndex);
                }
            }
        }
        return new MediaLibraryPolicy.PickedSource(
                uri.toString(), displayName, mimeType, 0, 0, 0L, () -> resolver.openInputStream(uri));
    }

    private static List<MediaLibraryPolicy.StoreEntry> queryStoreEntries(
            ContentResolver resolver,
            String kind,
            MediaLibraryPolicy.PermissionSnapshot permissions,
            String bucketKey,
            CancellationSignal signal,
            MediaLibraryPolicy.OperationHandle handle) {
        List<MediaLibraryPolicy.StoreEntry> entries = new ArrayList<>();
        int remaining = MAX_SCANNED_ROWS;
        if (MediaLibraryPolicy.matchesKind(kind, MediaLibraryPolicy.KIND_PHOTO)
                && permissions.canRead(MediaLibraryPolicy.KIND_PHOTO)) {
            remaining -= queryCollection(
                    resolver,
                    MediaStore.Images.Media.EXTERNAL_CONTENT_URI,
                    false,
                    bucketKey,
                    signal,
                    handle,
                    remaining,
                    entries);
        }
        if (MediaLibraryPolicy.matchesKind(kind, MediaLibraryPolicy.KIND_VIDEO)
                && permissions.canRead(MediaLibraryPolicy.KIND_VIDEO)) {
            queryCollection(
                    resolver,
                    MediaStore.Video.Media.EXTERNAL_CONTENT_URI,
                    true,
                    bucketKey,
                    signal,
                    handle,
                    remaining,
                    entries);
        }
        return entries;
    }

    private static int queryCollection(
            ContentResolver resolver,
            Uri collectionUri,
            boolean video,
            String bucketKey,
            CancellationSignal signal,
            MediaLibraryPolicy.OperationHandle handle,
            int rowLimit,
            List<MediaLibraryPolicy.StoreEntry> out) {
        if (handle.isCancelled() || signal.isCanceled() || rowLimit <= 0) {
            return 0;
        }
        String bucketIdCol = video
                ? MediaStore.Video.VideoColumns.BUCKET_ID
                : MediaStore.Images.ImageColumns.BUCKET_ID;
        String bucketNameCol = video
                ? MediaStore.Video.VideoColumns.BUCKET_DISPLAY_NAME
                : MediaStore.Images.ImageColumns.BUCKET_DISPLAY_NAME;

        String[] projection = video
                ? new String[]{
                        MediaStore.MediaColumns._ID,
                        bucketIdCol,
                        bucketNameCol,
                        MediaStore.MediaColumns.DISPLAY_NAME,
                        MediaStore.MediaColumns.MIME_TYPE,
                        MediaStore.MediaColumns.SIZE,
                        MediaStore.MediaColumns.WIDTH,
                        MediaStore.MediaColumns.HEIGHT,
                        MediaStore.Video.VideoColumns.DURATION,
                        MediaStore.MediaColumns.DATE_ADDED,
                        MediaStore.MediaColumns.DATE_MODIFIED
                }
                : new String[]{
                        MediaStore.MediaColumns._ID,
                        bucketIdCol,
                        bucketNameCol,
                        MediaStore.MediaColumns.DISPLAY_NAME,
                        MediaStore.MediaColumns.MIME_TYPE,
                        MediaStore.MediaColumns.SIZE,
                        MediaStore.MediaColumns.WIDTH,
                        MediaStore.MediaColumns.HEIGHT,
                        MediaStore.MediaColumns.DATE_ADDED,
                        MediaStore.MediaColumns.DATE_MODIFIED
                };

        String selection = null;
        String[] selectionArgs = null;
        if (bucketKey != null) {
            if ("default".equals(bucketKey)) {
                selection = bucketIdCol + " IS NULL OR " + bucketIdCol + " = ''";
            } else {
                selection = bucketIdCol + " = ?";
                selectionArgs = new String[]{bucketKey};
            }
        }
        String sortOrder = MediaStore.MediaColumns.DATE_MODIFIED + " DESC, " + MediaStore.MediaColumns._ID + " DESC";

        int visited = 0;
        try (Cursor cursor = resolver.query(collectionUri, projection, selection, selectionArgs, sortOrder, signal)) {
            if (cursor == null) {
                return 0;
            }
            int idxId = cursor.getColumnIndex(MediaStore.MediaColumns._ID);
            int idxBucketId = cursor.getColumnIndex(bucketIdCol);
            int idxBucketName = cursor.getColumnIndex(bucketNameCol);
            int idxDisplayName = cursor.getColumnIndex(MediaStore.MediaColumns.DISPLAY_NAME);
            int idxMime = cursor.getColumnIndex(MediaStore.MediaColumns.MIME_TYPE);
            int idxSize = cursor.getColumnIndex(MediaStore.MediaColumns.SIZE);
            int idxWidth = cursor.getColumnIndex(MediaStore.MediaColumns.WIDTH);
            int idxHeight = cursor.getColumnIndex(MediaStore.MediaColumns.HEIGHT);
            int idxDuration = video ? cursor.getColumnIndex(MediaStore.Video.VideoColumns.DURATION) : -1;
            int idxDateAdded = cursor.getColumnIndex(MediaStore.MediaColumns.DATE_ADDED);
            int idxDateModified = cursor.getColumnIndex(MediaStore.MediaColumns.DATE_MODIFIED);

            while (visited < rowLimit && !handle.isCancelled() && !signal.isCanceled() && cursor.moveToNext()) {
                visited++;
                if (handle.isCancelled() || signal.isCanceled()) {
                    break;
                }
                if (idxId < 0 || cursor.isNull(idxId)) {
                    continue;
                }
                String rowKey = Long.toString(cursor.getLong(idxId));
                String rowBucketId = readString(cursor, idxBucketId);
                String rowBucketTitle = readString(cursor, idxBucketName);
                String displayName = readString(cursor, idxDisplayName);
                String mimeType = readString(cursor, idxMime);
                long size = readLong(cursor, idxSize);
                int width = readInt(cursor, idxWidth);
                int height = readInt(cursor, idxHeight);
                long duration = video ? readLong(cursor, idxDuration) : 0L;
                long dateAddedSec = readLong(cursor, idxDateAdded);
                long dateModifiedSec = readLong(cursor, idxDateModified);
                long createdAtMillis = dateAddedSec > 0
                        ? dateAddedSec * 1000L
                        : (dateModifiedSec > 0 ? dateModifiedSec * 1000L : 0L);

                out.add(new MediaLibraryPolicy.StoreEntry(
                        rowKey,
                        rowBucketId,
                        rowBucketTitle,
                        displayName,
                        mimeType,
                        size,
                        width,
                        height,
                        duration,
                        dateModifiedSec,
                        createdAtMillis));
            }
        }
        return visited;
    }

    private static boolean isStoreItemVisible(
            ContentResolver resolver, MediaLibraryPolicy.StoreItemRef storeRef, CancellationSignal signal) {
        if (Thread.currentThread().isInterrupted() || signal.isCanceled()) {
            return false;
        }
        Uri uri = storeItemUri(storeRef);
        String id = MediaStore.MediaColumns._ID;
        try (Cursor cursor = resolver.query(uri, new String[]{id}, null, null, null, signal)) {
            if (cursor == null || signal.isCanceled() || !cursor.moveToFirst()) {
                return false;
            }
            int index = cursor.getColumnIndex(id);
            return index >= 0 && !cursor.isNull(index) && storeRef.rowKey.equals(Long.toString(cursor.getLong(index)));
        }
    }

    private static boolean areStoreRowsVisible(
            ContentResolver resolver, String kind, Set<String> rowKeys, CancellationSignal signal) {
        String id = MediaStore.MediaColumns._ID;
        Iterator<String> rows = rowKeys.iterator();
        while (rows.hasNext()) {
            if (Thread.currentThread().isInterrupted() || signal.isCanceled()) {
                return false;
            }
            List<String> batch = new ArrayList<>();
            StringBuilder selection = new StringBuilder(id).append(" IN (");
            while (rows.hasNext() && batch.size() < MAX_VISIBILITY_QUERY_IDS) {
                if (!batch.isEmpty()) {
                    selection.append(',');
                }
                selection.append('?');
                batch.add(rows.next());
            }
            selection.append(')');
            Set<String> missing = new HashSet<>(batch);
            try (Cursor cursor = resolver.query(storeCollectionUri(kind), new String[]{id}, selection.toString(),
                    batch.toArray(new String[0]), null, signal)) {
                if (cursor == null) {
                    return false;
                }
                int index = cursor.getColumnIndex(id);
                for (int i = 0; i < batch.size() && index >= 0 && cursor.moveToNext(); i++) {
                    if (!cursor.isNull(index)) {
                        missing.remove(Long.toString(cursor.getLong(index)));
                    }
                }
            }
            if (!missing.isEmpty() || signal.isCanceled()) {
                return false;
            }
        }
        return true;
    }

    private static Uri storeCollectionUri(String kind) {
        return MediaLibraryPolicy.KIND_VIDEO.equals(kind)
                ? MediaStore.Video.Media.EXTERNAL_CONTENT_URI
                : MediaStore.Images.Media.EXTERNAL_CONTENT_URI;
    }

    private static Uri storeItemUri(MediaLibraryPolicy.StoreItemRef storeRef) {
        return ContentUris.withAppendedId(storeCollectionUri(storeRef.kind), Long.parseLong(storeRef.rowKey));
    }

    private static MediaLibraryPolicy.ThumbnailData loadThumbnail(
            Context appContext,
            ContentResolver resolver,
            MediaLibraryPolicy.StoreItemRef storeRef,
            MediaLibraryPolicy.StagedAsset staged,
            int maxDimension,
            int maxBytes,
            CancellationSignal signal) throws IOException {
        if (signal.isCanceled()) {
            throw new OperationCanceledException();
        }
        Bitmap bitmap = null;
        try {
            if (staged != null) {
                bitmap = decodeStagedBitmap(staged, maxDimension);
            } else if (storeRef != null) {
                bitmap = decodeStoreBitmap(appContext, resolver, storeRef, maxDimension, signal);
            }
            if (bitmap == null) {
                throw new IOException("Thumbnail decode failed");
            }
            return compressBoundedThumbnail(bitmap, maxDimension, maxBytes);
        } finally {
            if (bitmap != null && !bitmap.isRecycled()) {
                bitmap.recycle();
            }
        }
    }

    private static Bitmap decodeStagedBitmap(MediaLibraryPolicy.StagedAsset staged, int maxDimension) throws IOException {
        if (staged.file == null || !staged.file.isFile()) {
            throw new IOException("Staged file missing");
        }
        if (MediaLibraryPolicy.KIND_VIDEO.equals(staged.kind)) {
            MediaMetadataRetriever retriever = new MediaMetadataRetriever();
            try {
                retriever.setDataSource(staged.file.getPath());
                return retriever.getFrameAtTime(0L);
            } finally {
                try {
                    retriever.release();
                } catch (RuntimeException ignored) {
                    // Best-effort cleanup.
                }
            }
        }
        BitmapFactory.Options bounds = new BitmapFactory.Options();
        bounds.inJustDecodeBounds = true;
        BitmapFactory.decodeFile(staged.file.getPath(), bounds);
        int width = bounds.outWidth;
        int height = bounds.outHeight;
        if (width < 1 || height < 1 || (long) width * height > MAX_SOURCE_PIXELS) {
            throw new IOException("Invalid image dimensions");
        }
        BitmapFactory.Options opts = new BitmapFactory.Options();
        opts.inSampleSize = computeSampleSize(width, height, maxDimension);
        opts.inPreferredConfig = Bitmap.Config.ARGB_8888;
        return BitmapFactory.decodeFile(staged.file.getPath(), opts);
    }

    private static Bitmap decodeStoreBitmap(
            Context appContext,
            ContentResolver resolver,
            MediaLibraryPolicy.StoreItemRef storeRef,
            int maxDimension,
            CancellationSignal signal) throws IOException {
        Uri itemUri = storeItemUri(storeRef);

        if (Build.VERSION.SDK_INT >= 29) {
            Bitmap loaded = resolver.loadThumbnail(itemUri, new Size(maxDimension, maxDimension), signal);
            if (loaded != null) {
                return loaded;
            }
        }
        if (MediaLibraryPolicy.KIND_VIDEO.equals(storeRef.kind)) {
            MediaMetadataRetriever retriever = new MediaMetadataRetriever();
            try {
                retriever.setDataSource(appContext, itemUri);
                return retriever.getFrameAtTime(0L);
            } finally {
                try {
                    retriever.release();
                } catch (RuntimeException ignored) {
                    // Best-effort cleanup.
                }
            }
        }
        byte[] rawBytes;
        try (InputStream in = resolver.openInputStream(itemUri)) {
            if (in == null) {
                throw new IOException("Media item stream unavailable");
            }
            rawBytes = readBoundedBytes(in, MAX_THUMBNAIL_SOURCE_BYTES);
        }
        BitmapFactory.Options bounds = new BitmapFactory.Options();
        bounds.inJustDecodeBounds = true;
        BitmapFactory.decodeByteArray(rawBytes, 0, rawBytes.length, bounds);
        int width = bounds.outWidth;
        int height = bounds.outHeight;
        if (width < 1 || height < 1 || (long) width * height > MAX_SOURCE_PIXELS) {
            throw new IOException("Invalid image dimensions");
        }
        BitmapFactory.Options opts = new BitmapFactory.Options();
        opts.inSampleSize = computeSampleSize(width, height, maxDimension);
        opts.inPreferredConfig = Bitmap.Config.ARGB_8888;
        return BitmapFactory.decodeByteArray(rawBytes, 0, rawBytes.length, opts);
    }

    private static MediaLibraryPolicy.ThumbnailData compressBoundedThumbnail(
            Bitmap source,
            int maxDimension,
            int maxBytes) throws IOException {
        Bitmap current = scaleToFit(source, maxDimension);
        try {
            for (int scaleAttempt = 0; scaleAttempt < 4; scaleAttempt++) {
                int w = current.getWidth();
                int h = current.getHeight();
                for (int quality : JPEG_QUALITIES) {
                    ByteArrayOutputStream out = new ByteArrayOutputStream();
                    if (!current.compress(Bitmap.CompressFormat.JPEG, quality, out)) {
                        throw new IOException("JPEG compression failed");
                    }
                    byte[] bytes = out.toByteArray();
                    if (bytes.length >= 1 && bytes.length <= maxBytes) {
                        return new MediaLibraryPolicy.ThumbnailData("image/jpeg", w, h, bytes);
                    }
                }
                int nextW = Math.max(1, w / 2);
                int nextH = Math.max(1, h / 2);
                if (nextW == w && nextH == h) {
                    break;
                }
                Bitmap smaller = Bitmap.createScaledBitmap(current, nextW, nextH, true);
                if (current != source) {
                    current.recycle();
                }
                current = smaller;
            }
            throw new IOException("Thumbnail exceeds maxBytes");
        } finally {
            if (current != source && current != null && !current.isRecycled()) {
                current.recycle();
            }
        }
    }

    private static Bitmap scaleToFit(Bitmap source, int maxDimension) {
        int width = source.getWidth();
        int height = source.getHeight();
        if (width <= maxDimension && height <= maxDimension) {
            return source;
        }
        double ratio = Math.min((double) maxDimension / width, (double) maxDimension / height);
        int targetW = Math.max(1, Math.min(maxDimension, (int) Math.round(width * ratio)));
        int targetH = Math.max(1, Math.min(maxDimension, (int) Math.round(height * ratio)));
        return Bitmap.createScaledBitmap(source, targetW, targetH, true);
    }

    private static int computeSampleSize(int width, int height, int maxDimension) {
        int sample = 1;
        while ((Math.max(width, height) + (long) sample - 1L) / sample > maxDimension * 2L) {
            sample *= 2;
        }
        return sample;
    }

    private static byte[] readBoundedBytes(InputStream in, int maxBytes) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buffer = new byte[16384];
        int total = 0;
        int read;
        while ((read = in.read(buffer)) != -1) {
            if (read == 0) {
                continue;
            }
            if (total > maxBytes - read) {
                throw new IOException("Source exceeds byte limit");
            }
            out.write(buffer, 0, read);
            total += read;
        }
        return out.toByteArray();
    }

    private static String readString(Cursor cursor, int index) {
        if (index < 0 || cursor.isNull(index)) {
            return null;
        }
        return cursor.getString(index);
    }

    private static long readLong(Cursor cursor, int index) {
        if (index < 0 || cursor.isNull(index)) {
            return 0L;
        }
        return cursor.getLong(index);
    }

    private static int readInt(Cursor cursor, int index) {
        if (index < 0 || cursor.isNull(index)) {
            return 0;
        }
        return cursor.getInt(index);
    }

    @SuppressWarnings("deprecation")
    private static MediaLibraryPolicy.PermissionSnapshot snapshotPermissions(Activity activity, CancellationSignal signal) {
        boolean resolverOk = isContentResolverAvailable(activity);
        if (!resolverOk) {
            return new MediaLibraryPolicy.PermissionSnapshot(
                    Build.VERSION.SDK_INT, false,
                    false, false, false,
                    false, false, false,
                    false, false, false,
                    false, false, false);
        }
        Set<String> declared = new HashSet<>();
        PackageManager pm = activity.getPackageManager();
        if (pm != null) {
            try {
                PackageInfo info = pm.getPackageInfo(activity.getPackageName(), PackageManager.GET_PERMISSIONS);
                if (info != null && info.requestedPermissions != null) {
                    Collections.addAll(declared, info.requestedPermissions);
                }
            } catch (Exception ignored) {
                // Treat undeclared on lookup failure.
            }
        }
        boolean grantedImages = hasPermission(activity, MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);
        boolean grantedVideo = hasPermission(activity, MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO);
        boolean grantedUserSelected = Build.VERSION.SDK_INT >= 34
                && hasPermission(activity, MediaLibraryPolicy.PERM_READ_MEDIA_VISUAL_USER_SELECTED);
        boolean selectedImages = grantedUserSelected && !grantedImages
                && hasSelectedRows(activity, MediaLibraryPolicy.KIND_PHOTO, signal);
        boolean selectedVideo = grantedUserSelected && !grantedVideo
                && hasSelectedRows(activity, MediaLibraryPolicy.KIND_VIDEO, signal);
        boolean grantedExternal = hasPermission(activity, Manifest.permission.READ_EXTERNAL_STORAGE);

        boolean rationaleImages = showRationale(activity, MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);
        boolean rationaleVideo = showRationale(activity, MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO);
        boolean rationaleExternal = showRationale(activity, Manifest.permission.READ_EXTERNAL_STORAGE);

        return new MediaLibraryPolicy.PermissionSnapshot(
                Build.VERSION.SDK_INT,
                true,
                declared.contains(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES),
                grantedImages,
                rationaleImages,
                declared.contains(MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO),
                grantedVideo,
                rationaleVideo,
                declared.contains(MediaLibraryPolicy.PERM_READ_MEDIA_VISUAL_USER_SELECTED),
                selectedImages,
                selectedVideo,
                declared.contains(Manifest.permission.READ_EXTERNAL_STORAGE),
                grantedExternal,
                rationaleExternal);
    }

    private static boolean hasSelectedRows(Activity activity, String kind, CancellationSignal signal) {
        if (signal.isCanceled()) {
            return false;
        }
        // The shared grant carries no media kind. App-owned rows are visible even without it.
        // Android can restrict an owner predicate to app-owned rows, so inspect the projection.
        String owner = MediaStore.MediaColumns.OWNER_PACKAGE_NAME;
        Bundle query = new Bundle();
        query.putInt(ContentResolver.QUERY_ARG_LIMIT, MAX_SCANNED_ROWS);
        String packageName = activity.getPackageName();
        try (Cursor cursor = activity.getContentResolver().query(storeCollectionUri(kind), new String[]{owner}, query, signal)) {
            if (cursor == null) {
                return false;
            }
            int index = cursor.getColumnIndex(owner);
            for (int i = 0; i < MAX_SCANNED_ROWS && index >= 0 && !signal.isCanceled() && cursor.moveToNext(); i++) {
                if (!packageName.equals(cursor.getString(index))) {
                    return true;
                }
            }
            return false;
        } catch (RuntimeException error) {
            return false;
        }
    }

    private static boolean hasPermission(Activity activity, String permission) {
        try {
            return activity.checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED;
        } catch (RuntimeException error) {
            return false;
        }
    }

    private static boolean showRationale(Activity activity, String permission) {
        try {
            return activity.shouldShowRequestPermissionRationale(permission);
        } catch (RuntimeException error) {
            return false;
        }
    }

    private static boolean isContentResolverAvailable(Activity activity) {
        return activity != null && activity.getContentResolver() != null;
    }

    private static void ensureLifecycleRegistered(Activity activity) {
        if (activity == null) {
            return;
        }
        Application application = activity.getApplication();
        if (application == null) {
            return;
        }
        synchronized (PROCESS_LOCK) {
            if (REGISTERED_APPS.containsKey(application)) {
                return;
            }
            Application.ActivityLifecycleCallbacks callbacks = new Application.ActivityLifecycleCallbacks() {
                @Override
                public void onActivityCreated(Activity a, Bundle savedInstanceState) {
                    synchronized (PROCESS_LOCK) {
                        ACTIVITY_STATES.put(a, LifecycleState.CREATED);
                    }
                }

                @Override
                public void onActivityStarted(Activity a) {
                    synchronized (PROCESS_LOCK) {
                        ACTIVITY_STATES.put(a, LifecycleState.STARTED);
                    }
                }

                @Override
                public void onActivityResumed(Activity a) {
                    MediaLibraryPolicy policy;
                    synchronized (PROCESS_LOCK) {
                        ACTIVITY_STATES.put(a, LifecycleState.RESUMED);
                        policy = sharedPolicy;
                    }
                    if (policy != null) {
                        policy.onOwnerResumed(a);
                    }
                }

                @Override
                public void onActivityPaused(Activity a) {
                    MediaLibraryPolicy policy;
                    synchronized (PROCESS_LOCK) {
                        ACTIVITY_STATES.put(a, LifecycleState.PAUSED);
                        policy = sharedPolicy;
                    }
                    if (policy != null) {
                        policy.pauseOwner(a);
                    }
                }

                @Override
                public void onActivityStopped(Activity a) {
                    MediaLibraryPolicy policy;
                    synchronized (PROCESS_LOCK) {
                        ACTIVITY_STATES.put(a, LifecycleState.STOPPED);
                        policy = sharedPolicy;
                    }
                    if (policy != null) {
                        policy.stopOwner(a);
                    }
                }

                @Override
                public void onActivitySaveInstanceState(Activity a, Bundle outState) {}

                @Override
                public void onActivityDestroyed(Activity a) {
                    MediaLibraryPolicy policy;
                    synchronized (PROCESS_LOCK) {
                        ACTIVITY_STATES.remove(a);
                        policy = sharedPolicy;
                    }
                    if (policy != null) {
                        policy.destroyOwner(a);
                    }
                }
            };
            application.registerActivityLifecycleCallbacks(callbacks);
            REGISTERED_APPS.put(application, callbacks);
        }
    }

    private static boolean isActivityResumed(Activity activity) {
        if (activity == null || activity.isFinishing() || activity.isDestroyed()) {
            return false;
        }
        LifecycleState state;
        synchronized (PROCESS_LOCK) {
            state = ACTIVITY_STATES.get(activity);
        }
        if (state != null) {
            return state == LifecycleState.RESUMED;
        }
        return activity.hasWindowFocus();
    }

    private static MediaLibraryPolicy policyFor(Activity activity) {
        Context appContext = activity.getApplicationContext();
        File cacheDir = appContext != null ? appContext.getCacheDir() : activity.getCacheDir();
        File stagingDir = new File(cacheDir != null ? cacheDir : new File("."), "gofastr-medialibrary");
        synchronized (PROCESS_LOCK) {
            if (sharedPolicy == null || sharedPolicy.isDisposed()
                    || sharedStagingDir == null || !sharedStagingDir.equals(stagingDir)) {
                sharedStagingDir = stagingDir;
                sharedPolicy = new MediaLibraryPolicy(stagingDir);
                sharedPolicy.cleanStagingDirectory();
            }
            return sharedPolicy;
        }
    }

    private static JSONObject encodeOutcome(MediaLibraryPolicy.Outcome outcome) {
        JSONObject out = new JSONObject();
        try {
            if (outcome == null) {
                out.put("status", "failed");
                out.put("message", "Media library operation failed.");
                return out;
            }
            out.put("status", outcome.status);
            if (!"completed".equals(outcome.status)) {
                if (outcome.message != null && !outcome.message.isEmpty()) {
                    out.put("message", outcome.message);
                }
                return out;
            }
            JSONObject result = new JSONObject();
            result.put("operation", outcome.operation);
            if (MediaLibraryPolicy.OP_ACCESS_STATUS.equals(outcome.operation)) {
                result.put("access", outcome.access);
            } else if (MediaLibraryPolicy.OP_LIST_ALBUMS.equals(outcome.operation)) {
                result.put("access", outcome.access);
                JSONArray albums = new JSONArray();
                if (outcome.albums != null) {
                    for (MediaLibraryPolicy.Album album : outcome.albums) {
                        JSONObject item = new JSONObject();
                        item.put("id", album.id);
                        item.put("title", album.title);
                        item.put("itemCount", album.itemCount);
                        item.put("kind", album.kind);
                        albums.put(item);
                    }
                }
                result.put("albums", albums);
            } else if (MediaLibraryPolicy.OP_BROWSE_ALBUM.equals(outcome.operation)) {
                result.put("access", outcome.access);
                result.put("items", encodeItems(outcome.items));
                if (outcome.hasMore) {
                    result.put("hasMore", true);
                }
            } else if (MediaLibraryPolicy.OP_THUMBNAIL.equals(outcome.operation)) {
                JSONObject thumb = new JSONObject();
                thumb.put("assetId", outcome.thumbnail.assetId);
                thumb.put("mediaType", outcome.thumbnail.mediaType);
                thumb.put("width", outcome.thumbnail.width);
                thumb.put("height", outcome.thumbnail.height);
                thumb.put("sizeBytes", outcome.thumbnail.bytes.length);
                thumb.put("dataBase64", Base64.encodeToString(outcome.thumbnail.bytes, Base64.NO_WRAP));
                result.put("thumbnail", thumb);
            } else if (MediaLibraryPolicy.OP_PICK_MEDIA.equals(outcome.operation)) {
                result.put("items", encodeItems(outcome.items));
            } else if (MediaLibraryPolicy.OP_RELEASE.equals(outcome.operation)) {
                result.put("released", outcome.released);
            }
            out.put("result", result);
            return out;
        } catch (JSONException error) {
            JSONObject fallback = new JSONObject();
            try {
                fallback.put("status", "failed");
                fallback.put("message", "Media library result encoding failed.");
            } catch (JSONException ignored) {
                // Never thrown for literal keys/strings.
            }
            return fallback;
        }
    }

    private static JSONArray encodeItems(List<MediaLibraryPolicy.MediaItem> items) throws JSONException {
        JSONArray array = new JSONArray();
        if (items != null) {
            for (MediaLibraryPolicy.MediaItem item : items) {
                JSONObject obj = new JSONObject();
                obj.put("id", item.id);
                obj.put("name", item.name);
                obj.put("kind", item.kind);
                obj.put("mediaType", item.mediaType);
                obj.put("sizeBytes", item.sizeBytes);
                if (item.width > 0) {
                    obj.put("width", item.width);
                }
                if (item.height > 0) {
                    obj.put("height", item.height);
                }
                if (item.durationMillis > 0L) {
                    obj.put("durationMillis", item.durationMillis);
                }
                if (item.createdAtMillis > 0L) {
                    obj.put("createdAtMillis", item.createdAtMillis);
                }
                array.put(obj);
            }
        }
        return array;
    }

    private static ParsedRequest parseRequest(JSONObject request) throws JSONException {
        if (request == null) {
            throw new IllegalArgumentException("request is required");
        }
        String operation = requireString(request, "operation");
        Set<String> allowed = ALLOWED_REQUEST_KEYS.get(operation);
        if (allowed == null) {
            throw new IllegalArgumentException("unsupported operation");
        }
        Iterator<String> keys = request.keys();
        while (keys.hasNext()) {
            String key = keys.next();
            if (!allowed.contains(key)) {
                throw new IllegalArgumentException("forbidden key");
            }
        }

        switch (operation) {
            case MediaLibraryPolicy.OP_ACCESS_STATUS: {
                String kind = requireString(request, "kind");
                if (!MediaLibraryPolicy.isValidKind(kind)) {
                    throw new IllegalArgumentException("invalid kind");
                }
                return new ParsedRequest(operation, kind, 0, 0L, 0L, 0, "", 0, 0, "", 0, 0);
            }
            case MediaLibraryPolicy.OP_LIST_ALBUMS: {
                String kind = requireString(request, "kind");
                int maxAlbums = requireInt(request, "maxAlbums");
                if (!MediaLibraryPolicy.isValidKind(kind)
                        || maxAlbums < 1 || maxAlbums > MediaLibraryPolicy.MAX_ALBUMS) {
                    throw new IllegalArgumentException("invalid list-albums");
                }
                return new ParsedRequest(operation, kind, 0, 0L, 0L, maxAlbums, "", 0, 0, "", 0, 0);
            }
            case MediaLibraryPolicy.OP_BROWSE_ALBUM: {
                String albumId = requireString(request, "albumId");
                String kind = requireString(request, "kind");
                int limit = requireInt(request, "limit");
                int offset = request.has("offset") ? requireInt(request, "offset") : 0;
                if (!MediaLibraryPolicy.isValidAlbumId(albumId)
                        || !MediaLibraryPolicy.isValidKind(kind)
                        || limit < 1 || limit > MediaLibraryPolicy.MAX_PAGE_SIZE
                        || offset < 0 || offset > MediaLibraryPolicy.MAX_OFFSET) {
                    throw new IllegalArgumentException("invalid browse-album");
                }
                return new ParsedRequest(operation, kind, 0, 0L, 0L, 0, albumId, limit, offset, "", 0, 0);
            }
            case MediaLibraryPolicy.OP_THUMBNAIL: {
                String assetId = requireString(request, "assetId");
                int maxDimension = requireInt(request, "maxDimension");
                int maxBytes = requireInt(request, "maxBytes");
                if (!MediaLibraryPolicy.isValidAssetId(assetId)
                        || maxDimension < MediaLibraryPolicy.MIN_THUMBNAIL_DIMENSION
                        || maxDimension > MediaLibraryPolicy.MAX_THUMBNAIL_DIMENSION
                        || maxBytes < 1 || maxBytes > MediaLibraryPolicy.MAX_THUMBNAIL_BYTES) {
                    throw new IllegalArgumentException("invalid thumbnail");
                }
                return new ParsedRequest(operation, "", 0, 0L, 0L, 0, "", 0, 0, assetId, maxDimension, maxBytes);
            }
            case MediaLibraryPolicy.OP_PICK_MEDIA: {
                String kind = requireString(request, "kind");
                int maxItems = requireInt(request, "maxItems");
                long maxItemBytes = requireLong(request, "maxItemBytes");
                long maxTotalBytes = requireLong(request, "maxTotalBytes");
                if (!MediaLibraryPolicy.isValidKind(kind)
                        || maxItems < 1 || maxItems > MediaLibraryPolicy.MAX_ITEMS
                        || maxItemBytes < 1L || maxItemBytes > MediaLibraryPolicy.MAX_ITEM_BYTES
                        || maxTotalBytes < maxItemBytes || maxTotalBytes > MediaLibraryPolicy.MAX_TOTAL_BYTES) {
                    throw new IllegalArgumentException("invalid pick-media");
                }
                return new ParsedRequest(operation, kind, maxItems, maxItemBytes, maxTotalBytes, 0, "", 0, 0, "", 0, 0);
            }
            case MediaLibraryPolicy.OP_RELEASE: {
                String assetId = "";
                if (request.has("assetId")) {
                    assetId = requireString(request, "assetId");
                    if (!assetId.isEmpty() && !MediaLibraryPolicy.isValidAssetId(assetId)) {
                        throw new IllegalArgumentException("invalid release assetId");
                    }
                }
                return new ParsedRequest(operation, "", 0, 0L, 0L, 0, "", 0, 0, assetId, 0, 0);
            }
            default:
                throw new IllegalArgumentException("unsupported operation");
        }
    }

    private static String requireString(JSONObject obj, String key) throws JSONException {
        if (!obj.has(key)) {
            throw new IllegalArgumentException("missing " + key);
        }
        Object raw = obj.get(key);
        if (!(raw instanceof String)) {
            throw new IllegalArgumentException("expected string for " + key);
        }
        return (String) raw;
    }

    private static int requireInt(JSONObject obj, String key) throws JSONException {
        long value = requireLong(obj, key);
        if (value < Integer.MIN_VALUE || value > Integer.MAX_VALUE) {
            throw new IllegalArgumentException("int overflow for " + key);
        }
        return (int) value;
    }

    private static long requireLong(JSONObject obj, String key) throws JSONException {
        if (!obj.has(key)) {
            throw new IllegalArgumentException("missing " + key);
        }
        Object raw = obj.get(key);
        if (raw instanceof Integer || raw instanceof Long) {
            return ((Number) raw).longValue();
        }
        throw new IllegalArgumentException("expected integer for " + key);
    }

    private static Set<String> setOf(String... values) {
        return Collections.unmodifiableSet(new HashSet<>(Arrays.asList(values)));
    }

    private static final class ParsedRequest {
        final String operation;
        final String kind;
        final int maxItems;
        final long maxItemBytes;
        final long maxTotalBytes;
        final int maxAlbums;
        final String albumId;
        final int limit;
        final int offset;
        final String assetId;
        final int maxDimension;
        final int maxBytes;

        ParsedRequest(
                String operation,
                String kind,
                int maxItems,
                long maxItemBytes,
                long maxTotalBytes,
                int maxAlbums,
                String albumId,
                int limit,
                int offset,
                String assetId,
                int maxDimension,
                int maxBytes) {
            this.operation = operation;
            this.kind = kind;
            this.maxItems = maxItems;
            this.maxItemBytes = maxItemBytes;
            this.maxTotalBytes = maxTotalBytes;
            this.maxAlbums = maxAlbums;
            this.albumId = albumId;
            this.limit = limit;
            this.offset = offset;
            this.assetId = assetId;
            this.maxDimension = maxDimension;
            this.maxBytes = maxBytes;
        }
    }
}
