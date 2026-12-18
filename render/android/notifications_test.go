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
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidNotificationReplyDelivery(t *testing.T) {
	t.Parallel()
	activity, err := android.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	ops := []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.InlineReply, notifications.BadgeCount, notifications.RichAttachment}
	if !strings.Contains(string(activity), `operations.put("notifications/v1", Arrays.asList("`+strings.Join(ops, `", "`)+`"))`) {
		t.Fatal("Android notification operations diverged")
	}
	app, err := nativeui.New("/messages", nativeui.Route{Path: "/messages", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Messages"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var events nativeui.AppEvents
	defer events.Close()
	ch, cancel := events.SubscribeNotificationReplies()
	defer cancel()
	var traces []nativeui.TraceEvent
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Events: &events, Observer: func(e nativeui.TraceEvent) { traces = append(traces, e) }})
	if err != nil {
		t.Fatal(err)
	}
	hello := nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityNavigation: nativeui.SupportAvailable,
		nativeui.CapabilityNotifications: nativeui.SupportAvailable, nativeui.CapabilityNotificationActions: nativeui.SupportAvailable, nativeui.CapabilityLifecycle: nativeui.SupportAvailable,
	}, Operations: map[nativeui.Capability][]string{nativeui.CapabilityNotifications: ops}}
	connect := func() nativeui.Reply {
		r := runtime.Handle(ctx, nativeui.Command{Version: 1, Kind: "hello", Hello: &hello})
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
		data, err := json.Marshal(nativeui.Command{Version: 1, Kind: "notification-reply", Connection: connected.Connection, NotificationReply: &event})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := runtime.HandleJSON(ctx, string(data))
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
	if r := runtime.Handle(ctx, nativeui.Command{Version: 1, Kind: "lifecycle", Connection: connected.Connection, Lifecycle: nativeui.Foreground}); r.Error != nil {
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
	if _, err := runtime.HandleJSON(ctx, `{"version":1,"kind":"notification-reply","notificationReply":{"extras":"private"}}`); err == nil || strings.Contains(err.Error(), "private") {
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

func parseReminderIntConstant(t *testing.T, source, name string) int {
	t.Helper()
	re := regexp.MustCompile(`(?m)^\s*static\s+final\s+int\s+` + regexp.QuoteMeta(name) + `\s*=\s*([^;]+);`)
	match := re.FindStringSubmatch(source)
	if len(match) != 2 {
		t.Fatalf("missing Java constant %s", name)
	}
	expr := strings.TrimSpace(strings.ReplaceAll(match[1], "_", ""))
	if left, right, ok := strings.Cut(expr, "<<"); ok {
		a, err := strconv.Atoi(strings.TrimSpace(left))
		if err != nil {
			t.Fatalf("parse %s left %q: %v", name, expr, err)
		}
		b, err := strconv.Atoi(strings.TrimSpace(right))
		if err != nil {
			t.Fatalf("parse %s right %q: %v", name, expr, err)
		}
		return a << b
	}
	val, err := strconv.Atoi(expr)
	if err != nil {
		t.Fatalf("parse %s value %q: %v", name, expr, err)
	}
	return val
}

func TestAndroidNotificationAttachmentBoundsMatchSharedGoPolicy(t *testing.T) {
	t.Parallel()
	src, err := android.Sources.ReadFile("ReminderReceiver.java")
	if err != nil {
		t.Fatal(err)
	}
	receiver := string(src)
	for name, want := range map[string]int{
		"MAX_ATTACHMENT_BYTES":     notifications.MaxAttachmentBytes,
		"MAX_ATTACHMENT_DIMENSION": notifications.MaxAttachmentDimension,
		"MAX_ATTACHMENT_PIXELS":    notifications.MaxAttachmentPixels,
		"MAX_ATTACHMENT_ALT_BYTES": notifications.MaxAttachmentAltBytes,
	} {
		if got := parseReminderIntConstant(t, receiver, name); got != want {
			t.Errorf("ReminderReceiver.%s = %d, want %d (shared Go policy)", name, got, want)
		}
	}
}

func makeFixturePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 0x10, G: 0x50, B: 0x90, A: 0xff})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeFixtureJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 0x90, G: 0x40, B: 0x20, A: 0xff})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeFixturePNGHeaderOnly(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8
	ihdr[9] = 2
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], 13)
	buf.Write(length[:])
	buf.WriteString("IHDR")
	buf.Write(ihdr[:])
	crc := crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr[:]...))
	var crcBytes [4]byte
	binary.BigEndian.PutUint32(crcBytes[:], crc)
	buf.Write(crcBytes[:])
	return buf.Bytes()
}

func TestAndroidNotificationAttachmentLifecycleAndWireRoundTrip(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"javac", "java"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("missing %s", tool)
		}
	}

	smallPNG := makeFixturePNG(t, 16, 12)
	largePNG := makeFixturePNG(t, 1600, 1200)
	smallJPEG := makeFixtureJPEG(t, 20, 14)
	bombPNG := makeFixturePNGHeaderOnly(notifications.MaxAttachmentDimension+1, 10)
	corruptPNG := append(makeFixturePNGHeaderOnly(8, 8), []byte("bad-idat-data")...)
	oversizedPNG := make([]byte, notifications.MaxAttachmentBytes+1)
	copy(oversizedPNG, smallPNG)

	badge := 2
	requests := map[string]notifications.Request{
		"png_oneshot.json": {
			Operation:  notifications.Schedule,
			Identifier: "notes:att-1",
			Title:      "Photo reminder",
			Body:       "Check the attached image",
			Route:      "/notes/att-1",
			Date:       "2100-06-15",
			Time:       "14:30",
			BadgeCount: &badge,
			Actions:    []notifications.Action{{ID: "open", Label: "Open", Route: "/notes/att-1"}},
			Attachment: &notifications.Attachment{MediaType: "image/png", Data: smallPNG, AltText: "Receipt preview"},
		},
		"jpeg_repeat.json": {
			Operation:  notifications.Schedule,
			Identifier: "notes:att-1",
			Title:      "Daily photo",
			Body:       "Repeating image reminder",
			Route:      "/notes/att-1",
			Date:       "2100-06-15",
			Time:       "14:30",
			Repeat:     notifications.RepeatEvery24Hours,
			Attachment: &notifications.Attachment{MediaType: "image/jpeg", Data: smallJPEG},
		},
		"large_png.json": {
			Operation:  notifications.Schedule,
			Identifier: "notes:large-1",
			Title:      "Large map",
			Body:       "Downsampled image",
			Route:      "/notes/large-1",
			Date:       "2100-06-15",
			Time:       "14:30",
			Attachment: &notifications.Attachment{MediaType: "image/png", Data: largePNG, AltText: "Large map"},
		},
		"plain.json": {
			Operation:  notifications.Schedule,
			Identifier: "notes:att-1",
			Title:      "Plain reminder",
			Body:       "No attachment",
			Route:      "/notes/att-1",
			Date:       "2100-06-15",
			Time:       "14:30",
		},
		"png_alt.json": {
			Operation:  notifications.Schedule,
			Identifier: "notes:att-1",
			Title:      "Updated reminder",
			Body:       "Replacement attachment",
			Route:      "/notes/att-1",
			Date:       "2100-06-15",
			Time:       "14:30",
			Attachment: &notifications.Attachment{MediaType: "image/png", Data: makeFixturePNG(t, 12, 10), AltText: "Updated photo"},
		},
	}

	fixturesDir := t.TempDir()
	for name, req := range requests {
		if err := req.Validate(); err != nil {
			t.Fatalf("fixture %s invalid: %v", name, err)
		}
		wire, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fixturesDir, name), wire, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, raw := range map[string][]byte{
		"small_png.b64":     smallPNG,
		"small_jpeg.b64":    smallJPEG,
		"bomb_png.b64":      bombPNG,
		"corrupt_png.b64":   corruptPNG,
		"oversized_png.b64": oversizedPNG,
	} {
		encoded := base64.StdEncoding.EncodeToString(raw)
		if err := os.WriteFile(filepath.Join(fixturesDir, name), []byte(encoded), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	dir := t.TempDir()
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir,
		"ReminderReceiver.java", "Reminders.java", "JSON.java",
		"testdata/NotificationAttachmentChecks.java"}
	for rel, body := range reminderAttachmentTestStubs() {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if out, err := exec.CommandContext(t.Context(), "javac", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile notification attachment checks: %v\n%s", err, out)
	}

	filesDir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "java", "-ea",
		"-Dgofastr.test.filesDir="+filesDir,
		"-Dgofastr.test.fixturesDir="+fixturesDir,
		"-cp", dir, "dev.gofastr.nativeui.NotificationAttachmentChecks")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("notification attachment JVM checks failed: %v\n%s", err, out)
	}
}

func reminderAttachmentTestStubs() map[string]string {
	return map[string]string{
		"android/Manifest.java": `package android;
public final class Manifest {
    public static final class permission {
        public static final String POST_NOTIFICATIONS = "android.permission.POST_NOTIFICATIONS";
    }
}
`,
		"android/R.java": `package android;
public final class R {
    public static final class drawable {
        public static final int ic_popup_reminder = 1;
    }
}
`,
		"android/os/Build.java": `package android.os;
public class Build {
    public static class VERSION {
        public static int SDK_INT = 34;
    }
}
`,
		"android/os/Bundle.java": `package android.os;
import java.util.HashMap;
import java.util.Map;
public class Bundle {
    private final Map<String, Object> values = new HashMap<>();
    public void putString(String key, String value) { values.put(key, value); }
    public String getString(String key) { Object v = values.get(key); return v instanceof String ? (String) v : null; }
    public CharSequence getCharSequence(String key) { return getString(key); }
    public void putInt(String key, int value) { values.put(key, value); }
    public int getInt(String key, int fallback) { Object v = values.get(key); return v instanceof Integer ? (Integer) v : fallback; }
}
`,
		"android/util/Base64.java": `package android.util;
public class Base64 {
    public static final int NO_WRAP = 2;
    public static byte[] decode(String input, int flags) {
        return java.util.Base64.getDecoder().decode(input);
    }
}
`,
		"android/util/Log.java": `package android.util;
public class Log {
    public static int w(String tag, String msg, Throwable t) { return 0; }
    public static int e(String tag, String msg, Throwable t) { throw new AssertionError(msg, t); }
}
`,
		"android/graphics/drawable/Icon.java": `package android.graphics.drawable;
public class Icon {}
`,
		"android/graphics/Bitmap.java": `package android.graphics;
public class Bitmap {
    public enum Config { ARGB_8888 }
    private final int width, height;
    public boolean recycled;
    public Bitmap(int width, int height) { this.width = width; this.height = height; }
    public int getWidth() { return width; }
    public int getHeight() { return height; }
    public void recycle() { recycled = true; }
}
`,
		"android/graphics/BitmapFactory.java": `package android.graphics;
import java.awt.image.BufferedImage;
import java.io.ByteArrayInputStream;
import java.io.File;
import java.nio.file.Files;
import java.util.Iterator;
import javax.imageio.ImageIO;
import javax.imageio.ImageReader;
import javax.imageio.stream.ImageInputStream;

public class BitmapFactory {
    public static int lastDecodeSampleSize;
    public static Bitmap.Config lastDecodeConfig;
    public static int decodeByteArrayCalls;

    public static class Options {
        public boolean inJustDecodeBounds;
        public int inSampleSize = 1;
        public Bitmap.Config inPreferredConfig;
        public int outWidth, outHeight;
        public String outMimeType;
    }

    public static Bitmap decodeByteArray(byte[] data, int offset, int length, Options opts) {
        decodeByteArrayCalls++;
        if (data == null || offset < 0 || length <= 0 || offset + length > data.length) return null;
        byte[] slice = (offset == 0 && length == data.length) ? data : java.util.Arrays.copyOfRange(data, offset, offset + length);
        return decodeBytes(slice, opts);
    }

    public static Bitmap decodeFile(String path, Options opts) {
        try {
            File file = new File(path);
            if (!file.isFile()) return null;
            return decodeBytes(Files.readAllBytes(file.toPath()), opts);
        } catch (Exception e) {
            return null;
        }
    }

    private static Bitmap decodeBytes(byte[] bytes, Options opts) {
        try {
            if (opts != null && opts.inJustDecodeBounds) {
                opts.outWidth = -1;
                opts.outHeight = -1;
                opts.outMimeType = null;
                try (ImageInputStream iis = ImageIO.createImageInputStream(new ByteArrayInputStream(bytes))) {
                    if (iis == null) return null;
                    Iterator<ImageReader> readers = ImageIO.getImageReaders(iis);
                    if (!readers.hasNext()) return null;
                    ImageReader reader = readers.next();
                    try {
                        reader.setInput(iis, true, true);
                        String fmt = reader.getFormatName().toLowerCase(java.util.Locale.ROOT);
                        if ("png".equals(fmt)) opts.outMimeType = "image/png";
                        else if ("jpeg".equals(fmt) || "jpg".equals(fmt)) opts.outMimeType = "image/jpeg";
                        else opts.outMimeType = "image/" + fmt;
                        opts.outWidth = reader.getWidth(0);
                        opts.outHeight = reader.getHeight(0);
                    } finally {
                        reader.dispose();
                    }
                }
                return null;
            }
            BufferedImage img = ImageIO.read(new ByteArrayInputStream(bytes));
            if (img == null) return null;
            int sample = (opts == null || opts.inSampleSize < 1) ? 1 : opts.inSampleSize;
            lastDecodeSampleSize = sample;
            lastDecodeConfig = opts == null ? null : opts.inPreferredConfig;
            int w = Math.max(1, img.getWidth() / sample);
            int h = Math.max(1, img.getHeight() / sample);
            if (opts != null) {
                opts.outWidth = w;
                opts.outHeight = h;
            }
            return new Bitmap(w, h);
        } catch (Exception e) {
            return null;
        }
    }
}
`,
		"android/net/Uri.java": `package android.net;
import java.util.ArrayList;
import java.util.List;
public class Uri {
    private final List<String> path;
    private final String scheme, authority, fragment;
    Uri(List<String> path, String scheme, String authority, String fragment) {
        this.path = List.copyOf(path);
        this.scheme = scheme;
        this.authority = authority;
        this.fragment = fragment;
    }
    public List<String> getPathSegments() { return path; }
    public String getScheme() { return scheme; }
    public String getAuthority() { return authority; }
    public String getFragment() { return fragment; }
    public static class Builder {
        private final List<String> path = new ArrayList<>();
        private String scheme, authority, fragment;
        public Builder scheme(String value) { scheme = value; return this; }
        public Builder authority(String value) { authority = value; return this; }
        public Builder appendPath(String value) { path.add(value); return this; }
        public Builder fragment(String value) { fragment = value; return this; }
        public Uri build() { return new Uri(path, scheme, authority, fragment); }
    }
}
`,
		"android/content/BroadcastReceiver.java": `package android.content;
public abstract class BroadcastReceiver {
    public abstract void onReceive(Context context, Intent intent);
}
`,
		"android/content/ComponentName.java": `package android.content;
public class ComponentName {
    private final String pkg;
    public ComponentName(String pkg) { this.pkg = pkg; }
    public String getPackageName() { return pkg; }
}
`,
		"android/content/Intent.java": `package android.content;
import android.net.Uri;
import android.os.Bundle;
import java.util.HashMap;
import java.util.Map;
public class Intent {
    public static final String ACTION_BOOT_COMPLETED = "boot", ACTION_MY_PACKAGE_REPLACED = "update";
    public static final int FLAG_ACTIVITY_NEW_TASK = 1, FLAG_ACTIVITY_SINGLE_TOP = 2, FLAG_ACTIVITY_CLEAR_TOP = 4;
    private String action, pkg;
    private Uri data;
    private ComponentName component;
    public Bundle results;
    public final Map<String, Object> extras = new HashMap<>();
    public Intent(String action) { this.action = action; this.component = new ComponentName("dev.gofastr.test"); }
    public Intent(Context context, Class<?> cls) {}
    public Intent setAction(String value) { action = value; return this; }
    public Intent setData(Uri value) { data = value; return this; }
    public Intent setFlags(int value) { return this; }
    public Intent setPackage(String value) { pkg = value; return this; }
    public Intent putExtra(String key, Object value) { extras.put(key, value); return this; }
    public String getAction() { return action; }
    public Uri getData() { return data; }
    public ComponentName getComponent() { return component; }
    public boolean getBooleanExtra(String key, boolean fallback) { Object v = extras.get(key); return v instanceof Boolean ? (Boolean) v : fallback; }
    public String getStringExtra(String key) { Object v = extras.get(key); return v instanceof String ? (String) v : null; }
}
`,
		"android/content/pm/PackageManager.java": `package android.content.pm;
import android.content.Intent;
public class PackageManager {
    public static final int PERMISSION_GRANTED = 0;
    public Intent getLaunchIntentForPackage(String pkg) { return new Intent("launch"); }
}
`,
		"android/content/SharedPreferences.java": `package android.content;
import java.util.HashMap;
import java.util.Map;
public class SharedPreferences {
    public final Map<String, String> values = new HashMap<>();
    public boolean failNext;
    public Map<String, ?> getAll() { return new HashMap<>(values); }
    public boolean contains(String key) { return values.containsKey(key); }
    public String getString(String key, String fallback) { return values.getOrDefault(key, fallback); }
    public Editor edit() { return new Editor(); }
    public class Editor {
        private final Map<String, String> changes = new HashMap<>();
        public Editor putString(String key, String value) { changes.put(key, value); return this; }
        public boolean commit() {
            changes.forEach((k, v) -> {
                if (v == null) values.remove(k);
                else values.put(k, v);
            });
            boolean ok = !failNext;
            failNext = false;
            return ok;
        }
    }
}
`,
		"android/content/Context.java": `package android.content;
import android.app.AlarmManager;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.pm.PackageManager;
import java.io.File;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
public class Context {
    public static final int MODE_PRIVATE = 0;
    public static final String ALARM_SERVICE = "alarm", NOTIFICATION_SERVICE = "notification";
    private final File filesDir;
    public final SharedPreferences prefs = new SharedPreferences();
    public final AlarmManager alarms = new AlarmManager();
    public final NotificationManager notifications = new NotificationManager();
    public final Map<List<String>, PendingIntent> broadcasts = new HashMap<>();
    public boolean permission = true;
    public Context(File filesDir) { this.filesDir = filesDir; }
    public File getFilesDir() { return filesDir; }
    public Object getSystemService(String name) { return ALARM_SERVICE.equals(name) ? alarms : notifications; }
    public String getPackageName() { return "dev.gofastr.test"; }
    public PackageManager getPackageManager() { return new PackageManager(); }
    public SharedPreferences getSharedPreferences(String name, int mode) { return prefs; }
    public int checkSelfPermission(String perm) { return permission ? 0 : -1; }
}
`,
		"android/app/Alarm.java": `package android.app;
import android.content.Intent;
public class Alarm {
    public final Intent intent;
    public final long when;
    public Alarm(Intent intent, long when) { this.intent = intent; this.when = when; }
}
`,
		"android/app/AlarmManager.java": `package android.app;
import java.util.HashMap;
import java.util.Map;
public class AlarmManager {
    public static final int RTC_WAKEUP = 0;
    public final Map<PendingIntent, Alarm> active = new HashMap<>();
    public boolean fail;
    public void setAndAllowWhileIdle(int type, long when, PendingIntent intent) {
        if (fail) throw new IllegalStateException("Alarm unavailable");
        active.put(intent, new Alarm(intent.intent, when));
    }
    public void cancel(PendingIntent intent) { active.remove(intent); }
}
`,
		"android/app/PendingIntent.java": `package android.app;
import android.content.Context;
import android.content.Intent;
import java.util.List;
public class PendingIntent {
    public static final int FLAG_IMMUTABLE = 1, FLAG_UPDATE_CURRENT = 2, FLAG_NO_CREATE = 4, FLAG_MUTABLE = 8;
    private final Context context;
    public final int requestCode, flags;
    public final Intent intent;
    public PendingIntent(Context context, int requestCode, Intent intent, int flags) {
        this.context = context; this.requestCode = requestCode; this.intent = intent; this.flags = flags;
    }
    public static PendingIntent getBroadcast(Context context, int code, Intent intent, int flags) {
        List<String> key = intent.getData().getPathSegments();
        if ((flags & FLAG_NO_CREATE) != 0) return context.broadcasts.get(key);
        return context.broadcasts.computeIfAbsent(key, ignored -> new PendingIntent(context, code, intent, flags));
    }
    public static PendingIntent getActivity(Context context, int code, Intent intent, int flags) {
        return new PendingIntent(context, code, intent, flags);
    }
    public void cancel() { context.broadcasts.remove(intent.getData().getPathSegments()); }
}
`,
		"android/app/NotificationChannel.java": `package android.app;
public class NotificationChannel {
    private final int importance;
    public boolean showBadge;
    public NotificationChannel(String id, String name, int importance) { this.importance = importance; }
    public void setShowBadge(boolean enabled) { showBadge = enabled; }
    public int getImportance() { return importance; }
}
`,
		"android/app/RemoteInput.java": `package android.app;
import android.content.Intent;
import android.os.Bundle;
public class RemoteInput {
    public static Bundle getResultsFromIntent(Intent intent) { return intent.results; }
    public static class Builder {
        public Builder(String key) {}
        public Builder setLabel(String label) { return this; }
        public RemoteInput build() { return new RemoteInput(); }
    }
}
`,
		"android/service/notification/StatusBarNotification.java": `package android.service.notification;
import android.app.Notification;
public class StatusBarNotification {
    private final String tag;
    private final int id;
    private final Notification notification;
    public StatusBarNotification(String tag, int id, Notification notification) {
        this.tag = tag; this.id = id; this.notification = notification;
    }
    public String getTag() { return tag; }
    public int getId() { return id; }
    public Notification getNotification() { return notification; }
}
`,
		"android/app/NotificationManager.java": `package android.app;
import android.service.notification.StatusBarNotification;
public class NotificationManager {
    public static final int IMPORTANCE_NONE = 0, IMPORTANCE_DEFAULT = 3;
    public boolean enabled = true;
    public int posts;
    public Notification last;
    public StatusBarNotification active;
    public boolean areNotificationsEnabled() { return enabled; }
    public NotificationChannel getNotificationChannel(String id) { return null; }
    public void createNotificationChannel(NotificationChannel channel) {}
    public StatusBarNotification[] getActiveNotifications() {
        return active == null ? new StatusBarNotification[0] : new StatusBarNotification[]{active};
    }
    public void cancel(String id, int number) { active = null; }
    public void notify(String id, int number, Notification n) {
        posts++;
        last = n;
        active = new StatusBarNotification(id, number, n);
    }
}
`,
		"android/app/Notification.java": `package android.app;
import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.drawable.Icon;
import android.os.Bundle;
import java.util.ArrayList;
import java.util.List;
public class Notification {
    public int number = -1;
    public final Bundle extras = new Bundle();
    public String title, text;
    public Style style;
    public PendingIntent tap;
    public final List<Action> actions = new ArrayList<>();
    public static class Style {}
    public static class BigTextStyle extends Style {
        public String body;
        public BigTextStyle bigText(String value) { body = value; return this; }
    }
    public static class BigPictureStyle extends Style {
        public Bitmap picture, largeIcon;
        public boolean largeIconSet;
        public CharSequence summary, contentDescription;
        public BigPictureStyle bigPicture(Bitmap b) { picture = b; return this; }
        public BigPictureStyle bigLargeIcon(Bitmap b) { largeIcon = b; largeIconSet = true; return this; }
        public BigPictureStyle setSummaryText(CharSequence s) { summary = s; return this; }
        public BigPictureStyle setContentDescription(CharSequence d) { contentDescription = d; return this; }
    }
    public static class Action {
        public final CharSequence title;
        public final PendingIntent actionIntent;
        Action(CharSequence title, PendingIntent intent) { this.title = title; this.actionIntent = intent; }
        public static class Builder {
            private final CharSequence title;
            private final PendingIntent intent;
            public Builder(Icon icon, CharSequence title, PendingIntent intent) { this.title = title; this.intent = intent; }
            public Builder addRemoteInput(RemoteInput input) { return this; }
            public Action build() { return new Action(title, intent); }
        }
    }
    public static class Builder {
        private final Notification value = new Notification();
        public Builder(Context c) {}
        public Builder(Context c, String channel) {}
        public Builder setNumber(int count) { value.number = count; return this; }
        public Builder setSmallIcon(int icon) { return this; }
        public Builder setContentTitle(String title) { value.title = title; return this; }
        public Builder setContentText(String text) { value.text = text; return this; }
        public Builder setStyle(Style style) { value.style = style; return this; }
        public Builder setAutoCancel(boolean cancel) { return this; }
        public Builder setContentIntent(PendingIntent tap) { value.tap = tap; return this; }
        public Bundle getExtras() { return value.extras; }
        public Builder addAction(Action action) { value.actions.add(action); return this; }
        public Notification build() { return value; }
    }
}
`,
		"org/json/JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    final List<Object> items = new ArrayList<>();
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public JSONObject optJSONObject(int index) {
        if (index < 0 || index >= items.size()) return null;
        Object item = items.get(index);
        return item instanceof JSONObject ? (JSONObject) item : null;
    }
    @Override public String toString() {
        StringBuilder sb = new StringBuilder("[");
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(JSONObject.encodeValue(items.get(i)));
        }
        return sb.append(']').toString();
    }
}
`,
		"org/json/JSONObject.java": `package org.json;
import java.util.LinkedHashMap;
import java.util.Map;

public class JSONObject {
    public static final Object NULL = new Object();
    private final Map<String, Object> values = new LinkedHashMap<>();

    public JSONObject() {}
    public JSONObject(Map<String, ?> map) { values.putAll(map); }
    public java.util.Iterator<String> keys() { return values.keySet().iterator(); }

    public JSONObject(String json) {
        Parser parser = new Parser(json);
        Object parsed = parser.parseValue();
        parser.skipWS();
        if (!(parsed instanceof JSONObject) || parser.pos != json.length()) {
            throw new IllegalArgumentException("Invalid JSON object");
        }
        values.putAll(((JSONObject) parsed).values);
    }

    public JSONObject put(String key, Object value) {
        if (value == null) values.remove(key);
        else values.put(key, value);
        return this;
    }

    public Object remove(String key) { return values.remove(key); }
    public boolean has(String key) { return values.containsKey(key); }
    public boolean isNull(String key) { return !values.containsKey(key) || values.get(key) == null || values.get(key) == NULL; }
    public Object opt(String key) { return values.get(key); }
    public JSONObject optJSONObject(String key) { Object v = values.get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
    public JSONArray optJSONArray(String key) { Object v = values.get(key); return v instanceof JSONArray ? (JSONArray) v : null; }
    public String optString(String key) {
        Object v = values.get(key);
        return (v == null || v == NULL) ? "" : String.valueOf(v);
    }
    public String getString(String key) {
        Object v = values.get(key);
        if (!(v instanceof String)) throw new IllegalArgumentException("Missing string " + key);
        return (String) v;
    }
    public long getLong(String key) {
        Object v = values.get(key);
        if (!(v instanceof Number)) throw new IllegalArgumentException("Missing long " + key);
        return ((Number) v).longValue();
    }

    @Override public String toString() {
        StringBuilder sb = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> entry : values.entrySet()) {
            if (!first) sb.append(',');
            first = false;
            sb.append(quote(entry.getKey())).append(':').append(encodeValue(entry.getValue()));
        }
        return sb.append('}').toString();
    }

    static String encodeValue(Object v) {
        if (v == null || v == NULL) return "null";
        if (v instanceof String) return quote((String) v);
        if (v instanceof Number || v instanceof Boolean) return String.valueOf(v);
        if (v instanceof JSONObject || v instanceof JSONArray) return v.toString();
        return quote(String.valueOf(v));
    }

    public static String quote(String s) {
        StringBuilder sb = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"': sb.append("\\\""); break;
                case '\\': sb.append("\\\\"); break;
                case '\b': sb.append("\\b"); break;
                case '\f': sb.append("\\f"); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default:
                    if (c < 0x20) sb.append(String.format("\\u%04x", (int) c));
                    else sb.append(c);
            }
        }
        return sb.append('"').toString();
    }

    private static final class Parser {
        final String s;
        int pos;
        Parser(String s) { this.s = s; }
        void skipWS() { while (pos < s.length() && Character.isWhitespace(s.charAt(pos))) pos++; }
        Object parseValue() {
            skipWS();
            if (pos >= s.length()) throw new IllegalArgumentException("Unexpected end");
            char c = s.charAt(pos);
            if (c == '{') return parseObject();
            if (c == '[') return parseArray();
            if (c == '"') return parseString();
            if (c == 't' && s.startsWith("true", pos)) { pos += 4; return Boolean.TRUE; }
            if (c == 'f' && s.startsWith("false", pos)) { pos += 5; return Boolean.FALSE; }
            if (c == 'n' && s.startsWith("null", pos)) { pos += 4; return NULL; }
            return parseNumber();
        }
        JSONObject parseObject() {
            pos++; // '{'
            JSONObject obj = new JSONObject();
            skipWS();
            if (pos < s.length() && s.charAt(pos) == '}') { pos++; return obj; }
            for (;;) {
                skipWS();
                String key = parseString();
                skipWS();
                if (pos >= s.length() || s.charAt(pos++) != ':') throw new IllegalArgumentException("Expected ':'");
                obj.put(key, parseValue());
                skipWS();
                if (pos >= s.length()) throw new IllegalArgumentException("Unterminated object");
                char sep = s.charAt(pos++);
                if (sep == '}') return obj;
                if (sep != ',') throw new IllegalArgumentException("Expected ',' or '}'");
            }
        }
        JSONArray parseArray() {
            pos++; // '['
            JSONArray arr = new JSONArray();
            skipWS();
            if (pos < s.length() && s.charAt(pos) == ']') { pos++; return arr; }
            for (;;) {
                arr.put(parseValue());
                skipWS();
                if (pos >= s.length()) throw new IllegalArgumentException("Unterminated array");
                char sep = s.charAt(pos++);
                if (sep == ']') return arr;
                if (sep != ',') throw new IllegalArgumentException("Expected ',' or ']'");
            }
        }
        String parseString() {
            if (s.charAt(pos++) != '"') throw new IllegalArgumentException("Expected '\"'");
            StringBuilder sb = new StringBuilder();
            while (pos < s.length()) {
                char c = s.charAt(pos++);
                if (c == '"') return sb.toString();
                if (c == '\\') {
                    char esc = s.charAt(pos++);
                    switch (esc) {
                        case '"': case '\\': case '/': sb.append(esc); break;
                        case 'b': sb.append('\b'); break;
                        case 'f': sb.append('\f'); break;
                        case 'n': sb.append('\n'); break;
                        case 'r': sb.append('\r'); break;
                        case 't': sb.append('\t'); break;
                        case 'u':
                            sb.append((char) Integer.parseInt(s.substring(pos, pos + 4), 16));
                            pos += 4;
                            break;
                        default: throw new IllegalArgumentException("Bad escape");
                    }
                } else {
                    sb.append(c);
                }
            }
            throw new IllegalArgumentException("Unterminated string");
        }
        Number parseNumber() {
            int start = pos;
            if (s.charAt(pos) == '-') pos++;
            while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++;
            boolean isDouble = false;
            if (pos < s.length() && s.charAt(pos) == '.') {
                isDouble = true; pos++;
                while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++;
            }
            if (pos < s.length() && (s.charAt(pos) == 'e' || s.charAt(pos) == 'E')) {
                isDouble = true; pos++;
                if (pos < s.length() && (s.charAt(pos) == '+' || s.charAt(pos) == '-')) pos++;
                while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++;
            }
            String token = s.substring(start, pos);
            if (isDouble) return Double.parseDouble(token);
            long l = Long.parseLong(token);
            if (l >= Integer.MIN_VALUE && l <= Integer.MAX_VALUE) return (int) l;
            return l;
        }
    }
}
`,
	}
}
