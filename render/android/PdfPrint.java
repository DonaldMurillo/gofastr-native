package dev.gofastr.nativeui;

import android.content.Context;
import android.graphics.pdf.PdfRenderer;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.print.PageRange;
import android.print.PrintAttributes;
import android.print.PrintDocumentAdapter;
import android.print.PrintDocumentInfo;
import android.print.PrintJob;
import android.print.PrintManager;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.Executor;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Future;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import org.json.JSONObject;

/** System PDF printing backed by Android's PrintManager and PrintDocumentAdapter. */
final class PdfPrint {
    static final int MAX_PDF_BYTES = 1 << 20;
    static final int MAX_PAGES = 64;
    static final long PRINT_TIMEOUT_MS = 10_000L;
    static final int MAX_JOB_TITLE_BYTES = 128;

    private enum Phase { STAGING, PRESENTING }

    enum WriteResult { COMPLETED, CANCELLED, FAILED }

    interface PrintHandle {
        void cancel();
        boolean isCancelled();
        boolean isFailed();
        boolean isSubmitted();
    }

    interface PrintCallbacks {
        boolean onLayout(boolean cancelled);
        WriteResult onWrite(OutputStream destination, BooleanSupplier cancelled);
        void onWriteError();
        void onFinish();
    }

    interface PrintHost {
        boolean isAvailable();
        PrintHandle print(String jobTitle, String documentName, int pageCount, PrintCallbacks callbacks);
    }

    interface PdfInspector {
        int pageCount(File stagedFile) throws IOException;
    }

    static final class ValidatedPdf {
        final String fileName;
        final String jobTitle;
        final byte[] bytes;

        ValidatedPdf(String fileName, String jobTitle, byte[] bytes) {
            this.fileName = fileName;
            this.jobTitle = jobTitle;
            this.bytes = bytes;
        }
    }

    private final PrintHost printHost;
    private final File cacheDir;
    private final Handler main;
    private final Executor executor;
    private final PdfInspector inspector;
    private final long timeoutMs;
    private boolean foreground;
    private boolean disposed;
    private Task active;

    PdfPrint(GofastrActivity host) {
        this(new AndroidPrintHost(host), host.getCacheDir(), host.main, host.workers,
                PdfPrint::inspectWithPdfRenderer, PRINT_TIMEOUT_MS);
    }

    PdfPrint(PrintHost printHost, File cacheDir, Handler main, Executor executor) {
        this(printHost, cacheDir, main, executor, PdfPrint::inspectWithPdfRenderer, PRINT_TIMEOUT_MS);
    }

    PdfPrint(PrintHost printHost, File cacheDir, Handler main, Executor executor, PdfInspector inspector, long timeoutMs) {
        this.printHost = printHost;
        this.cacheDir = cacheDir;
        this.main = main;
        this.executor = executor;
        this.inspector = inspector;
        this.timeoutMs = Math.max(1L, timeoutMs);
    }

    static boolean available(Context context) {
        if (context == null) return false;
        try {
            return context.getSystemService(Context.PRINT_SERVICE) != null;
        } catch (RuntimeException e) {
            return false;
        }
    }

    static void cleanTempFiles(File cacheDir) {
        if (cacheDir == null) return;
        File[] files = cacheDir.listFiles((dir, name) -> name.startsWith("print-") && name.endsWith(".pdf"));
        if (files == null) return;
        for (File file : files) {
            file.delete();
        }
    }

    boolean available() { return printHost.isAvailable(); }

    void resume() { foreground = true; }

    void pause() {
        foreground = false;
        // PrintManager launches the system Print Spooler activity, which pauses the host
        // activity while PRESENTING. Cancel only pre-sheet staging here; owner loss,
        // protected-screen lock, Back, and dispose cancel an active print job immediately.
        if (active != null && active.phase == Phase.STAGING) {
            cancel();
        }
    }

    void ownerLost(Object owner) {
        if (active != null && active.owner == owner) {
            cancel();
        }
    }

    boolean cancel() {
        Task task = active;
        if (task == null) return false;
        settle(task, "cancelled", "Printing cancelled.", true);
        return true;
    }

    void dispose() {
        disposed = true;
        foreground = false;
        Task task = active;
        if (task != null) {
            active = null;
            task.cancelled = true;
            cancelStaging(task);
            cancelHandle(task.handle);
            deleteTempFile(task);
        }
    }

    void start(JSONObject request, boolean admittedAction, Object owner, Consumer<JSONObject> settlement) {
        if (disposed) return;
        if (active != null) {
            settlement.accept(Services.outcome("failed", "Another print job is already in progress."));
            return;
        }
        if (!admittedAction || !foreground || owner == null) {
            settlement.accept(Services.outcome("cancelled", "Printing cancelled."));
            return;
        }
        ValidatedPdf validated = validateRequest(request);
        if (validated == null) {
            settlement.accept(Services.outcome("failed", "The PDF document cannot be printed."));
            return;
        }
        if (!printHost.isAvailable()) {
            settlement.accept(Services.outcome("unsupported", "PDF printing is unavailable on this device."));
            return;
        }

        Task task = new Task(owner, settlement);
        active = task;

        Runnable timeout = () -> {
            if (disposed || active != task || task.phase != Phase.STAGING) return;
            settle(task, "failed", "Timed out preparing the PDF for printing.", false);
        };
        task.timeoutTask = timeout;
        main.postDelayed(timeout, timeoutMs);

        Runnable stageWork = () -> stageAndInspect(task, validated);
        try {
            if (executor instanceof ExecutorService) {
                task.stageFuture = ((ExecutorService) executor).submit(stageWork);
            } else {
                executor.execute(stageWork);
            }
        } catch (RuntimeException e) {
            settle(task, "failed", "Could not prepare the PDF for printing.", false);
        }
    }

    private void stageAndInspect(Task task, ValidatedPdf validated) {
        if (disposed || task.cancelled || active != task) return;
        File staged;
        try {
            staged = stageTempFile(validated.bytes);
        } catch (IOException e) {
            postOnMain(() -> {
                if (!disposed && active == task) {
                    settle(task, "failed", "Could not prepare the PDF for printing.", false);
                }
            });
            return;
        }
        synchronized (task.fileLock) {
            if (disposed || task.cancelled || active != task) {
                staged.delete();
                return;
            }
            task.stagedFile = staged;
        }

        int pages;
        String error = null;
        try {
            pages = inspector.pageCount(staged);
            if (pages < 1) {
                error = "This PDF has no pages to print.";
            } else if (pages > MAX_PAGES) {
                error = "This PDF exceeds the 64-page print limit.";
            }
        } catch (SecurityException e) {
            pages = 0;
            error = "Encrypted PDFs cannot be printed.";
        } catch (IOException | RuntimeException e) {
            pages = 0;
            error = "The PDF document cannot be printed.";
        }

        if (disposed || task.cancelled || active != task) {
            deleteTempFile(task);
            return;
        }
        if (error != null) {
            deleteTempFile(task);
            final String failure = error;
            postOnMain(() -> {
                if (!disposed && active == task) {
                    settle(task, "failed", failure, false);
                }
            });
            return;
        }

        final int verifiedPages = pages;
        postOnMain(() -> presentPrepared(task, validated.jobTitle, validated.fileName, verifiedPages));
    }

    private void presentPrepared(Task task, String jobTitle, String fileName, int pageCount) {
        cancelTimeout(task);
        if (disposed || active != task || task.cancelled) {
            deleteTempFile(task);
            return;
        }
        if (!foreground) {
            settle(task, "cancelled", "Printing cancelled.", false);
            return;
        }
        if (!printHost.isAvailable()) {
            settle(task, "unsupported", "PDF printing is unavailable on this device.", false);
            return;
        }

        PrintCallbacks callbacks = new PrintCallbacks() {
            @Override public boolean onLayout(boolean cancelled) {
                if (disposed || task.cancelled || active != task || cancelled) {
                    task.layoutCancelled = true;
                    return false;
                }
                return true;
            }

            @Override public WriteResult onWrite(OutputStream destination, BooleanSupplier cancelled) {
                if (disposed || task.cancelled || active != task || cancelled.getAsBoolean()) {
                    task.writeCancelled = true;
                    return WriteResult.CANCELLED;
                }
                File source = task.stagedFile;
                if (source == null || !source.isFile()) {
                    task.writeFailed = true;
                    return WriteResult.FAILED;
                }
                try (FileInputStream input = new FileInputStream(source)) {
                    byte[] buffer = new byte[16384];
                    int count;
                    while ((count = input.read(buffer)) != -1) {
                        if (disposed || task.cancelled || active != task || cancelled.getAsBoolean()) {
                            task.writeCancelled = true;
                            return WriteResult.CANCELLED;
                        }
                        destination.write(buffer, 0, count);
                    }
                    destination.flush();
                    task.writeSucceeded = true;
                    return WriteResult.COMPLETED;
                } catch (IOException | RuntimeException e) {
                    if (task.cancelled || cancelled.getAsBoolean()) {
                        task.writeCancelled = true;
                        return WriteResult.CANCELLED;
                    }
                    task.writeFailed = true;
                    return WriteResult.FAILED;
                } finally {
                    if (disposed || task.cancelled || active != task) {
                        deleteTempFile(task);
                    }
                }
            }

            @Override public void onWriteError() {
                if (active == task) task.writeFailed = true;
            }

            @Override public void onFinish() {
                postOnMain(() -> finishFromAdapter(task));
            }
        };

        try {
            PrintHandle handle = printHost.print(jobTitle, fileName, pageCount, callbacks);
            if (active != task) {
                if (handle != null && task.cancelled) cancelHandle(handle);
                return;
            }
            if (handle == null) {
                boolean available = printHost.isAvailable();
                settle(task, available ? "failed" : "unsupported",
                        available ? "Could not open the print dialog." : "PDF printing is unavailable on this device.", false);
                return;
            }
            task.handle = handle;
            task.phase = Phase.PRESENTING;
        } catch (SecurityException e) {
            settle(task, "denied", "Printing was denied.", false);
        } catch (RuntimeException e) {
            settle(task, "failed", "Could not open the print dialog.", false);
        }
    }

    private void finishFromAdapter(Task task) {
        if (disposed || active != task) return;
        PrintHandle handle = task.handle;
        if (task.writeFailed) {
            settle(task, "failed", "Could not write the PDF to the print service.", false);
            return;
        }
        if (task.cancelled || task.layoutCancelled || task.writeCancelled || (handle != null && handle.isCancelled())) {
            settle(task, "cancelled", "Printing cancelled.", false);
            return;
        }
        if (handle != null && handle.isFailed()) {
            settle(task, "failed", "The print job failed.", false);
            return;
        }
        if ((handle != null && handle.isSubmitted()) || (handle == null && task.writeSucceeded)) {
            settle(task, "completed", "Print job submitted.", false);
            return;
        }
        settle(task, "cancelled", "Printing cancelled.", false);
    }

    private void settle(Task task, String status, String message, boolean cancelHandle) {
        if (active != task) return;
        active = null;
        if (!"completed".equals(status)) task.cancelled = true;
        cancelStaging(task);
        if (cancelHandle) cancelHandle(task.handle);
        deleteTempFile(task);
        if (!disposed) {
            task.settlement.accept(Services.outcome(status, message));
        }
    }

    private void postOnMain(Runnable runnable) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            runnable.run();
        } else {
            main.post(runnable);
        }
    }

    private void cancelTimeout(Task task) {
        Runnable timeout = task.timeoutTask;
        if (timeout != null) {
            task.timeoutTask = null;
            main.removeCallbacks(timeout);
        }
    }

    private void cancelStaging(Task task) {
        cancelTimeout(task);
        Future<?> future = task.stageFuture;
        if (future != null) {
            task.stageFuture = null;
            future.cancel(true);
        }
    }

    private File stageTempFile(byte[] bytes) throws IOException {
        if (cacheDir == null) throw new IOException("No cache directory");
        File staged = File.createTempFile("print-", ".pdf", cacheDir);
        boolean ok = false;
        try (FileOutputStream output = new FileOutputStream(staged)) {
            output.write(bytes);
            output.flush();
            ok = true;
            return staged;
        } finally {
            if (!ok) staged.delete();
        }
    }

    private static int inspectWithPdfRenderer(File stagedFile) throws IOException {
        ParcelFileDescriptor pfd = null;
        PdfRenderer renderer = null;
        try {
            pfd = ParcelFileDescriptor.open(stagedFile, ParcelFileDescriptor.MODE_READ_ONLY);
            renderer = new PdfRenderer(pfd);
            return renderer.getPageCount();
        } finally {
            if (renderer != null) {
                try { renderer.close(); } catch (RuntimeException ignored) {}
            }
            if (pfd != null) {
                try { pfd.close(); } catch (IOException | RuntimeException ignored) {}
            }
        }
    }

    private static void deleteTempFile(Task task) {
        synchronized (task.fileLock) {
            File file = task.stagedFile;
            if (file != null) {
                if (file.delete() || !file.exists()) {
                    task.stagedFile = null;
                }
            }
        }
    }

    private static void cancelHandle(PrintHandle handle) {
        if (handle != null) {
            try { handle.cancel(); } catch (RuntimeException ignored) {}
        }
    }

    static ValidatedPdf validateRequest(JSONObject request) {
        if (request == null) return null;
        JSONObject pdf = request.optJSONObject("pdf");
        if (pdf == null) return null;
        String name = pdf.optString("name");
        String mediaType = pdf.optString("mediaType");
        if (!PdfPreview.validLeafName(name) || !"application/pdf".equals(mediaType)) return null;
        byte[] bytes = PdfPreview.decodeBoundedBase64(pdf.optString("data"), MAX_PDF_BYTES);
        if (bytes == null || !PdfPreview.hasPdfHeader(bytes) || PdfPreview.containsEncryptDictionary(bytes)) return null;
        return new ValidatedPdf(name, sanitizeJobTitle(name), bytes);
    }

    static String sanitizeJobTitle(String raw) {
        if (raw == null) return "Document";
        StringBuilder cleaned = new StringBuilder(raw.length());
        for (int i = 0; i < raw.length(); i++) {
            char c = raw.charAt(i);
            if (!Character.isISOControl(c)) cleaned.append(c);
        }
        String trimmed = cleaned.toString().trim();
        if (trimmed.isEmpty()) return "Document";
        StringBuilder bounded = new StringBuilder(trimmed.length());
        int bytes = 0;
        for (int i = 0; i < trimmed.length(); ) {
            int codePoint = trimmed.codePointAt(i);
            int charCount = Character.charCount(codePoint);
            int utf8Len = codePoint <= 0x7f ? 1 : codePoint <= 0x7ff ? 2 : codePoint <= 0xffff ? 3 : 4;
            if (bytes + utf8Len > MAX_JOB_TITLE_BYTES) break;
            bounded.append(trimmed, i, i + charCount);
            bytes += utf8Len;
            i += charCount;
        }
        String title = bounded.toString().trim();
        return title.isEmpty() ? "Document" : title;
    }

    private static final class Task {
        final Object owner;
        final Consumer<JSONObject> settlement;
        final Object fileLock = new Object();
        volatile File stagedFile;
        volatile boolean cancelled;
        volatile boolean layoutCancelled;
        volatile boolean writeCancelled;
        volatile boolean writeFailed;
        volatile boolean writeSucceeded;
        Runnable timeoutTask;
        Future<?> stageFuture;
        PrintHandle handle;
        Phase phase = Phase.STAGING;

        Task(Object owner, Consumer<JSONObject> settlement) {
            this.owner = owner;
            this.settlement = settlement;
        }
    }

    private static final class AndroidPrintHost implements PrintHost {
        private final Context context;

        AndroidPrintHost(Context context) { this.context = context; }

        @Override public boolean isAvailable() { return available(context); }

        @Override public PrintHandle print(String jobTitle, String documentName, int pageCount, PrintCallbacks callbacks) {
            PrintManager manager = (PrintManager) context.getSystemService(Context.PRINT_SERVICE);
            if (manager == null) return null;
            PrintDocumentAdapter adapter = new PrintDocumentAdapter() {
                @Override public void onLayout(PrintAttributes oldAttributes, PrintAttributes newAttributes,
                        CancellationSignal cancellationSignal, LayoutResultCallback callback, Bundle extras) {
                    boolean isCancelled = cancellationSignal != null && cancellationSignal.isCanceled();
                    if (!callbacks.onLayout(isCancelled)) {
                        callback.onLayoutCancelled();
                        return;
                    }
                    int count = pageCount > 0 ? pageCount : PrintDocumentInfo.PAGE_COUNT_UNKNOWN;
                    PrintDocumentInfo info = new PrintDocumentInfo.Builder(documentName)
                            .setContentType(PrintDocumentInfo.CONTENT_TYPE_DOCUMENT)
                            .setPageCount(count)
                            .build();
                    callback.onLayoutFinished(info, true);
                }

                @Override public void onWrite(PageRange[] pages, ParcelFileDescriptor destination,
                        CancellationSignal cancellationSignal, WriteResultCallback callback) {
                    if (destination == null) {
                        callbacks.onWriteError();
                        callback.onWriteFailed("No print destination.");
                        return;
                    }
                    try (FileOutputStream output = new FileOutputStream(destination.getFileDescriptor())) {
                        WriteResult result = callbacks.onWrite(output, () -> cancellationSignal != null && cancellationSignal.isCanceled());
                        if (result == WriteResult.COMPLETED) {
                            callback.onWriteFinished(new PageRange[]{PageRange.ALL_PAGES});
                        } else if (result == WriteResult.CANCELLED) {
                            callback.onWriteCancelled();
                        } else {
                            callback.onWriteFailed("Could not write the PDF.");
                        }
                    } catch (IOException | RuntimeException e) {
                        callbacks.onWriteError();
                        callback.onWriteFailed("Could not write the PDF.");
                    }
                }

                @Override public void onFinish() {
                    callbacks.onFinish();
                }
            };
            PrintJob job = manager.print(jobTitle, adapter, null);
            if (job == null) return null;
            return new PrintHandle() {
                @Override public void cancel() { job.cancel(); }
                @Override public boolean isCancelled() { return job.isCancelled(); }
                @Override public boolean isFailed() { return job.isFailed(); }
                @Override public boolean isSubmitted() {
                    return job.isQueued() || job.isStarted() || job.isCompleted() || job.isBlocked();
                }
            };
        }
    }
}
