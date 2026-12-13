package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.PendingIntent;
import android.content.ActivityNotFoundException;
import android.content.BroadcastReceiver;
import android.content.ClipData;
import android.content.Context;
import android.content.Intent;
import android.content.IntentSender;
import android.content.pm.PackageManager;
import android.content.pm.ProviderInfo;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Queue;
import java.util.Set;
import java.util.function.Predicate;
import org.json.JSONArray;
import org.json.JSONObject;

public final class AndroidStreamShareFixture {
    public static void main(String[] args) throws Exception {
        switch (args[0]) {
            case "discovery": testDiscovery(); break;
            case "single-multi-mib": testSingleMultiMiB(); break;
            case "multi-file-duplicates": testMultiFileDuplicates(); break;
            case "chooser-target-selection": testChooserTargetSelection(); break;
            case "mid-stream-revocation": testMidStreamRevocation(); break;
            case "post-staging-revocation": testPostStagingRevocation(); break;
            case "lifecycle-cancellation": testLifecycleCancellation(); break;
            case "errors-and-validation": testErrorsAndValidation(); break;
            case "cache-sweep": testCacheSweep(); break;
            case "provider-security-and-mime": testProviderSecurityAndMime(); break;
            default: throw new AssertionError("Unknown scenario: " + args[0]);
        }
    }

    private static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    private static Context newContext(File cacheDir, boolean withTransferProvider) {
        Context ctx = new Context();
        ctx.cacheDir = cacheDir;
        ctx.packageName = "dev.gofastr.test";
        PackageManager pm = new PackageManager();
        if (withTransferProvider) {
            ProviderInfo info = new ProviderInfo();
            info.packageName = ctx.packageName;
            info.name = TransferProvider.class.getName();
            info.exported = false;
            info.grantUriPermissions = true;
            pm.providers.put(TransferProvider.authority(ctx), info);
        }
        ctx.packageManager = pm;
        return ctx;
    }

    private static TransferProvider newProvider(Context ctx) {
        TransferProvider p = new TransferProvider();
        p.attachContext(ctx);
        p.onCreate();
        return p;
    }

    private static int countShareDirs(File cacheDir) {
        File root = new File(cacheDir, "mobile-transfers");
        File[] children = root.listFiles();
        if (children == null) return 0;
        int n = 0;
        for (File child : children) {
            if (child.getName().startsWith("sh-")) n++;
        }
        return n;
    }

    private static JSONObject streamFileJson(String name, String mediaType, long size) {
        return JSON.object("name", name, "mediaType", mediaType, "size", size);
    }

    private static JSONObject shareJson(String title, String text, JSONObject... streamFiles) {
        JSONArray arr = new JSONArray();
        for (JSONObject f : streamFiles) arr.put(f);
        JSONObject req = JSON.object("streamFiles", arr);
        if (title != null) req.put("title", title);
        if (text != null) req.put("text", text);
        return req;
    }

    private static byte[] readProviderFile(TransferProvider provider, Uri uri) throws IOException {
        try (ParcelFileDescriptor pfd = provider.openFile(uri, "r");
             FileInputStream in = new FileInputStream(pfd.file)) {
            return in.readAllBytes();
        }
    }

    private static void testDiscovery() throws Exception {
        File cache = Files.createTempDirectory("share-disc").toFile();
        Context validCtx = newContext(cache, true);
        Context noProviderCtx = newContext(cache, false);
        FakeBridge fullBridge = new FakeBridge(true);
        FakeBridge legacyBridge = new FakeBridge(false);

        check(StreamShare.available(validCtx, fullBridge), "expected stream share available");
        check(List.of("text", "files", "stream-files").equals(StreamShare.operations(validCtx, fullBridge)),
                "expected text, files, stream-files");
        check(!StreamShare.available(validCtx, null), "null bridge must disable stream-files");
        check(List.of("text", "files").equals(StreamShare.operations(validCtx, null)), "null bridge ops");
        check(!StreamShare.available(validCtx, legacyBridge), "legacy bridge must disable stream-files");
        check(List.of("text", "files").equals(StreamShare.operations(validCtx, legacyBridge)), "legacy bridge ops");
        check(!StreamShare.available(noProviderCtx, fullBridge), "missing TransferProvider must disable stream-files");
        check(List.of("text", "files").equals(StreamShare.operations(noProviderCtx, fullBridge)), "no provider ops");
    }

    private static void testSingleMultiMiB() throws Exception {
        File cache = Files.createTempDirectory("share-single").toFile();
        Context ctx = newContext(cache, true);
        TransferProvider provider = newProvider(ctx);

        int size = (1 << 20) + 300 * 1024; // 1.3 MiB > 1 MiB inline cap
        byte[] payload = new byte[size];
        for (int i = 0; i < size; i++) payload[i] = (byte) ((i * 31 + 7) & 0xff);

        FakeBridge bridge = new FakeBridge(true);
        bridge.putShare("svc-1", new FakeFile("archive.pdf", "application/pdf", payload));

        FakeHost host = new FakeHost(ctx);
        StreamShare sharer = new StreamShare(bridge, host);
        sharer.resume();
        Object owner = new Object();
        List<JSONObject> outcomes = new ArrayList<>();

        sharer.start("svc-1", shareJson("Big PDF", "Attached report",
                streamFileJson("archive.pdf", "application/pdf", size)), true, owner, outcomes::add);
        check(host.progressShown == 1 && host.progressDismissed == 0, "progress dialog should open while staging");
        host.drainAll();

        check(host.progressDismissed == 1, "progress dialog must dismiss before chooser launch");
        check(host.launched.size() == 1, "expected 1 chooser launch");
        check(outcomes.isEmpty(), "must wait for chooser activityResult to settle");
        check(bridge.closedIds.contains("svc-1"), "Go stream bridge must close after chooser handoff");
        check(bridge.readCalls > 40, "expected >40 bounded 32 KiB reads, got " + bridge.readCalls);

        Intent chooser = host.launched.get(0);
        check(Intent.ACTION_CHOOSER.equals(chooser.action), "expected ACTION_CHOOSER");
        check((chooser.flags & Intent.FLAG_GRANT_READ_URI_PERMISSION) != 0, "chooser missing read grant flag");
        check("Big PDF".equals(chooser.extras.get(Intent.EXTRA_TITLE)), "chooser title mismatch");

        Intent target = (Intent) chooser.extras.get(Intent.EXTRA_INTENT);
        check(Intent.ACTION_SEND.equals(target.action), "single file must use ACTION_SEND");
        check("application/pdf".equals(target.type), "single file MIME mismatch: " + target.type);
        check("Big PDF".equals(target.extras.get(Intent.EXTRA_SUBJECT)), "subject mismatch");
        check("Attached report".equals(target.extras.get(Intent.EXTRA_TEXT)), "text mismatch");
        check((target.flags & Intent.FLAG_GRANT_READ_URI_PERMISSION) != 0, "target missing FLAG_GRANT_READ_URI_PERMISSION");
        check(target.clipData != null && target.clipData.getItemCount() == 1, "ClipData must contain 1 URI");

        Uri uri = (Uri) target.extras.get(Intent.EXTRA_STREAM);
        check(uri != null && uri.equals(target.clipData.getItemAt(0).getUri()), "EXTRA_STREAM must match ClipData");
        check("application/pdf".equals(provider.getType(uri)), "TransferProvider.getType mismatch");

        // Verify read-only enforcement on TransferProvider for streamed shares.
        for (String mode : List.of("w", "rw")) {
            boolean rejected = false;
            try {
                provider.openFile(uri, mode);
            } catch (FileNotFoundException expected) {
                rejected = true;
            }
            check(rejected, "TransferProvider allowed write mode " + mode);
        }

        // Verify display name, size, and exact >1 MiB bytes through TransferProvider.
        try (Cursor c = provider.query(uri, null, null, null, null)) {
            check(c != null && c.moveToFirst(), "TransferProvider.query failed");
            check("archive.pdf".equals(c.getString(c.getColumnIndex(OpenableColumns.DISPLAY_NAME))), "display name mismatch");
            check(size == c.getLong(c.getColumnIndex(OpenableColumns.SIZE)), "size mismatch");
        }
        check(Arrays.equals(payload, readProviderFile(provider, uri)), "staged >1 MiB payload mismatch");

        // Pausing while chooser is PRESENTING must NOT cancel the active share!
        sharer.pause();
        check(outcomes.isEmpty(), "pause during PRESENTING must not cancel");
        sharer.resume();

        // Chooser closes with RESULT_OK -> settles completed ONCE, staged file still readable for recipient app.
        check(sharer.activityResult(StreamShare.REQUEST_CODE, Activity.RESULT_OK), "activityResult not consumed");
        check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).optString("status")), "expected completed");
        // Duplicate activityResult is ignored.
        sharer.activityResult(StreamShare.REQUEST_CODE, Activity.RESULT_CANCELED);
        check(outcomes.size() == 1, "must settle only once");
        check(Arrays.equals(payload, readProviderFile(provider, uri)), "recipient must still read URI after handoff");
    }

    private static void testMultiFileDuplicates() throws Exception {
        File cache = Files.createTempDirectory("share-multi").toFile();
        Context ctx = newContext(cache, true);
        TransferProvider provider = newProvider(ctx);

        byte[] first = new byte[(1 << 20) + 65536];
        Arrays.fill(first, (byte) 0x5a);
        byte[] second = "second-duplicate-filename-content".getBytes(StandardCharsets.UTF_8);
        byte[] empty = new byte[0];

        FakeBridge bridge = new FakeBridge(true);
        bridge.putShare("svc-multi",
                new FakeFile("report.pdf", "application/pdf", first),
                new FakeFile("report.pdf", "application/pdf", second),
                new FakeFile("empty.txt", "text/plain", empty));

        FakeHost host = new FakeHost(ctx);
        StreamShare sharer = new StreamShare(bridge, host);
        sharer.resume();
        List<JSONObject> outcomes = new ArrayList<>();

        sharer.start("svc-multi", shareJson("Bundle", "",
                streamFileJson("report.pdf", "application/pdf", first.length),
                streamFileJson("report.pdf", "application/pdf", second.length),
                streamFileJson("empty.txt", "text/plain", 0)), true, new Object(), outcomes::add);
        host.drainAll();

        check(host.launched.size() == 1, "expected chooser launch for multi-file share");
        Intent target = (Intent) host.launched.get(0).extras.get(Intent.EXTRA_INTENT);
        check(Intent.ACTION_SEND_MULTIPLE.equals(target.action), "multi-file must use ACTION_SEND_MULTIPLE");
        check("*/*".equals(target.type), "mixed MIME types must use */*, got " + target.type);
        check((target.flags & Intent.FLAG_GRANT_READ_URI_PERMISSION) != 0, "missing read grant flag");
        @SuppressWarnings("unchecked")
        ArrayList<Uri> uris = (ArrayList<Uri>) target.extras.get(Intent.EXTRA_STREAM);
        check(uris != null && uris.size() == 3, "expected 3 URIs");
        check(target.clipData != null && target.clipData.getItemCount() == 3, "ClipData must have 3 URIs");
        check(!uris.get(0).equals(uris.get(1)), "duplicate filenames must have distinct isolated URIs");

        // Verify both "report.pdf" files kept exact leaf display name AND distinct contents!
        for (int i = 0; i < 2; i++) {
            try (Cursor c = provider.query(uris.get(i), null, null, null, null)) {
                check(c != null && c.moveToFirst(), "query failed for duplicate " + i);
                check("report.pdf".equals(c.getString(c.getColumnIndex(OpenableColumns.DISPLAY_NAME))), "leaf name lost");
            }
        }
        check(Arrays.equals(first, readProviderFile(provider, uris.get(0))), "first report.pdf bytes corrupted");
        check(Arrays.equals(second, readProviderFile(provider, uris.get(1))), "second report.pdf bytes corrupted");
        check(Arrays.equals(empty, readProviderFile(provider, uris.get(2))), "0-byte file mismatch");
        check("text/plain".equals(provider.getType(uris.get(2))), "third file MIME type mismatch");

        // Also check same-MIME multi-file preserves specific MIME type.
        sharer.activityResult(StreamShare.REQUEST_CODE, Activity.RESULT_CANCELED);
        host.drainDelayed();
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")), "expected cancelled on RESULT_CANCELED");
        check(ctx.registeredReceivers.isEmpty(), "chooser receiver must unregister after cancellation");

        bridge.putShare("svc-same-mime",
                new FakeFile("a.pdf", "application/pdf", second),
                new FakeFile("b.pdf", "application/pdf", second));
        sharer.start("svc-same-mime", shareJson("", "",
                streamFileJson("a.pdf", "application/pdf", second.length),
                streamFileJson("b.pdf", "application/pdf", second.length)), true, new Object(), outcomes::add);
        host.drainAll();
        Intent sameTarget = (Intent) host.launched.get(1).extras.get(Intent.EXTRA_INTENT);
        check("application/pdf".equals(sameTarget.type), "uniform MIME multi-file should keep application/pdf");
    }

    private static void fireChosenTarget(Context ctx, Intent chooser) {
        IntentSender sender = (IntentSender) chooser.extras.get(Intent.EXTRA_CHOSEN_COMPONENT_INTENT_SENDER);
        check(sender != null && sender.pendingIntent != null, "chooser missing chosen-target IntentSender");
        PendingIntent pi = sender.pendingIntent;
        check((pi.flags & PendingIntent.FLAG_ONE_SHOT) != 0, "PendingIntent must set FLAG_ONE_SHOT");
        check((pi.flags & PendingIntent.FLAG_IMMUTABLE) != 0, "PendingIntent must set FLAG_IMMUTABLE");
        check(ctx.packageName.equals(pi.intent.pkg), "callback intent must be package-scoped");
        check(ctx.registeredReceivers.size() == 1, "expected 1 registered chosen receiver, got " + ctx.registeredReceivers.size());
        BroadcastReceiver receiver = ctx.registeredReceivers.get(0);
        receiver.onReceive(ctx, pi.intent);
    }

    private static void testChooserTargetSelection() throws Exception {
        File cache = Files.createTempDirectory("share-chooser").toFile();
        Context ctx = newContext(cache, true);
        byte[] data = "chooser-payload".getBytes(StandardCharsets.UTF_8);
        FakeBridge bridge = new FakeBridge(true);
        FakeHost host = new FakeHost(ctx);
        StreamShare sharer = new StreamShare(bridge, host);
        sharer.resume();
        List<JSONObject> outcomes = new ArrayList<>();

        // 1. Android 14 (API 34): target chosen BEFORE activityResult(RESULT_CANCELED) -> settles completed!
        Build.VERSION.SDK_INT = 34;
        bridge.putShare("svc-before", new FakeFile("a.txt", "text/plain", data));
        sharer.start("svc-before", shareJson("Pick target", "", streamFileJson("a.txt", "text/plain", data.length)),
                true, new Object(), outcomes::add);
        host.drainAll();
        check(ctx.registeredReceivers.size() == 1, "expected chosen receiver registered");
        check(ctx.registeredFlags.get(0) == Context.RECEIVER_NOT_EXPORTED, "API 33+ must use RECEIVER_NOT_EXPORTED");

        // Wrong token and wrong action broadcasts are ignored.
        BroadcastReceiver activeReceiver = ctx.registeredReceivers.get(0);
        activeReceiver.onReceive(ctx, new Intent(ctx.packageName + StreamShare.CHOSEN_ACTION_SUFFIX)
                .putExtra(StreamShare.EXTRA_CHOSEN_TOKEN, "wrong-token"));
        activeReceiver.onReceive(ctx, new Intent("other.ACTION"));
        check(ctx.registeredReceivers.size() == 1, "wrong broadcast must not unregister receiver");

        sharer.pause();
        fireChosenTarget(ctx, host.launched.get(0));
        check(ctx.registeredReceivers.isEmpty(), "receiver must unregister once target chosen");
        check(outcomes.isEmpty(), "must still wait for activityResult before settling");
        sharer.activityResult(StreamShare.REQUEST_CODE, Activity.RESULT_CANCELED);
        check(outcomes.size() == 1, "expected 1 outcome");
        check("completed".equals(outcomes.get(0).optString("status")), "expected completed when target chosen, got " + outcomes);
        check("Share sheet handed off. Android does not confirm delivery.".equals(outcomes.get(0).optString("message")),
                "unexpected handoff message: " + outcomes.get(0).optString("message"));
        check(host.delayed.isEmpty(), "no drain runnable should be scheduled when already chosen");
        sharer.resume();

        // 2. Target chosen AFTER activityResult(RESULT_CANCELED) during main-thread drain -> settles completed!
        outcomes.clear();
        bridge.putShare("svc-after-resume", new FakeFile("b.txt", "text/plain", data));
        sharer.start("svc-after-resume", shareJson("Late receive", "", streamFileJson("b.txt", "text/plain", data.length)),
                true, new Object(), outcomes::add);
        host.drainAll();
        sharer.pause();
        sharer.activityResult(StreamShare.REQUEST_CODE, Activity.RESULT_CANCELED);
        check(outcomes.isEmpty(), "must not settle cancelled before resume drain");
        check(host.delayed.isEmpty(), "must wait for resume before starting cancellation drain while paused");
        sharer.resume();
        check(host.delayed.size() == 1 && host.delayed.peek().delayMillis == StreamShare.CHOOSER_DRAIN_DELAY_MS,
                "resume must schedule chooser drain");
        fireChosenTarget(ctx, host.launched.get(1));
        check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).optString("status")),
                "late onReceive during drain must settle completed, got " + outcomes);
        check("Share sheet handed off. Android does not confirm delivery.".equals(outcomes.get(0).optString("message")),
                "unexpected handoff message on late receive");
        check(host.delayed.isEmpty(), "drain runnable must be cancelled on completion");
        check(ctx.registeredReceivers.isEmpty(), "receiver must be unregistered");

        // 3. Target chosen AFTER activityResult(RESULT_CANCELED) while activity is still paused behind target app -> settles completed!
        outcomes.clear();
        bridge.putShare("svc-while-paused", new FakeFile("c.txt", "text/plain", data));
        sharer.start("svc-while-paused", shareJson("Paused receive", "", streamFileJson("c.txt", "text/plain", data.length)),
                true, new Object(), outcomes::add);
        host.drainAll();
        sharer.pause();
        sharer.activityResult(StreamShare.REQUEST_CODE, Activity.RESULT_CANCELED);
        check(outcomes.isEmpty(), "must wait while paused");
        fireChosenTarget(ctx, host.launched.get(2));
        check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).optString("status")),
                "onReceive while paused after activityResult must settle completed");
        sharer.resume();

        // 4. User presses Back in chooser (no target chosen) -> drain expires -> settles cancelled and unregisters receiver!
        outcomes.clear();
        bridge.putShare("svc-back", new FakeFile("d.txt", "text/plain", data));
        sharer.start("svc-back", shareJson("Dismiss", "", streamFileJson("d.txt", "text/plain", data.length)),
                true, new Object(), outcomes::add);
        host.drainAll();
        PendingIntent backPending = ((IntentSender) host.launched.get(3).extras.get(Intent.EXTRA_CHOSEN_COMPONENT_INTENT_SENDER)).pendingIntent;
        sharer.pause();
        sharer.activityResult(StreamShare.REQUEST_CODE, Activity.RESULT_CANCELED);
        sharer.resume();
        check(outcomes.isEmpty(), "must wait for drain before settling cancelled");
        host.drainDelayed();
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")),
                "dismissed chooser must settle cancelled, got " + outcomes);
        check("Share sheet closed. Android does not confirm delivery.".equals(outcomes.get(0).optString("message")),
                "unexpected dismissed message: " + outcomes.get(0).optString("message"));
        check(ctx.registeredReceivers.isEmpty(), "receiver must unregister after cancelled drain");
        check(backPending.cancelled, "PendingIntent must be cancelled after dismissal");

        // 5. API 32 uses 2-arg registerReceiver (flags == 0) and ownerLost/dispose clean up receivers + pending intents.
        Build.VERSION.SDK_INT = 32;
        outcomes.clear();
        Object owner = new Object();
        bridge.putShare("svc-api32", new FakeFile("e.txt", "text/plain", data));
        sharer.start("svc-api32", shareJson("API 32", "", streamFileJson("e.txt", "text/plain", data.length)),
                true, owner, outcomes::add);
        host.drainAll();
        check(ctx.registeredReceivers.size() == 1 && ctx.registeredFlags.get(0) == 0, "API 32 must use 2-arg registerReceiver");
        PendingIntent api32Pending = ((IntentSender) host.launched.get(4).extras.get(Intent.EXTRA_CHOSEN_COMPONENT_INTENT_SENDER)).pendingIntent;
        sharer.ownerLost(owner);
        check(ctx.registeredReceivers.isEmpty() && api32Pending.cancelled, "ownerLost must unregister receiver and cancel PendingIntent");
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")), "ownerLost must settle cancelled");

        // 6. PendingIntent failure falls back to 2-arg createChooser cleanly without leaking receiver.
        Build.VERSION.SDK_INT = 34;
        outcomes.clear();
        ctx.failPendingIntent = true;
        bridge.putShare("svc-fallback", new FakeFile("f.txt", "text/plain", data));
        sharer.start("svc-fallback", shareJson("Fallback", "", streamFileJson("f.txt", "text/plain", data.length)),
                true, new Object(), outcomes::add);
        host.drainAll();
        ctx.failPendingIntent = false;
        check(ctx.registeredReceivers.isEmpty(), "failed PendingIntent must unregister receiver immediately");
        check(host.launched.get(5).extras.get(Intent.EXTRA_CHOSEN_COMPONENT_INTENT_SENDER) == null, "fallback chooser must omit sender");
        sharer.activityResult(StreamShare.REQUEST_CODE, Activity.RESULT_CANCELED);
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")), "fallback RESULT_CANCELED must settle immediately");
    }

    private static void testMidStreamRevocation() throws Exception {
        File cache = Files.createTempDirectory("share-mid-rev").toFile();
        Context ctx = newContext(cache, true);
        byte[] data = new byte[128 * 1024]; // 4 chunks
        FakeBridge bridge = new FakeBridge(true);
        bridge.putShare("svc-rev", new FakeFile("doc.bin", "application/octet-stream", data));
        bridge.revokeAfterReads = 2;

        FakeHost host = new FakeHost(ctx);
        StreamShare sharer = new StreamShare(bridge, host);
        sharer.resume();
        List<JSONObject> outcomes = new ArrayList<>();

        sharer.start("svc-rev", shareJson("Doc", "",
                streamFileJson("doc.bin", "application/octet-stream", data.length)), true, new Object(), outcomes::add);
        host.drainAll();

        check(host.launched.isEmpty(), "revoked share must never launch chooser");
        check(countShareDirs(cache) == 0, "staging dir must be deleted immediately on mid-stream revocation");
        check(bridge.closedIds.contains("svc-rev"), "bridge must close on mid-stream revocation");
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")),
                "mid-stream revocation must settle cancelled, got " + outcomes);
    }

    private static void testPostStagingRevocation() throws Exception {
        // Case 1: revoked after EOF on worker checkShareActive
        File cache = Files.createTempDirectory("share-post-rev").toFile();
        Context ctx = newContext(cache, true);
        byte[] data = "secret-bytes".getBytes(StandardCharsets.UTF_8);

        FakeBridge bridge = new FakeBridge(true);
        bridge.putShare("svc-post-1", new FakeFile("secret.txt", "text/plain", data));
        bridge.revokeOnCheckCall = 1; // fires on worker checkShareActive

        FakeHost host = new FakeHost(ctx);
        StreamShare sharer = new StreamShare(bridge, host);
        sharer.resume();
        List<JSONObject> outcomes = new ArrayList<>();

        sharer.start("svc-post-1", shareJson("Secret", "",
                streamFileJson("secret.txt", "text/plain", data.length)), true, new Object(), outcomes::add);
        host.drainAll();

        check(host.launched.isEmpty(), "worker post-staging revocation must block chooser");
        check(countShareDirs(cache) == 0, "worker post-staging revocation must delete staging dir immediately");
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")), "expected cancelled");

        // Case 2: revoked AFTER worker finishes, right before main thread launches Intent.createChooser!
        bridge.putShare("svc-post-2", new FakeFile("secret2.txt", "text/plain", data));
        bridge.checkCalls = 0;
        bridge.revokeOnCheckCall = 2; // passes worker check (#1), fails main-thread pre-launch check (#2)
        outcomes.clear();

        sharer.start("svc-post-2", shareJson("Secret 2", "",
                streamFileJson("secret2.txt", "text/plain", data.length)), true, new Object(), outcomes::add);
        host.drainWorkers();
        check(countShareDirs(cache) == 1, "staging dir should exist before main check");
        host.drainMain();

        check(host.launched.isEmpty(), "pre-launch revocation check must block chooser");
        check(countShareDirs(cache) == 0, "pre-launch revocation must delete staging dir immediately");
        check(bridge.closedIds.contains("svc-post-2"), "pre-launch revocation must close bridge");
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")), "expected cancelled");
    }

    private static void testLifecycleCancellation() throws Exception {
        byte[] data = "payload-for-lifecycle".getBytes(StandardCharsets.UTF_8);
        for (String trigger : List.of("pause", "cancel-dialog", "owner-lost", "dispose")) {
            File cache = Files.createTempDirectory("share-life-" + trigger).toFile();
            Context ctx = newContext(cache, true);
            FakeBridge bridge = new FakeBridge(true);
            bridge.putShare("svc-" + trigger, new FakeFile("a.txt", "text/plain", data));
            FakeHost host = new FakeHost(ctx);
            StreamShare sharer = new StreamShare(bridge, host);
            sharer.resume();
            Object owner = new Object();
            List<JSONObject> outcomes = new ArrayList<>();

            sharer.start("svc-" + trigger, shareJson("A", "",
                    streamFileJson("a.txt", "text/plain", data.length)), true, owner, outcomes::add);
            // Stage on worker, pause BEFORE main thread runs presentStaged.
            host.drainWorkers();
            check(countShareDirs(cache) == 1, trigger + ": expected staged dir before lifecycle event");

            switch (trigger) {
                case "pause": sharer.pause(); break;
                case "cancel-dialog": host.lastCancelAction.run(); break;
                case "owner-lost": sharer.ownerLost(owner); break;
                case "dispose": sharer.dispose(); break;
            }
            host.drainAll();

            check(host.launched.isEmpty(), trigger + ": must not launch chooser");
            check(countShareDirs(cache) == 0, trigger + ": staging dir must be deleted immediately");
            check(bridge.closedIds.contains("svc-" + trigger), trigger + ": bridge must close");
            if ("dispose".equals(trigger)) {
                check(outcomes.isEmpty(), "dispose must not invoke settlement callback");
            } else {
                check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).optString("status")),
                        trigger + ": expected single cancelled outcome, got " + outcomes);
            }
        }
    }

    private static void testErrorsAndValidation() throws Exception {
        File cache = Files.createTempDirectory("share-err").toFile();
        Context ctx = newContext(cache, true);
        FakeBridge bridge = new FakeBridge(true);
        FakeHost host = new FakeHost(ctx);
        StreamShare sharer = new StreamShare(bridge, host);
        sharer.resume();
        List<JSONObject> outcomes = new ArrayList<>();

        // Invalid: mixed inline files and streamFiles.
        JSONObject mixed = shareJson("Mix", "", streamFileJson("a.txt", "text/plain", 3));
        mixed.put("files", new JSONArray().put(JSON.object("name", "b.txt", "mediaType", "text/plain", "data", "YWJj")));
        sharer.start("svc-mix", mixed, true, new Object(), outcomes::add);
        check(outcomes.size() == 1 && "failed".equals(outcomes.get(0).optString("status")), "mixed request must fail");
        check(bridge.closedIds.contains("svc-mix"), "mixed request must close bridge");

        // Invalid: path traversal filename.
        outcomes.clear();
        sharer.start("svc-trav", shareJson("Bad", "", streamFileJson("../evil.txt", "text/plain", 3)), true, new Object(), outcomes::add);
        check(outcomes.size() == 1 && "failed".equals(outcomes.get(0).optString("status")), "traversal name must fail");

        // Invalid: >4 files.
        outcomes.clear();
        sharer.start("svc-5", shareJson("Too many", "",
                streamFileJson("1.txt", "text/plain", 1),
                streamFileJson("2.txt", "text/plain", 1),
                streamFileJson("3.txt", "text/plain", 1),
                streamFileJson("4.txt", "text/plain", 1),
                streamFileJson("5.txt", "text/plain", 1)), true, new Object(), outcomes::add);
        check(outcomes.size() == 1 && "failed".equals(outcomes.get(0).optString("status")), ">4 files must fail");

        // I/O failure mid-stream deletes staging dir and settles "failed".
        outcomes.clear();
        byte[] data = "hello".getBytes(StandardCharsets.UTF_8);
        bridge.putShare("svc-io", new FakeFile("a.txt", "text/plain", data));
        bridge.ioErrorOnRead = true;
        sharer.start("svc-io", shareJson("IO", "", streamFileJson("a.txt", "text/plain", data.length)), true, new Object(), outcomes::add);
        host.drainAll();
        bridge.ioErrorOnRead = false;
        check(countShareDirs(cache) == 0, "I/O failure must delete staging dir");
        check(outcomes.size() == 1 && "failed".equals(outcomes.get(0).optString("status")), "I/O error must settle failed");

        // ActivityNotFoundException on launchChooser -> deletes staging dir, revokes URIs, settles "unsupported".
        outcomes.clear();
        bridge.putShare("svc-noapp", new FakeFile("a.txt", "text/plain", data));
        host.launchError = new ActivityNotFoundException();
        sharer.start("svc-noapp", shareJson("NoApp", "", streamFileJson("a.txt", "text/plain", data.length)), true, new Object(), outcomes::add);
        host.drainAll();
        host.launchError = null;
        check(countShareDirs(cache) == 0, "ActivityNotFoundException must delete staging dir");
        check(!ctx.revokedUris.isEmpty(), "ActivityNotFoundException must revoke URIs");
        check(ctx.registeredReceivers.isEmpty(), "ActivityNotFoundException must unregister chooser receiver");
        check(outcomes.size() == 1 && "unsupported".equals(outcomes.get(0).optString("status")), "expected unsupported");

        // SecurityException on launchChooser -> deletes staging dir, settles "denied".
        outcomes.clear();
        bridge.putShare("svc-denied", new FakeFile("a.txt", "text/plain", data));
        host.launchError = new SecurityException("blocked");
        sharer.start("svc-denied", shareJson("Denied", "", streamFileJson("a.txt", "text/plain", data.length)), true, new Object(), outcomes::add);
        host.drainAll();
        host.launchError = null;
        check(countShareDirs(cache) == 0, "SecurityException must delete staging dir");
        check(ctx.registeredReceivers.isEmpty(), "SecurityException must unregister chooser receiver");
        check(outcomes.size() == 1 && "denied".equals(outcomes.get(0).optString("status")), "expected denied");

        // RuntimeException from showProgress (e.g. BadTokenException) must settle failed, close bridge, and clear active!
        outcomes.clear();
        bridge.putShare("svc-badtoken", new FakeFile("a.txt", "text/plain", data));
        host.showProgressError = new RuntimeException("BadTokenException");
        sharer.start("svc-badtoken", shareJson("BadToken", "", streamFileJson("a.txt", "text/plain", data.length)), true, new Object(), outcomes::add);
        host.showProgressError = null;
        check(bridge.closedIds.contains("svc-badtoken"), "showProgress failure must close bridge");
        check(outcomes.size() == 1 && "failed".equals(outcomes.get(0).optString("status")), "showProgress failure must settle failed");
        check(host.workers.isEmpty(), "showProgress failure must not schedule worker");
        // Verify active was cleared so a follow-up share succeeds.
        outcomes.clear();
        bridge.putShare("svc-after-badtoken", new FakeFile("a.txt", "text/plain", data));
        sharer.start("svc-after-badtoken", shareJson("FollowUp", "", streamFileJson("a.txt", "text/plain", data.length)), true, new Object(), outcomes::add);
        host.drainAll();
        check(host.launched.size() == 1, "active share should be cleared after showProgress failure");
        sharer.activityResult(StreamShare.REQUEST_CODE, Activity.RESULT_OK);
    }

    private static void testCacheSweep() throws Exception {
        File cache = Files.createTempDirectory("share-sweep").toFile();
        Context ctx = newContext(cache, true);

        // Create an in-progress (pinned) staging directory with an ancient mtime (>15 min old).
        File pinned = TransferProvider.createShareDirectory(ctx, 10);
        File pinnedFile = TransferProvider.createShareFile(ctx, pinned, 0, "active.txt", "text/plain");
        Files.writeString(pinnedFile.toPath(), "staging-in-progress");
        pinned.setLastModified(System.currentTimeMillis() - 30 * 60 * 1000L);

        // Create an expired handed-off (unpinned) share directory (>15 min old) and a fresh unpinned one.
        File expired = TransferProvider.createShareDirectory(ctx, 10);
        File expiredFile = TransferProvider.createShareFile(ctx, expired, 0, "old.txt", "text/plain");
        Files.writeString(expiredFile.toPath(), "old");
        expired.setLastModified(System.currentTimeMillis() - 20 * 60 * 1000L);

        File fresh = TransferProvider.createShareDirectory(ctx, 10);
        File freshFile = TransferProvider.createShareFile(ctx, fresh, 0, "new.txt", "text/plain");
        Files.writeString(freshFile.toPath(), "new");
        TransferProvider.unpinShareDirectory(fresh);

        // Inline TransferProvider file should remain untouched by share sweep.
        File inline = TransferProvider.create(ctx, "inline.txt");
        Files.writeString(inline.toPath(), "keep");

        // While pinned, BOTH pinned and expired (still pinned) survive clean().
        TransferProvider.clean(ctx);
        check(pinned.exists() && pinnedFile.exists(), "pinned staging directory was wrongly deleted by clean()");
        check(expired.exists() && expiredFile.exists(), "pinned expired directory was wrongly deleted before unpin");
        check(fresh.exists() && freshFile.exists(), "fresh share directory was wrongly swept");
        check(inline.exists(), "inline transfer file was wrongly swept");

        // Once expired is unpinned (chooser handoff), clean() deletes it while still keeping pinned!
        TransferProvider.unpinShareDirectory(expired);
        TransferProvider.clean(ctx);
        check(!expired.exists(), "unpinned expired share directory was not swept");
        check(pinned.exists() && pinnedFile.exists(), "pinned staging directory must survive clean() after sibling unpin");

        // Exceeding MAX_SHARE_DIRS (8) sweeps oldest unpinned directories while NEVER deleting pinned!
        for (int i = 0; i < 10; i++) {
            File d = TransferProvider.createShareDirectory(ctx, 10);
            File f = TransferProvider.createShareFile(ctx, d, 0, "f.txt", "text/plain");
            Files.writeString(f.toPath(), "x");
            d.setLastModified(System.currentTimeMillis() - (10 - i) * 1000L);
            TransferProvider.unpinShareDirectory(d);
        }
        check(pinned.exists() && pinnedFile.exists(), "pinned staging directory was wrongly deleted by sweepShareCache()");
        check(countShareDirs(cache) <= 8, "share cache exceeded MAX_SHARE_DIRS: " + countShareDirs(cache));
        check(inline.exists(), "inline transfer file must survive share cache sweep");

        // Cancelling removes and unpins the active staging directory cleanly.
        TransferProvider.removeShareDirectory(pinned);
        check(!pinned.exists(), "removeShareDirectory did not delete pinned staging directory");
    }

    private static void testProviderSecurityAndMime() throws Exception {
        File cache = Files.createTempDirectory("share-mime").toFile();
        Context ctx = newContext(cache, true);
        TransferProvider provider = newProvider(ctx);

        // Parameterized MIME type (mixed case + charset parameter) through StreamShare and TransferProvider.
        byte[] textBytes = "hello utf-8".getBytes(StandardCharsets.UTF_8);
        FakeBridge bridge = new FakeBridge(true);
        bridge.putShare("svc-param", new FakeFile("notes.txt", "Text/Plain; charset=utf-8", textBytes));
        FakeHost host = new FakeHost(ctx);
        StreamShare sharer = new StreamShare(bridge, host);
        sharer.resume();
        List<JSONObject> outcomes = new ArrayList<>();

        sharer.start("svc-param", shareJson("Notes", "",
                streamFileJson("notes.txt", "Text/Plain; charset=utf-8", textBytes.length)), true, new Object(), outcomes::add);
        host.drainAll();
        check(host.launched.size() == 1, "expected chooser launch for parameterized MIME");

        Intent target = (Intent) host.launched.get(0).extras.get(Intent.EXTRA_INTENT);
        check("text/plain".equals(target.type), "intent type must be normalized base MIME, got " + target.type);
        Uri uri = (Uri) target.extras.get(Intent.EXTRA_STREAM);
        check("text/plain".equals(provider.getType(uri)), "getType must return normalized base MIME, got " + provider.getType(uri));

        String[] exact = provider.getStreamTypes(uri, "text/plain");
        check(exact != null && exact.length == 1 && "text/plain".equals(exact[0]),
                "getStreamTypes(text/plain) failed for parameterized MIME: " + Arrays.toString(exact));
        String[] wildcard = provider.getStreamTypes(uri, "text/*");
        check(wildcard != null && wildcard.length == 1 && "text/plain".equals(wildcard[0]),
                "getStreamTypes(text/*) failed: " + Arrays.toString(wildcard));
        check(provider.getStreamTypes(uri, "image/*") == null, "getStreamTypes(image/*) must return null");

        // openFile(uri, null) must throw FileNotFoundException, never NullPointerException.
        boolean nullModeRejected = false;
        try {
            provider.openFile(uri, null);
        } catch (FileNotFoundException expected) {
            nullModeRejected = true;
        }
        check(nullModeRejected, "openFile(uri, null) must throw FileNotFoundException");

        // Filename segment mismatch under same sh-<uuid>/<index>: must return null from getType/query and reject openFile.
        String shareDirName = uri.getPathSegments().get(0);
        Uri mismatchUri = new Uri.Builder()
                .scheme("content")
                .authority(TransferProvider.authority(ctx))
                .appendPath(shareDirName)
                .appendPath("0")
                .appendPath("other.txt")
                .build();
        check(provider.getType(mismatchUri) == null, "getType must return null for filename mismatch");
        check(provider.getStreamTypes(mismatchUri, "*/*") == null, "getStreamTypes must return null for filename mismatch");
        check(provider.query(mismatchUri, null, null, null, null) == null, "query must return null for missing/mismatch sh- URI");
        boolean mismatchRejected = false;
        try {
            provider.openFile(mismatchUri, "r");
        } catch (FileNotFoundException expected) {
            mismatchRejected = true;
        }
        check(mismatchRejected, "openFile must reject filename mismatch");

        // Even if another file exists in the same slot without a SHARE_TYPES entry, SHARE_TYPES must not bleed across filenames.
        File slotOther = new File(new File(new File(cache, "mobile-transfers"), shareDirName), "0/other.pdf");
        Files.writeString(slotOther.toPath(), "pdf");
        Uri slotOtherUri = new Uri.Builder()
                .scheme("content")
                .authority(TransferProvider.authority(ctx))
                .appendPath(shareDirName)
                .appendPath("0")
                .appendPath("other.pdf")
                .build();
        check("application/pdf".equals(provider.getType(slotOtherUri)),
                "SHARE_TYPES must be keyed by full dir/index/name, got " + provider.getType(slotOtherUri));

        // Invalid filename segment (colon) must be rejected by getType/query/openFile.
        Uri invalidNameUri = new Uri.Builder()
                .scheme("content")
                .authority(TransferProvider.authority(ctx))
                .appendPath(shareDirName)
                .appendPath("0")
                .appendPath("bad:name.txt")
                .build();
        check(provider.getType(invalidNameUri) == null, "getType must reject invalid sh- filename");
        check(provider.query(invalidNameUri, null, null, null, null) == null, "query must reject invalid sh- filename");

        // After deleting/sweeping the share directory, query/getType/getStreamTypes must return null (no fabricated rows!).
        File shareDirFile = new File(new File(cache, "mobile-transfers"), shareDirName);
        TransferProvider.removeShareDirectory(shareDirFile);
        check(provider.query(uri, null, null, null, null) == null, "query must return null after share dir deletion");
        check(provider.getType(uri) == null, "getType must return null after share dir deletion");
        check(provider.getStreamTypes(uri, "*/*") == null, "getStreamTypes must return null after share dir deletion");
        boolean deletedRejected = false;
        try {
            provider.openFile(uri, "r");
        } catch (FileNotFoundException expected) {
            deletedRejected = true;
        }
        check(deletedRejected, "openFile must throw FileNotFoundException after deletion");
    }

    private static final class FakeFile {
        final String name;
        final String mediaType;
        final byte[] data;
        FakeFile(String name, String mediaType, byte[] data) {
            this.name = name;
            this.mediaType = mediaType;
            this.data = data;
        }
    }

    private static final class FakeBridge implements StreamFiles.Bridge {
        private final boolean streamShareSupported;
        private final Map<String, FakeFile[]> shares = new HashMap<>();
        private final Map<String, int[]> offsets = new HashMap<>();
        final Set<String> closedIds = new HashSet<>();
        int readCalls;
        int checkCalls;
        int revokeAfterReads = -1;
        int revokeOnCheckCall = -1;
        boolean ioErrorOnRead;

        FakeBridge(boolean streamShareSupported) {
            this.streamShareSupported = streamShareSupported;
        }

        void putShare(String id, FakeFile... files) {
            shares.put(id, files);
            offsets.put(id, new int[files.length]);
            closedIds.remove(id);
        }

        @Override public int chunkSize() { return 32 << 10; }
        @Override public void beginImport(String id, String directory, String name, String mediaType) {}
        @Override public void writeImport(String id, byte[] bytes, int count) {}
        @Override public void finishImport(String id) {}
        @Override public int readExport(String id, byte[] bytes) { return 0; }
        @Override public void cancel(String id) {}
        @Override public void release(String id) {}

        @Override public boolean supportsStreamShare() { return streamShareSupported; }

        @Override public int openShare(String id) throws Exception {
            FakeFile[] files = shares.get(id);
            if (files == null || closedIds.contains(id)) throw new Exception("sharing: streamed share is unavailable");
            return files.length;
        }

        @Override public String shareFileName(String id, int index) throws Exception {
            return shares.get(id)[index].name;
        }

        @Override public String shareFileMediaType(String id, int index) throws Exception {
            return shares.get(id)[index].mediaType;
        }

        @Override public long shareFileSize(String id, int index) throws Exception {
            return shares.get(id)[index].data.length;
        }

        @Override public int readShareChunk(String id, int index, byte[] bytes) throws Exception {
            if (closedIds.contains(id)) throw new Exception("files: handle was revoked");
            if (ioErrorOnRead) throw new IOException("disk failure");
            if (revokeAfterReads >= 0 && readCalls >= revokeAfterReads) {
                throw new Exception("files: handle was revoked");
            }
            FakeFile file = shares.get(id)[index];
            int[] fileOffsets = offsets.get(id);
            int off = fileOffsets[index];
            if (off >= file.data.length) return 0;
            int n = Math.min(bytes.length, file.data.length - off);
            System.arraycopy(file.data, off, bytes, 0, n);
            fileOffsets[index] = off + n;
            readCalls++;
            return n;
        }

        @Override public void checkShareActive(String id) throws Exception {
            checkCalls++;
            if (closedIds.contains(id) || (revokeOnCheckCall > 0 && checkCalls >= revokeOnCheckCall)) {
                throw new Exception("files: handle was revoked");
            }
        }

        @Override public void closeShare(String id) {
            closedIds.add(id);
        }
    }

    private static final class DelayedTask {
        final Runnable task;
        final long delayMillis;
        boolean cancelled;
        DelayedTask(Runnable task, long delayMillis) {
            this.task = task;
            this.delayMillis = delayMillis;
        }
    }

    private static final class FakeHost implements StreamShare.Host {
        final Context ctx;
        final Queue<Runnable> workers = new ArrayDeque<>();
        final Queue<Runnable> main = new ArrayDeque<>();
        final Queue<DelayedTask> delayed = new ArrayDeque<>();
        final List<Intent> launched = new ArrayList<>();
        Predicate<Object> owns = o -> true;
        RuntimeException showProgressError;
        RuntimeException launchError;
        int progressShown;
        int progressDismissed;
        Runnable lastCancelAction;

        FakeHost(Context ctx) { this.ctx = ctx; }

        @Override public Context context() { return ctx; }
        @Override public boolean ownsForegroundTask(Object owner) { return owns.test(owner); }
        @Override public Runnable showProgress(String title, Runnable onCancel) {
            if (showProgressError != null) throw showProgressError;
            progressShown++;
            lastCancelAction = onCancel;
            return () -> progressDismissed++;
        }
        @Override public void launchChooser(Intent chooserIntent) {
            if (launchError != null) throw launchError;
            launched.add(chooserIntent);
        }
        @Override public void runOnWorker(Runnable task) { workers.add(task); }
        @Override public void runOnMain(Runnable task) { main.add(task); }
        @Override public Runnable postDelayedOnMain(Runnable task, long delayMillis) {
            DelayedTask entry = new DelayedTask(task, delayMillis);
            delayed.add(entry);
            return () -> {
                entry.cancelled = true;
                delayed.remove(entry);
            };
        }

        void drainWorkers() { while (!workers.isEmpty()) workers.remove().run(); }
        void drainMain() { while (!main.isEmpty()) main.remove().run(); }
        void drainDelayed() {
            while (!delayed.isEmpty()) {
                DelayedTask entry = delayed.remove();
                if (!entry.cancelled) entry.task.run();
            }
        }
        void drainAll() {
            while (!workers.isEmpty() || !main.isEmpty()) {
                drainWorkers();
                drainMain();
            }
        }
    }
}
