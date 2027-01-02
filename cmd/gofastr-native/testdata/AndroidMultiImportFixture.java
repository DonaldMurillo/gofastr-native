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
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.Executor;
import java.util.function.Predicate;

public final class AndroidMultiImportFixture {
    public static void main(String[] args) throws Exception {
        switch (args[0]) {
            case "folder": AndroidFolderImportFixture.run(); break;
            case "existing": testExisting(); break;
            case "picker-resume": testPickerResultBeforeResume(); break;
            case "truncated-file": testTruncatedLaterFile(); break;
            default: throw new AssertionError("Unknown scenario: " + args[0]);
        }
    }

    private static void testExisting() {
        testDiscoveryAndMimeIntent();
        testOrderedClipDataWithZeroByteFile();
        testSingleDataFallback();
        testWholeBatchRejections();
        testPickerAndCopyCancellation();
        testPauseDuringPickerVsCopy();
        testOwnerLossAndDisposeAcrossAllPhases();
        testForegroundAdmissionGating();
        testLaunchExceptions();
    }

    private static void testPickerResultBeforeResume() {
        for (String scenario : List.of("resume", "owner-lost", "owner-changed-before-resume", "owner-changed-before-settlement")) {
            FakeResolver resolver = new FakeResolver();
            Uri uri = Uri.content("delayed-result");
            resolver.put(uri, ProviderFile.of("selection.txt", "text/plain", "hi", 2, 2));
            FakeBridge bridge = new FakeBridge(4);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            ServiceLifecycle services = new ServiceLifecycle(importer);
            Object owner = new Object();
            host.canCopy = candidate -> services.foreground && candidate == owner;
            List<JSONObject> outcomes = new ArrayList<>();

            services.resume();
            importer.start(scenario, pickJson("Choose", List.of(".txt"), 2, 10, 20), true, owner, outcomes::add);
            services.pause();
            services.activityResult(ServiceLifecycle.MULTI_PICK, Activity.RESULT_OK, Intent.withData(uri));
            check(importer.busy() && host.progressTitles.isEmpty() && host.workerQueue.isEmpty(),
                    "picker result started copying before the activity resumed");
            host.drainWorkers();
            host.drainMain();
            check(outcomes.isEmpty() && bridge.beginCalls == 0 && bridge.releaseCalls == 0,
                    "hidden owner must keep the pending selection without starting work or settling");

            if ("owner-lost".equals(scenario)) {
                services.ownerLost(owner);
                checkRejectedWhole(scenario, outcomes, bridge, host, "cancelled");
                check(bridge.releasedIds.contains(scenario), "owner loss must release the staged ticket");
            } else if ("owner-changed-before-resume".equals(scenario)) {
                host.canCopy = candidate -> false;
            }
            services.resume();
            services.resume();
            host.drainWorkers();
            if ("owner-changed-before-settlement".equals(scenario)) {
                check(bridge.finishMultiCalls == 1, "expected a finished copy before the owner changed");
                host.canCopy = candidate -> false;
            }
            host.drainMain();
            if ("resume".equals(scenario)) {
                check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).optString("status")),
                        "resumed owner must settle once");
                check(host.progressTitles.size() == 1 && host.progressDismissed == 1 && bridge.finishMultiCalls == 1,
                        "resumed owner must start exactly one copy");
            } else {
                check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status"))
                        && bridge.cancelCalls > 0 && bridge.releasedIds.contains(scenario),
                        scenario + ": owner loss must cancel and release the ticket");
                if (!"owner-changed-before-settlement".equals(scenario)) {
                    check(host.progressTitles.isEmpty() && bridge.beginCalls == 0, "lost owner started a staged copy");
                }
            }
        }
    }

    private static void testTruncatedLaterFile() {
        FakeResolver resolver = new FakeResolver();
        Uri first = Uri.content("truncated/first"), second = Uri.content("truncated/second");
        // Use the descriptor length when present, even if the query returned a different size.
        resolver.put(first, ProviderFile.of("first.txt", "text/plain", "ok", 3, 2));
        resolver.put(second, ProviderFile.of("second.txt", "text/plain", "cut", 5, AssetFileDescriptor.UNKNOWN_LENGTH));
        FakeBridge bridge = new FakeBridge(2);
        FakeHost host = new FakeHost(resolver);
        MultiImport importer = new MultiImport(bridge, host);
        List<JSONObject> outcomes = new ArrayList<>();

        importer.start("tx-truncated", pickJson("Choose", List.of(".txt"), 2, 8, 16), true, new Object(), outcomes::add);
        completePick(importer, Intent.withClipData(first, second));
        host.drainWorkers();
        host.drainMain();
        checkRejectedWhole("premature EOF on the second file", outcomes, bridge, host, "failed");
        check(bridge.beginCalls == 2 && bridge.finishCalls == 1
                && bridge.importedNames().equals(List.of("first.txt")), "only the first file should have finished");
        check(bridge.releasedIds.contains("tx-truncated"), "truncated batch ticket must be released");
    }

    private static void completePick(MultiImport importer, Intent selection) {
        ServiceLifecycle services = new ServiceLifecycle(importer);
        services.pause();
        services.activityResult(ServiceLifecycle.MULTI_PICK, Activity.RESULT_OK, selection);
        services.resume();
    }

    private static void testDiscoveryAndMimeIntent() {
        Context withoutProvider = new Context(new PackageManager(false));
        Context withProvider = new Context(new PackageManager(true));
        FakeBridge bridge = new FakeBridge(4);

        check(MultiImport.operations(withProvider, null).isEmpty(), "null bridge must advertise no operations");
        check(MultiImport.operations(withoutProvider, bridge).equals(List.of("stream")),
                "missing OPEN_DOCUMENT provider must omit multi-import");
        check(MultiImport.operations(withProvider, bridge).equals(List.of("stream", "multi-import")),
                "available OPEN_DOCUMENT provider must advertise stream and multi-import");

        MultiImport.Request txtAndMd = MultiImport.Request.parse(pickJson("Import notes", List.of(".txt", ".md"), 4, 16, 32));
        check(txtAndMd != null, "valid request failed to parse");
        Intent intent = MultiImport.pickerIntent(txtAndMd, ext -> "txt".equals(ext) ? "TEXT/PLAIN; charset=utf-8" : null);
        check(Intent.ACTION_OPEN_DOCUMENT.equals(intent.action), "wrong picker action");
        check(intent.categories.contains(Intent.CATEGORY_OPENABLE), "missing CATEGORY_OPENABLE");
        check(Boolean.TRUE.equals(intent.extras.get(Intent.EXTRA_ALLOW_MULTIPLE)), "missing EXTRA_ALLOW_MULTIPLE");
        check("Import notes".equals(intent.extras.get(Intent.EXTRA_TITLE)), "missing EXTRA_TITLE");
        check("*/*".equals(intent.type), "type should be */*");
        String[] mimes = (String[]) intent.extras.get(Intent.EXTRA_MIME_TYPES);
        check(mimes != null && Arrays.equals(mimes, new String[]{"text/plain", "text/markdown"}),
                "expected MIME filter from extensions + fallback");

        // Unknown extension must leave EXTRA_MIME_TYPES unset so matching files stay selectable.
        MultiImport.Request customExt = MultiImport.Request.parse(pickJson("Custom", List.of(".txt", ".gofastr"), 4, 16, 32));
        Intent unfiltered = MultiImport.pickerIntent(customExt, ext -> "txt".equals(ext) ? "text/plain" : null);
        check(!unfiltered.extras.containsKey(Intent.EXTRA_MIME_TYPES),
                "unknown extension must not restrict EXTRA_MIME_TYPES");

        // Empty extensions must leave EXTRA_MIME_TYPES unset.
        MultiImport.Request anyFile = MultiImport.Request.parse(pickJson("Any", List.of(), 4, 16, 32));
        Intent anyIntent = MultiImport.pickerIntent(anyFile, ext -> null);
        check(!anyIntent.extras.containsKey(Intent.EXTRA_MIME_TYPES),
                "empty extensions must not set EXTRA_MIME_TYPES");

        // Invalid request bounds rejected.
        check(MultiImport.Request.parse(pickJson("", List.of(), 1, 1, 1)) == null, "empty title accepted");
        check(MultiImport.Request.parse(pickJson("T", List.of(), 0, 1, 1)) == null, "zero maxFiles accepted");
        check(MultiImport.Request.parse(pickJson("T", List.of(), 33, 1, 1)) == null, "maxFiles > 32 accepted");
        check(MultiImport.Request.parse(pickJson("T", List.of(), 1, 0, 1)) == null, "zero maxBytes accepted");
        check(MultiImport.Request.parse(pickJson("T", List.of(), 1, 1, 0)) == null, "zero maxTotalBytes accepted");
        check(MultiImport.Request.parse(pickJson("T", List.of("txt"), 1, 1, 1)) == null, "extension without dot accepted");
    }

    private static void testOrderedClipDataWithZeroByteFile() {
        FakeResolver resolver = new FakeResolver();
        Uri u1 = Uri.content("doc/second");
        Uri u2 = Uri.content("doc/empty");
        Uri u3 = Uri.content("doc/first");
        resolver.put(u1, ProviderFile.of("second.txt", "text/plain", "ABCD", 4, AssetFileDescriptor.UNKNOWN_LENGTH));
        resolver.put(u2, ProviderFile.of("empty.MD", "text/markdown", "", 0, 0));
        resolver.put(u3, ProviderFile.of("first.txt", "text/plain", "12345", 5, 5));

        FakeBridge bridge = new FakeBridge(3); // Force multi-chunk streaming.
        FakeHost host = new FakeHost(resolver);
        MultiImport importer = new MultiImport(bridge, host);
        Object owner = new Object();
        List<JSONObject> outcomes = new ArrayList<>();

        importer.start("tx-order", pickJson("Choose files", List.of(".txt", ".md"), 4, 5, 9), true, owner, outcomes::add);
        check(host.launchedIntents.size() == 1, "picker was not launched");
        check(importer.busy(), "importer should be busy during picker");

        Intent result = Intent.withClipData(u1, u2, u3);
        completePick(importer, result);
        check(host.progressTitles.equals(List.of("Importing files\u2026")), "progress dialog title mismatch");
        check(host.progressDismissed == 0, "dialog dismissed before worker finished");

        host.drainWorkers();
        host.drainMain();

        check(host.progressDismissed == 1, "progress dialog not dismissed");
        check(!importer.busy(), "importer still busy after completion");
        check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).optString("status")),
                "expected single completed settlement");
        check(bridge.finishMultiCalls == 1, "finishMultiImport not called once");
        check(bridge.cancelCalls == 0 && bridge.releaseCalls == 0, "unexpected cancel/release on success");
        check(bridge.importedNames().equals(List.of("second.txt", "empty.MD", "first.txt")),
                "picker selection order was not preserved: " + bridge.importedNames());
        check(bridge.importedText(0).equals("ABCD"), "file 0 bytes mismatch");
        check(bridge.importedText(1).equals("") && bridge.finishedFiles.get(1).writeCalls == 0,
                "0-byte file must call begin+finish with zero writes");
        check(bridge.importedText(2).equals("12345") && bridge.finishedFiles.get(2).writeCalls == 2,
                "file 2 multi-chunk bytes mismatch");
        importer.settled("tx-order");
    }

    private static void testSingleDataFallback() {
        FakeResolver resolver = new FakeResolver();
        Uri solo = Uri.content("doc/solo");
        resolver.put(solo, ProviderFile.of("solo.txt", null, "hello", -1, AssetFileDescriptor.UNKNOWN_LENGTH));

        FakeBridge bridge = new FakeBridge(4);
        FakeHost host = new FakeHost(resolver);
        MultiImport importer = new MultiImport(bridge, host);
        Object owner = new Object();
        List<JSONObject> outcomes = new ArrayList<>();

        importer.start("tx-solo", pickJson("Choose", List.of(".txt"), 3, 10, 20), true, owner, outcomes::add);
        completePick(importer, Intent.withData(solo));
        host.drainWorkers();
        host.drainMain();

        check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).optString("status")), "single fallback failed");
        check(bridge.finishMultiCalls == 1 && bridge.cancelCalls == 0 && bridge.releaseCalls == 0, "single fallback bridge calls");
        check(bridge.importedNames().equals(List.of("solo.txt")), "single fallback name mismatch");
        check("application/octet-stream".equals(bridge.finishedFiles.get(0).mediaType), "default mediaType mismatch");
        check("hello".equals(bridge.importedText(0)), "single fallback content mismatch");
    }

    private static void testWholeBatchRejections() {
        // 1. Over-count selection (3 URIs when maxFiles = 2).
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("over/1"), u2 = Uri.content("over/2"), u3 = Uri.content("over/3");
            FakeBridge bridge = new FakeBridge(8);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-overcount", pickJson("Choose", List.of(), 2, 10, 20), true, new Object(), outcomes::add);
            completePick(importer, Intent.withClipData(u1, u2, u3));
            checkRejectedWhole("over-count", outcomes, bridge, host, "failed");
        }

        // 2. Empty selection (null intent and empty clip).
        for (Intent empty : new Intent[]{null, new Intent(Intent.ACTION_OPEN_DOCUMENT)}) {
            FakeBridge bridge = new FakeBridge(8);
            FakeHost host = new FakeHost(new FakeResolver());
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-empty", pickJson("Choose", List.of(), 2, 10, 20), true, new Object(), outcomes::add);
            completePick(importer, empty);
            checkRejectedWhole("empty selection", outcomes, bridge, host, "failed");
        }

        // 3. Non-content URI.
        {
            FakeBridge bridge = new FakeBridge(8);
            FakeHost host = new FakeHost(new FakeResolver());
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-scheme", pickJson("Choose", List.of(), 2, 10, 20), true, new Object(), outcomes::add);
            completePick(importer, Intent.withData(new Uri("file", "/etc/passwd")));
            host.drainWorkers();
            host.drainMain();
            checkRejectedWhole("non-content URI", outcomes, bridge, host, "failed");
        }

        // 4. Disallowed extension on 2nd file.
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("ext/1"), u2 = Uri.content("ext/2");
            resolver.put(u1, ProviderFile.of("good.txt", "text/plain", "ok", 2, 2));
            resolver.put(u2, ProviderFile.of("bad.exe", "application/octet-stream", "no", 2, 2));
            FakeBridge bridge = new FakeBridge(8);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-ext", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, new Object(), outcomes::add);
            completePick(importer, Intent.withClipData(u1, u2));
            host.drainWorkers();
            host.drainMain();
            checkRejectedWhole("disallowed extension", outcomes, bridge, host, "failed");
        }

        // 5. Invalid canonical leaf display names on 2nd file.
        for (String badName : List.of("", ".", "..", "sub/a.txt", "sub\\a.txt", "bad\n.txt", "a".repeat(197) + ".txt")) {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("name/1"), u2 = Uri.content("name/2");
            resolver.put(u1, ProviderFile.of("good.txt", "text/plain", "ok", 2, 2));
            resolver.put(u2, ProviderFile.of(badName, "text/plain", "no", 2, 2));
            FakeBridge bridge = new FakeBridge(8);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-name", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, new Object(), outcomes::add);
            completePick(importer, Intent.withClipData(u1, u2));
            host.drainWorkers();
            host.drainMain();
            checkRejectedWhole("bad name " + badName, outcomes, bridge, host, "failed");
        }

        // 6. Per-file byte overflow on 2nd file (streaming UNKNOWN_LENGTH so 1st file already wrote & finished!).
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("perfile/1"), u2 = Uri.content("perfile/2");
            resolver.put(u1, ProviderFile.of("one.txt", "text/plain", "1234", -1, AssetFileDescriptor.UNKNOWN_LENGTH));
            resolver.put(u2, ProviderFile.of("two.txt", "text/plain", "12345", -1, AssetFileDescriptor.UNKNOWN_LENGTH));
            FakeBridge bridge = new FakeBridge(3);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-perfile", pickJson("Choose", List.of(".txt"), 2, 4, 20), true, new Object(), outcomes::add);
            completePick(importer, Intent.withClipData(u1, u2));
            host.drainWorkers();
            host.drainMain();
            check(bridge.finishedFiles.size() == 1, "1st file should have streamed before 2nd overflowed");
            checkRejectedWhole("per-file overflow", outcomes, bridge, host, "failed");
        }

        // 7. Combined total byte overflow across files (streaming UNKNOWN_LENGTH so 1st file already finished!).
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("total/1"), u2 = Uri.content("total/2");
            resolver.put(u1, ProviderFile.of("one.txt", "text/plain", "1234", -1, AssetFileDescriptor.UNKNOWN_LENGTH));
            resolver.put(u2, ProviderFile.of("two.txt", "text/plain", "567", -1, AssetFileDescriptor.UNKNOWN_LENGTH));
            FakeBridge bridge = new FakeBridge(2);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-total", pickJson("Choose", List.of(".txt"), 2, 4, 6), true, new Object(), outcomes::add);
            completePick(importer, Intent.withClipData(u1, u2));
            host.drainWorkers();
            host.drainMain();
            check(bridge.finishedFiles.size() == 1, "1st file should have streamed before combined overflow");
            checkRejectedWhole("combined total overflow", outcomes, bridge, host, "failed");
        }

        // 8. Combined total byte overflow caught before streaming via OpenableColumns.SIZE.
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("decl/1"), u2 = Uri.content("decl/2");
            resolver.put(u1, ProviderFile.of("one.txt", "text/plain", "1234", 4, 4));
            resolver.put(u2, ProviderFile.of("two.txt", "text/plain", "567", 3, 3));
            FakeBridge bridge = new FakeBridge(4);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-decl", pickJson("Choose", List.of(".txt"), 2, 4, 6), true, new Object(), outcomes::add);
            completePick(importer, Intent.withClipData(u1, u2));
            host.drainWorkers();
            host.drainMain();
            check(bridge.beginCalls == 0, "declared size overflow should fail before streaming");
            checkRejectedWhole("declared total overflow", outcomes, bridge, host, "failed");
        }

        // 9. I/O error on 2nd file mid-stream (after 1st file finished).
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("io/1"), u2 = Uri.content("io/2");
            resolver.put(u1, ProviderFile.of("one.txt", "text/plain", "ok", 2, 2));
            resolver.put(u2, ProviderFile.failingRead("two.txt", "text/plain", new IOException("disk read error")));
            FakeBridge bridge = new FakeBridge(4);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-io", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, new Object(), outcomes::add);
            completePick(importer, Intent.withClipData(u1, u2));
            host.drainWorkers();
            host.drainMain();
            check(bridge.finishedFiles.size() == 1, "1st file should have streamed before 2nd threw I/O error");
            checkRejectedWhole("I/O error on 2nd file", outcomes, bridge, host, "failed");
        }

        // 10. SecurityException on 2nd file settles as denied and rejects whole.
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("sec/1"), u2 = Uri.content("sec/2");
            resolver.put(u1, ProviderFile.of("one.txt", "text/plain", "ok", 2, 2));
            resolver.put(u2, ProviderFile.failingOpen("two.txt", "text/plain", new SecurityException("permission revoked")));
            FakeBridge bridge = new FakeBridge(4);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-sec", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, new Object(), outcomes::add);
            completePick(importer, Intent.withClipData(u1, u2));
            host.drainWorkers();
            host.drainMain();
            checkRejectedWhole("SecurityException on 2nd file", outcomes, bridge, host, "denied");
        }
    }

    private static void testPickerAndCopyCancellation() {
        // Picker cancel (RESULT_CANCELED).
        {
            FakeBridge bridge = new FakeBridge(8);
            FakeHost host = new FakeHost(new FakeResolver());
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-pick-cancel", pickJson("Choose", List.of(), 2, 10, 20), true, new Object(), outcomes::add);
            check(importer.onActivityResult(Activity.RESULT_CANCELED, null), "picker cancel not handled");
            checkRejectedWhole("picker cancel", outcomes, bridge, host, "cancelled");
        }

        // In-flight copy cancel via progress dialog Cancel button.
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("cancel/1");
            resolver.put(u1, ProviderFile.of("one.txt", "text/plain", "hello", 5, 5));
            FakeBridge bridge = new FakeBridge(2);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-copy-cancel", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, new Object(), outcomes::add);
            completePick(importer, Intent.withData(u1));
            check(host.lastCancelHandler != null, "progress dialog missing cancel handler");

            // User taps Cancel before worker finishes.
            host.lastCancelHandler.run();
            host.drainWorkers();
            host.drainMain();
            checkRejectedWhole("in-flight copy cancel", outcomes, bridge, host, "cancelled");
        }
    }

    private static void testPauseDuringPickerVsCopy() {
        // Pause while picker is open must NOT cancel the pending picker (Android always pauses host during SAF).
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("pause-pick/1");
            resolver.put(u1, ProviderFile.of("ok.txt", "text/plain", "hi", 2, 2));
            FakeBridge bridge = new FakeBridge(4);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-pause-pick", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, new Object(), outcomes::add);
            importer.pause();
            check(importer.busy() && outcomes.isEmpty() && bridge.releaseCalls == 0,
                    "pause during picker must not cancel pending picker");
            completePick(importer, Intent.withData(u1));
            host.drainWorkers();
            host.drainMain();
            check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).optString("status")),
                    "import should succeed after picker pause/return");
        }

        // Pause during copy MUST cancel copy and release transfer.
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("pause-copy/1");
            resolver.put(u1, ProviderFile.of("ok.txt", "text/plain", "hi", 2, 2));
            FakeBridge bridge = new FakeBridge(4);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-pause-copy", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, new Object(), outcomes::add);
            completePick(importer, Intent.withData(u1));
            importer.pause();
            host.drainWorkers();
            host.drainMain();
            checkRejectedWhole("pause during copy", outcomes, bridge, host, "cancelled");
        }
    }

    private static void testOwnerLossAndDisposeAcrossAllPhases() {
        // 1. Unrelated owner loss does not affect active import.
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("other-owner/1");
            resolver.put(u1, ProviderFile.of("ok.txt", "text/plain", "ok", 2, 2));
            FakeBridge bridge = new FakeBridge(4);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            Object owner = new Object(), other = new Object();
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-other", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, owner, outcomes::add);
            importer.ownerLost(other);
            check(importer.busy() && outcomes.isEmpty(), "unrelated owner cancelled active picker");
            completePick(importer, Intent.withData(u1));
            importer.ownerLost(other);
            host.drainWorkers();
            host.drainMain();
            check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).optString("status")),
                    "unrelated owner broke import");
        }

        // 2. Owner loss during picker revokes immediately and ignores late activityResult.
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("owner-pick/1");
            resolver.put(u1, ProviderFile.of("ok.txt", "text/plain", "ok", 2, 2));
            FakeBridge bridge = new FakeBridge(4);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            Object owner = new Object();
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-owner-pick", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, owner, outcomes::add);
            importer.ownerLost(owner);
            check(!importer.onActivityResult(Activity.RESULT_OK, Intent.withData(u1)),
                    "late activityResult after owner loss was not ignored");
            host.drainWorkers();
            host.drainMain();
            checkRejectedWhole("owner loss during picker", outcomes, bridge, host, "cancelled");
        }

        // 3. Owner loss during copy cancels worker, revokes immediately, ignores late worker completion.
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("owner-copy/1");
            resolver.put(u1, ProviderFile.of("ok.txt", "text/plain", "hello", 5, 5));
            FakeBridge bridge = new FakeBridge(2);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            Object owner = new Object();
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-owner-copy", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, owner, outcomes::add);
            completePick(importer, Intent.withData(u1));
            importer.ownerLost(owner);
            host.drainWorkers();
            host.drainMain();
            checkRejectedWhole("owner loss during copy", outcomes, bridge, host, "cancelled");
        }

        // 4. Owner loss AFTER worker finished finishMultiImport BEFORE main thread delivers settlement.
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("owner-postcopy/1");
            resolver.put(u1, ProviderFile.of("ok.txt", "text/plain", "hello", 5, 5));
            FakeBridge bridge = new FakeBridge(8);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            Object owner = new Object();
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-owner-postcopy", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, owner, outcomes::add);
            completePick(importer, Intent.withData(u1));
            // Run worker to completion (calls finishMultiImport) without draining main!
            host.drainWorkers();
            check(bridge.finishMultiCalls == 1, "worker should have finished copy");
            // Owner disappears before main-thread settlement runs.
            importer.ownerLost(owner);
            check(bridge.releaseCalls >= 1, "owner loss before main settlement must immediately release transfer");
            check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")),
                    "owner loss before main settlement must settle cancelled");
            // Queued worker completion arrives on main and must be ignored.
            host.drainMain();
            check(outcomes.size() == 1, "queued completion settled a second time after owner loss");
            check(host.progressDismissed == 1, "dialog not dismissed once");
        }

        // 5. Owner loss AFTER main delivered completed callback, BEFORE Go settlement finishes (settled(id) not called yet).
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("owner-settling/1");
            resolver.put(u1, ProviderFile.of("ok.txt", "text/plain", "hello", 5, 5));
            FakeBridge bridge = new FakeBridge(8);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            Object owner = new Object();
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-owner-settling", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, owner, outcomes::add);
            completePick(importer, Intent.withData(u1));
            host.drainWorkers();
            host.drainMain();
            check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).optString("status")), "expected completed");
            check(bridge.releaseCalls == 0, "transfer must stay alive while Go settles");
            // Owner disappears while file-result is still in flight to Go.
            importer.ownerLost(owner);
            check(bridge.releaseCalls == 1 && bridge.releasedIds.contains("tx-owner-settling"),
                    "owner loss during Go settlement must immediately release transfer ID");
        }

        // 6. Dispose during copy revokes immediately and drops late callbacks.
        {
            FakeResolver resolver = new FakeResolver();
            Uri u1 = Uri.content("dispose/1");
            resolver.put(u1, ProviderFile.of("ok.txt", "text/plain", "hello", 5, 5));
            FakeBridge bridge = new FakeBridge(8);
            FakeHost host = new FakeHost(resolver);
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-dispose", pickJson("Choose", List.of(".txt"), 2, 10, 20), true, new Object(), outcomes::add);
            completePick(importer, Intent.withData(u1));
            importer.dispose();
            host.drainWorkers();
            host.drainMain();
            check(outcomes.isEmpty(), "dispose must not deliver late settlement");
            check(bridge.cancelCalls >= 1 && bridge.releaseCalls >= 1 && bridge.finishMultiCalls == 0,
                    "dispose must cancel and release transfer without finishMultiImport");
            check(host.progressDismissed == 1, "dispose must dismiss progress dialog");
        }
    }

    private static void testForegroundAdmissionGating() {
        FakeBridge bridge = new FakeBridge(8);
        FakeHost host = new FakeHost(new FakeResolver());
        MultiImport importer = new MultiImport(bridge, host);
        List<JSONObject> outcomes = new ArrayList<>();

        importer.start("tx-unadmitted", pickJson("Choose", List.of(), 2, 10, 20), false, new Object(), outcomes::add);
        check(host.launchedIntents.isEmpty(), "unadmitted action launched picker");
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")),
                "unadmitted action must settle cancelled");
        check(bridge.releaseCalls == 1 && bridge.releasedIds.contains("tx-unadmitted"),
                "unadmitted action must release transfer");

        outcomes.clear();
        importer.start("tx-no-owner", pickJson("Choose", List.of(), 2, 10, 20), true, null, outcomes::add);
        check(host.launchedIntents.isEmpty(), "missing owner launched picker");
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")),
                "missing owner must settle cancelled");
        check(bridge.releasedIds.contains("tx-no-owner"), "missing owner must release transfer");
    }

    private static void testLaunchExceptions() {
        for (RuntimeException err : List.of(new ActivityNotFoundException(), new SecurityException("blocked"), new IllegalStateException("boom"))) {
            String want = err instanceof ActivityNotFoundException ? "unsupported"
                    : err instanceof SecurityException ? "denied" : "failed";
            FakeBridge bridge = new FakeBridge(8);
            FakeHost host = new FakeHost(new FakeResolver());
            host.launchFailure = err;
            MultiImport importer = new MultiImport(bridge, host);
            List<JSONObject> outcomes = new ArrayList<>();
            importer.start("tx-launch-" + want, pickJson("Choose", List.of(), 2, 10, 20), true, new Object(), outcomes::add);
            checkRejectedWhole("launch " + want, outcomes, bridge, host, want);
        }
    }

    private static void checkRejectedWhole(String label, List<JSONObject> outcomes, FakeBridge bridge, FakeHost host, String wantStatus) {
        check(outcomes.size() == 1 && wantStatus.equals(outcomes.get(0).optString("status")),
                label + ": expected single " + wantStatus + " outcome, got " + outcomes);
        check(bridge.finishMultiCalls == 0, label + ": finishMultiImport must never be called");
        check(bridge.cancelCalls >= 1 && bridge.releaseCalls >= 1,
                label + ": expected cancel and release to discard batch snapshots");
        check(host.progressTitles.size() == host.progressDismissed,
                label + ": progress dialog leaked");
    }

    private static JSONObject pickJson(String title, List<String> extensions, int maxFiles, long maxBytes, long maxTotalBytes) {
        JSONObject pick = JSON.object("title", title, "maxFiles", maxFiles, "maxBytes", maxBytes, "maxTotalBytes", maxTotalBytes);
        if (!extensions.isEmpty()) {
            pick.put("extensions", new JSONArray(extensions));
        }
        return pick;
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    static final class ImportedFile {
        final String name;
        final String mediaType;
        final ByteArrayOutputStream data = new ByteArrayOutputStream();
        int writeCalls;

        ImportedFile(String name, String mediaType) {
            this.name = name;
            this.mediaType = mediaType;
        }
    }

    static final class FakeBridge implements StreamFiles.Bridge {
        final int chunk;
        int beginCalls, finishCalls, finishMultiCalls, cancelCalls, releaseCalls;
        final Set<String> releasedIds = new HashSet<>();
        final List<ImportedFile> finishedFiles = new ArrayList<>();
        ImportedFile openFile;

        FakeBridge(int chunk) { this.chunk = chunk; }

        @Override public int chunkSize() { return chunk; }
        @Override public synchronized void beginImport(String id, String directory, String name, String mediaType) {
            beginCalls++;
            openFile = new ImportedFile(name, mediaType);
        }
        @Override public synchronized void writeImport(String id, byte[] bytes, int count) throws Exception {
            if (openFile == null) throw new IOException("no open file");
            openFile.writeCalls++;
            openFile.data.write(bytes, 0, count);
        }
        @Override public synchronized void finishImport(String id) throws Exception {
            if (openFile == null) throw new IOException("no open file");
            finishCalls++;
            finishedFiles.add(openFile);
            openFile = null;
        }
        @Override public synchronized void finishMultiImport(String id) {
            finishMultiCalls++;
        }
        @Override public int readExport(String id, byte[] bytes) { return 0; }
        @Override public synchronized void cancel(String id) { cancelCalls++; }
        @Override public synchronized void release(String id) { releaseCalls++; releasedIds.add(id); }

        List<String> importedNames() {
            List<String> names = new ArrayList<>();
            for (ImportedFile f : finishedFiles) names.add(f.name);
            return names;
        }
        String importedText(int index) {
            return new String(finishedFiles.get(index).data.toByteArray(), StandardCharsets.UTF_8);
        }
    }

    static final class FakeHost implements MultiImport.Host {
        final ContentResolver resolver;
        final List<Intent> launchedIntents = new ArrayList<>();
        final List<String> progressTitles = new ArrayList<>();
        final ArrayDeque<Runnable> workerQueue = new ArrayDeque<>();
        final ArrayDeque<Runnable> mainQueue = new ArrayDeque<>();
        Predicate<Object> canCopy = owner -> true;
        RuntimeException launchFailure;
        Runnable lastCancelHandler;
        int progressDismissed;

        FakeHost(ContentResolver resolver) { this.resolver = resolver; }

        @Override public void launchPicker(Intent intent) {
            if (launchFailure != null) throw launchFailure;
            launchedIntents.add(intent);
        }
        @Override public Runnable showProgress(String title, Runnable onCancel) {
            progressTitles.add(title);
            lastCancelHandler = onCancel;
            boolean[] dismissed = {false};
            return () -> {
                if (!dismissed[0]) {
                    dismissed[0] = true;
                    progressDismissed++;
                }
            };
        }
        @Override public ContentResolver contentResolver() { return resolver; }
        @Override public String cacheDirectory() { return "/cache"; }
        @Override public void runOnWorker(Runnable task) { workerQueue.add(task); }
        @Override public void runOnMain(Runnable task) { mainQueue.add(task); }
        @Override public boolean canCopyFor(Object owner) { return canCopy.test(owner); }

        void drainWorkers() { while (!workerQueue.isEmpty()) workerQueue.remove().run(); }
        void drainMain() { while (!mainQueue.isEmpty()) mainQueue.remove().run(); }
    }

    static final class ServiceLifecycle {
        static final int FIRST_BATCH = 0x400, LAST_BATCH = 0x7ff, MULTI_PICK = FIRST_BATCH;
        final MultiImport multiImport;
        OtherServices geofenceRelay, iap;
        final OtherServices nfc = new OtherServices(), passkeys = new OtherServices(), mediaControls = new OtherServices(),
                mediaPicker = new OtherServices();
        final OtherServices bluetoothLE = new OtherServices(), documentScan = new OtherServices(),
                bookmarks = new OtherServices(), pdfPrint = new OtherServices(), streamShare = new OtherServices(),
                browser = new OtherServices(), contacts = new OtherServices(), speech = new OtherServices(),
                secureStorage = new OtherServices(), location = new OtherServices(),
                backgroundLocation = new OtherServices();
        final OtherServices host = new OtherServices();
        StreamFiles stream;
        Extensions.ServiceFactory activeExtension;
        Extensions.ForegroundAction extensionAction;
        Object recorder;
        Runnable speechAfterPermission;
        boolean foreground;
        int activityCode = MULTI_PICK;

        ServiceLifecycle(MultiImport importer) { this.multiImport = importer; }
        void stopRecording(boolean keep) { throw new AssertionError("Unexpected recording"); }
        void failed(RuntimeException error) { throw new AssertionError("Unexpected extension error", error); }

        // SERVICES_LIFECYCLE
    }

    static final class Extensions {
        interface ServiceFactory {
            void onPause();
            void ownerLost(Object owner);
        }

        abstract static class ForegroundAction {
            Object owner;
            abstract void lose();
        }
    }

    static final class OtherServices {
        final Executor workers = Runnable::run;
        void foreground(boolean visible) {}
        void resume() {}
        void pause() {}
        void cancel() {}
        void hostStopped() {}
        void ownerLost(Object owner) {}
        boolean activityResult(int code, int status) { return false; }
        boolean activityResult(int code) { return false; }
        boolean activityResult(int code, int status, Intent data) { return false; }
        boolean onActivityResult(int status, Intent data) { return false; }
    }

    static final class ProviderFile {
        final String displayName;
        final String mediaType;
        final byte[] bytes;
        final long cursorSize;
        final long afdLength;
        final Exception openError;
        final IOException readError;

        private ProviderFile(String displayName, String mediaType, byte[] bytes, long cursorSize, long afdLength,
                Exception openError, IOException readError) {
            this.displayName = displayName;
            this.mediaType = mediaType;
            this.bytes = bytes;
            this.cursorSize = cursorSize;
            this.afdLength = afdLength;
            this.openError = openError;
            this.readError = readError;
        }

        static ProviderFile of(String name, String type, String content, long cursorSize, long afdLength) {
            return new ProviderFile(name, type, content.getBytes(StandardCharsets.UTF_8), cursorSize, afdLength, null, null);
        }
        static ProviderFile failingRead(String name, String type, IOException error) {
            return new ProviderFile(name, type, new byte[0], -1, AssetFileDescriptor.UNKNOWN_LENGTH, null, error);
        }
        static ProviderFile failingOpen(String name, String type, Exception error) {
            return new ProviderFile(name, type, new byte[0], -1, AssetFileDescriptor.UNKNOWN_LENGTH, error, null);
        }
    }

    static class FakeResolver extends ContentResolver {
        private final Map<Uri, ProviderFile> files = new HashMap<>();

        void put(Uri uri, ProviderFile file) { files.put(uri, file); }

        @Override public Cursor query(Uri uri, String[] projection, String selection, String[] args, String sortOrder, CancellationSignal signal) {
            if (signal != null && signal.isCanceled()) throw new OperationCanceledException();
            ProviderFile file = files.get(uri);
            if (file == null) return null;
            return new Cursor(file.displayName, file.cursorSize);
        }

        @Override public String getType(Uri uri) {
            ProviderFile file = files.get(uri);
            return file == null ? null : file.mediaType;
        }

        @Override public AssetFileDescriptor openAssetFileDescriptor(Uri uri, String mode, CancellationSignal signal) throws IOException {
            if (signal != null && signal.isCanceled()) throw new OperationCanceledException();
            ProviderFile file = files.get(uri);
            if (file == null) return null;
            if (file.openError instanceof RuntimeException) throw (RuntimeException) file.openError;
            if (file.openError instanceof IOException) throw (IOException) file.openError;
            InputStream stream = file.readError != null
                    ? new InputStream() {
                        @Override public int read() throws IOException { throw file.readError; }
                        @Override public int read(byte[] b, int off, int len) throws IOException { throw file.readError; }
                    }
                    : new ByteArrayInputStream(file.bytes);
            return new AssetFileDescriptor(file.afdLength, stream, new ParcelFileDescriptor());
        }
    }
}
