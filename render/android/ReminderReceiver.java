package dev.gofastr.nativeui;

import android.app.*;
import android.content.*;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.drawable.Icon;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.service.notification.StatusBarNotification;
import android.util.Base64;
import android.util.Log;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.text.SimpleDateFormat;
import java.util.*;

/** App-scoped local reminders. Inexact alarms need no special alarm permission. */
public final class ReminderReceiver extends BroadcastReceiver {
    private static final String CHANNEL = "gofastr.reminders";
    private static final String DELIVER = "gofastr.reminder";
    private static final String ACTION_ID = "gofastr.reminder.action";
    private static final String TAP_TOKEN = "gofastr.reminder.tap-token";
    static final String REPLY = "gofastr.reminder.reply";
    private static final int MAX_REPLY_BYTES = 1024;
    static final int MAX_ATTACHMENT_BYTES = 1 << 20;
    static final int MAX_ATTACHMENT_DIMENSION = 2048;
    static final int MAX_ATTACHMENT_PIXELS = 4 << 20;
    static final int MAX_ATTACHMENT_ALT_BYTES = 200;
    private static final int MAX_ATTACHMENT_ENCODED_CHARS = ((MAX_ATTACHMENT_BYTES + 2) / 3) * 4;
    private static final int MAX_DELIVERY_DIMENSION = 512;
    private static final int MAX_DELIVERY_PIXELS = 256 * 512;
    private static final String ATTACHMENTS_DIR = "gofastr-reminders";
    private static final String ATTACHMENT_FILE = "attachmentFile";
    private static final String ATTACHMENT_ALT = "attachmentAlt";
    private static final int NOTIFICATION_ID = 1;
    private static final int MAX_ACTIONS = 3;
    private static final long DAY = 24 * 60 * 60 * 1000L;
    private static final int MAX_WEBVIEW_PENDING = 64;

    private static final class AttachmentData {
        final String extension;
        final byte[] bytes;
        final String altText;

        AttachmentData(String extension, byte[] bytes, String altText) {
            this.extension = extension;
            this.bytes = bytes;
            this.altText = altText;
        }
    }

    static final class PreparedSchedule {
        final long when;
        final AttachmentData attachment;

        PreparedSchedule(long when, AttachmentData attachment) {
            this.when = when;
            this.attachment = attachment;
        }
    }

    private static final class Api31 {
        static void setContentDescription(Notification.BigPictureStyle style, CharSequence description) {
            style.setContentDescription(description);
        }
    }

    static PreparedSchedule prepareSchedule(JSONObject request, long now) throws Exception {
        interval(request);
        validateActions(request);
        badgeCount(request);
        AttachmentData attachment = parseAttachment(request);
        SimpleDateFormat format = new SimpleDateFormat("yyyy-MM-dd HH:mm", Locale.ROOT);
        format.setLenient(false);
        String local = request.getString("date") + " " + request.getString("time");
        Date time = format.parse(local);
        if (time == null || !format.format(time).equals(local)) throw new IllegalArgumentException("This local time does not exist");
        if (time.getTime() <= now) throw new IllegalArgumentException("Choose a future reminder time");
        return new PreparedSchedule(time.getTime(), attachment);
    }

    static long firstTime(JSONObject request, long now) throws Exception {
        return prepareSchedule(request, now).when;
    }

    private static long interval(JSONObject request) {
        if (!request.has("repeat")) return 0;
        Object repeat = request.opt("repeat");
        if ("".equals(repeat)) return 0;
        if ("every-24-hours".equals(repeat)) return DAY;
        if ("every-7-days".equals(repeat)) return 7 * DAY;
        throw new IllegalArgumentException("Unsupported reminder repeat interval");
    }

    private static int boundedInt(JSONObject object, String key, int maximum, int fallback) {
        if (!object.has(key)) return fallback;
        Object value = object.opt(key);
        if (!(value instanceof Integer) || (int) value < 0 || (int) value > maximum) {
            throw new IllegalArgumentException("Invalid reminder " + key);
        }
        return (int) value;
    }

    private static int badgeCount(JSONObject request) {
        return boundedInt(request, "badgeCount", 9999, -1);
    }

    static int deliverySampleSize(int width, int height) {
        int sample = 1;
        while (width / sample > MAX_DELIVERY_DIMENSION
                || height / sample > MAX_DELIVERY_DIMENSION
                || (long) (width / sample) * (long) (height / sample) > MAX_DELIVERY_PIXELS) {
            sample <<= 1;
        }
        return sample;
    }

    private static int base64Value(char c) {
        if (c >= 'A' && c <= 'Z') return c - 'A';
        if (c >= 'a' && c <= 'z') return c - 'a' + 26;
        if (c >= '0' && c <= '9') return c - '0' + 52;
        if (c == '+') return 62;
        if (c == '/') return 63;
        return -1;
    }

    private static byte[] decodeStrictBase64(String encoded) {
        if (encoded == null || encoded.isEmpty() || encoded.length() > MAX_ATTACHMENT_ENCODED_CHARS
                || (encoded.length() & 3) != 0) {
            throw new IllegalArgumentException("Invalid reminder attachment encoding");
        }
        int len = encoded.length();
        int pad = 0;
        if (encoded.charAt(len - 1) == '=') {
            pad = 1;
            if (encoded.charAt(len - 2) == '=') pad = 2;
        } else if (encoded.charAt(len - 2) == '=') {
            throw new IllegalArgumentException("Invalid reminder attachment encoding");
        }
        int dataEnd = len - pad;
        for (int i = 0; i < dataEnd; i++) {
            if (base64Value(encoded.charAt(i)) < 0) {
                throw new IllegalArgumentException("Invalid reminder attachment encoding");
            }
        }
        if (pad == 1 && (base64Value(encoded.charAt(dataEnd - 1)) & 0x03) != 0) {
            throw new IllegalArgumentException("Invalid reminder attachment encoding");
        }
        if (pad == 2 && (base64Value(encoded.charAt(dataEnd - 1)) & 0x0F) != 0) {
            throw new IllegalArgumentException("Invalid reminder attachment encoding");
        }
        byte[] decoded = Base64.decode(encoded, Base64.NO_WRAP);
        if (decoded == null || decoded.length < 1 || decoded.length > MAX_ATTACHMENT_BYTES) {
            throw new IllegalArgumentException("Invalid reminder attachment size");
        }
        return decoded;
    }

    private static boolean matchesImageHeader(byte[] bytes, String mediaType) {
        if ("image/png".equals(mediaType)) {
            return bytes.length >= 8
                    && (bytes[0] & 0xFF) == 0x89
                    && bytes[1] == 'P'
                    && bytes[2] == 'N'
                    && bytes[3] == 'G'
                    && bytes[4] == 0x0D
                    && bytes[5] == 0x0A
                    && bytes[6] == 0x1A
                    && bytes[7] == 0x0A;
        }
        if ("image/jpeg".equals(mediaType)) {
            return bytes.length >= 3
                    && (bytes[0] & 0xFF) == 0xFF
                    && (bytes[1] & 0xFF) == 0xD8
                    && (bytes[2] & 0xFF) == 0xFF;
        }
        return false;
    }

    private static AttachmentData parseAttachment(JSONObject request) {
        if (request.isNull("attachment")) return null;
        Object raw = request.opt("attachment");
        if (!(raw instanceof JSONObject)) {
            throw new IllegalArgumentException("Invalid reminder attachment");
        }
        JSONObject attachment = (JSONObject) raw;
        Object rawType = attachment.opt("mediaType");
        if (!(rawType instanceof String)) {
            throw new IllegalArgumentException("Invalid reminder attachment mediaType");
        }
        String mediaType = (String) rawType;
        String extension;
        if ("image/png".equals(mediaType)) extension = "png";
        else if ("image/jpeg".equals(mediaType)) extension = "jpg";
        else throw new IllegalArgumentException("Unsupported reminder attachment mediaType");

        String altText = "";
        if (!attachment.isNull("altText")) {
            Object rawAlt = attachment.opt("altText");
            if (!(rawAlt instanceof String)) {
                throw new IllegalArgumentException("Invalid reminder attachment altText");
            }
            altText = (String) rawAlt;
            if (!altText.isEmpty() && !validPlainText(altText, MAX_ATTACHMENT_ALT_BYTES)) {
                throw new IllegalArgumentException("Invalid reminder attachment altText");
            }
        }

        Object rawData = attachment.opt("data");
        if (!(rawData instanceof String)) {
            throw new IllegalArgumentException("Invalid reminder attachment data");
        }
        byte[] bytes = decodeStrictBase64((String) rawData);
        if (!matchesImageHeader(bytes, mediaType)) {
            throw new IllegalArgumentException("Reminder attachment content does not match mediaType");
        }
        BitmapFactory.Options bounds = new BitmapFactory.Options();
        bounds.inJustDecodeBounds = true;
        BitmapFactory.decodeByteArray(bytes, 0, bytes.length, bounds);
        if (bounds.outWidth < 1 || bounds.outHeight < 1
                || bounds.outWidth > MAX_ATTACHMENT_DIMENSION
                || bounds.outHeight > MAX_ATTACHMENT_DIMENSION
                || (long) bounds.outWidth * (long) bounds.outHeight > MAX_ATTACHMENT_PIXELS) {
            throw new IllegalArgumentException("Invalid reminder attachment dimensions");
        }
        if (bounds.outMimeType != null && !mediaType.equals(bounds.outMimeType)) {
            throw new IllegalArgumentException("Reminder attachment mediaType mismatch");
        }
        BitmapFactory.Options decode = new BitmapFactory.Options();
        decode.inPreferredConfig = Bitmap.Config.ARGB_8888;
        decode.inSampleSize = deliverySampleSize(bounds.outWidth, bounds.outHeight);
        Bitmap decoded = BitmapFactory.decodeByteArray(bytes, 0, bytes.length, decode);
        if (decoded == null) {
            throw new IllegalArgumentException("Invalid reminder attachment image");
        }
        int decodedWidth = decoded.getWidth();
        int decodedHeight = decoded.getHeight();
        decoded.recycle();
        if (decodedWidth < 1 || decodedHeight < 1) {
            throw new IllegalArgumentException("Invalid reminder attachment image");
        }
        return new AttachmentData(extension, bytes, altText);
    }

    private static String attachmentHash(String id) {
        try {
            byte[] digest = MessageDigest.getInstance("SHA-256").digest(id.getBytes(StandardCharsets.UTF_8));
            StringBuilder hex = new StringBuilder(32);
            for (int i = 0; i < 16; i++) {
                int v = digest[i] & 0xFF;
                hex.append(Character.forDigit(v >>> 4, 16));
                hex.append(Character.forDigit(v & 0x0F, 16));
            }
            return hex.toString();
        } catch (NoSuchAlgorithmException unavailable) {
            throw new IllegalStateException("SHA-256 unavailable", unavailable);
        }
    }

    private static boolean validAttachmentFileName(String name) {
        if (name == null) return false;
        int dot = name.lastIndexOf('.');
        if (dot != 69) return false;
        String ext = name.substring(dot);
        if (!".png".equals(ext) && !".jpg".equals(ext)) return false;
        for (int i = 0; i < 69; i++) {
            char c = name.charAt(i);
            boolean hyphen = (i == 32 || i == 41 || i == 46 || i == 51 || i == 56);
            if (hyphen) {
                if (c != '-') return false;
            } else if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) {
                return false;
            }
        }
        return true;
    }

    private static File attachmentsDir(Context context) throws IOException {
        File filesDir = context.getFilesDir();
        if (filesDir == null) throw new IOException("App storage unavailable");
        return new File(filesDir, ATTACHMENTS_DIR);
    }

    private static File resolveAttachmentFile(Context context, String fileName) throws IOException {
        if (fileName == null || !validAttachmentFileName(fileName)) return null;
        File base = attachmentsDir(context).getCanonicalFile();
        File resolved = new File(base, fileName).getCanonicalFile();
        File parent = resolved.getParentFile();
        if (parent == null || !parent.equals(base)) return null;
        return resolved;
    }

    private static String stageAttachment(Context context, String id, AttachmentData attachment) throws IOException {
        File dir = attachmentsDir(context);
        if (!dir.isDirectory() && !dir.mkdirs() && !dir.isDirectory()) {
            throw new IOException("Cannot create reminder attachments directory");
        }
        File canonicalDir = dir.getCanonicalFile();
        String fileName = attachmentHash(id) + "-" + UUID.randomUUID() + "." + attachment.extension;
        if (!validAttachmentFileName(fileName)) {
            throw new IOException("Invalid reminder attachment name");
        }
        File target = new File(canonicalDir, fileName).getCanonicalFile();
        if (!canonicalDir.equals(target.getParentFile())) {
            throw new IOException("Attachment escapes private directory");
        }
        File tmp = new File(canonicalDir, ".tmp-" + UUID.randomUUID() + "." + attachment.extension);
        boolean moved = false;
        try {
            try (FileOutputStream out = new FileOutputStream(tmp)) {
                out.write(attachment.bytes);
                out.flush();
                out.getFD().sync();
            }
            if (!tmp.renameTo(target)) {
                throw new IOException("Cannot finalize reminder attachment");
            }
            moved = true;
            return fileName;
        } finally {
            if (!moved) {
                tmp.delete();
            }
        }
    }

    private static void deleteAttachmentFile(Context context, String fileName) {
        if (fileName == null || fileName.isEmpty()) return;
        try {
            File file = resolveAttachmentFile(context, fileName);
            if (file != null && file.isFile()) {
                file.delete();
            }
        } catch (Exception ignored) {
        }
    }

    private static void pruneOrphanAttachments(Context context) {
        try {
            File filesDir = context.getFilesDir();
            if (filesDir == null) return;
            File dir = new File(filesDir, ATTACHMENTS_DIR);
            if (!dir.isDirectory()) return;
            File[] children = dir.listFiles();
            if (children == null || children.length == 0) return;
            File canonicalDir = dir.getCanonicalFile();
            Set<String> referenced = new HashSet<>();
            for (Object value : store(context).getAll().values()) {
                if (!(value instanceof String)) return;
                String fileName = new JSONObject((String) value).optString(ATTACHMENT_FILE);
                if (validAttachmentFileName(fileName)) {
                    referenced.add(fileName);
                }
            }
            for (File child : children) {
                if (referenced.contains(child.getName()) || !child.isFile()) continue;
                File canonical = child.getCanonicalFile();
                if (canonicalDir.equals(canonical.getParentFile())) {
                    child.delete();
                }
            }
        } catch (Exception ignored) {
        }
    }

    private static Bitmap loadAttachmentBitmap(Context context, String fileName) {
        if (fileName == null || fileName.isEmpty()) return null;
        try {
            File file = resolveAttachmentFile(context, fileName);
            if (file == null || !file.isFile()) return null;
            long len = file.length();
            if (len < 1 || len > MAX_ATTACHMENT_BYTES) return null;
            BitmapFactory.Options bounds = new BitmapFactory.Options();
            bounds.inJustDecodeBounds = true;
            BitmapFactory.decodeFile(file.getPath(), bounds);
            if (bounds.outWidth < 1 || bounds.outHeight < 1
                    || bounds.outWidth > MAX_ATTACHMENT_DIMENSION
                    || bounds.outHeight > MAX_ATTACHMENT_DIMENSION
                    || (long) bounds.outWidth * (long) bounds.outHeight > MAX_ATTACHMENT_PIXELS) {
                return null;
            }
            BitmapFactory.Options decode = new BitmapFactory.Options();
            decode.inPreferredConfig = Bitmap.Config.ARGB_8888;
            decode.inSampleSize = deliverySampleSize(bounds.outWidth, bounds.outHeight);
            Bitmap bitmap = BitmapFactory.decodeFile(file.getPath(), decode);
            if (bitmap == null || bitmap.getWidth() < 1 || bitmap.getHeight() < 1) {
                if (bitmap != null) bitmap.recycle();
                return null;
            }
            return bitmap;
        } catch (Exception | OutOfMemoryError e) {
            Log.w("gofastr-native", "reminder attachment unavailable", e);
            return null;
        }
    }

    private static JSONObject replyInput(JSONObject action) {
        if (!action.has("reply")) return null;
        Object raw = action.opt("reply");
        if (!(raw instanceof JSONObject)) throw new IllegalArgumentException("Invalid reminder reply");
        JSONObject input = (JSONObject) raw;
        if (!(input.opt("placeholder") instanceof String) || !validPlainText(input.optString("placeholder"), 48)) {
            throw new IllegalArgumentException("Invalid reminder reply placeholder");
        }
        return input;
    }

    private static int replyLimit(JSONObject input) {
        int max = boundedInt(input, "maxBytes", MAX_REPLY_BYTES, 0);
        return max == 0 ? MAX_REPLY_BYTES : max;
    }

    private static void validateActions(JSONObject request) {
        if (!request.has("actions")) return;
        Object raw = request.opt("actions");
        if (raw == null) return;
        if (!(raw instanceof JSONArray)) throw new IllegalArgumentException("Invalid reminder actions");
        JSONArray actions = (JSONArray) raw;
        if (actions.length() > MAX_ACTIONS) throw new IllegalArgumentException("Too many reminder actions");
        Set<String> seen = new HashSet<>();
        for (int i = 0; i < actions.length(); i++) {
            JSONObject action = actions.optJSONObject(i);
            if (action == null) throw new IllegalArgumentException("Invalid reminder action");
            String actionId = action.optString("id");
            if (!(action.opt("id") instanceof String) || !validActionId(actionId) || !seen.add(actionId)) {
                throw new IllegalArgumentException("Invalid reminder action identifier");
            }
            if (!(action.opt("label") instanceof String) || !validPlainText(action.optString("label"), 48)) {
                throw new IllegalArgumentException("Invalid reminder action label");
            }
            JSONObject input = replyInput(action);
            if (input != null) replyLimit(input);
            if (!(action.opt("route") instanceof String) || validLocalRoute(action.optString("route")) == null) {
                throw new IllegalArgumentException("Invalid reminder action route");
            }
        }
    }

    private static boolean validActionId(String id) {
        if (id == null || id.isEmpty() || id.length() > 64) return false;
        for (int i = 0; i < id.length(); i++) {
            char c = id.charAt(i);
            boolean ok = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
                    || c == '.' || c == '_' || c == ':' || c == '-';
            if (!ok) return false;
        }
        return true;
    }

    private static boolean validPlainText(String value, int maxBytes) {
        if (value == null || value.length() > maxBytes) return false;
        boolean visible = false;
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            if (Character.isISOControl(cp) || Character.getType(cp) == Character.SURROGATE) return false;
            if (!Character.isWhitespace(cp) && !Character.isSpaceChar(cp)) visible = true;
            i += Character.charCount(cp);
        }
        return visible && value.getBytes(StandardCharsets.UTF_8).length <= maxBytes;
    }

    private static boolean validActionIndex(String segment) {
        if (segment == null || segment.length() != 1) return false;
        int index = segment.charAt(0) - '0';
        return index >= 0 && index < MAX_ACTIONS;
    }

    private static String validLocalRoute(String route) {
        if (!validPlainText(route, 4096) || !route.startsWith("/") || route.startsWith("//")
                || route.contains("\\") || route.contains("#")) return null;
        try {
            URI parsed = URI.create(route);
            if (parsed.isAbsolute() || parsed.getRawAuthority() != null || parsed.getRawFragment() != null) return null;
            return route;
        } catch (IllegalArgumentException invalid) { return null; }
    }

    static int actionRequestCode(String id, int index) {
        // Reserve 0 for the body tap and encode (id, index) so actions on the same
        // reminder never collide.
        return ((id.hashCode() & 0x1fffffff) << 2) | ((index & 0x3) + 1);
    }

    private static SharedPreferences store(Context context) {
        return context.getSharedPreferences(CHANNEL, Context.MODE_PRIVATE);
    }

    private static Uri.Builder reminderUri(Context context, String id) {
        return new Uri.Builder().scheme("gofastr-reminder").authority(context.getPackageName()).appendPath(id);
    }

    private static PendingIntent pending(Context context, String id, String occurrence, int flags) {
        Uri.Builder uri = reminderUri(context, id);
        // Older one-shot alarms and records have no occurrence segment.
        if (!occurrence.isEmpty()) uri.appendPath(occurrence);
        Intent intent = new Intent(context, ReminderReceiver.class).setAction(DELIVER).setData(uri.build());
        return PendingIntent.getBroadcast(context, 0, intent, flags | PendingIntent.FLAG_IMMUTABLE);
    }

    private static AlarmManager alarms(Context context) {
        return (AlarmManager) context.getSystemService(Context.ALARM_SERVICE);
    }

    private static NotificationManager notifications(Context context) {
        return (NotificationManager) context.getSystemService(Context.NOTIFICATION_SERVICE);
    }

    static boolean notificationsEnabled(Context context) {
        NotificationManager manager = notifications(context);
        if (!manager.areNotificationsEnabled()) return false;
        NotificationChannel channel = Build.VERSION.SDK_INT >= 26 ? manager.getNotificationChannel(CHANNEL) : null;
        return channel == null || channel.getImportance() != NotificationManager.IMPORTANCE_NONE;
    }

    private static void arm(Context context, String id, String occurrence, long when) {
        alarms(context).setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, when, pending(context, id, occurrence, 0));
    }

    private static void disarm(Context context, String id, String occurrence) {
        PendingIntent alarm = pending(context, id, occurrence, PendingIntent.FLAG_NO_CREATE);
        if (alarm != null) {
            alarms(context).cancel(alarm);
            alarm.cancel();
        }
    }

    private static void save(SharedPreferences store, String id, String value, String previous) {
        if (store.edit().putString(id, value).commit()) return;
        // SharedPreferences updates its in-memory state even if the disk write fails.
        store.edit().putString(id, previous).commit();
        throw new IllegalStateException("Cannot store reminder");
    }

    static boolean exists(Context context, String id) {
        return store(context).contains(id);
    }

    static void schedule(Context context, JSONObject request, long when) throws Exception {
        schedule(context, request, when, parseAttachment(request));
    }

    static void schedule(Context context, JSONObject request, PreparedSchedule prepared) throws Exception {
        schedule(context, request, prepared.when, prepared.attachment);
    }

    private static void schedule(Context context, JSONObject request, long when, AttachmentData attachment) throws Exception {
        String id = request.getString("identifier");
        JSONObject next = JSON.copy(request);
        next.remove("attachment");
        next.remove(ATTACHMENT_FILE);
        next.remove(ATTACHMENT_ALT);
        String stagedFile = null;
        if (attachment != null) {
            stagedFile = stageAttachment(context, id, attachment);
            next.put(ATTACHMENT_FILE, stagedFile);
            if (!attachment.altText.isEmpty()) {
                next.put(ATTACHMENT_ALT, attachment.altText);
            }
        }
        try {
            replaceAlarm(context, id, next, when, store(context).getString(id, null), stagedFile);
        } catch (Exception e) {
            if (stagedFile != null) deleteAttachmentFile(context, stagedFile);
            throw e;
        }
    }

    static boolean scheduleWebView(Context context, JSONObject request, long when) throws Exception {
        if (!request.isNull("attachment")) {
            throw new IllegalArgumentException("WebView reminders do not support image attachments");
        }
        SharedPreferences reminders = store(context);
        String id = request.getString("identifier");
        String previous = reminders.getString(id, null);
        if (previous == null && reminders.getAll().size() >= MAX_WEBVIEW_PENDING) return false;
        JSONObject next = JSON.copy(request);
        next.remove("attachment");
        next.remove(ATTACHMENT_FILE);
        next.remove(ATTACHMENT_ALT);
        replaceAlarm(context, id, next, when, previous, null);
        return true;
    }

    // Calls from Services and onReceive run on the main thread. Arm first so a
    // scheduling failure keeps the old alarm, and give every occurrence a distinct
    // immutable PendingIntent so queued broadcasts cannot deliver the new record.
    private static void replaceAlarm(Context context, String id, JSONObject next, long when, String previous, String stagedFile) throws Exception {
        String oldOccurrence = "";
        String oldFile = "";
        if (previous != null) {
            JSONObject prev = new JSONObject(previous);
            oldOccurrence = prev.optString("occurrence");
            oldFile = prev.optString(ATTACHMENT_FILE);
        }
        String occurrence = UUID.randomUUID().toString();
        next.put("occurrence", occurrence);
        next.put("when", when);
        try {
            arm(context, id, occurrence, when);
            save(store(context), id, next.toString(), previous);
        } catch (RuntimeException e) {
            disarm(context, id, occurrence);
            if (stagedFile != null) deleteAttachmentFile(context, stagedFile);
            throw e;
        }
        if (previous != null) disarm(context, id, oldOccurrence);
        String nextFile = next.optString(ATTACHMENT_FILE);
        if (!oldFile.isEmpty() && !oldFile.equals(nextFile)) {
            deleteAttachmentFile(context, oldFile);
        }
    }

    static void cancel(Context context, String id) throws Exception {
        SharedPreferences store = store(context);
        String previous = store.getString(id, null);
        if (previous != null) {
            JSONObject prev = new JSONObject(previous);
            String occurrence = prev.optString("occurrence");
            String fileName = prev.optString(ATTACHMENT_FILE);
            save(store, id, null, previous);
            disarm(context, id, occurrence);
            deleteAttachmentFile(context, fileName);
        }
        notifications(context).cancel(id, NOTIFICATION_ID);
        pruneOrphanAttachments(context);
    }

    private static long nextTime(long scheduled, long now, long interval) {
        return now + interval - (now - scheduled) % interval;
    }

    private static void restore(Context context, long now) {
        for (Map.Entry<String, ?> entry : store(context).getAll().entrySet()) {
            try {
                String id = entry.getKey();
                String value = (String) entry.getValue();
                JSONObject saved = new JSONObject(value);
                long when = saved.getLong("when");
                if (when > now) {
                    arm(context, id, saved.optString("occurrence"), when);
                } else {
                    long repeat = interval(saved);
                    if (repeat == 0) {
                        save(store(context), id, null, value);
                        disarm(context, id, saved.optString("occurrence"));
                        deleteAttachmentFile(context, saved.optString(ATTACHMENT_FILE));
                    } else {
                        replaceAlarm(context, id, saved, nextTime(when, now, repeat), value, null);
                    }
                }
            } catch (Exception e) {
                Log.e("gofastr-native", "reminder restore failed", e);
            }
        }
        pruneOrphanAttachments(context);
    }

    @Override public void onReceive(Context context, Intent intent) {
        receive(context, intent, System.currentTimeMillis());
    }

    static void receive(Context context, Intent intent, long now) {
        if (Intent.ACTION_BOOT_COMPLETED.equals(intent.getAction()) || Intent.ACTION_MY_PACKAGE_REPLACED.equals(intent.getAction())) {
            restore(context, now);
            return;
        }
        if (!DELIVER.equals(intent.getAction()) || intent.getData() == null) return;
        List<String> path = intent.getData().getPathSegments();
        if (path.isEmpty() || path.size() > 2) return;
        String id = path.get(0);
        String occurrence = path.size() == 2 ? path.get(1) : "";
        String value = store(context).getString(id, null);
        if (value == null) return;
        try {
            JSONObject request = new JSONObject(value);
            if (!occurrence.equals(request.optString("occurrence"))) return;
            long when = request.getLong("when");
            if (when > now) {
                // The wall clock may have moved back since Android fired the alarm.
                arm(context, id, occurrence, when);
                return;
            }
            long repeat = interval(request);
            if (repeat == 0) {
                save(store(context), id, null, value);
                disarm(context, id, occurrence);
                try {
                    post(context, id, request);
                } finally {
                    deleteAttachmentFile(context, request.optString(ATTACHMENT_FILE));
                    pruneOrphanAttachments(context);
                }
            } else {
                replaceAlarm(context, id, request, nextTime(when, now, repeat), value, null);
                post(context, id, request);
            }
        } catch (Exception e) {
            Log.e("gofastr-native", "reminder delivery failed", e);
        }
    }

    /** Returns only a local route from a notification body or action tap intent. */
    public static String tapRoute(Context context, Intent intent) {
        if (intent == null || !intent.getBooleanExtra(DELIVER, false)) return null;
        Uri data = intent.getData();
        if (data == null || !"gofastr-reminder".equals(data.getScheme()) ||
                !context.getPackageName().equals(data.getAuthority())) return null;
        List<String> path = data.getPathSegments();
        if (path == null || path.isEmpty()) return null;
        if (path.size() == 3) {
            if (!"action".equals(path.get(1)) || !validActionIndex(path.get(2))) return null;
            if (!validActionId(intent.getStringExtra(ACTION_ID))) return null;
        } else if (path.size() != 1) {
            return null;
        }
        return validLocalRoute(intent.getStringExtra("route"));
    }

    /** Returns the validated action identifier for a notification action tap, or null. */
    public static String tapAction(Context context, Intent intent) {
        if (tapRoute(context, intent) == null) return null;
        List<String> path = intent.getData().getPathSegments();
        if (path == null || path.size() != 3) return null;
        return intent.getStringExtra(ACTION_ID);
    }

    private static Notification matchingDelivery(Context context, Intent intent, StatusBarNotification[] displayed) {
        if (tapRoute(context, intent) == null) return null;
        Uri data = intent.getData();
        String token = data.getFragment();
        if (token == null || token.isEmpty()) return null;
        String id = data.getPathSegments().get(0);
        // The launched activity is exported. Trust the token on the active
        // notification, which survives process death and changes on replacement.
        for (StatusBarNotification active : displayed) {
            if (active.getId() == NOTIFICATION_ID && id.equals(active.getTag())
                    && token.equals(active.getNotification().extras.getString(TAP_TOKEN))) {
                return active.getNotification();
            }
        }
        return null;
    }

    /** Dismisses only the displayed delivery that issued the tap. */
    static void dismissNotification(Context context, Intent intent) {
        NotificationManager manager = notifications(context);
        if (manager != null && matchingDelivery(context, intent, manager.getActiveNotifications()) != null) {
            manager.cancel(intent.getData().getPathSegments().get(0), NOTIFICATION_ID);
        }
    }

    // Cancellation is asynchronous. Keep claims across process restarts until
    // the corresponding deliveries disappear from the active notification list.
    private static boolean recordClaim(SharedPreferences claims, String token, StatusBarNotification[] displayed) {
        Set<String> expired = new HashSet<>(claims.getAll().keySet());
        for (StatusBarNotification active : displayed) {
            expired.remove(active.getNotification().extras.getString(TAP_TOKEN));
        }
        SharedPreferences.Editor edit = claims.edit();
        for (String old : expired) edit.putString(old, null);
        return edit.putString(token, "1").commit();
    }

    // The exported activity can receive arbitrary intents. Bind the action, route
    // and limit to the displayed delivery before reading any RemoteInput text.
    static synchronized JSONObject takeReply(Context context, Intent intent) {
        try {
            NotificationManager manager = notifications(context);
            if (manager == null) return null;
            StatusBarNotification[] displayed = manager.getActiveNotifications();
            Notification active = matchingDelivery(context, intent, displayed);
            if (active == null) return null;
            List<String> path = intent.getData().getPathSegments();
            if (path.size() != 3) return null;
            String key = REPLY + "." + path.get(2);
            String action = intent.getStringExtra(ACTION_ID);
            String route = intent.getStringExtra("route");
            if (!action.equals(active.extras.getString(key)) ||
                    !route.equals(active.extras.getString(key + ".route"))) return null;
            int limit = active.extras.getInt(key + ".limit", 0);
            if (limit <= 0 || limit > MAX_REPLY_BYTES) return null;
            Bundle results = RemoteInput.getResultsFromIntent(intent);
            CharSequence raw = results == null ? null : results.getCharSequence(REPLY);
            if (raw == null) return null;
            SharedPreferences claims = context.getSharedPreferences(CHANNEL + ".claimed", Context.MODE_PRIVATE);
            String token = intent.getData().getFragment();
            if (claims.contains(token)) return null;
            boolean claimed = recordClaim(claims, token, displayed);
            // End SystemUI's sending state even if storage or text validation fails.
            manager.cancel(path.get(0), NOTIFICATION_ID);
            if (!claimed || raw.length() > limit) return null;
            String text = raw.toString();
            if (!validPlainText(text, limit)) return null;
            return JSON.object("identifier", path.get(0), "actionId", action, "route", route, "text", text);
        } catch (RuntimeException malformed) {
            return null;
        }
    }

    private static Intent launchIntent(Context context, String id, String route, String token, String actionId, int actionIndex) {
        Intent launch = context.getPackageManager().getLaunchIntentForPackage(context.getPackageName());
        if (launch == null) return null;
        Uri.Builder uri = reminderUri(context, id);
        if (actionId != null) uri.appendPath("action").appendPath(String.valueOf(actionIndex));
        launch.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP | Intent.FLAG_ACTIVITY_CLEAR_TOP)
                .setData(uri.fragment(token).build()).putExtra(DELIVER, true).putExtra("route", route);
        if (actionId != null) launch.putExtra(ACTION_ID, actionId);
        return launch;
    }

    private static void post(Context context, String id, JSONObject request) {
        if (!notificationsEnabled(context)) return;
        NotificationManager manager = notifications(context);
        validateActions(request);
        int badge = badgeCount(request);
        if (Build.VERSION.SDK_INT >= 26) {
            NotificationChannel channel = new NotificationChannel(CHANNEL, "Reminders", NotificationManager.IMPORTANCE_DEFAULT);
            channel.setShowBadge(true);
            manager.createNotificationChannel(channel);
        }
        String token = UUID.randomUUID().toString();
        Intent launch = launchIntent(context, id, request.optString("route"), token, null, -1);
        if (launch == null) return;
        PendingIntent tap = PendingIntent.getActivity(context, 0, launch, PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        Notification.Builder builder = Build.VERSION.SDK_INT >= 26 ? new Notification.Builder(context, CHANNEL) : new Notification.Builder(context);
        String body = request.optString("body");
        builder.setSmallIcon(android.R.drawable.ic_popup_reminder).setContentTitle(request.optString("title"))
                .setContentText(body)
                .setAutoCancel(true).setContentIntent(tap);
        Bitmap picture = loadAttachmentBitmap(context, request.optString(ATTACHMENT_FILE));
        if (picture != null) {
            Notification.BigPictureStyle style = new Notification.BigPictureStyle()
                    .bigPicture(picture)
                    .bigLargeIcon((Bitmap) null);
            if (!body.isEmpty()) style.setSummaryText(body);
            String altText = request.optString(ATTACHMENT_ALT);
            if (Build.VERSION.SDK_INT >= 31 && !altText.isEmpty()) {
                Api31.setContentDescription(style, altText);
            }
            builder.setStyle(style);
        } else {
            builder.setStyle(new Notification.BigTextStyle().bigText(body));
        }
        if (badge >= 0) builder.setNumber(badge);
        builder.getExtras().putString(TAP_TOKEN, token);
        JSONArray actions = JSON.array(request, "actions");
        for (int i = 0; i < actions.length(); i++) {
            JSONObject action = actions.optJSONObject(i);
            String actionId = action.optString("id");
            String label = action.optString("label");
            String route = action.optString("route");
            Intent actionLaunch = launchIntent(context, id, route, token, actionId, i);
            if (actionLaunch == null) continue;
            JSONObject input = replyInput(action);
            int flags = PendingIntent.FLAG_UPDATE_CURRENT;
            if (input == null) {
                flags |= PendingIntent.FLAG_IMMUTABLE;
            } else {
                // Only an explicit launcher in this package may accept system fill-in data.
                String pkg = context.getPackageName();
                if (actionLaunch.getComponent() == null || !pkg.equals(actionLaunch.getComponent().getPackageName())) continue;
                actionLaunch.setPackage(pkg).putExtra(REPLY, true);
                if (Build.VERSION.SDK_INT >= 31) flags |= PendingIntent.FLAG_MUTABLE;
                String key = REPLY + "." + i;
                builder.getExtras().putString(key, actionId);
                builder.getExtras().putString(key + ".route", route);
                builder.getExtras().putInt(key + ".limit", replyLimit(input));
            }
            PendingIntent actionTap = PendingIntent.getActivity(context, actionRequestCode(id, i), actionLaunch, flags);
            Notification.Action.Builder button = new Notification.Action.Builder((Icon) null, label, actionTap);
            if (input != null) {
                button.addRemoteInput(new RemoteInput.Builder(REPLY).setLabel(input.optString("placeholder")).build());
            }
            builder.addAction(button.build());
        }
        manager.notify(id, NOTIFICATION_ID, builder.build());
    }
}
