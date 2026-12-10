package dev.gofastr.nativeui;

import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Color;
import android.graphics.Matrix;
import android.graphics.Paint;
import android.graphics.Rect;
import android.graphics.pdf.PdfDocument;
import android.media.ExifInterface;
import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.util.List;
import java.util.function.BooleanSupplier;

/** Normalizes camera JPEGs and streams a PDF without exposing any source metadata or path. */
final class DocumentScanPdf {
    private static final int MAX_CAMERA_BYTES = 16 << 20;
    private static final int MAX_EDGE = 1280;
    private static final int PDF_EDGE = 792;

    private DocumentScanPdf() {}

    static Bitmap readPage(File capture) throws IOException {
        if (capture == null || capture.length() > MAX_CAMERA_BYTES) throw new IOException("Camera image exceeds byte limit");
        byte[] bytes = Bounded.read(new FileInputStream(capture), MAX_CAMERA_BYTES, "Camera image exceeds byte limit");
        BitmapFactory.Options bounds = new BitmapFactory.Options();
        bounds.inJustDecodeBounds = true;
        BitmapFactory.decodeByteArray(bytes, 0, bytes.length, bounds);
        if (!"image/jpeg".equals(bounds.outMimeType) || bounds.outWidth < 1 || bounds.outHeight < 1
                || (long) bounds.outWidth * bounds.outHeight > 100_000_000L) throw new IOException("Invalid camera JPEG");

        Matrix orientation = orientation(bytes);
        BitmapFactory.Options options = new BitmapFactory.Options();
        options.inPreferredConfig = Bitmap.Config.RGB_565;
        options.inSampleSize = 1;
        int edge = Math.max(bounds.outWidth, bounds.outHeight);
        while (edge > (long) MAX_EDGE * options.inSampleSize) options.inSampleSize *= 2;
        Bitmap decoded = BitmapFactory.decodeByteArray(bytes, 0, bytes.length, options);
        if (decoded == null) throw new IOException("Invalid camera JPEG");
        Bitmap page = null;
        try {
            if (Math.max(decoded.getWidth(), decoded.getHeight()) > MAX_EDGE) throw new IOException("Camera decode exceeds page limit");
            page = Bitmap.createBitmap(decoded, 0, 0, decoded.getWidth(), decoded.getHeight(), orientation, true);
            return page;
        } finally {
            if (page != decoded) decoded.recycle();
        }
    }

    private static Matrix orientation(byte[] bytes) {
        Matrix matrix = new Matrix();
        try {
            ExifInterface exif = new ExifInterface(new ByteArrayInputStream(bytes));
            switch (exif.getAttributeInt(ExifInterface.TAG_ORIENTATION, ExifInterface.ORIENTATION_NORMAL)) {
                case ExifInterface.ORIENTATION_FLIP_HORIZONTAL: matrix.setScale(-1, 1); break;
                case ExifInterface.ORIENTATION_ROTATE_180: matrix.setRotate(180); break;
                case ExifInterface.ORIENTATION_FLIP_VERTICAL: matrix.setScale(1, -1); break;
                case ExifInterface.ORIENTATION_TRANSPOSE: matrix.setRotate(90); matrix.postScale(-1, 1); break;
                case ExifInterface.ORIENTATION_ROTATE_90: matrix.setRotate(90); break;
                case ExifInterface.ORIENTATION_TRANSVERSE: matrix.setRotate(270); matrix.postScale(-1, 1); break;
                case ExifInterface.ORIENTATION_ROTATE_270: matrix.setRotate(270); break;
            }
        } catch (IOException ignored) {}
        return matrix;
    }

    static void write(List<Bitmap> pages, StreamFiles.Bridge bridge, String id, String cache,
                      int maxBytes, BooleanSupplier cancelled) throws Exception {
        checkCancelled(cancelled);
        if (pages == null || pages.isEmpty()) throw new IOException("No scanned pages");
        int chunkSize = bridge.chunkSize();
        if (chunkSize < 1) throw new IOException("Invalid bridge chunk size");
        PdfDocument pdf = new PdfDocument();
        try {
            Paint paint = new Paint(Paint.FILTER_BITMAP_FLAG);
            int number = 0;
            for (Bitmap bitmap : pages) {
                checkCancelled(cancelled);
                if (bitmap == null || bitmap.getWidth() < 1 || bitmap.getHeight() < 1) throw new IOException("Invalid scanned page");
                int edge = Math.max(bitmap.getWidth(), bitmap.getHeight());
                int width = Math.max(1, PDF_EDGE * bitmap.getWidth() / edge);
                int height = Math.max(1, PDF_EDGE * bitmap.getHeight() / edge);
                PdfDocument.Page page = pdf.startPage(new PdfDocument.PageInfo.Builder(width, height, ++number).create());
                try {
                    page.getCanvas().drawColor(Color.WHITE);
                    page.getCanvas().drawBitmap(bitmap, null, new Rect(0, 0, width, height), paint);
                } finally { pdf.finishPage(page); }
            }
            checkCancelled(cancelled);
            bridge.beginImport(id, cache, "scan.pdf", "application/pdf");
            class ImportOutput extends OutputStream {
                final byte[] buffer = new byte[chunkSize];
                int remaining = maxBytes;
                IOException failure;

                @Override public void write(int value) throws IOException {
                    buffer[0] = (byte) value;
                    submit(1);
                }

                @Override public void write(byte[] bytes, int offset, int count) throws IOException {
                    while (count > 0) {
                        int chunk = Math.min(count, buffer.length);
                        System.arraycopy(bytes, offset, buffer, 0, chunk);
                        submit(chunk);
                        offset += chunk;
                        count -= chunk;
                    }
                }

                private void submit(int count) throws IOException {
                    if (failure != null) throw failure;
                    try {
                        checkCancelled(cancelled);
                        if (count > remaining) throw new IOException("Scanned PDF exceeds byte limit");
                        bridge.writeImport(id, buffer, count);
                    } catch (Exception e) {
                        failure = new IOException("Scanned PDF could not be imported", e);
                        throw failure;
                    }
                    remaining -= count;
                }
            }
            ImportOutput output = new ImportOutput();
            pdf.writeTo(output);
            // Android PDF implementations can consume an exception from the output stream.
            if (output.failure != null) throw output.failure;
            if (output.remaining == maxBytes) throw new IOException("Empty scanned PDF");
            checkCancelled(cancelled);
            bridge.finishImport(id);
        } finally { pdf.close(); }
    }

    private static void checkCancelled(BooleanSupplier cancelled) throws IOException {
        if (cancelled.getAsBoolean()) throw new IOException("Scan cancelled");
    }
}
