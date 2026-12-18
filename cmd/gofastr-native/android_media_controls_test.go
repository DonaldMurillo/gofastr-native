package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidMediaControlsBuildGatingAndManifestDeduplication(t *testing.T) {
	t.Parallel()
	const (
		fgPerm      = `<uses-permission android:name="android.permission.FOREGROUND_SERVICE" />`
		mediaPerm   = `<uses-permission android:name="android.permission.FOREGROUND_SERVICE_MEDIA_PLAYBACK" />`
		serviceDecl = `<service android:name="dev.gofastr.nativeui.MediaPlaybackService" android:exported="false" android:foregroundServiceType="mediaPlayback" />`
		hook        = `protected boolean backgroundAudioEnabled() { return true; }`
	)
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.AndroidBackgroundAudio = enabled
		if err := validateDeviceFeatures(a, "android-emu"); err != nil {
			t.Fatalf("enabled=%t: %v", enabled, err)
		}
		if err := validateDeviceFeatures(a, "android-device"); err != nil {
			t.Fatalf("enabled=%t android-device: %v", enabled, err)
		}
		host, err := render("templates/android/NativeActivity.java.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(host, []byte(hook)) != enabled {
			t.Errorf("enabled=%t: unexpected backgroundAudioEnabled override in NativeActivity", enabled)
		}
		manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		wellFormed(t, "Android background audio manifest", manifest)
		if bytes.Contains(manifest, []byte(fgPerm)) != enabled {
			t.Errorf("enabled=%t: unexpected FOREGROUND_SERVICE permission", enabled)
		}
		if bytes.Contains(manifest, []byte(mediaPerm)) != enabled {
			t.Errorf("enabled=%t: unexpected FOREGROUND_SERVICE_MEDIA_PLAYBACK permission", enabled)
		}
		if bytes.Contains(manifest, []byte(serviceDecl)) != enabled {
			t.Errorf("enabled=%t: unexpected MediaPlaybackService declaration", enabled)
		}
		if enabled {
			// Verify deduplication when an extension also declares FOREGROUND_SERVICE.
			withExt := a
			withExt.Extensions = []compiledExtension{{
				manifest: extension.Manifest{
					Name: "example.ext/v1",
					Android: &extension.Android{
						Permissions: []string{
							"android.permission.FOREGROUND_SERVICE",
							"android.permission.FOREGROUND_SERVICE_MEDIA_PLAYBACK",
							"android.permission.WAKE_LOCK",
						},
					},
				},
			}}
			dedupManifest, err := render("templates/android/AndroidManifest.xml.tmpl", withExt)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, "deduplicated background audio manifest", dedupManifest)
			if n := bytes.Count(dedupManifest, []byte(`"android.permission.FOREGROUND_SERVICE"`)); n != 1 {
				t.Errorf("FOREGROUND_SERVICE declared %d times, want 1", n)
			}
			if n := bytes.Count(dedupManifest, []byte(`"android.permission.FOREGROUND_SERVICE_MEDIA_PLAYBACK"`)); n != 1 {
				t.Errorf("FOREGROUND_SERVICE_MEDIA_PLAYBACK declared %d times, want 1", n)
			}
			if n := bytes.Count(dedupManifest, []byte(`"android.permission.WAKE_LOCK"`)); n != 1 {
				t.Errorf("extension WAKE_LOCK declared %d times, want 1", n)
			}

			if validateDeviceFeatures(a, "ios-sim") == nil || validateDeviceFeatures(a, "ios-device") == nil {
				t.Fatal("iOS accepted --android-background-audio")
			}
			webview := a
			webview.Renderer = "webview"
			if validateDeviceFeatures(webview, "android-emu") == nil {
				t.Fatal("WebView accepted --android-background-audio")
			}
		}
	}

	// CLI flag gating: doctor and desktop reject --android-background-audio; native Android dry-run accepts it.
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"doctor", "--platform", "android-emu", "--android-background-audio"}, &stdout, &stderr); code != 2 {
		t.Fatalf("doctor accepted --android-background-audio: code=%d stderr=%s", code, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"build", "--platform", "windows", "--renderer", "native", "--pkg", "../../examples/gallery/gallerynative", "--android-background-audio", "--dry-run"}, &stdout, &stderr); code != 2 {
		t.Fatalf("desktop accepted --android-background-audio: code=%d stderr=%s", code, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	outDir := filepath.Join(t.TempDir(), "unwritten")
	if code := run(context.Background(), []string{"build", "--platform", "android-emu", "--renderer", "native", "--pkg", "../../examples/gallery/gallerynative", "--android-background-audio", "--out", outDir, "--dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("native Android dry-run with --android-background-audio failed: code=%d stderr=%s", code, &stderr)
	}
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote output directory")
	}
}

func TestAndroidMediaControlsHostWiringAndLegacyHello(t *testing.T) {
	t.Parallel()
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	hello := androidJavaSection(t, string(activity), "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	for _, want := range []string{
		`caps.put("media-controls/v1", backgroundAudioEnabled() ? "available" : "unavailable");`,
		`if (backgroundAudioEnabled()) operations.put("media-controls/v1", MediaControls.operations());`,
	} {
		if !strings.Contains(hello, want) {
			t.Errorf("missing capability declaration %s", want)
		}
	}
	if strings.Contains(hello, "MediaSession") || strings.Contains(hello, "MediaPlaybackService") {
		t.Fatal("capability discovery touched MediaSession or MediaPlaybackService")
	}
	destroy := androidJavaSection(t, string(activity), "protected void onDestroy()", "JSONObject command(JSONObject request)")
	if !strings.Contains(destroy, "if (mediaControlsEvents != null) mediaControlsEvents.close();") ||
		!strings.Contains(destroy, "mediaControlsWaits.shutdown();") {
		t.Fatal("activity destroy must close mediaControlsEvents and shut down mediaControlsWaits")
	}
	for _, tc := range []struct {
		name, start, end, call string
	}{
		{"Services run dispatch", "void run(", "private void openURL(", `else if(request.has("mediaControls")) mediaControls.perform(request.optJSONObject("mediaControls"), admittedAction && foreground, taskCallback(this::finish));`},
		{"Services pause", "void pause()", "void stopped()", "mediaControls.pause();"},
		{"Services stopped", "void stopped()", "void ownerLost(", "mediaControls.stopped();"},
		{"Services dispose", "void dispose()", "void activityResult(", "mediaControls.dispose();"},
	} {
		section := androidJavaSection(t, string(services), tc.start, tc.end)
		if !strings.Contains(section, tc.call) {
			t.Errorf("%s: missing %s", tc.name, tc.call)
		}
	}

	// Verify production GofastrActivity.connect downgrades when an older Go runtime rejects media-controls/v1.
	connect := androidJavaSection(t, string(activity), "    private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "MediaControlsHelloChecks", `import java.util.*;
public class MediaControlsHelloChecks {
`+androidConnectCapabilities+`
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { return (String) get(key); }
    }
    static class JSONArray extends ArrayList<String> {
        JSONArray(List<String> values) { super(values); }
    }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
            return result;
        }
    }

    int mode; // 0 = supports media-controls/v1, 1 = rejects media-controls/v1, 2 = rejects lifecycle/v1, 3 = rejects operations
    int calls;
    JSONObject command(JSONObject req) throws Exception {
        calls++;
        JSONObject hello = req.getJSONObject("hello");
        if (mode == 3 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (mode == 1 && caps.has("media-controls/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"media-controls/v1\""));
        }
        if (mode == 2 && caps.has("lifecycle/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        }
        return hello;
    }

    static void check(boolean cond, String msg) { if (!cond) throw new AssertionError(msg); }

    public static void main(String[] args) throws Exception {
        for (int mode = 0; mode <= 3; mode++) {
            MediaControlsHelloChecks host = new MediaControlsHelloChecks();
            host.mode = mode;
            JSONObject accepted = host.connect(
                    Map.of("lifecycle/v1", "available", "media-controls/v1", "available"),
                    Map.of("media-controls/v1", List.of("publish", "clear", "observe-controls"),
                           "deviceinfo/v1", List.of("info", "battery", "observe-battery")));
            JSONObject caps = accepted.getJSONObject("capabilities");
            JSONObject ops = accepted.optJSONObject("operations");
            if (mode == 0) {
                check(host.calls == 1 && caps.has("media-controls/v1") && ops.has("media-controls/v1"), "modern connect failed");
            } else {
                check(host.calls == 2 && !caps.has("media-controls/v1") && (ops == null || !ops.has("media-controls/v1")),
                        "legacy downgrade mode=" + mode + " failed: " + accepted);
            }
        }
    }
`+connect+"\n}")
}

func TestAndroidMediaControlsAdapterBehavior(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidMediaControlsFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"dev/gofastr/nativeui/AndroidMediaControlsFixture.java": string(fixture),
		"android/R.java": `package android;
public final class R {
    public static final class drawable {
        public static final int ic_media_play = 1;
        public static final int ic_media_pause = 2;
        public static final int ic_media_next = 3;
        public static final int ic_media_previous = 4;
        public static final int ic_menu_close_clear_cancel = 5;
        public static final int ic_menu_mylocation = 6;
    }
}`,
		"android/os/Build.java": `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`,
		"android/os/IBinder.java": `package android.os;
public interface IBinder {}`,
		"android/os/SystemClock.java": `package android.os;
public class SystemClock {
    public static long nowNanos = 1000L;
    public static long elapsedRealtimeNanos() { return nowNanos; }
}`,
		"android/util/Log.java": `package android.util;
public class Log {
    public static void w(String tag, String message, Throwable error) {}
}`,
		"android/content/pm/ServiceInfo.java": `package android.content.pm;
public class ServiceInfo {
    public static final int FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK = 2;
    public static final int FOREGROUND_SERVICE_TYPE_LOCATION = 8;
}`,
		"android/content/pm/PackageManager.java": `package android.content.pm;
import android.content.Intent;
public class PackageManager {
    public Intent getLaunchIntentForPackage(String pkg) { return new Intent().setAction("android.intent.action.MAIN"); }
}`,
		"android/content/Intent.java": `package android.content;
import java.util.LinkedHashMap;
import java.util.Map;
public class Intent {
    public Class<?> target;
    public String action;
    public final Map<String, Object> extras = new LinkedHashMap<>();
    public Intent() {}
    public Intent(Context context, Class<?> cls) { this.target = cls; }
    public Intent setAction(String action) { this.action = action; return this; }
    public String getAction() { return action; }
    public Intent putExtra(String key, String value) { extras.put(key, value); return this; }
    public String getStringExtra(String key) { Object v = extras.get(key); return v instanceof String ? (String) v : null; }
}`,
		"android/content/Context.java": `package android.content;
import android.app.NotificationManager;
import android.content.pm.PackageManager;
import java.util.ArrayList;
import java.util.List;
public class Context {
    public static final String NOTIFICATION_SERVICE = "notification";
    public final List<Intent> startedServices = new ArrayList<>();
    public final List<Intent> startedForegroundServices = new ArrayList<>();
    public boolean refuseLaunch;
    public boolean missingService;
    public NotificationManager notificationManager = new NotificationManager();
    public final PackageManager packageManager = new PackageManager();
    public ComponentName startService(Intent intent) {
        if (refuseLaunch) throw new SecurityException("/private/service-launch");
        startedServices.add(intent);
        return missingService ? null : new ComponentName();
    }
    public ComponentName startForegroundService(Intent intent) {
        if (refuseLaunch) throw new SecurityException("/private/service-launch");
        startedForegroundServices.add(intent);
        return missingService ? null : new ComponentName();
    }
    public Object getSystemService(String name) {
        if (NOTIFICATION_SERVICE.equals(name)) return notificationManager;
        return null;
    }
    public PackageManager getPackageManager() { return packageManager; }
    public String getPackageName() { return "dev.gofastr.test"; }
}`,
		"android/content/ComponentName.java": `package android.content;
public class ComponentName {}`,
		"android/graphics/drawable/Icon.java": `package android.graphics.drawable;
import android.content.Context;
public class Icon {
    public final int resId;
    private Icon(int resId) { this.resId = resId; }
    public static Icon createWithResource(Context ctx, int resId) { return new Icon(resId); }
}`,
		"android/app/PendingIntent.java": `package android.app;
import android.content.Context;
import android.content.Intent;
public class PendingIntent {
    public static final int FLAG_IMMUTABLE = 1 << 26;
    public static final int FLAG_UPDATE_CURRENT = 1 << 27;
    public final Intent intent;
    private PendingIntent(Intent intent) { this.intent = intent; }
    public static PendingIntent getActivity(Context ctx, int code, Intent intent, int flags) { return new PendingIntent(intent); }
    public static PendingIntent getService(Context ctx, int code, Intent intent, int flags) { return new PendingIntent(intent); }
}`,
		"android/app/NotificationChannel.java": `package android.app;
public class NotificationChannel {
    public final String id, name;
    public final int importance;
    public boolean showBadge = true;
    public NotificationChannel(String id, CharSequence name, int importance) {
        this.id = id; this.name = name.toString(); this.importance = importance;
    }
    public int getImportance() { return importance; }
    public void setShowBadge(boolean show) { this.showBadge = show; }
}`,
		"android/app/NotificationManager.java": `package android.app;
import java.util.ArrayList;
import java.util.List;
public class NotificationManager {
    public static final int IMPORTANCE_NONE = 0;
    public static final int IMPORTANCE_LOW = 2;
    public boolean enabled = true;
    public NotificationChannel channel;
    public boolean areNotificationsEnabled() { return enabled; }
    public NotificationChannel getNotificationChannel(String id) { return channel; }
    public final List<NotificationChannel> channels = new ArrayList<>();
    public final java.util.Map<Integer, Notification> notifications = new java.util.HashMap<>();
    public void createNotificationChannel(NotificationChannel ch) { channels.add(ch); }
    public void notify(int id, Notification n) { notifications.put(id, n); }
    public void cancel(int id) { notifications.remove(id); }
}`,
		"android/app/Notification.java": `package android.app;
import android.content.Context;
import android.graphics.drawable.Icon;
import android.media.session.MediaSession;
import java.util.ArrayList;
import java.util.List;
public class Notification {
    public static final int VISIBILITY_PRIVATE = 0;
    public static final int VISIBILITY_PUBLIC = 1;
    public Style style;
    public String title, text;
    public boolean ongoing;
    public final List<Action> actions = new ArrayList<>();
    public static class Style {}
    public static class MediaStyle extends Style {
        public MediaSession.Token token;
        public int[] compactActions;
        public MediaStyle setMediaSession(MediaSession.Token token) { this.token = token; return this; }
        public MediaStyle setShowActionsInCompactView(int... actions) { this.compactActions = actions; return this; }
    }
    public static class Action {
        public final Icon icon;
        public final CharSequence title;
        public final PendingIntent intent;
        public Action(Icon icon, CharSequence title, PendingIntent intent) {
            this.icon = icon; this.title = title; this.intent = intent;
        }
        public static class Builder {
            private final Icon icon;
            private final CharSequence title;
            private final PendingIntent intent;
            public Builder(Icon icon, CharSequence title, PendingIntent intent) {
                this.icon = icon; this.title = title; this.intent = intent;
            }
            public Action build() { return new Action(icon, title, intent); }
        }
    }
    public static class Builder {
        private final Notification n = new Notification();
        public Builder(Context ctx) {}
        public Builder(Context ctx, String channelId) {}
        public Builder setSmallIcon(int resId) { return this; }
        public Builder setContentTitle(CharSequence title) { n.title = title == null ? "" : title.toString(); return this; }
        public Builder setContentText(CharSequence text) { n.text = text == null ? "" : text.toString(); return this; }
        public Builder setOngoing(boolean ongoing) { n.ongoing = ongoing; return this; }
        public Builder setVisibility(int v) { return this; }
        public Builder setContentIntent(PendingIntent pi) { return this; }
        public Builder addAction(Action a) { n.actions.add(a); return this; }
        public Builder setStyle(Style s) { n.style = s; return this; }
        public Notification build() { return n; }
    }
}`,
		"android/app/Service.java": `package android.app;
import android.content.Context;
import android.content.Intent;
import android.os.IBinder;
public abstract class Service extends Context {
    public static final int START_NOT_STICKY = 2;
    public static final int STOP_FOREGROUND_REMOVE = 1;
    public static final int STOP_FOREGROUND_DETACH = 2;
    private Context delegate;
    public Notification foregroundNotification;
    public int foregroundType;
    public int foregroundId;
    public boolean stoppedSelf;
    public boolean refusePromotion;
    public void attachContext(Context ctx) { this.delegate = ctx; }
    @Override public Object getSystemService(String name) { return delegate != null ? delegate.getSystemService(name) : super.getSystemService(name); }
    @Override public android.content.pm.PackageManager getPackageManager() { return delegate != null ? delegate.getPackageManager() : super.getPackageManager(); }
    @Override public String getPackageName() { return delegate != null ? delegate.getPackageName() : super.getPackageName(); }
    public abstract IBinder onBind(Intent intent);
    public int onStartCommand(Intent intent, int flags, int startId) { return START_NOT_STICKY; }
    public void onTaskRemoved(Intent rootIntent) {}
    public void onDestroy() {}
    public void startForeground(int id, Notification n) {
        if (refusePromotion) throw new SecurityException("/private/service-promotion");
        this.foregroundNotification = n;
        this.foregroundId = id;
        ((NotificationManager) getSystemService(NOTIFICATION_SERVICE)).notify(id, n);
    }
    public void startForeground(int id, Notification n, int type) { startForeground(id, n); this.foregroundType = type; }
    public void stopForeground(int flags) {
        if (flags == STOP_FOREGROUND_REMOVE) {
            ((NotificationManager) getSystemService(NOTIFICATION_SERVICE)).cancel(foregroundId);
        }
        this.foregroundNotification = null;
    }
    public void stopSelf() { this.stoppedSelf = true; }
    public void stopSelf(int startId) { stopSelf(); }
}`,
		"android/media/MediaMetadata.java": `package android.media;
import java.util.LinkedHashMap;
import java.util.Map;
public class MediaMetadata {
    public static final String METADATA_KEY_TITLE = "android.media.metadata.TITLE";
    public static final String METADATA_KEY_ARTIST = "android.media.metadata.ARTIST";
    public static final String METADATA_KEY_ALBUM = "android.media.metadata.ALBUM";
    public static final String METADATA_KEY_DURATION = "android.media.metadata.DURATION";
    public final Map<String, String> strings = new LinkedHashMap<>();
    public final Map<String, Long> longs = new LinkedHashMap<>();
    public static class Builder {
        private final MediaMetadata m = new MediaMetadata();
        public Builder putString(String key, String value) { m.strings.put(key, value); return this; }
        public Builder putLong(String key, long value) { m.longs.put(key, value); return this; }
        public MediaMetadata build() { return m; }
    }
}`,
		"android/media/session/PlaybackState.java": `package android.media.session;
public class PlaybackState {
    public static final int STATE_STOPPED = 1;
    public static final int STATE_PAUSED = 2;
    public static final int STATE_PLAYING = 3;
    public static final int STATE_BUFFERING = 6;
    public static final long ACTION_STOP = 1L << 0;
    public static final long ACTION_PAUSE = 1L << 1;
    public static final long ACTION_PLAY = 1L << 2;
    public static final long ACTION_SKIP_TO_PREVIOUS = 1L << 4;
    public static final long ACTION_SKIP_TO_NEXT = 1L << 5;
    public static final long ACTION_SEEK_TO = 1L << 8;
    public static final long ACTION_PLAY_PAUSE = 1L << 9;
    public int state;
    public long position;
    public float speed;
    public long actions;
    public static class Builder {
        private final PlaybackState s = new PlaybackState();
        public Builder setActions(long actions) { s.actions = actions; return this; }
        public Builder setState(int state, long position, float speed) {
            s.state = state; s.position = position; s.speed = speed; return this;
        }
        public PlaybackState build() { return s; }
    }
}`,
		"android/media/session/MediaSession.java": `package android.media.session;
import android.content.Context;
import android.media.MediaMetadata;
import java.util.ArrayList;
import java.util.List;
public class MediaSession {
    public static final List<MediaSession> created = new ArrayList<>();
    public static void resetTracking() { created.clear(); }
    public static class Token {}
    public static abstract class Callback {
        public void onPlay() {}
        public void onPause() {}
        public void onStop() {}
        public void onSkipToNext() {}
        public void onSkipToPrevious() {}
        public void onSeekTo(long pos) {}
    }
    public final String tag;
    public final Token token = new Token();
    public Callback callback;
    public MediaMetadata metadata;
    public PlaybackState playbackState;
    public boolean active;
    public boolean released;
    public MediaSession(Context context, String tag) { this.tag = tag; created.add(this); }
    public void setCallback(Callback cb) { this.callback = cb; }
    public void setMetadata(MediaMetadata metadata) { this.metadata = metadata; }
    public void setPlaybackState(PlaybackState state) { this.playbackState = state; }
    public void setActive(boolean active) { this.active = active; }
    public Token getSessionToken() { return token; }
    public void release() { this.released = true; }
}`,
		"org/json/JSONObject.java": `package org.json;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(String ignored) {}
    public JSONObject(Map<String, ?> map) { fields.putAll(map); }
    public JSONObject put(String key, Object value) { fields.put(key, value); return this; }
    public boolean has(String key) { return fields.containsKey(key); }
    public boolean isNull(String key) { return fields.get(key) == null; }
    public Object opt(String key) { return fields.get(key); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) { Object v = fields.get(key); return v == null ? fallback : v.toString(); }
    public long optLong(String key) { return optLong(key, 0L); }
    public long optLong(String key, long fallback) { Object v = fields.get(key); return v instanceof Number ? ((Number) v).longValue() : fallback; }
    public double optDouble(String key, double fallback) { Object v = fields.get(key); return v instanceof Number ? ((Number) v).doubleValue() : fallback; }
    public boolean optBoolean(String key) { return optBoolean(key, false); }
    public boolean optBoolean(String key, boolean fallback) { Object v = fields.get(key); return v instanceof Boolean ? (Boolean) v : fallback; }
    public JSONObject optJSONObject(String key) { Object v = fields.get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
    public JSONArray optJSONArray(String key) { Object v = fields.get(key); return v instanceof JSONArray ? (JSONArray) v : null; }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    @Override public String toString() { return fields.toString(); }
}`,
		"org/json/JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.Collection;
import java.util.List;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(Collection<?> c) { items.addAll(c); }
    public int length() { return items.size(); }
    public Object opt(int i) { return i >= 0 && i < items.size() ? items.get(i) : null; }
}`,
	}
	for _, prod := range []string{"MediaControls.java", "MediaPlaybackService.java", "BackgroundLocationService.java", "AppEventRelay.java", "MotionEventRelay.java", "JSON.java"} {
		raw, err := renderandroid.Sources.ReadFile(prod)
		if err != nil {
			t.Fatal(err)
		}
		files["dev/gofastr/nativeui/"+prod] = string(raw)
	}
	var sources []string
	for rel, content := range files {
		full := filepath.Join(dir, "src", filepath.FromSlash(rel))
		if err := writeSource(full, []byte(content)); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, full)
	}
	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	compileArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, sources...)
	if out, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("javac MediaControls fixture failed: %v\n%s", err, out)
	}
	if out, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.AndroidMediaControlsFixture").CombinedOutput(); err != nil {
		t.Fatalf("AndroidMediaControlsFixture failed: %v\n%s", err, out)
	}
}
