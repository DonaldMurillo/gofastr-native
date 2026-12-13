package dev.gofastr.nativeui;

import android.content.ContentResolver;
import android.content.res.AssetFileDescriptor;
import android.database.Cursor;
import android.net.Uri;
import android.os.CancellationSignal;
import android.os.OperationCanceledException;
import android.os.ParcelFileDescriptor;
import android.provider.DocumentsContract;
import android.provider.OpenableColumns;
import java.io.Closeable;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;

/** Copies one selected SAF document on a worker. The URI stays in this adapter. */
public final class StreamFiles {
    public interface Bridge {
        int chunkSize();
        void beginImport(String id, String directory, String name, String mediaType) throws Exception;
        void writeImport(String id, byte[] bytes, int count) throws Exception;
        void finishImport(String id) throws Exception;
        default void finishMultiImport(String id) throws Exception {
            throw new UnsupportedOperationException("Multi-file import is unavailable");
        }
        int readExport(String id, byte[] bytes) throws Exception;
        void cancel(String id);
        void release(String id);
        default boolean supportsStreamShare() { return false; }
        default int openShare(String id) throws Exception {
            throw new UnsupportedOperationException("Streamed file sharing is unavailable");
        }
        default String shareFileName(String id, int index) throws Exception {
            throw new UnsupportedOperationException("Streamed file sharing is unavailable");
        }
        default String shareFileMediaType(String id, int index) throws Exception {
            throw new UnsupportedOperationException("Streamed file sharing is unavailable");
        }
        default long shareFileSize(String id, int index) throws Exception {
            throw new UnsupportedOperationException("Streamed file sharing is unavailable");
        }
        default int readShareChunk(String id, int index, byte[] bytes) throws Exception {
            throw new UnsupportedOperationException("Streamed file sharing is unavailable");
        }
        default void checkShareActive(String id) throws Exception {
            throw new UnsupportedOperationException("Streamed file sharing is unavailable");
        }
        default void closeShare(String id) {}
    }

    private final Bridge bridge;
    private final String id;
    private final CancellationSignal signal = new CancellationSignal();
    private Closeable active;
    private volatile boolean cancelled;
    private boolean completed;

    StreamFiles(Bridge bridge, String id) {
        this.bridge = bridge;
        this.id = id;
    }

    void cancel(java.util.concurrent.Executor cleanup) {
        Closeable opened;
        synchronized (this) {
            if (cancelled || completed) return;
            cancelled = true;
            opened = active;
        }
        bridge.cancel(id);
        cleanup.execute(() -> {
            if (opened == null) signal.cancel();
            else close(opened);
        });
    }

    private void checkCancelled() {
        if (cancelled) throw new OperationCanceledException();
    }

    private synchronized void track(Closeable opened) {
        checkCancelled();
        active = opened;
    }

    private synchronized void complete() {
        checkCancelled();
        completed = true;
    }

    private static void close(Closeable opened) {
        try { opened.close(); } catch (IOException ignored) {}
    }

    String transfer(ContentResolver resolver, Uri uri, String directory, boolean exporting) {
        String status;
        try {
            if (exporting) exportFile(resolver, uri);
            else importFile(resolver, uri, directory);
            complete();
            return "completed";
        } catch (Exception error) {
            status = cancelled || error instanceof OperationCanceledException ? "cancelled"
                : error instanceof SecurityException ? "denied" : "failed";
        }
        if (exporting) {
            // ACTION_CREATE_DOCUMENT supplies a new document. A provider can
            // refuse deletion, in which case a partial document may remain.
            boolean deleted = false;
            try {
                deleted = DocumentsContract.deleteDocument(resolver, uri);
            } catch (Exception ignored) {}
            if (!deleted && !status.equals("denied")) return "failed";
        }
        return status;
    }

    private void importFile(ContentResolver resolver, Uri uri, String directory) throws Exception {
        checkCancelled();
        String name = null;
        try (Cursor cursor = resolver.query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null, signal)) {
            if (cursor != null && cursor.moveToFirst()) name = cursor.getString(0);
        }
        String type = resolver.getType(uri);
        bridge.beginImport(id, directory, name == null || name.isEmpty() ? "document" : name,
            type == null ? "application/octet-stream" : type);
        AssetFileDescriptor asset = resolver.openAssetFileDescriptor(uri, "r", signal);
        if (asset == null) throw new IOException("No provider input");
        try {
            try (InputStream input = asset.createInputStream()) {
                track(input);
                byte[] bytes = new byte[bridge.chunkSize()];
                long remaining = asset.getDeclaredLength();
                boolean sized = remaining != AssetFileDescriptor.UNKNOWN_LENGTH;
                int count;
                while ((count = input.read(bytes)) != -1) {
                    checkCancelled();
                    if (count == 0) throw new IOException("Provider made no progress");
                    bridge.writeImport(id, bytes, count);
                    if (sized) remaining -= count;
                }
                if (sized && remaining != 0) throw new IOException("Provider input length changed");
                asset.getParcelFileDescriptor().checkError();
            }
        } finally {
            asset.close();
        }
        bridge.finishImport(id);
    }

    private void exportFile(ContentResolver resolver, Uri uri) throws Exception {
        checkCancelled();
        ParcelFileDescriptor descriptor = resolver.openFileDescriptor(uri, "w", signal);
        if (descriptor == null) throw new IOException("No provider output");
        try (OutputStream output = new ParcelFileDescriptor.AutoCloseOutputStream(descriptor)) {
            try {
                track(() -> descriptor.closeWithError("Transfer cancelled"));
                byte[] bytes = new byte[bridge.chunkSize()];
                for (;;) {
                    checkCancelled();
                    int count = bridge.readExport(id, bytes);
                    if (count == 0) break;
                    output.write(bytes, 0, count);
                }
                checkCancelled();
                descriptor.checkError();
            } catch (Exception error) {
                try { descriptor.closeWithError("Transfer failed"); } catch (IOException ignored) {}
                throw error;
            }
        }
    }
}
