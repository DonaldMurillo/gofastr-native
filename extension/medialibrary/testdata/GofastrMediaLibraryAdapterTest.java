package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.content.ContentResolver;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.os.CancellationSignal;
import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.IOException;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import org.json.JSONArray;
import org.json.JSONObject;

/**
 * JVM adapter test running unmodified GofastrMediaLibrary.java + MediaLibraryPolicy.java
 * against minimal Android SDK stubs.
 */
public final class GofastrMediaLibraryAdapterTest {
    private static final byte[] SAMPLE_JPEG = new byte[]{
            (byte) 0xff, (byte) 0xd8, (byte) 0xff, (byte) 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, (byte) 0xff, (byte) 0xd9
    };

    public static void main(String[] args) throws Exception {
        Build.VERSION.SDK_INT = 34;
        testCapabilityAndOperationAdvertisement();
        testResumedActivityGate();
        testPermissionPromptAndDenialFlow();
        testLifecycleFilteringAndCancellation();
        testProcessWidePolicySharingAcrossRecreation();
        testPickMediaAndReleaseAndCancelRecovery();
        testPathFreeIoErrorSanitization();
        System.out.println("GofastrMediaLibraryAdapterTest: all checks passed");
    }

    private static final class FakeHost implements ExtensionHost {
        final Activity activity;
        final AtomicInteger postCount = new AtomicInteger(0);
        final AtomicInteger permissionRequests = new AtomicInteger(0);
        boolean runAsync;
        boolean autoGrantPermissions;
        boolean grantPartialOnly;
        Uri chooseResult;
        boolean chooseCancel;
        Runnable deferredWork;

        FakeHost(Activity activity) {
            this.activity = activity;
        }

        @Override
        public Activity activity() {
            return activity;
        }

        @Override
        public void execute(Runnable work) {
            if (runAsync) {
                deferredWork = work;
            } else {
                work.run();
            }
        }

        @Override
        public void post(Runnable work) {
            postCount.incrementAndGet();
            work.run();
        }

        @Override
        public void requestExtensionPermissions(String[] names, java.util.function.Consumer<Map<String, Boolean>> done) {
            permissionRequests.incrementAndGet();
            Map<String, Boolean> grants = new LinkedHashMap<>();
            for (String perm : names) {
                boolean granted = autoGrantPermissions
                        && (!grantPartialOnly || MediaLibraryPolicy.PERM_READ_MEDIA_VISUAL_USER_SELECTED.equals(perm));
                grants.put(perm, granted);
                if (granted) {
                    activity.grantedPermissions.add(perm);
                }
            }
            done.accept(grants);
        }

        @Override
        public void choose(Intent intent, java.util.function.Consumer<Uri> picked) {
            if (chooseCancel) {
                activity.getApplication().dispatchPaused(activity);
                activity.getApplication().dispatchResumed(activity);
                return;
            }
            if (chooseResult != null) {
                picked.accept(chooseResult);
            }
        }
    }

    private static Activity newActivity(Application app, File cacheDir, ContentResolver resolver) {
        Activity a = new Activity(app, cacheDir, resolver);
        a.declaredPermissions.addAll(Arrays.asList(
                MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES,
                MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO,
                MediaLibraryPolicy.PERM_READ_MEDIA_VISUAL_USER_SELECTED,
                MediaLibraryPolicy.PERM_READ_EXTERNAL_STORAGE));
        return a;
    }

    private static ContentResolver sampleResolver() {
        ContentResolver resolver = new ContentResolver();
        resolver.imageRows.add(ContentResolver.row(101L, "cam-bucket", "Camera", "sunset.jpg", "image/jpeg", 2048L, 1600, 1200, 0L, 1700000100L, 1700000200L));
        resolver.imageRows.add(ContentResolver.row(102L, "cam-bucket", "Camera", "dawn.png", "image/png", 1024L, 800, 600, 0L, 1700000050L, 1700000100L));
        resolver.videoRows.add(ContentResolver.row(201L, "cam-bucket", "Camera", "clip.mp4", "video/mp4", 8192L, 1920, 1080, 4200L, 1700000150L, 1700000300L));
        resolver.thumbnailBytes = SAMPLE_JPEG;
        return resolver;
    }

    private static JSONObject performSync(GofastrMediaLibrary adapter, FakeHost host, JSONObject req) throws Exception {
        List<JSONObject> results = new ArrayList<>();
        adapter.perform(host, req, results::add);
        assertEq(1, results.size(), "single settlement required");
        assertTrue(host.postCount.get() >= 1, "settlement must deliver via host.post");
        return results.get(0);
    }

    private static void testCapabilityAndOperationAdvertisement() throws Exception {
        File cache = Files.createTempDirectory("ml-adv-").toFile();
        Application app = new Application();
        Activity a = newActivity(app, cache, sampleResolver());
        FakeHost host = new FakeHost(a);
        GofastrMediaLibrary adapter = new GofastrMediaLibrary();

        Map<String, String> caps = adapter.capabilities(host);
        assertEq("available", caps.get(MediaLibraryPolicy.CAPABILITY), "capability available");
        Map<String, List<String>> ops = adapter.supportedOperations(host);
        List<String> list = ops.get(MediaLibraryPolicy.CAPABILITY);
        assertTrue(list != null && list.contains("list-albums") && list.contains("browse-album")
                && list.contains("thumbnail") && list.contains("pick-media")
                && list.contains("access-status") && list.contains("release"), "all operations advertised");
        assertEq(0, host.permissionRequests.get(), "discovery must never prompt");

        // Null ContentResolver -> unavailable
        Activity noResolver = newActivity(app, cache, null);
        FakeHost noResolverHost = new FakeHost(noResolver);
        assertEq("unavailable", adapter.capabilities(noResolverHost).get(MediaLibraryPolicy.CAPABILITY), "unavailable when resolver null");
        assertTrue(adapter.supportedOperations(noResolverHost).isEmpty(), "no operations when unavailable");
    }

    private static void testResumedActivityGate() throws Exception {
        File cache = Files.createTempDirectory("ml-resumed-").toFile();
        Application app = new Application();
        Activity a = newActivity(app, cache, sampleResolver());
        a.grantedPermissions.add(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);
        FakeHost host = new FakeHost(a);
        GofastrMediaLibrary adapter = new GofastrMediaLibrary();
        adapter.capabilities(host);

        JSONObject req = new JSONObject()
                .put("operation", "list-albums")
                .put("kind", "photo")
                .put("maxAlbums", 5);

        // Before onResume -> cancelled
        JSONObject res1 = performSync(adapter, host, req);
        assertEq("cancelled", res1.getString("status"), "un-resumed activity settles cancelled");

        // After onResume -> completed
        app.dispatchResumed(a);
        JSONObject res2 = performSync(adapter, host, req);
        assertEq("completed", res2.getString("status"), "resumed activity completes");

        // After onPause -> cancelled
        app.dispatchPaused(a);
        JSONObject res3 = performSync(adapter, host, req);
        assertEq("cancelled", res3.getString("status"), "paused activity settles cancelled");

        // Resumed again, then finishing -> cancelled
        app.dispatchResumed(a);
        a.finishing = true;
        JSONObject res4 = performSync(adapter, host, req);
        assertEq("cancelled", res4.getString("status"), "finishing activity settles cancelled");

        // Destroyed -> cancelled
        a.finishing = false;
        a.destroyed = true;
        JSONObject res5 = performSync(adapter, host, req);
        assertEq("cancelled", res5.getString("status"), "destroyed activity settles cancelled");
    }

    private static void testPermissionPromptAndDenialFlow() throws Exception {
        File cache = Files.createTempDirectory("ml-perm-").toFile();
        Application app = new Application();
        Activity a = newActivity(app, cache, sampleResolver());
        FakeHost host = new FakeHost(a);
        GofastrMediaLibrary adapter = new GofastrMediaLibrary();
        adapter.capabilities(host);
        app.dispatchResumed(a);

        // 1. access-status never prompts
        JSONObject statusReq = new JSONObject().put("operation", "access-status").put("kind", "photo");
        JSONObject statusRes = performSync(adapter, host, statusReq);
        assertEq("completed", statusRes.getString("status"), "access-status completed");
        assertEq("none", statusRes.getJSONObject("result").getString("access"), "initial none");
        assertEq(0, host.permissionRequests.get(), "access-status did not prompt");

        // 2. list-albums prompts once and settles denied when user declines
        host.autoGrantPermissions = false;
        JSONObject albumsReq = new JSONObject().put("operation", "list-albums").put("kind", "photo").put("maxAlbums", 5);
        JSONObject deniedRes = performSync(adapter, host, albumsReq);
        assertEq("denied", deniedRes.getString("status"), "denied when user declines");
        assertEq(1, host.permissionRequests.get(), "prompted once");

        // 3. Subsequent access-status reports denied and list-albums does NOT re-prompt
        JSONObject statusAfter = performSync(adapter, host, statusReq);
        assertEq("denied", statusAfter.getJSONObject("result").getString("access"), "denied after prompt decline");
        JSONObject deniedAgain = performSync(adapter, host, albumsReq);
        assertEq("denied", deniedAgain.getString("status"), "still denied");
        assertEq(1, host.permissionRequests.get(), "did not re-prompt after denial");

        // 4. Fresh cache/policy with partial grant on API 34 succeeds with access=partial
        File cache2 = Files.createTempDirectory("ml-perm-partial-").toFile();
        Activity a2 = newActivity(app, cache2, sampleResolver());
        FakeHost host2 = new FakeHost(a2);
        host2.autoGrantPermissions = true;
        host2.grantPartialOnly = true;
        app.dispatchResumed(a2);
        JSONObject partialRes = performSync(adapter, host2, albumsReq);
        assertEq("completed", partialRes.getString("status"), "partial grant completes");
        assertEq("partial", partialRes.getJSONObject("result").getString("access"), "partial access reported");
        assertEq(1, host2.permissionRequests.get(), "prompted once for partial");
    }

    private static void testLifecycleFilteringAndCancellation() throws Exception {
        File cache = Files.createTempDirectory("ml-filter-").toFile();
        Application app = new Application();
        ContentResolver resolver = sampleResolver();
        Activity owner = newActivity(app, cache, resolver);
        Activity other = newActivity(app, cache, resolver);
        owner.grantedPermissions.add(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);
        other.grantedPermissions.add(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);

        FakeHost host = new FakeHost(owner);
        host.runAsync = true;
        GofastrMediaLibrary adapter = new GofastrMediaLibrary();
        adapter.capabilities(host);
        app.dispatchResumed(owner);
        app.dispatchResumed(other);

        List<JSONObject> outcomes = new ArrayList<>();
        JSONObject req = new JSONObject().put("operation", "list-albums").put("kind", "photo").put("maxAlbums", 5);
        adapter.perform(host, req, outcomes::add);
        assertTrue(host.deferredWork != null, "work scheduled on host.execute");

        // Pause, stop, and destroy of unrelated activity must NOT affect owner
        app.dispatchPaused(other);
        app.dispatchStopped(other);
        other.destroyed = true;
        app.dispatchDestroyed(other);
        assertEq(0, outcomes.size(), "unrelated activity lifecycle must not cancel owner");

        // Pause of owner cancels in-flight query and delivers single settlement via host.post
        app.dispatchPaused(owner);
        assertEq(1, outcomes.size(), "owner pause settles once");
        assertEq("cancelled", outcomes.get(0).getString("status"), "owner pause settles cancelled");
        assertEq(1, host.postCount.get(), "delivered once through host.post");

        // Running the stale deferred worker afterwards must NOT deliver a second settlement
        host.deferredWork.run();
        assertEq(1, outcomes.size(), "stale worker cannot double-settle");
        assertEq(1, host.postCount.get(), "host.post count stayed 1");
    }

    private static void testProcessWidePolicySharingAcrossRecreation() throws Exception {
        File sharedCache = Files.createTempDirectory("ml-shared-").toFile();
        Application app = new Application();
        ContentResolver resolver = sampleResolver();

        Activity activityA = newActivity(app, sharedCache, resolver);
        activityA.grantedPermissions.add(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);
        activityA.grantedPermissions.add(MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO);
        FakeHost hostA = new FakeHost(activityA);

        GofastrMediaLibrary instanceA = new GofastrMediaLibrary();
        instanceA.capabilities(hostA);
        app.dispatchResumed(activityA);

        // Activity A lists albums
        JSONObject albumsRes = performSync(instanceA, hostA, new JSONObject()
                .put("operation", "list-albums").put("kind", "mixed").put("maxAlbums", 10));
        assertEq("completed", albumsRes.getString("status"), "A list-albums");
        String albumId = albumsRes.getJSONObject("result").getJSONArray("albums").getJSONObject(0).getString("id");
        assertTrue(MediaLibraryPolicy.isValidAlbumId(albumId), "opaque albumId");

        // Activity A is destroyed and recreated as Activity B with a new factory instance
        app.dispatchPaused(activityA);
        app.dispatchStopped(activityA);
        activityA.destroyed = true;
        app.dispatchDestroyed(activityA);

        Activity activityB = newActivity(app, sharedCache, resolver);
        activityB.grantedPermissions.add(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);
        activityB.grantedPermissions.add(MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO);
        FakeHost hostB = new FakeHost(activityB);
        GofastrMediaLibrary instanceB = new GofastrMediaLibrary();
        instanceB.capabilities(hostB);
        app.dispatchResumed(activityB);

        // Activity B browses albumId from Activity A -> succeeds via shared process-wide policy!
        JSONObject browseRes = performSync(instanceB, hostB, new JSONObject()
                .put("operation", "browse-album").put("albumId", albumId).put("kind", "photo").put("limit", 10).put("offset", 0));
        assertEq("completed", browseRes.getString("status"), "B browse-album survives recreation");
        JSONArray items = browseRes.getJSONObject("result").getJSONArray("items");
        assertEq(2, items.length(), "2 photo items");
        String assetId = items.getJSONObject(0).getString("id");
        assertTrue(MediaLibraryPolicy.isValidAssetId(assetId), "opaque assetId");

        // Activity B loads thumbnail for assetId -> succeeds!
        JSONObject thumbRes = performSync(instanceB, hostB, new JSONObject()
                .put("operation", "thumbnail").put("assetId", assetId).put("maxDimension", 128).put("maxBytes", 4096));
        assertEq("completed", thumbRes.getString("status"), "B thumbnail succeeds");
        JSONObject thumb = thumbRes.getJSONObject("result").getJSONObject("thumbnail");
        assertEq(assetId, thumb.getString("assetId"), "thumb assetId matches");
        assertEq("image/jpeg", thumb.getString("mediaType"), "thumb mime jpeg");
        assertTrue(thumb.getInt("sizeBytes") == SAMPLE_JPEG.length, "thumb size matches");

        // Process-wide concurrency guard spans distinct factory instances
        hostB.runAsync = true;
        List<JSONObject> firstOut = new ArrayList<>();
        instanceB.perform(hostB, new JSONObject().put("operation", "list-albums").put("kind", "photo").put("maxAlbums", 5), firstOut::add);

        GofastrMediaLibrary instanceC = new GofastrMediaLibrary();
        JSONObject concurrentOut = performSync(instanceC, hostB, new JSONObject().put("operation", "access-status").put("kind", "photo"));
        assertEq("failed", concurrentOut.getString("status"), "second instance hits shared busy guard");

        hostB.deferredWork.run();
        assertEq(1, firstOut.size(), "first operation completed");
        assertEq("completed", firstOut.get(0).getString("status"), "first op succeeded");
    }

    private static void testPickMediaAndReleaseAndCancelRecovery() throws Exception {
        File cache = Files.createTempDirectory("ml-pick-").toFile();
        Application app = new Application();
        ContentResolver resolver = sampleResolver();
        resolver.streamBytes = SAMPLE_JPEG;
        resolver.uriMimeType = "image/jpeg";
        resolver.uriDisplayName = "../camera/pick.jpg";

        Activity a = newActivity(app, cache, resolver);
        FakeHost host = new FakeHost(a);
        GofastrMediaLibrary adapter = new GofastrMediaLibrary();
        adapter.capabilities(host);
        app.dispatchResumed(a);

        // Cancel recovery: choose pauses/resumes without calling picked -> policy must NOT stay busy!
        host.chooseCancel = true;
        List<JSONObject> cancelOutcomes = new ArrayList<>();
        JSONObject pickReq = new JSONObject()
                .put("operation", "pick-media")
                .put("kind", "photo")
                .put("maxItems", 1)
                .put("maxItemBytes", 4096)
                .put("maxTotalBytes", 4096);
        adapter.perform(host, pickReq, cancelOutcomes::add);
        assertEq(1, cancelOutcomes.size(), "cancelled picker settled");
        assertEq("cancelled", cancelOutcomes.get(0).getString("status"), "picker cancel status");

        // Subsequent pick succeeds
        host.chooseCancel = false;
        host.chooseResult = Uri.parse("content://media/picker/0/com.android.providers.media.photopicker/media/77");
        JSONObject pickRes = performSync(adapter, host, pickReq);
        assertEq("completed", pickRes.getString("status"), "pick-media completed");
        JSONObject item = pickRes.getJSONObject("result").getJSONArray("items").getJSONObject(0);
        String assetId = item.getString("id");
        assertTrue(MediaLibraryPolicy.isValidAssetId(assetId), "picked opaque assetId");
        assertTrue(!item.getString("name").contains("..") && !item.getString("name").contains("/"), "sanitized picked name");

        // Release staged asset
        JSONObject relRes = performSync(adapter, host, new JSONObject().put("operation", "release").put("assetId", assetId));
        assertEq("completed", relRes.getString("status"), "release completed");
        assertEq(1, relRes.getJSONObject("result").getInt("released"), "released 1 staged asset");
    }

    private static void testPathFreeIoErrorSanitization() throws Exception {
        File cache = Files.createTempDirectory("ml-sanitize-").toFile();
        Application app = new Application();
        ContentResolver resolver = sampleResolver();
        resolver.queryFailure = new RuntimeException("failed reading /storage/emulated/0/DCIM/secret.jpg");

        Activity a = newActivity(app, cache, resolver);
        a.grantedPermissions.add(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);
        FakeHost host = new FakeHost(a);
        GofastrMediaLibrary adapter = new GofastrMediaLibrary();
        adapter.capabilities(host);
        app.dispatchResumed(a);

        JSONObject res = performSync(adapter, host, new JSONObject()
                .put("operation", "list-albums").put("kind", "photo").put("maxAlbums", 5));
        assertEq("failed", res.getString("status"), "query failure settles failed");
        String msg = res.optString("message", "");
        if (msg.contains("/storage") || msg.contains("DCIM") || msg.contains("secret.jpg")) {
            throw new AssertionError("path leaked into wire error message: " + msg);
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
