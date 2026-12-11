package dev.gofastr.nativeui;

import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.pdf.PdfRenderer;
import android.os.Handler;
import android.os.ParcelFileDescriptor;
import android.util.Base64;
import android.view.View;
import android.widget.Button;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.TextView;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import org.json.JSONObject;

/**
 * Bounded, explicitly activated single-page PDF attachment preview backed by
 * Android's PdfRenderer. Opening a preview closes any other active preview in
 * the activity so at most one decoded PDF and page bitmap are held at a time.
 */
final class PdfPreview {
    static final int MAX_BYTES = 1 << 20;
    static final int MAX_PAGES = 1000;
    static final int MAX_PAGE_POINTS = 16384;
    static final int MAX_RENDER_EDGE = 2048;
    static final long DEFAULT_TIMEOUT_MS = 10_000L;

    /** Ensures at most one PDF preview is open across an activity at a time. */
    static final class Coordinator {
        private PdfPreview active;

        PdfPreview active() { return active; }

        void activate(PdfPreview preview) {
            PdfPreview previous = active;
            active = preview;
            if (previous != null && previous != preview) {
                previous.close();
            }
        }

        void deactivate(PdfPreview preview) {
            if (active == preview) {
                active = null;
            }
        }

        void closeActive() {
            PdfPreview previous = active;
            active = null;
            if (previous != null) {
                previous.close();
            }
        }
    }

    interface Ui {
        LinearLayout column();
        LinearLayout row();
        TextView text(String value, int size);
        Button button(String label, String id, View.OnClickListener listener);
        void identify(View view, String id);
        int dp(int size);
        void styleStatus(TextView view);
        void styleControl(Button button);
    }

    static final class ValidatedDocument {
        final String fileName;
        final byte[] bytes;
        final String error;

        private ValidatedDocument(String fileName, byte[] bytes, String error) {
            this.fileName = fileName;
            this.bytes = bytes;
            this.error = error;
        }

        static ValidatedDocument accepted(String fileName, byte[] bytes) {
            return new ValidatedDocument(fileName, bytes, null);
        }

        static ValidatedDocument rejected(String error) {
            return new ValidatedDocument("", null, error);
        }

        boolean valid() { return bytes != null && error == null; }
    }

    private static final class PageResult {
        final int pageCount;
        final int pageIndex;
        final Bitmap bitmap;
        final String error;

        PageResult(int pageCount, int pageIndex, Bitmap bitmap, String error) {
            this.pageCount = pageCount;
            this.pageIndex = pageIndex;
            this.bitmap = bitmap;
            this.error = error;
        }
    }

    private final Handler main;
    private final File cacheDir;
    private final float renderScale;
    private final long timeoutMs;
    private final Coordinator coordinator;
    private final ExecutorService executor;
    private final LinearLayout root;
    private final Button openButton;
    private final TextView statusView;
    private final ImageView pageView;
    private final LinearLayout controlsRow;
    private final Button prevButton;
    private final Button nextButton;
    private final Button closeButton;
    private final Object ioLock = new Object();

    private JSONObject previewPayload;
    private String fileName = "";
    private byte[] pdfBytes;
    private PdfRenderer renderer;
    private ParcelFileDescriptor descriptor;
    private File tempFile;
    private Bitmap displayedBitmap;
    private Future<?> pendingFuture;
    private Runnable timeoutTask;
    private int pageCount;
    private int currentPage;
    private volatile int generation;
    private boolean active;
    private boolean loading;
    private boolean failed;
    private boolean ioBusy;
    private volatile boolean disposed;

    PdfPreview(GofastrActivity host, JSONObject preview) {
        this(host, host.main, host.getCacheDir(),
                Math.max(1.0f, Math.min(2.0f, host.getResources().getDisplayMetrics().density)),
                DEFAULT_TIMEOUT_MS, new ActivityUi(host), host.pdfPreviews, preview);
    }

    PdfPreview(Context context, Handler main, File cacheDir, float renderScale, long timeoutMs, Ui ui, JSONObject preview) {
        this(context, main, cacheDir, renderScale, timeoutMs, ui, null, preview);
    }

    PdfPreview(Context context, Handler main, File cacheDir, float renderScale, long timeoutMs,
            Ui ui, Coordinator coordinator, JSONObject preview) {
        this.main = main;
        this.cacheDir = cacheDir;
        this.renderScale = Math.max(0.5f, renderScale);
        this.timeoutMs = Math.max(1L, timeoutMs);
        this.coordinator = coordinator;
        this.previewPayload = preview;
        this.executor = Executors.newSingleThreadExecutor(task -> {
            Thread thread = new Thread(task, "gofastr-pdf-preview");
            thread.setDaemon(true);
            return thread;
        });

        this.root = ui.column();
        int padH = ui.dp(16);
        int padV = ui.dp(8);
        root.setPadding(padH, padV, padH, ui.dp(16));
        ui.identify(root, "native.file.preview.pdf");

        String displayName = safeDisplayName(preview);
        this.openButton = ui.button("Preview PDF", "native.file.preview.pdf.open", v -> open());
        openButton.setContentDescription(displayName.isEmpty() ? "Preview PDF" : "Preview PDF, " + displayName);
        ui.styleControl(openButton);
        root.addView(openButton, new LinearLayout.LayoutParams(-1, -2));

        this.statusView = ui.text("", 14);
        ui.styleStatus(statusView);
        statusView.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        statusView.setVisibility(View.GONE);
        ui.identify(statusView, "native.file.preview.pdf.status");
        LinearLayout.LayoutParams statusLayout = new LinearLayout.LayoutParams(-1, -2);
        statusLayout.topMargin = ui.dp(8);
        root.addView(statusView, statusLayout);

        this.pageView = new ImageView(context);
        pageView.setAdjustViewBounds(true);
        pageView.setScaleType(ImageView.ScaleType.FIT_CENTER);
        pageView.setVisibility(View.GONE);
        ui.identify(pageView, "native.file.preview.pdf.page");
        LinearLayout.LayoutParams pageLayout = new LinearLayout.LayoutParams(-1, -2);
        pageLayout.topMargin = ui.dp(8);
        root.addView(pageView, pageLayout);

        this.controlsRow = ui.row();
        controlsRow.setVisibility(View.GONE);
        LinearLayout.LayoutParams controlsLayout = new LinearLayout.LayoutParams(-1, -2);
        controlsLayout.topMargin = ui.dp(12);
        this.prevButton = ui.button("Previous page", "native.file.preview.pdf.prev", v -> previousPage());
        prevButton.setContentDescription("Previous page");
        ui.styleControl(prevButton);
        this.nextButton = ui.button("Next page", "native.file.preview.pdf.next", v -> nextPage());
        nextButton.setContentDescription("Next page");
        ui.styleControl(nextButton);
        this.closeButton = ui.button("Close preview", "native.file.preview.pdf.close", v -> close());
        closeButton.setContentDescription("Close preview");
        ui.styleControl(closeButton);
        LinearLayout.LayoutParams prevLayout = new LinearLayout.LayoutParams(0, -2, 1);
        prevLayout.rightMargin = ui.dp(8);
        LinearLayout.LayoutParams nextLayout = new LinearLayout.LayoutParams(0, -2, 1);
        nextLayout.rightMargin = ui.dp(8);
        controlsRow.addView(prevButton, prevLayout);
        controlsRow.addView(nextButton, nextLayout);
        controlsRow.addView(closeButton, new LinearLayout.LayoutParams(0, -2, 1));
        root.addView(controlsRow, controlsLayout);

        // Detaching releases any active preview; attaching never auto-opens or decodes PDFs.
        root.addOnAttachStateChangeListener(new View.OnAttachStateChangeListener() {
            @Override public void onViewAttachedToWindow(View view) {}
            @Override public void onViewDetachedFromWindow(View view) { suspend(); }
        });
        updateControls();
    }

    static void cleanTempFiles(File cacheDir) {
        if (cacheDir == null) return;
        File[] files = cacheDir.listFiles((dir, name) -> name.startsWith("pdf-preview-") && name.endsWith(".pdf"));
        if (files == null) return;
        for (File file : files) {
            file.delete();
        }
    }

    View view() { return root; }

    boolean isOpen() { return active; }

    int pageCount() { return pageCount; }

    int currentPage() { return currentPage; }

    Button openButton() { return openButton; }

    TextView statusView() { return statusView; }

    ImageView pageView() { return pageView; }

    Button prevButton() { return prevButton; }

    Button nextButton() { return nextButton; }

    Button closeButton() { return closeButton; }

    /** Explicitly activates the preview after a user tap on "Preview PDF". */
    void open() {
        if (disposed || active || failed) return;
        if (coordinator != null) coordinator.activate(this);
        ValidatedDocument validated = validatePreview(previewPayload);
        if (!validated.valid()) {
            if (coordinator != null) coordinator.deactivate(this);
            showUnavailable(validated.error, false);
            return;
        }
        this.active = true;
        this.fileName = validated.fileName;
        this.pdfBytes = validated.bytes;
        this.pageCount = 0;
        this.currentPage = 0;
        openButton.setVisibility(View.GONE);
        statusView.setVisibility(View.VISIBLE);
        controlsRow.setVisibility(View.VISIBLE);
        renderPage(0);
    }

    /** Closes an active preview and releases all native PDF resources and temp files. */
    void close() {
        if (disposed) return;
        releaseSession(false);
    }

    void previousPage() {
        if (disposed || !active || loading || failed || currentPage <= 0) return;
        renderPage(currentPage - 1);
    }

    void nextPage() {
        if (disposed || !active || loading || failed || currentPage + 1 >= pageCount) return;
        renderPage(currentPage + 1);
    }

    /** Releases any open preview when the screen pauses, stops, or detaches. */
    void suspend() {
        if (disposed) return;
        releaseSession(false);
    }

    /** Permanently releases all resources when the screen navigates away or is disposed. */
    void dispose() {
        if (disposed) return;
        disposed = true;
        previewPayload = null;
        releaseSession(true);
        executor.shutdownNow();
    }

    private void renderPage(int pageIndex) {
        if (disposed || !active || pdfBytes == null) return;
        cancelPendingRender();
        final int token = ++generation;
        final byte[] source = pdfBytes;
        loading = true;
        updateControls();
        if (pageCount > 0) {
            String loadingStatus = "Loading page " + (pageIndex + 1) + " of " + pageCount + "...";
            statusView.setText(loadingStatus);
            statusView.setContentDescription(loadingStatus);
        } else {
            statusView.setText("Loading PDF preview...");
            statusView.setContentDescription("Loading PDF preview...");
        }
        statusView.setVisibility(View.VISIBLE);

        Runnable timeout = () -> {
            if (disposed || !active || token != generation) return;
            generation++;
            active = false;
            loading = false;
            cancelPendingRender();
            pdfBytes = null;
            pageCount = 0;
            currentPage = 0;
            if (coordinator != null) coordinator.deactivate(this);
            releaseNativeResourcesIfIdle();
            showUnavailable("PDF preview timed out.", true);
        };
        timeoutTask = timeout;
        main.postDelayed(timeout, timeoutMs);

        try {
            pendingFuture = executor.submit(() -> {
                PageResult result = loadAndRender(source, pageIndex, token);
                main.post(() -> applyRenderResult(token, result));
            });
        } catch (RuntimeException e) {
            generation++;
            active = false;
            cancelPendingRender();
            pdfBytes = null;
            if (coordinator != null) coordinator.deactivate(this);
            releaseNativeResourcesIfIdle();
            showUnavailable("PDF preview is unavailable.", false);
        }
    }

    private PageResult loadAndRender(byte[] source, int pageIndex, int token) {
        synchronized (ioLock) {
            if (disposed || token != generation) return new PageResult(0, pageIndex, null, null);
            ioBusy = true;
        }
        try {
            if (renderer == null) {
                File staged = stageTempFile(source);
                ParcelFileDescriptor pfd = null;
                PdfRenderer opened = null;
                try {
                    pfd = ParcelFileDescriptor.open(staged, ParcelFileDescriptor.MODE_READ_ONLY);
                    opened = new PdfRenderer(pfd);
                    int total = opened.getPageCount();
                    if (total < 1) {
                        closeQuietly(opened, pfd, staged);
                        return new PageResult(0, pageIndex, null, "This PDF has no pages to preview.");
                    }
                    if (total > MAX_PAGES) {
                        closeQuietly(opened, pfd, staged);
                        return new PageResult(0, pageIndex, null, "This PDF exceeds the 1,000-page preview limit.");
                    }
                    synchronized (ioLock) {
                        if (disposed || token != generation) {
                            closeQuietly(opened, pfd, staged);
                            return new PageResult(0, pageIndex, null, null);
                        }
                        tempFile = staged;
                        descriptor = pfd;
                        renderer = opened;
                    }
                } catch (SecurityException e) {
                    closeQuietly(opened, pfd, staged);
                    return new PageResult(0, pageIndex, null, "Encrypted PDFs cannot be previewed.");
                } catch (IOException | RuntimeException e) {
                    closeQuietly(opened, pfd, staged);
                    return new PageResult(0, pageIndex, null, "This PDF cannot be previewed.");
                }
            }

            PdfRenderer activeRenderer = renderer;
            if (activeRenderer == null || disposed || token != generation) {
                return new PageResult(0, pageIndex, null, null);
            }
            int total = activeRenderer.getPageCount();
            if (total < 1) return new PageResult(0, pageIndex, null, "This PDF has no pages to preview.");
            if (total > MAX_PAGES) return new PageResult(0, pageIndex, null, "This PDF exceeds the 1,000-page preview limit.");
            if (pageIndex < 0 || pageIndex >= total) {
                return new PageResult(total, pageIndex, null, "This PDF page is unavailable.");
            }
            if (disposed || token != generation || Thread.currentThread().isInterrupted()) {
                return new PageResult(total, pageIndex, null, null);
            }

            PdfRenderer.Page page = activeRenderer.openPage(pageIndex);
            try {
                int[] dims = renderDimensions(page.getWidth(), page.getHeight(), renderScale, MAX_RENDER_EDGE);
                if (dims == null) {
                    return new PageResult(total, pageIndex, null, "This PDF page exceeds preview size limits.");
                }
                Bitmap bitmap = Bitmap.createBitmap(dims[0], dims[1], Bitmap.Config.ARGB_8888);
                boolean delivered = false;
                try {
                    bitmap.eraseColor(Color.WHITE);
                    page.render(bitmap, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY);
                    if (disposed || token != generation || Thread.currentThread().isInterrupted()) {
                        return new PageResult(total, pageIndex, null, null);
                    }
                    delivered = true;
                    return new PageResult(total, pageIndex, bitmap, null);
                } finally {
                    if (!delivered) bitmap.recycle();
                }
            } finally {
                page.close();
            }
        } catch (SecurityException e) {
            return new PageResult(0, pageIndex, null, "Encrypted PDFs cannot be previewed.");
        } catch (IOException | RuntimeException | OutOfMemoryError e) {
            return new PageResult(0, pageIndex, null, "This PDF cannot be previewed.");
        } finally {
            boolean shouldRelease;
            synchronized (ioLock) {
                ioBusy = false;
                shouldRelease = disposed || token != generation;
            }
            if (shouldRelease) {
                releaseNativeResources();
            }
        }
    }

    private void applyRenderResult(int token, PageResult result) {
        if (disposed || !active || token != generation) {
            if (result.bitmap != null) result.bitmap.recycle();
            return;
        }
        cancelPendingRender();
        loading = false;
        if (result.error != null || result.bitmap == null) {
            if (result.bitmap != null) result.bitmap.recycle();
            generation++;
            active = false;
            pdfBytes = null;
            pageCount = 0;
            currentPage = 0;
            if (coordinator != null) coordinator.deactivate(this);
            releaseNativeResourcesIfIdle();
            showUnavailable(result.error == null ? "This PDF cannot be previewed." : result.error, false);
            return;
        }
        pageCount = result.pageCount;
        currentPage = result.pageIndex;
        Bitmap previous = displayedBitmap;
        displayedBitmap = result.bitmap;
        pageView.setImageBitmap(displayedBitmap);
        pageView.setVisibility(View.VISIBLE);
        if (previous != null && previous != displayedBitmap) previous.recycle();

        String pageStatus = "Page " + (currentPage + 1) + " of " + pageCount;
        statusView.setText(pageStatus);
        statusView.setContentDescription(pageStatus);
        statusView.setVisibility(View.VISIBLE);
        pageView.setContentDescription(fileName.isEmpty() ? pageStatus : fileName + ", " + pageStatus);
        controlsRow.setVisibility(View.VISIBLE);
        updateControls();
    }

    private void showUnavailable(String message, boolean allowRetry) {
        failed = !allowRetry;
        loading = false;
        active = false;
        clearDisplayedBitmap();
        pageView.setVisibility(View.GONE);
        controlsRow.setVisibility(View.GONE);
        openButton.setVisibility(allowRetry && !disposed ? View.VISIBLE : View.GONE);
        String text = message == null || message.isEmpty() ? "PDF preview is unavailable." : message;
        statusView.setText(text);
        statusView.setContentDescription(text);
        statusView.setVisibility(View.VISIBLE);
        updateControls();
    }

    private void updateControls() {
        openButton.setEnabled(!disposed && !failed && !active);
        prevButton.setEnabled(!disposed && active && !failed && !loading && currentPage > 0);
        nextButton.setEnabled(!disposed && active && !failed && !loading && currentPage + 1 < pageCount);
        closeButton.setEnabled(!disposed && active);
    }

    private void releaseSession(boolean permanent) {
        generation++;
        active = false;
        loading = false;
        cancelPendingRender();
        clearDisplayedBitmap();
        pdfBytes = null;
        pageCount = 0;
        currentPage = 0;
        if (coordinator != null) coordinator.deactivate(this);
        pageView.setVisibility(View.GONE);
        controlsRow.setVisibility(View.GONE);
        if (permanent) {
            openButton.setVisibility(View.GONE);
            statusView.setVisibility(View.GONE);
        } else if (!failed) {
            statusView.setText("");
            statusView.setContentDescription("");
            statusView.setVisibility(View.GONE);
            openButton.setVisibility(View.VISIBLE);
        }
        updateControls();
        releaseNativeResourcesIfIdle();
    }

    private void cancelPendingRender() {
        if (timeoutTask != null) {
            main.removeCallbacks(timeoutTask);
            timeoutTask = null;
        }
        if (pendingFuture != null) {
            pendingFuture.cancel(true);
            pendingFuture = null;
        }
    }

    private void clearDisplayedBitmap() {
        pageView.setImageDrawable(null);
        if (displayedBitmap != null) {
            displayedBitmap.recycle();
            displayedBitmap = null;
        }
    }

    private void releaseNativeResourcesIfIdle() {
        boolean releaseNow;
        synchronized (ioLock) {
            releaseNow = !ioBusy;
        }
        if (releaseNow) {
            releaseNativeResources();
        }
    }

    private void releaseNativeResources() {
        synchronized (ioLock) {
            PdfRenderer activeRenderer = renderer;
            ParcelFileDescriptor activeDescriptor = descriptor;
            File activeFile = tempFile;
            renderer = null;
            descriptor = null;
            tempFile = null;
            closeQuietly(activeRenderer, activeDescriptor, activeFile);
        }
    }

    private File stageTempFile(byte[] source) throws IOException {
        if (cacheDir == null) throw new IOException("No cache directory");
        File staged = File.createTempFile("pdf-preview-", ".pdf", cacheDir);
        boolean ok = false;
        try (FileOutputStream output = new FileOutputStream(staged)) {
            output.write(source);
            output.flush();
            ok = true;
            return staged;
        } finally {
            if (!ok) staged.delete();
        }
    }

    private static void closeQuietly(PdfRenderer renderer, ParcelFileDescriptor descriptor, File tempFile) {
        if (renderer != null) {
            try { renderer.close(); } catch (RuntimeException ignored) {}
        }
        if (descriptor != null) {
            try { descriptor.close(); } catch (IOException | RuntimeException ignored) {}
        }
        if (tempFile != null) {
            tempFile.delete();
        }
    }

    private static String safeDisplayName(JSONObject preview) {
        if (preview == null) return "";
        JSONObject file = preview.optJSONObject("file");
        if (file == null) return "";
        String name = file.optString("name");
        return validLeafName(name) ? name : "";
    }

    static ValidatedDocument validatePreview(JSONObject preview) {
        if (preview == null) return ValidatedDocument.rejected("PDF preview is unavailable.");
        JSONObject file = preview.optJSONObject("file");
        JSONObject pdf = preview.optJSONObject("pdf");
        if (file == null || pdf == null) return ValidatedDocument.rejected("PDF preview is unavailable.");
        String fileName = file.optString("name");
        String pdfName = pdf.optString("name");
        String fileType = file.optString("mediaType");
        String pdfType = pdf.optString("mediaType");
        int fileSize = file.optInt("size", -1);
        if (!validLeafName(fileName) || !fileName.equals(pdfName)
                || !"application/pdf".equals(fileType) || !"application/pdf".equals(pdfType)
                || fileSize < 5 || fileSize > MAX_BYTES) {
            return ValidatedDocument.rejected("This PDF attachment cannot be previewed.");
        }
        byte[] bytes = decodeBoundedBase64(pdf.optString("data"), MAX_BYTES);
        if (bytes == null || bytes.length != fileSize || !hasPdfHeader(bytes)) {
            return ValidatedDocument.rejected("This PDF attachment cannot be previewed.");
        }
        if (containsEncryptDictionary(bytes)) {
            return ValidatedDocument.rejected("Encrypted PDFs cannot be previewed.");
        }
        return ValidatedDocument.accepted(fileName, bytes);
    }

    static boolean validLeafName(String name) {
        if (name == null || name.isEmpty() || name.equals(".") || name.equals("..")) return false;
        if (name.getBytes(StandardCharsets.UTF_8).length > 200) return false;
        for (int i = 0; i < name.length(); i++) {
            char c = name.charAt(i);
            if (c == '/' || c == '\\' || Character.isISOControl(c)) return false;
        }
        return true;
    }

    static byte[] decodeBoundedBase64(String encoded, int maxBytes) {
        if (encoded == null || encoded.isEmpty()) return null;
        long maxEncoded = ((long) maxBytes * 4L) / 3L + 4096L;
        if (encoded.length() > maxEncoded) return null;
        try {
            byte[] decoded = Base64.decode(encoded, Base64.DEFAULT);
            if (decoded == null || decoded.length == 0 || decoded.length > maxBytes) return null;
            return decoded;
        } catch (IllegalArgumentException e) {
            return null;
        }
    }

    static boolean hasPdfHeader(byte[] bytes) {
        return bytes != null && bytes.length >= 5
                && bytes[0] == '%' && bytes[1] == 'P' && bytes[2] == 'D' && bytes[3] == 'F' && bytes[4] == '-';
    }

    /** Detects a /Encrypt PDF name token (including PDF #XX hex escapes) before rendering. */
    static boolean containsEncryptDictionary(byte[] bytes) {
        if (bytes == null || bytes.length < 8) return false;
        final String target = "Encrypt";
        int n = bytes.length;
        for (int i = 0; i < n; i++) {
            if (bytes[i] != '/') continue;
            int pos = i + 1;
            int matched = 0;
            boolean mismatch = false;
            while (pos < n) {
                int b = bytes[pos] & 0xff;
                if (isPdfDelimiterOrWhitespace(b)) break;
                int ch = b;
                if (b == '#' && pos + 2 < n) {
                    int hi = hexDigit(bytes[pos + 1] & 0xff);
                    int lo = hexDigit(bytes[pos + 2] & 0xff);
                    if (hi >= 0 && lo >= 0) {
                        ch = (hi << 4) | lo;
                        pos += 2;
                    }
                }
                if (matched < target.length() && ch == target.charAt(matched)) {
                    matched++;
                } else {
                    mismatch = true;
                    break;
                }
                pos++;
            }
            if (!mismatch && matched == target.length() && (pos >= n || isPdfDelimiterOrWhitespace(bytes[pos] & 0xff))) {
                return true;
            }
        }
        return false;
    }

    private static boolean isPdfDelimiterOrWhitespace(int b) {
        return b == 0x00 || b == 0x09 || b == 0x0a || b == 0x0c || b == 0x0d || b == 0x20
                || b == '(' || b == ')' || b == '<' || b == '>' || b == '[' || b == ']'
                || b == '{' || b == '}' || b == '/' || b == '%';
    }

    private static int hexDigit(int b) {
        if (b >= '0' && b <= '9') return b - '0';
        if (b >= 'a' && b <= 'f') return b - 'a' + 10;
        if (b >= 'A' && b <= 'F') return b - 'A' + 10;
        return -1;
    }

    static int[] renderDimensions(int pageWidthPt, int pageHeightPt, float scale, int maxEdgePx) {
        if (pageWidthPt < 1 || pageHeightPt < 1 || pageWidthPt > MAX_PAGE_POINTS || pageHeightPt > MAX_PAGE_POINTS) {
            return null;
        }
        int cap = Math.min(MAX_RENDER_EDGE, Math.max(1, maxEdgePx));
        double factor = Math.max(0.01, scale);
        double scaledW = pageWidthPt * factor;
        double scaledH = pageHeightPt * factor;
        double longest = Math.max(scaledW, scaledH);
        if (longest > cap) {
            double shrink = cap / longest;
            scaledW *= shrink;
            scaledH *= shrink;
        }
        int width = Math.max(1, Math.min(cap, (int) Math.round(scaledW)));
        int height = Math.max(1, Math.min(cap, (int) Math.round(scaledH)));
        return new int[]{width, height};
    }

    private static final class ActivityUi implements Ui {
        private final GofastrActivity host;

        ActivityUi(GofastrActivity host) { this.host = host; }

        @Override public LinearLayout column() { return host.column(); }
        @Override public LinearLayout row() { return host.row(); }
        @Override public TextView text(String value, int size) { return host.text(value, size); }
        @Override public Button button(String label, String id, View.OnClickListener listener) { return host.button(label, id, listener); }
        @Override public void identify(View view, String id) { GofastrActivity.identify(view, id); }
        @Override public int dp(int size) { return host.dp(size); }
        @Override public void styleStatus(TextView view) { host.appearance.apply(view, Appearance.Tone.SECONDARY); }
        @Override public void styleControl(Button button) { host.appearance.apply(button, Appearance.Tone.OUTLINE); }
    }
}
