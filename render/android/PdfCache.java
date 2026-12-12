package dev.gofastr.nativeui;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.util.HashSet;
import java.util.Set;

/** Tracks PDF files owned by activities and workers in this app process. */
final class PdfCache {
    private static final Set<File> LIVE = new HashSet<>();

    private PdfCache() {}

    static File stage(File cacheDir, String prefix, byte[] bytes) throws IOException {
        if (cacheDir == null) throw new IOException("No cache directory");
        File file;
        synchronized (LIVE) {
            file = File.createTempFile(prefix, ".pdf", cacheDir.getCanonicalFile());
            LIVE.add(file);
        }
        boolean staged = false;
        try {
            try (FileOutputStream output = new FileOutputStream(file)) {
                output.write(bytes);
            }
            staged = true;
            return file;
        } finally {
            if (!staged) release(file);
        }
    }

    static void release(File file) {
        synchronized (LIVE) {
            LIVE.remove(file);
            file.delete();
        }
    }

    static void clean(File cacheDir, String prefix) {
        if (cacheDir == null) return;
        try {
            File directory = cacheDir.getCanonicalFile();
            synchronized (LIVE) {
                File[] files = directory.listFiles((dir, name) -> name.startsWith(prefix) && name.endsWith(".pdf"));
                if (files == null) return;
                for (File file : files) {
                    if (!LIVE.contains(file) && file.isFile()) file.delete();
                }
            }
        } catch (IOException ignored) {
            // The cache path is unavailable. A later activity can retry the sweep.
        }
    }
}
