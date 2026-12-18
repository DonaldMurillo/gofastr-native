package offlinemaps_test

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/offlinemaps"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidOfflineMapsPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"OfflineMapsPolicy.java",
		filepath.Join("testdata", "OfflineMapsPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile OfflineMapsPolicy.java and JVM fixture: %v\n%s", err, output)
	}

	vectors := []struct {
		bounds offlinemaps.Bounds
		minZ   int
		maxZ   int
	}{
		{offlinemaps.Bounds{South: -85.0511, West: -180, North: 85.0511, East: 180}, 0, 0},
		{offlinemaps.Bounds{South: -85.0511, West: -180, North: 85.0511, East: 180}, 0, 3},
		{offlinemaps.Bounds{South: 37.75, West: -122.45, North: 37.80, East: -122.40}, 10, 12},
		{offlinemaps.Bounds{South: 37.7793, West: -122.4193, North: 37.7793, East: -122.4193}, 0, 18},
		{offlinemaps.Bounds{South: -33.90, West: 151.15, North: -33.80, East: 151.25}, 9, 13},
		{offlinemaps.Bounds{South: 0.001, West: -180, North: 85.0511, East: 180}, 5, 5},
	}

	args := []string{"-cp", classes, "dev.gofastr.nativeui.OfflineMapsPolicyTest", t.TempDir()}
	for _, v := range vectors {
		count, err := offlinemaps.TileCount(v.bounds, v.minZ, v.maxZ)
		if err != nil {
			t.Fatalf("Go TileCount(%+v, %d, %d): %v", v.bounds, v.minZ, v.maxZ, err)
		}
		args = append(args, fmt.Sprintf("%.6f,%.6f,%.6f,%.6f,%d,%d,%d",
			v.bounds.South, v.bounds.West, v.bounds.North, v.bounds.East, v.minZ, v.maxZ, count))
	}

	output, err := exec.Command(java, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("run OfflineMapsPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidGofastrOfflineMapsAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}

	dir := t.TempDir()
	stubsDir := filepath.Join(dir, "stubs")
	stubFiles := map[string]string{
		"android/os/Bundle.java": `package android.os;
public class Bundle {}
`,
		"android/system/ErrnoException.java": `package android.system;
public class ErrnoException extends Exception {}
`,
		"android/system/StructStat.java": `package android.system;
public class StructStat {
    public final int st_mode;
    StructStat(int mode) { st_mode = mode; }
}
`,
		"android/system/OsConstants.java": `package android.system;
public final class OsConstants {
    public static final int S_IFDIR = 0040000;
    public static boolean S_ISDIR(int mode) { return mode == S_IFDIR; }
}
`,
		"android/system/Os.java": `package android.system;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.nio.file.Path;
import java.nio.file.attribute.BasicFileAttributes;
public final class Os {
    public static StructStat lstat(String path) throws ErrnoException {
        try {
            BasicFileAttributes attributes = Files.readAttributes(
                    Path.of(path), BasicFileAttributes.class, LinkOption.NOFOLLOW_LINKS);
            return new StructStat(attributes.isDirectory() ? OsConstants.S_IFDIR : 0);
        } catch (IOException error) {
            throw new ErrnoException();
        }
    }
}
`,
		"android/content/Context.java": `package android.content;
import java.io.File;
public class Context {
    public static final String CONNECTIVITY_SERVICE = "connectivity";
    private final File filesDir;
    private final Object connectivity;
    public Context(File filesDir, Object connectivity) {
        this.filesDir = filesDir;
        this.connectivity = connectivity;
    }
    public Context getApplicationContext() { return this; }
    public File getFilesDir() { return filesDir; }
    public Object getSystemService(String name) {
        return CONNECTIVITY_SERVICE.equals(name) ? connectivity : null;
    }
}
`,
		"android/app/Application.java": `package android.app;
import android.os.Bundle;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
public class Application {
    public interface ActivityLifecycleCallbacks {
        void onActivityCreated(Activity activity, Bundle savedInstanceState);
        void onActivityStarted(Activity activity);
        void onActivityResumed(Activity activity);
        void onActivityPaused(Activity activity);
        void onActivityStopped(Activity activity);
        void onActivitySaveInstanceState(Activity activity, Bundle outState);
        void onActivityDestroyed(Activity activity);
    }
    private final List<ActivityLifecycleCallbacks> callbacks = new CopyOnWriteArrayList<>();
    public int unregisterCount = 0;
    public void registerActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) {
        callbacks.add(cb);
    }
    public void unregisterActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) {
        if (callbacks.remove(cb)) {
            unregisterCount++;
        }
    }
    public void dispatchResumed(Activity a) {
        for (ActivityLifecycleCallbacks cb : callbacks) cb.onActivityResumed(a);
    }
    public void dispatchPaused(Activity a) {
        for (ActivityLifecycleCallbacks cb : callbacks) cb.onActivityPaused(a);
    }
    public void dispatchStopped(Activity a) {
        for (ActivityLifecycleCallbacks cb : callbacks) cb.onActivityStopped(a);
    }
    public void dispatchDestroyed(Activity a) {
        for (ActivityLifecycleCallbacks cb : callbacks) cb.onActivityDestroyed(a);
    }
}
`,
		"android/app/Activity.java": `package android.app;
import android.content.Context;
import java.io.File;
public class Activity extends Context {
    private final Application application;
    public boolean finishing;
    public boolean destroyed;
    public boolean windowFocus;
    public Activity(Application application, File filesDir, Object connectivity) {
        super(filesDir, connectivity);
        this.application = application;
    }
    public Application getApplication() { return application; }
    public boolean isFinishing() { return finishing; }
    public boolean isDestroyed() { return destroyed; }
    public boolean hasWindowFocus() { return windowFocus; }
}
`,
		"android/net/Network.java": `package android.net;
public class Network {}
`,
		"android/net/NetworkCapabilities.java": `package android.net;
import java.util.HashSet;
import java.util.Set;
public class NetworkCapabilities {
    public static final int NET_CAPABILITY_INTERNET = 12;
    public static final int NET_CAPABILITY_NOT_METERED = 11;
    private final Set<Integer> caps = new HashSet<>();
    public void setCapability(int cap, boolean present) {
        if (present) caps.add(cap); else caps.remove(cap);
    }
    public boolean hasCapability(int cap) { return caps.contains(cap); }
}
`,
		"android/net/ConnectivityManager.java": `package android.net;
public class ConnectivityManager {
    public Network activeNetwork;
    public NetworkCapabilities capabilities;
    public boolean metered;
    public ConnectivityManager(Network activeNetwork, NetworkCapabilities capabilities, boolean metered) {
        this.activeNetwork = activeNetwork;
        this.capabilities = capabilities;
        this.metered = metered;
    }
    public Network getActiveNetwork() { return activeNetwork; }
    public NetworkCapabilities getNetworkCapabilities(Network network) {
        return network == activeNetwork ? capabilities : null;
    }
    public boolean isActiveNetworkMetered() { return metered; }
}
`,
		"org/json/JSONException.java": `package org.json;
public class JSONException extends Exception {
    public JSONException(String message) { super(message); }
}
`,
		"org/json/JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public Object opt(int index) { return index >= 0 && index < items.size() ? items.get(index) : null; }
}
`,
		"org/json/JSONObject.java": `package org.json;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    private final Map<String, Object> map = new LinkedHashMap<>();
    public JSONObject put(String name, Object value) throws JSONException {
        if (name == null) throw new JSONException("null key");
        map.put(name, value);
        return this;
    }
    public JSONObject put(String name, boolean value) throws JSONException { return put(name, Boolean.valueOf(value)); }
    public JSONObject put(String name, int value) throws JSONException { return put(name, Integer.valueOf(value)); }
    public JSONObject put(String name, long value) throws JSONException { return put(name, Long.valueOf(value)); }
    public JSONObject put(String name, double value) throws JSONException { return put(name, Double.valueOf(value)); }
    public boolean has(String name) { return map.containsKey(name); }
    public Object remove(String name) { return map.remove(name); }
    public String optString(String name, String fallback) {
        Object v = map.get(name);
        return v == null ? fallback : String.valueOf(v);
    }
    public boolean optBoolean(String name, boolean fallback) {
        Object v = map.get(name);
        return v instanceof Boolean ? (Boolean) v : fallback;
    }
    public JSONObject optJSONObject(String name) {
        Object v = map.get(name);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public double getDouble(String name) throws JSONException {
        Object v = map.get(name);
        if (v instanceof Number) return ((Number) v).doubleValue();
        throw new JSONException("Value " + v + " at " + name + " cannot be converted to double");
    }
    public int getInt(String name) throws JSONException {
        Object v = map.get(name);
        if (v instanceof Number) return ((Number) v).intValue();
        throw new JSONException("Not an int: " + name);
    }
    public long getLong(String name) throws JSONException {
        Object v = map.get(name);
        if (v instanceof Number) return ((Number) v).longValue();
        throw new JSONException("Not a long: " + name);
    }
}
`,
		"dev/gofastr/nativeui/ExtensionHost.java": `package dev.gofastr.nativeui;
import android.app.Activity;
public interface ExtensionHost {
    Activity activity();
    void execute(Runnable work);
    void post(Runnable work);
}
`,
		"dev/gofastr/nativeui/Extensions.java": `package dev.gofastr.nativeui;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONObject;
public final class Extensions {
    public interface ServiceFactory {
        Map<String, String> capabilities(ExtensionHost host);
        Map<String, List<String>> supportedOperations(ExtensionHost host);
        void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;
        default void perform(ExtensionHost host, JSONObject request, boolean admittedAction,
                             Consumer<JSONObject> result) throws Exception {
            perform(host, request, result);
        }
        default void perform(ExtensionHost host, JSONObject request, boolean admittedAction, Object owner,
                             Consumer<JSONObject> result) throws Exception {
            perform(host, request, admittedAction, result);
        }
    }
}
`,
	}

	sources := make([]string, 0, len(stubFiles)+3)
	for rel, content := range stubFiles {
		full := filepath.Join(stubsDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, full)
	}
	sources = append(sources,
		"OfflineMapsPolicy.java",
		"GofastrOfflineMaps.java",
		filepath.Join("testdata", "GofastrOfflineMapsAdapterTest.java"),
	)

	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
	compileArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, sources...)
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrOfflineMaps.java and JVM adapter fixture: %v\n%s", err, output)
	}

	t.Run("adapter", func(t *testing.T) {
		output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.GofastrOfflineMapsAdapterTest",
			filepath.Join(dir, "work")).CombinedOutput()
		if err != nil {
			t.Fatalf("run GofastrOfflineMapsAdapterTest: %v\n%s", err, output)
		}
		t.Logf("%s", strings.TrimSpace(string(output)))
	})

	t.Run("clear symlinks", func(t *testing.T) {
		base := t.TempDir()
		packs := filepath.Join(base, "gofastr-offlinemaps")
		outside := filepath.Join(base, "outside")
		for _, dir := range []string{packs, outside} {
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		tile := filepath.Join(outside, "tile.png")
		if err := os.WriteFile(tile, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		links := []struct{ path, target string }{
			{filepath.Join(packs, "live.tmp"), outside},
			{filepath.Join(packs, "dangling.tmp"), filepath.Join(base, "missing")},
		}
		for _, link := range links {
			if err := os.Symlink(link.target, link.path); err != nil {
				t.Skipf("cannot create test symlink: %v", err)
			}
		}
		output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.GofastrOfflineMapsAdapterTest",
			"--clear-symlinks", base).CombinedOutput()
		if err != nil {
			t.Errorf("clear symlinks: %v\n%s", err, output)
		}
		for _, link := range links {
			if _, err := os.Lstat(link.path); !os.IsNotExist(err) {
				t.Errorf("clear left %s: Lstat error = %v", filepath.Base(link.path), err)
			}
		}
		if got, err := os.ReadFile(tile); err != nil || string(got) != "keep" {
			t.Errorf("clear modified the live link target: tile = %q, error = %v", got, err)
		}
	})
}

func TestAndroidOfflineMapsCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK platform android.jar unavailable")
	}

	dir := t.TempDir()
	rendererDir := filepath.Join(dir, "renderer")
	if err := os.MkdirAll(rendererDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rendererFiles, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		t.Fatal(err)
	}
	sources := make([]string, 0, len(rendererFiles)+2)
	for _, name := range rendererFiles {
		content, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(rendererDir, name)
		if err := os.WriteFile(dest, content, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dest)
	}
	sources = append(sources, "OfflineMapsPolicy.java", "GofastrOfflineMaps.java")

	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
	args := append([]string{
		"--release", "11",
		"-encoding", "UTF-8",
		"-classpath", androidJar,
		"-d", classes,
	}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac against %s failed: %v\n%s", filepath.Base(filepath.Dir(androidJar)), err, output)
	}
	t.Logf("compiled against %s", filepath.Base(filepath.Dir(androidJar)))
}

func findAndroidJar() string {
	var roots []string
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if value := os.Getenv(env); value != "" {
			roots = append(roots, value)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots,
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Android", "Sdk"),
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "Android", "Sdk"),
		)
	}
	for _, root := range roots {
		platformsDir := filepath.Join(root, "platforms")
		entries, err := os.ReadDir(platformsDir)
		if err != nil {
			continue
		}
		bestAPI := 0
		bestJar := ""
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			suffix, ok := strings.CutPrefix(entry.Name(), "android-")
			if !ok {
				continue
			}
			api, err := strconv.Atoi(suffix)
			if err != nil || api < 24 {
				continue
			}
			candidate := filepath.Join(platformsDir, entry.Name(), "android.jar")
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() && api > bestAPI {
				bestAPI = api
				bestJar = candidate
			}
		}
		if bestJar != "" {
			return bestJar
		}
	}
	return ""
}
