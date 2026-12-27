package android_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/jobs"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
)

func TestAndroidNotificationReplyDelivery(t *testing.T) {
	t.Parallel()
	ops := []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.InlineReply, notifications.BadgeCount, notifications.RichAttachment}
	if !strings.Contains(readAndroidSrc(t, "GofastrActivity.java"), `operations.put("notifications/v1", Arrays.asList("`+strings.Join(ops, `", "`)+`"))`) {
		t.Fatal("Android notification operations diverged")
	}
	app := mustVal(nativeui.New("/messages", nativeui.Route{Path: "/messages", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Messages"}, nil
	}}))(t)
	ctx := context.Background()
	var events nativeui.AppEvents
	defer events.Close()
	ch, cancel := events.SubscribeNotificationReplies()
	defer cancel()
	var traces []nativeui.TraceEvent
	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{Events: &events, Observer: func(e nativeui.TraceEvent) { traces = append(traces, e) }}))(t)
	hello := nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityNavigation: nativeui.SupportAvailable,
		nativeui.CapabilityNotifications: nativeui.SupportAvailable, nativeui.CapabilityNotificationActions: nativeui.SupportAvailable, nativeui.CapabilityLifecycle: nativeui.SupportAvailable,
	}, Operations: map[nativeui.Capability][]string{nativeui.CapabilityNotifications: ops}}
	connect := func() nativeui.Reply {
		r := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "hello", Hello: &hello})
		if r.Error != nil {
			t.Fatal(r.Error)
		}
		return r
	}
	connected := connect()
	for _, op := range ops {
		if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, op) != nativeui.SupportAvailable {
			t.Fatalf("missing %s", op)
		}
	}
	send := func(event notifications.Reply, ok bool) {
		t.Helper()
		data := mustVal(json.Marshal(nativeui.Command{Version: 1, Kind: "notification-reply", Connection: connected.Connection, NotificationReply: &event}))(t)
		reply, err := rt.HandleJSON(ctx, string(data))
		if err != nil || (reply.Error == nil) != ok {
			t.Fatalf("delivery: %v, %v", reply.Error, err)
		}
		out, _ := json.Marshal(reply)
		if strings.Contains(string(out), "private") {
			t.Fatal("reply text echoed")
		}
		select {
		case got := <-ch:
			if !ok || got != event {
				t.Fatal("unexpected reply")
			}
		default:
			if ok {
				t.Fatal("missing reply")
			}
		}
	}
	event := notifications.Reply{Identifier: "messages:1", ActionID: "reply", Route: "/messages", Text: "private cold"}
	send(event, true)
	if r := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "lifecycle", Connection: connected.Connection, Lifecycle: nativeui.Foreground}); r.Error != nil {
		t.Fatal(r.Error)
	}
	event.Text = "private warm"
	send(event, true)
	bad := event
	bad.Text = strings.Repeat("x", notifications.MaxReplyBytes+1)
	send(bad, false)
	bad = event
	bad.Route = "/missing"
	send(bad, false)
	if _, err := rt.HandleJSON(ctx, `{"version":1,"kind":"notification-reply","notificationReply":{"extras":"private"}}`); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("accepted or disclosed raw extras")
	}
	hello.Operations = nil
	connected = connect()
	send(event, false)
	log, _ := json.Marshal(traces)
	if strings.Contains(string(log), "private") {
		t.Fatal("reply leaked to observer")
	}
}

func TestAndroidNotificationAttachmentBoundsMatchSharedGoPolicy(t *testing.T) {
	t.Parallel()
	receiver := readAndroidSrc(t, "ReminderReceiver.java")
	for name, want := range map[string]int{
		"MAX_ATTACHMENT_BYTES":     notifications.MaxAttachmentBytes,
		"MAX_ATTACHMENT_DIMENSION": notifications.MaxAttachmentDimension,
		"MAX_ATTACHMENT_PIXELS":    notifications.MaxAttachmentPixels,
		"MAX_ATTACHMENT_ALT_BYTES": notifications.MaxAttachmentAltBytes,
	} {
		if got := parseJavaInt(t, receiver, name); got != want {
			t.Errorf("ReminderReceiver.%s = %d, want %d (shared Go policy)", name, got, want)
		}
	}
}

func makeFixtureImage(t *testing.T, width, height int, asJPEG bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	if asJPEG {
		img.Set(0, 0, color.RGBA{R: 0x90, G: 0x40, B: 0x20, A: 0xff})
	} else {
		img.Set(0, 0, color.RGBA{R: 0x10, G: 0x50, B: 0x90, A: 0xff})
	}
	var buf bytes.Buffer
	if asJPEG {
		must(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}))
	} else {
		must(t, png.Encode(&buf, img))
	}
	return buf.Bytes()
}

func makeFixturePNGHeaderOnly(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8], ihdr[9] = 8, 2
	var length, crcBytes [4]byte
	binary.BigEndian.PutUint32(length[:], 13)
	buf.Write(length[:])
	buf.WriteString("IHDR")
	buf.Write(ihdr[:])
	binary.BigEndian.PutUint32(crcBytes[:], crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr[:]...)))
	buf.Write(crcBytes[:])
	return buf.Bytes()
}

func TestAndroidNotificationAttachmentLifecycleAndWireRoundTrip(t *testing.T) {
	t.Parallel()
	requireJDK(t)

	smallPNG, largePNG, smallJPEG := makeFixtureImage(t, 16, 12, false), makeFixtureImage(t, 1600, 1200, false), makeFixtureImage(t, 20, 14, true)
	bombPNG := makeFixturePNGHeaderOnly(notifications.MaxAttachmentDimension+1, 10)
	corruptPNG := append(makeFixturePNGHeaderOnly(8, 8), []byte("bad-idat-data")...)
	oversizedPNG := make([]byte, notifications.MaxAttachmentBytes+1)
	copy(oversizedPNG, smallPNG)

	badge := 2
	base := func(id, title, body, route string) notifications.Request {
		return notifications.Request{Operation: notifications.Schedule, Identifier: id, Title: title, Body: body, Route: route, Date: "2100-06-15", Time: "14:30"}
	}
	oneShot := base("notes:att-1", "Photo reminder", "Check the attached image", "/notes/att-1")
	oneShot.BadgeCount, oneShot.Actions, oneShot.Attachment = &badge, []notifications.Action{{ID: "open", Label: "Open", Route: "/notes/att-1"}}, &notifications.Attachment{MediaType: "image/png", Data: smallPNG, AltText: "Receipt preview"}
	repeat := base("notes:att-1", "Daily photo", "Repeating image reminder", "/notes/att-1")
	repeat.Repeat, repeat.Attachment = notifications.RepeatEvery24Hours, &notifications.Attachment{MediaType: "image/jpeg", Data: smallJPEG}
	largeReq := base("notes:large-1", "Large map", "Downsampled image", "/notes/large-1")
	largeReq.Attachment = &notifications.Attachment{MediaType: "image/png", Data: largePNG, AltText: "Large map"}
	altReq := base("notes:att-1", "Updated reminder", "Replacement attachment", "/notes/att-1")
	altReq.Attachment = &notifications.Attachment{MediaType: "image/png", Data: makeFixtureImage(t, 12, 10, false), AltText: "Updated photo"}

	fixturesDir := t.TempDir()
	for name, req := range map[string]notifications.Request{
		"png_oneshot.json": oneShot, "jpeg_repeat.json": repeat, "large_png.json": largeReq,
		"plain.json": base("notes:att-1", "Plain reminder", "No attachment", "/notes/att-1"), "png_alt.json": altReq,
	} {
		must(t, req.Validate())
		must(t, os.WriteFile(filepath.Join(fixturesDir, name), mustVal(json.Marshal(req))(t), 0o600))
	}
	for name, raw := range map[string][]byte{
		"small_png.b64": smallPNG, "small_jpeg.b64": smallJPEG, "bomb_png.b64": bombPNG, "corrupt_png.b64": corruptPNG, "oversized_png.b64": oversizedPNG,
	} {
		must(t, os.WriteFile(filepath.Join(fixturesDir, name), []byte(base64.StdEncoding.EncodeToString(raw)), 0o600))
	}

	dir := t.TempDir()
	files := []string{"ReminderReceiver.java", "Reminders.java", "JSON.java", "testdata/NotificationAttachmentChecks.java"}
	files = append(files, writeJavaFiles(t, dir, orgJSONStubs)...)
	files = append(files, writeJavaFiles(t, dir, reminderAttachmentTestStubs())...)
	classes := compileJava(t, dir, files)
	runJavaClass(t, classes, "dev.gofastr.nativeui.NotificationAttachmentChecks",
		[]string{"-ea", "-Dgofastr.test.filesDir=" + t.TempDir(), "-Dgofastr.test.fixturesDir=" + fixturesDir}, nil)
}

func reminderAttachmentTestStubs() map[string]string {
	return map[string]string{
		"android/Manifest.java":               `package android; public final class Manifest { public static final class permission { public static final String POST_NOTIFICATIONS = "android.permission.POST_NOTIFICATIONS"; } }`,
		"android/R.java":                      `package android; public final class R { public static final class drawable { public static final int ic_popup_reminder = 1; } }`,
		"android/os/Build.java":               baseBuildStub,
		"android/os/Bundle.java":              `package android.os; import java.util.*; public class Bundle { private final Map<String, Object> v = new HashMap<>(); public void putString(String k, String val) { v.put(k, val); } public String getString(String k) { Object x = v.get(k); return x instanceof String ? (String) x : null; } public CharSequence getCharSequence(String k) { return getString(k); } public void putInt(String k, int val) { v.put(k, val); } public int getInt(String k, int fb) { Object x = v.get(k); return x instanceof Integer ? (Integer) x : fb; } }`,
		"android/util/Base64.java":            `package android.util; public class Base64 { public static final int NO_WRAP = 2; public static byte[] decode(String s, int f) { return java.util.Base64.getDecoder().decode(s); } }`,
		"android/util/Log.java":               `package android.util; public class Log { public static int w(String t, String m, Throwable e) { return 0; } public static int e(String t, String m, Throwable e) { throw new AssertionError(m, e); } }`,
		"android/graphics/drawable/Icon.java": `package android.graphics.drawable; public class Icon {}`,
		"android/graphics/Bitmap.java":        `package android.graphics; public class Bitmap { public enum Config { ARGB_8888 } private final int width, height; public boolean recycled; public Bitmap(int w, int h) { width = w; height = h; } public int getWidth() { return width; } public int getHeight() { return height; } public void recycle() { recycled = true; } }`,
		"android/graphics/BitmapFactory.java": `package android.graphics;
import java.awt.image.BufferedImage; import java.io.*; import java.nio.file.Files; import java.util.*; import javax.imageio.*; import javax.imageio.stream.ImageInputStream;
public class BitmapFactory {
    public static int lastDecodeSampleSize, decodeByteArrayCalls; public static Bitmap.Config lastDecodeConfig;
    public static class Options { public boolean inJustDecodeBounds; public int inSampleSize = 1, outWidth, outHeight; public Bitmap.Config inPreferredConfig; public String outMimeType; }
    public static Bitmap decodeByteArray(byte[] data, int off, int len, Options opts) {
        decodeByteArrayCalls++;
        if (data == null || off < 0 || len <= 0 || off + len > data.length) return null;
        return decodeBytes((off == 0 && len == data.length) ? data : Arrays.copyOfRange(data, off, off + len), opts);
    }
    public static Bitmap decodeFile(String path, Options opts) { try { File f = new File(path); return f.isFile() ? decodeBytes(Files.readAllBytes(f.toPath()), opts) : null; } catch (Exception e) { return null; } }
    private static Bitmap decodeBytes(byte[] bytes, Options opts) {
        try {
            if (opts != null && opts.inJustDecodeBounds) {
                opts.outWidth = -1; opts.outHeight = -1; opts.outMimeType = null;
                try (ImageInputStream iis = ImageIO.createImageInputStream(new ByteArrayInputStream(bytes))) {
                    if (iis == null) return null;
                    Iterator<ImageReader> rs = ImageIO.getImageReaders(iis); if (!rs.hasNext()) return null;
                    ImageReader r = rs.next();
                    try {
                        r.setInput(iis, true, true); String fmt = r.getFormatName().toLowerCase(Locale.ROOT);
                        opts.outMimeType = "png".equals(fmt) ? "image/png" : ("jpeg".equals(fmt) || "jpg".equals(fmt)) ? "image/jpeg" : "image/" + fmt;
                        opts.outWidth = r.getWidth(0); opts.outHeight = r.getHeight(0);
                    } finally { r.dispose(); }
                }
                return null;
            }
            BufferedImage img = ImageIO.read(new ByteArrayInputStream(bytes)); if (img == null) return null;
            int sample = (opts == null || opts.inSampleSize < 1) ? 1 : opts.inSampleSize;
            lastDecodeSampleSize = sample; lastDecodeConfig = opts == null ? null : opts.inPreferredConfig;
            int w = Math.max(1, img.getWidth() / sample), h = Math.max(1, img.getHeight() / sample);
            if (opts != null) { opts.outWidth = w; opts.outHeight = h; }
            return new Bitmap(w, h);
        } catch (Exception e) { return null; }
    }
}`,
		"android/net/Uri.java":                                    `package android.net; import java.util.*; public class Uri { private final List<String> path; private final String scheme, authority, fragment; Uri(List<String> p, String s, String a, String f) { path = List.copyOf(p); scheme = s; authority = a; fragment = f; } public List<String> getPathSegments() { return path; } public String getScheme() { return scheme; } public String getAuthority() { return authority; } public String getFragment() { return fragment; } public static class Builder { private final List<String> p = new ArrayList<>(); private String s, a, f; public Builder scheme(String v) { s = v; return this; } public Builder authority(String v) { a = v; return this; } public Builder appendPath(String v) { p.add(v); return this; } public Builder fragment(String v) { f = v; return this; } public Uri build() { return new Uri(p, s, a, f); } } }`,
		"android/content/BroadcastReceiver.java":                  `package android.content; public abstract class BroadcastReceiver { public abstract void onReceive(Context c, Intent i); }`,
		"android/content/ComponentName.java":                      `package android.content; public class ComponentName { private final String pkg; public ComponentName(String p) { pkg = p; } public String getPackageName() { return pkg; } }`,
		"android/content/Intent.java":                             `package android.content; import android.net.Uri; import android.os.Bundle; import java.util.*; public class Intent { public static final String ACTION_BOOT_COMPLETED = "boot", ACTION_MY_PACKAGE_REPLACED = "update"; public static final int FLAG_ACTIVITY_NEW_TASK = 1, FLAG_ACTIVITY_SINGLE_TOP = 2, FLAG_ACTIVITY_CLEAR_TOP = 4; private String action, pkg; private Uri data; private ComponentName component; public Bundle results; public final Map<String, Object> extras = new HashMap<>(); public Intent(String a) { action = a; component = new ComponentName("dev.gofastr.test"); } public Intent(Context c, Class<?> cls) {} public Intent setAction(String v) { action = v; return this; } public Intent setData(Uri v) { data = v; return this; } public Intent setFlags(int v) { return this; } public Intent setPackage(String v) { pkg = v; return this; } public Intent putExtra(String k, Object v) { extras.put(k, v); return this; } public String getAction() { return action; } public Uri getData() { return data; } public ComponentName getComponent() { return component; } public boolean getBooleanExtra(String k, boolean fb) { Object v = extras.get(k); return v instanceof Boolean ? (Boolean) v : fb; } public String getStringExtra(String k) { Object v = extras.get(k); return v instanceof String ? (String) v : null; } }`,
		"android/content/pm/PackageManager.java":                  `package android.content.pm; import android.content.Intent; public class PackageManager { public static final int PERMISSION_GRANTED = 0; public Intent getLaunchIntentForPackage(String pkg) { return new Intent("launch"); } }`,
		"android/content/SharedPreferences.java":                  `package android.content; import java.util.*; public class SharedPreferences { public final Map<String, String> values = new HashMap<>(); public boolean failNext; public Map<String, ?> getAll() { return new HashMap<>(values); } public boolean contains(String k) { return values.containsKey(k); } public String getString(String k, String fb) { return values.getOrDefault(k, fb); } public Editor edit() { return new Editor(); } public class Editor { private final Map<String, String> ch = new HashMap<>(); public Editor putString(String k, String v) { ch.put(k, v); return this; } public boolean commit() { ch.forEach((k, v) -> { if (v == null) values.remove(k); else values.put(k, v); }); boolean ok = !failNext; failNext = false; return ok; } } }`,
		"android/content/Context.java":                            `package android.content; import android.app.*; import android.content.pm.PackageManager; import java.io.File; import java.util.*; public class Context { public static final int MODE_PRIVATE = 0; public static final String ALARM_SERVICE = "alarm", NOTIFICATION_SERVICE = "notification"; private final File filesDir; public final SharedPreferences prefs = new SharedPreferences(); public final AlarmManager alarms = new AlarmManager(); public final NotificationManager notifications = new NotificationManager(); public final Map<List<String>, PendingIntent> broadcasts = new HashMap<>(); public boolean permission = true; public Context(File f) { filesDir = f; } public File getFilesDir() { return filesDir; } public Object getSystemService(String n) { return ALARM_SERVICE.equals(n) ? alarms : notifications; } public String getPackageName() { return "dev.gofastr.test"; } public PackageManager getPackageManager() { return new PackageManager(); } public SharedPreferences getSharedPreferences(String n, int m) { return prefs; } public int checkSelfPermission(String p) { return permission ? 0 : -1; } }`,
		"android/app/Alarm.java":                                  `package android.app; import android.content.Intent; public class Alarm { public final Intent intent; public final long when; public Alarm(Intent i, long w) { intent = i; when = w; } }`,
		"android/app/AlarmManager.java":                           `package android.app; import java.util.*; public class AlarmManager { public static final int RTC_WAKEUP = 0; public final Map<PendingIntent, Alarm> active = new HashMap<>(); public boolean fail; public void setAndAllowWhileIdle(int t, long w, PendingIntent i) { if (fail) throw new IllegalStateException("Alarm unavailable"); active.put(i, new Alarm(i.intent, w)); } public void cancel(PendingIntent i) { active.remove(i); } }`,
		"android/app/PendingIntent.java":                          `package android.app; import android.content.*; import java.util.List; public class PendingIntent { public static final int FLAG_IMMUTABLE = 1, FLAG_UPDATE_CURRENT = 2, FLAG_NO_CREATE = 4, FLAG_MUTABLE = 8; private final Context ctx; public final int requestCode, flags; public final Intent intent; public PendingIntent(Context c, int code, Intent i, int f) { ctx = c; requestCode = code; intent = i; flags = f; } public static PendingIntent getBroadcast(Context c, int code, Intent i, int f) { List<String> k = i.getData().getPathSegments(); if ((f & FLAG_NO_CREATE) != 0) return c.broadcasts.get(k); return c.broadcasts.computeIfAbsent(k, ignored -> new PendingIntent(c, code, i, f)); } public static PendingIntent getActivity(Context c, int code, Intent i, int f) { return new PendingIntent(c, code, i, f); } public void cancel() { ctx.broadcasts.remove(intent.getData().getPathSegments()); } }`,
		"android/app/NotificationChannel.java":                    `package android.app; public class NotificationChannel { private final int importance; public boolean showBadge; public NotificationChannel(String id, String name, int imp) { importance = imp; } public void setShowBadge(boolean e) { showBadge = e; } public int getImportance() { return importance; } }`,
		"android/app/RemoteInput.java":                            `package android.app; import android.content.Intent; import android.os.Bundle; public class RemoteInput { public static Bundle getResultsFromIntent(Intent i) { return i.results; } public static class Builder { public Builder(String k) {} public Builder setLabel(String l) { return this; } public RemoteInput build() { return new RemoteInput(); } } }`,
		"android/service/notification/StatusBarNotification.java": `package android.service.notification; import android.app.Notification; public class StatusBarNotification { private final String tag; private final int id; private final Notification notification; public StatusBarNotification(String t, int i, Notification n) { tag = t; id = i; notification = n; } public String getTag() { return tag; } public int getId() { return id; } public Notification getNotification() { return notification; } }`,
		"android/app/NotificationManager.java":                    `package android.app; import android.service.notification.StatusBarNotification; public class NotificationManager { public static final int IMPORTANCE_NONE = 0, IMPORTANCE_DEFAULT = 3; public boolean enabled = true; public int posts; public Notification last; public StatusBarNotification active; public boolean areNotificationsEnabled() { return enabled; } public NotificationChannel getNotificationChannel(String id) { return null; } public void createNotificationChannel(NotificationChannel c) {} public StatusBarNotification[] getActiveNotifications() { return active == null ? new StatusBarNotification[0] : new StatusBarNotification[]{active}; } public void cancel(String id, int n) { active = null; } public void notify(String id, int n, Notification notif) { posts++; last = notif; active = new StatusBarNotification(id, n, notif); } }`,
		"android/app/Notification.java": `package android.app;
import android.content.Context; import android.graphics.Bitmap; import android.graphics.drawable.Icon; import android.os.Bundle; import java.util.*;
public class Notification {
    public int number = -1; public final Bundle extras = new Bundle(); public String title, text; public Style style; public PendingIntent tap; public final List<Action> actions = new ArrayList<>();
    public static class Style {}
    public static class BigTextStyle extends Style { public String body; public BigTextStyle bigText(String v) { body = v; return this; } }
    public static class BigPictureStyle extends Style {
        public Bitmap picture, largeIcon; public boolean largeIconSet; public CharSequence summary, contentDescription;
        public BigPictureStyle bigPicture(Bitmap b) { picture = b; return this; }
        public BigPictureStyle bigLargeIcon(Bitmap b) { largeIcon = b; largeIconSet = true; return this; }
        public BigPictureStyle setSummaryText(CharSequence s) { summary = s; return this; }
        public BigPictureStyle setContentDescription(CharSequence d) { contentDescription = d; return this; }
    }
    public static class Action {
        public final CharSequence title; public final PendingIntent actionIntent;
        Action(CharSequence t, PendingIntent i) { title = t; actionIntent = i; }
        public static class Builder {
            private final CharSequence title; private final PendingIntent intent;
            public Builder(Icon icon, CharSequence t, PendingIntent i) { title = t; intent = i; }
            public Builder addRemoteInput(RemoteInput r) { return this; }
            public Action build() { return new Action(title, intent); }
        }
    }
    public static class Builder {
        private final Notification v = new Notification();
        public Builder(Context c) {} public Builder(Context c, String ch) {}
        public Builder setNumber(int n) { v.number = n; return this; } public Builder setSmallIcon(int i) { return this; }
        public Builder setContentTitle(String t) { v.title = t; return this; } public Builder setContentText(String t) { v.text = t; return this; }
        public Builder setStyle(Style s) { v.style = s; return this; } public Builder setAutoCancel(boolean c) { return this; }
        public Builder setContentIntent(PendingIntent p) { v.tap = p; return this; } public Bundle getExtras() { return v.extras; }
        public Builder addAction(Action a) { v.actions.add(a); return this; } public Notification build() { return v; }
    }
}`,
	}
}

func TestNamedJobsAcrossProcesses(t *testing.T) {
	t.Parallel()
	requireJDK(t)
	dir := t.TempDir()
	stubs := string(mustVal(os.ReadFile("../../cmd/gofastr-native/testdata/named_jobs_android.txt"))(t))
	sources := []string{"NamedBackgroundJobs.java", "BackgroundJobs.java", "BackendRuntime.java", "JSON.java", "testdata/JobRestartChecks.java"}
	for _, chunk := range strings.Split(stubs, "\n--- ")[1:] {
		name, body, _ := strings.Cut(chunk, "\n")
		sources = append(sources, writeJavaFile(t, dir, strings.TrimSpace(name), body))
	}
	classes := compileJava(t, dir, sources)
	filesDir := t.TempDir()
	run := func(stage string) map[jobs.Name]jobs.State {
		t.Helper()
		out := runJavaClass(t, classes, "dev.gofastr.nativeui.JobRestartChecks", []string{"-ea", "-Dgofastr.test.filesDir=" + filesDir}, nil, stage)
		var states map[jobs.Name]jobs.State
		must(t, json.Unmarshal([]byte(out), &states))
		for _, name := range []jobs.Name{"sync", "upload", "cleanup", "temporary"} {
			must(t, (jobs.Request{Operation: jobs.Status, Name: name}).Accept(states[name]))
		}
		return states
	}

	before := run("interrupt")
	for _, name := range []jobs.Name{"upload", "cleanup", "temporary"} {
		if st := before[name]; st.Phase != jobs.PhaseScheduled || st.Persisted != (name != "temporary") {
			t.Fatalf("unexpected initial schedule for %s: %+v", name, st)
		}
	}
	sync := before["sync"]
	if sync.Phase != jobs.PhaseRunning || !sync.Persisted || sync.AttemptCount != 1 || sync.LastRunAtMillis <= 0 ||
		sync.Progress == nil || *sync.Progress != (jobs.Progress{Completed: 2, Total: 5, Label: "Syncing"}) {
		t.Fatalf("missing running history: %+v", sync)
	}
	restarted := run("restart")
	sync.Phase = jobs.PhaseScheduled
	if !reflect.DeepEqual(restarted["sync"], sync) || !restarted["temporary"].Scheduled || restarted["temporary"].Persisted ||
		restarted["upload"].Phase != jobs.PhaseScheduled || !restarted["upload"].Persisted || restarted["cleanup"].Phase != jobs.PhaseCancelled {
		t.Fatalf("unexpected restart states: %+v", restarted)
	}
	boot := run("boot")
	restarted["temporary"] = jobs.State{Name: "temporary", Phase: jobs.PhaseIdle}
	if !reflect.DeepEqual(boot, restarted) {
		t.Fatalf("unexpected states after simulated reboot: got %+v, want %+v", boot, restarted)
	}
	final := run("verify")
	sync, upload := final["sync"], final["upload"]
	if !sync.Persisted || sync.Phase != jobs.PhaseSucceeded || sync.AttemptCount != 3 ||
		sync.Progress == nil || sync.Progress.Completed != 4 || sync.LastRunAtMillis < boot["sync"].LastRunAtMillis {
		t.Fatalf("wrong periodic history: %+v", sync)
	}
	if upload.Scheduled || upload.Phase != jobs.PhaseSucceeded || upload.AttemptCount != 1 || upload.LastRunAtMillis <= 0 ||
		upload.Progress == nil || *upload.Progress != (jobs.Progress{Completed: 5, Total: 5, Label: "Done"}) ||
		!reflect.DeepEqual(final["cleanup"], boot["cleanup"]) {
		t.Fatalf("one-shot or cancelled job restored incorrectly: %+v", final)
	}
}

func TestAndroidPDFBoundsMatchSharedGoPolicy(t *testing.T) {
	preview, printer := readAndroidSrc(t, "PdfPreview.java"), readAndroidSrc(t, "PdfPrint.java")
	wantTimeoutMs := int(winhost.PDFRenderTimeout / time.Millisecond)
	for name, want := range map[string]int{
		"MAX_BYTES": files.MaxBytes, "MAX_PAGES": 1000, "MAX_PAGE_POINTS": winhost.PDFMaxSourceEdge,
		"MAX_RENDER_EDGE": winhost.PDFMaxPixelEdge, "DEFAULT_TIMEOUT_MS": wantTimeoutMs,
	} {
		if got := parseJavaInt(t, preview, name); got != want {
			t.Errorf("PdfPreview.%s = %d, want %d (shared Go policy)", name, got, want)
		}
	}
	for name, want := range map[string]int{
		"MAX_PDF_BYTES": files.MaxBytes, "MAX_PAGES": winhost.PrintPageLimit, "PRINT_TIMEOUT_MS": wantTimeoutMs,
	} {
		if got := parseJavaInt(t, printer, name); got != want {
			t.Errorf("PdfPrint.%s = %d, want %d (shared Go policy)", name, got, want)
		}
	}
}

func TestSpeechProviderPolicy(t *testing.T) {
	t.Parallel()
	requireJDK(t)
	var fixture strings.Builder
	for line := range strings.Lines(readAndroidSrc(t, "Speech.java")) {
		if !strings.HasPrefix(line, "import android.") && !strings.HasPrefix(line, "import org.json.") {
			fixture.WriteString(line)
		}
	}
	dir := t.TempDir()
	path := writeJavaFile(t, dir, "Speech.java", fixture.String())
	classes := compileJava(t, dir, []string{path, filepath.Join("testdata", "SpeechChecks.java")})
	runJavaClass(t, classes, "dev.gofastr.nativeui.SpeechChecks", []string{"-ea"}, nil)
}
