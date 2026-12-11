package dev.gofastr.nativeui;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.net.Uri;
import android.os.Bundle;
import android.provider.MediaStore;
import java.io.File;
import java.util.ArrayList;
import java.util.List;
import java.util.function.Consumer;

/** Camera handoffs and page choices for one admitted file task. Owns state on main. */
final class DocumentScan {
    private static final String NEXT_CODE = "gofastr.scan.nextCode";
    // Separate from the fixed service codes and contacts' codes (0x1000 and above).
    private static final int FIRST_CODE = 0x0800, LAST_CODE = 0x0fff;
    private static final int URI_GRANTS = Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION;
    private enum Phase { READY, PERMISSION, CAMERA, READING, CHOOSING, WRITING }

    private final GofastrActivity host;
    private final StreamFiles.Bridge bridge;
    private int nextCode;
    private boolean foreground;
    private Task active;

    DocumentScan(GofastrActivity host, StreamFiles.Bridge bridge, Bundle state) {
        this.host = host;
        this.bridge = bridge;
        int saved = state == null ? FIRST_CODE : state.getInt(NEXT_CODE, FIRST_CODE);
        nextCode = saved < FIRST_CODE ? FIRST_CODE : saved;
    }

    void save(Bundle state) { state.putInt(NEXT_CODE, nextCode); }

    boolean available() {
        if (bridge == null || !host.documentScanEnabled() || !host.canUseCamera()) return false;
        try { return cameraIntent(null).resolveActivity(host.getPackageManager()) != null; }
        catch (SecurityException e) { return false; }
    }

    static Intent cameraIntent(Uri output) {
        Intent intent = new Intent(MediaStore.ACTION_IMAGE_CAPTURE);
        if (output != null) {
            intent.putExtra(MediaStore.EXTRA_OUTPUT, output).addFlags(URI_GRANTS);
            intent.setClipData(ClipData.newRawUri("Photo", output));
        }
        return intent;
    }

    void start(String id, long maxPages, long maxBytes, boolean admittedAction, Object owner, Consumer<String> settlement) {
        if (active != null) { settlement.accept("failed"); return; }
        String taskId = id == null ? "" : id;
        int pages = maxPages >= 1 && maxPages <= 8 ? (int) maxPages : 0;
        int bytes = maxBytes >= 1 && maxBytes <= (16L << 20) ? (int) maxBytes : 0;
        Task task = new Task(taskId, pages, bytes, owner, settlement);
        active = task;
        if (!admittedAction || owner == null || !foreground) { finish(task, "cancelled"); return; }
        if (taskId.isEmpty() || !available()) { finish(task, "unsupported"); return; }
        if (pages == 0 || bytes == 0) {
            finish(task, "failed");
            return;
        }
        try {
            if (Services.needsCameraPermission(host)) {
                task.code = requestCode();
                task.phase = Phase.PERMISSION;
                host.requestPermissions(new String[]{Manifest.permission.CAMERA}, task.code);
            } else capture(task);
        } catch (Exception e) { finish(task, e instanceof SecurityException ? "denied" : "failed"); }
    }

    private int requestCode() {
        if (nextCode > LAST_CODE) throw new IllegalStateException("Scan request codes exhausted");
        return nextCode++;
    }

    private void capture(Task task) {
        dismiss(task);
        if (!available()) { finish(task, "unsupported"); return; }
        try {
            task.code = requestCode();
            task.capture = TransferProvider.create(host, "scan-page.jpg");
            task.phase = Phase.CAMERA;
            host.startActivityForResult(cameraIntent(TransferProvider.uri(host, task.capture)), task.code);
        } catch (ActivityNotFoundException e) { finish(task, "unsupported"); }
        catch (Exception e) { finish(task, e instanceof SecurityException ? "denied" : "failed"); }
    }

    boolean permissionsResult(int code, int[] grants) {
        Task task = active;
        if (task == null || task.phase != Phase.PERMISSION || code != task.code) return false;
        task.code = 0;
        if (grants == null || grants.length == 0) finish(task, "cancelled");
        else if (grants[0] != PackageManager.PERMISSION_GRANTED) finish(task, "denied");
        else {
            task.phase = Phase.READY;
            if (foreground) capture(task);
        }
        return true;
    }

    boolean activityResult(int code, int status) {
        Task task = active;
        if (task == null || task.phase != Phase.CAMERA || code != task.code) return false;
        task.code = 0;
        File capture = takeCapture(task);
        if (status != Activity.RESULT_OK) {
            TransferProvider.remove(capture);
            finish(task, status == Activity.RESULT_CANCELED ? "cancelled" : "failed");
            return true;
        }
        task.phase = Phase.READING;
        try {
            host.workers.execute(() -> {
                Bitmap page = null;
                try { if (!task.cancelled) page = DocumentScanPdf.readPage(capture); }
                catch (Exception ignored) {}
                finally { TransferProvider.remove(capture); }
                Bitmap read = page;
                host.main.post(() -> pageRead(task, read));
            });
        } catch (RuntimeException e) {
            TransferProvider.remove(capture);
            finish(task, "failed");
        }
        return true;
    }

    private File takeCapture(Task task) {
        File capture = task.capture;
        task.capture = null;
        if (capture != null) {
            try { host.revokeUriPermission(TransferProvider.uri(host, capture), URI_GRANTS); }
            catch (SecurityException ignored) {}
        }
        return capture;
    }

    private void pageRead(Task task, Bitmap page) {
        if (active != task) { if (page != null) page.recycle(); return; }
        if (page == null) { finish(task, "failed"); return; }
        task.pages.add(page);
        task.phase = Phase.CHOOSING;
        if (foreground) choices(task);
    }

    private void choices(Task task) {
        if (task.dialog != null) return;
        int count = task.pages.size();
        AlertDialog.Builder builder = new AlertDialog.Builder(host).setTitle("Scan document")
            .setMessage(count == 1 ? "1 page scanned" : count + " pages scanned")
            .setNegativeButton("Cancel scan", (dialog, button) -> { if (task.dialog == dialog) cancel(); })
            .setPositiveButton("Use PDF", (dialog, button) -> { if (task.dialog == dialog) write(task); })
            .setOnCancelListener(dialog -> { if (task.dialog == dialog) cancel(); });
        if (count < task.maxPages) builder.setNeutralButton("Add page", (dialog, button) -> {
            if (task.dialog == dialog) capture(task);
        });
        task.dialog = builder.show();
    }

    private void write(Task task) {
        dismiss(task);
        if (task.pages.isEmpty()) { finish(task, "failed"); return; }
        task.phase = Phase.WRITING;
        List<Bitmap> pages = new ArrayList<>(task.pages);
        task.pages.clear();
        task.dialog = new AlertDialog.Builder(host).setTitle("Creating PDF")
            .setNegativeButton("Cancel scan", (dialog, button) -> { if (task.dialog == dialog) cancel(); })
            .setOnCancelListener(dialog -> { if (task.dialog == dialog) cancel(); }).show();
        try {
            host.workers.execute(() -> {
                String status = "failed";
                try {
                    DocumentScanPdf.write(pages, bridge, task.id, host.getCacheDir().getAbsolutePath(), task.maxBytes, () -> task.cancelled);
                    status = "completed";
                } catch (Exception ignored) {
                } finally { pages.forEach(Bitmap::recycle); }
                String outcome = status;
                host.main.post(() -> finish(task, outcome));
            });
        } catch (RuntimeException e) {
            pages.forEach(Bitmap::recycle);
            finish(task, "failed");
        }
    }

    void resume() {
        foreground = true;
        Task task = active;
        if (task != null && task.phase == Phase.READY) capture(task);
        if (task != null && task.phase == Phase.CHOOSING) choices(task);
    }

    void pause() {
        foreground = false;
        if (active != null && active.phase != Phase.CAMERA && active.phase != Phase.PERMISSION) cancel();
    }

    void ownerLost(Object owner) {
        if (active != null && active.owner == owner) cancel();
    }

    boolean cancel() {
        if (active == null) return false;
        finish(active, "cancelled");
        return true;
    }

    void dispose() { if (active != null) clear(active, false); }

    private void finish(Task task, String status) {
        if (active != task) return;
        clear(task, "completed".equals(status));
        task.settlement.accept(status);
    }

    private void clear(Task task, boolean completed) {
        active = null;
        task.cancelled = !completed;
        dismiss(task);
        TransferProvider.remove(takeCapture(task));
        if (task.phase == Phase.CAMERA && task.code != 0) {
            try { host.finishActivity(task.code); } catch (SecurityException ignored) {}
        }
        task.pages.forEach(Bitmap::recycle);
        task.pages.clear();
        if (!completed && bridge != null && !task.id.isEmpty()) bridge.release(task.id);
    }

    private static void dismiss(Task task) {
        AlertDialog dialog = task.dialog;
        task.dialog = null;
        if (dialog != null) dialog.dismiss();
    }

    private static final class Task {
        final String id;
        final int maxPages, maxBytes;
        final Object owner;
        final Consumer<String> settlement;
        final List<Bitmap> pages = new ArrayList<>();
        Phase phase = Phase.READY;
        int code;
        File capture;
        AlertDialog dialog;
        volatile boolean cancelled;

        Task(String id, int maxPages, int maxBytes, Object owner, Consumer<String> settlement) {
            this.id = id;
            this.maxPages = maxPages;
            this.maxBytes = maxBytes;
            this.owner = owner;
            this.settlement = settlement;
        }
    }
}
