package dev.gofastr.nativeui;

import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.pdf.PdfRenderer;
import android.os.CancellationSignal;
import android.os.Handler;
import android.os.ParcelFileDescriptor;
import android.print.PageRange;
import android.print.PrintDocumentAdapter;
import android.print.PrintManager;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.function.BooleanSupplier;
import org.json.JSONObject;

public class AndroidPdfPrintFixture {
    public static void main(String[] args) throws Exception {
        File cacheDir = Files.createTempDirectory("gofastr-pdf-test-").toFile();
        try {
            switch (args[0]) {
                case "print-retry": testPrintRetry(cacheDir); return;
                case "print-destination": testPrintDestination(cacheDir); return;
                case "shared-cache": testSharedCache(cacheDir); return;
                case "retired-preview": testRetiredPreview(cacheDir); return;
                case "existing": break;
                default: throw new IllegalArgumentException(args[0]);
            }
            testPreviewExplicitActivationSingleActiveAndNavigation(cacheDir);
            testPreviewRefusalsAndEncryption(cacheDir);
            testPreviewTimeoutAndRetry(cacheDir);
            testTempFileCleanupHelper(cacheDir);
            testPrintValidationSanitizationAndPageLimits(cacheDir);
            testPrintPolicyStagingAndLifecycle(cacheDir);
            testAndroidPrintHostBridge(cacheDir);
        } finally {
            File[] leftover = cacheDir.listFiles();
            if (leftover != null) {
                for (File f : leftover) f.delete();
            }
            cacheDir.delete();
        }
    }

    private static void testPreviewExplicitActivationSingleActiveAndNavigation(File cacheDir) throws Exception {
        byte[] pdfBytes = "%PDF-1.4\n1 0 obj << /Type /Catalog >> endobj\n%%EOF\n".getBytes(StandardCharsets.US_ASCII);
        PdfRenderer.reset();
        PdfRenderer.configuredPages = new int[][] {
            {612, 792},      // Page 1: Letter at 2x -> 1224 x 1584
            {4000, 2000},    // Page 2: Oversized -> capped at 2048 x 1024
            {16384, 8192},   // Page 3: Max allowed pt -> capped at 2048 x 1024
        };

        Handler main = new Handler();
        TestUi ui = new TestUi(new Context(null));
        PdfPreview.Coordinator coordinator = new PdfPreview.Coordinator();
        JSONObject previewJson = previewPayload("report.pdf", "application/pdf", pdfBytes.length, "report.pdf", "application/pdf", pdfBytes);
        PdfPreview preview = new PdfPreview(new Context(null), main, cacheDir, 2.0f, 5_000L, ui, coordinator, previewJson);

        // Explicit activation: constructing and attaching must NOT decode or open PdfRenderer.
        preview.view().dispatchAttachedToWindow();
        main.drain();
        require(!preview.isOpen(), "preview must not auto-open on construction/attach");
        require(PdfRenderer.createdCount == 0 && PdfRenderer.activeRenderers == 0, "PdfRenderer must not open before user activation");
        require(countPdfFiles(cacheDir) == 0, "temp file must not be created before user activation");
        require(preview.openButton().getVisibility() == View.VISIBLE && preview.openButton().isEnabled(), "Preview PDF button must be visible");
        require("Preview PDF, report.pdf".equals(preview.openButton().getContentDescription()), "open button a11y");
        require(preview.pageView().getVisibility() == View.GONE && preview.statusView().getVisibility() == View.GONE, "preview content hidden before activation");

        // User explicitly taps "Preview PDF"
        preview.openButton().performClick();
        drainUntil(main, () -> preview.pageView().getVisibility() == View.VISIBLE);

        // Page 1 assertions
        require(preview.isOpen() && coordinator.active() == preview, "preview active in coordinator");
        require(preview.openButton().getVisibility() == View.GONE, "open button hidden while active");
        require(preview.pageCount() == 3 && preview.currentPage() == 0, "expected page 1 of 3");
        require("Page 1 of 3".equals(preview.statusView().getText()), "status text: " + preview.statusView().getText());
        require("Page 1 of 3".equals(preview.statusView().getContentDescription()), "status a11y");
        require("report.pdf, Page 1 of 3".equals(preview.pageView().getContentDescription()), "image a11y: " + preview.pageView().getContentDescription());
        require(!preview.prevButton().isEnabled(), "prev disabled at page 1");
        require(preview.nextButton().isEnabled(), "next enabled at page 1");
        require(preview.closeButton().isEnabled() && "Close preview".equals(preview.closeButton().getContentDescription()), "close button a11y");
        Bitmap bmp1 = preview.pageView().bitmap;
        require(bmp1 != null && bmp1.getWidth() == 1224 && bmp1.getHeight() == 1584, "page 1 dims");
        require(bmp1.config == Bitmap.Config.ARGB_8888 && bmp1.erasedColor == Color.WHITE, "white ARGB_8888");
        require(PdfRenderer.lastRenderMode == PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY, "display render mode");
        require(PdfRenderer.openPages == 0, "PdfRenderer.Page must close in finally");
        require(countPdfFiles(cacheDir) == 1, "temp file should exist while open");

        // Next -> Page 2 (tests 2,048 px cap)
        preview.nextButton().performClick();
        drainUntil(main, () -> preview.currentPage() == 1 && !preview.pageView().bitmap.equals(bmp1));
        require(bmp1.isRecycled(), "previous page bitmap must recycle");
        Bitmap bmp2 = preview.pageView().bitmap;
        require(bmp2.getWidth() == 2048 && bmp2.getHeight() == 1024, "page 2 capped to 2048x1024, got " + bmp2.getWidth() + "x" + bmp2.getHeight());
        require("Page 2 of 3".equals(preview.statusView().getText()), "status page 2");
        require(preview.prevButton().isEnabled() && preview.nextButton().isEnabled(), "both buttons enabled on page 2");

        // Next -> Page 3 (boundary)
        preview.nextButton().performClick();
        drainUntil(main, () -> preview.currentPage() == 2 && !preview.pageView().bitmap.equals(bmp2));
        require(bmp2.isRecycled(), "page 2 bitmap recycled");
        Bitmap bmp3 = preview.pageView().bitmap;
        require(bmp3.getWidth() == 2048 && bmp3.getHeight() == 1024, "page 3 capped to 2048x1024");
        require("Page 3 of 3".equals(preview.statusView().getText()), "status page 3");
        require(preview.prevButton().isEnabled() && !preview.nextButton().isEnabled(), "next disabled at last page");

        // Previous -> Page 2
        preview.prevButton().performClick();
        drainUntil(main, () -> preview.currentPage() == 1 && !preview.pageView().bitmap.equals(bmp3));
        require("Page 2 of 3".equals(preview.statusView().getText()), "back to page 2");
        Bitmap bmp2Again = preview.pageView().bitmap;

        // Single-active coordinator: opening a second preview immediately closes the first.
        JSONObject secondJson = previewPayload("second.pdf", "application/pdf", pdfBytes.length, "second.pdf", "application/pdf", pdfBytes);
        PdfPreview second = new PdfPreview(new Context(null), main, cacheDir, 1.0f, 5_000L, new TestUi(new Context(null)), coordinator, secondJson);
        second.openButton().performClick();
        require(!preview.isOpen(), "first preview must close when second opens");
        require(bmp2Again.isRecycled(), "first preview bitmap recycled when second opens");
        require(preview.openButton().getVisibility() == View.VISIBLE, "first preview collapses back to Preview PDF button");
        drainUntil(main, () -> second.pageView().getVisibility() == View.VISIBLE);
        require(coordinator.active() == second, "second preview is active");
        require(PdfRenderer.activeRenderers == 1 && ParcelFileDescriptor.openCount == 1 && countPdfFiles(cacheDir) == 1,
            "exactly one renderer, descriptor, and temp file may stay open");

        // Close button closes second preview cleanly.
        Bitmap secondBmp = second.pageView().bitmap;
        second.closeButton().performClick();
        require(!second.isOpen() && coordinator.active() == null, "close button deactivates preview");
        require(secondBmp.isRecycled() && second.pageView().bitmap == null, "close button recycles bitmap");
        require(PdfRenderer.activeRenderers == 0 && ParcelFileDescriptor.openCount == 0 && countPdfFiles(cacheDir) == 0,
            "close button releases PdfRenderer, descriptor, and temp file");
        require(second.openButton().getVisibility() == View.VISIBLE && second.openButton().isEnabled(),
            "close button restores Preview PDF button");

        // Re-open, then detach cleans up and re-attach does NOT auto-reopen.
        second.openButton().performClick();
        drainUntil(main, () -> second.pageView().getVisibility() == View.VISIBLE);
        Bitmap reopenedBmp = second.pageView().bitmap;
        second.view().dispatchDetachedFromWindow();
        require(!second.isOpen() && reopenedBmp.isRecycled(), "detach closes preview and recycles bitmap");
        require(PdfRenderer.activeRenderers == 0 && ParcelFileDescriptor.openCount == 0 && countPdfFiles(cacheDir) == 0,
            "detach releases native resources");
        second.view().dispatchAttachedToWindow();
        main.drain();
        require(!second.isOpen() && countPdfFiles(cacheDir) == 0, "re-attach must not auto-reopen PDF");

        // Activity pause/stop via coordinator.closeActive() closes active preview.
        preview.openButton().performClick();
        drainUntil(main, () -> preview.pageView().getVisibility() == View.VISIBLE);
        coordinator.closeActive();
        require(!preview.isOpen() && PdfRenderer.activeRenderers == 0 && ParcelFileDescriptor.openCount == 0 && countPdfFiles(cacheDir) == 0,
            "coordinator.closeActive must release all resources");

        // Dispose permanently prevents reopening.
        preview.dispose();
        second.dispose();
        preview.open();
        main.drain();
        require(!preview.isOpen() && countPdfFiles(cacheDir) == 0 && PdfRenderer.activeRenderers == 0, "disposed preview must not reopen");
    }

    private static void testPreviewRefusalsAndEncryption(File cacheDir) throws Exception {
        byte[] valid = "%PDF-1.4\n1 0 obj << >> endobj\n".getBytes(StandardCharsets.US_ASCII);
        byte[] encrypted = "%PDF-1.4\ntrailer << /Size 2 /Encrypt 1 0 R >>\n".getBytes(StandardCharsets.US_ASCII);
        byte[] hexEncrypted = "%PDF-1.4\ntrailer << /En#63rypt 1 0 R >>\n".getBytes(StandardCharsets.US_ASCII);
        byte[] notEncryptedName = "%PDF-1.4\n/EncryptedNotes 1\n".getBytes(StandardCharsets.US_ASCII);
        byte[] notPdf = "HELLO WORLD".getBytes(StandardCharsets.US_ASCII);
        byte[] oversized = new byte[PdfPreview.MAX_BYTES + 1];
        System.arraycopy("%PDF-1.4\n".getBytes(StandardCharsets.US_ASCII), 0, oversized, 0, 9);

        require(PdfPreview.containsEncryptDictionary(encrypted), "plain /Encrypt must be detected");
        require(PdfPreview.containsEncryptDictionary(hexEncrypted), "hex-escaped /En#63rypt must be detected");
        require(!PdfPreview.containsEncryptDictionary(notEncryptedName), "/EncryptedNotes is not /Encrypt");
        require(!PdfPreview.containsEncryptDictionary(valid), "valid PDF has no /Encrypt");

        // Pre-render validation refusals must never touch PdfRenderer or cacheDir.
        List<JSONObject> invalidPayloads = Arrays.asList(
            previewPayload("enc.pdf", "application/pdf", encrypted.length, "enc.pdf", "application/pdf", encrypted),
            previewPayload("hex.pdf", "application/pdf", hexEncrypted.length, "hex.pdf", "application/pdf", hexEncrypted),
            previewPayload("bad.pdf", "application/pdf", notPdf.length, "bad.pdf", "application/pdf", notPdf),
            previewPayload("big.pdf", "application/pdf", oversized.length, "big.pdf", "application/pdf", oversized),
            previewPayload("a.pdf", "application/pdf", valid.length, "b.pdf", "application/pdf", valid),
            previewPayload("../a.pdf", "application/pdf", valid.length, "../a.pdf", "application/pdf", valid),
            previewPayload("a.pdf", "text/plain", valid.length, "a.pdf", "text/plain", valid),
            previewPayload("a.pdf", "application/pdf", valid.length + 1, "a.pdf", "application/pdf", valid)
        );
        for (JSONObject bad : invalidPayloads) {
            PdfRenderer.reset();
            Handler main = new Handler();
            PdfPreview p = new PdfPreview(new Context(null), main, cacheDir, 1.0f, 5_000L, new TestUi(new Context(null)), bad);
            p.openButton().performClick();
            require(PdfRenderer.createdCount == 0, "invalid preview must not open PdfRenderer");
            require(countPdfFiles(cacheDir) == 0, "invalid preview must not stage temp file");
            require(p.pageView().getVisibility() == View.GONE, "invalid preview must hide ImageView");
            require(!p.statusView().getText().isEmpty(), "invalid preview must show accessible notice");
            require(!p.statusView().getText().contains(cacheDir.getAbsolutePath()), "must never leak cache path");
            p.dispose();
        }

        // Runtime refusals from PdfRenderer: SecurityException, IOException, 0 pages, 1001 pages, >16384 pt page.
        JSONObject okPayload = previewPayload("doc.pdf", "application/pdf", valid.length, "doc.pdf", "application/pdf", valid);

        PdfRenderer.reset();
        PdfRenderer.openSecurityError = true;
        expectPreviewFailure(cacheDir, okPayload, "Encrypted");

        PdfRenderer.reset();
        PdfRenderer.openIoError = true;
        expectPreviewFailure(cacheDir, okPayload, "cannot be previewed");

        PdfRenderer.reset();
        PdfRenderer.configuredPages = new int[0][];
        expectPreviewFailure(cacheDir, okPayload, "no pages");

        PdfRenderer.reset();
        PdfRenderer.overridePageCount = 1001;
        expectPreviewFailure(cacheDir, okPayload, "1,000-page");

        PdfRenderer.reset();
        PdfRenderer.configuredPages = new int[][] {{16385, 100}};
        expectPreviewFailure(cacheDir, okPayload, "size limits");
    }

    private static void expectPreviewFailure(File cacheDir, JSONObject payload, String expectedSnippet) throws Exception {
        Handler main = new Handler();
        PdfPreview p = new PdfPreview(new Context(null), main, cacheDir, 1.0f, 5_000L, new TestUi(new Context(null)), payload);
        p.openButton().performClick();
        drainUntil(main, () -> p.statusView().getText().contains(expectedSnippet));
        require(!p.isOpen(), "failed preview is not active");
        require(p.pageView().getVisibility() == View.GONE, "failed preview hides page view");
        require(p.openButton().getVisibility() == View.GONE, "permanently failed preview hides open button");
        require(!p.statusView().getText().contains(cacheDir.getAbsolutePath()), "failed notice must not leak OS paths");
        require(PdfRenderer.openPages == 0 && PdfRenderer.activeRenderers == 0, "failed preview closes PdfRenderer");
        require(ParcelFileDescriptor.openCount == 0, "failed preview closes descriptor");
        require(countPdfFiles(cacheDir) == 0, "failed preview deletes temp file");
        p.dispose();
    }

    private static void testPreviewTimeoutAndRetry(File cacheDir) throws Exception {
        byte[] valid = "%PDF-1.4\n1 0 obj << >> endobj\n".getBytes(StandardCharsets.US_ASCII);
        PdfRenderer.reset();
        PdfRenderer.configuredPages = new int[][] {{612, 792}};
        CountDownLatch renderStarted = new CountDownLatch(1);
        CountDownLatch releaseRender = new CountDownLatch(1);
        PdfRenderer.onRenderStart = renderStarted;
        PdfRenderer.renderGate = releaseRender;

        Handler main = new Handler();
        PdfPreview.Coordinator coordinator = new PdfPreview.Coordinator();
        JSONObject payload = previewPayload("slow.pdf", "application/pdf", valid.length, "slow.pdf", "application/pdf", valid);
        PdfPreview p = new PdfPreview(new Context(null), main, cacheDir, 1.0f, 50L, new TestUi(new Context(null)), coordinator, payload);
        p.openButton().performClick();
        require(renderStarted.await(3, TimeUnit.SECONDS), "render worker did not start");

        // Fire the scheduled timeout runnable deterministically on main.
        main.runDelayedNow();
        require(!p.isOpen() && coordinator.active() == null, "timeout deactivates preview");
        require(p.statusView().getText().contains("timed out"), "timeout status expected, got: " + p.statusView().getText());
        require(p.pageView().getVisibility() == View.GONE, "timed out preview hides image");
        require(p.openButton().getVisibility() == View.VISIBLE && p.openButton().isEnabled(), "timeout allows explicit retry");

        // Release blocked render worker and verify late bitmap is recycled/discarded and resources close cleanly.
        releaseRender.countDown();
        long deadline = System.currentTimeMillis() + 3000;
        while ((PdfRenderer.activeRenderers != 0 || countPdfFiles(cacheDir) != 0) && System.currentTimeMillis() < deadline) {
            main.drain();
            Thread.sleep(10);
        }
        main.drain();
        require(PdfRenderer.openPages == 0 && PdfRenderer.activeRenderers == 0, "timed out renderer closed");
        require(ParcelFileDescriptor.openCount == 0 && countPdfFiles(cacheDir) == 0, "timed out temp file deleted");

        // Explicit retry after timeout succeeds cleanly.
        PdfRenderer.onRenderStart = null;
        PdfRenderer.renderGate = null;
        p.openButton().performClick();
        drainUntil(main, () -> p.pageView().getVisibility() == View.VISIBLE);
        require(p.isOpen() && p.pageCount() == 1, "retry after timeout should render page 1");
        p.dispose();
        require(PdfRenderer.activeRenderers == 0 && ParcelFileDescriptor.openCount == 0 && countPdfFiles(cacheDir) == 0, "dispose after retry cleans up");
    }

    private static void testTempFileCleanupHelper(File cacheDir) throws Exception {
        File previewStale = File.createTempFile("pdf-preview-", ".pdf", cacheDir);
        File printStale = File.createTempFile("print-", ".pdf", cacheDir);
        File unrelated = File.createTempFile("keep-", ".pdf", cacheDir);
        try {
            PdfPreview.cleanTempFiles(cacheDir);
            require(!previewStale.exists(), "PdfPreview.cleanTempFiles removes preview temp files");
            require(printStale.exists() && unrelated.exists(), "PdfPreview.cleanTempFiles ignores other files");
            PdfPrint.cleanTempFiles(cacheDir);
            require(!printStale.exists(), "PdfPrint.cleanTempFiles removes print temp files");
            require(unrelated.exists(), "PdfPrint.cleanTempFiles preserves unrelated files");
        } finally {
            previewStale.delete();
            printStale.delete();
            unrelated.delete();
        }
    }

    private static void testPrintValidationSanitizationAndPageLimits(File cacheDir) throws Exception {
        // Availability check
        require(!PdfPrint.available(null), "null context unavailable");
        require(!PdfPrint.available(new Context(null)), "null PrintManager unavailable");
        require(PdfPrint.available(new Context(new PrintManager())), "PrintManager available");

        // Job title sanitization: control chars stripped, UTF-8 <= 128 bytes without splitting codepoints.
        require("Document".equals(PdfPrint.sanitizeJobTitle("")), "empty title fallback");
        require("Document".equals(PdfPrint.sanitizeJobTitle("\r\n\t\0")), "control-only title fallback");
        require("Invoice 2026.pdf".equals(PdfPrint.sanitizeJobTitle("  Invoice\n 2026\r.pdf  ")), "control chars removed");
        String emojiTitle = "\uD83D\uDCC4".repeat(40); // 40 * 4 = 160 UTF-8 bytes
        String bounded = PdfPrint.sanitizeJobTitle(emojiTitle);
        require(bounded.getBytes(StandardCharsets.UTF_8).length == 128, "UTF-8 title capped cleanly at 128 bytes");

        byte[] valid = "%PDF-1.4\n1 0 obj << >> endobj\n".getBytes(StandardCharsets.US_ASCII);
        byte[] encrypted = "%PDF-1.4\ntrailer << /Encrypt 1 0 R >>\n".getBytes(StandardCharsets.US_ASCII);
        byte[] notPdf = "plain text".getBytes(StandardCharsets.US_ASCII);
        byte[] oversized = new byte[PdfPrint.MAX_PDF_BYTES + 1];
        System.arraycopy("%PDF-1.4\n".getBytes(StandardCharsets.US_ASCII), 0, oversized, 0, 9);

        Handler main = new Handler();
        FakePrintHost host = new FakePrintHost();
        PdfPrint print = new PdfPrint(host, cacheDir, main, Runnable::run);
        print.resume();
        Object owner = new Object();

        List<JSONObject> invalidRequests = Arrays.asList(
            null,
            new JSONObject(),
            printPayload("enc.pdf", "application/pdf", encrypted),
            printPayload("bad.pdf", "application/pdf", notPdf),
            printPayload("big.pdf", "application/pdf", oversized),
            printPayload("doc.txt", "text/plain", valid),
            printPayload("../escape.pdf", "application/pdf", valid),
            printPayload("ctrl\n.pdf", "application/pdf", valid)
        );
        for (JSONObject req : invalidRequests) {
            List<JSONObject> outcomes = new ArrayList<>();
            print.start(req, true, owner, outcomes::add);
            main.drain();
            require(outcomes.size() == 1 && "failed".equals(outcomes.get(0).optString("status")),
                "invalid PDF must fail before print dialog: " + outcomes);
            require(host.launches == 0, "invalid PDF must never open PrintManager");
            require(countPdfFiles(cacheDir) == 0, "invalid PDF must not create temp file");
        }

        // Page-limit and PdfRenderer inspection refusals (0 pages, >64 pages, SecurityException, IOException).
        JSONObject validReq = printPayload("report.pdf", "application/pdf", valid);

        PdfRenderer.reset();
        PdfRenderer.overridePageCount = 0;
        expectPrintFailure(host, print, main, cacheDir, validReq, owner, "no pages");

        PdfRenderer.reset();
        PdfRenderer.overridePageCount = PdfPrint.MAX_PAGES + 1; // 65 > 64
        expectPrintFailure(host, print, main, cacheDir, validReq, owner, "64-page");

        PdfRenderer.reset();
        PdfRenderer.openSecurityError = true;
        expectPrintFailure(host, print, main, cacheDir, validReq, owner, "Encrypted");

        PdfRenderer.reset();
        PdfRenderer.openIoError = true;
        expectPrintFailure(host, print, main, cacheDir, validReq, owner, "cannot be printed");

        // Boundary: exactly 64 pages succeeds and reports pageCount=64 to PrintHost.
        PdfRenderer.reset();
        PdfRenderer.overridePageCount = PdfPrint.MAX_PAGES;
        List<JSONObject> ok64 = new ArrayList<>();
        print.start(validReq, true, owner, ok64::add);
        main.drain();
        require(host.launches == 1 && host.lastPageCount == PdfPrint.MAX_PAGES, "64-page PDF must be accepted");
        require(PdfRenderer.activeRenderers == 0 && ParcelFileDescriptor.openCount == 0, "inspector closed PdfRenderer and descriptor");
        host.lastHandle.submitted = true;
        host.lastCallbacks.onFinish(null);
        main.drain();
        require(ok64.size() == 1 && "completed".equals(ok64.get(0).optString("status")), "64-page print completed");
        require(countPdfFiles(cacheDir) == 0, "temp file cleaned up after 64-page print");
    }

    private static void expectPrintFailure(FakePrintHost host, PdfPrint print, Handler main, File cacheDir,
            JSONObject req, Object owner, String expectedSnippet) {
        int launchesBefore = host.launches;
        List<JSONObject> outcomes = new ArrayList<>();
        print.start(req, true, owner, outcomes::add);
        main.drain();
        require(outcomes.size() == 1 && "failed".equals(outcomes.get(0).optString("status")),
            "expected failed outcome, got: " + outcomes);
        require(outcomes.get(0).optString("message").contains(expectedSnippet),
            "expected snippet " + expectedSnippet + " in " + outcomes.get(0));
        require(!outcomes.get(0).optString("message").contains(cacheDir.getAbsolutePath()), "must not leak cache path");
        require(host.launches == launchesBefore, "failed inspection must not open PrintManager");
        require(PdfRenderer.activeRenderers == 0 && ParcelFileDescriptor.openCount == 0, "inspector closed resources");
        require(countPdfFiles(cacheDir) == 0, "failed inspection must delete staged temp file");
    }

    private static void testPrintPolicyStagingAndLifecycle(File cacheDir) throws Exception {
        byte[] valid = "%PDF-1.4\n1 0 obj << /Pages 1 >> endobj\n%%EOF\n".getBytes(StandardCharsets.US_ASCII);
        JSONObject req = printPayload("receipt.pdf", "application/pdf", valid);
        Object owner = new Object();
        PdfRenderer.reset();
        PdfRenderer.overridePageCount = 2;

        // 1. Unavailable PrintManager -> unsupported without presenting dialog
        Handler main = new Handler();
        FakePrintHost unavailable = new FakePrintHost();
        unavailable.available = false;
        PdfPrint printUnavailable = new PdfPrint(unavailable, cacheDir, main, Runnable::run);
        printUnavailable.resume();
        List<JSONObject> out = new ArrayList<>();
        printUnavailable.start(req, true, owner, out::add);
        main.drain();
        require(out.size() == 1 && "unsupported".equals(out.get(0).optString("status")) && unavailable.launches == 0,
            "unavailable PrintManager must report unsupported");
        require(countPdfFiles(cacheDir) == 0, "unsupported must not leave temp file");

        // 2. Background / unadmitted / null-owner requests refused cleanly as cancelled
        FakePrintHost host = new FakePrintHost();
        PdfPrint print = new PdfPrint(host, cacheDir, main, Runnable::run);
        out.clear();
        print.start(req, true, owner, out::add); // not resumed yet (background)
        require(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && host.launches == 0,
            "background print must cancel");
        print.resume();
        out.clear();
        print.start(req, false, owner, out::add);
        require(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && host.launches == 0,
            "unadmitted print must cancel");
        out.clear();
        print.start(req, true, null, out::add);
        require(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && host.launches == 0,
            "null owner print must cancel");

        // 3. Staging pause and staging timeout cancel cleanly without launching PrintManager
        ExecutorService asyncExec = Executors.newSingleThreadExecutor(r -> {
            Thread t = new Thread(r, "print-stage-test");
            t.setDaemon(true);
            return t;
        });
        try {
            CountDownLatch inspectStarted = new CountDownLatch(1);
            CountDownLatch inspectGate = new CountDownLatch(1);
            PdfPrint asyncPrint = new PdfPrint(host, cacheDir, main, asyncExec, file -> {
                inspectStarted.countDown();
                try { inspectGate.await(); } catch (InterruptedException ignored) { Thread.currentThread().interrupt(); }
                return 2;
            }, 50L);
            asyncPrint.resume();
            List<JSONObject> pausedOut = new ArrayList<>();
            asyncPrint.start(req, true, owner, pausedOut::add);
            require(inspectStarted.await(3, TimeUnit.SECONDS), "staging worker started");
            asyncPrint.pause(); // pause during STAGING cancels immediately
            require(pausedOut.size() == 1 && "cancelled".equals(pausedOut.get(0).optString("status")),
                "pause during STAGING must cancel: " + pausedOut);
            inspectGate.countDown();
            waitUntil(() -> countPdfFiles(cacheDir) == 0);
            main.drain();
            require(host.launches == 0, "cancelled staging must not open PrintManager");

            // Timeout during STAGING
            CountDownLatch timeoutStarted = new CountDownLatch(1);
            CountDownLatch timeoutGate = new CountDownLatch(1);
            PdfPrint timeoutPrint = new PdfPrint(host, cacheDir, main, asyncExec, file -> {
                timeoutStarted.countDown();
                try { timeoutGate.await(); } catch (InterruptedException ignored) { Thread.currentThread().interrupt(); }
                return 2;
            }, 50L);
            timeoutPrint.resume();
            List<JSONObject> timedOut = new ArrayList<>();
            timeoutPrint.start(req, true, owner, timedOut::add);
            require(timeoutStarted.await(3, TimeUnit.SECONDS), "timeout staging worker started");
            main.runDelayedNow();
            require(timedOut.size() == 1 && "failed".equals(timedOut.get(0).optString("status"))
                    && timedOut.get(0).optString("message").contains("Timed out"),
                "staging timeout must fail: " + timedOut);
            timeoutGate.countDown();
            waitUntil(() -> countPdfFiles(cacheDir) == 0);
            main.drain();
            require(host.launches == 0, "timed out staging must not open PrintManager");
        } finally {
            asyncExec.shutdownNow();
        }

        // 4. Valid PDF -> completed + exact bytes written + temp file deleted + single settlement
        out.clear();
        print.start(req, true, owner, out::add);
        main.drain();
        require(host.launches == 1 && "receipt.pdf".equals(host.lastJobTitle) && host.lastPageCount == 2 && countPdfFiles(cacheDir) == 1,
            "print job should be staged and launched");

        // Pause while PRESENTING does NOT cancel (system Print Spooler pauses host activity)
        print.pause();
        require(out.isEmpty() && !host.lastHandle.cancelCalled, "pause during PRESENTING must not cancel");
        print.resume();

        // Concurrent request while active is refused without disturbing active job
        List<JSONObject> concurrent = new ArrayList<>();
        print.start(req, true, owner, concurrent::add);
        require(concurrent.size() == 1 && "failed".equals(concurrent.get(0).optString("status")) && host.launches == 1,
            "concurrent print request must fail immediately");

        require(host.lastCallbacks.isActive(), "onLayout should succeed");
        ByteArrayOutputStream written = new ByteArrayOutputStream();
        require(host.lastCallbacks.onWrite(written, () -> false) == PdfPrint.WriteResult.COMPLETED, "onWrite should succeed");
        require(Arrays.equals(valid, written.toByteArray()), "written PDF bytes must match");
        host.lastHandle.submitted = true;
        host.lastCallbacks.onFinish(null);
        host.lastCallbacks.onFinish(null); // duplicate finish must not double-settle
        main.drain();
        require(out.size() == 1 && "completed".equals(out.get(0).optString("status")), "expected single completed settlement: " + out);
        require(countPdfFiles(cacheDir) == 0, "completed print must delete temp file");

        // 5. User cancels print dialog after preview write -> cancelled
        out.clear();
        print.start(req, true, owner, out::add);
        main.drain();
        require(host.lastCallbacks.isActive(), "layout");
        written.reset();
        require(host.lastCallbacks.onWrite(written, () -> false) == PdfPrint.WriteResult.COMPLETED, "preview write");
        host.lastHandle.cancelled = true;
        host.lastCallbacks.onFinish(null);
        main.drain();
        require(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")), "user dismiss must settle cancelled");
        require(countPdfFiles(cacheDir) == 0, "cancelled print must delete temp file");

        // 6. Write error -> failed
        out.clear();
        print.start(req, true, owner, out::add);
        main.drain();
        require(host.lastCallbacks.isActive(), "layout");
        OutputStream broken = new OutputStream() {
            @Override public void write(int b) throws IOException { throw new IOException("disk full"); }
            @Override public void write(byte[] b, int off, int len) throws IOException { throw new IOException("disk full"); }
        };
        require(host.lastCallbacks.onWrite(broken, () -> false) == PdfPrint.WriteResult.FAILED, "write failure");
        host.lastCallbacks.onFinish(PdfPrint.WriteResult.FAILED);
        main.drain();
        require(out.size() == 1 && "failed".equals(out.get(0).optString("status")), "write error must settle failed");
        require(countPdfFiles(cacheDir) == 0, "failed write must delete temp file");

        // 7. Owner loss cancels active print job, deletes temp file, and ignores late onFinish
        out.clear();
        print.start(req, true, owner, out::add);
        main.drain();
        FakePrintHandle activeHandle = host.lastHandle;
        PdfPrint.PrintCallbacks activeCallbacks = host.lastCallbacks;
        print.ownerLost(new Object()); // unrelated owner ignored
        require(out.isEmpty() && !activeHandle.cancelCalled, "unrelated owner must not cancel");
        print.ownerLost(owner);
        require(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")), "owner loss settles cancelled");
        require(activeHandle.cancelCalled && countPdfFiles(cacheDir) == 0, "owner loss cancels handle and deletes temp file");
        activeCallbacks.onFinish(null); // late callback ignored
        main.drain();
        require(out.size() == 1, "single settlement after owner loss");

        // 8. Dispose cancels handle and deletes temp file silently
        out.clear();
        print.start(req, true, owner, out::add);
        main.drain();
        FakePrintHandle disposeHandle = host.lastHandle;
        PdfPrint.PrintCallbacks disposeCallbacks = host.lastCallbacks;
        print.pause();
        print.dispose();
        require(disposeHandle.cancelCalled && countPdfFiles(cacheDir) == 0, "dispose cancels handle and deletes temp file");
        disposeCallbacks.onFinish(null);
        main.drain();
        require(out.isEmpty(), "dispose suppresses late settlements");
    }

    private static void testAndroidPrintHostBridge(File cacheDir) throws Exception {
        byte[] valid = "%PDF-1.4\n1 0 obj << >> endobj\n".getBytes(StandardCharsets.US_ASCII);
        PdfRenderer.reset();
        PdfRenderer.overridePageCount = 3;
        PrintManager manager = new PrintManager();
        Context ctx = new Context(manager);
        Handler main = new Handler();
        GofastrActivity fakeActivity = new GofastrActivity(ctx, main, cacheDir);
        PdfPrint print = new PdfPrint(fakeActivity);
        print.resume();

        List<JSONObject> outcomes = new ArrayList<>();
        print.start(printPayload("notes.pdf", "application/pdf", valid), true, new Object(), outcomes::add);
        drainUntil(main, () -> manager.lastAdapter != null);
        require("notes.pdf".equals(manager.lastJobName), "PrintManager.print called");

        // Drive real PrintDocumentAdapter callbacks
        PrintDocumentAdapter.LayoutResultCallback layoutCb = new PrintDocumentAdapter.LayoutResultCallback();
        manager.lastAdapter.onLayout(null, null, new CancellationSignal(), layoutCb, null);
        require(layoutCb.finished && "notes.pdf".equals(layoutCb.info.name) && layoutCb.info.pageCount == 3,
            "onLayoutFinished called with document name and verified page count");

        File outPdf = File.createTempFile("print-dest-", ".pdf", cacheDir);
        try (ParcelFileDescriptor dest = ParcelFileDescriptor.open(outPdf, ParcelFileDescriptor.MODE_READ_WRITE)) {
            PrintDocumentAdapter.WriteResultCallback writeCb = new PrintDocumentAdapter.WriteResultCallback();
            manager.lastAdapter.onWrite(new PageRange[]{PageRange.ALL_PAGES}, dest, new CancellationSignal(), writeCb);
            drainUntil(main, () -> writeCb.calls > 0);
            require(writeCb.calls == 1 && writeCb.finished && !writeCb.cancelled && writeCb.failed == null && dest.closed,
                "onWriteFinished called after destination closes");
        }
        require(Arrays.equals(valid, Files.readAllBytes(outPdf.toPath())), "PrintDocumentAdapter wrote exact PDF bytes");
        outPdf.delete();

        manager.lastJob.queued = true;
        manager.lastAdapter.onFinish();
        main.drain();
        fakeActivity.workers.shutdownNow();
        require(outcomes.size() == 1 && "completed".equals(outcomes.get(0).optString("status")),
            "AndroidPrintHost bridge should settle completed: " + outcomes);
        require(countPdfFiles(cacheDir) == 0, "AndroidPrintHost bridge cleaned up staged temp file");
    }

    private static JSONObject previewPayload(String fileName, String fileMime, int fileSize,
            String pdfName, String pdfMime, byte[] data) {
        JSONObject file = JSON.object("id", "att-1", "name", fileName, "mediaType", fileMime, "size", fileSize);
        JSONObject pdf = JSON.object("name", pdfName, "mediaType", pdfMime, "data", Base64.getEncoder().encodeToString(data));
        return JSON.object("file", file, "pdf", pdf);
    }

    private static final byte[] PDF = "%PDF-1.4\n%%EOF\n".getBytes(StandardCharsets.US_ASCII);

    private static void testPrintRetry(File cacheDir) throws Exception {
        try (AdapterFixture f = new AdapterFixture(cacheDir)) {
            CancellationSignal cancelled = new CancellationSignal();
            cancelled.canceled = true;
            require(f.layout(cancelled).cancelled, "cancelled layout must report cancellation");
            require(f.layout(new CancellationSignal()).finished, "layout retry must succeed");
            File output = new File(cacheDir, "destination");
            try (ParcelFileDescriptor dest = ParcelFileDescriptor.open(output, ParcelFileDescriptor.MODE_READ_WRITE)) {
                require(f.write(dest, cancelled).cancelled, "cancelled write must report cancellation");
            }
            require(f.layout(new CancellationSignal()).finished, "layout after cancelled write must succeed");
            try (ParcelFileDescriptor dest = ParcelFileDescriptor.open(output, ParcelFileDescriptor.MODE_READ_WRITE)) {
                require(f.write(dest, new CancellationSignal()).finished, "write retry must succeed");
            }
            require(Arrays.equals(PDF, Files.readAllBytes(output.toPath())), "retry must write the full PDF");
            f.manager.lastJob.queued = true;
            f.finish("completed");
        }
        try (AdapterFixture f = new AdapterFixture(cacheDir);
                ParcelFileDescriptor dest = ParcelFileDescriptor.open(new File(cacheDir, "destination"),
                    ParcelFileDescriptor.MODE_READ_WRITE)) {
            dest.failWrite = true;
            require(f.write(dest, new CancellationSignal()).failed != null, "first write must fail");
            require(f.layout(new CancellationSignal()).finished, "new layout must replace the failed pass");
            f.finish("cancelled");
        }
    }

    private static void testPrintDestination(File cacheDir) throws Exception {
        File output = new File(cacheDir, "destination");
        try (AdapterFixture f = new AdapterFixture(cacheDir);
                ParcelFileDescriptor dest = ParcelFileDescriptor.open(output, ParcelFileDescriptor.MODE_READ_WRITE)) {
            dest.entered = new CountDownLatch(1);
            dest.proceed = new CountDownLatch(1);
            CancellationSignal signal = new CancellationSignal();
            PrintDocumentAdapter.WriteResultCallback callback = new PrintDocumentAdapter.WriteResultCallback();
            CountDownLatch returned = new CountDownLatch(1);
            Thread caller = new Thread(() -> {
                f.adapter.onWrite(new PageRange[]{PageRange.ALL_PAGES}, dest, signal, callback);
                returned.countDown();
            });
            caller.start();
            try {
                require(dest.entered.await(3, TimeUnit.SECONDS), "destination was not reached");
                require(returned.await(1, TimeUnit.SECONDS), "onWrite blocked its caller on the destination");
                require(callback.calls == 0 && !dest.closed, "pending write must still own its destination");
                signal.canceled = true;
                f.print.ownerLost(f.owner);
                require(f.outcomes.size() == 1 && "cancelled".equals(f.outcomes.get(0).optString("status")),
                    "owner loss must settle while destination is blocked");
            } finally {
                dest.proceed.countDown();
                caller.join(5_000);
            }
            drainUntil(f.main, () -> callback.calls > 0);
            require(callback.calls == 1 && callback.cancelled && dest.closed, "cancelled write must close and report once");
            f.finish("cancelled");
        }
        for (boolean failClose : new boolean[]{false, true}) {
            try (AdapterFixture f = new AdapterFixture(cacheDir);
                    ParcelFileDescriptor dest = ParcelFileDescriptor.open(output, ParcelFileDescriptor.MODE_READ_WRITE)) {
                dest.failClose = failClose;
                dest.failWrite = !failClose;
                PrintDocumentAdapter.WriteResultCallback callback = new PrintDocumentAdapter.WriteResultCallback() {
                    @Override public void onWriteFailed(CharSequence error) {
                        require(dest.closed, "close destination before reporting failure");
                        super.onWriteFailed(error);
                    }
                    @Override public void onWriteFinished(PageRange[] pages) {
                        throw new AssertionError("write with failing destination reported success");
                    }
                };
                f.adapter.onWrite(new PageRange[]{PageRange.ALL_PAGES}, dest, new CancellationSignal(), callback);
                drainUntil(f.main, () -> callback.calls > 0);
                require(callback.calls == 1 && callback.failed != null, "write or close failure must report once");
                f.finish("failed");
            }
        }
    }

    private static void testSharedCache(File cacheDir) throws Exception {
        try (AdapterFixture f = new AdapterFixture(cacheDir)) {
            PdfPreview preview = new PdfPreview(f.activity,
                previewPayload("live.pdf", "application/pdf", PDF.length, "live.pdf", "application/pdf", PDF));
            preview.open();
            drainUntil(f.main, () -> preview.pageView().getVisibility() == View.VISIBLE);
            try {
                File stalePreview = File.createTempFile("pdf-preview-", ".pdf", cacheDir);
                File stalePrint = File.createTempFile("print-", ".pdf", cacheDir);
                new GofastrActivity(new Context(new PrintManager()), new Handler(), new File(cacheDir, "."));
                require(!stalePreview.exists() && !stalePrint.exists(), "startup should remove abandoned files");
                require(countPdfFiles(cacheDir) == 2, "startup must preserve the live preview and print files");
                File output = new File(cacheDir, "destination");
                try (ParcelFileDescriptor dest = ParcelFileDescriptor.open(output, ParcelFileDescriptor.MODE_READ_WRITE)) {
                    require(f.write(dest, new CancellationSignal()).finished, "activity A must still be able to write");
                }
                require(Arrays.equals(PDF, Files.readAllBytes(output.toPath())), "activity A's staged PDF must survive");
                f.manager.lastJob.queued = true;
                f.finish("completed");
            } finally {
                preview.dispose();
            }
            require(countPdfFiles(cacheDir) == 0, "owners should remove their files on release");
        }
    }

    private static void testRetiredPreview(File cacheDir) throws Exception {
        PdfRenderer.reset();
        PdfRenderer.ignoreRenderInterrupt = true;
        CountDownLatch entered = new CountDownLatch(1);
        CountDownLatch release = new CountDownLatch(1);
        PdfRenderer.onRenderStart = entered;
        PdfRenderer.renderGate = release;
        Handler main = new Handler();
        GofastrActivity activity = new GofastrActivity(new Context(null), main, cacheDir);
        JSONObject payload = previewPayload("slow.pdf", "application/pdf", PDF.length, "slow.pdf", "application/pdf", PDF);
        PdfPreview first = new PdfPreview(activity, payload);
        PdfPreview next = new PdfPreview(activity, payload);
        try {
            first.open();
            require(entered.await(3, TimeUnit.SECONDS), "first render did not start");
            main.runDelayedNow();
            require(!first.isOpen() && first.statusView().getText().contains("timed out"), "UI deadline should retire the first preview");
            next.open();
            require(next.isOpen(), "next preview should open while the worker drains");
            long deadline = System.nanoTime() + TimeUnit.MILLISECONDS.toNanos(500);
            while (PdfRenderer.createdCount == 1 && System.nanoTime() < deadline) Thread.sleep(5);
            require(PdfRenderer.createdCount == 1 && PdfRenderer.openPages == 1 && countPdfFiles(cacheDir) == 1,
                "second renderer started before the retired page returned");
            PdfPreview.cleanTempFiles(cacheDir);
            require(countPdfFiles(cacheDir) == 1, "retired native render still owns its file");
            next.close();
            next.open();
            release.countDown();
            drainUntil(main, () -> next.pageView().getVisibility() == View.VISIBLE);
            require(PdfRenderer.createdCount == 2 && PdfRenderer.activeRenderers == 1 && countPdfFiles(cacheDir) == 1,
                "second preview should start after the first renderer and staged file are released");
            require(first.pageView().bitmap == null, "retired render must not publish a bitmap");
        } finally {
            release.countDown();
            first.dispose();
            next.dispose();
        }
        waitUntil(() -> PdfRenderer.activeRenderers == 0 && countPdfFiles(cacheDir) == 0);
    }

    private static final class AdapterFixture implements AutoCloseable {
        final Handler main = new Handler();
        final PrintManager manager = new PrintManager();
        final GofastrActivity activity;
        final PdfPrint print;
        final PrintDocumentAdapter adapter;
        final Object owner = new Object();
        final List<JSONObject> outcomes = new ArrayList<>();

        AdapterFixture(File cacheDir) throws Exception {
            activity = new GofastrActivity(new Context(manager), main, cacheDir);
            print = new PdfPrint(activity);
            print.resume();
            print.start(printPayload("document.pdf", "application/pdf", PDF), true, owner, outcomes::add);
            drainUntil(main, () -> manager.lastAdapter != null);
            adapter = manager.lastAdapter;
        }

        PrintDocumentAdapter.LayoutResultCallback layout(CancellationSignal signal) {
            PrintDocumentAdapter.LayoutResultCallback callback = new PrintDocumentAdapter.LayoutResultCallback();
            adapter.onLayout(null, null, signal, callback, null);
            return callback;
        }

        PrintDocumentAdapter.WriteResultCallback write(ParcelFileDescriptor dest, CancellationSignal signal) throws Exception {
            PrintDocumentAdapter.WriteResultCallback callback = new PrintDocumentAdapter.WriteResultCallback();
            adapter.onWrite(new PageRange[]{PageRange.ALL_PAGES}, dest, signal, callback);
            drainUntil(main, () -> callback.calls > 0);
            require(callback.calls == 1, "each write must report once");
            return callback;
        }

        void finish(String status) throws Exception {
            adapter.onFinish();
            drainUntil(main, () -> !outcomes.isEmpty());
            require(outcomes.size() == 1 && status.equals(outcomes.get(0).optString("status")), "expected " + status + ", got " + outcomes);
        }

        @Override public void close() {
            print.dispose();
            activity.workers.shutdown();
        }
    }

    private static JSONObject printPayload(String name, String mime, byte[] data) {
        return JSON.object("pdf", JSON.object("name", name, "mediaType", mime, "data", Base64.getEncoder().encodeToString(data)));
    }

    private static int countPdfFiles(File dir) {
        File[] files = dir.listFiles((d, name) -> name.endsWith(".pdf"));
        return files == null ? 0 : files.length;
    }

    private static void drainUntil(Handler main, BooleanSupplier condition) throws Exception {
        long deadline = System.currentTimeMillis() + 5_000L;
        while (System.currentTimeMillis() < deadline) {
            main.drain();
            if (condition.getAsBoolean()) return;
            Thread.sleep(10);
        }
        main.drain();
        if (!condition.getAsBoolean()) throw new AssertionError("Timed out waiting for expected UI state");
    }

    private static void waitUntil(BooleanSupplier condition) throws Exception {
        long deadline = System.currentTimeMillis() + 5_000L;
        while (System.currentTimeMillis() < deadline) {
            if (condition.getAsBoolean()) return;
            Thread.sleep(10);
        }
        if (!condition.getAsBoolean()) throw new AssertionError("Timed out waiting for condition");
    }

    private static void require(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static final class TestUi implements PdfPreview.Ui {
        private final Context context;
        TestUi(Context context) { this.context = context; }
        @Override public LinearLayout column() { return new LinearLayout(context); }
        @Override public LinearLayout row() { return new LinearLayout(context); }
        @Override public TextView text(String value, int size) { TextView t = new TextView(context); t.setText(value); return t; }
        @Override public Button button(String label, String id, View.OnClickListener listener) {
            Button b = new Button(context); b.setText(label); b.setOnClickListener(listener); return b;
        }
        @Override public void identify(View view, String id) { view.tag = id; }
        @Override public int dp(int size) { return size; }
        @Override public void styleStatus(TextView view) {}
        @Override public void styleControl(Button button) {}
    }

    private static final class FakePrintHandle implements PdfPrint.PrintHandle {
        boolean cancelCalled;
        boolean cancelled;
        boolean failed;
        boolean submitted;
        @Override public void cancel() { cancelCalled = true; cancelled = true; }
        @Override public boolean isCancelled() { return cancelled; }
        @Override public boolean isFailed() { return failed; }
        @Override public boolean isSubmitted() { return submitted; }
    }

    private static final class FakePrintHost implements PdfPrint.PrintHost {
        boolean available = true;
        int launches;
        String lastJobTitle;
        String lastDocName;
        int lastPageCount;
        PdfPrint.PrintCallbacks lastCallbacks;
        FakePrintHandle lastHandle;

        @Override public boolean isAvailable() { return available; }

        @Override public PdfPrint.PrintHandle print(String jobTitle, String documentName, int pageCount, PdfPrint.PrintCallbacks callbacks) {
            launches++;
            lastJobTitle = jobTitle;
            lastDocName = documentName;
            lastPageCount = pageCount;
            lastCallbacks = callbacks;
            lastHandle = new FakePrintHandle();
            return lastHandle;
        }
    }
}
