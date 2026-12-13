package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.PendingIntent;
import android.content.ActivityNotFoundException;
import android.content.BroadcastReceiver;
import android.content.ClipData;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.IntentSender;
import android.net.Uri;
import android.os.Build;
import android.os.OperationCanceledException;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.UUID;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONObject;

/** Streams admitted snapshot handles off the UI thread into private TransferProvider files for Android share handoff. */
final class StreamShare {
    static final String CAPABILITY = "sharing/v1";
    static final String OP_TEXT = "text";
    static final String OP_FILES = "files";
    static final String OP_STREAM_FILES = "stream-files";
    static final int MAX_FILES = 4; // sharing.MaxFiles
    static final long MAX_STREAM_BYTES = 64L << 20; // files.MaxStreamBytes
    static final int MAX_FILENAME_BYTES = 200;
    static final int MAX_MEDIA_TYPE_BYTES = 128;
    static final int MAX_TITLE_BYTES = 200;
    static final int MAX_TEXT_BYTES = 64 << 10; // sharing.MaxTextBytes
    static final int REQUEST_CODE = 409;
    static final long CHOOSER_DRAIN_DELAY_MS = 150L;
    static final String CHOSEN_ACTION_SUFFIX = ".GOFASTR_STREAM_SHARE_CHOSEN";
    static final String EXTRA_CHOSEN_TOKEN = "dev.gofastr.nativeui.STREAM_SHARE_TOKEN";

    private static final String REVOKED_MESSAGE = "files: handle was revoked";
    private static final String UNAVAILABLE_MESSAGE = "sharing: streamed share is unavailable";
    private static final String HANDED_OFF_MESSAGE = "Share sheet handed off. Android does not confirm delivery.";
    private static final String CLOSED_MESSAGE = "Share sheet closed. Android does not confirm delivery.";
    private static final AtomicInteger NEXT_CHOSEN_REQUEST_CODE = new AtomicInteger(0x6100);

    private enum Phase { STAGING, PRESENTING }

    interface Host {
        Context context();
        boolean ownsForegroundTask(Object owner);
        Runnable showProgress(String title, Runnable onCancel);
        void launchChooser(Intent chooserIntent);
        void runOnWorker(Runnable task);
        void runOnMain(Runnable task);
        Runnable postDelayedOnMain(Runnable task, long delayMillis);
    }

    static final class FileSpec {
        final String name;
        final String mediaType;
        final long size;

        FileSpec(String name, String mediaType, long size) {
            this.name = name;
            this.mediaType = mediaType;
            this.size = size;
        }
    }

    static final class ValidatedRequest {
        final String title;
        final String text;
        final List<FileSpec> files;
        final long totalBytes;

        ValidatedRequest(String title, String text, List<FileSpec> files, long totalBytes) {
            this.title = title;
            this.text = text;
            this.files = files;
            this.totalBytes = totalBytes;
        }
    }

    private static final class Task {
        final String serviceId;
        final Object owner;
        final Consumer<JSONObject> settlement;
        final Object lock = new Object();
        File stagingDir;
        boolean workerWriting;
        boolean handedOff;
        volatile boolean retired;
        Runnable dismissProgress;
        Phase phase = Phase.STAGING;
        BroadcastReceiver chosenReceiver;
        PendingIntent chosenPendingIntent;
        boolean chosenReceiverRegistered;
        boolean targetChosen;
        boolean awaitingChooserDrain;
        Runnable cancelDrain;

        Task(String serviceId, Object owner, Consumer<JSONObject> settlement) {
            this.serviceId = serviceId;
            this.owner = owner;
            this.settlement = settlement;
        }
    }

    private final StreamFiles.Bridge bridge;
    private final Host host;
    private boolean foreground;
    private boolean disposed;
    private Task active;

    StreamShare(StreamFiles.Bridge bridge, Host host) {
        this.bridge = bridge;
        this.host = host;
    }

    static boolean available(Context context, StreamFiles.Bridge bridge) {
        return bridge != null && bridge.supportsStreamShare() && TransferProvider.available(context);
    }

    static List<String> operations(Context context, StreamFiles.Bridge bridge) {
        if (available(context, bridge)) {
            return Collections.unmodifiableList(Arrays.asList(OP_TEXT, OP_FILES, OP_STREAM_FILES));
        }
        return Collections.unmodifiableList(Arrays.asList(OP_TEXT, OP_FILES));
    }

    static boolean handles(JSONObject service) {
        return service != null && isStreamShare(service.optJSONObject("share"));
    }

    static boolean isStreamShare(JSONObject share) {
        if (share == null) return false;
        JSONArray streamFiles = share.optJSONArray("streamFiles");
        return streamFiles != null && streamFiles.length() > 0;
    }

    void resume() {
        foreground = true;
        if (active != null && active.phase == Phase.PRESENTING && active.awaitingChooserDrain) {
            if (active.targetChosen) {
                settle(active, "completed", HANDED_OFF_MESSAGE);
            } else {
                scheduleChooserDrain(active);
            }
        }
    }

    void pause() {
        foreground = false;
        // Launching Intent.createChooser pauses the host activity while PRESENTING.
        // Cancel pre-handoff staging immediately so paused/backgrounded copies never launch later.
        if (active != null && active.phase == Phase.STAGING) {
            cancel();
        } else if (active != null && active.phase == Phase.PRESENTING) {
            cancelDrain(active);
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
        settle(task, "cancelled", "File sharing cancelled.");
        return true;
    }

    void dispose() {
        disposed = true;
        foreground = false;
        Task task = active;
        if (task != null) {
            active = null;
            retireAndCleanup(task);
        }
    }

    boolean activityResult(int code, int status) {
        if (code != REQUEST_CODE) return false;
        Task task = active;
        if (task == null || task.phase != Phase.PRESENTING) return true;
        if (status == Activity.RESULT_OK || task.targetChosen) {
            settle(task, "completed", HANDED_OFF_MESSAGE);
            return true;
        }
        if (task.chosenReceiverRegistered) {
            task.awaitingChooserDrain = true;
            if (foreground) {
                scheduleChooserDrain(task);
            }
            return true;
        }
        settle(task, "cancelled", CLOSED_MESSAGE);
        return true;
    }

    void start(String serviceId, JSONObject shareRequest, boolean admittedForeground, Object owner, Consumer<JSONObject> settlement) {
        if (disposed) {
            closeBridge(serviceId);
            return;
        }
        if (active != null) {
            closeBridge(serviceId);
            settlement.accept(Services.outcome("failed", "Another share is already in progress."));
            return;
        }
        if (serviceId == null || serviceId.isEmpty() || !admittedForeground || !foreground || owner == null
                || !host.ownsForegroundTask(owner)) {
            closeBridge(serviceId);
            settlement.accept(Services.outcome("cancelled", "File sharing cancelled."));
            return;
        }
        ValidatedRequest validated = validateRequest(shareRequest);
        if (validated == null) {
            closeBridge(serviceId);
            settlement.accept(Services.outcome("failed", "The streamed share request is invalid."));
            return;
        }
        if (!available(host.context(), bridge)) {
            closeBridge(serviceId);
            settlement.accept(Services.outcome("unsupported", "Streamed file sharing is unavailable on this device."));
            return;
        }

        Task task = new Task(serviceId, owner, settlement);
        active = task;

        try {
            task.dismissProgress = host.showProgress("Preparing files to share...", this::cancel);
            host.runOnWorker(() -> stageOnWorker(task, validated));
        } catch (RuntimeException e) {
            settle(task, "failed", "Could not prepare files for sharing.");
        }
    }

    private void stageOnWorker(Task task, ValidatedRequest validated) {
        if (task.retired) {
            closeBridge(task.serviceId);
            return;
        }
        Context context = host.context();
        File shareDir = null;
        ArrayList<Uri> uris = new ArrayList<>(validated.files.size());
        try {
            int count = bridge.openShare(task.serviceId);
            if (count != validated.files.size()) {
                throw new IOException("Streamed share file count mismatch");
            }
            for (int i = 0; i < count; i++) {
                if (task.retired) throw new OperationCanceledException();
                FileSpec spec = validated.files.get(i);
                String name = bridge.shareFileName(task.serviceId, i);
                String mediaType = bridge.shareFileMediaType(task.serviceId, i);
                long size = bridge.shareFileSize(task.serviceId, i);
                if (!spec.name.equals(name) || !spec.mediaType.equals(mediaType) || spec.size != size) {
                    throw new IOException("Streamed share metadata mismatch");
                }
            }
            int chunkSize = bridge.chunkSize();
            if (chunkSize < 1 || chunkSize > (32 << 10)) {
                throw new IOException("Invalid stream chunk size");
            }
            shareDir = TransferProvider.createShareDirectory(context, validated.totalBytes);
            synchronized (task.lock) {
                if (task.retired) {
                    TransferProvider.removeShareDirectory(shareDir);
                    closeBridge(task.serviceId);
                    return;
                }
                task.stagingDir = shareDir;
                task.workerWriting = true;
            }
            byte[] buffer = new byte[chunkSize];
            long totalWritten = 0L;
            try {
                for (int i = 0; i < count; i++) {
                    if (task.retired) throw new OperationCanceledException();
                    FileSpec spec = validated.files.get(i);
                    File target = TransferProvider.createShareFile(context, shareDir, i, spec.name, spec.mediaType);
                    long fileWritten = 0L;
                    try (FileOutputStream output = new FileOutputStream(target)) {
                        for (;;) {
                            if (task.retired) throw new OperationCanceledException();
                            int read = bridge.readShareChunk(task.serviceId, i, buffer);
                            if (task.retired) throw new OperationCanceledException();
                            if (read == 0) break;
                            if (read < 0 || read > buffer.length) throw new IOException("Invalid chunk length");
                            if (read > spec.size - fileWritten || read > MAX_STREAM_BYTES - totalWritten) {
                                throw new IOException("Streamed file exceeded byte limit");
                            }
                            output.write(buffer, 0, read);
                            fileWritten += read;
                            totalWritten += read;
                        }
                        output.flush();
                    }
                    if (fileWritten != spec.size) {
                        throw new IOException("Streamed file size mismatch");
                    }
                    uris.add(TransferProvider.shareUri(context, shareDir, i, spec.name));
                }
                if (task.retired) throw new OperationCanceledException();
                bridge.checkShareActive(task.serviceId);
            } finally {
                File toDelete = null;
                synchronized (task.lock) {
                    task.workerWriting = false;
                    if (task.retired && !task.handedOff && task.stagingDir != null) {
                        toDelete = task.stagingDir;
                        task.stagingDir = null;
                    }
                }
                if (toDelete != null) {
                    TransferProvider.removeShareDirectory(toDelete);
                }
            }
        } catch (Exception error) {
            boolean cancelled = task.retired || isRevokedOrCancelled(error);
            closeBridge(task.serviceId);
            File toDelete = null;
            synchronized (task.lock) {
                task.retired = true;
                if (!task.workerWriting && !task.handedOff && task.stagingDir != null) {
                    toDelete = task.stagingDir;
                    task.stagingDir = null;
                }
            }
            if (toDelete != null) {
                TransferProvider.removeShareDirectory(toDelete);
            }
            String status = cancelled ? "cancelled" : "failed";
            String message = cancelled ? "File sharing cancelled." : "Could not prepare files for sharing.";
            host.runOnMain(() -> settle(task, status, message));
            return;
        }

        if (task.retired) {
            closeBridge(task.serviceId);
            return;
        }
        final ArrayList<Uri> readyUris = uris;
        host.runOnMain(() -> presentStaged(task, validated, readyUris));
    }

    private void presentStaged(Task task, ValidatedRequest validated, ArrayList<Uri> uris) {
        dismissProgress(task);
        if (disposed || active != task) {
            deleteUnownedStaging(task);
            closeBridge(task.serviceId);
            return;
        }
        if (task.retired || !foreground || !host.ownsForegroundTask(task.owner)) {
            settle(task, "cancelled", "File sharing cancelled.");
            return;
        }
        try {
            bridge.checkShareActive(task.serviceId);
        } catch (Exception error) {
            boolean cancelled = isRevokedOrCancelled(error);
            settle(task, cancelled ? "cancelled" : "failed",
                    cancelled ? "File sharing cancelled." : "Could not prepare files for sharing.");
            return;
        }

        Intent intent = buildShareIntent(validated, uris);
        String chooserTitle = validated.title.isEmpty() ? "Share" : validated.title;
        IntentSender chosenSender = prepareChosenTargetCallback(task);
        Intent chooser = chosenSender != null
                ? Intent.createChooser(intent, chooserTitle, chosenSender)
                : Intent.createChooser(intent, chooserTitle);
        chooser.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        try {
            host.launchChooser(chooser);
            File handedOffDir;
            synchronized (task.lock) {
                handedOffDir = task.stagingDir;
                task.handedOff = true;
                task.stagingDir = null;
            }
            TransferProvider.unpinShareDirectory(handedOffDir);
            task.phase = Phase.PRESENTING;
            closeBridge(task.serviceId);
        } catch (ActivityNotFoundException e) {
            revokeUris(uris);
            settle(task, "unsupported", "No app can receive these shared files.");
        } catch (SecurityException e) {
            revokeUris(uris);
            settle(task, "denied", "Sharing was denied.");
        } catch (RuntimeException e) {
            revokeUris(uris);
            settle(task, "failed", "Could not open the share sheet.");
        }
    }

    private void settle(Task task, String status, String message) {
        if (active != task) return;
        active = null;
        retireAndCleanup(task);
        if (!disposed) {
            task.settlement.accept(Services.outcome(status, message));
        }
    }

    private IntentSender prepareChosenTargetCallback(Task task) {
        Context context = host.context();
        if (context == null) return null;
        String packageName = context.getPackageName();
        if (packageName == null || packageName.isEmpty()) return null;
        String action = packageName + CHOSEN_ACTION_SUFFIX;
        String token = UUID.randomUUID().toString();
        BroadcastReceiver receiver = new BroadcastReceiver() {
            @Override public void onReceive(Context receiverContext, Intent broadcast) {
                if (broadcast == null || !action.equals(broadcast.getAction())) return;
                if (!token.equals(broadcast.getStringExtra(EXTRA_CHOSEN_TOKEN))) return;
                onChooserTargetSelected(task);
            }
        };
        try {
            IntentFilter filter = new IntentFilter(action);
            if (Build.VERSION.SDK_INT >= 33) {
                context.registerReceiver(receiver, filter, Context.RECEIVER_NOT_EXPORTED);
            } else {
                context.registerReceiver(receiver, filter);
            }
            task.chosenReceiver = receiver;
            task.chosenReceiverRegistered = true;

            Intent callback = new Intent(action)
                    .setPackage(packageName)
                    .putExtra(EXTRA_CHOSEN_TOKEN, token);
            int requestCode = NEXT_CHOSEN_REQUEST_CODE.incrementAndGet();
            PendingIntent pending = PendingIntent.getBroadcast(
                    context, requestCode, callback, PendingIntent.FLAG_ONE_SHOT | PendingIntent.FLAG_IMMUTABLE);
            if (pending == null) {
                cleanupChosenCallback(task);
                return null;
            }
            task.chosenPendingIntent = pending;
            return pending.getIntentSender();
        } catch (RuntimeException e) {
            cleanupChosenCallback(task);
            return null;
        }
    }

    private void onChooserTargetSelected(Task task) {
        if (disposed || active != task || task.retired) return;
        task.targetChosen = true;
        unregisterChosenReceiver(task);
        if (task.awaitingChooserDrain) {
            settle(task, "completed", HANDED_OFF_MESSAGE);
        }
    }

    private void scheduleChooserDrain(Task task) {
        if (disposed || active != task || task.retired || task.cancelDrain != null) return;
        try {
            task.cancelDrain = host.postDelayedOnMain(() -> {
                if (disposed || active != task || task.retired) return;
                task.cancelDrain = null;
                if (task.targetChosen) {
                    settle(task, "completed", HANDED_OFF_MESSAGE);
                } else {
                    settle(task, "cancelled", CLOSED_MESSAGE);
                }
            }, CHOOSER_DRAIN_DELAY_MS);
        } catch (RuntimeException e) {
            settle(task, task.targetChosen ? "completed" : "cancelled",
                    task.targetChosen ? HANDED_OFF_MESSAGE : CLOSED_MESSAGE);
        }
    }

    private void retireAndCleanup(Task task) {
        task.retired = true;
        cancelDrain(task);
        cleanupChosenCallback(task);
        dismissProgress(task);
        closeBridge(task.serviceId);
        deleteUnownedStaging(task);
    }

    private void cancelDrain(Task task) {
        Runnable cancel = task.cancelDrain;
        if (cancel != null) {
            task.cancelDrain = null;
            try { cancel.run(); } catch (RuntimeException ignored) {}
        }
    }

    private void unregisterChosenReceiver(Task task) {
        BroadcastReceiver receiver = task.chosenReceiver;
        if (receiver != null) {
            task.chosenReceiver = null;
            Context context = host.context();
            if (context != null) {
                try { context.unregisterReceiver(receiver); } catch (RuntimeException ignored) {}
            }
        }
        task.chosenReceiverRegistered = false;
    }

    private void cleanupChosenCallback(Task task) {
        unregisterChosenReceiver(task);
        PendingIntent pending = task.chosenPendingIntent;
        if (pending != null) {
            task.chosenPendingIntent = null;
            try { pending.cancel(); } catch (RuntimeException ignored) {}
        }
    }

    private void deleteUnownedStaging(Task task) {
        File toDelete = null;
        synchronized (task.lock) {
            if (!task.workerWriting && !task.handedOff && task.stagingDir != null) {
                toDelete = task.stagingDir;
                task.stagingDir = null;
            }
        }
        if (toDelete != null) {
            TransferProvider.removeShareDirectory(toDelete);
        }
    }

    private void dismissProgress(Task task) {
        Runnable dismiss = task.dismissProgress;
        if (dismiss != null) {
            task.dismissProgress = null;
            try { dismiss.run(); } catch (RuntimeException ignored) {}
        }
    }

    private void closeBridge(String serviceId) {
        if (bridge != null && serviceId != null && !serviceId.isEmpty()) {
            try { bridge.closeShare(serviceId); } catch (RuntimeException ignored) {}
        }
    }

    private void revokeUris(List<Uri> uris) {
        Context context = host.context();
        if (context == null || uris == null) return;
        for (Uri uri : uris) {
            try { context.revokeUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION); }
            catch (RuntimeException ignored) {}
        }
    }

    static Intent buildShareIntent(ValidatedRequest validated, ArrayList<Uri> uris) {
        String type = resolveIntentMimeType(validated.files);
        Intent intent = new Intent(uris.size() > 1 ? Intent.ACTION_SEND_MULTIPLE : Intent.ACTION_SEND).setType(type);
        if (!validated.text.isEmpty()) intent.putExtra(Intent.EXTRA_TEXT, validated.text);
        if (!validated.title.isEmpty()) intent.putExtra(Intent.EXTRA_SUBJECT, validated.title);
        if (uris.size() == 1) {
            intent.putExtra(Intent.EXTRA_STREAM, uris.get(0));
        } else if (uris.size() > 1) {
            intent.putParcelableArrayListExtra(Intent.EXTRA_STREAM, uris);
        }
        if (!uris.isEmpty()) {
            ClipData clip = ClipData.newRawUri("Shared file", uris.get(0));
            for (int i = 1; i < uris.size(); i++) {
                clip.addItem(new ClipData.Item(uris.get(i)));
            }
            intent.setClipData(clip);
            intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        }
        return intent;
    }

    static String resolveIntentMimeType(List<FileSpec> files) {
        if (files == null || files.isEmpty()) return "*/*";
        String first = baseMimeType(files.get(0).mediaType);
        if (files.size() == 1) return first;
        for (int i = 1; i < files.size(); i++) {
            if (!first.equals(baseMimeType(files.get(i).mediaType))) {
                return "*/*";
            }
        }
        return first;
    }

    private static String baseMimeType(String mediaType) {
        if (mediaType == null) return "application/octet-stream";
        String trimmed = mediaType.trim().toLowerCase(Locale.ROOT);
        int semi = trimmed.indexOf(';');
        if (semi >= 0) trimmed = trimmed.substring(0, semi).trim();
        return trimmed.isEmpty() ? "application/octet-stream" : trimmed;
    }

    private static boolean isRevokedOrCancelled(Exception error) {
        if (error instanceof OperationCanceledException) return true;
        String message = error.getMessage();
        return REVOKED_MESSAGE.equals(message) || UNAVAILABLE_MESSAGE.equals(message) || "context canceled".equals(message);
    }

    static ValidatedRequest validateRequest(JSONObject share) {
        if (share == null) return null;
        JSONArray inlineFiles = share.optJSONArray("files");
        if (inlineFiles != null && inlineFiles.length() > 0) return null;
        JSONArray streamFiles = share.optJSONArray("streamFiles");
        if (streamFiles == null || streamFiles.length() == 0 || streamFiles.length() > MAX_FILES) return null;
        String title = share.optString("title");
        String text = share.optString("text");
        if (!validPlainText(title, MAX_TITLE_BYTES) || !validNoNulText(text, MAX_TEXT_BYTES)) return null;

        List<FileSpec> specs = new ArrayList<>(streamFiles.length());
        long total = 0L;
        for (int i = 0; i < streamFiles.length(); i++) {
            JSONObject entry = streamFiles.optJSONObject(i);
            if (entry == null) return null;
            String name = entry.optString("name");
            String mediaType = entry.optString("mediaType");
            long size = entry.optLong("size", -1L);
            if (!TransferProvider.validShareFileName(name) || !validMediaType(mediaType)
                    || size < 0 || size > MAX_STREAM_BYTES || size > MAX_STREAM_BYTES - total) {
                return null;
            }
            total += size;
            specs.add(new FileSpec(name, mediaType, size));
        }
        return new ValidatedRequest(title, text, Collections.unmodifiableList(specs), total);
    }

    private static boolean validPlainText(String value, int maxBytes) {
        if (value == null) return false;
        if (value.getBytes(StandardCharsets.UTF_8).length > maxBytes) return false;
        for (int i = 0; i < value.length(); ) {
            char c = value.charAt(i);
            if (Character.isHighSurrogate(c)) {
                if (i + 1 >= value.length() || !Character.isLowSurrogate(value.charAt(i + 1))) return false;
                int cp = Character.toCodePoint(c, value.charAt(i + 1));
                if (Character.isISOControl(cp)) return false;
                i += 2;
            } else if (Character.isLowSurrogate(c)) {
                return false;
            } else {
                if (Character.isISOControl(c)) return false;
                i++;
            }
        }
        return true;
    }

    private static boolean validNoNulText(String value, int maxBytes) {
        if (value == null) return false;
        if (value.getBytes(StandardCharsets.UTF_8).length > maxBytes) return false;
        for (int i = 0; i < value.length(); ) {
            char c = value.charAt(i);
            if (c == '\0') return false;
            if (Character.isHighSurrogate(c)) {
                if (i + 1 >= value.length() || !Character.isLowSurrogate(value.charAt(i + 1))) return false;
                i += 2;
            } else if (Character.isLowSurrogate(c)) {
                return false;
            } else {
                i++;
            }
        }
        return true;
    }

    private static boolean validMediaType(String type) {
        if (type == null || type.isEmpty() || !validPlainText(type, MAX_MEDIA_TYPE_BYTES)) return false;
        return type.matches("[A-Za-z0-9!#$&^_.+-]+/[A-Za-z0-9!#$&^_.+-]+(?:;[^\\r\\n\\x00-\\x1f]*)?");
    }
}
