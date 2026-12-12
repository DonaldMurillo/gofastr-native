package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.net.Uri;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.provider.DocumentsContract;
import android.provider.DocumentsContract.Document;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.IOException;
import java.util.*;

import static dev.gofastr.nativeui.AndroidMultiImportFixture.*;

final class AndroidFolderImportFixture {
    private static final Uri TREE = Uri.content("tree/root");
    private final Map<Uri, List<Object[]>> children = new HashMap<>();
    private final Bundle extras = new Bundle();
    private int queries, closed;
    private int truncateAfter = -1;
    private Runnable onRow;

    private final FakeResolver resolver = new FakeResolver() {
        @Override public Cursor query(Uri uri, String[] projection, String selection, String[] args,
                String order, CancellationSignal signal) {
            check(signal != null && !signal.isCanceled(), "missing or cancelled query signal");
            queries++;
            List<Object[]> rows = children.get(uri);
            if (rows == null) throw new AssertionError("unexpected traversal: " + uri);
            return new Cursor(null, -1) {
                int index = -1;
                @Override public int getColumnIndex(String key) {
                    return List.of(Document.COLUMN_DISPLAY_NAME, Document.COLUMN_FLAGS, Document.COLUMN_SIZE,
                            Document.COLUMN_DOCUMENT_ID, Document.COLUMN_MIME_TYPE).indexOf(key);
                }
                @Override public Bundle getExtras() { return extras; }
                @Override public int getCount() { return rows.size(); }
                @Override public boolean moveToNext() {
                    if (onRow != null) onRow.run();
                    if (++index == truncateAfter) {
                        index = -1;
                        return false;
                    }
                    return index < rows.size();
                }
                @Override public String getString(int i) { return (String)rows.get(index)[i]; }
                @Override public long getLong(int i) { return ((Number)rows.get(index)[i]).longValue(); }
                @Override public boolean isNull(int i) { return rows.get(index)[i] == null; }
                @Override public void close() { closed++; }
            };
        }
    };
    private final FakeHost host = new FakeHost(resolver);
    private final FakeBridge bridge = new FakeBridge(2);
    private final MultiImport importer = new MultiImport(bridge, host);
    private final ServiceLifecycle services = new ServiceLifecycle(importer);
    private final Object owner = new Object();
    private final List<JSONObject> outcomes = new ArrayList<>();
    private final JSONObject pick = JSON.object("title", "Choose folder", "extensions", new JSONArray(List.of(".txt")),
            "maxFiles", 3, "maxBytes", 4, "maxTotalBytes", 6, "recursive", true);

    private void row(String parent, String id, String name, String type, int flags, Long size) {
        children.computeIfAbsent(Uri.content("children/" + parent), k -> new ArrayList<>())
                .add(new Object[]{name, flags, size, id, type});
    }

    private void directory(String parent, String id, String name) {
        row(parent, id, name, Document.MIME_TYPE_DIR, 0, null);
    }

    private void file(String parent, String id, String name, String content, Long size) {
        row(parent, id, name, "text/plain", 0, size);
        resolver.put(Uri.content("docs/" + id), ProviderFile.of(name, "text/plain", content, -1, -1));
    }

    private void start() {
        services.resume();
        importer.startFolder("folder", pick, true, owner, outcomes::add);
        check(host.launchedIntents.size() == 1, "tree picker did not launch");
        Intent intent = host.launchedIntents.get(0);
        check(Intent.ACTION_OPEN_DOCUMENT_TREE.equals(intent.action) && intent.type == null
                && intent.categories.isEmpty() && !intent.extras.containsKey(Intent.EXTRA_ALLOW_MULTIPLE),
                "wrong tree intent");
        services.pause();
    }

    private void select() {
        start();
        services.activityResult(services.activityCode + 1, Activity.RESULT_CANCELED, null);
        services.activityResult(services.activityCode, Activity.RESULT_OK, Intent.withData(TREE));
        check(host.workerQueue.isEmpty() && outcomes.isEmpty(), "stale result or premature copy");
        services.resume();
    }

    private void finish(String status) {
        host.drainWorkers();
        host.drainMain();
        check(queries == closed && host.progressTitles.size() == host.progressDismissed, "resource leak");
        check(outcomes.size() == 1 && status.equals(outcomes.get(0).optString("status"))
                && outcomes.get(0).toString().equals("{status=" + status + "}"), "bad receipt: " + outcomes);
        if ("completed".equals(status)) {
            check(bridge.finishMultiCalls == 1 && bridge.releaseCalls == 0, "missing completed batch");
            importer.settled("folder");
        } else {
            check(bridge.releasedIds.contains("folder") && bridge.cancelCalls > 0, "batch not revoked");
        }
    }

    private void reject() {
        select();
        finish("failed");
        check(bridge.finishMultiCalls == 0, "published partial batch");
    }

    static void run() {
        check(FolderImport.available(new Context(new PackageManager(true)))
                && !FolderImport.available(new Context(new PackageManager(false))), "tree discovery");
        for (JSONObject invalid : List.of(
                new AndroidFolderImportFixture().pick.put("maxFiles", 33),
                new AndroidFolderImportFixture().pick.put("maxBytes", (64L << 20) + 1).put("maxTotalBytes", 256L << 20),
                new AndroidFolderImportFixture().pick.put("maxTotalBytes", (256L << 20) + 1),
                new AndroidFolderImportFixture().pick.put("maxTotalBytes", 3))) {
            check(MultiImport.Request.parse(invalid, true) == null, "invalid folder budget");
        }
        AndroidFolderImportFixture f = new AndroidFolderImportFixture();
        f.file("root", "A", "\uD800\uDC00.txt", "last", 4L);
        f.file("root", "B", "\uE000.txt", "", 0L);
        f.directory("root", "one", ".notes");
        f.directory("one", "two", "b");
        f.directory("two", "three", "c");
        f.directory("three", "four", "d");
        f.directory("four", "five", "ignored");
        f.file("four", "provider:opaque/123", "a.TXT", "hi", null);
        f.file("root", "ignored", "z.pdf", "filtered", 8L);
        f.select();
        f.finish("completed");
        check(f.queries == 5 && f.bridge.importedNames().equals(List.of(
                ".notes/b/c/d/a.TXT", "\uE000.txt", "\uD800\uDC00.txt"))
                && f.bridge.importedText(0).equals("hi") && f.bridge.importedText(2).equals("last"), "folder order or bytes");

        f = new AndroidFolderImportFixture();
        f.pick.put("recursive", false);
        f.directory("root", "one", "ignored");
        f.file("root", "doc", "a.txt", "abc", 3L);
        f.select();
        f.finish("completed");
        check(f.queries == 1 && f.bridge.importedNames().equals(List.of("a.txt")), "flat import descended");

        f = new AndroidFolderImportFixture();
        f.pick.put("maxFiles", 1);
        f.truncateAfter = 1;
        f.file("root", "one", "a.txt", "a", 1L);
        f.file("root", "two", "b.txt", "b", 1L);
        f.reject();
        check(f.closed == 1 && f.bridge.beginCalls == 0 && f.bridge.importedNames().isEmpty(),
                "incomplete cursor leaked or started a copy");

        f = new AndroidFolderImportFixture();
        f.file("root", "one", "a.txt", "a", 1L);
        Bundle listing = f.extras;
        f.onRow = () -> listing.put(DocumentsContract.EXTRA_ERROR, "provider failed");
        f.reject();
        check(f.bridge.beginCalls == 0, "late provider error started a copy");

        f = new AndroidFolderImportFixture();
        f.pick.put("extensions", new JSONArray(List.of(".css")));
        f.file("root", "one", "a.css", "a", 1L);
        f.file("root", "two", "b.c\u017fs", "b", 1L);
        f.select();
        f.finish("completed");
        check(f.bridge.importedNames().equals(List.of("a.css", "b.c\u017fs")),
                "missing folded extension: " + f.bridge.importedNames());

        f = new AndroidFolderImportFixture();
        f.pick.put("maxFiles", 4);
        f.pick.put("extensions", new JSONArray(List.of(".k", ".\u03c3", ".\uD801\uDC28", ".\ufb06", ".i", ".ss")));
        f.file("root", "kelvin", "a.\u212a", "", null);
        f.file("root", "final-sigma", "b.\u03c2", "", null);
        f.file("root", "deseret", "c.\uD801\uDC00", "", null);
        f.file("root", "ligature", "c.\ufb05", "", null);
        f.file("root", "dotless", "d.\u0131", "", null);
        f.file("root", "dotted", "e.\u0130", "", null);
        f.file("root", "sharp-s", "f.\u00df", "", null);
        f.select();
        f.finish("completed");
        check(f.bridge.importedNames().equals(List.of("a.\u212a", "b.\u03c2", "c.\ufb05", "c.\uD801\uDC00")),
                "wrong Unicode folds: " + f.bridge.importedNames());

        for (String unsafe : new String[]{null, "", ".", "..", "/x", "a/b", "a\\b", "C:file", "ab\n", "\uD800", "é".repeat(101)}) {
            f = new AndroidFolderImportFixture();
            f.file("root", "good", "good.txt", "", null);
            f.directory("root", "dir", unsafe);
            f.reject();
        }
        f = new AndroidFolderImportFixture();
        f.directory("root", "one", "x".repeat(195));
        f.file("one", "two", "a.txt", "", null);
        f.reject();
        f = new AndroidFolderImportFixture();
        f.file("root", "one", "a.txt", "", null);
        f.file("root", "two", "a.txt", "", null);
        f.reject();
        f = new AndroidFolderImportFixture();
        f.directory("root", "one", "child");
        f.directory("one", "root", "cycle");
        f.reject();
        check(f.queries == 2, "cycle not rejected immediately");
        for (int flags : new int[]{Document.FLAG_VIRTUAL_DOCUMENT, Document.FLAG_PARTIAL}) {
            f = new AndroidFolderImportFixture();
            f.row("root", "one", "a.txt", "text/plain", flags, null);
            f.reject();
            check(f.bridge.beginCalls == 0, "unavailable document opened");
        }
        f = new AndroidFolderImportFixture();
        f.file("root", "one", "a.pdf", "", null);
        f.reject();
        f = new AndroidFolderImportFixture();
        f.extras.put(DocumentsContract.EXTRA_LOADING, true);
        f.file("root", "one", "a.txt", "", null);
        f.reject();
        f = new AndroidFolderImportFixture();
        f.file("root", "one", "a.txt", "", null);
        for (int i = 0; i < 8192; i++) f.row("root", "id" + i, i + ".pdf", "application/pdf", 0, null);
        f.reject();
        for (String mode : List.of("count", "file", "total", "actual-file", "actual-total", "interrupted", "truncated", "changed")) {
            f = new AndroidFolderImportFixture();
            f.file("root", "one", "a.txt", "abc", 3L);
            if (mode.equals("count")) f.pick.put("maxFiles", 1);
            Long size = Map.of("file", 5L, "total", 4L, "truncated", 3L, "changed", 3L).get(mode);
            f.file("root", "two", "b.txt", mode.equals("actual-file") ? "12345"
                    : mode.equals("actual-total") ? "1234" : "12", size);
            if (mode.equals("interrupted")) f.resolver.put(Uri.content("docs/two"),
                    ProviderFile.failingRead("b.txt", "text/plain", new IOException("interrupted")));
            if (mode.equals("changed")) f.resolver.put(Uri.content("docs/two"),
                    ProviderFile.of("b.txt", "text/plain", "12", 3, 2));
            f.reject();
            boolean preflight = List.of("file", "total", "count").contains(mode);
            check(f.bridge.finishCalls == (preflight ? 0 : 1), "wrong failure stage: " + mode);
        }
        f = new AndroidFolderImportFixture();
        f.file("root", "one", "a.txt", "abc", 3L);
        f.resolver.put(Uri.content("docs/one"), ProviderFile.failingOpen("a.txt", "text/plain", new SecurityException()));
        f.select();
        f.finish("denied");
        for (String mode : List.of("picker", "scan", "owner")) {
            f = new AndroidFolderImportFixture();
            f.file("root", "one", "a.txt", "abc", 3L);
            if (mode.equals("picker")) {
                f.start();
                f.services.activityResult(f.services.activityCode, Activity.RESULT_CANCELED, null);
            } else {
                f.select();
                if (mode.equals("scan")) f.onRow = f.services::pause;
                else {
                    f.host.drainWorkers();
                    f.services.ownerLost(f.owner);
                }
            }
            f.finish("cancelled");
            check(f.bridge.beginCalls == (mode.equals("owner") ? 1 : 0), "stale copy");
        }
    }

    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }
}
