package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.ContentResolver;
import android.content.Intent;
import android.net.Uri;
import android.system.Os;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Queue;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executor;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.Consumer;
import java.util.regex.Pattern;

public class AndroidBookmarksFixture {
    private static final Pattern STRICT_ID = Pattern.compile("^bm-[0-9a-f]{32}$");

    public static void main(String[] args) throws Exception {
        File work = new File(args[0]);
        switch (args[1]) {
            case "existing": testExistingCases(work); break;
            case "owner-loss": testOwnerLossAfterResult(work); break;
            case "settlement": testOwnerLossBeforeSettlement(work); break;
            case "expiry": testDeletedDocumentOnReopen(work); break;
            case "oversized-store": testFailedStoreUpdate(work, true); break;
            case "failed-replacement": testFailedStoreUpdate(work, false); break;
            default: throw new AssertionError("Unknown scenario: " + args[1]);
        }
    }

    private static void testExistingCases(File work) throws Exception {
        testDiscovery(work);
        testPickRestartReopenAndList(work);
        testPickRefusalsAndCancellation(work);
        testRevokedGrantOnReopen(work);
        testOversizedReopenRejectedWhole(work);
        testForgetAndAlreadyRevokedForget(work);
        testMax32Cap(work);
        testAdmissionPauseOwnerLossAndDispose(work);
    }

    private static void testDiscovery(File work) {
        Activity host = new Activity(work);
        check(!DocumentBookmarks.available(host), "should be unavailable without OPEN_DOCUMENT handler");
        host.openDocumentAvailable = true;
        check(DocumentBookmarks.available(host), "should be available when OPEN_DOCUMENT resolves");
        check(host.launches == 0, "discovery must not launch picker");
        Intent intent = DocumentBookmarks.openDocumentIntent("*/*");
        check(Intent.ACTION_OPEN_DOCUMENT.equals(intent.action), "wrong action");
        check(intent.categories.contains(Intent.CATEGORY_OPENABLE), "missing CATEGORY_OPENABLE");
        int expectedFlags = Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION;
        check((intent.flags & expectedFlags) == expectedFlags, "missing persistable read flags");
    }

    private static void testPickRestartReopenAndList(File work) throws Exception {
        File dir = subDir(work, "restart");
        File store = new File(dir, "document_bookmarks.json");
        File cache = new File(dir, "cache");
        cache.mkdirs();

        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        byte[] content = "hello persisted SAF document payload across restart!".getBytes(StandardCharsets.UTF_8);
        Uri docUri = Uri.parse("content://com.example.provider/document/secret-42");
        resolver.putDocument(docUri, "nested/folder/report.pdf", "application/pdf", content.length, content);

        FakeBridge bridge = new FakeBridge(7);
        Executor direct = Runnable::run;
        DocumentBookmarks first = new DocumentBookmarks(host, bridge, direct, store, cache);

        AtomicReference<JSONObject> pickOut = new AtomicReference<>();
        JSONObject pickReq = JSON.object("pickBookmark", JSON.object("title", "Pin PDF", "extensions", new JSONArray(List.of(".pdf")), "maxBytes", 1024L));
        first.perform("task-pick", pickReq, true, "screen-1", pickOut::set);
        check(host.launches == 1 && host.lastRequestCode == DocumentBookmarks.PICK_REQUEST_CODE, "picker not launched");
        check(Intent.ACTION_OPEN_DOCUMENT.equals(host.lastIntent.action), "picker action mismatch");
        check((host.lastIntent.flags & Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION) != 0, "missing persistable flag");

        Intent resultIntent = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        resultIntent.data = docUri;
        check(first.activityResult(DocumentBookmarks.PICK_REQUEST_CODE, Activity.RESULT_OK, resultIntent), "activityResult not handled");

        JSONObject picked = pickOut.get();
        check(picked != null && "completed".equals(picked.optString("status")), "pick failed: " + picked);
        check("active".equals(picked.optString("grantStatus")), "pick grantStatus not active");
        check(!picked.toString().contains("content://"), "raw URI leaked in pick reply: " + picked);
        JSONObject bm = picked.optJSONObject("bookmark");
        check(bm != null, "missing bookmark object");
        String bookmarkId = bm.optString("id");
        check(STRICT_ID.matcher(bookmarkId).matches(), "bookmark ID not strict bm-32hex: " + bookmarkId);
        check("report.pdf".equals(bm.optString("name")), "leaf name not canonicalized: " + bm.optString("name"));
        check("application/pdf".equals(bm.optString("mediaType")), "wrong mediaType");
        check(bm.optLong("size", -1L) == content.length, "wrong size");
        check(resolver.takeCalls == 1, "takePersistableUriPermission not called");

        // Simulate full process restart: brand new DocumentBookmarks reading same storeFile.
        DocumentBookmarks restarted = new DocumentBookmarks(host, bridge, direct, store, cache);

        // list-bookmarks must report live active status without reading file bytes.
        AtomicReference<JSONObject> listOut = new AtomicReference<>();
        restarted.perform("task-list", JSON.object("listBookmarks", JSON.object()), true, "screen-2", listOut::set);
        JSONObject listed = listOut.get();
        check(listed != null && "completed".equals(listed.optString("status")), "list failed");
        check(resolver.openCalls == 0, "listBookmarks must not read file bytes");
        check(!listed.toString().contains("content://"), "raw URI leaked in list reply");
        JSONArray items = listed.optJSONArray("bookmarks");
        check(items != null && items.length() == 1, "expected 1 bookmark after restart");
        check(bookmarkId.equals(items.optJSONObject(0).optString("id")), "restarted bookmark ID mismatch");
        check("active".equals(items.optJSONObject(0).optString("status")), "restarted bookmark not active");

        // reopen-bookmark must stream exact bytes through StreamFiles.Bridge.
        AtomicReference<JSONObject> reopenOut = new AtomicReference<>();
        JSONObject reopenReq = JSON.object("reopenBookmark", JSON.object("bookmarkId", bookmarkId, "maxBytes", 1024L));
        restarted.perform("task-reopen", reopenReq, true, "screen-2", reopenOut::set);
        JSONObject reopened = reopenOut.get();
        check(reopened != null && "completed".equals(reopened.optString("status")), "reopen failed: " + reopened);
        check("active".equals(reopened.optString("grantStatus")), "reopen grantStatus not active");
        check(!reopened.toString().contains("content://"), "raw URI leaked in reopen reply");
        check(bridge.beginCalls == 1 && bridge.finishCalls == 1 && bridge.cancelCalls == 0, "unexpected bridge calls");
        check(Arrays.equals(content, bridge.importedBytes()), "streamed bytes mismatch");
        check("report.pdf".equals(bridge.lastName) && "application/pdf".equals(bridge.lastMediaType), "bridge metadata mismatch");
    }

    private static void testPickRefusalsAndCancellation(File work) {
        File dir = subDir(work, "pick-refusals");
        File store = new File(dir, "document_bookmarks.json");
        File cache = new File(dir, "cache");
        cache.mkdirs();

        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        FakeBridge bridge = new FakeBridge(16);
        DocumentBookmarks bm = new DocumentBookmarks(host, bridge, Runnable::run, store, cache);

        // 1. User cancels picker.
        AtomicReference<JSONObject> out = new AtomicReference<>();
        bm.perform("pick-1", JSON.object("pickBookmark", JSON.object("title", "Pick", "maxBytes", 100L)), true, "s", out::set);
        bm.activityResult(DocumentBookmarks.PICK_REQUEST_CODE, Activity.RESULT_CANCELED, null);
        check("cancelled".equals(out.get().optString("status")), "cancelled pick not cancelled");
        check(resolver.takeCalls == 0, "cancelled pick took permission");

        // 2. OS throws SecurityException on takePersistableUriPermission.
        Uri deniedUri = Uri.parse("content://provider/denied/1");
        resolver.putDocument(deniedUri, "a.txt", "text/plain", 4, "data".getBytes(StandardCharsets.UTF_8));
        resolver.takeException = new SecurityException("denied content://provider/denied/1");
        out.set(null);
        bm.perform("pick-2", JSON.object("pickBookmark", JSON.object("title", "Pick", "maxBytes", 100L)), true, "s", out::set);
        Intent data = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        data.data = deniedUri;
        bm.activityResult(DocumentBookmarks.PICK_REQUEST_CODE, Activity.RESULT_OK, data);
        check("denied".equals(out.get().optString("status")), "security refusal must settle denied: " + out.get());
        check(!out.get().toString().contains("content://"), "URI leaked on security denial");
        resolver.takeException = null;

        // 3. OS throws UnsupportedOperationException on takePersistableUriPermission.
        resolver.takeException = new UnsupportedOperationException("no persistable grants");
        out.set(null);
        bm.perform("pick-3", JSON.object("pickBookmark", JSON.object("title", "Pick", "maxBytes", 100L)), true, "s", out::set);
        bm.activityResult(DocumentBookmarks.PICK_REQUEST_CODE, Activity.RESULT_OK, data);
        check("unsupported".equals(out.get().optString("status")), "unsupported refusal must settle unsupported");
        resolver.takeException = null;

        // 4. OS silently drops persistable grant (not present in getPersistedUriPermissions).
        resolver.silentDropPersist = true;
        out.set(null);
        bm.perform("pick-4", JSON.object("pickBookmark", JSON.object("title", "Pick", "maxBytes", 100L)), true, "s", out::set);
        bm.activityResult(DocumentBookmarks.PICK_REQUEST_CODE, Activity.RESULT_OK, data);
        check("denied".equals(out.get().optString("status")), "silent drop must settle denied");
        resolver.silentDropPersist = false;

        // 5. Disallowed extension cleans up newly taken persistable grant.
        Uri exeUri = Uri.parse("content://provider/bad/1");
        resolver.putDocument(exeUri, "tool.exe", "application/octet-stream", 4, "data".getBytes(StandardCharsets.UTF_8));
        out.set(null);
        bm.perform("pick-5", JSON.object("pickBookmark", JSON.object("title", "Pick", "extensions", new JSONArray(List.of(".txt")), "maxBytes", 100L)), true, "s", out::set);
        Intent exeIntent = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        exeIntent.data = exeUri;
        bm.activityResult(DocumentBookmarks.PICK_REQUEST_CODE, Activity.RESULT_OK, exeIntent);
        check("failed".equals(out.get().optString("status")), "disallowed extension must fail");
        check(resolver.persisted.isEmpty(), "rejected extension leaked persistable grant");

        // 6. Non-content URI rejected.
        out.set(null);
        bm.perform("pick-6", JSON.object("pickBookmark", JSON.object("title", "Pick", "maxBytes", 100L)), true, "s", out::set);
        Intent fileIntent = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        fileIntent.data = Uri.parse("file:///etc/passwd");
        bm.activityResult(DocumentBookmarks.PICK_REQUEST_CODE, Activity.RESULT_OK, fileIntent);
        check("failed".equals(out.get().optString("status")), "file:// URI must fail");

        // Confirm store is still empty.
        out.set(null);
        bm.perform("pick-7", JSON.object("listBookmarks", JSON.object()), true, "s", out::set);
        check(out.get().optJSONArray("bookmarks").length() == 0, "refused picks should not persist entries");
    }

    private static void testRevokedGrantOnReopen(File work) {
        File dir = subDir(work, "revoked");
        File store = new File(dir, "document_bookmarks.json");
        File cache = new File(dir, "cache");
        cache.mkdirs();

        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        FakeBridge bridge = new FakeBridge(16);
        DocumentBookmarks bm = new DocumentBookmarks(host, bridge, Runnable::run, store, cache);

        // Path A: getPersistedUriPermissions() becomes empty.
        Uri uriA = Uri.parse("content://provider/revoked/a");
        resolver.putDocument(uriA, "a.txt", "text/plain", 3, "abc".getBytes(StandardCharsets.UTF_8));
        String idA = pickOne(bm, uriA);
        resolver.persisted.clear();

        // listBookmarks shows revoked without reading bytes.
        AtomicReference<JSONObject> out = new AtomicReference<>();
        bm.perform("list", JSON.object("listBookmarks", JSON.object()), true, "s", out::set);
        check("revoked".equals(out.get().optJSONArray("bookmarks").optJSONObject(0).optString("status")), "list must mark revoked");
        check(resolver.openCalls == 0, "list must not open input stream");

        out.set(null);
        bm.perform("reopen-a", JSON.object("reopenBookmark", JSON.object("bookmarkId", idA, "maxBytes", 100L)), true, "s", out::set);
        check("denied".equals(out.get().optString("status")), "revoked reopen status != denied: " + out.get());
        check("revoked".equals(out.get().optString("grantStatus")), "revoked reopen grantStatus != revoked");
        check(!out.get().toString().contains("content://"), "raw URI leaked on revoked reopen");
        check(bridge.beginCalls == 0 && bridge.finishCalls == 0 && bridge.releaseCalls == 1, "revoked reopen touched import stream");

        // Path B: openInputStream throws SecurityException despite persisted list entry.
        Uri uriB = Uri.parse("content://provider/revoked/b");
        resolver.putDocument(uriB, "b.txt", "text/plain", 3, "abc".getBytes(StandardCharsets.UTF_8));
        String idB = pickOne(bm, uriB);
        resolver.openException = new SecurityException("Permission Denial: content://provider/revoked/b");
        out.set(null);
        bm.perform("reopen-b", JSON.object("reopenBookmark", JSON.object("bookmarkId", idB, "maxBytes", 100L)), true, "s", out::set);
        check("denied".equals(out.get().optString("status")), "SecurityException reopen status != denied");
        check("revoked".equals(out.get().optString("grantStatus")), "SecurityException reopen grantStatus != revoked");
        check(!out.get().toString().contains("content://"), "raw URI leaked from SecurityException");
        check(bridge.beginCalls == 0 && bridge.finishCalls == 0 && bridge.releaseCalls == 2, "SecurityException reopen opened stream");
        resolver.openException = null;
    }

    private static void testDeletedDocumentOnReopen(File work) {
        File dir = subDir(work, "deleted");
        File store = new File(dir, "document_bookmarks.json");
        File cache = new File(dir, "cache");
        cache.mkdirs();

        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        FakeBridge bridge = new FakeBridge(16);
        DocumentBookmarks bm = new DocumentBookmarks(host, bridge, Runnable::run, store, cache);

        Uri uri = Uri.parse("content://provider/deleted/1");
        resolver.putDocument(uri, "gone.txt", "text/plain", 5, "hello".getBytes(StandardCharsets.UTF_8));
        String id = pickOne(bm, uri);
        String shared = pickOne(bm, uri);
        resolver.openException = new FileNotFoundException("Deleted content://provider/deleted/1");

        reopenExpired(bm, id);
        check(resolver.persisted.size() == 1 && resolver.releaseCalls == 0, "expiry released a shared grant");
        JSONArray remaining = listBookmarks(bm);
        check(remaining.length() == 1 && shared.equals(remaining.optJSONObject(0).optString("id")),
                "expiry removed the other bookmark for the same URI");

        reopenExpired(bm, shared);
        check(resolver.persisted.isEmpty() && resolver.releaseCalls == 1, "last expired bookmark orphaned the grant");
        check(listBookmarks(bm).length() == 0, "stale deleted entry not pruned");
        check(bridge.beginCalls == 0 && bridge.finishCalls == 0 && bridge.releaseCalls == 2, "deleted doc did not release streams");
    }

    private static void reopenExpired(DocumentBookmarks bm, String id) {
        AtomicReference<JSONObject> out = new AtomicReference<>();
        bm.perform("reopen-del", JSON.object("reopenBookmark", JSON.object("bookmarkId", id, "maxBytes", 100L)), true, "s", out::set);
        check("failed".equals(out.get().optString("status")), "deleted doc status != failed: " + out.get());
        check("expired".equals(out.get().optString("grantStatus")), "deleted doc grantStatus != expired");
        check(!out.get().toString().contains("content://"), "raw URI leaked from FileNotFoundException");
    }

    private static void testOversizedReopenRejectedWhole(File work) {
        File dir = subDir(work, "oversized");
        File store = new File(dir, "document_bookmarks.json");
        File cache = new File(dir, "cache");
        cache.mkdirs();

        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        FakeBridge bridge = new FakeBridge(4);
        DocumentBookmarks bm = new DocumentBookmarks(host, bridge, Runnable::run, store, cache);

        Uri uri = Uri.parse("content://provider/big/1");
        byte[] big = "01234567890123456789".getBytes(StandardCharsets.UTF_8);
        // Unknown declared size (-1) so limit is enforced during streaming.
        resolver.putDocument(uri, "big.bin", "application/octet-stream", -1L, big);
        String id = pickOne(bm, uri);

        AtomicReference<JSONObject> out = new AtomicReference<>();
        bm.perform("reopen-big", JSON.object("reopenBookmark", JSON.object("bookmarkId", id, "maxBytes", 10L)), true, "s", out::set);
        check("failed".equals(out.get().optString("status")), "oversized reopen must fail: " + out.get());
        check(bridge.finishCalls == 0 && bridge.cancelCalls == 1 && bridge.releaseCalls == 1, "oversized reopen did not abort/release cleanly");

        // Bookmark itself remains valid and can reopen with a larger limit.
        out.set(null);
        bm.perform("reopen-ok", JSON.object("reopenBookmark", JSON.object("bookmarkId", id, "maxBytes", 64L)), true, "s", out::set);
        check("completed".equals(out.get().optString("status")), "reopen with larger limit failed");
        check(Arrays.equals(big, bridge.importedBytes()), "reopen bytes mismatch");
    }

    private static void testForgetAndAlreadyRevokedForget(File work) {
        File dir = subDir(work, "forget");
        File store = new File(dir, "document_bookmarks.json");
        File cache = new File(dir, "cache");
        cache.mkdirs();

        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        FakeBridge bridge = new FakeBridge(16);
        DocumentBookmarks bm = new DocumentBookmarks(host, bridge, Runnable::run, store, cache);

        Uri uri = Uri.parse("content://provider/forget/1");
        resolver.putDocument(uri, "keep.txt", "text/plain", 4, "keep".getBytes(StandardCharsets.UTF_8));
        String id = pickOne(bm, uri);

        AtomicReference<JSONObject> out = new AtomicReference<>();
        bm.perform("forget-1", JSON.object("forgetBookmark", JSON.object("bookmarkId", id)), true, "s", out::set);
        check("completed".equals(out.get().optString("status")), "forget failed");
        check("revoked".equals(out.get().optString("grantStatus")), "forget grantStatus != revoked");
        check(resolver.releaseCalls == 1 && resolver.persisted.isEmpty(), "releasePersistableUriPermission not called");

        // Subsequent reopen must fail cleanly with expired grantStatus.
        out.set(null);
        bm.perform("reopen-gone", JSON.object("reopenBookmark", JSON.object("bookmarkId", id, "maxBytes", 64L)), true, "s", out::set);
        check("failed".equals(out.get().optString("status")) && "expired".equals(out.get().optString("grantStatus")),
                "reopen after forget did not report expired: " + out.get());
        check(bridge.releaseCalls == 1, "reopen after forget did not release bridge");

        // Forget ignores already-revoked SecurityException.
        Uri uri2 = Uri.parse("content://provider/forget/2");
        resolver.putDocument(uri2, "two.txt", "text/plain", 3, "two".getBytes(StandardCharsets.UTF_8));
        String id2 = pickOne(bm, uri2);
        resolver.releaseException = new SecurityException("already revoked");
        out.set(null);
        bm.perform("forget-2", JSON.object("forgetBookmark", JSON.object("bookmarkId", id2)), true, "s", out::set);
        check("completed".equals(out.get().optString("status")), "forget with already-revoked SecurityException failed");
        resolver.releaseException = null;
    }

    private static void testMax32Cap(File work) {
        File dir = subDir(work, "cap");
        File store = new File(dir, "document_bookmarks.json");
        File cache = new File(dir, "cache");
        cache.mkdirs();

        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        FakeBridge bridge = new FakeBridge(16);
        DocumentBookmarks bm = new DocumentBookmarks(host, bridge, Runnable::run, store, cache);

        for (int i = 0; i < DocumentBookmarks.MAX_BOOKMARKS; i++) {
            Uri uri = Uri.parse("content://provider/cap/" + i);
            resolver.putDocument(uri, "f" + i + ".txt", "text/plain", 1, "x".getBytes(StandardCharsets.UTF_8));
            String id = pickOne(bm, uri);
            check(STRICT_ID.matcher(id).matches(), "bad id at " + i);
        }
        int launchesBefore = host.launches;
        AtomicReference<JSONObject> out = new AtomicReference<>();
        bm.perform("cap-33", JSON.object("pickBookmark", JSON.object("title", "Over cap", "maxBytes", 64L)), true, "s", out::set);
        check("failed".equals(out.get().optString("status")), "33rd bookmark was allowed");
        check(host.launches == launchesBefore, "picker launched despite hitting max-32 cap");
    }

    private static void testAdmissionPauseOwnerLossAndDispose(File work) throws Exception {
        File dir = subDir(work, "lifecycle");
        File store = new File(dir, "document_bookmarks.json");
        File cache = new File(dir, "cache");
        cache.mkdirs();

        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        FakeBridge bridge = new FakeBridge(4);
        ExecutorService pool = Executors.newFixedThreadPool(2);
        try {
            DocumentBookmarks bm = new DocumentBookmarks(host, bridge, Runnable::run, store, cache);
            Uri uri = Uri.parse("content://provider/life/1");
            resolver.putDocument(uri, "life.txt", "text/plain", 8, "12345678".getBytes(StandardCharsets.UTF_8));
            String id = pickOne(bm, uri);

            // 1. admittedAction == false is cancelled immediately for all ops.
            AtomicReference<JSONObject> out = new AtomicReference<>();
            int launches = host.launches;
            bm.perform("unadmitted-pick", JSON.object("pickBookmark", JSON.object("title", "Pick", "maxBytes", 64L)), false, "s", out::set);
            check("cancelled".equals(out.get().optString("status")) && host.launches == launches, "unadmitted pick ran");
            out.set(null);
            int releasesBefore = bridge.releaseCalls;
            bm.perform("unadmitted-reopen", JSON.object("reopenBookmark", JSON.object("bookmarkId", id, "maxBytes", 64L)), false, "s", out::set);
            check("cancelled".equals(out.get().optString("status")) && bridge.releaseCalls == releasesBefore + 1, "unadmitted reopen did not release bridge");

            // 2. ownerLost cancels matching owner's pending pick, ignores other owner.
            out.set(null);
            Object ownerA = new Object(), ownerB = new Object();
            bm.perform("pick-owner", JSON.object("pickBookmark", JSON.object("title", "Pick", "maxBytes", 64L)), true, ownerA, out::set);
            bm.ownerLost(ownerB);
            check(out.get() == null, "unrelated ownerLost cancelled pick");
            bm.ownerLost(ownerA);
            check("cancelled".equals(out.get().optString("status")), "ownerLost did not cancel pick");
            // Late activityResult is ignored.
            Intent late = new Intent(Intent.ACTION_OPEN_DOCUMENT);
            late.data = uri;
            bm.activityResult(DocumentBookmarks.PICK_REQUEST_CODE, Activity.RESULT_OK, late);

            // 3. pause cancels an in-flight reopen stream without calling finishImport.
            CountDownLatch reading = new CountDownLatch(1);
            CountDownLatch closed = new CountDownLatch(1);
            resolver.customStream = new InputStream() {
                private int step;
                @Override public int read(byte[] b, int off, int len) throws IOException {
                    if (step++ == 0) {
                        b[off] = 'a';
                        reading.countDown();
                        return 1;
                    }
                    try {
                        closed.await(5, TimeUnit.SECONDS);
                    } catch (InterruptedException ignored) {}
                    throw new IOException("stream closed on pause");
                }
                @Override public int read() { return -1; }
                @Override public void close() { closed.countDown(); }
            };
            DocumentBookmarks asyncBm = new DocumentBookmarks(host, bridge, pool, store, cache);
            CountDownLatch settled = new CountDownLatch(1);
            AtomicReference<JSONObject> pausedOut = new AtomicReference<>();
            int finishesBefore = bridge.finishCalls;
            asyncBm.perform("reopen-pause", JSON.object("reopenBookmark", JSON.object("bookmarkId", id, "maxBytes", 64L)), true, ownerA, res -> {
                pausedOut.set(res);
                settled.countDown();
            });
            check(reading.await(5, TimeUnit.SECONDS), "reopen worker did not start reading");
            asyncBm.pause();
            check(settled.await(5, TimeUnit.SECONDS), "paused reopen did not settle");
            check("cancelled".equals(pausedOut.get().optString("status")), "paused reopen status != cancelled: " + pausedOut.get());
            check(bridge.finishCalls == finishesBefore, "paused reopen called finishImport");
            check(closed.await(5, TimeUnit.SECONDS), "paused reopen did not close stream");

            // 4. dispose suppresses future operations and releases active stream.
            asyncBm.dispose();
            AtomicReference<JSONObject> afterDispose = new AtomicReference<>();
            asyncBm.perform("after-dispose", JSON.object("listBookmarks", JSON.object()), true, ownerA, afterDispose::set);
            check(afterDispose.get() == null, "disposed instance still ran perform");
            resolver.customStream = null;
        } finally {
            pool.shutdownNow();
        }
    }

    private static void testOwnerLossAfterResult(File work) {
        File dir = subDir(work, "pick-owner-loss");
        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        Uri uri = Uri.parse("content://provider/abandoned");
        resolver.putDocument(uri, "file.txt", "text/plain", 1, new byte[]{42});
        DocumentBookmarks bm = new DocumentBookmarks(host, new FakeBridge(16), Runnable::run);
        Object owner = new Object();
        List<JSONObject> outcomes = new ArrayList<>();

        resolver.queryHook = () -> bm.ownerLost(owner);
        launchPick(bm, owner, outcomes::add);
        deliverPick(bm, uri);
        check(resolver.persisted.isEmpty(), "abandoned pick retained a persisted grant");
        check(resolver.takeCalls == 0, "abandoned pick acquired a persisted grant after owner loss");
        check(listBookmarks(bm).length() == 0, "abandoned pick retained a bookmark");
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")),
                "abandoned pick did not settle cancelled once: " + outcomes);
    }

    private static void testOwnerLossBeforeSettlement(File work) {
        File dir = subDir(work, "pick-settlement");
        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        Uri uri = Uri.parse("content://provider/settlement");
        resolver.putDocument(uri, "file.txt", "text/plain", 1, new byte[]{42});
        DocumentBookmarks bm = new DocumentBookmarks(host, new FakeBridge(16), Runnable::run);
        String existing = pickOne(bm, uri);
        Queue<Runnable> ui = new ArrayDeque<>();
        host.ui = ui::add;
        Object owner = new Object();
        List<JSONObject> outcomes = new ArrayList<>();

        launchPick(bm, owner, outcomes::add);
        deliverPick(bm, uri);
        check(ui.size() == 1 && outcomes.isEmpty(), "pick published before main-thread settlement");
        bm.ownerLost(owner);
        while (!ui.isEmpty()) ui.remove().run();
        JSONArray remaining = listBookmarks(bm);
        check(remaining.length() == 1 && existing.equals(remaining.optJSONObject(0).optString("id")),
                "abandoned pick changed the existing bookmark list");
        check(resolver.persisted.size() == 1 && resolver.persisted.get(0).getUri().equals(uri),
                "abandoned pick revoked an existing grant");
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")),
                "abandoned pick did not settle cancelled once: " + outcomes);
    }

    private static void testFailedStoreUpdate(File work, boolean oversized) throws IOException {
        File dir = subDir(work, oversized ? "oversized-store" : "failed-replacement");
        Activity host = new Activity(dir);
        host.openDocumentAvailable = true;
        ContentResolver resolver = host.getContentResolver();
        FakeBridge bridge = new FakeBridge(16);
        DocumentBookmarks bm = new DocumentBookmarks(host, bridge, Runnable::run);
        String suffix = oversized ? "a".repeat(140_000) : "file";
        Uri original = Uri.parse("content://provider/original/" + suffix);
        Uri candidate = Uri.parse("content://provider/candidate/" + suffix);
        resolver.putDocument(original, "original.txt", "text/plain", 1, new byte[]{42});
        resolver.putDocument(candidate, "candidate.txt", "text/plain", 1, new byte[]{42});
        String saved = pickOne(bm, original);
        File store = new File(host.getFilesDir(), "document_bookmarks.json");
        byte[] before = Files.readAllBytes(store.toPath());

        AtomicReference<JSONObject> out = new AtomicReference<>();
        Os.rejectRename = !oversized;
        try {
            launchPick(bm, "screen", out::set);
            deliverPick(bm, candidate);
        } finally {
            Os.rejectRename = false;
        }
        check(out.get() != null && "failed".equals(out.get().optString("status")), "invalid store update succeeded: " + out);
        check(Arrays.equals(before, Files.readAllBytes(store.toPath())), "failed update changed the saved store");
        check(resolver.persisted.size() == 1 && resolver.persisted.get(0).getUri().equals(original),
                "failed update lost the existing grant or leaked the new one");
        check(resolver.takeCalls == (oversized ? 1 : 2) && resolver.releaseCalls == (oversized ? 0 : 1),
                "size rejection must precede grant acquisition and rename failure must release the new grant");
        DocumentBookmarks restarted = new DocumentBookmarks(host, bridge, Runnable::run);
        JSONArray remaining = listBookmarks(restarted);
        check(remaining.length() == 1 && saved.equals(remaining.optJSONObject(0).optString("id")),
                "failed update lost the original bookmark on restart");
    }

    private static JSONArray listBookmarks(DocumentBookmarks bm) {
        AtomicReference<JSONObject> out = new AtomicReference<>();
        bm.perform("list", JSON.object("listBookmarks", JSON.object()), true, "screen", out::set);
        return out.get().optJSONArray("bookmarks");
    }

    private static void launchPick(DocumentBookmarks bm, Object owner, Consumer<JSONObject> settle) {
        bm.perform("pick", JSON.object("pickBookmark", JSON.object("title", "Pick", "maxBytes", 1024L)), true, owner, settle);
    }

    private static void deliverPick(DocumentBookmarks bm, Uri uri) {
        Intent result = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        result.data = uri;
        check(bm.activityResult(DocumentBookmarks.PICK_REQUEST_CODE, Activity.RESULT_OK, result), "picker result was not handled");
    }

    private static String pickOne(DocumentBookmarks bm, Uri uri) {
        AtomicReference<JSONObject> out = new AtomicReference<>();
        launchPick(bm, "screen", out::set);
        deliverPick(bm, uri);
        JSONObject res = out.get();
        check(res != null && "completed".equals(res.optString("status")), "pickOne failed: " + res);
        return res.optJSONObject("bookmark").optString("id");
    }

    private static File subDir(File parent, String name) {
        File dir = new File(parent, name);
        dir.mkdirs();
        return dir;
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static final class FakeBridge implements StreamFiles.Bridge {
        private final int chunk;
        int beginCalls, writeCalls, finishCalls, cancelCalls, releaseCalls;
        String lastName, lastMediaType;
        private ByteArrayOutputStream buffer = new ByteArrayOutputStream();

        FakeBridge(int chunk) { this.chunk = chunk; }
        @Override public int chunkSize() { return chunk; }
        @Override public void beginImport(String id, String directory, String name, String mediaType) {
            beginCalls++;
            lastName = name;
            lastMediaType = mediaType;
            buffer = new ByteArrayOutputStream();
        }
        @Override public void writeImport(String id, byte[] bytes, int count) {
            writeCalls++;
            buffer.write(bytes, 0, count);
        }
        @Override public void finishImport(String id) { finishCalls++; }
        @Override public int readExport(String id, byte[] bytes) { return 0; }
        @Override public void cancel(String id) { cancelCalls++; }
        @Override public void release(String id) { releaseCalls++; }
        byte[] importedBytes() { return buffer.toByteArray(); }
    }
}
