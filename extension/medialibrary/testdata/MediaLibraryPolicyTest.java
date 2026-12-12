package dev.gofastr.nativeui;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;

/**
 * Pure-JDK verification harness for unmodified MediaLibraryPolicy.java.
 */
public final class MediaLibraryPolicyTest {
    private static final byte[] FIXED_KEY = "0123456789abcdef0123456789abcdef".getBytes(StandardCharsets.UTF_8);
    private static final byte[] SAMPLE_JPEG = new byte[]{
            (byte) 0xff, (byte) 0xd8, (byte) 0xff, (byte) 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, (byte) 0xff, (byte) 0xd9
    };

    public static void main(String[] args) throws Exception {
        testAccessStatusClassification();
        testAlbumsAndPaginatedItems();
        testOpaqueIdIsolationAndTraversalRefusal();
        testThumbnailForStoreAndStagedAssets();
        testStagingBoundsAndRollback();
        testBusyGuardAndLifecycleCancellation();
        testPathFreeIoErrorSanitization();
        System.out.println("MediaLibraryPolicyTest: all checks passed");
    }

    private static MediaLibraryPolicy newPolicy(String prefix) throws IOException {
        File dir = Files.createTempDirectory(prefix).toFile();
        dir.deleteOnExit();
        return new MediaLibraryPolicy(dir, FIXED_KEY);
    }

    private static MediaLibraryPolicy.PermissionSnapshot fullGrant(int sdkInt) {
        return new MediaLibraryPolicy.PermissionSnapshot(
                sdkInt, true,
                true, true, false,
                true, true, false,
                true, false, false,
                true, true, false);
    }

    private static MediaLibraryPolicy.PermissionSnapshot partialGrant34() {
        return new MediaLibraryPolicy.PermissionSnapshot(
                34, true,
                true, false, false,
                true, false, false,
                true, true, false,
                false, false, false);
    }

    private static MediaLibraryPolicy.PermissionSnapshot noGrant(int sdkInt, boolean rationale) {
        return new MediaLibraryPolicy.PermissionSnapshot(
                sdkInt, true,
                true, false, rationale,
                true, false, rationale,
                true, false, false,
                true, false, rationale);
    }

    private static void testAccessStatusClassification() throws Exception {
        MediaLibraryPolicy policy = newPolicy("ml-access-");
        assertEq("none", policy.classifyAccess("photo", noGrant(34, false)), "api34 initial none");
        assertEq("partial", policy.classifyAccess("photo", partialGrant34()), "api34 partial");
        assertEq("denied", policy.classifyAccess("photo", noGrant(34, false)), "api34 revoked becomes denied");
        assertEq("full", policy.classifyAccess("mixed", fullGrant(34)), "api34 full mixed");
        assertEq("full", policy.classifyAccess("photo", fullGrant(33)), "api33 full photo");
        assertEq("full", policy.classifyAccess("mixed", fullGrant(29)), "api29 full external");
        assertEq("unavailable", policy.classifyAccess("photo", new MediaLibraryPolicy.PermissionSnapshot(
                34, false, false, false, false, false, false, false, false, false, false, false, false, false)), "no resolver");

        MediaLibraryPolicy prompted = newPolicy("ml-prompt-");
        assertEq("none", prompted.classifyAccess("video", noGrant(34, false)), "before prompt");
        prompted.recordPermissionPrompted(new String[]{MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO});
        assertEq("denied", prompted.classifyAccess("video", noGrant(34, false)), "after prompt denial");
    }

    private static void testAlbumsAndPaginatedItems() throws Exception {
        MediaLibraryPolicy policy = newPolicy("ml-albums-");
        List<MediaLibraryPolicy.StoreEntry> store = Arrays.asList(
                new MediaLibraryPolicy.StoreEntry("101", "bucket-cam", "Camera", "a.jpg", "image/jpg", 1000, 1200, 900, 0, 200, 200000L),
                new MediaLibraryPolicy.StoreEntry("102", "bucket-cam", "Camera", "b.mp4", "video/mp4", 4000, 1920, 1080, 3500, 300, 300000L),
                new MediaLibraryPolicy.StoreEntry("103", "bucket-cam", "Camera", "c.png", "image/png", 2000, 800, 600, 0, 100, 100000L),
                new MediaLibraryPolicy.StoreEntry("104", "bucket-cam", "Camera", "bad.gif", "image/gif", 500, 100, 100, 0, 400, 400000L),
                new MediaLibraryPolicy.StoreEntry("201", "bucket-ss", "../Screenshots/2026", "shot.webp", "image/webp", 1500, 1080, 2400, 0, 150, 150000L)
        );

        MediaLibraryPolicy.Outcome[] albumsOut = new MediaLibraryPolicy.Outcome[1];
        MediaLibraryPolicy.OperationHandle h1 = policy.beginOperation("list-albums", false, o -> albumsOut[0] = o);
        policy.completeListAlbums(h1, "mixed", 2, fullGrant(34), () -> store, () -> fullGrant(34), null);

        assertEq("completed", albumsOut[0].status, "albums completed");
        assertEq("full", albumsOut[0].access, "albums access");
        assertEq(2, albumsOut[0].albums.size(), "albums count");
        MediaLibraryPolicy.Album cam = albumsOut[0].albums.get(0);
        assertEq("Camera", cam.title, "camera first by count");
        assertEq(3, cam.itemCount, "disallowed gif excluded");
        assertEq("mixed", cam.kind, "camera mixed kind");
        assertTrue(MediaLibraryPolicy.isValidAlbumId(cam.id), "opaque album id");
        assertTrue(!cam.id.contains("bucket-cam"), "no raw bucket key in album id");

        MediaLibraryPolicy.Album ss = albumsOut[0].albums.get(1);
        assertTrue(!ss.title.contains("..") && !ss.title.contains("/"), "sanitized album title: " + ss.title);

        // Page 1 (limit 2, offset 0)
        MediaLibraryPolicy.Outcome[] page1 = new MediaLibraryPolicy.Outcome[1];
        MediaLibraryPolicy.OperationHandle h2 = policy.beginOperation("browse-album", false, o -> page1[0] = o);
        policy.completeBrowseAlbum(h2, cam.id, "mixed", 2, 0, fullGrant(34), bucket -> {
            assertEq("bucket-cam", bucket, "bucket mapping resolved");
            return store.subList(0, 4);
        }, () -> fullGrant(34), null);

        assertEq("completed", page1[0].status, "page1 completed");
        assertEq(2, page1[0].items.size(), "page1 size");
        assertTrue(page1[0].hasMore, "page1 hasMore");
        assertEq("b.mp4", page1[0].items.get(0).name, "newest first");
        assertEq(3500L, page1[0].items.get(0).durationMillis, "video duration preserved");
        assertEq(300000L, page1[0].items.get(0).createdAtMillis, "created timestamp preserved");
        assertEq("image/jpeg", page1[0].items.get(1).mediaType, "image/jpg normalized to image/jpeg");
        assertTrue(MediaLibraryPolicy.isValidAssetId(page1[0].items.get(0).id), "opaque item id");

        // Page 2 (limit 2, offset 2)
        MediaLibraryPolicy.Outcome[] page2 = new MediaLibraryPolicy.Outcome[1];
        MediaLibraryPolicy.OperationHandle h3 = policy.beginOperation("browse-album", false, o -> page2[0] = o);
        policy.completeBrowseAlbum(h3, cam.id, "mixed", 2, 2, fullGrant(34), bucket -> store.subList(0, 4), () -> fullGrant(34), null);
        assertEq("completed", page2[0].status, "page2 completed");
        assertEq(1, page2[0].items.size(), "page2 size");
        assertTrue(!page2[0].hasMore, "page2 no more");
        assertEq("c.png", page2[0].items.get(0).name, "oldest last");
    }

    private static void testOpaqueIdIsolationAndTraversalRefusal() throws Exception {
        MediaLibraryPolicy policy = newPolicy("ml-iso-");
        MediaLibraryPolicy.Outcome[] out = new MediaLibraryPolicy.Outcome[1];

        // Traversal albumId refused before query runs
        AtomicBoolean queried = new AtomicBoolean(false);
        MediaLibraryPolicy.OperationHandle h1 = policy.beginOperation("browse-album", false, o -> out[0] = o);
        policy.completeBrowseAlbum(h1, "../etc/passwd", "photo", 10, 0, fullGrant(34), b -> {
            queried.set(true);
            return Collections.emptyList();
        }, null, null);
        assertEq("failed", out[0].status, "traversal albumId rejected");
        assertTrue(!queried.get(), "query must not run for traversal albumId");

        // Well-formed but unknown albumId refused before query runs
        MediaLibraryPolicy.OperationHandle h2 = policy.beginOperation("browse-album", false, o -> out[0] = o);
        policy.completeBrowseAlbum(h2, "album-0123456789abcdef0123456789abcdef", "photo", 10, 0, fullGrant(34), b -> {
            queried.set(true);
            return Collections.emptyList();
        }, null, null);
        assertEq("failed", out[0].status, "unknown albumId rejected");
        assertTrue(!queried.get(), "query must not run for unknown albumId");

        // Traversal or unknown assetId refused for thumbnail
        MediaLibraryPolicy.OperationHandle h3 = policy.beginOperation("thumbnail", false, o -> out[0] = o);
        policy.completeThumbnail(h3, "../../secret.jpg", 128, 4096, () -> fullGrant(34), (ref, st, d, b) -> {
            queried.set(true);
            return new MediaLibraryPolicy.ThumbnailData("image/jpeg", 64, 64, SAMPLE_JPEG);
        }, null, null);
        assertEq("failed", out[0].status, "traversal assetId rejected");
        assertTrue(!queried.get(), "loader must not run for traversal assetId");

        MediaLibraryPolicy.OperationHandle h4 = policy.beginOperation("thumbnail", false, o -> out[0] = o);
        policy.completeThumbnail(h4, "media-0123456789abcdef0123456789abcdef", 128, 4096, () -> fullGrant(34), (ref, st, d, b) -> {
            queried.set(true);
            return new MediaLibraryPolicy.ThumbnailData("image/jpeg", 64, 64, SAMPLE_JPEG);
        }, null, null);
        assertEq("failed", out[0].status, "unknown assetId rejected");
        assertTrue(!queried.get(), "loader must not run for unknown assetId");
    }

    private static void testThumbnailForStoreAndStagedAssets() throws Exception {
        MediaLibraryPolicy policy = newPolicy("ml-thumb-");
        List<MediaLibraryPolicy.StoreEntry> entries = Collections.singletonList(
                new MediaLibraryPolicy.StoreEntry("55", "b1", "Trips", "beach.jpg", "image/jpeg", 12345, 4000, 3000, 0, 500, 500000L));

        MediaLibraryPolicy.Outcome[] out = new MediaLibraryPolicy.Outcome[1];
        MediaLibraryPolicy.OperationHandle h1 = policy.beginOperation("list-albums", false, o -> out[0] = o);
        policy.completeListAlbums(h1, "photo", 10, fullGrant(34), () -> entries, () -> fullGrant(34), null);
        String albumId = out[0].albums.get(0).id;

        MediaLibraryPolicy.OperationHandle h2 = policy.beginOperation("browse-album", false, o -> out[0] = o);
        policy.completeBrowseAlbum(h2, albumId, "photo", 10, 0, fullGrant(34), b -> entries, () -> fullGrant(34), null);
        String itemId = out[0].items.get(0).id;
        assertEq(1, policy.knownStoreItemCount(), "known store item recorded");

        // Valid thumbnail load
        MediaLibraryPolicy.OperationHandle h3 = policy.beginOperation("thumbnail", false, o -> out[0] = o);
        policy.completeThumbnail(h3, itemId, 256, 1024, () -> fullGrant(34), (ref, st, dim, maxB) -> {
            assertEq("55", ref.rowKey, "store rowKey mapped");
            assertTrue(st == null, "not staged");
            return new MediaLibraryPolicy.ThumbnailData("image/jpeg", 200, 150, SAMPLE_JPEG);
        }, () -> fullGrant(34), null);
        assertEq("completed", out[0].status, "store thumbnail completed");
        assertEq(itemId, out[0].thumbnail.assetId, "thumbnail assetId");
        assertEq(SAMPLE_JPEG.length, out[0].thumbnail.bytes.length, "thumbnail byte size");

        // Invalid header rejected
        MediaLibraryPolicy.OperationHandle h4 = policy.beginOperation("thumbnail", false, o -> out[0] = o);
        policy.completeThumbnail(h4, itemId, 256, 1024, () -> fullGrant(34),
                (ref, st, dim, maxB) -> new MediaLibraryPolicy.ThumbnailData("image/jpeg", 64, 64, "not-jpeg".getBytes(StandardCharsets.UTF_8)),
                () -> fullGrant(34), null);
        assertEq("failed", out[0].status, "non-jpeg bytes rejected");

        // Oversized dimensions rejected
        MediaLibraryPolicy.OperationHandle h5 = policy.beginOperation("thumbnail", false, o -> out[0] = o);
        policy.completeThumbnail(h5, itemId, 128, 1024, () -> fullGrant(34),
                (ref, st, dim, maxB) -> new MediaLibraryPolicy.ThumbnailData("image/jpeg", 256, 128, SAMPLE_JPEG),
                () -> fullGrant(34), null);
        assertEq("failed", out[0].status, "oversized thumbnail dimensions rejected");

        // Permission revoked during thumbnail read clears store handles and denies
        MediaLibraryPolicy.OperationHandle h6 = policy.beginOperation("thumbnail", false, o -> out[0] = o);
        policy.completeThumbnail(h6, itemId, 128, 1024, () -> fullGrant(34),
                (ref, st, dim, maxB) -> { throw new SecurityException("revoked /storage/emulated/0/DCIM/secret.jpg"); },
                () -> noGrant(34, false), null);
        assertEq("denied", out[0].status, "revoked thumbnail denied");
        assertTrue(!out[0].message.contains("/storage") && !out[0].message.contains("secret"), "no path in denied message");
        assertEq(0, policy.knownStoreItemCount(), "known items cleared on revocation");
        assertEq(0, policy.knownAlbumCount(), "known albums cleared on revocation");
    }

    private static void testStagingBoundsAndRollback() throws Exception {
        File dir = Files.createTempDirectory("ml-stage-").toFile();
        dir.deleteOnExit();
        MediaLibraryPolicy policy = new MediaLibraryPolicy(dir, FIXED_KEY);
        MediaLibraryPolicy.Outcome[] out = new MediaLibraryPolicy.Outcome[1];

        // Exceed total bytes on second item -> full rollback leaving zero temp files
        MediaLibraryPolicy.OperationHandle h1 = policy.beginOperation("pick-media", true, o -> out[0] = o);
        policy.markPickerReturned(h1);
        List<MediaLibraryPolicy.PickedSource> tooBigBatch = Arrays.asList(
                new MediaLibraryPolicy.PickedSource("content://a/1", "../evil/one.jpg", "image/jpeg", 10, 10, 0,
                        () -> new ByteArrayInputStream(new byte[60])),
                new MediaLibraryPolicy.PickedSource("content://a/2", "two.jpg", "image/jpeg", 10, 10, 0,
                        () -> new ByteArrayInputStream(new byte[60]))
        );
        policy.stagePickedMedia(h1, "photo", 2, 80, 100, tooBigBatch);
        assertEq("failed", out[0].status, "total byte limit enforced");
        assertEq(0, policy.stagedCount(), "no staged assets after rollback");
        File[] leftovers = dir.listFiles();
        assertEq(0, leftovers == null ? 0 : leftovers.length, "zero leftover files after rollback");

        // Successful stage + thumbnail on staged asset + single release
        MediaLibraryPolicy.OperationHandle h2 = policy.beginOperation("pick-media", true, o -> out[0] = o);
        policy.markPickerReturned(h2);
        policy.stagePickedMedia(h2, "photo", 2, 100, 200, Collections.singletonList(
                new MediaLibraryPolicy.PickedSource("content://a/3", "../dir/ok.jpg", "image/jpeg", 10, 10, 0,
                        () -> new ByteArrayInputStream(SAMPLE_JPEG))));
        assertEq("completed", out[0].status, "stage completed");
        assertEq(1, out[0].items.size(), "one staged item");
        String assetId = out[0].items.get(0).id;
        assertTrue(!out[0].items.get(0).name.contains("..") && !out[0].items.get(0).name.contains("/"), "sanitized staged name");
        assertEq(1, policy.stagedCount(), "staged count 1");

        // Staged thumbnail needs NO MediaStore permission
        MediaLibraryPolicy.OperationHandle h3 = policy.beginOperation("thumbnail", false, o -> out[0] = o);
        policy.completeThumbnail(h3, assetId, 128, 1024, null, (ref, st, d, b) -> {
            assertTrue(ref == null && st != null && st.file.isFile(), "resolved staged file");
            return new MediaLibraryPolicy.ThumbnailData("image/jpeg", 32, 32, SAMPLE_JPEG);
        }, null, null);
        assertEq("completed", out[0].status, "staged thumbnail completed without media store grant");

        // Release deletes staged file
        MediaLibraryPolicy.OperationHandle h4 = policy.beginOperation("release", false, o -> out[0] = o);
        policy.completeRelease(h4, assetId);
        assertEq("completed", out[0].status, "release completed");
        assertEq(1, out[0].released, "released count 1");
        assertEq(0, policy.stagedCount(), "staged count 0 after release");
    }

    private static void testBusyGuardAndLifecycleCancellation() throws Exception {
        MediaLibraryPolicy policy = newPolicy("ml-life-");
        Object ownerA = new Object();
        Object ownerB = new Object();

        List<MediaLibraryPolicy.Outcome> outcomes = new ArrayList<>();
        AtomicInteger cancelHooks = new AtomicInteger(0);
        MediaLibraryPolicy.OperationHandle h1 = policy.beginOperation("list-albums", ownerA, false, outcomes::add);
        h1.setCancelAction(cancelHooks::incrementAndGet);

        // Second concurrent operation rejected by busy guard
        MediaLibraryPolicy.Outcome[] busyOut = new MediaLibraryPolicy.Outcome[1];
        MediaLibraryPolicy.OperationHandle hBusy = policy.beginOperation("access-status", ownerB, false, o -> busyOut[0] = o);
        assertTrue(hBusy == null, "busy returns null");
        assertEq("failed", busyOut[0].status, "busy fails");

        // Pausing unrelated ownerB does NOT cancel ownerA
        policy.pauseOwner(ownerB);
        assertTrue(!h1.isCancelled(), "ownerB pause does not cancel ownerA");
        assertEq(0, outcomes.size(), "no early settlement");

        // Pausing ownerA cancels h1 once and invokes cancel hook
        policy.pauseOwner(ownerA);
        assertTrue(h1.isCancelled(), "ownerA pause cancels h1");
        assertEq(1, cancelHooks.get(), "cancel hook invoked once");
        assertEq(1, outcomes.size(), "single settlement on pause");
        assertEq("cancelled", outcomes.get(0).status, "paused status cancelled");

        // Late completion attempt is ignored (single settlement)
        policy.completeAccessStatus(h1, "photo", fullGrant(34));
        assertEq(1, outcomes.size(), "late completion ignored");

        // Picker survives pause, then cancels on resume if onActivityResult never called picked
        outcomes.clear();
        MediaLibraryPolicy.OperationHandle hPick = policy.beginOperation("pick-media", ownerA, true, outcomes::add);
        policy.pauseOwner(ownerA);
        assertTrue(!hPick.isCancelled(), "picker stays armed across pause");
        policy.onOwnerResumed(ownerA);
        assertTrue(hPick.isCancelled(), "orphaned picker cancels on resume");
        assertEq(1, outcomes.size(), "picker settled cancelled");
        assertEq("cancelled", outcomes.get(0).status, "picker cancelled status");
        assertTrue(!policy.isBusy(), "busy cleared after picker cancel");

        // Dispose suppresses late delivery
        outcomes.clear();
        MediaLibraryPolicy.OperationHandle hDispose = policy.beginOperation("list-albums", ownerA, false, outcomes::add);
        policy.dispose();
        policy.completeAccessStatus(hDispose, "photo", fullGrant(34));
        assertEq(0, outcomes.size(), "disposed policy suppresses callbacks");
    }

    private static void testPathFreeIoErrorSanitization() throws Exception {
        MediaLibraryPolicy policy = newPolicy("ml-err-");
        MediaLibraryPolicy.Outcome[] out = new MediaLibraryPolicy.Outcome[1];

        MediaLibraryPolicy.OperationHandle h1 = policy.beginOperation("list-albums", false, o -> out[0] = o);
        policy.completeListAlbums(h1, "photo", 10, fullGrant(34), () -> {
            throw new RuntimeException("IOException reading /data/user/0/app/DCIM/private_vacation.jpg via content://media/external/images/media/9");
        }, null, null);
        assertEq("failed", out[0].status, "query error failed");
        assertNoPathLeak(out[0].message);

        MediaLibraryPolicy.OperationHandle h2 = policy.beginOperation("pick-media", true, o -> out[0] = o);
        policy.markPickerReturned(h2);
        policy.stagePickedMedia(h2, "photo", 1, 1024, 1024, Collections.singletonList(
                new MediaLibraryPolicy.PickedSource("content://secret/1", "secret.jpg", "image/jpeg", 10, 10, 0, () -> {
                    throw new IOException("/storage/emulated/0/DCIM/Camera/IMG_0001.jpg: EACCES");
                })));
        assertEq("failed", out[0].status, "stage IO error failed");
        assertNoPathLeak(out[0].message);
    }

    private static void assertNoPathLeak(String message) {
        String lower = message == null ? "" : message.toLowerCase();
        if (lower.contains("/data") || lower.contains("/storage") || lower.contains("dcim")
                || lower.contains("content://") || lower.contains("private_vacation")
                || lower.contains("img_0001") || lower.contains("eacces")) {
            throw new AssertionError("path/OS detail leaked in error message: " + message);
        }
    }

    private static void assertTrue(boolean cond, String msg) {
        if (!cond) {
            throw new AssertionError("Assertion failed: " + msg);
        }
    }

    private static void assertEq(Object expected, Object actual, String msg) {
        if (expected == null ? actual != null : !expected.equals(actual)) {
            throw new AssertionError(msg + ": expected=" + expected + " actual=" + actual);
        }
    }
}
