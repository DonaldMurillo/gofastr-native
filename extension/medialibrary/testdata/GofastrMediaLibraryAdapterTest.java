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
import java.io.InputStream;
import java.nio.file.Files;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.Consumer;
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
        if (args.length != 0) {
            switch (args[0]) {
                case "MinimumAPIThumbnail": testMinimumAPIThumbnail(); break;
                case "PermissionGroups": testSeparatePermissionGroups(); break;
                case "SelectedPermissionGroups": testSelectedPermissionGroups(); break;
                case "NarrowingDuringReads": testNarrowingDuringStoreReads(); break;
                case "QueuedSelectedAlbums": testQueuedSelectedResult("list-albums", false); break;
                case "QueuedSelectedItems": testQueuedSelectedResult("browse-album", false); break;
                case "QueuedSelectedThumbnail": testQueuedSelectedResult("thumbnail", false); break;
                case "FinalSelectedAlbums": testQueuedSelectedResult("list-albums", true); break;
                case "FinalSelectedItems": testQueuedSelectedResult("browse-album", true); break;
                case "FinalSelectedThumbnail": testQueuedSelectedResult("thumbnail", true); break;
                case "FinalSelectedVerificationTimeout": testFinalSelectedVerificationTimeout(); break;
                case "InFlightVerificationTimeouts": testInFlightVerificationTimeouts(); break;
                case "FinishingQueuedAlbums": testFinishingQueuedResult("list-albums"); break;
                case "FinishingQueuedItems": testFinishingQueuedResult("browse-album"); break;
                case "FinishingQueuedThumbnail": testFinishingQueuedResult("thumbnail"); break;
                case "PauseQueuedAlbums": testPauseQueuedResult("list-albums"); break;
                case "PauseQueuedItems": testPauseQueuedResult("browse-album"); break;
                case "PauseQueuedThumbnail": testPauseQueuedResult("thumbnail"); break;
                case "PauseQueuedPicker": testPauseQueuedPicker(); break;
                case "SelectedPermissionQueriesOnWorker": testSelectedQueriesOnWorker(false); break;
                case "SelectedPublicationQueriesOnWorker": testSelectedQueriesOnWorker(true); break;
                case "SelectedItemRevalidation": testSelectedItemRevalidation(); break;
                case "PickerFailures": testPickerWorkerFailuresAndCancellation(); break;
                case "CursorBudget": testSkippedCursorRowsConsumeBudget(); break;
                case "StagingQuota": testProcessWideStagingLimits(); break;
                case "AdmittedActionGate": testAdmittedActionGate(); break;
                default: throw new AssertionError("Unknown case " + args[0]);
            }
            return;
        }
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
        final AtomicInteger chooseCount = new AtomicInteger(0);
        boolean runAsync;
        boolean autoGrantPermissions;
        boolean grantPartialOnly;
        Uri chooseResult;
        boolean chooseCancel;
        boolean deferPicker;
        boolean rejectWork;
        boolean deferPost;
        Consumer<Runnable> workerExecutor;
        List<String> lastPermissionRequest;
        Consumer<Uri> pendingPicker;
        final ArrayDeque<Runnable> pendingPosts = new ArrayDeque<>();
        Runnable deferredWork;
        boolean onWorker;

        FakeHost(Activity activity) {
            this.activity = activity;
        }

        @Override
        public Activity activity() {
            return activity;
        }

        @Override
        public void execute(Runnable work) {
            if (rejectWork) {
                throw new IllegalStateException("private executor details");
            }
            if (workerExecutor != null) {
                workerExecutor.accept(work);
                return;
            }
            Runnable background = () -> {
                boolean previous = onWorker;
                onWorker = true;
                try {
                    work.run();
                } finally {
                    onWorker = previous;
                }
            };
            if (runAsync) {
                deferredWork = background;
            } else {
                background.run();
            }
        }

        @Override
        public void post(Runnable work) {
            postCount.incrementAndGet();
            Runnable main = () -> {
                boolean previous = onWorker;
                onWorker = false;
                try {
                    work.run();
                } finally {
                    onWorker = previous;
                }
            };
            if (deferPost) {
                pendingPosts.addLast(main);
            } else {
                main.run();
            }
        }

        void drainPosts() {
            while (!pendingPosts.isEmpty()) {
                pendingPosts.removeFirst().run();
            }
        }

        @Override
        public void requestExtensionPermissions(String[] names, java.util.function.Consumer<Map<String, Boolean>> done) {
            assertTrue(!onWorker, "permission prompt runs on main");
            permissionRequests.incrementAndGet();
            lastPermissionRequest = Arrays.asList(names.clone());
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
            chooseCount.incrementAndGet();
            if (deferPicker) {
                pendingPicker = picked;
                return;
            }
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
        adapter.perform(host, req, true, null, results::add);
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
        adapter.perform(host, req, true, null, outcomes::add);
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
        instanceB.perform(hostB, new JSONObject().put("operation", "list-albums").put("kind", "photo").put("maxAlbums", 5), true, null, firstOut::add);

        GofastrMediaLibrary instanceC = new GofastrMediaLibrary();
        JSONObject concurrentOut = performSync(instanceC, hostB, new JSONObject().put("operation", "access-status").put("kind", "photo"));
        assertEq("failed", concurrentOut.getString("status"), "second instance hits shared busy guard");

        hostB.runAsync = false;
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
        adapter.perform(host, pickReq, true, null, cancelOutcomes::add);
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

    private static final class Fixture {
        final Application app = new Application();
        final Activity activity;
        final FakeHost host;
        final GofastrMediaLibrary adapter = new GofastrMediaLibrary();

        Fixture(ContentResolver resolver) throws IOException {
            activity = newActivity(app, Files.createTempDirectory("ml-regression-").toFile(), resolver);
            host = new FakeHost(activity);
            adapter.capabilities(host);
            app.dispatchResumed(activity);
        }

        JSONObject perform(JSONObject request) throws Exception {
            return performSync(adapter, host, request);
        }

        void grant(String permission) {
            activity.grantedPermissions.add(permission);
        }

        void selectPhotos() {
            activity.grantedPermissions.remove(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);
            grant(MediaLibraryPolicy.PERM_READ_MEDIA_VISUAL_USER_SELECTED);
        }
    }

    private static JSONObject albums(String kind) throws Exception {
        return new JSONObject().put("operation", "list-albums").put("kind", kind).put("maxAlbums", 5);
    }

    private static String firstAlbum(Fixture fixture) throws Exception {
        return fixture.perform(albums("photo")).getJSONObject("result")
                .getJSONArray("albums").getJSONObject(0).getString("id");
    }

    private static JSONObject browse(String albumId) throws Exception {
        return new JSONObject().put("operation", "browse-album").put("albumId", albumId)
                .put("kind", "photo").put("limit", 5);
    }

    private static String firstItem(Fixture fixture, String albumId) throws Exception {
        return fixture.perform(browse(albumId)).getJSONObject("result")
                .getJSONArray("items").getJSONObject(0).getString("id");
    }

    private static JSONObject thumbnail(String assetId) throws Exception {
        return new JSONObject().put("operation", "thumbnail").put("assetId", assetId)
                .put("maxDimension", 128).put("maxBytes", 4096);
    }

    private static JSONObject pick(int bytes) throws Exception {
        return new JSONObject().put("operation", "pick-media").put("kind", "photo")
                .put("maxItems", 1).put("maxItemBytes", bytes).put("maxTotalBytes", bytes);
    }

    private static JSONObject release(String assetId) throws Exception {
        return new JSONObject().put("operation", "release").put("assetId", assetId);
    }

    private static void testMinimumAPIThumbnail() throws Exception {
        int previous = Build.VERSION.SDK_INT;
        Build.VERSION.SDK_INT = 24;
        try {
            ContentResolver resolver = sampleResolver();
            resolver.streamBytes = SAMPLE_JPEG;
            Fixture fixture = new Fixture(resolver);
            fixture.grant(MediaLibraryPolicy.PERM_READ_EXTERNAL_STORAGE);
            String item = firstItem(fixture, firstAlbum(fixture));
            int encodes = android.util.Base64.encodes;
            JSONObject thumbnail = fixture.perform(thumbnail(item)).getJSONObject("result").getJSONObject("thumbnail");
            assertEq(java.util.Base64.getEncoder().encodeToString(SAMPLE_JPEG), thumbnail.getString("dataBase64"),
                    "API 24 thumbnail exports standard padded Base64");
            assertEq(encodes + 1, android.util.Base64.encodes, "API 24 thumbnail uses the Android encoder");
        } finally {
            Build.VERSION.SDK_INT = previous;
        }
    }

    private static void testSeparatePermissionGroups() throws Exception {
        String photo = MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES;
        String video = MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO;
        List<String> queries = new ArrayList<>();
        Fixture[] owner = new Fixture[1];
        ContentResolver resolver = new ContentResolver() {
            @Override
            public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order,
                    CancellationSignal signal) {
                boolean videoQuery = uri.toString().contains("/video/");
                queries.add(videoQuery ? "video" : "photo");
                if (videoQuery && !owner[0].activity.grantedPermissions.contains(video)) {
                    throw new SecurityException("video collection is private");
                }
                return super.query(uri, projection, selection, args, order, signal);
            }
        };
        resolver.imageRows.addAll(sampleResolver().imageRows);
        resolver.videoRows.addAll(sampleResolver().videoRows);
        Fixture fixture = new Fixture(resolver);
        owner[0] = fixture;
        fixture.grant(photo);

        assertEq("completed", fixture.perform(albums("photo")).getString("status"), "photo-only access works");
        queries.clear();
        JSONObject mixed = fixture.perform(albums("mixed"));
        assertEq("completed", mixed.getString("status"), "mixed request can read the granted collection");
        assertEq("partial", mixed.getJSONObject("result").getString("access"), "mixed access is partial");
        assertEq(Collections.singletonList("photo"), queries, "mixed request only queries the granted collection");

        JSONObject status = fixture.perform(new JSONObject().put("operation", "access-status").put("kind", "video"));
        assertEq("none", status.getJSONObject("result").getString("access"), "photo grant does not mark video asked");
        fixture.host.autoGrantPermissions = true;
        assertEq("completed", fixture.perform(albums("video")).getString("status"), "first video request can prompt");
        assertEq(1, fixture.host.permissionRequests.get(), "one video permission prompt");
    }

    private static void testSelectedPermissionGroups() throws Exception {
        ContentResolver resolver = sampleResolver();
        resolver.rowOwners.put(201L, "dev.gofastr.test");
        Fixture fixture = new Fixture(resolver);
        fixture.host.autoGrantPermissions = true;
        fixture.host.grantPartialOnly = true;

        JSONObject photos = fixture.perform(albums("photo")).getJSONObject("result");
        assertEq("partial", photos.getString("access"), "the photo prompt grants selected photos");
        assertEq(1, fixture.host.permissionRequests.get(), "one photo prompt");

        JSONObject videoStatus = new JSONObject().put("operation", "access-status").put("kind", "video");
        String beforeVideo = fixture.perform(videoStatus).getJSONObject("result").getString("access");
        fixture.host.autoGrantPermissions = false;
        JSONObject videos = fixture.perform(albums("video"));
        assertEq(2, fixture.host.permissionRequests.get(), "selected photos leave the first video prompt available");
        assertEq("none", beforeVideo, "selected photo permission alone grants no video access");
        assertTrue(fixture.host.lastPermissionRequest.contains(MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO),
                "second prompt requests video access");
        assertTrue(fixture.host.lastPermissionRequest.contains(MediaLibraryPolicy.PERM_READ_MEDIA_VISUAL_USER_SELECTED),
                "second prompt supports selecting videos");
        assertTrue(!fixture.host.lastPermissionRequest.contains(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES),
                "second prompt does not request photo access");
        assertEq("denied", videos.getString("status"), "an existing selected photo grant does not satisfy the video prompt");
        assertEq("denied", fixture.perform(videoStatus).getJSONObject("result").getString("access"),
                "a denied video prompt is recorded for video");
        assertEq("denied", fixture.perform(albums("video")).getString("status"), "video prompt is not repeated");
        assertEq(2, fixture.host.permissionRequests.get(), "denial does not prompt again");
        assertEq("partial", fixture.perform(albums("photo")).getJSONObject("result").getString("access"),
                "denying video leaves selected photo access intact");

        resolver.rowOwners.clear();
        assertEq("partial", fixture.perform(videoStatus).getJSONObject("result").getString("access"),
                "a later video selection is recognized");
    }

    private static JSONObject selectedReadRequest(String operation, String album, String item) throws Exception {
        switch (operation) {
            case "list-albums": return albums("photo");
            case "browse-album": return browse(album);
            case "thumbnail": return thumbnail(item);
            default: throw new AssertionError(operation);
        }
    }

    private static void testQueuedSelectedResult(String operation, boolean finalDelivery) throws Exception {
        ContentResolver resolver = sampleResolver();
        Fixture fixture = new Fixture(resolver);
        fixture.selectPhotos();
        String album = firstAlbum(fixture);
        String item = firstItem(fixture, album);
        JSONObject request = selectedReadRequest(operation, album, item);

        fixture.host.deferPost = true;
        List<JSONObject> results = new ArrayList<>();
        fixture.adapter.perform(fixture.host, request, true, null, results::add);
        assertTrue(!fixture.host.pendingPosts.isEmpty(), "worker queued a result");
        assertEq(0, results.size(), "worker has not published the result");
        if (finalDelivery) {
            fixture.host.pendingPosts.removeFirst().run();
            assertEq(1, fixture.host.pendingPosts.size(), "verification queued final delivery");
            assertEq(0, results.size(), "verification does not publish directly");
        }
        resolver.imageRows.remove(0);
        fixture.host.drainPosts();
        fixture.host.deferPost = false;

        assertEq(1, results.size(), "queued operation settles once");
        assertEq("denied", results.get(0).getString("status"), "removed row fences the queued " + operation);
        assertTrue(!results.get(0).has("result"), "denial carries no media data");
        assertEq("failed", fixture.perform(thumbnail(item)).getString("status"), "removed item handle is invalidated");
        assertEq("failed", fixture.perform(browse(album)).getString("status"), "old album handle is invalidated");
        JSONObject refreshed = fixture.perform(albums("photo")).getJSONObject("result");
        assertEq("partial", refreshed.getString("access"), "photo access remains partial");
        assertEq(1, refreshed.getJSONArray("albums").getJSONObject(0).getInt("itemCount"), "surviving row remains visible");
    }

    private static void testFinishingQueuedResult(String operation) throws Exception {
        Fixture fixture = new Fixture(sampleResolver());
        fixture.selectPhotos();
        String album = firstAlbum(fixture);
        JSONObject request = selectedReadRequest(operation, album, firstItem(fixture, album));
        List<JSONObject> results = new ArrayList<>();
        fixture.host.deferPost = true;
        fixture.adapter.perform(fixture.host, request, true, null, results::add);
        fixture.host.pendingPosts.removeFirst().run();
        assertEq(1, fixture.host.pendingPosts.size(), "verification queued final delivery");
        assertEq(0, results.size(), "verification does not publish directly");

        fixture.activity.finishing = true;
        fixture.host.drainPosts();
        assertEq(1, results.size(), "finishing owner settles once");
        assertEq("cancelled", results.get(0).getString("status"), "finishing owner cancels " + operation);
        assertTrue(!results.get(0).has("result"), "cancellation carries no media data");
    }

    private static void testFinalSelectedVerificationTimeout() throws Exception {
        Fixture fixture = new Fixture(sampleResolver());
        fixture.selectPhotos();
        List<JSONObject> results = new ArrayList<>();
        fixture.host.deferPost = true;
        fixture.adapter.perform(fixture.host, albums("photo"), true, null, results::add);
        fixture.host.pendingPosts.removeFirst().run();
        fixture.host.runAsync = true;

        fixture.host.drainPosts();
        assertTrue(fixture.host.deferredWork != null, "final delivery scheduled a worker");
        assertEq(1, results.size(), "timed-out read settles once");
        assertEq("denied", results.get(0).getString("status"), "unverified rows are denied");
        assertTrue(!results.get(0).has("result"), "timeout carries no media data");

        fixture.host.deferredWork.run();
        fixture.host.drainPosts();
        assertEq(1, results.size(), "late verification cannot settle again");
        fixture.host.runAsync = false;
        fixture.host.deferPost = false;
        assertEq("completed", fixture.perform(albums("photo")).getString("status"), "a fresh read can complete");
    }

    private static void testInFlightVerificationTimeouts() throws Exception {
        int workerCount = 4;
        CountDownLatch releaseProvider = new CountDownLatch(1);
        CountDownLatch releaseCancellation = new CountDownLatch(1);
        CountDownLatch cancellationStarted = new CountDownLatch(1);
        AtomicReference<CountDownLatch> verificationStarted = new AtomicReference<>();
        AtomicInteger providerCalls = new AtomicInteger();
        ContentResolver resolver = new ContentResolver() {
            @Override
            public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order,
                    CancellationSignal signal) {
                CountDownLatch started = verificationStarted.get();
                if (started != null && projection.length == 1 && "_id".equals(projection[0])) {
                    providerCalls.incrementAndGet();
                    signal.setOnCancelListener(() -> {
                        cancellationStarted.countDown();
                        awaitRelease(releaseCancellation);
                    });
                    started.countDown();
                    awaitRelease(releaseProvider);
                }
                return super.query(uri, projection, selection, args, order, signal);
            }
        };
        resolver.imageRows.addAll(sampleResolver().imageRows);
        Fixture fixture = new Fixture(resolver);
        fixture.selectPhotos();
        fixture.host.deferPost = true;
        ExecutorService workers = Executors.newFixedThreadPool(workerCount);
        ExecutorService delivery = Executors.newSingleThreadExecutor();
        List<JSONObject> results = new ArrayList<>();
        try {
            for (int attempt = 0; attempt < workerCount; attempt++) {
                fixture.adapter.perform(fixture.host, albums("photo"), true, null, results::add);
                fixture.host.pendingPosts.removeFirst().run();

                // Start the timeout with the provider blocked or the worker already returned.
                CountDownLatch enteredOrReturned = new CountDownLatch(1);
                verificationStarted.set(enteredOrReturned);
                fixture.host.workerExecutor = work -> {
                    workers.execute(() -> {
                        try {
                            work.run();
                        } finally {
                            enteredOrReturned.countDown();
                        }
                    });
                    awaitRelease(enteredOrReturned);
                };
                delivery.submit(fixture.host::drainPosts).get(5, TimeUnit.SECONDS);
                fixture.host.workerExecutor = null;
                verificationStarted.set(null);

                assertEq(attempt + 1, results.size(), "each timed-out read settles once");
                JSONObject result = results.get(attempt);
                assertEq("denied", result.getString("status"), "unverified rows are denied");
                assertTrue(!result.has("result"), "timeout carries no media data");
            }

            CountDownLatch freshWork = new CountDownLatch(1);
            workers.execute(freshWork::countDown);
            assertTrue(freshWork.await(5, TimeUnit.SECONDS), "timed-out queries starved the shared workers");
            assertTrue(cancellationStarted.await(5, TimeUnit.SECONDS), "the provider signal was cancelled");
            assertEq(1, providerCalls.get(), "a blocked provider occupies at most one shared worker");
        } finally {
            releaseCancellation.countDown();
            releaseProvider.countDown();
            delivery.shutdownNow();
            workers.shutdownNow();
        }
    }

    private static void awaitRelease(CountDownLatch release) {
        for (;;) {
            try {
                assertTrue(release.await(10, TimeUnit.SECONDS), "timed out waiting for the test to release a worker");
                return;
            } catch (InterruptedException ignored) {
                // The provider can keep waiting after the caller interrupts its worker.
            }
        }
    }

    private static void testPauseQueuedResult(String operation) throws Exception {
        Fixture fixture = new Fixture(sampleResolver());
        fixture.selectPhotos();
        String album = firstAlbum(fixture);
        JSONObject request = selectedReadRequest(operation, album, firstItem(fixture, album));
        List<JSONObject> results = new ArrayList<>();
        fixture.host.deferPost = true;
        for (boolean verified : new boolean[]{false, true}) {
            results.clear();
            fixture.adapter.perform(fixture.host, request, true, null, results::add);
            assertTrue(!fixture.host.pendingPosts.isEmpty(), "worker queued a result");
            if (verified) {
                fixture.host.pendingPosts.removeFirst().run();
                assertTrue(!fixture.host.pendingPosts.isEmpty(), "worker queued final publication");
                assertEq(0, results.size(), "verification does not publish directly");
            }
            fixture.app.dispatchPaused(fixture.activity);
            fixture.app.dispatchResumed(fixture.activity);
            fixture.host.drainPosts();

            assertEq(1, results.size(), "queued operation settles once");
            assertEq("cancelled", results.get(0).getString("status"), "owner pause cancels queued " + operation);
            assertTrue(!results.get(0).has("result"), "cancellation carries no media data");
        }
        fixture.host.deferPost = false;
        assertEq("completed", fixture.perform(request).getString("status"), "resumed owner can make a fresh request");
    }

    private static void testPauseQueuedPicker() throws Exception {
        ContentResolver resolver = sampleResolver();
        resolver.streamBytes = SAMPLE_JPEG;
        Fixture fixture = new Fixture(resolver);
        fixture.host.chooseResult = Uri.parse("content://picker/asset");
        fixture.host.deferPost = true;
        List<JSONObject> results = new ArrayList<>();
        fixture.adapter.perform(fixture.host, pick(4096), true, null, results::add);
        assertTrue(!fixture.host.pendingPosts.isEmpty(), "picker queued a staged result");
        fixture.app.dispatchPaused(fixture.activity);
        fixture.app.dispatchResumed(fixture.activity);
        fixture.host.drainPosts();

        assertEq(1, results.size(), "staged pick settles once");
        assertEq("cancelled", results.get(0).getString("status"), "pause cancels the staged result");
        assertTrue(!results.get(0).has("result"), "cancellation carries no asset handle");
        fixture.host.deferPost = false;
        assertEq(0, fixture.perform(release("")).getJSONObject("result").getInt("released"),
                "cancelled picker left no staged assets");
    }

    private static void testSelectedQueriesOnWorker(boolean publicationOnly) throws Exception {
        Fixture[] active = {null};
        AtomicInteger queries = new AtomicInteger();
        ContentResolver resolver = new ContentResolver() {
            private void recordQuery() {
                if (active[0] != null) {
                    assertTrue(active[0].host.onWorker, "MediaStore queries run on a worker");
                    queries.incrementAndGet();
                }
            }

            @Override
            public Cursor query(Uri uri, String[] projection, android.os.Bundle args, CancellationSignal signal) {
                recordQuery();
                return super.query(uri, projection, args, signal);
            }

            @Override
            public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order,
                    CancellationSignal signal) {
                recordQuery();
                return super.query(uri, projection, selection, args, order, signal);
            }
        };
        resolver.imageRows.addAll(sampleResolver().imageRows);
        Fixture fixture = new Fixture(resolver);
        fixture.selectPhotos();
        String album = firstAlbum(fixture);
        JSONObject status = new JSONObject().put("operation", "access-status").put("kind", "photo");
        if (publicationOnly) {
            fixture.host.deferPost = true;
            List<JSONObject> results = new ArrayList<>();
            fixture.adapter.perform(fixture.host, browse(album), true, null, results::add);
            active[0] = fixture;
            fixture.host.drainPosts();
            assertEq(1, results.size(), "queued read settles once");
            assertEq("completed", results.get(0).getString("status"), "verified read completes");

            results.clear();
            fixture.adapter.perform(fixture.host, browse(album), true, null, results::add);
            fixture.host.runAsync = true;
            fixture.host.pendingPosts.removeFirst().run();
            assertTrue(fixture.host.deferredWork != null, "delivery queued a verification worker");
            int beforePause = queries.get();
            fixture.app.dispatchPaused(fixture.activity);
            fixture.host.drainPosts();
            fixture.host.deferredWork.run();
            fixture.host.drainPosts();
            assertEq(beforePause, queries.get(), "cancelled verification skips MediaStore");
            assertEq(1, results.size(), "cancelled read settles once");
            assertEq("cancelled", results.get(0).getString("status"), "pause cancels queued verification");
        } else {
            active[0] = fixture;
            assertEq("partial", fixture.perform(status).getJSONObject("result").getString("access"),
                    "selected access is detected");
            assertEq("completed", fixture.perform(browse(album)).getString("status"), "selected browse completes");
            Fixture prompted = new Fixture(resolver);
            active[0] = prompted;
            prompted.host.autoGrantPermissions = true;
            prompted.host.grantPartialOnly = true;
            assertEq("partial", prompted.perform(albums("photo")).getJSONObject("result").getString("access"),
                    "selected access is detected after the main-thread permission prompt");
        }
        assertTrue(queries.get() > 0, "the request exercised selected-media queries");
    }

    private static void testNarrowingDuringStoreReads() throws Exception {
        Runnable[] onRead = {null};
        ContentResolver resolver = new ContentResolver() {
            @Override
            public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order,
                    CancellationSignal signal) {
                Cursor cursor = super.query(uri, projection, selection, args, order, signal);
                if (onRead[0] != null) {
                    onRead[0].run();
                }
                return cursor;
            }

            @Override
            public android.graphics.Bitmap loadThumbnail(Uri uri, android.util.Size size, CancellationSignal signal)
                    throws IOException {
                onRead[0].run();
                return super.loadThumbnail(uri, size, signal);
            }
        };
        resolver.imageRows.addAll(sampleResolver().imageRows);
        Fixture fixture = new Fixture(resolver);
        String photo = MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES;
        fixture.grant(photo);
        String album = firstAlbum(fixture);

        onRead[0] = fixture::selectPhotos;
        assertEq("denied", fixture.perform(albums("photo")).getString("status"), "narrowed list is discarded");
        assertEq("failed", fixture.perform(browse(album)).getString("status"), "old album handle was invalidated");

        onRead[0] = null;
        fixture.grant(photo);
        String refreshedAlbum = firstAlbum(fixture);
        onRead[0] = fixture::selectPhotos;
        assertEq("denied", fixture.perform(browse(refreshedAlbum)).getString("status"), "narrowed page is discarded");

        onRead[0] = null;
        fixture.grant(photo);
        String item = firstItem(fixture, firstAlbum(fixture));
        onRead[0] = fixture::selectPhotos;
        assertEq("denied", fixture.perform(thumbnail(item)).getString("status"), "narrowed thumbnail is discarded");
        assertEq("failed", fixture.perform(thumbnail(item)).getString("status"), "old item handle was invalidated");

        onRead[0] = null;
        fixture.grant(photo);
        fixture.grant(MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO);
        onRead[0] = fixture::selectPhotos;
        assertEq("completed", fixture.perform(albums("video")).getString("status"),
                "photo permission does not fence a video-only read");

        onRead[0] = null;
        fixture.grant(photo);
        fixture.host.deferPost = true;
        List<JSONObject> results = new ArrayList<>();
        fixture.adapter.perform(fixture.host, albums("photo"), true, null, results::add);
        fixture.selectPhotos();
        fixture.host.drainPosts();
        assertEq(1, results.size(), "queued result settles once");
        assertEq("denied", results.get(0).getString("status"), "queued delivery rechecks permission");

        fixture.grant(photo);
        results.clear();
        fixture.adapter.perform(fixture.host, albums("photo"), true, null, results::add);
        fixture.host.pendingPosts.removeFirst().run();
        assertEq(0, results.size(), "verification queues final publication");
        fixture.selectPhotos();
        fixture.host.drainPosts();
        assertEq(1, results.size(), "verified result settles once");
        assertEq("denied", results.get(0).getString("status"), "final delivery rechecks the grant after worker verification");
        assertTrue(!results.get(0).has("result"), "revocation carries no media data");
    }

    private static void testSelectedItemRevalidation() throws Exception {
        AtomicInteger loads = new AtomicInteger();
        AtomicBoolean removeDuringLoad = new AtomicBoolean();
        ContentResolver resolver = new ContentResolver() {
            @Override
            public android.graphics.Bitmap loadThumbnail(Uri uri, android.util.Size size, CancellationSignal signal)
                    throws IOException {
                loads.incrementAndGet();
                if (removeDuringLoad.get()) {
                    imageRows.clear();
                }
                return super.loadThumbnail(uri, size, signal);
            }
        };
        resolver.imageRows.addAll(sampleResolver().imageRows);
        Fixture fixture = new Fixture(resolver);
        fixture.selectPhotos();
        String item = firstItem(fixture, firstAlbum(fixture));
        assertEq("completed", fixture.perform(thumbnail(item)).getString("status"), "selected row is readable");

        resolver.imageRows.clear();
        assertEq("denied", fixture.perform(thumbnail(item)).getString("status"), "removed row denied under same grant");
        assertEq(1, loads.get(), "removed row denied before thumbnail load");

        resolver.imageRows.addAll(sampleResolver().imageRows);
        String selected = firstItem(fixture, firstAlbum(fixture));
        removeDuringLoad.set(true);
        assertEq("denied", fixture.perform(thumbnail(selected)).getString("status"),
                "thumbnail discarded when selected row disappears during load");
    }

    private static void testPickerWorkerFailuresAndCancellation() throws Exception {
        AtomicInteger typeReads = new AtomicInteger();
        AtomicInteger nameReads = new AtomicInteger();
        RuntimeException[] failure = {null};
        Runnable[] afterType = {null};
        ContentResolver resolver = new ContentResolver() {
            @Override
            public String getType(Uri uri) {
                typeReads.incrementAndGet();
                if (failure[0] != null) {
                    throw failure[0];
                }
                if (afterType[0] != null) {
                    afterType[0].run();
                }
                return super.getType(uri);
            }

            @Override
            public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order) {
                nameReads.incrementAndGet();
                return super.query(uri, projection, selection, args, order);
            }
        };
        resolver.streamBytes = SAMPLE_JPEG;
        Fixture fixture = new Fixture(resolver);
        Uri content = Uri.parse("content://picker/asset");
        fixture.host.chooseResult = Uri.parse("file:///private.jpg");
        assertEq("failed", fixture.perform(pick(4096)).getString("status"), "non-content picker URI refused");
        assertEq(0, typeReads.get(), "invalid URI is rejected before metadata access");

        fixture.host.chooseResult = content;
        fixture.host.runAsync = true;
        List<JSONObject> results = new ArrayList<>();
        fixture.adapter.perform(fixture.host, pick(4096), true, null, results::add);
        fixture.app.dispatchPaused(fixture.activity);
        fixture.host.deferredWork.run();
        assertEq(1, results.size(), "delayed picker work settles once");
        assertEq("cancelled", results.get(0).getString("status"), "pause cancels queued picker");
        assertEq(0, typeReads.get(), "cancelled picker worker never reads MIME");

        fixture.app.dispatchResumed(fixture.activity);
        fixture.host.deferPicker = true;
        fixture.host.runAsync = false;
        results.clear();
        fixture.adapter.perform(fixture.host, pick(4096), true, null, results::add);
        fixture.app.dispatchPaused(fixture.activity);
        fixture.app.dispatchResumed(fixture.activity);
        fixture.host.pendingPicker.accept(content);
        assertEq(1, results.size(), "picker callback after owner resume cannot resettle the operation");
        assertEq(0, typeReads.get(), "stale picker callback never reads MIME");
        fixture.host.deferPicker = false;
        fixture.host.runAsync = true;
        results.clear();
        fixture.adapter.perform(fixture.host, pick(4096), true, null, results::add);
        afterType[0] = () -> fixture.app.dispatchPaused(fixture.activity);
        fixture.host.deferredWork.run();
        assertEq(1, results.size(), "cancellation during metadata settles once");
        assertEq(0, nameReads.get(), "picker skips display name lookup after cancellation");
        afterType[0] = null;

        fixture.app.dispatchResumed(fixture.activity);
        for (RuntimeException error : Arrays.asList(new IllegalStateException("private provider details"),
                new SecurityException("content://picker/private-grant"))) {
            failure[0] = error;
            results.clear();
            fixture.adapter.perform(fixture.host, pick(4096), true, null, results::add);
            fixture.host.deferredWork.run();
            assertEq(1, results.size(), "picker provider failure settles once");
            boolean denied = error instanceof SecurityException;
            assertEq(denied ? "denied" : "failed", results.get(0).getString("status"), "typed picker failure");
            assertEq(denied ? "Access to selected media was denied." : "Selected media could not be inspected.",
                    results.get(0).getString("message"), "picker errors omit private provider text");
        }

        failure[0] = null;
        fixture.host.runAsync = false;
        fixture.host.deferPicker = true;
        fixture.host.rejectWork = true;
        results.clear();
        fixture.adapter.perform(fixture.host, pick(4096), true, null, results::add);
        fixture.host.pendingPicker.accept(content);
        fixture.host.pendingPicker.accept(content);
        assertEq(1, results.size(), "late scheduling failure settles once");
        assertEq("Media library work could not be scheduled.", results.get(0).getString("message"),
                "scheduling failure omits executor details");
        fixture.host.rejectWork = false;
        fixture.host.deferPicker = false;
        assertEq("completed", fixture.perform(pick(4096)).getString("status"), "picker recovers after failure");
        fixture.perform(release(""));
    }

    private static JSONObject performAdmitted(Fixture fixture, JSONObject request, boolean admitted) throws Exception {
        List<JSONObject> results = new ArrayList<>();
        fixture.adapter.perform(fixture.host, request, admitted, null, results::add);
        assertEq(1, results.size(), "single settlement required");
        return results.get(0);
    }

    private static void assertRefused(JSONObject outcome, String message, String label) throws Exception {
        assertEq("cancelled", outcome.getString("status"), label + " is cancelled");
        assertEq(message, outcome.optString("message", ""), label + " uses the fixed message");
    }

    private static void testAdmittedActionGate() throws Exception {
        String pickRefusal = "Media picker requires a user action.";
        String promptRefusal = "Media library access prompt requires a user action.";
        ContentResolver resolver = sampleResolver();
        resolver.streamBytes = SAMPLE_JPEG;
        resolver.uriMimeType = "image/jpeg";
        resolver.uriDisplayName = "pick.jpg";
        Uri content = Uri.parse("content://picker/asset");

        // Not admitted: neither the picker nor a permission prompt starts, through any overload.
        Fixture refused = new Fixture(resolver);
        refused.host.chooseResult = content;
        refused.host.autoGrantPermissions = true;
        assertRefused(performAdmitted(refused, pick(4096), false), pickRefusal, "unadmitted pick-media");
        List<JSONObject> direct = new ArrayList<>();
        refused.adapter.perform(refused.host, pick(4096), direct::add);
        assertEq(1, direct.size(), "3-argument pick-media settles once");
        assertRefused(direct.get(0), pickRefusal, "3-argument pick-media");
        direct.clear();
        refused.adapter.perform(refused.host, pick(4096), false, direct::add);
        assertEq(1, direct.size(), "4-argument pick-media settles once");
        assertRefused(direct.get(0), pickRefusal, "4-argument unadmitted pick-media");
        assertEq(0, refused.host.chooseCount.get(), "unadmitted pick-media never opens the picker");

        assertRefused(performAdmitted(refused, albums("photo"), false), promptRefusal, "unadmitted list-albums prompt");
        direct.clear();
        refused.adapter.perform(refused.host, albums("photo"), direct::add);
        assertEq(1, direct.size(), "3-argument list-albums settles once");
        assertRefused(direct.get(0), promptRefusal, "3-argument list-albums prompt");
        direct.clear();
        refused.adapter.perform(refused.host, albums("photo"), false, direct::add);
        assertEq(1, direct.size(), "4-argument list-albums settles once");
        assertRefused(direct.get(0), promptRefusal, "4-argument unadmitted list-albums prompt");
        assertEq(0, refused.host.permissionRequests.get(), "unadmitted list-albums never prompts");

        // Not admitted: operations that never prompt keep working, and list-albums
        // completes without a prompt when access is already granted.
        JSONObject status = performAdmitted(refused, new JSONObject().put("operation", "access-status").put("kind", "photo"), false);
        assertEq("completed", status.getString("status"), "unadmitted access-status completes");
        assertEq("none", status.getJSONObject("result").getString("access"), "refusals did not change access");
        refused.grant(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);
        JSONObject listed = performAdmitted(refused, albums("photo"), false);
        assertEq("completed", listed.getString("status"), "unadmitted list-albums completes with a grant");
        String album = listed.getJSONObject("result").getJSONArray("albums").getJSONObject(0).getString("id");
        JSONObject page = performAdmitted(refused, browse(album), false);
        assertEq("completed", page.getString("status"), "unadmitted browse-album completes");
        String item = page.getJSONObject("result").getJSONArray("items").getJSONObject(0).getString("id");
        assertEq("completed", performAdmitted(refused, thumbnail(item), false).getString("status"),
                "unadmitted thumbnail completes");
        assertEq("completed", performAdmitted(refused, release(""), false).getString("status"),
                "unadmitted release completes");
        assertEq(0, refused.host.permissionRequests.get(), "read-only operations never prompt");
        assertEq(0, refused.host.chooseCount.get(), "read-only operations never open the picker");

        // Admitted: the prompt and the picker start.
        Fixture admitted = new Fixture(resolver);
        admitted.host.chooseResult = content;
        admitted.host.autoGrantPermissions = true;
        JSONObject prompted = performAdmitted(admitted, albums("photo"), true);
        assertEq("completed", prompted.getString("status"), "admitted list-albums completes after the prompt");
        assertEq(1, admitted.host.permissionRequests.get(), "admitted list-albums prompts");
        assertEq("completed", performAdmitted(admitted, pick(4096), true).getString("status"),
                "admitted pick-media completes");
        assertEq(1, admitted.host.chooseCount.get(), "admitted pick-media opens the picker");
        direct.clear();
        admitted.adapter.perform(admitted.host, pick(4096), true, direct::add);
        assertEq(1, direct.size(), "4-argument admitted pick-media settles once");
        assertEq("completed", direct.get(0).getString("status"), "4-argument overload forwards the flag");
        assertEq(2, admitted.host.chooseCount.get(), "4-argument admitted pick-media opens the picker");
        performAdmitted(admitted, release(""), false);
    }

    private static void testSkippedCursorRowsConsumeBudget() throws Exception {
        AtomicInteger visits = new AtomicInteger();
        AtomicInteger videoQueries = new AtomicInteger();
        ContentResolver resolver = new ContentResolver() {
            @Override
            public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order,
                    CancellationSignal signal) {
                if (uri.toString().contains("/video/")) {
                    videoQueries.incrementAndGet();
                    return super.query(uri, projection, selection, args, order, signal);
                }
                return new Cursor(Collections.singletonList("_id"), Collections.emptyList()) {
                    @Override public boolean moveToNext() { return visits.incrementAndGet() <= 5000; }
                    @Override public boolean isNull(int index) { return true; }
                };
            }
        };
        Fixture fixture = new Fixture(resolver);
        fixture.grant(MediaLibraryPolicy.PERM_READ_MEDIA_IMAGES);
        fixture.grant(MediaLibraryPolicy.PERM_READ_MEDIA_VIDEO);
        assertEq("completed", fixture.perform(albums("mixed")).getString("status"), "bounded scan completes");
        assertEq(4096, visits.get(), "skipped rows consume the scan budget");
        assertEq(0, videoQueries.get(), "scan budget is shared across collections");
    }

    private static void testProcessWideStagingLimits() throws Exception {
        AtomicInteger streamSize = new AtomicInteger(1);
        ContentResolver resolver = new ContentResolver() {
            @Override public InputStream openInputStream(Uri uri) {
                return new InputStream() {
                    private int remaining = streamSize.get();
                    @Override public int read() { return remaining-- > 0 ? 0 : -1; }
                    @Override public int read(byte[] buffer, int offset, int length) {
                        if (remaining == 0) {
                            return -1;
                        }
                        int read = Math.min(length, remaining);
                        remaining -= read;
                        return read;
                    }
                };
            }
        };
        Fixture fixture = new Fixture(resolver);
        fixture.host.chooseResult = Uri.parse("content://picker/item");
        try {
            String first = null;
            for (int i = 0; i < 16; i++) {
                JSONObject result = fixture.perform(pick(1));
                assertEq("completed", result.getString("status"), "item fits process staging quota");
                if (i == 0) {
                    first = result.getJSONObject("result").getJSONArray("items").getJSONObject(0).getString("id");
                }
            }
            assertEq("failed", fixture.perform(pick(1)).getString("status"), "repeated picks hit cumulative item limit");
            assertEq(1, fixture.perform(release(first)).getJSONObject("result").getInt("released"), "release one item");
            assertEq("completed", fixture.perform(pick(1)).getString("status"), "release restores item quota");
            fixture.perform(release(""));

            int itemBytes = 64 << 20;
            streamSize.set(itemBytes);
            for (int i = 0; i < 3; i++) {
                assertEq("completed", fixture.perform(pick(itemBytes)).getString("status"), "large item fits byte quota");
            }
            streamSize.set(itemBytes - 1);
            assertEq("completed", fixture.perform(pick(itemBytes)).getString("status"), "leave one cache byte free");
            streamSize.set(2);
            assertEq("failed", fixture.perform(pick(2)).getString("status"), "second byte exceeds cumulative byte limit");
            streamSize.set(1);
            assertEq("completed", fixture.perform(pick(1)).getString("status"), "failed copy rolls back the byte quota");
            assertEq("failed", fixture.perform(pick(1)).getString("status"), "cache is full at exact byte limit");
        } finally {
            fixture.perform(release(""));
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
