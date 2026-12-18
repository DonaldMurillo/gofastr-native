package transfers_test

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidTransferPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	workRoot := t.TempDir()
	compile := exec.Command(
		javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"TransferPolicy.java",
		filepath.Join("testdata", "TestFileMoves.java"),
		filepath.Join("testdata", "TransferPolicyTest.java"),
	)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile TransferPolicy and JVM test: %v\n%s", err, output)
	}
	checkAndroid24FileAPIs(t, classes)
	run := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.TransferPolicyTest", workRoot)
	output, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("run TransferPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidGofastrTransfersAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}

	work := t.TempDir()
	stubsDir := filepath.Join(work, "stubs")
	rendererDir := filepath.Join(work, "renderer")
	classes := filepath.Join(work, "classes")
	workRoot := t.TempDir()
	for _, dir := range []string{stubsDir, rendererDir, classes} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var sources []string
	for rel, src := range androidAdapterStubs {
		dst := filepath.Join(stubsDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dst)
	}

	// Copy unmodified adapter API 2 interfaces from render/android.
	for _, name := range []string{"ExtensionHost.java", "Extensions.java"} {
		content, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(rendererDir, name)
		if err := os.WriteFile(dst, content, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dst)
	}

	sources = append(sources,
		"TransferPolicy.java",
		"GofastrTransfers.java",
		filepath.Join("testdata", "TestFileMoves.java"),
		filepath.Join("testdata", "GofastrTransfersAdapterTest.java"),
	)

	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile unmodified GofastrTransfers + TransferPolicy against JVM stubs: %v\n%s", err, output)
	}
	checkAndroid24FileAPIs(t, classes)

	run := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.GofastrTransfersAdapterTest", workRoot)
	output, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("run GofastrTransfersAdapterTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func checkAndroid24FileAPIs(t *testing.T, classes string) {
	t.Helper()
	pkg := filepath.Join(classes, "dev", "gofastr", "nativeui")
	entries, err := os.ReadDir(pkg)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if name != "TransferPolicy.class" && !strings.HasPrefix(name, "TransferPolicy$") &&
			name != "GofastrTransfers.class" && !strings.HasPrefix(name, "GofastrTransfers$") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(pkg, name))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("java/nio/file/")) {
			t.Errorf("%s references API 26 file APIs. The transfer extension supports API 24.", name)
		}
	}
}

func TestAndroidTransfersCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK android.jar unavailable")
	}

	work := t.TempDir()
	rendererDir := filepath.Join(work, "renderer")
	if err := os.MkdirAll(rendererDir, 0o755); err != nil {
		t.Fatal(err)
	}

	rendererFiles, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, name := range rendererFiles {
		content, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(rendererDir, name)
		if err := os.WriteFile(dst, content, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dst)
	}
	sources = append(sources, "GofastrTransfers.java", "TransferPolicy.java")

	classes := filepath.Join(work, "classes")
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
		t.Fatalf("compile GofastrTransfers + TransferPolicy against Android SDK: %v\n%s", err, output)
	}
	t.Logf("compiled against %s", filepath.Base(filepath.Dir(androidJar)))
}

func findAndroidJar() string {
	var roots []string
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := os.Getenv(env); v != "" {
			roots = append(roots, v)
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		roots = append(roots, filepath.Join(local, "Android", "Sdk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots,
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
		var apis []int
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			n, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err == nil {
				apis = append(apis, n)
			}
		}
		sort.Ints(apis)
		for i := len(apis) - 1; i >= 0; i-- {
			jar := filepath.Join(platformsDir, "android-"+strconv.Itoa(apis[i]), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() {
				return jar
			}
		}
	}
	return ""
}

// Minimal Android SDK + org.json stubs so unmodified GofastrTransfers.java runs
// directly on any JDK in CI without requiring an Android SDK installation.
var androidAdapterStubs = map[string]string{
	"android/system/ErrnoException.java": `package android.system;
public class ErrnoException extends Exception {
    public final int errno;
    public ErrnoException(String functionName, int errno) {
        super(functionName + ": " + errno);
        this.errno = errno;
    }
}`,

	"android/system/StructStat.java": `package android.system;
public class StructStat {
    public final int st_mode;
    public StructStat(int mode) { st_mode = mode; }
}`,

	"android/system/OsConstants.java": `package android.system;
public class OsConstants {
    public static final int ENOENT = 2;
    public static boolean S_ISLNK(int mode) { return mode == 0120000; }
}`,

	"android/system/Os.java": `package android.system;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.nio.file.Path;
import java.nio.file.Paths;
import dev.gofastr.nativeui.TestFileMoves;
public class Os {
    public static StructStat lstat(String path) throws ErrnoException {
        Path file = Paths.get(path);
        if (!Files.exists(file, LinkOption.NOFOLLOW_LINKS)) throw new ErrnoException("lstat", OsConstants.ENOENT);
        return new StructStat(Files.isSymbolicLink(file) ? 0120000 : 0);
    }

    public static void rename(String oldPath, String newPath) throws ErrnoException {
        try {
            TestFileMoves.replace(Paths.get(oldPath), Paths.get(newPath));
        } catch (IOException e) {
            throw new ErrnoException("rename", 5);
        }
    }
}`,

	"android/os/Bundle.java": `package android.os;
public class Bundle {}`,

	"android/content/Context.java": `package android.content;
import java.io.File;
public abstract class Context {
    public static final String CONNECTIVITY_SERVICE = "connectivity";
    public abstract File getFilesDir();
    public abstract Object getSystemService(String name);
    public abstract Context getApplicationContext();
}`,

	"android/content/Intent.java": `package android.content;
public class Intent {}`,

	"android/net/Uri.java": `package android.net;
public class Uri {}`,

	"android/net/Network.java": `package android.net;
public class Network {}`,

	"android/net/NetworkCapabilities.java": `package android.net;
public class NetworkCapabilities {
    public static final int NET_CAPABILITY_INTERNET = 12;
    public static final int NET_CAPABILITY_NOT_METERED = 11;
    private final boolean internet;
    private final boolean notMetered;
    public NetworkCapabilities(boolean internet, boolean notMetered) {
        this.internet = internet;
        this.notMetered = notMetered;
    }
    public boolean hasCapability(int capability) {
        if (capability == NET_CAPABILITY_INTERNET) return internet;
        if (capability == NET_CAPABILITY_NOT_METERED) return notMetered;
        return false;
    }
}`,

	"android/net/ConnectivityManager.java": `package android.net;
public class ConnectivityManager {
    private final Network active;
    private final NetworkCapabilities caps;
    public ConnectivityManager(Network active, NetworkCapabilities caps) {
        this.active = active;
        this.caps = caps;
    }
    public Network getActiveNetwork() { return active; }
    public NetworkCapabilities getNetworkCapabilities(Network network) {
        return network == active ? caps : null;
    }
}`,

	"android/view/View.java": `package android.view;
public class View {}`,

	"android/widget/TextView.java": `package android.widget;
import android.view.View;
public class TextView extends View {}`,

	"android/app/Application.java": `package android.app;
import android.os.Bundle;
import java.util.ArrayList;
import java.util.List;
public class Application {
    public interface ActivityLifecycleCallbacks {
        void onActivityCreated(Activity a, Bundle savedInstanceState);
        void onActivityStarted(Activity a);
        void onActivityResumed(Activity a);
        void onActivityPaused(Activity a);
        void onActivityStopped(Activity a);
        void onActivitySaveInstanceState(Activity a, Bundle outState);
        void onActivityDestroyed(Activity a);
    }
    private final List<ActivityLifecycleCallbacks> callbacks = new ArrayList<>();
    public synchronized void registerActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) {
        if (cb != null && !callbacks.contains(cb)) callbacks.add(cb);
    }
    public synchronized void unregisterActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) {
        callbacks.remove(cb);
    }
    public synchronized int registeredCallbackCount() {
        return callbacks.size();
    }
    public void dispatchActivityDestroyed(Activity a) {
        List<ActivityLifecycleCallbacks> copy;
        synchronized (this) { copy = new ArrayList<>(callbacks); }
        for (ActivityLifecycleCallbacks cb : copy) {
            cb.onActivityDestroyed(a);
        }
    }
}`,

	"android/app/Activity.java": `package android.app;
import android.content.Context;
import android.net.ConnectivityManager;
import java.io.File;
public class Activity extends Context {
    private final Application app;
    private final File filesDir;
    private final ConnectivityManager cm;
    private boolean finishing;
    public Activity(Application app, File filesDir, ConnectivityManager cm) {
        this.app = app;
        this.filesDir = filesDir;
        this.cm = cm;
    }
    public Application getApplication() { return app; }
    public boolean isFinishing() { return finishing; }
    public void setFinishing(boolean finishing) { this.finishing = finishing; }
    @Override public File getFilesDir() { return filesDir; }
    @Override public Object getSystemService(String name) {
        if (CONNECTIVITY_SERVICE.equals(name)) return cm;
        return null;
    }
    @Override public Context getApplicationContext() { return this; }
}`,

	"org/json/JSONException.java": `package org.json;
public class JSONException extends Exception {
    public JSONException(String message) { super(message); }
}`,

	"org/json/JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public Object opt(int index) { return (index >= 0 && index < items.size()) ? items.get(index) : null; }
    public JSONObject optJSONObject(int index) {
        Object v = opt(index);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    @Override public String toString() { return items.toString(); }
}`,

	"org/json/JSONObject.java": `package org.json;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject put(String name, Object value) throws JSONException {
        if (name == null) throw new JSONException("null key");
        fields.put(name, value);
        return this;
    }
    public JSONObject put(String name, long value) throws JSONException {
        return put(name, Long.valueOf(value));
    }
    public JSONObject put(String name, int value) throws JSONException {
        return put(name, Integer.valueOf(value));
    }
    public JSONObject put(String name, boolean value) throws JSONException {
        return put(name, Boolean.valueOf(value));
    }
    public boolean has(String name) { return fields.containsKey(name); }
    public Object opt(String name) { return fields.get(name); }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    public String optString(String name, String fallback) {
        Object v = fields.get(name);
        if (v == null) return fallback;
        return v instanceof String ? (String) v : String.valueOf(v);
    }
    public long optLong(String name, long fallback) {
        Object v = fields.get(name);
        if (v instanceof Number) return ((Number) v).longValue();
        return fallback;
    }
    public boolean optBoolean(String name, boolean fallback) {
        Object v = fields.get(name);
        if (v instanceof Boolean) return ((Boolean) v).booleanValue();
        return fallback;
    }
    public JSONObject optJSONObject(String name) {
        Object v = fields.get(name);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONArray optJSONArray(String name) {
        Object v = fields.get(name);
        return v instanceof JSONArray ? (JSONArray) v : null;
    }
    @Override public String toString() { return fields.toString(); }
}`,
}
