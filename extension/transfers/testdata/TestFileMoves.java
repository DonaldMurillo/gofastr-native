package dev.gofastr.nativeui;

import java.io.File;
import java.io.IOException;
import java.nio.file.FileSystemException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;

// Both JVM fixtures emulate Android's atomic rename on the host filesystem.
public final class TestFileMoves {
    public static void replace(Path source, Path target) throws IOException {
        for (long delay = 1; ; delay *= 2) {
            try {
                Files.move(source, target, StandardCopyOption.ATOMIC_MOVE, StandardCopyOption.REPLACE_EXISTING);
                return;
            } catch (FileSystemException e) {
                // The Windows provider reports sharing violations as plain
                // FileSystemException with a localized message. Propagate
                // specific errors such as AccessDeniedException immediately.
                if (File.separatorChar != '\\' || e.getClass() != FileSystemException.class || delay > 64) {
                    throw e;
                }
                try {
                    Thread.sleep(delay);
                } catch (InterruptedException interrupted) {
                    Thread.currentThread().interrupt();
                    throw e;
                }
            }
        }
    }
}
