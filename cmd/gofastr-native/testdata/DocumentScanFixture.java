public class DocumentScanFixture {
    private static final int GRANTED = PackageManager.PERMISSION_GRANTED;

    public static void main(String[] args) throws Exception {
        new DocumentScanFixture().availabilityAndAdmission();
        new DocumentScanFixture().permissionLifecycleAndCodePersistence();
        new DocumentScanFixture().multiPageCaptureAndPdfStreaming();
        new DocumentScanFixture().cameraOutcomesAndReadValidation();
        new DocumentScanFixture().pdfStreamingLimitsAndSwallowedErrors();
        new DocumentScanFixture().pauseCancelOwnerLossAndDispose();
        new DocumentScanFixture().executorRejectionCleansUp();
    }

    private void availabilityAndAdmission() throws Exception {
        Env env = new Env();
        require(env.scan.available(), "configured host should advertise scan");

        env.host.scanEnabled = false;
        require(!env.scan.available(), "opt-in disabled must not advertise scan");
        env.host.scanEnabled = true;

        env.host.cameraEnabled = false;
        require(!env.scan.available(), "disabled camera must not advertise scan");
        env.host.cameraEnabled = true;

        env.host.packages.hasCamera = false;
        require(!env.scan.available(), "missing camera app must not advertise scan");
        env.host.packages.hasCamera = true;

        env.host.packages.securityException = true;
        require(!env.scan.available(), "SecurityException during resolve must return false");
        env.host.packages.securityException = false;

        DocumentScan noBridge = new DocumentScan(env.host, null, null);
        require(!noBridge.available(), "null bridge must not advertise scan");

        // Non-admitted, null owner, or background start cancels and releases bridge.
        env.scan.resume();
        env.start("id-unadmitted", 2, 1024, false, env.owner);
        env.expectStatus("cancelled");
        require(env.bridge.released.contains("id-unadmitted"), "unadmitted start must release bridge");

        env.start("id-no-owner", 2, 1024, true, null);
        env.expectStatus("cancelled");
        require(env.bridge.released.contains("id-no-owner"), "null owner start must release bridge");

        env.scan.pause();
        env.start("id-bg", 2, 1024, true, env.owner);
        env.expectStatus("cancelled");
        require(env.bridge.released.contains("id-bg"), "background start must release bridge");
        env.scan.resume();

        // Empty ID or unavailable host settles unsupported.
        env.start("", 2, 1024, true, env.owner);
        env.expectStatus("unsupported");
        env.start(null, 2, 1024, true, env.owner);
        env.expectStatus("unsupported");

        env.host.packages.hasCamera = false;
        env.start("id-nocam", 2, 1024, true, env.owner);
        env.expectStatus("unsupported");
        require(env.bridge.released.contains("id-nocam"), "unsupported start must release bridge");
        env.host.packages.hasCamera = true;

        // Invalid bounds (including > int32 maxBytes) fail and release bridge.
        long[][] badLimits = {
            {0, 1024}, {-1, 1024}, {9, 1024},
            {2, 0}, {2, -5}, {2, (16L << 20) + 1}, {2, 3_000_000_000L},
        };
        for (int i = 0; i < badLimits.length; i++) {
            String id = "id-bad-" + i;
            env.start(id, badLimits[i][0], badLimits[i][1], true, env.owner);
            env.expectStatus("failed");
            require(env.bridge.released.contains(id), "invalid limits must release bridge: " + id);
        }

        // Concurrent start while a task is active fails without clobbering the active task.
        env.start("id-active", 2, 4096, true, env.owner);
        require(env.host.launches == 1, "active task should launch camera");
        List<String> second = new ArrayList<>();
        env.scan.start("id-second", 2, 4096, true, env.owner, second::add);
        require(second.size() == 1 && "failed".equals(second.get(0)), "concurrent scan should fail immediately");
        require(env.scan.cancel(), "active scan should still be active and cancellable");
        env.expectStatus("cancelled");
        env.cleanup();
    }

    private void permissionLifecycleAndCodePersistence() throws Exception {
        Env env = new Env();
        env.host.needsPermission = true;
        env.scan.resume();

        // Interrupted permission dialog (empty grants) settles cancelled.
        env.start("perm-empty", 2, 4096, true, env.owner);
        require(env.host.permissionRequests == 1 && env.host.launches == 0, "should request permission first");
        int code1 = env.host.lastPermissionCode;
        require(code1 >= 0x0800 && code1 <= 0x0fff, "request code out of DocumentScan range: " + code1);
        require(!env.scan.permissionsResult(code1 + 1, new int[]{GRANTED}), "wrong code must be ignored");
        require(env.scan.permissionsResult(code1, new int[0]), "matching code must be consumed");
        env.expectStatus("cancelled");
        require(env.bridge.released.contains("perm-empty"), "interrupted permission must release bridge");

        // Denied permission settles denied.
        env.start("perm-deny", 2, 4096, true, env.owner);
        int code2 = env.host.lastPermissionCode;
        require(code2 == code1 + 1, "request codes must advance monotonically");
        require(env.scan.permissionsResult(code2, new int[]{-1}), "denied permission must be consumed");
        env.expectStatus("denied");

        // Granted while paused waits for resume() before launching camera.
        env.start("perm-grant", 2, 4096, true, env.owner);
        int code3 = env.host.lastPermissionCode;
        env.scan.pause(); // Permission dialog pauses activity; must NOT cancel.
        require(env.outcomes.isEmpty(), "pause during PERMISSION must not cancel");
        require(env.scan.permissionsResult(code3, new int[]{GRANTED}), "grant must be consumed");
        require(env.host.launches == 0, "must wait for resume before launching camera");
        env.scan.resume();
        require(env.host.launches == 1, "resume must launch camera after grant");
        require(env.host.lastActivityCode == code3 + 1, "camera launch must allocate next request code");
        env.scan.cancel();
        env.expectStatus("cancelled");

        // Bundle save/restore keeps monotonic nextCode and clamps corrupted values.
        Bundle saved = new Bundle();
        env.scan.save(saved);
        DocumentScan restored = new DocumentScan(env.host, env.bridge, saved);
        restored.resume();
        List<String> out = new ArrayList<>();
        restored.start("perm-restored", 2, 4096, true, env.owner, out::add);
        require(env.host.lastPermissionCode > env.host.lastActivityCode, "restored nextCode must not reuse prior codes");
        restored.cancel();

        Bundle corrupt = new Bundle();
        corrupt.putInt("gofastr.scan.nextCode", 403);
        DocumentScan clamped = new DocumentScan(env.host, env.bridge, corrupt);
        clamped.resume();
        clamped.start("perm-clamped", 2, 4096, true, env.owner, out::add);
        require(env.host.lastPermissionCode == 0x0800, "corrupt saved nextCode must clamp to FIRST_CODE");
        clamped.cancel();
        env.cleanup();
    }

    private void multiPageCaptureAndPdfStreaming() throws Exception {
        Env env = new Env();
        env.scan.resume();
        env.start("scan-2pages", 2, 16 << 20, true, env.owner);
        require(env.host.launches == 1, "first page camera should launch");
        int code1 = env.host.lastActivityCode;
        File capture1 = env.host.lastCaptureFile();
        // Page 1: oversized 2560x1920 JPEG with EXIF ROTATE_90 -> downsampled by 2 to 1280x960, rotated to 960x1280.
        writeFakeJpeg(capture1, "image/jpeg", 2560, 1920, ExifInterface.ORIENTATION_ROTATE_90);

        // Camera pauses our activity; pause during CAMERA must not cancel.
        env.scan.pause();
        require(env.outcomes.isEmpty(), "pause during CAMERA must not cancel");
        // Android delivers onActivityResult before onResume.
        require(!env.scan.activityResult(code1 + 5, Activity.RESULT_OK), "wrong activity code must be ignored");
        require(env.scan.activityResult(code1, Activity.RESULT_OK), "page 1 result must be consumed");
        require(env.host.revokedUris.size() == 1, "capture URI permission must be revoked");
        // Worker completes BEFORE resume() (fast worker race).
        env.host.drainAll();
        require(!capture1.exists(), "capture 1 temp file must be removed after read");
        require(env.host.shownDialogs.isEmpty(), "choice dialog must wait for resume()");

        env.scan.resume();
        require(env.host.shownDialogs.size() == 1, "resume must show choice dialog");
        AlertDialog dialog1 = env.host.lastDialog();
        require("1 page scanned".equals(dialog1.message), "unexpected page 1 message: " + dialog1.message);
        require("Add page".equals(dialog1.neutralLabel), "page 1 of 2 must offer Add page");
        require("Use PDF".equals(dialog1.positiveLabel), "page 1 must offer Use PDF");
        require("Cancel scan".equals(dialog1.negativeLabel), "page 1 must offer Cancel scan");

        // Add page 2.
        dialog1.clickNeutral();
        require(dialog1.dismissed, "Add page must dismiss choice dialog");
        require(env.host.launches == 2, "Add page must launch camera again");
        int code2 = env.host.lastActivityCode;
        require(code2 == code1 + 1, "second capture must use a fresh request code");
        File capture2 = env.host.lastCaptureFile();
        writeFakeJpeg(capture2, "image/jpeg", 600, 1000, ExifInterface.ORIENTATION_NORMAL);

        env.scan.pause();
        require(env.scan.activityResult(code2, Activity.RESULT_OK), "page 2 result must be consumed");
        env.scan.resume();
        env.host.drainAll();
        require(!capture2.exists(), "capture 2 temp file must be removed");

        AlertDialog dialog2 = env.host.lastDialog();
        require("2 pages scanned".equals(dialog2.message), "unexpected page 2 message: " + dialog2.message);
        require(dialog2.neutralLabel == null, "at maxPages (2), Add page must be omitted");

        // Choose Use PDF -> streams PDF in chunks through bridge.
        env.bridge.chunkSize = 19; // Force multi-chunk streaming.
        dialog2.clickPositive();
        require(dialog2.dismissed, "Use PDF must dismiss choice dialog");
        AlertDialog writingDialog = env.host.lastDialog();
        require("Creating PDF".equals(writingDialog.title), "writing dialog expected");

        env.host.drainAll();
        env.expectStatus("completed");
        require(writingDialog.dismissed, "writing dialog must dismiss on completion");
        require("scan-2pages".equals(env.bridge.begunId), "wrong import id");
        require("scan.pdf".equals(env.bridge.begunName) && "application/pdf".equals(env.bridge.begunType), "wrong PDF metadata");
        require(env.bridge.writeCalls > 2, "expected multiple chunked writes, got " + env.bridge.writeCalls);
        require(env.bridge.finished, "finishImport must be called on success");
        require(!env.bridge.released.contains("scan-2pages"), "completed scan must not release bridge before Go consumes it");

        String pdf = new String(env.bridge.written.toByteArray(), java.nio.charset.StandardCharsets.UTF_8);
        require(pdf.startsWith("%PDF-1.4\n"), "output must start with PDF header: " + pdf);
        require(pdf.contains("PAGE 1 594x792"), "page 1 rotated 960x1280 should scale to 594x792: " + pdf);
        require(pdf.contains("PAGE 2 475x792"), "page 2 600x1000 should scale to 475x792: " + pdf);
        require(pdf.endsWith("%%EOF\n"), "output must end with EOF: " + pdf);

        // All allocated bitmaps must be recycled.
        for (Bitmap bitmap : Bitmap.ALL) {
            require(bitmap.recycled, "leaked unrecycled bitmap: " + bitmap.width + "x" + bitmap.height);
        }
        // Late callback after completion must be ignored.
        require(!env.scan.activityResult(code2, Activity.RESULT_OK), "late activityResult must be ignored");
        require(env.outcomes.isEmpty(), "must not settle twice");
        env.cleanup();
    }

    private void cameraOutcomesAndReadValidation() throws Exception {
        // Camera RESULT_CANCELED settles cancelled and deletes temp capture file.
        Env env = new Env();
        env.scan.resume();
        env.start("cam-cancel", 2, 4096, true, env.owner);
        File f1 = env.host.lastCaptureFile();
        writeFakeJpeg(f1, "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
        require(env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_CANCELED), "cancel result consumed");
        env.expectStatus("cancelled");
        require(!f1.exists(), "cancelled capture file must be deleted");
        require(env.bridge.released.contains("cam-cancel"), "bridge must be released");

        // Camera non-OK, non-CANCELED settles failed.
        env.start("cam-fail", 2, 4096, true, env.owner);
        File f2 = env.host.lastCaptureFile();
        writeFakeJpeg(f2, "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
        require(env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_FIRST_USER), "failure result consumed");
        env.expectStatus("failed");
        require(!f2.exists(), "failed capture file must be deleted");

        // ActivityNotFoundException settles unsupported.
        env.host.throwOnStart = new ActivityNotFoundException();
        env.start("cam-missing", 2, 4096, true, env.owner);
        env.expectStatus("unsupported");
        env.host.throwOnStart = null;

        // Invalid camera payloads (non-JPEG, >100M pixels, corrupted, >16MiB) settle failed and delete capture.
        String[] badPayloads = {
            "FAKEJPEG:image/png:400x300:exif=1",
            "FAKEJPEG:image/jpeg:0x300:exif=1",
            "FAKEJPEG:image/jpeg:20000x20000:exif=1",
            "NOT_A_JPEG",
        };
        for (int i = 0; i < badPayloads.length; i++) {
            String id = "bad-img-" + i;
            env.start(id, 2, 4096, true, env.owner);
            File capture = env.host.lastCaptureFile();
            java.nio.file.Files.writeString(capture.toPath(), badPayloads[i]);
            env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_OK);
            env.host.drainAll();
            env.expectStatus("failed");
            require(!capture.exists(), "bad capture must be removed: " + id);
            require(env.bridge.released.contains(id), "bad capture must release bridge: " + id);
        }
        env.cleanup();
    }

    private void pdfStreamingLimitsAndSwallowedErrors() throws Exception {
        // 1. PDF exceeding maxBytes fails, never calls finishImport, releases bridge, recycles bitmaps.
        Env env = new Env();
        env.scan.resume();
        env.start("pdf-too-big", 2, 10, true, env.owner); // 10 bytes < generated PDF
        writeFakeJpeg(env.host.lastCaptureFile(), "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
        env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_OK);
        env.host.drainAll();
        env.host.lastDialog().clickPositive();
        env.host.drainAll();
        env.expectStatus("failed");
        require(!env.bridge.finished, "oversized PDF must not call finishImport");
        require(env.bridge.released.contains("pdf-too-big"), "oversized PDF must release bridge");

        // 2. Android PdfDocument swallowing an OutputStream IOException on a later chunk
        // (after non-empty header bytes were written) is still caught via output.failure.
        PdfDocument.swallowWriteExceptions = true;
        try {
            env.bridge.reset();
            env.bridge.failOnWriteCall = 2;
            env.start("pdf-swallow", 2, 4096, true, env.owner);
            writeFakeJpeg(env.host.lastCaptureFile(), "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
            env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_OK);
            env.host.drainAll();
            env.host.lastDialog().clickPositive();
            env.host.drainAll();
            require(env.bridge.written.size() > 0, "first chunk should write before injected failure");
            env.expectStatus("failed");
            require(!env.bridge.finished, "swallowed write error must not call finishImport");
            require(env.bridge.released.contains("pdf-swallow"), "swallowed write error must release bridge");
        } finally {
            PdfDocument.swallowWriteExceptions = false;
            env.bridge.failOnWriteCall = 0;
        }

        // 3. Empty PDF write (0 bytes) is rejected.
        PdfDocument.writeEmpty = true;
        try {
            env.bridge.reset();
            env.start("pdf-empty", 2, 4096, true, env.owner);
            writeFakeJpeg(env.host.lastCaptureFile(), "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
            env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_OK);
            env.host.drainAll();
            env.host.lastDialog().clickPositive();
            env.host.drainAll();
            env.expectStatus("failed");
            require(!env.bridge.finished, "empty PDF must not call finishImport");
        } finally {
            PdfDocument.writeEmpty = false;
        }

        for (Bitmap bitmap : Bitmap.ALL) {
            require(bitmap.recycled, "leaked bitmap after PDF failures");
        }
        env.cleanup();
    }

    private void pauseCancelOwnerLossAndDispose() throws Exception {
        // 1. Pause during CHOOSING cancels, dismisses dialog, recycles bitmaps, releases bridge.
        Env env = new Env();
        env.scan.resume();
        env.start("pause-choose", 2, 4096, true, env.owner);
        writeFakeJpeg(env.host.lastCaptureFile(), "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
        env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_OK);
        env.host.drainAll();
        AlertDialog choice = env.host.lastDialog();
        env.scan.pause();
        env.expectStatus("cancelled");
        require(choice.dismissed, "pause must dismiss choices dialog");
        require(env.bridge.released.contains("pause-choose"), "pause must release bridge");

        // 2. Cancel during WRITING (while worker is queued/running) stops import and settles cancelled once.
        env.scan.resume();
        env.bridge.reset();
        env.start("cancel-write", 2, 4096, true, env.owner);
        writeFakeJpeg(env.host.lastCaptureFile(), "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
        env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_OK);
        env.host.drainAll();
        env.host.lastDialog().clickPositive();
        // Cancel before worker runs.
        env.host.lastDialog().clickNegative();
        env.expectStatus("cancelled");
        env.host.drainAll();
        require(!env.bridge.finished, "cancelled write must not call finishImport");
        require(env.bridge.released.contains("cancel-write"), "cancelled write must release bridge");
        require(env.outcomes.isEmpty(), "cancelled write must not settle a second time when worker finishes");

        // 2b. Late pageRead finishing on main after scan cancelled during/after decode
        // must recycle the decoded bitmap, show no choices dialog, and not settle again.
        env.scan.resume();
        env.bridge.reset();
        env.start("late-page-read", 2, 4096, true, env.owner);
        writeFakeJpeg(env.host.lastCaptureFile(), "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
        env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_OK);
        require(env.host.workers.step(), "worker should decode captured page");
        require(!Bitmap.ALL.isEmpty() && !Bitmap.ALL.get(Bitmap.ALL.size() - 1).recycled,
            "decoded page should be live before late pageRead runs");
        int dialogsBeforeLateRead = env.host.shownDialogs.size();
        require(env.scan.cancel(), "cancel during READING should succeed");
        env.expectStatus("cancelled");
        require(env.host.main.step(), "main should deliver queued pageRead for dead task");
        require(env.host.shownDialogs.size() == dialogsBeforeLateRead,
            "late pageRead after cancel must not show a choices dialog");
        require(env.outcomes.isEmpty(), "late pageRead after cancel must not settle again");
        for (Bitmap bitmap : Bitmap.ALL) {
            require(bitmap.recycled, "late pageRead after cancel must recycle its decoded bitmap");
        }

        // 3. ownerLost: different owner is ignored; matching owner cancels even during CAMERA and finishes camera activity.
        env.bridge.reset();
        Object otherOwner = new Object();
        env.start("owner-loss", 2, 4096, true, env.owner);
        int camCode = env.host.lastActivityCode;
        File capture = env.host.lastCaptureFile();
        writeFakeJpeg(capture, "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
        env.scan.ownerLost(otherOwner);
        require(env.outcomes.isEmpty(), "unrelated ownerLost must not cancel");
        env.scan.ownerLost(env.owner);
        env.expectStatus("cancelled");
        require(env.host.finishedActivityCodes.contains(camCode), "ownerLost during CAMERA must call finishActivity");
        require(!capture.exists(), "ownerLost must delete capture file");
        require(env.bridge.released.contains("owner-loss"), "ownerLost must release bridge");

        // 4. dispose() releases resources silently without invoking settlement.
        env.bridge.reset();
        env.start("dispose-scan", 2, 4096, true, env.owner);
        writeFakeJpeg(env.host.lastCaptureFile(), "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
        env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_OK);
        env.host.drainAll();
        AlertDialog dialog = env.host.lastDialog();
        env.scan.dispose();
        require(dialog.dismissed, "dispose must dismiss dialog");
        require(env.bridge.released.contains("dispose-scan"), "dispose must release bridge");
        require(env.outcomes.isEmpty(), "dispose must not invoke settlement callback");

        // 5. back/cancel returns false when idle.
        require(!env.scan.cancel(), "cancel on idle must return false");

        for (Bitmap bitmap : Bitmap.ALL) {
            require(bitmap.recycled, "leaked bitmap after lifecycle tests");
        }
        env.cleanup();
    }

    private void executorRejectionCleansUp() throws Exception {
        Env env = new Env();
        env.scan.resume();
        env.start("reject-read", 2, 4096, true, env.owner);
        File capture = env.host.lastCaptureFile();
        writeFakeJpeg(capture, "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
        env.host.workers.reject = true;
        env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_OK);
        env.expectStatus("failed");
        require(!capture.exists(), "rejected read must remove capture file");
        require(env.bridge.released.contains("reject-read"), "rejected read must release bridge");

        env.host.workers.reject = false;
        env.start("reject-write", 2, 4096, true, env.owner);
        writeFakeJpeg(env.host.lastCaptureFile(), "image/jpeg", 400, 300, ExifInterface.ORIENTATION_NORMAL);
        env.scan.activityResult(env.host.lastActivityCode, Activity.RESULT_OK);
        env.host.drainAll();
        env.host.workers.reject = true;
        env.host.lastDialog().clickPositive();
        env.expectStatus("failed");
        require(env.bridge.released.contains("reject-write"), "rejected write must release bridge");
        for (Bitmap bitmap : Bitmap.ALL) {
            require(bitmap.recycled, "rejected write must recycle bitmaps");
        }
        env.cleanup();
    }

    private static void writeFakeJpeg(File file, String mime, int w, int h, int orient) throws IOException {
        java.nio.file.Files.writeString(file.toPath(), "FAKEJPEG:" + mime + ":" + w + "x" + h + ":exif=" + orient);
    }

    private static void require(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    static final class Env {
        final File tempDir;
        final GofastrActivity host;
        final FakeBridge bridge = new FakeBridge();
        final DocumentScan scan;
        final Object owner = new Object();
        final ArrayDeque<String> outcomes = new ArrayDeque<>();

        Env() throws IOException {
            Bitmap.ALL.clear();
            tempDir = java.nio.file.Files.createTempDirectory("docscan-fixture-").toFile();
            host = new GofastrActivity(tempDir);
            scan = new DocumentScan(host, bridge, null);
        }

        void start(String id, long maxPages, long maxBytes, boolean admitted, Object owner) {
            scan.start(id, maxPages, maxBytes, admitted, owner, outcomes::add);
        }

        void expectStatus(String want) {
            if (outcomes.isEmpty()) throw new AssertionError("expected status " + want + ", got none");
            String got = outcomes.removeFirst();
            if (!want.equals(got)) throw new AssertionError("expected status " + want + ", got " + got);
        }

        void cleanup() {
            deleteTree(tempDir);
        }

        private static void deleteTree(File file) {
            if (file == null || !file.exists()) return;
            File[] children = file.listFiles();
            if (children != null) for (File child : children) deleteTree(child);
            file.delete();
        }
    }

    static final class FakeBridge implements StreamFiles.Bridge {
        int chunkSize = 32;
        String begunId, begunDir, begunName, begunType;
        ByteArrayOutputStream written = new ByteArrayOutputStream();
        int writeCalls;
        boolean finished;
        boolean failOnWrite;
        int failOnWriteCall;
        final List<String> cancelled = new ArrayList<>();
        final List<String> released = new ArrayList<>();

        void reset() {
            begunId = begunDir = begunName = begunType = null;
            written = new ByteArrayOutputStream();
            writeCalls = 0;
            finished = false;
        }

        @Override public int chunkSize() { return chunkSize; }
        @Override public void beginImport(String id, String dir, String name, String type) {
            begunId = id; begunDir = dir; begunName = name; begunType = type;
        }
        @Override public void writeImport(String id, byte[] bytes, int count) throws Exception {
            writeCalls++;
            if (failOnWrite || (failOnWriteCall > 0 && writeCalls >= failOnWriteCall)) {
                throw new IOException("injected bridge failure");
            }
            written.write(bytes, 0, count);
        }
        @Override public void finishImport(String id) { finished = true; }
        @Override public int readExport(String id, byte[] bytes) { return 0; }
        @Override public void cancel(String id) { cancelled.add(id); }
        @Override public void release(String id) { released.add(id); }
    }
}

class Manifest {
    static class permission {
        static final String CAMERA = "android.permission.CAMERA";
    }
}

class Activity {
    static final int RESULT_OK = -1;
    static final int RESULT_CANCELED = 0;
    static final int RESULT_FIRST_USER = 1;
}

class ActivityNotFoundException extends RuntimeException {}

interface DialogInterface {
    interface OnClickListener { void onClick(AlertDialog dialog, int which); }
    interface OnCancelListener { void onCancel(AlertDialog dialog); }
}

class AlertDialog {
    String title, message, positiveLabel, negativeLabel, neutralLabel;
    DialogInterface.OnClickListener positive, negative, neutral;
    DialogInterface.OnCancelListener onCancel;
    boolean dismissed;

    void dismiss() { dismissed = true; }
    void clickPositive() { if (positive != null) positive.onClick(this, -1); }
    void clickNegative() { if (negative != null) negative.onClick(this, -2); }
    void clickNeutral() { if (neutral != null) neutral.onClick(this, -3); }
    void triggerCancel() { if (onCancel != null) onCancel.onCancel(this); }

    static class Builder {
        final GofastrActivity host;
        final AlertDialog dialog = new AlertDialog();
        Builder(GofastrActivity host) { this.host = host; }
        Builder setTitle(String title) { dialog.title = title; return this; }
        Builder setMessage(String message) { dialog.message = message; return this; }
        Builder setPositiveButton(String label, DialogInterface.OnClickListener l) { dialog.positiveLabel = label; dialog.positive = l; return this; }
        Builder setNegativeButton(String label, DialogInterface.OnClickListener l) { dialog.negativeLabel = label; dialog.negative = l; return this; }
        Builder setNeutralButton(String label, DialogInterface.OnClickListener l) { dialog.neutralLabel = label; dialog.neutral = l; return this; }
        Builder setOnCancelListener(DialogInterface.OnCancelListener l) { dialog.onCancel = l; return this; }
        AlertDialog show() { host.shownDialogs.add(dialog); return dialog; }
    }
}

class ClipData {
    static ClipData newRawUri(String label, Uri uri) { return new ClipData(); }
}

class Uri {
    final File file;
    Uri(File file) { this.file = file; }
}

class Intent {
    static final int FLAG_GRANT_READ_URI_PERMISSION = 1;
    static final int FLAG_GRANT_WRITE_URI_PERMISSION = 2;
    final String action;
    Uri output;
    int flags;
    Intent(String action) { this.action = action; }
    Intent putExtra(String key, Uri value) { if (MediaStore.EXTRA_OUTPUT.equals(key)) this.output = value; return this; }
    Intent addFlags(int flags) { this.flags |= flags; return this; }
    void setClipData(ClipData data) {}
    Object resolveActivity(PackageManager pm) {
        if (pm.securityException) throw new SecurityException("blocked");
        return pm.hasCamera ? new Object() : null;
    }
}

class PackageManager {
    static final int PERMISSION_GRANTED = 0;
    boolean hasCamera = true;
    boolean securityException;
}

class MediaStore {
    static final String ACTION_IMAGE_CAPTURE = "android.media.action.IMAGE_CAPTURE";
    static final String EXTRA_OUTPUT = "output";
}

class Bundle {
    private final Map<String, Integer> ints = new HashMap<>();
    int getInt(String key, int fallback) { return ints.getOrDefault(key, fallback); }
    void putInt(String key, int value) { ints.put(key, value); }
}

class Color {
    static final int WHITE = 0xffffffff;
}

class Paint {
    static final int FILTER_BITMAP_FLAG = 2;
    Paint(int flags) {}
}

class Rect {
    final int left, top, right, bottom;
    Rect(int l, int t, int r, int b) { left = l; top = t; right = r; bottom = b; }
}

class Matrix {
    float rotate;
    float scaleX = 1, scaleY = 1;
    void setRotate(float degrees) { rotate = degrees; }
    void setScale(float sx, float sy) { scaleX = sx; scaleY = sy; }
    void postScale(float sx, float sy) { scaleX *= sx; scaleY *= sy; }
}

class Bitmap {
    static final List<Bitmap> ALL = new ArrayList<>();
    enum Config { RGB_565 }
    final int width, height;
    boolean recycled;

    Bitmap(int width, int height) {
        this.width = width;
        this.height = height;
        ALL.add(this);
    }

    int getWidth() { return width; }
    int getHeight() { return height; }
    void recycle() { recycled = true; }

    static Bitmap createBitmap(Bitmap src, int x, int y, int w, int h, Matrix matrix, boolean filter) {
        boolean swap = matrix != null && (((int) matrix.rotate) == 90 || ((int) matrix.rotate) == 270);
        return new Bitmap(swap ? h : w, swap ? w : h);
    }
}

class BitmapFactory {
    static class Options {
        boolean inJustDecodeBounds;
        Bitmap.Config inPreferredConfig;
        int inSampleSize;
        String outMimeType;
        int outWidth, outHeight;
    }

    static Bitmap decodeByteArray(byte[] bytes, int offset, int length, Options opts) {
        String text = new String(bytes, offset, length, java.nio.charset.StandardCharsets.UTF_8);
        if (!text.startsWith("FAKEJPEG:")) return null;
        String[] parts = text.split(":");
        if (parts.length < 4) return null;
        String mime = parts[1];
        String[] dims = parts[2].split("x");
        int w = Integer.parseInt(dims[0]);
        int h = Integer.parseInt(dims[1]);
        if (opts != null) {
            opts.outMimeType = mime;
            opts.outWidth = w;
            opts.outHeight = h;
            if (opts.inJustDecodeBounds) return null;
            int sample = Math.max(1, opts.inSampleSize);
            w = Math.max(1, w / sample);
            h = Math.max(1, h / sample);
        }
        return new Bitmap(w, h);
    }
}

class ExifInterface {
    static final String TAG_ORIENTATION = "Orientation";
    static final int ORIENTATION_NORMAL = 1;
    static final int ORIENTATION_FLIP_HORIZONTAL = 2;
    static final int ORIENTATION_ROTATE_180 = 3;
    static final int ORIENTATION_FLIP_VERTICAL = 4;
    static final int ORIENTATION_TRANSPOSE = 5;
    static final int ORIENTATION_ROTATE_90 = 6;
    static final int ORIENTATION_TRANSVERSE = 7;
    static final int ORIENTATION_ROTATE_270 = 8;

    private final int orientation;

    ExifInterface(InputStream in) throws IOException {
        String text = new String(in.readAllBytes(), java.nio.charset.StandardCharsets.UTF_8);
        int value = ORIENTATION_NORMAL;
        int idx = text.indexOf(":exif=");
        if (idx >= 0) value = Integer.parseInt(text.substring(idx + 6).trim());
        orientation = value;
    }

    int getAttributeInt(String tag, int fallback) {
        return TAG_ORIENTATION.equals(tag) ? orientation : fallback;
    }
}

class PdfDocument {
    static boolean swallowWriteExceptions;
    static boolean writeEmpty;
    final List<PageInfo> pages = new ArrayList<>();
    boolean closed;

    static class PageInfo {
        final int width, height, number;
        PageInfo(int w, int h, int n) { width = w; height = h; number = n; }
        static class Builder {
            final int w, h, n;
            Builder(int w, int h, int n) { this.w = w; this.h = h; this.n = n; }
            PageInfo create() { return new PageInfo(w, h, n); }
        }
    }

    static class Canvas {
        void drawColor(int color) {}
        void drawBitmap(Bitmap bitmap, Rect src, Rect dst, Paint paint) {}
    }

    static class Page {
        final PageInfo info;
        final Canvas canvas = new Canvas();
        Page(PageInfo info) { this.info = info; }
        Canvas getCanvas() { return canvas; }
    }

    Page startPage(PageInfo info) { return new Page(info); }
    void finishPage(Page page) { pages.add(page.info); }

    void writeTo(OutputStream out) throws IOException {
        if (writeEmpty) return;
        try {
            out.write("%PDF-1.4\n".getBytes(java.nio.charset.StandardCharsets.UTF_8));
            for (PageInfo p : pages) {
                String line = "% PAGE " + p.number + " " + p.width + "x" + p.height + "\n";
                out.write(line.getBytes(java.nio.charset.StandardCharsets.UTF_8));
            }
            out.write("%%EOF\n".getBytes(java.nio.charset.StandardCharsets.UTF_8));
        } catch (IOException e) {
            if (!swallowWriteExceptions) throw e;
        }
    }

    void close() { closed = true; }
}

class TransferProvider {
    static File create(GofastrActivity host, String name) throws IOException {
        File dir = new File(host.getCacheDir(), "tx-" + UUID.randomUUID());
        if (!dir.mkdirs()) throw new IOException("mkdir failed");
        File file = new File(dir, name);
        file.createNewFile();
        return file;
    }
    static Uri uri(GofastrActivity host, File file) { return new Uri(file); }
    static void remove(File file) {
        if (file != null) {
            file.delete();
            File parent = file.getParentFile();
            if (parent != null) parent.delete();
        }
    }
}

class StreamFiles {
    public interface Bridge {
        int chunkSize();
        void beginImport(String id, String directory, String name, String mediaType) throws Exception;
        void writeImport(String id, byte[] bytes, int count) throws Exception;
        void finishImport(String id) throws Exception;
        int readExport(String id, byte[] bytes) throws Exception;
        void cancel(String id);
        void release(String id);
    }
}

class Services {
    static boolean needsCameraPermission(GofastrActivity host) { return host.needsPermission; }
}

class ManualExecutor {
    final ArrayDeque<Runnable> queue = new ArrayDeque<>();
    boolean reject;
    void execute(Runnable task) {
        if (reject) throw new java.util.concurrent.RejectedExecutionException("shutdown");
        queue.add(task);
    }
    void post(Runnable task) { queue.add(task); }
    boolean step() {
        Runnable next = queue.pollFirst();
        if (next == null) return false;
        next.run();
        return true;
    }
}

class GofastrActivity {
    final File cacheDir;
    final PackageManager packages = new PackageManager();
    final ManualExecutor workers = new ManualExecutor();
    final ManualExecutor main = new ManualExecutor();
    final List<AlertDialog> shownDialogs = new ArrayList<>();
    final List<Uri> revokedUris = new ArrayList<>();
    final List<Integer> finishedActivityCodes = new ArrayList<>();
    boolean scanEnabled = true;
    boolean cameraEnabled = true;
    boolean needsPermission = false;
    RuntimeException throwOnStart;
    int permissionRequests;
    int lastPermissionCode;
    int launches;
    int lastActivityCode;
    Intent lastIntent;

    GofastrActivity(File cacheDir) { this.cacheDir = cacheDir; }
    boolean documentScanEnabled() { return scanEnabled; }
    boolean canUseCamera() { return cameraEnabled; }
    PackageManager getPackageManager() { return packages; }
    File getCacheDir() { return cacheDir; }

    void requestPermissions(String[] permissions, int code) {
        permissionRequests++;
        lastPermissionCode = code;
    }

    void startActivityForResult(Intent intent, int code) {
        if (throwOnStart != null) throw throwOnStart;
        launches++;
        lastIntent = intent;
        lastActivityCode = code;
    }

    void revokeUriPermission(Uri uri, int flags) { revokedUris.add(uri); }
    void finishActivity(int code) { finishedActivityCodes.add(code); }

    File lastCaptureFile() { return lastIntent.output.file; }
    AlertDialog lastDialog() { return shownDialogs.get(shownDialogs.size() - 1); }

    void drainAll() {
        while (workers.step() || main.step()) {}
    }
}
