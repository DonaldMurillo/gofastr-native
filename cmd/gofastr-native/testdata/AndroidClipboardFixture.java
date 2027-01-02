import java.awt.Color;
import java.awt.Graphics2D;
import java.awt.image.BufferedImage;
import java.io.ByteArrayInputStream;
import java.io.FileInputStream;
import java.nio.file.Files;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.Map;
import java.util.Queue;
import java.util.UUID;
import java.util.concurrent.CompletableFuture;
import javax.imageio.ImageIO;

public class AndroidClipboardFixture {
    public static void main(String[] args) throws Exception {
        new AndroidClipboardFixture().runAll();
    }

    private boolean foreground, destroyed, navigationPending;
    private volatile long clipboardGeneration;
    private boolean finishing;
    private Object presentation;
    private Frame current = new Frame();
    private final Thread mainThread = Thread.currentThread();

    private boolean isFinishing() {
        check(Thread.currentThread() == mainThread, "worker checked activity state");
        return finishing;
    }

    private void runAll() throws Exception {
        File cacheRoot = Files.createTempDirectory("android-clipboard-fixture").toFile();
        try {
            checkTextClipboard(cacheRoot);
            checkImageClipboard(cacheRoot);
        } finally {
            deleteTree(cacheRoot);
        }
    }

    private static JSONObject performSync(ClipboardAccess clipboard, JSONObject request, ClipboardAccess.Owner owner) {
        JSONObject[] box = new JSONObject[1];
        clipboard.perform(request, owner, value -> {
            check(box[0] == null, "clipboard callback fired more than once");
            box[0] = value;
        });
        check(box[0] != null, "clipboard callback did not fire");
        return box[0];
    }

    private void checkTextClipboard(File cacheRoot) {
        ClipboardManager manager = new ClipboardManager();
        ContentResolver resolver = new ContentResolver(cacheRoot);
        Context context = new Context(manager, resolver, cacheRoot);
        ClipboardAccess clipboard = new ClipboardAccess(context, Runnable::run, Runnable::run);
        JSONObject read = JSON.object("operation", "read");
        check(ClipboardAccess.isRead(JSON.object("clipboard", read)), "read dispatch");
        check(ClipboardAccess.isRead(JSON.object("clipboard", JSON.object("operation", "read-image"))), "read-image dispatch");
        check(ClipboardAccess.isRead(JSON.object("clipboard", JSON.object("operation", "read-files"))), "read-files dispatch");
        check(!ClipboardAccess.isRead(JSON.object("clipboard", JSON.object("operation", "write-image"))), "write-image is not a read");
        check(!ClipboardAccess.isRead(JSON.object("clipboard", JSON.object("operation", "write-files"))), "write-files is not a read");
        check(ClipboardAccess.requiresOwner(JSON.object("clipboard", read)), "read requires owner");
        check(ClipboardAccess.requiresOwner(JSON.object("clipboard", JSON.object("operation", "read-image"))), "read-image requires owner");
        check(ClipboardAccess.requiresOwner(JSON.object("clipboard", JSON.object("operation", "write-image"))), "write-image requires owner");
        check(ClipboardAccess.requiresOwner(JSON.object("clipboard", JSON.object("operation", "read-files"))), "read-files requires owner");
        check(ClipboardAccess.requiresOwner(JSON.object("clipboard", JSON.object("operation", "write-files"))), "write-files requires owner");
        check(!ClipboardAccess.requiresOwner(JSON.object("clipboard", JSON.object("text", ""))), "legacy write does not require owner");
        check(!ClipboardAccess.isRead(JSON.object("clipboard", JSON.object("text", ""))), "legacy write dispatch");
        check(clipboard.operations().equals(List.of("read", "write", "read-image", "write-image", "read-files", "write-files")), "discovery");
        check(manager.reads == 0 && manager.writes == 0, "discovery touched contents");
        ClipboardAccess unavailable = new ClipboardAccess(new Context(null, resolver, cacheRoot), Runnable::run, Runnable::run);
        check(unavailable.operations().isEmpty(), "missing manager advertised support");
        expect(performSync(unavailable, read, new ClipboardAccess.Owner(() -> true, () -> true)), "unsupported", null);

        String sample = "caf\u00e9\n\ud83d\ude03";
        manager.clip = ClipData.newPlainText("", sample);
        expect(performSync(clipboard, read, null), "cancelled", null);
        Frame source = current;
        ClipboardAccess.Owner background = clipboardOwner(source);
        foreground = true;
        expect(performSync(clipboard, read, background), "cancelled", null);
        source.shown.focused = false;
        ClipboardAccess.Owner unfocused = clipboardOwner(source);
        source.shown.focused = true;
        expect(performSync(clipboard, read, unfocused), "cancelled", null);
        ClipboardAccess.Owner focusLost = clipboardOwner(source);
        clipboardGeneration++;
        expect(performSync(clipboard, read, focusLost), "cancelled", null);
        ClipboardAccess.Owner screenChanged = clipboardOwner(source);
        current = new Frame();
        expect(performSync(clipboard, read, screenChanged), "cancelled", null);
        current = source;
        ClipboardAccess.Owner instanceChanged = clipboardOwner(source);
        source.instance = "reopened";
        expect(performSync(clipboard, read, instanceChanged), "cancelled", null);
        ClipboardAccess.Owner covered = clipboardOwner(source);
        presentation = new Object();
        expect(performSync(clipboard, read, covered), "cancelled", null);
        presentation = null;
        check(manager.reads == 0, "an unowned action opened the clipboard");

        ClipboardAccess.Owner owner = clipboardOwner(source);
        expect(performSync(clipboard, read, owner), "completed", sample);
        check(manager.reads == 1, "read did not fetch exactly one clip");
        manager.onRead = () -> clipboardGeneration++;
        expect(performSync(clipboard, read, owner), "cancelled", null);
        manager.onRead = () -> {};
        check(manager.reads == 2, "loss of focus caused a retry");

        owner = clipboardOwner(source);
        expect(performSync(clipboard, read, owner), "completed", sample);
        verifyClip(clipboard, manager, owner, null, "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(true), "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(false, new ClipData.Item("disguised")), "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(true, new ClipData.Item("first"), new ClipData.Item("second")), "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(true, new ClipData.Item("external", Uri.content("dev.test.transfers", "a/b.txt"), null)), "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(true, new ClipData.Item("intent", null, new Object())), "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(true, new ClipData.Item((CharSequence) null)), "failed", null);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", ""), "completed", "");
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", "contains\0NUL"), "failed", null);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", "\ud800broken"), "failed", null);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", "\udc00"), "failed", null);
        int max = 64 << 10;
        String boundary = "\ud83d\ude03".repeat(max / 4);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", boundary), "completed", boundary);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", boundary + "x"), "failed", null);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", new OversizedText()), "failed", null);
        manager.onRead = () -> { throw new SecurityException("private clipboard data"); };
        expect(performSync(clipboard, read, owner), "denied", null);
        manager.onRead = () -> { throw new IllegalStateException("private clipboard data"); };
        expect(performSync(clipboard, read, owner), "failed", null);
        manager.onRead = () -> {};

        int reads = manager.reads;
        expect(performSync(clipboard, JSON.object("operation", "unknown-op"), owner), "unsupported", null);
        check(manager.writes == 0 && manager.clears == 0, "unknown operation wrote to clipboard");
        expect(performSync(clipboard, JSON.object("text", "legacy copy"), null), "completed", null);
        check(manager.clip.getItemAt(0).getText().equals("legacy copy"), "legacy write");
        expect(performSync(clipboard, JSON.object("operation", "write", "text", "explicit copy"), null), "completed", null);
        check(manager.clip.getItemAt(0).getText().equals("explicit copy"), "explicit write");
        Build.VERSION.SDK_INT = 28;
        expect(performSync(clipboard, JSON.object("operation", "write", "text", ""), null), "completed", null);
        check(manager.clip == null && manager.clears == 1, "clear on API 28");
        Build.VERSION.SDK_INT = 24;
        expect(performSync(clipboard, JSON.object("text", ""), null), "completed", null);
        check(manager.clip.getItemAt(0).getText().equals("") && manager.clears == 1, "clear on API 24");
        check(manager.reads == reads, "write, clear or unsupported operation read the clipboard");
    }

    private void checkImageClipboard(File cacheRoot) throws Exception {
        ClipboardManager manager = new ClipboardManager();
        ContentResolver resolver = new ContentResolver(cacheRoot);
        Context context = new Context(manager, resolver, cacheRoot);
        ClipboardAccess clipboard = new ClipboardAccess(context, Runnable::run, Runnable::run);
        foreground = true;
        Frame source = current;
        ClipboardAccess.Owner owner = clipboardOwner(source);

        byte[] png1 = encodePNG(4, 3, new Color(20, 120, 220));
        byte[] png2 = encodePNG(6, 5, new Color(200, 50, 90));
        JSONObject write1 = imageWriteRequest("image/png", Base64.encodeToString(png1, Base64.NO_WRAP));
        JSONObject write2 = imageWriteRequest("image/png", Base64.encodeToString(png2, Base64.NO_WRAP));
        JSONObject readImage = JSON.object("operation", "read-image");

        // Missing manager -> unsupported.
        ClipboardAccess unavailable = new ClipboardAccess(new Context(null, resolver, cacheRoot), Runnable::run, Runnable::run);
        expectImage(performSync(unavailable, write1, owner), "unsupported", null);
        expectImage(performSync(unavailable, readImage, owner), "unsupported", null);

        // Background / non-owner -> cancelled without touching clipboard or creating files.
        expectImage(performSync(clipboard, write1, null), "cancelled", null);
        expectImage(performSync(clipboard, readImage, null), "cancelled", null);
        foreground = false;
        ClipboardAccess.Owner bgOwner = clipboardOwner(source);
        foreground = true;
        expectImage(performSync(clipboard, write1, bgOwner), "cancelled", null);
        expectImage(performSync(clipboard, readImage, bgOwner), "cancelled", null);
        check(manager.writes == 0 && manager.reads == 0 && countFiles(cacheRoot) == 0, "unowned image ops touched clipboard or disk");

        // Invalid write-image requests -> failed without touching clipboard or creating files.
        byte[] badCRC = png1.clone();
        badCRC[badCRC.length - 1] ^= 1;
        byte[] padded = new byte[png1.length + 3];
        System.arraycopy(png1, 0, padded, 0, png1.length);
        padded[png1.length] = 7;
        byte[] truncated = Arrays.copyOf(png1, png1.length - 12);
        byte[] apng = injectChunkBeforeIDAT(png1, "acTL", new byte[]{0, 0, 0, 2, 0, 0, 0, 0});
        byte[] tooWide = encodePNG(2049, 1, Color.RED);
        byte[] tooTall = encodePNG(1, 2049, Color.BLUE);
        byte[] oversizedPNG = oversizedUncompressedPNG();
        check(oversizedPNG.length > (1 << 20), "oversized PNG fixture must exceed 1 MiB");

        for (JSONObject bad : new JSONObject[]{
            JSON.object("operation", "write-image"),
            imageWriteRequest("image/jpeg", Base64.encodeToString(png1, Base64.NO_WRAP)),
            imageWriteRequest("image/png", ""),
            imageWriteRequest("image/png", "!!!not-base64!!!"),
            imageWriteRequest("image/png", Base64.encodeToString("not a png".getBytes(StandardCharsets.UTF_8), Base64.NO_WRAP)),
            imageWriteRequest("image/png", Base64.encodeToString(badCRC, Base64.NO_WRAP)),
            imageWriteRequest("image/png", Base64.encodeToString(padded, Base64.NO_WRAP)),
            imageWriteRequest("image/png", Base64.encodeToString(truncated, Base64.NO_WRAP)),
            imageWriteRequest("image/png", Base64.encodeToString(apng, Base64.NO_WRAP)),
            imageWriteRequest("image/png", Base64.encodeToString(tooWide, Base64.NO_WRAP)),
            imageWriteRequest("image/png", Base64.encodeToString(tooTall, Base64.NO_WRAP)),
            imageWriteRequest("image/png", Base64.encodeToString(oversizedPNG, Base64.NO_WRAP)),
        }) {
            expectImage(performSync(clipboard, bad, owner), "failed", null);
        }
        check(manager.writes == 0 && countFiles(cacheRoot) == 0, "invalid write-image touched clipboard or disk");

        // Valid write-image stages via TransferProvider content:// URI and round-trips through read-image.
        expectImage(performSync(clipboard, write1, owner), "completed", null);
        check(manager.writes == 1 && manager.clip != null && manager.clip.getItemCount() == 1, "write-image did not set primary clip");
        Uri uri1 = manager.clip.getItemAt(0).getUri();
        check(uri1 != null && "content".equals(uri1.getScheme()) && uri1.toString().startsWith("content://dev.test.transfers/"), "staged URI must use TransferProvider content://");
        check(manager.clip.getDescription().hasMimeType("image/png"), "clip description must advertise image/png");
        check(countFiles(cacheRoot) == 1, "expected exactly one staged file");
        File staged1 = resolver.fileFor(uri1);
        check(staged1 != null && staged1.exists(), "staged file missing");

        // Round-trip read-image reads exact PNG bytes back.
        expectImage(performSync(clipboard, readImage, owner), "completed", png1);

        // Overwriting with second PNG replaces clipboard and deletes + revokes previous staged file.
        expectImage(performSync(clipboard, write2, owner), "completed", null);
        Uri uri2 = manager.clip.getItemAt(0).getUri();
        check(!uri1.equals(uri2), "overwrite must use a fresh transfer URI");
        check(!staged1.exists(), "previous staged PNG was not deleted on overwrite");
        check(context.revokedUris.contains(uri1), "previous staged URI permission was not revoked");
        check(countFiles(cacheRoot) == 1, "cache grew beyond one staged file");
        File staged2 = resolver.fileFor(uri2);
        check(staged2 != null && staged2.exists(), "second staged file missing");
        expectImage(performSync(clipboard, readImage, owner), "completed", png2);

        // Text write deletes staged image; clear deletes staged image too.
        expect(performSync(clipboard, JSON.object("operation", "write", "text", "plain"), null), "completed", null);
        check(!staged2.exists() && countFiles(cacheRoot) == 0, "text write did not delete staged PNG");

        expectImage(performSync(clipboard, write1, owner), "completed", null);
        File staged3 = resolver.fileFor(manager.clip.getItemAt(0).getUri());
        check(staged3 != null && staged3.exists(), "third staged file missing");
        Build.VERSION.SDK_INT = 28;
        expect(performSync(clipboard, JSON.object("operation", "write", "text", ""), null), "completed", null);
        check(!staged3.exists() && countFiles(cacheRoot) == 0, "clipboard clear did not delete staged PNG");

        // SecurityException / RuntimeException on setPrimaryClip cleans up staged candidate and never leaks message.
        manager.onWrite = () -> { throw new SecurityException("private clipboard data"); };
        expectImage(performSync(clipboard, write1, owner), "denied", null);
        check(countFiles(cacheRoot) == 0, "failed SecurityException write left staged file");
        manager.onWrite = () -> { throw new IllegalStateException("private clipboard data"); };
        expectImage(performSync(clipboard, write1, owner), "failed", null);
        check(countFiles(cacheRoot) == 0, "failed RuntimeException write left staged file");
        manager.onWrite = () -> {};

        // Focus lost during async worker stage cancels write-image and cleans up candidate file without touching clipboard.
        Queue<Runnable> workerQueue = new ArrayDeque<>();
        Queue<Runnable> mainQueue = new ArrayDeque<>();
        ClipboardAccess asyncClipboard = new ClipboardAccess(context, workerQueue::add, mainQueue::add);
        int writesBefore = manager.writes;
        ClipboardAccess.Owner asyncOwner = clipboardOwner(source);
        JSONObject[] asyncOut = new JSONObject[1];
        asyncClipboard.perform(write1, asyncOwner, value -> asyncOut[0] = value);
        check(workerQueue.size() == 1, "write-image did not enqueue worker");
        workerQueue.poll().run();
        check(countFiles(cacheRoot) == 1 && mainQueue.size() == 1, "worker did not stage candidate and post to main");
        clipboardGeneration++; // Focus lost before main applies clip!
        mainQueue.poll().run();
        expectImage(asyncOut[0], "cancelled", null);
        check(manager.writes == writesBefore && countFiles(cacheRoot) == 0, "cancelled async write touched clipboard or leaked staged file");

        // Fresh owner for read-image checks.
        owner = clipboardOwner(source);

        // Empty / non-image / multi-item / intent / non-content URI clips -> unsupported.
        for (ClipData nonImage : new ClipData[]{
            null,
            new ClipData(new String[]{"image/png"}),
            ClipData.newPlainText("", "just text"),
            new ClipData(new String[]{"image/png"}, new ClipData.Item(null, Uri.file("/etc/passwd"), null)),
            new ClipData(new String[]{"image/png"}, new ClipData.Item(null, Uri.content("dev.ext", "x"), new Object())),
            new ClipData(new String[]{"image/png"}, new ClipData.Item(null, Uri.content("dev.ext", "1"), null), new ClipData.Item(null, Uri.content("dev.ext", "2"), null)),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item(null, resolver.register("text/plain", "hello".getBytes(StandardCharsets.UTF_8)), null)),
            new ClipData(new String[]{"application/pdf"}, new ClipData.Item(null, resolver.register("application/pdf", "%PDF-1.4".getBytes(StandardCharsets.UTF_8)), null)),
            new ClipData(new String[]{"image/gif"}, new ClipData.Item(null, resolver.register("image/gif", "GIF89a......".getBytes(StandardCharsets.US_ASCII)), null)),
            new ClipData(new String[]{"image/*"}, new ClipData.Item(null, resolver.register(null, "GIF89a......".getBytes(StandardCharsets.US_ASCII)), null)),
            new ClipData(new String[]{"image/*"}, new ClipData.Item(null, resolver.register(null, "not an image".getBytes(StandardCharsets.UTF_8)), null)),
        }) {
            manager.clip = nonImage;
            expectImage(performSync(clipboard, readImage, owner), "unsupported", null);
        }

        // Animated PNG and Animated WebP -> unsupported.
        manager.clip = new ClipData(new String[]{"image/png"}, new ClipData.Item(null, resolver.register("image/png", apng), null));
        expectImage(performSync(clipboard, readImage, owner), "unsupported", null);
        byte[] animWebpVP8X = buildWebP("VP8X", new byte[]{0x02, 0, 0, 0, 0, 0, 0, 0, 0, 0});
        manager.clip = new ClipData(new String[]{"image/webp"}, new ClipData.Item(null, resolver.register("image/webp", animWebpVP8X), null));
        expectImage(performSync(clipboard, readImage, owner), "unsupported", null);
        byte[] animWebpANIM = buildWebP("ANIM", new byte[]{0, 0, 0, 0, 0, 0});
        manager.clip = new ClipData(new String[]{"image/webp"}, new ClipData.Item(null, resolver.register("image/webp", animWebpANIM), null));
        expectImage(performSync(clipboard, readImage, owner), "unsupported", null);

        // Transcode bounded JPEG to PNG cleanly!
        byte[] jpeg = encodeJPEG(12, 8, new Color(40, 180, 90));
        manager.clip = new ClipData(new String[]{"image/jpeg"}, new ClipData.Item(null, resolver.register("image/jpeg", jpeg), null));
        JSONObject jpegResult = performSync(clipboard, readImage, owner);
        byte[] transcodedFromJpeg = extractImageBytes(jpegResult);
        BufferedImage decodedJpeg = ImageIO.read(new ByteArrayInputStream(transcodedFromJpeg));
        check(decodedJpeg != null && decodedJpeg.getWidth() == 12 && decodedJpeg.getHeight() == 8, "transcoded JPEG dimensions mismatch");

        // Transcode bounded static WebP (handled by fake BitmapFactory) to PNG cleanly!
        byte[] staticWebp = buildWebP("VP8 ", new byte[]{1, 2, 3, 4});
        BitmapFactory.syntheticImages.put(Arrays.hashCode(staticWebp), new BufferedImage(7, 5, BufferedImage.TYPE_INT_ARGB));
        manager.clip = new ClipData(new String[]{"image/webp"}, new ClipData.Item(null, resolver.register("image/webp", staticWebp), null));
        JSONObject webpResult = performSync(clipboard, readImage, owner);
        byte[] transcodedFromWebp = extractImageBytes(webpResult);
        BufferedImage decodedWebp = ImageIO.read(new ByteArrayInputStream(transcodedFromWebp));
        check(decodedWebp != null && decodedWebp.getWidth() == 7 && decodedWebp.getHeight() == 5, "transcoded WebP dimensions mismatch");

        // Oversized JPEG and WebP must be rejected by inJustDecodeBounds without any full bitmap decode.
        byte[] oversizedJpeg = encodeJPEG(2049, 2, Color.GREEN);
        BitmapFactory.fullDecodes = 0;
        manager.clip = new ClipData(new String[]{"image/jpeg"}, new ClipData.Item(null, resolver.register("image/jpeg", oversizedJpeg), null));
        expectImage(performSync(clipboard, readImage, owner), "failed", null);
        check(BitmapFactory.fullDecodes == 0, "oversized JPEG triggered full bitmap decode: " + BitmapFactory.fullDecodes);

        byte[] oversizedWebp = buildWebP("VP8 ", new byte[]{2, 0, 4, 9});
        BitmapFactory.syntheticImages.put(Arrays.hashCode(oversizedWebp), new BufferedImage(2049, 2, BufferedImage.TYPE_INT_ARGB));
        BitmapFactory.fullDecodes = 0;
        manager.clip = new ClipData(new String[]{"image/webp"}, new ClipData.Item(null, resolver.register("image/webp", oversizedWebp), null));
        expectImage(performSync(clipboard, readImage, owner), "failed", null);
        check(BitmapFactory.fullDecodes == 0, "oversized WebP triggered full bitmap decode: " + BitmapFactory.fullDecodes);

        // Corrupt, bad CRC, padded, truncated, oversized PNG, oversized dimensions, >4MiB stream, empty/null stream -> failed.
        byte[] fiveMiB = new byte[(5 << 20)];
        System.arraycopy(jpeg, 0, fiveMiB, 0, jpeg.length);
        for (byte[] badStream : new byte[][]{
            new byte[0],
            "corrupt data".getBytes(StandardCharsets.UTF_8),
            badCRC,
            padded,
            truncated,
            oversizedPNG,
            tooWide,
            tooTall,
            oversizedJpeg,
            fiveMiB,
        }) {
            manager.clip = new ClipData(new String[]{"image/png"}, new ClipData.Item(null, resolver.register("image/png", badStream), null));
            expectImage(performSync(clipboard, readImage, owner), "failed", null);
        }

        // Transcoded PNG exceeding 1 MiB -> failed without OOM.
        byte[] hugePngTrigger = buildWebP("VP8 ", new byte[]{9, 8, 7, 6});
        BufferedImage noisy = new BufferedImage(900, 900, BufferedImage.TYPE_INT_ARGB);
        int seed = 1234567;
        for (int y = 0; y < 900; y++) {
            for (int x = 0; x < 900; x++) {
                seed = seed * 1664525 + 1013904223;
                noisy.setRGB(x, y, seed);
            }
        }
        BitmapFactory.syntheticImages.put(Arrays.hashCode(hugePngTrigger), noisy);
        manager.clip = new ClipData(new String[]{"image/webp"}, new ClipData.Item(null, resolver.register("image/webp", hugePngTrigger), null));
        expectImage(performSync(clipboard, readImage, owner), "failed", null);

        // Null stream & IO error & SecurityException & RuntimeException on read-image.
        Uri missingUri = Uri.content("dev.ext", "missing");
        resolver.types.put(missingUri, "image/png");
        manager.clip = new ClipData(new String[]{"image/png"}, new ClipData.Item(null, missingUri, null));
        expectImage(performSync(clipboard, readImage, owner), "failed", null);

        Uri deniedUri = Uri.content("dev.ext", "denied");
        resolver.types.put(deniedUri, "image/png");
        resolver.errors.put(deniedUri, new SecurityException("private clipboard data"));
        manager.clip = new ClipData(new String[]{"image/png"}, new ClipData.Item(null, deniedUri, null));
        expectImage(performSync(clipboard, readImage, owner), "denied", null);

        manager.onRead = () -> { throw new SecurityException("private clipboard data"); };
        expectImage(performSync(clipboard, readImage, owner), "denied", null);
        manager.onRead = () -> { throw new IllegalStateException("private clipboard data"); };
        expectImage(performSync(clipboard, readImage, owner), "failed", null);
        manager.onRead = () -> {};

        manager.clip = new ClipData(new String[]{"image/png"}, new ClipData.Item(null, resolver.register("image/png", png1), null));
        int typeQueries = resolver.typeQueries;
        int streamOpens = resolver.streamOpens;
        asyncOwner = clipboardOwner(source);
        asyncOut[0] = null;
        asyncClipboard.perform(readImage, asyncOwner, value -> {
            check(Thread.currentThread() == mainThread, "read-image cancelled off main thread");
            check(asyncOut[0] == null, "read-image callback fired more than once");
            asyncOut[0] = value;
        });
        check(workerQueue.size() == 1, "read-image did not enqueue worker");
        source.shown.focused = false;
        clipboardGeneration++;
        CompletableFuture.runAsync(workerQueue.remove()).get();
        check(resolver.typeQueries == typeQueries && resolver.streamOpens == streamOpens,
            "read-image touched the provider after losing focus in the queue");
        check(mainQueue.size() == 1, "read-image did not post cancellation to main");
        source.shown.focused = true;
        mainQueue.remove().run();
        expectImage(asyncOut[0], "cancelled", null);

        // A provider type lookup can outlast the focus period.
        owner = clipboardOwner(source);
        resolver.onTypeQuery = () -> clipboardGeneration++;
        expectImage(performSync(clipboard, readImage, owner), "cancelled", null);
        resolver.onTypeQuery = () -> {};
        check(resolver.typeQueries == typeQueries + 1 && resolver.streamOpens == streamOpens,
            "read-image opened the stream after losing focus during the type lookup");

        // Focus loss after provider access still cancels delivery.
        asyncOwner = clipboardOwner(source);
        asyncOut[0] = null;
        asyncClipboard.perform(readImage, asyncOwner, value -> asyncOut[0] = value);
        check(workerQueue.size() == 1, "read-image did not enqueue worker");
        CompletableFuture.runAsync(workerQueue.remove()).get();
        check(resolver.typeQueries == typeQueries + 2 && resolver.streamOpens == streamOpens + 1,
            "focused read-image did not read the provider");
        check(mainQueue.size() == 1, "read-image did not post to main");
        clipboardGeneration++; // Focus lost before delivery!
        mainQueue.poll().run();
        expectImage(asyncOut[0], "cancelled", null);

        // dispose() removes staged PNG and revokes URI permission.
        owner = clipboardOwner(source);
        expectImage(performSync(clipboard, write1, owner), "completed", null);
        Uri stagedUri = manager.clip.getItemAt(0).getUri();
        File stagedBeforeDispose = resolver.fileFor(stagedUri);
        check(stagedBeforeDispose != null && stagedBeforeDispose.exists(), "staged file missing before dispose");
        clipboard.dispose();
        check(!stagedBeforeDispose.exists() && countFiles(cacheRoot) == 0, "dispose did not remove staged PNG");
        check(context.revokedUris.contains(stagedUri), "dispose did not revoke staged URI");
    }

    private static JSONObject imageWriteRequest(String mediaType, String data) {
        return JSON.object("operation", "write-image", "image", JSON.object("mediaType", mediaType, "data", data));
    }

    private static byte[] encodePNG(int width, int height, Color color) throws Exception {
        BufferedImage img = new BufferedImage(width, height, BufferedImage.TYPE_INT_ARGB);
        Graphics2D g = img.createGraphics();
        g.setColor(color);
        g.fillRect(0, 0, width, height);
        g.dispose();
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        check(ImageIO.write(img, "png", out), "failed to encode PNG fixture");
        return out.toByteArray();
    }

    private static byte[] encodeJPEG(int width, int height, Color color) throws Exception {
        BufferedImage img = new BufferedImage(width, height, BufferedImage.TYPE_INT_RGB);
        Graphics2D g = img.createGraphics();
        g.setColor(color);
        g.fillRect(0, 0, width, height);
        g.dispose();
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        check(ImageIO.write(img, "jpg", out), "failed to encode JPEG fixture");
        return out.toByteArray();
    }

    private static byte[] injectChunkBeforeIDAT(byte[] png, String chunkType, byte[] data) throws Exception {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        out.write(png, 0, 8);
        int offset = 8;
        boolean inserted = false;
        while (offset <= png.length - 12) {
            int length = ((png[offset] & 0xFF) << 24) | ((png[offset + 1] & 0xFF) << 16) | ((png[offset + 2] & 0xFF) << 8) | (png[offset + 3] & 0xFF);
            String type = new String(png, offset + 4, 4, StandardCharsets.US_ASCII);
            if (!inserted && "IDAT".equals(type)) {
                writeChunk(out, chunkType, data);
                inserted = true;
            }
            out.write(png, offset, 12 + length);
            offset += 12 + length;
        }
        return out.toByteArray();
    }

    private static byte[] oversizedUncompressedPNG() throws Exception {
        // Valid 2x2 PNG with a large ancillary tEXt chunk so its total size exceeds 1 MiB.
        byte[] base = encodePNG(2, 2, Color.BLACK);
        byte[] filler = new byte[(1 << 20) + 16];
        Arrays.fill(filler, (byte) 'a');
        filler[0] = 'k';
        filler[1] = 0;
        return injectChunkBeforeIDAT(base, "tEXt", filler);
    }

    private static void writeChunk(ByteArrayOutputStream out, String type, byte[] data) throws Exception {
        writeIntBE(out, data.length);
        byte[] typeBytes = type.getBytes(StandardCharsets.US_ASCII);
        out.write(typeBytes);
        out.write(data);
        CRC32 crc = new CRC32();
        crc.update(typeBytes);
        crc.update(data);
        writeIntBE(out, (int) crc.getValue());
    }

    private static void writeIntBE(ByteArrayOutputStream out, int v) {
        out.write((v >>> 24) & 0xFF);
        out.write((v >>> 16) & 0xFF);
        out.write((v >>> 8) & 0xFF);
        out.write(v & 0xFF);
    }

    private static byte[] buildWebP(String chunkType, byte[] payload) throws Exception {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        out.write("RIFF".getBytes(StandardCharsets.US_ASCII));
        int chunkPadded = payload.length + (payload.length & 1);
        writeIntLE(out, 4 + 8 + chunkPadded);
        out.write("WEBP".getBytes(StandardCharsets.US_ASCII));
        out.write(chunkType.getBytes(StandardCharsets.US_ASCII));
        writeIntLE(out, payload.length);
        out.write(payload);
        if ((payload.length & 1) != 0) out.write(0);
        return out.toByteArray();
    }

    private static void writeIntLE(ByteArrayOutputStream out, int v) {
        out.write(v & 0xFF);
        out.write((v >>> 8) & 0xFF);
        out.write((v >>> 16) & 0xFF);
        out.write((v >>> 24) & 0xFF);
    }

    private static int countFiles(File root) {
        File transfers = new File(root, "mobile-transfers");
        File[] dirs = transfers.listFiles();
        if (dirs == null) return 0;
        int count = 0;
        for (File d : dirs) {
            File[] files = d.listFiles();
            if (files != null) count += files.length;
        }
        return count;
    }

    private static void deleteTree(File root) {
        if (root == null || !root.exists()) return;
        File[] children = root.listFiles();
        if (children != null) for (File child : children) deleteTree(child);
        root.delete();
    }

    private static void verifyClip(ClipboardAccess clipboard, ClipboardManager manager, ClipboardAccess.Owner owner,
                                   ClipData clip, String status, String text) {
        int reads = manager.reads;
        manager.clip = clip;
        expect(performSync(clipboard, JSON.object("operation", "read"), owner), status, text);
        check(manager.reads == reads + 1, "expected one clipboard lookup");
    }

    private static void expect(JSONObject result, String status, String text) {
        check(status.equals(result.optString("status")), "expected " + status + ", got " + result.optString("status"));
        JSONObject content = result.optJSONObject("clipboard");
        if (text == null) check(content == null, "unexpected clipboard result");
        else check(content != null && text.equals(content.values.get("text")), "missing or changed clipboard text");
        check(!result.optString("message").contains("private clipboard data"), "exception text escaped");
    }

    private static void expectImage(JSONObject result, String status, byte[] expectedPNG) {
        check(status.equals(result.optString("status")), "expected " + status + ", got " + result.optString("status") + " (" + result.optString("message") + ")");
        JSONObject content = result.optJSONObject("clipboard");
        if (expectedPNG == null) {
            check(content == null, "unexpected clipboard image result");
        } else {
            byte[] actual = extractImageBytes(result);
            check(Arrays.equals(expectedPNG, actual), "clipboard PNG bytes differed");
        }
        check(!result.optString("message").contains("private clipboard data"), "exception text escaped");
    }

    private static byte[] extractImageBytes(JSONObject result) {
        check("completed".equals(result.optString("status")), "expected completed, got " + result.optString("status"));
        JSONObject content = result.optJSONObject("clipboard");
        check(content != null && !content.values.containsKey("text"), "image result must not contain text");
        JSONObject image = content.optJSONObject("image");
        check(image != null && "image/png".equals(image.optString("mediaType")), "missing image/png mediaType");
        byte[] data = Base64.decode(image.optString("data"), Base64.NO_WRAP);
        check(data.length > 0, "empty image data");
        return data;
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static final class Frame {
        // A virtual list, a full-bleed view or a composer is on display in place of scroll.
        final Scroll scroll = new Scroll(false), shown = new Scroll(true);
        Scroll displayRoot() { return shown; }
        String instance = "opened";
        boolean retired;
    }

    private static final class Scroll {
        final boolean attached;
        boolean focused = true;
        Scroll(boolean attached) { this.attached = attached; }
        boolean isAttachedToWindow() { return attached; }
        boolean hasWindowFocus() { return focused; }
    }

    private static final class Intent {
        static final int FLAG_GRANT_READ_URI_PERMISSION = 1;
    }

    private static final class Uri {
        final String scheme, authority, path;
        Uri(String scheme, String authority, String path) { this.scheme = scheme; this.authority = authority; this.path = path; }
        static Uri content(String authority, String path) { return new Uri("content", authority, path); }
        static Uri file(String path) { return new Uri("file", "", path); }
        String getScheme() { return scheme; }
        String getLastPathSegment() {
            int slash = path.lastIndexOf('/');
            return slash >= 0 ? path.substring(slash + 1) : path;
        }
        @Override public String toString() { return scheme + "://" + authority + "/" + path; }
        @Override public boolean equals(Object o) { return o instanceof Uri && toString().equals(o.toString()); }
        @Override public int hashCode() { return toString().hashCode(); }
    }

    private static final class OpenableColumns {
        static final String DISPLAY_NAME = "_display_name";
    }

    private static final class Cursor implements AutoCloseable {
        final String displayName;
        Cursor(String displayName) { this.displayName = displayName; }
        boolean moveToFirst() { return displayName != null; }
        String getString(int column) { return displayName; }
        int getColumnIndex(String column) { return OpenableColumns.DISPLAY_NAME.equals(column) ? 0 : -1; }
        boolean isNull(int column) { return displayName == null; }
        @Override public void close() {}
    }

    private static final class TransferProvider {
        static boolean available(Context context) { return context != null && context.getCacheDir() != null; }
        static File create(Context context, String name) throws IOException {
            File dir = new File(new File(context.getCacheDir(), "mobile-transfers"), UUID.randomUUID().toString());
            if (!dir.mkdirs()) throw new IOException("Cannot create private transfer");
            return new File(dir, name);
        }
        static File createClipboard(Context context, String name, String mediaType) throws IOException {
            File dir = new File(new File(context.getCacheDir(), "mobile-transfers"), "cb-" + UUID.randomUUID().toString());
            if (!dir.mkdirs()) throw new IOException("Cannot create private transfer");
            return new File(dir, name);
        }
        static Uri uri(Context context, File file) {
            return Uri.content(context.getPackageName() + ".transfers", file.getParentFile().getName() + "/" + file.getName());
        }
        static void remove(File file) {
            if (file != null) { file.delete(); file.getParentFile().delete(); }
        }
    }

    private static final class ContentResolver {
        static final String SCHEME_CONTENT = "content";
        final File cacheRoot;
        final Map<Uri, String> types = new HashMap<>();
        final Map<Uri, String> names = new HashMap<>();
        final Map<Uri, byte[]> blobs = new HashMap<>();
        final Map<Uri, RuntimeException> errors = new HashMap<>();
        int typeQueries, streamOpens;
        Runnable onTypeQuery = () -> {};

        ContentResolver(File cacheRoot) { this.cacheRoot = cacheRoot; }

        Uri register(String type, byte[] data) {
            Uri uri = Uri.content("dev.external", UUID.randomUUID().toString());
            if (type != null) types.put(uri, type);
            blobs.put(uri, data);
            return uri;
        }

        File fileFor(Uri uri) {
            if (uri == null || !"content".equals(uri.scheme) || !"dev.test.transfers".equals(uri.authority)) return null;
            return new File(new File(cacheRoot, "mobile-transfers"), uri.path);
        }

        String getType(Uri uri) {
            typeQueries++;
            onTypeQuery.run();
            if (errors.containsKey(uri)) throw errors.get(uri);
            if (types.containsKey(uri)) return types.get(uri);
            if (uri != null && uri.path.endsWith(".png")) return "image/png";
            return null;
        }

        Cursor query(Uri uri, String[] projection, String selection, String[] args, String sortOrder) {
            if (errors.containsKey(uri)) throw errors.get(uri);
            if (names.containsKey(uri)) return new Cursor(names.get(uri));
            File staged = fileFor(uri);
            if (staged != null) return new Cursor(staged.getName());
            return null;
        }

        InputStream openInputStream(Uri uri) throws IOException {
            streamOpens++;
            if (errors.containsKey(uri)) throw errors.get(uri);
            if (blobs.containsKey(uri)) return new ByteArrayInputStream(blobs.get(uri));
            File staged = fileFor(uri);
            if (staged != null && staged.exists()) return new FileInputStream(staged);
            return null;
        }
    }

    private static final class Context {
        final ClipboardManager manager;
        final ContentResolver resolver;
        final File cacheDir;
        final List<Uri> revokedUris = new ArrayList<>();
        Context(ClipboardManager manager, ContentResolver resolver, File cacheDir) {
            this.manager = manager;
            this.resolver = resolver;
            this.cacheDir = cacheDir;
        }
        <T> T getSystemService(Class<T> type) { return type.cast(manager); }
        ContentResolver getContentResolver() { return resolver; }
        File getCacheDir() { return cacheDir; }
        String getPackageName() { return "dev.test"; }
        void revokeUriPermission(Uri uri, int modeFlags) { revokedUris.add(uri); }
    }

    private static final class ClipboardManager {
        int reads, writes, clears;
        ClipData clip;
        Runnable onRead = () -> {};
        Runnable onWrite = () -> {};

        ClipData getPrimaryClip() { reads++; onRead.run(); return clip; }
        void setPrimaryClip(ClipData clip) { onWrite.run(); writes++; this.clip = clip; }
        void clearPrimaryClip() { clears++; clip = null; }
    }

    private static final class ClipDescription {
        static final String MIMETYPE_TEXT_PLAIN = "text/plain";
        final String[] mimeTypes;
        ClipDescription(boolean plain) { this.mimeTypes = plain ? new String[]{MIMETYPE_TEXT_PLAIN} : new String[0]; }
        ClipDescription(String[] mimeTypes) { this.mimeTypes = mimeTypes; }
        int getMimeTypeCount() { return mimeTypes.length; }
        String getMimeType(int index) { return mimeTypes[index]; }
        boolean hasMimeType(String type) {
            for (String candidate : mimeTypes) {
                if (candidate.equals(type)) return true;
                if (type.endsWith("/*") && candidate.startsWith(type.substring(0, type.length() - 1))) return true;
            }
            return false;
        }
    }

    private static final class ClipData {
        final ClipDescription description;
        final List<Item> items = new ArrayList<>();
        ClipData(boolean plain, Item... items) { description = new ClipDescription(plain); this.items.addAll(Arrays.asList(items)); }
        ClipData(String[] mimeTypes, Item... items) { description = new ClipDescription(mimeTypes); this.items.addAll(Arrays.asList(items)); }
        ClipData(CharSequence label, String[] mimeTypes, Item item) { description = new ClipDescription(mimeTypes); this.items.add(item); }
        static ClipData newPlainText(String label, CharSequence text) { return new ClipData(true, new Item(text)); }
        static ClipData newUri(ContentResolver resolver, CharSequence label, Uri uri) {
            String type = resolver.getType(uri);
            String[] types = type == null ? new String[]{"text/uri-list"} : new String[]{type};
            return new ClipData(types, new Item(null, uri, null));
        }
        void addItem(Item item) { items.add(item); }
        ClipDescription getDescription() { return description; }
        int getItemCount() { return items.size(); }
        Item getItemAt(int index) { return items.get(index); }

        static final class Item {
            final CharSequence text;
            final Uri uri;
            final Object intent;
            Item(CharSequence text) { this(text, null, null); }
            Item(Uri uri) { this(null, uri, null); }
            Item(CharSequence text, Uri uri, Object intent) { this.text = text; this.uri = uri; this.intent = intent; }
            CharSequence getText() { return text; }
            Uri getUri() { return uri; }
            Object getIntent() { return intent; }
        }
    }

    private static final class Bitmap {
        enum CompressFormat { PNG }
        final BufferedImage image;
        boolean recycled;
        Bitmap(BufferedImage image) { this.image = image; }
        int getWidth() { return image.getWidth(); }
        int getHeight() { return image.getHeight(); }
        void recycle() { recycled = true; }
        boolean compress(CompressFormat format, int quality, OutputStream out) {
            try { return ImageIO.write(image, "png", out); }
            catch (IOException e) { return false; }
        }
    }

    private static final class BitmapFactory {
        static final Map<Integer, BufferedImage> syntheticImages = new HashMap<>();
        static int fullDecodes;
        static final class Options {
            boolean inJustDecodeBounds;
            int outWidth, outHeight;
        }
        static Bitmap decodeByteArray(byte[] data, int offset, int length, Options opts) {
            BufferedImage image = decode(data);
            if (image == null) {
                if (opts != null) { opts.outWidth = -1; opts.outHeight = -1; }
                return null;
            }
            if (opts != null) {
                opts.outWidth = image.getWidth();
                opts.outHeight = image.getHeight();
                if (opts.inJustDecodeBounds) return null;
            }
            fullDecodes++;
            return new Bitmap(image);
        }
        static Bitmap decodeByteArray(byte[] data, int offset, int length) {
            return decodeByteArray(data, offset, length, null);
        }
        private static BufferedImage decode(byte[] data) {
            BufferedImage synthetic = syntheticImages.get(Arrays.hashCode(data));
            if (synthetic != null) return synthetic;
            try { return ImageIO.read(new ByteArrayInputStream(data)); }
            catch (IOException e) { return null; }
        }
    }

    private static final class Base64 {
        static final int NO_WRAP = 2;
        static byte[] decode(String str, int flags) { return java.util.Base64.getDecoder().decode(str); }
        static String encodeToString(byte[] input, int flags) { return java.util.Base64.getEncoder().encodeToString(input); }
    }

    private static final class OversizedText implements CharSequence {
        @Override public int length() { return (64 << 10) + 1; }
        @Override public char charAt(int index) { throw new AssertionError("oversized text inspected"); }
        @Override public CharSequence subSequence(int start, int end) { throw new AssertionError("oversized text sliced"); }
        @Override public String toString() { throw new AssertionError("oversized text copied"); }
    }

    private static final class Build {
        static final class VERSION { static int SDK_INT; }
    }

    private static final class JSONArray {
        final List<Object> values = new ArrayList<>();
        JSONArray put(Object value) { values.add(value); return this; }
        int length() { return values.size(); }
        JSONObject optJSONObject(int index) {
            Object v = index >= 0 && index < values.size() ? values.get(index) : null;
            return v instanceof JSONObject ? (JSONObject) v : null;
        }
    }

    private static final class JSONObject {
        final Map<String, Object> values = new HashMap<>();
        String optString(String key) { Object v = values.get(key); return v instanceof String ? (String) v : ""; }
        JSONObject optJSONObject(String key) { Object v = values.get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
        JSONArray optJSONArray(String key) { Object v = values.get(key); return v instanceof JSONArray ? (JSONArray) v : null; }
    }

    private static final class JSON {
        static JSONObject object(Object... pairs) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < pairs.length; i += 2) result.values.put((String) pairs[i], pairs[i + 1]);
            return result;
        }
    }

    private static final class Services {
        static JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); }
    }

    // Production clipboard adapter and ownership checks
}
