package main

import (
	"bytes"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidWidgetLayoutAndWiring(t *testing.T) {
	layout, err := renderandroid.Resources.ReadFile("resources/layout/gofastr_widget.xml")
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "gofastr_widget.xml", layout)
	for _, required := range []string{
		`android:id="@android:id/content"`,
		`android:id="@android:id/text1"`,
		`android:id="@android:id/text2"`,
		`android:id="@+id/gofastr_widget_actions"`,
		`android:id="@+id/gofastr_widget_action_1"`,
		`android:id="@+id/gofastr_widget_action_2"`,
		`android:id="@+id/gofastr_widget_action_3"`,
		`android:visibility="gone"`,
	} {
		if !bytes.Contains(layout, []byte(required)) {
			t.Errorf("gofastr_widget.xml omits %s", required)
		}
	}
	// Verify every XML element in the RemoteViews layout is a supported view class.
	decoder := xml.NewDecoder(bytes.NewReader(layout))
	supported := map[string]bool{"LinearLayout": true, "TextView": true, "Button": true}
	for {
		token, err := decoder.Token()
		if err != nil {
			break
		}
		if start, ok := token.(xml.StartElement); ok && !supported[start.Name.Local] {
			t.Errorf("gofastr_widget.xml uses unsupported RemoteViews element %q", start.Name.Local)
		}
	}

	a := nativeApp(t).forAndroid(34)
	a.Widgets = true
	a.URLScheme = "notes-demo"
	provider, err := render("templates/android/widget.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "widget.xml.tmpl", provider)
	if !bytes.Contains(provider, []byte(`android:initialLayout="@layout/gofastr_widget"`)) {
		t.Error("widget provider XML does not reference @layout/gofastr_widget")
	}

	activityBytes, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(activityBytes)
	for _, want := range []string{
		`caps.put("widgets/v1", widgetsEnabled() ? "available" : "unavailable");`,
		`caps.put("widget-actions/v1", widgetsEnabled() ? "available" : "unavailable");`,
		`if (omitUnknownCapability(hello, "widget-actions/v1", message)) continue;`,
		`advertised.remove("widget-actions/v1");`,
	} {
		if !strings.Contains(activity, want) {
			t.Errorf("GofastrActivity.java omits %q", want)
		}
	}
	servicesBytes, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(servicesBytes), `if(!host.widgetsEnabled()){finish(outcome("unsupported","Widgets are disabled."));return;}`) {
		t.Error("Services.java does not gate HomeWidget.perform on widgetsEnabled()")
	}
}

func TestAndroidWidgetActionEntryValidatesTokens(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	routeFrom := androidJavaSection(t, string(activity), "    private String routeFrom(Intent intent)", "    private String localRoute(String route)")
	ordinaryView := strings.Index(routeFrom, `if(!Intent.ACTION_VIEW.equals(intent.getAction()))`)
	for _, check := range []string{
		`if(intent.hasExtra(HomeWidget.ACTION_ID_EXTRA)) return "";`,
		`if(HomeWidget.OPEN_ACTION.equals(intent.getAction())) return widgetsEnabled() ? HomeWidget.actionRoute(this, intent) : "";`,
	} {
		if index := strings.Index(routeFrom, check); index < 0 || ordinaryView < index {
			t.Errorf("widget admission must run before ordinary links: missing or misplaced %s", check)
		}
	}
}

func TestAndroidWidgetActionsJVMFixture(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	homeWidget, err := renderandroid.Sources.ReadFile("HomeWidget.java")
	if err != nil {
		t.Fatal(err)
	}
	jsonHelper, err := renderandroid.Sources.ReadFile("JSON.java")
	if err != nil {
		t.Fatal(err)
	}
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidWidgetActionsFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	routeFrom := androidJavaSection(t, string(activity), "    private String routeFrom(Intent intent)", "    @Override protected void onDestroy()")
	coldRoute := androidJavaSection(t, string(activity), "        pendingRoute = state != null", "        lifecycle.execute(() -> {")
	warmRoute := androidJavaSection(t, string(activity), "    @Override protected void onNewIntent(Intent intent)", "    private void captureIncomingShare(")
	connect := androidJavaSection(t, string(activity), "    private JSONObject connect(", "    private JSONObject request(")

	dir := t.TempDir()
	files := map[string]string{
		"dev/gofastr/nativeui/HomeWidget.java":                  string(homeWidget),
		"dev/gofastr/nativeui/JSON.java":                        string(jsonHelper),
		"dev/gofastr/nativeui/AndroidWidgetActionsFixture.java": string(fixture),
		"dev/gofastr/nativeui/ActivityRouteHarness.java": `package dev.gofastr.nativeui;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Bundle;
import java.util.*;

final class WebLinks {
    static String route(String value, List<String> hosts) { return ""; }
}

class ActivityRouteBase extends Context {
    private final Context app;
    ActivityRouteBase(Context app, String scheme) {
        super(app.getPackageName(), scheme);
        this.app = app;
    }
    @Override public SharedPreferences getSharedPreferences(String name, int mode) {
        return app.getSharedPreferences(name, mode);
    }
    protected void onNewIntent(Intent intent) {}
}

final class ActivityRouteHarness extends ActivityRouteBase {
    private final String scheme;
    private final boolean widgets;
    private Intent intent;
    private String pendingRoute;
    private String navigatedRoute;
    private final Object current = new Object();
    private final RouteServices services = new RouteServices();
    private static class RouteServices {
        boolean isOAuthCallback(Intent intent) { return false; }
    }
    ActivityRouteHarness(Context context, String scheme, boolean widgets) {
        super(context, scheme);
        this.scheme = scheme;
        this.widgets = widgets;
    }
    protected String urlScheme() { return scheme; }
    protected boolean widgetsEnabled() { return widgets; }
    protected List<String> appLinkHosts() { return Collections.emptyList(); }
    protected boolean incomingSharesEnabled() { return false; }
    private Intent getIntent() { return intent; }
    private void setIntent(Intent intent) { this.intent = intent; }
    private void navigate(String route) { navigatedRoute = route; }
    private void captureIncomingShare(Intent intent, Bundle state) {}
    String coldLaunchRoute(Intent intent) {
        setIntent(intent);
        Bundle state = null;
` + coldRoute + `
        return pendingRoute;
    }
    String warmLaunchRoute(Intent intent) {
        navigatedRoute = "";
        onNewIntent(intent);
        return navigatedRoute;
    }
` + warmRoute + routeFrom + "\n}\n",
		"dev/gofastr/nativeui/WidgetConnectHarness.java": `package dev.gofastr.nativeui;
import org.json.JSONArray;
import org.json.JSONObject;
import java.util.*;

final class MotionSensors { static final String CAPABILITY = "motion/v1"; }
final class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
final class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
final class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
final class StoreReview { static final String CAPABILITY = "store-review/v1"; }
final class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }

final class WidgetConnectHarness {
    private final int mode;
    int attempts;
    WidgetConnectHarness(int mode) { this.mode = mode; }

    JSONObject command(JSONObject request) throws Exception {
        attempts++;
        JSONObject hello = request.getJSONObject("hello");
        if (mode == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (mode == 1 && caps.has("widget-actions/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"widget-actions/v1\""));
        }
        if (mode == 2 && caps.has("lifecycle/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        }
        return hello;
    }

    static void verifyDowngrades() throws Exception {
        Map<String, String> caps = new LinkedHashMap<>();
        caps.put("widgets/v1", "available");
        caps.put("widget-actions/v1", "available");
        caps.put("lifecycle/v1", "available");
        Map<String, List<String>> ops = new LinkedHashMap<>();
        ops.put("deviceinfo/v1", List.of("info", "battery", "observe-battery"));

        // Mode 1: older Go runtime rejects widget-actions/v1 explicitly; connect retries without it and preserves widgets/v1.
        WidgetConnectHarness rejectWidgetActions = new WidgetConnectHarness(1);
        JSONObject accepted1 = rejectWidgetActions.connect(caps, ops);
        AndroidWidgetActionsFixture.check(rejectWidgetActions.attempts == 2, "expected 2 hello attempts on widget-actions downgrade");
        JSONObject caps1 = accepted1.getJSONObject("capabilities");
        AndroidWidgetActionsFixture.check("available".equals(caps1.optString("widgets/v1")) && !caps1.has("widget-actions/v1"),
            "widget-actions/v1 was not omitted on downgrade: " + caps1);

        // Mode 2: even older Go runtime rejects lifecycle/v1; connect drops widget-actions/v1 too.
        WidgetConnectHarness rejectLifecycle = new WidgetConnectHarness(2);
        JSONObject accepted2 = rejectLifecycle.connect(caps, ops);
        AndroidWidgetActionsFixture.check(rejectLifecycle.attempts == 2, "expected 2 hello attempts on lifecycle downgrade");
        JSONObject caps2 = accepted2.getJSONObject("capabilities");
        AndroidWidgetActionsFixture.check("available".equals(caps2.optString("widgets/v1")) && !caps2.has("widget-actions/v1") && !caps2.has("lifecycle/v1"),
            "lifecycle downgrade kept widget-actions/v1: " + caps2);

        // Mode 0: legacy runtime rejects operations field with nativeui: invalid command; connect strips widget-actions/v1 and operations.
        WidgetConnectHarness legacy = new WidgetConnectHarness(0);
        JSONObject accepted0 = legacy.connect(caps, ops);
        AndroidWidgetActionsFixture.check(legacy.attempts == 2, "expected 2 hello attempts on legacy invalid command");
        JSONObject caps0 = accepted0.getJSONObject("capabilities");
        AndroidWidgetActionsFixture.check("available".equals(caps0.optString("widgets/v1")) && !caps0.has("widget-actions/v1") && !accepted0.has("operations"),
            "legacy downgrade kept widget-actions/v1 or operations: " + accepted0);
    }
` + connect + "\n}\n",
	}
	for name, content := range androidWidgetStubs() {
		files[name] = content
	}

	var sources []string
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, path)
	}
	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	compileArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, sources...)
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android widget actions fixture: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.AndroidWidgetActionsFixture").CombinedOutput(); err != nil {
		t.Fatalf("Android widget actions fixture failed: %v\n%s", err, output)
	}
}

func androidWidgetStubs() map[string]string {
	return map[string]string{
		"android/R.java": `package android;
public final class R {
    public static final class id {
        public static final int content = 1;
        public static final int text1 = 2;
        public static final int text2 = 3;
    }
}`,
		"android/view/View.java": `package android.view;
public class View {
    public static final int VISIBLE = 0;
    public static final int INVISIBLE = 4;
    public static final int GONE = 8;
}`,
		"android/graphics/Color.java": `package android.graphics;
public class Color {
    public static final int BLACK = 0xFF000000;
    public static final int WHITE = 0xFFFFFFFF;
    public static int rgb(int r, int g, int b) { return 0xFF000000 | (r << 16) | (g << 8) | b; }
}`,
		"android/os/Bundle.java": `package android.os;
import java.util.*;
public class Bundle {
    private final Map<String, Object> values = new HashMap<>();
    public boolean containsKey(String key) { return values.containsKey(key); }
    public void putString(String key, String value) { values.put(key, value); }
    public String getString(String key, String fallback) {
        Object v = values.get(key);
        return v instanceof String ? (String) v : fallback;
    }
    public void putInt(String key, int value) { values.put(key, value); }
    public int getInt(String key, int fallback) {
        Object v = values.get(key);
        return v instanceof Integer ? (Integer) v : fallback;
    }
}`,
		"android/os/Looper.java": `package android.os;
public class Looper {
    private static final Looper MAIN = new Looper();
    public static Looper getMainLooper() { return MAIN; }
}`,
		"android/os/Handler.java": `package android.os;
public class Handler {
    public Handler(Looper looper) {}
    public boolean post(Runnable r) { r.run(); return true; }
}`,
		"android/content/res/Configuration.java": `package android.content.res;
public class Configuration {
    public static final int UI_MODE_NIGHT_MASK = 0x30;
    public static final int UI_MODE_NIGHT_YES = 0x20;
    public int uiMode = 0;
}`,
		"android/content/res/Resources.java": `package android.content.res;
import java.util.*;
public class Resources {
    public final Configuration config = new Configuration();
    private final Map<String, Integer> ids = new HashMap<>();
    public void putId(String defType, String name, int id) { ids.put(defType + ":" + name, id); }
    public int getIdentifier(String name, String defType, String defPackage) {
        return ids.getOrDefault(defType + ":" + name, 0);
    }
    public Configuration getConfiguration() { return config; }
}`,
		"android/content/ComponentName.java": `package android.content;
import java.util.Objects;
public class ComponentName {
    private final String pkg, cls;
    public ComponentName(Context context, Class<?> cls) { this(context.getPackageName(), cls.getName()); }
    public ComponentName(String pkg, String cls) { this.pkg = pkg; this.cls = cls; }
    public String getPackageName() { return pkg; }
    public String getClassName() { return cls; }
    @Override public boolean equals(Object o) {
        return o instanceof ComponentName && Objects.equals(pkg, ((ComponentName) o).pkg) && Objects.equals(cls, ((ComponentName) o).cls);
    }
    @Override public int hashCode() { return Objects.hash(pkg, cls); }
    @Override public String toString() { return pkg + "/" + cls; }
}`,
		"android/net/Uri.java": `package android.net;
import java.io.ByteArrayOutputStream;
import java.nio.charset.StandardCharsets;
public class Uri {
    private final String raw, scheme, authority, encodedPath, encodedQuery, fragment;
    private Uri(String raw, String scheme, String authority, String encodedPath, String encodedQuery, String fragment) {
        this.raw = raw; this.scheme = scheme; this.authority = authority;
        this.encodedPath = encodedPath; this.encodedQuery = encodedQuery; this.fragment = fragment;
    }
    public static Uri parse(String value) {
        String s = value;
        String fragment = null;
        int hash = s.indexOf('#');
        if (hash >= 0) { fragment = s.substring(hash + 1); s = s.substring(0, hash); }
        String scheme = null;
        int colon = s.indexOf(':');
        if (colon > 0) { scheme = s.substring(0, colon); s = s.substring(colon + 1); }
        String query = null;
        int q = s.indexOf('?');
        if (q >= 0) { query = s.substring(q + 1); s = s.substring(0, q); }
        String authority = null;
        String path = null;
        if (s.startsWith("//")) {
            String rest = s.substring(2);
            int slash = rest.indexOf('/');
            if (slash >= 0) { authority = rest.substring(0, slash); path = rest.substring(slash); }
            else { authority = rest; path = ""; }
        } else if (s.startsWith("/")) {
            path = s;
        }
        return new Uri(value, scheme, authority, path, query, fragment);
    }
    public static String decode(String value) {
        if (value == null) return null;
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            if (c == '%' && i + 2 < value.length()) {
                int hi = Character.digit(value.charAt(i + 1), 16);
                int lo = Character.digit(value.charAt(i + 2), 16);
                if (hi >= 0 && lo >= 0) { out.write((hi << 4) | lo); i += 2; continue; }
            }
            byte[] b = String.valueOf(c).getBytes(StandardCharsets.UTF_8);
            out.write(b, 0, b.length);
        }
        return new String(out.toByteArray(), StandardCharsets.UTF_8);
    }
    public String getScheme() { return scheme; }
    public String getAuthority() { return authority; }
    public String getHost() { return authority; }
    public String getEncodedPath() { return encodedPath; }
    public String getEncodedQuery() { return encodedQuery; }
    public String getFragment() { return fragment; }
    @Override public String toString() { return raw; }
}`,
		"android/content/Intent.java": `package android.content;
import android.net.Uri;
import java.util.*;
public class Intent {
    public static final String ACTION_MAIN = "android.intent.action.MAIN";
    public static final String ACTION_VIEW = "android.intent.action.VIEW";
    public static final int FLAG_ACTIVITY_NEW_TASK = 0x10000000;
    public static final int FLAG_ACTIVITY_SINGLE_TOP = 0x20000000;
    public static final int FLAG_ACTIVITY_CLEAR_TOP = 0x04000000;
    private String action;
    private Uri data;
    private ComponentName component;
    private int flags;
    private final Map<String, Object> extras = new HashMap<>();
    public Intent() {}
    public Intent(String action) { this.action = action; }
    public Intent(String action, Uri data) { this.action = action; this.data = data; }
    public Intent(Intent other) {
        this.action = other.action; this.data = other.data;
        this.component = other.component; this.flags = other.flags;
        this.extras.putAll(other.extras);
    }
    public Intent setAction(String action) { this.action = action; return this; }
    public String getAction() { return action; }
    public Intent setData(Uri data) { this.data = data; return this; }
    public Uri getData() { return data; }
    public Intent setComponent(ComponentName component) { this.component = component; return this; }
    public ComponentName getComponent() { return component; }
    public Intent setFlags(int flags) { this.flags = flags; return this; }
    public int getFlags() { return flags; }
    public Intent putExtra(String key, String value) { extras.put(key, value); return this; }
    public boolean hasExtra(String key) { return extras.containsKey(key); }
    public String getStringExtra(String key) {
        Object v = extras.get(key);
        return v instanceof String ? (String) v : null;
    }
    public boolean getBooleanExtra(String key, boolean fallback) {
        Object v = extras.get(key);
        return v instanceof Boolean ? (Boolean) v : fallback;
    }
    @Override public String toString() {
        return "Intent{action=" + action + ", data=" + data + ", component=" + component + ", extras=" + extras + "}";
    }
}`,
		"android/app/PendingIntent.java": `package android.app;
import android.content.Context;
import android.content.Intent;
public class PendingIntent {
    public static final int FLAG_UPDATE_CURRENT = 1 << 27;
    public static final int FLAG_IMMUTABLE = 1 << 26;
    public final int requestCode;
    public final Intent intent;
    public final int flags;
    private PendingIntent(int requestCode, Intent intent, int flags) {
        this.requestCode = requestCode;
        this.intent = new Intent(intent);
        this.flags = flags;
    }
    public static PendingIntent getActivity(Context context, int requestCode, Intent intent, int flags) {
        return new PendingIntent(requestCode, intent, flags);
    }
}`,
		"android/content/SharedPreferences.java": `package android.content;
import java.util.*;
public class SharedPreferences {
    public interface Editor {
        Editor putString(String key, String value);
        Editor remove(String key);
        boolean commit();
    }
    private final Map<String, String> store = new HashMap<>();
    public synchronized Map<String, ?> getAll() { return new HashMap<>(store); }
    public synchronized String getString(String key, String defValue) {
        return store.containsKey(key) ? store.get(key) : defValue;
    }
    public Editor edit() {
        return new Editor() {
            private final Map<String, String> updates = new HashMap<>();
            private final Set<String> removals = new HashSet<>();
            public Editor putString(String key, String value) { removals.remove(key); updates.put(key, value); return this; }
            public Editor remove(String key) { updates.remove(key); removals.add(key); return this; }
            public boolean commit() {
                synchronized (SharedPreferences.this) {
                    for (String k : removals) store.remove(k);
                    store.putAll(updates);
                    return true;
                }
            }
        };
    }
}`,
		"android/content/pm/ApplicationInfo.java": `package android.content.pm;
import android.os.Bundle;
public class ApplicationInfo {
    public Bundle metaData = new Bundle();
    public String label = "Notes";
    public CharSequence loadLabel(PackageManager pm) { return label; }
}`,
		"android/content/pm/ActivityInfo.java": `package android.content.pm;
public class ActivityInfo {}`,
		"android/content/pm/PackageManager.java": `package android.content.pm;
import android.content.ComponentName;
import android.content.Intent;
public class PackageManager {
    public static final int GET_META_DATA = 0x80;
    public final ApplicationInfo appInfo = new ApplicationInfo();
    public String packageName;
    public PackageManager(String packageName, String scheme) {
        this.packageName = packageName;
        this.appInfo.metaData.putString("dev.gofastr.nativeui.widgetScheme", scheme);
    }
    public ApplicationInfo getApplicationInfo(String pkg, int flags) { return appInfo; }
    public ActivityInfo getReceiverInfo(ComponentName component, int flags) { return new ActivityInfo(); }
    public Intent getLaunchIntentForPackage(String pkg) {
        Intent launch = new Intent(Intent.ACTION_MAIN);
        launch.setComponent(new ComponentName(pkg, pkg + ".MainActivity"));
        return launch;
    }
}`,
		"android/content/Context.java": `package android.content;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.content.res.Resources;
public class Context {
    public static final int MODE_PRIVATE = 0;
    private final String packageName;
    public final SharedPreferences prefs = new SharedPreferences();
    public final PackageManager pm;
    public final Resources resources = new Resources();
    public Context(String packageName, String scheme) {
        this.packageName = packageName;
        this.pm = new PackageManager(packageName, scheme);
    }
    public Context getApplicationContext() { return this; }
    public String getPackageName() { return packageName; }
    public SharedPreferences getSharedPreferences(String name, int mode) { return prefs; }
    public PackageManager getPackageManager() { return pm; }
    public ApplicationInfo getApplicationInfo() { return pm.appInfo; }
    public Resources getResources() { return resources; }
}`,
		"android/widget/RemoteViews.java": `package android.widget;
import android.app.PendingIntent;
import android.view.View;
import java.util.*;
public class RemoteViews {
    public final String packageName;
    public final int layoutId;
    public final Map<Integer, String> texts = new HashMap<>();
    public final Map<Integer, String> descriptions = new HashMap<>();
    public final Map<Integer, Integer> visibilities = new HashMap<>();
    public final Map<Integer, PendingIntent> clicks = new HashMap<>();
    public final Map<Integer, Integer> textColors = new HashMap<>();
    public RemoteViews(String packageName, int layoutId) {
        this.packageName = packageName;
        this.layoutId = layoutId;
    }
    public void setTextViewText(int viewId, CharSequence text) { texts.put(viewId, text == null ? null : text.toString()); }
    public void setContentDescription(int viewId, CharSequence desc) { descriptions.put(viewId, desc == null ? null : desc.toString()); }
    public void setViewVisibility(int viewId, int visibility) { visibilities.put(viewId, visibility); }
    public int visibility(int viewId) { return visibilities.getOrDefault(viewId, View.GONE); }
    public void setOnClickPendingIntent(int viewId, PendingIntent pi) { clicks.put(viewId, pi); }
    public void setTextColor(int viewId, int color) { textColors.put(viewId, color); }
    public void setInt(int viewId, String methodName, int value) {}
    public void setBoolean(int viewId, String methodName, boolean value) {}
}`,
		"android/appwidget/AppWidgetManager.java": `package android.appwidget;
import android.content.ComponentName;
import android.content.Context;
import android.os.Bundle;
import android.widget.RemoteViews;
import java.util.*;
public class AppWidgetManager {
    public static final String OPTION_APPWIDGET_MIN_HEIGHT = "appWidgetMinHeight";
    private static final Map<Context, AppWidgetManager> INSTANCES = new WeakHashMap<>();
    public int[] widgetIds = new int[0];
    public final Map<Integer, RemoteViews> lastViews = new HashMap<>();
    public static synchronized AppWidgetManager getInstance(Context context) {
        return INSTANCES.computeIfAbsent(context.getApplicationContext(), k -> new AppWidgetManager());
    }
    public int[] getAppWidgetIds(ComponentName provider) { return widgetIds; }
    public Bundle getAppWidgetOptions(int appWidgetId) { return new Bundle(); }
    public void updateAppWidget(int appWidgetId, RemoteViews views) { lastViews.put(appWidgetId, views); }
}`,
		"android/appwidget/AppWidgetProvider.java": `package android.appwidget;
import android.content.Context;
import android.os.Bundle;
public class AppWidgetProvider {
    public void onUpdate(Context context, AppWidgetManager manager, int[] identifiers) {}
    public void onAppWidgetOptionsChanged(Context context, AppWidgetManager manager, int identifier, Bundle options) {}
}`,
		"org/json/JSONObject.java": `package org.json;
import java.util.*;
public class JSONObject {
    public static final Object NULL = new Object();
    final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(Map<?, ?> values) {
        for (Map.Entry<?, ?> entry : values.entrySet()) {
            fields.put(String.valueOf(entry.getKey()), wrap(entry.getValue()));
        }
    }
    public JSONObject(String source) throws Exception {
        Object parsed = new JsonParser(source).parseValue();
        if (!(parsed instanceof JSONObject)) throw new IllegalArgumentException("Expected JSON object");
        this.fields.putAll(((JSONObject) parsed).fields);
    }
    static Object wrap(Object value) {
        if (value == null) return NULL;
        if (value instanceof JSONObject || value instanceof JSONArray || value instanceof String || value instanceof Boolean || value instanceof Number) return value;
        if (value instanceof Collection) return new JSONArray((Collection<?>) value);
        if (value instanceof Map) return new JSONObject((Map<?, ?>) value);
        return value;
    }
    public JSONObject put(String key, Object value) { fields.put(key, value == null ? NULL : wrap(value)); return this; }
    public Object remove(String key) { return fields.remove(key); }
    public boolean has(String key) { return fields.containsKey(key); }
    public boolean isNull(String key) { Object v = fields.get(key); return v == null || v == NULL; }
    public Object opt(String key) { Object v = fields.get(key); return v == NULL ? null : v; }
    public String getString(String key) {
        Object v = opt(key);
        if (v == null) throw new IllegalArgumentException("Missing " + key);
        return String.valueOf(v);
    }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) { Object v = opt(key); return v == null ? fallback : String.valueOf(v); }
    public boolean optBoolean(String key) { Object v = opt(key); return Boolean.TRUE.equals(v); }
    public JSONObject optJSONObject(String key) { Object v = opt(key); return v instanceof JSONObject ? (JSONObject) v : null; }
    public JSONObject getJSONObject(String key) {
        JSONObject v = optJSONObject(key);
        if (v == null) throw new IllegalArgumentException("Missing object " + key);
        return v;
    }
    public JSONArray optJSONArray(String key) { Object v = opt(key); return v instanceof JSONArray ? (JSONArray) v : null; }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    @Override public String toString() {
        StringBuilder out = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> entry : fields.entrySet()) {
            if (!first) out.append(',');
            first = false;
            out.append(quote(entry.getKey())).append(':').append(encode(entry.getValue()));
        }
        return out.append('}').toString();
    }
    static String encode(Object v) {
        if (v == null || v == NULL) return "null";
        if (v instanceof String) return quote((String) v);
        if (v instanceof JSONObject || v instanceof JSONArray || v instanceof Boolean || v instanceof Number) return v.toString();
        return quote(String.valueOf(v));
    }
    static String quote(String s) {
        StringBuilder out = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"': out.append("\\\""); break;
                case '\\': out.append("\\\\"); break;
                case '\n': out.append("\\n"); break;
                case '\r': out.append("\\r"); break;
                case '\t': out.append("\\t"); break;
                default:
                    if (c < 0x20) out.append(String.format("\\u%04x", (int) c));
                    else out.append(c);
            }
        }
        return out.append('"').toString();
    }
    static final class JsonParser {
        private final String s;
        private int pos;
        JsonParser(String s) { this.s = s; }
        void skip() { while (pos < s.length() && Character.isWhitespace(s.charAt(pos))) pos++; }
        Object parseValue() {
            skip();
            if (pos >= s.length()) throw new IllegalArgumentException("Unexpected end");
            char c = s.charAt(pos);
            if (c == '{') return parseObject();
            if (c == '[') return parseArray();
            if (c == '"') return parseString();
            if (s.startsWith("true", pos)) { pos += 4; return Boolean.TRUE; }
            if (s.startsWith("false", pos)) { pos += 5; return Boolean.FALSE; }
            if (s.startsWith("null", pos)) { pos += 4; return NULL; }
            int start = pos;
            while (pos < s.length() && "-0123456789.eE+".indexOf(s.charAt(pos)) >= 0) pos++;
            if (pos == start) throw new IllegalArgumentException("Unexpected char " + c);
            String num = s.substring(start, pos);
            return num.contains(".") ? Double.valueOf(num) : Long.valueOf(num);
        }
        JSONObject parseObject() {
            pos++; // {
            JSONObject obj = new JSONObject();
            skip();
            if (pos < s.length() && s.charAt(pos) == '}') { pos++; return obj; }
            for (;;) {
                skip();
                String key = parseString();
                skip();
                if (pos >= s.length() || s.charAt(pos++) != ':') throw new IllegalArgumentException("Expected :");
                obj.fields.put(key, parseValue());
                skip();
                char next = s.charAt(pos++);
                if (next == '}') return obj;
                if (next != ',') throw new IllegalArgumentException("Expected ,");
            }
        }
        JSONArray parseArray() {
            pos++; // [
            JSONArray arr = new JSONArray();
            skip();
            if (pos < s.length() && s.charAt(pos) == ']') { pos++; return arr; }
            for (;;) {
                arr.values.add(parseValue());
                skip();
                char next = s.charAt(pos++);
                if (next == ']') return arr;
                if (next != ',') throw new IllegalArgumentException("Expected ,");
            }
        }
        String parseString() {
            if (s.charAt(pos++) != '"') throw new IllegalArgumentException("Expected string");
            StringBuilder out = new StringBuilder();
            while (pos < s.length()) {
                char c = s.charAt(pos++);
                if (c == '"') return out.toString();
                if (c == '\\') {
                    char e = s.charAt(pos++);
                    switch (e) {
                        case '"': out.append('"'); break;
                        case '\\': out.append('\\'); break;
                        case '/': out.append('/'); break;
                        case 'n': out.append('\n'); break;
                        case 'r': out.append('\r'); break;
                        case 't': out.append('\t'); break;
                        case 'u':
                            out.append((char) Integer.parseInt(s.substring(pos, pos + 4), 16));
                            pos += 4;
                            break;
                        default: out.append(e);
                    }
                } else out.append(c);
            }
            throw new IllegalArgumentException("Unterminated string");
        }
    }
}`,
		"org/json/JSONArray.java": `package org.json;
import java.util.*;
public class JSONArray {
    final List<Object> values = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(Collection<?> items) { for (Object item : items) values.add(JSONObject.wrap(item)); }
    public JSONArray put(Object value) { values.add(JSONObject.wrap(value)); return this; }
    public int length() { return values.size(); }
    public JSONObject optJSONObject(int index) {
        if (index < 0 || index >= values.size()) return null;
        Object v = values.get(index);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONObject getJSONObject(int index) {
        JSONObject v = optJSONObject(index);
        if (v == null) throw new IllegalArgumentException("Missing array object at " + index);
        return v;
    }
    public String optString(int index) {
        if (index < 0 || index >= values.size()) return "";
        Object v = values.get(index);
        return v == null || v == JSONObject.NULL ? "" : String.valueOf(v);
    }
    @Override public String toString() {
        StringBuilder out = new StringBuilder("[");
        for (int i = 0; i < values.size(); i++) {
            if (i > 0) out.append(',');
            out.append(JSONObject.encode(values.get(i)));
        }
        return out.append(']').toString();
    }
}`,
	}
}
