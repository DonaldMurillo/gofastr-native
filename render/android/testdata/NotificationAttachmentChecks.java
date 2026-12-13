package dev.gofastr.nativeui;

import android.app.*;
import android.content.*;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.os.Build;
import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.*;

/** Controlled JVM checks for Android local reminder image attachments. */
public final class NotificationAttachmentChecks {
    private static final long DAY = 86_400_000L;

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static String readFixture(Path fixturesDir, String name) throws Exception {
        return Files.readString(fixturesDir.resolve(name), StandardCharsets.UTF_8);
    }

    private static List<String> stagedFiles(File filesDir) {
        File dir = new File(filesDir, "gofastr-reminders");
        String[] list = dir.list();
        if (list == null) return Collections.emptyList();
        List<String> names = new ArrayList<>(Arrays.asList(list));
        Collections.sort(names);
        return names;
    }

    private static Alarm onlyAlarm(Context ctx) {
        check(ctx.alarms.active.size() == 1, "expected 1 armed alarm, got " + ctx.alarms.active.size());
        return ctx.alarms.active.values().iterator().next();
    }

    private static void expectReject(Context ctx, JSONObject req, long when, String label) {
        boolean firstRejected = false;
        try {
            ReminderReceiver.firstTime(req, 0);
        } catch (IllegalArgumentException expected) {
            firstRejected = true;
        } catch (Exception other) {
            throw new AssertionError(label + ": unexpected exception in firstTime: " + other, other);
        }
        check(firstRejected, label + ": firstTime accepted invalid attachment");

        boolean scheduleRejected = false;
        try {
            ReminderReceiver.schedule(ctx, req, when);
        } catch (IllegalArgumentException expected) {
            scheduleRejected = true;
        } catch (Exception other) {
            throw new AssertionError(label + ": unexpected exception in schedule: " + other, other);
        }
        check(scheduleRejected, label + ": schedule accepted invalid attachment");
    }

    public static void main(String[] args) throws Exception {
        TimeZone.setDefault(TimeZone.getTimeZone("UTC"));
        File filesDir = new File(System.getProperty("gofastr.test.filesDir"));
        Path fixturesDir = Path.of(System.getProperty("gofastr.test.fixturesDir"));

        JSONObject pngOneShot = new JSONObject(readFixture(fixturesDir, "png_oneshot.json"));
        JSONObject jpegRepeat = new JSONObject(readFixture(fixturesDir, "jpeg_repeat.json"));
        JSONObject largePng = new JSONObject(readFixture(fixturesDir, "large_png.json"));
        JSONObject plainReq = new JSONObject(readFixture(fixturesDir, "plain.json"));
        JSONObject pngAlt = new JSONObject(readFixture(fixturesDir, "png_alt.json"));
        String b64Png = readFixture(fixturesDir, "small_png.b64").trim();
        String b64Jpeg = readFixture(fixturesDir, "small_jpeg.b64").trim();
        String b64Bomb = readFixture(fixturesDir, "bomb_png.b64").trim();
        String b64Corrupt = readFixture(fixturesDir, "corrupt_png.b64").trim();
        String b64Oversized = readFixture(fixturesDir, "oversized_png.b64").trim();

        Context ctx = new Context(filesDir);
        String id = pngOneShot.getString("identifier");

        // 1. Go wire round-trip + PNG one-shot staging + API 34 BigPictureStyle delivery + cleanup.
        Build.VERSION.SDK_INT = 34;
        long when = ReminderReceiver.firstTime(pngOneShot, 0);
        ReminderReceiver.schedule(ctx, pngOneShot, when);
        List<String> files = stagedFiles(filesDir);
        check(files.size() == 1 && files.get(0).endsWith(".png"), "expected 1 staged .png file, got " + files);
        String storedRaw = ctx.prefs.getString(id, null);
        check(storedRaw != null, "missing persisted reminder");
        JSONObject stored = new JSONObject(storedRaw);
        check(!stored.has("attachment"), "SharedPreferences must not retain inline base64 attachment");
        check(files.get(0).equals(stored.optString("attachmentFile")), "stored attachmentFile mismatch");
        check("Receipt preview".equals(stored.optString("attachmentAlt")), "stored attachmentAlt mismatch");

        Alarm armed = onlyAlarm(ctx);
        ReminderReceiver.receive(ctx, armed.intent, when);
        check(ctx.notifications.posts == 1 && ctx.notifications.last != null, "PNG one-shot did not post");
        Notification posted = ctx.notifications.last;
        check(posted.style instanceof Notification.BigPictureStyle, "expected BigPictureStyle");
        Notification.BigPictureStyle picStyle = (Notification.BigPictureStyle) posted.style;
        check(picStyle.picture != null && picStyle.picture.getWidth() == 16 && picStyle.picture.getHeight() == 12,
                "wrong delivered PNG bitmap dimensions");
        check(picStyle.largeIconSet && picStyle.largeIcon == null, "expected bigLargeIcon(null)");
        check("Check the attached image".equals(String.valueOf(picStyle.summary)), "wrong summaryText");
        check("Receipt preview".equals(String.valueOf(picStyle.contentDescription)), "missing API 31+ contentDescription");
        check(posted.number == 2 && posted.actions.size() == 1, "lost badgeCount or action on attachment delivery");
        check(!ReminderReceiver.exists(ctx, id) && stagedFiles(filesDir).isEmpty(),
                "one-shot delivery did not clean up staged attachment: " + stagedFiles(filesDir));

        // 2. API 30 skips API 31+ setContentDescription while still attaching BigPictureStyle.
        Build.VERSION.SDK_INT = 30;
        ReminderReceiver.schedule(ctx, pngOneShot, when);
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, when);
        Notification posted30 = ctx.notifications.last;
        check(posted30.style instanceof Notification.BigPictureStyle, "API 30 expected BigPictureStyle");
        Notification.BigPictureStyle picStyle30 = (Notification.BigPictureStyle) posted30.style;
        check(picStyle30.picture != null && picStyle30.contentDescription == null,
                "API 30 must not call setContentDescription");
        check(stagedFiles(filesDir).isEmpty(), "API 30 one-shot did not clean up staged attachment");
        Build.VERSION.SDK_INT = 34;

        // 3. Large 1600x1200 PNG downsamples on delivery with bounded inSampleSize.
        BitmapFactory.lastDecodeSampleSize = 0;
        long largeWhen = ReminderReceiver.firstTime(largePng, 0);
        ReminderReceiver.schedule(ctx, largePng, largeWhen);
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, largeWhen);
        Notification postedLarge = ctx.notifications.last;
        check(postedLarge.style instanceof Notification.BigPictureStyle, "large PNG expected BigPictureStyle");
        Notification.BigPictureStyle largeStyle = (Notification.BigPictureStyle) postedLarge.style;
        check(BitmapFactory.lastDecodeSampleSize == 4, "expected inSampleSize=4 for 1600x1200, got " + BitmapFactory.lastDecodeSampleSize);
        check(largeStyle.picture != null && largeStyle.picture.getWidth() == 400 && largeStyle.picture.getHeight() == 300,
                "unexpected sampled dimensions");
        check((long) largeStyle.picture.getWidth() * largeStyle.picture.getHeight() <= 256L * 512L, "bitmap exceeds pixel cap");
        check(stagedFiles(filesDir).isEmpty(), "large one-shot did not clean up staged attachment");

        // 4. Invalid / corrupt / mismatched / oversized attachments preserve existing reminder & staged file.
        ReminderReceiver.schedule(ctx, pngOneShot, when);
        Alarm originalAlarm = onlyAlarm(ctx);
        String originalStored = ctx.prefs.getString(id, null);
        List<String> originalFiles = stagedFiles(filesDir);
        check(originalFiles.size() == 1, "baseline staged file missing");
        byte[] originalFileBytes = Files.readAllBytes(new File(new File(filesDir, "gofastr-reminders"), originalFiles.get(0)).toPath());

        expectReject(ctx, withAttachment(plainReq, "image/png", "!!!not-base64!!!", null), when, "non-base64");
        expectReject(ctx, withAttachment(plainReq, "image/png", b64Png.substring(0, 4) + "\n" + b64Png.substring(4), null), when, "whitespace base64");
        expectReject(ctx, withAttachment(plainReq, "image/png", "AB==", null), when, "non-canonical base64 pad bits");
        expectReject(ctx, withAttachment(plainReq, "image/gif", b64Png, null), when, "unsupported gif");
        expectReject(ctx, withAttachment(plainReq, "image/jpeg", b64Png, null), when, "png declared as jpeg");
        expectReject(ctx, withAttachment(plainReq, "image/png", b64Jpeg, null), when, "jpeg declared as png");
        expectReject(ctx, withAttachment(plainReq, "image/png", b64Oversized, null), when, "oversized bytes");
        expectReject(ctx, withAttachment(plainReq, "image/png", b64Bomb, null), when, "decompression bomb dimensions");
        expectReject(ctx, withAttachment(plainReq, "image/png", b64Corrupt, null), when, "corrupt truncated png");
        expectReject(ctx, withAttachment(plainReq, "image/png", b64Png, "   "), when, "whitespace altText");
        expectReject(ctx, withAttachment(plainReq, "image/png", b64Png, "bad\nalt"), when, "control char altText");
        expectReject(ctx, withAttachment(plainReq, "image/png", b64Png, "a".repeat(201)), when, "oversized altText");
        JSONObject nonObjectAtt = JSON.copy(plainReq);
        nonObjectAtt.put("attachment", "not-an-object");
        expectReject(ctx, nonObjectAtt, when, "non-object attachment");

        check(onlyAlarm(ctx) == originalAlarm, "invalid attachment disturbed armed alarm");
        check(originalStored.equals(ctx.prefs.getString(id, null)), "invalid attachment mutated stored record");
        check(originalFiles.equals(stagedFiles(filesDir)), "invalid attachment leaked or removed staged files: " + stagedFiles(filesDir));
        check(Arrays.equals(originalFileBytes, Files.readAllBytes(new File(new File(filesDir, "gofastr-reminders"), originalFiles.get(0)).toPath())),
                "invalid attachment modified staged file bytes");

        // 5. AlarmManager and SharedPreferences rollback preserve old file and delete newly staged file.
        ctx.alarms.fail = true;
        try {
            ReminderReceiver.schedule(ctx, pngAlt, when);
            throw new AssertionError("alarm failure was swallowed");
        } catch (IllegalStateException expected) {
        }
        ctx.alarms.fail = false;
        check(onlyAlarm(ctx) == originalAlarm && originalStored.equals(ctx.prefs.getString(id, null))
                && originalFiles.equals(stagedFiles(filesDir)), "alarm failure leaked or lost staged file");

        ctx.prefs.failNext = true;
        try {
            ReminderReceiver.schedule(ctx, pngAlt, when);
            throw new AssertionError("prefs failure was swallowed");
        } catch (IllegalStateException expected) {
        }
        check(onlyAlarm(ctx) == originalAlarm && originalStored.equals(ctx.prefs.getString(id, null))
                && originalFiles.equals(stagedFiles(filesDir)), "prefs failure leaked or lost staged file");

        // 6. Reschedule replacing attachment deletes old file and keeps new file.
        ReminderReceiver.schedule(ctx, pngAlt, when + 60_000L);
        List<String> replacedFiles = stagedFiles(filesDir);
        check(replacedFiles.size() == 1 && !replacedFiles.equals(originalFiles),
                "reschedule with new attachment did not replace staged file: " + replacedFiles);

        // 7. Reschedule without attachment deletes old file and delivers BigTextStyle.
        ReminderReceiver.schedule(ctx, plainReq, when + 120_000L);
        check(stagedFiles(filesDir).isEmpty(), "reschedule without attachment leaked old file: " + stagedFiles(filesDir));
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, when + 120_000L);
        check(ctx.notifications.last.style instanceof Notification.BigTextStyle, "plain reschedule did not use BigTextStyle");

        // 8. Cancel removes staged attachment file.
        ReminderReceiver.schedule(ctx, pngOneShot, when);
        check(stagedFiles(filesDir).size() == 1, "cancel test expected staged file");
        ReminderReceiver.cancel(ctx, id);
        check(stagedFiles(filesDir).isEmpty() && !ReminderReceiver.exists(ctx, id), "cancel leaked staged file");

        // 9. One-shot cleanup runs even when notifications are disabled, and when expired during boot restore.
        ReminderReceiver.schedule(ctx, pngOneShot, when);
        ctx.notifications.enabled = false;
        int postsBeforeDisabled = ctx.notifications.posts;
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, when);
        ctx.notifications.enabled = true;
        check(ctx.notifications.posts == postsBeforeDisabled && stagedFiles(filesDir).isEmpty(),
                "disabled one-shot leaked staged file");

        ReminderReceiver.schedule(ctx, pngOneShot, when);
        check(stagedFiles(filesDir).size() == 1, "expired restore test expected staged file");
        ReminderReceiver.receive(ctx, new Intent(Intent.ACTION_BOOT_COMPLETED), when + 1000L);
        check(!ReminderReceiver.exists(ctx, id) && stagedFiles(filesDir).isEmpty(),
                "expired one-shot boot restore leaked staged file");

        // 10. Repeating JPEG reminder preserves staged file across occurrences and boot/update restores until cancel.
        long repeatWhen = ReminderReceiver.firstTime(jpegRepeat, 0);
        ReminderReceiver.schedule(ctx, jpegRepeat, repeatWhen);
        List<String> repeatFiles = stagedFiles(filesDir);
        check(repeatFiles.size() == 1 && repeatFiles.get(0).endsWith(".jpg"), "expected staged .jpg for repeating reminder");
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, repeatWhen);
        Notification repeatPosted1 = ctx.notifications.last;
        check(repeatPosted1.style instanceof Notification.BigPictureStyle, "repeat occurrence 1 expected BigPictureStyle");
        Notification.BigPictureStyle repeatPic1 = (Notification.BigPictureStyle) repeatPosted1.style;
        check(repeatPic1.picture != null && repeatPic1.picture.getWidth() == 20 && repeatPic1.picture.getHeight() == 14,
                "wrong JPEG dimensions on occurrence 1");
        check(repeatPic1.contentDescription == null, "omitted altText should leave contentDescription null");
        check(repeatFiles.equals(stagedFiles(filesDir)), "repeating delivery deleted staged attachment");

        // Boot restore keeps staged file and delivers occurrence 2 with BigPictureStyle.
        Alarm repeatNext = onlyAlarm(ctx);
        ctx.alarms.active.clear();
        ReminderReceiver.receive(ctx, new Intent(Intent.ACTION_BOOT_COMPLETED), repeatNext.when - 1);
        check(repeatFiles.equals(stagedFiles(filesDir)), "boot restore deleted repeating attachment");
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, repeatNext.when);
        check(ctx.notifications.last.style instanceof Notification.BigPictureStyle, "occurrence 2 lost BigPictureStyle");
        check(repeatFiles.equals(stagedFiles(filesDir)), "occurrence 2 deleted repeating attachment");

        // Overdue package-replace restore advances repeat and keeps staged file.
        Alarm overdue = onlyAlarm(ctx);
        ctx.alarms.active.clear();
        ReminderReceiver.receive(ctx, new Intent(Intent.ACTION_MY_PACKAGE_REPLACED), overdue.when + DAY);
        check(repeatFiles.equals(stagedFiles(filesDir)), "overdue restore deleted repeating attachment");

        // Cancelling the repeating reminder finally cleans up its staged file.
        ReminderReceiver.cancel(ctx, id);
        check(stagedFiles(filesDir).isEmpty(), "cancelling repeating reminder leaked staged file");

        // 11. Graceful delivery fallback when staged file disappears before firing.
        ReminderReceiver.schedule(ctx, pngOneShot, when);
        List<String> missingList = stagedFiles(filesDir);
        check(missingList.size() == 1, "expected staged file before deletion");
        check(new File(new File(filesDir, "gofastr-reminders"), missingList.get(0)).delete(), "could not remove staged file");
        int postsBeforeMissing = ctx.notifications.posts;
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, when);
        check(ctx.notifications.posts == postsBeforeMissing + 1, "missing attachment prevented reminder delivery");
        check(ctx.notifications.last.style instanceof Notification.BigTextStyle, "missing attachment did not fall back to BigTextStyle");
        check("Photo reminder".equals(ctx.notifications.last.title) && ctx.notifications.last.actions.size() == 1,
                "missing attachment lost title or actions");

        // 12. Graceful delivery fallback when staged file is corrupted on disk before firing.
        ReminderReceiver.schedule(ctx, pngOneShot, when);
        File stagedCorrupt = new File(new File(filesDir, "gofastr-reminders"), stagedFiles(filesDir).get(0));
        try (FileOutputStream fos = new FileOutputStream(stagedCorrupt)) {
            fos.write("corrupted-bytes".getBytes(StandardCharsets.UTF_8));
        }
        int postsBeforeCorrupt = ctx.notifications.posts;
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, when);
        check(ctx.notifications.posts == postsBeforeCorrupt + 1, "corrupt disk file prevented delivery");
        check(ctx.notifications.last.style instanceof Notification.BigTextStyle, "corrupt disk file did not fall back to BigTextStyle");
        check(stagedFiles(filesDir).isEmpty(), "corrupt one-shot file was not cleaned up after delivery");

        // 13. Path traversal in tampered SharedPreferences record never escapes gofastr-reminders/.
        File outside = new File(filesDir, "escape.png");
        try (FileOutputStream fos = new FileOutputStream(outside)) {
            fos.write(java.util.Base64.getDecoder().decode(b64Png));
        }
        ReminderReceiver.schedule(ctx, plainReq, when);
        JSONObject tampered = new JSONObject(ctx.prefs.getString(id, null));
        tampered.put("attachmentFile", "../escape.png");
        ctx.prefs.edit().putString(id, tampered.toString()).commit();
        int postsBeforeTamper = ctx.notifications.posts;
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, when);
        check(ctx.notifications.posts == postsBeforeTamper + 1, "tampered attachmentFile crashed delivery");
        check(ctx.notifications.last.style instanceof Notification.BigTextStyle, "tampered attachmentFile escaped directory");
        check(outside.isFile(), "tampered attachmentFile deleted file outside gofastr-reminders");
        outside.delete();

        // 14. WebView Reminders adapter refuses attachments without staging files.
        JSONObject webViewOutcome = Reminders.perform(ctx, pngOneShot);
        check("failed".equals(webViewOutcome.optString("status")) && stagedFiles(filesDir).isEmpty() && ctx.alarms.active.isEmpty(),
                "WebView Reminders accepted attachment: " + webViewOutcome);

        // 15. prepareSchedule + schedule(prepared) avoids double parseAttachment and forces ARGB_8888 decode.
        BitmapFactory.decodeByteArrayCalls = 0;
        BitmapFactory.lastDecodeConfig = null;
        ReminderReceiver.PreparedSchedule prepared = ReminderReceiver.prepareSchedule(pngOneShot, 0);
        check(BitmapFactory.decodeByteArrayCalls == 2,
                "prepareSchedule expected 2 decodeByteArray calls (bounds+pixels), got " + BitmapFactory.decodeByteArrayCalls);
        check(BitmapFactory.lastDecodeConfig == Bitmap.Config.ARGB_8888,
                "prepareSchedule did not set ARGB_8888, got " + BitmapFactory.lastDecodeConfig);
        ReminderReceiver.schedule(ctx, pngOneShot, prepared);
        check(BitmapFactory.decodeByteArrayCalls == 2,
                "schedule(prepared) re-decoded attachment bytes: " + BitmapFactory.decodeByteArrayCalls);
        BitmapFactory.lastDecodeConfig = null;
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, prepared.when);
        check(BitmapFactory.lastDecodeConfig == Bitmap.Config.ARGB_8888,
                "delivery did not set ARGB_8888, got " + BitmapFactory.lastDecodeConfig);
        check(stagedFiles(filesDir).isEmpty(), "prepared one-shot did not clean up staged attachment");

        // 16. Boot/update restore, cancel, and one-shot delivery sweep orphaned and .tmp-* files without deleting active attachments.
        JSONObject activeOther = JSON.copy(jpegRepeat);
        activeOther.put("identifier", "notes:keep-active");
        long keepWhen = ReminderReceiver.firstTime(activeOther, 0);
        ReminderReceiver.schedule(ctx, activeOther, keepWhen);
        List<String> activeList = stagedFiles(filesDir);
        check(activeList.size() == 1, "expected 1 active attachment file, got " + activeList);
        String activeFileName = activeList.get(0);

        File attachDir = new File(filesDir, "gofastr-reminders");
        File orphanValid = new File(attachDir, "0123456789abcdef0123456789abcdef-11111111-2222-3333-4444-555555555555.png");
        File tmpPng = new File(attachDir, ".tmp-11111111-2222-3333-4444-555555555555.png");
        File tmpJpg = new File(attachDir, ".tmp-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.jpg");
        Files.write(orphanValid.toPath(), "orphan".getBytes(StandardCharsets.UTF_8));
        Files.write(tmpPng.toPath(), "tmp-png".getBytes(StandardCharsets.UTF_8));
        Files.write(tmpJpg.toPath(), "tmp-jpg".getBytes(StandardCharsets.UTF_8));
        check(stagedFiles(filesDir).size() == 4, "expected 4 files before boot sweep, got " + stagedFiles(filesDir));

        ctx.alarms.active.clear();
        ReminderReceiver.receive(ctx, new Intent(Intent.ACTION_BOOT_COMPLETED), keepWhen - 1);
        check(Collections.singletonList(activeFileName).equals(stagedFiles(filesDir)),
                "boot restore did not sweep orphans or disturbed active attachment: " + stagedFiles(filesDir));

        // Package-replace restore also sweeps newly planted orphans while preserving active attachment.
        Files.write(orphanValid.toPath(), "orphan2".getBytes(StandardCharsets.UTF_8));
        Files.write(tmpPng.toPath(), "tmp2".getBytes(StandardCharsets.UTF_8));
        ctx.alarms.active.clear();
        ReminderReceiver.receive(ctx, new Intent(Intent.ACTION_MY_PACKAGE_REPLACED), keepWhen - 1);
        check(Collections.singletonList(activeFileName).equals(stagedFiles(filesDir)),
                "package-replace restore did not sweep orphans: " + stagedFiles(filesDir));

        // Cancel sweeps leftover orphans/.tmp-* while leaving another active reminder's attachment untouched.
        ReminderReceiver.schedule(ctx, pngOneShot, when);
        Files.write(orphanValid.toPath(), "orphan3".getBytes(StandardCharsets.UTF_8));
        Files.write(tmpJpg.toPath(), "tmp3".getBytes(StandardCharsets.UTF_8));
        ReminderReceiver.cancel(ctx, id);
        check(Collections.singletonList(activeFileName).equals(stagedFiles(filesDir)),
                "cancel did not sweep orphans or disturbed active attachment: " + stagedFiles(filesDir));

        // Active reminder still delivers with BigPictureStyle after sweeps.
        ReminderReceiver.receive(ctx, onlyAlarm(ctx).intent, keepWhen);
        check(ctx.notifications.last.style instanceof Notification.BigPictureStyle,
                "active reminder lost BigPictureStyle after orphan sweeps");
        ReminderReceiver.cancel(ctx, "notes:keep-active");
        check(stagedFiles(filesDir).isEmpty(), "final cancel left staged files: " + stagedFiles(filesDir));
    }

    private static JSONObject withAttachment(JSONObject base, String mediaType, String data, String altText) {
        JSONObject copy = JSON.copy(base);
        JSONObject att = JSON.object("mediaType", mediaType, "data", data);
        if (altText != null) att.put("altText", altText);
        copy.put("attachment", att);
        return copy;
    }
}
