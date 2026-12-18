package geocoding_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/extension/geocoding"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidGeocodingPolicy(t *testing.T) {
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
		"GeocodingPolicy.java", filepath.Join("testdata", "GeocodingPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile geocoding policy and tests: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.GeocodingPolicyTest").CombinedOutput()
	if err != nil {
		t.Fatalf("run geocoding policy tests: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

// TestAndroidGeocodingSanitizesGoWhitespace checks that the Java field
// sanitizer drops every rune that Go's strings.TrimSpace removes. A field the
// adapter sends that is made only of such runes fails Place.Validate, and with
// it the whole completed result.
func TestAndroidGeocodingSanitizesGoWhitespace(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	args := []string{"-cp", "", "dev.gofastr.nativeui.GeocodingPolicyTest", "whitespace"}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if unicode.IsSpace(r) {
			args = append(args, strconv.FormatInt(int64(r), 16))
		}
	}
	if !slices.Contains(args, "a0") || !slices.Contains(args, "202f") {
		t.Fatalf("expected no-break spaces in Go's space set, got %v", args[4:])
	}
	classes := t.TempDir()
	args[1] = classes
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"GeocodingPolicy.java", filepath.Join("testdata", "GeocodingPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile geocoding policy and tests: %v\n%s", err, output)
	}
	output, err := exec.Command(java, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("run whitespace checks: %v\n%s", err, output)
	}
	for _, field := range []string{"\u00a0", "\u2007\u202f"} {
		place := geocoding.Place{Latitude: 1, Longitude: 2, Label: "Place", City: field}
		if place.Validate() == nil {
			t.Fatalf("Go accepted a city made only of %q; the Java sanitizer must drop it", field)
		}
	}
}

func TestAndroidGofastrGeocodingAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	work := t.TempDir()
	stubs := filepath.Join(work, "stubs")
	classes := filepath.Join(work, "classes")
	writeStub := func(rel, content string) string {
		t.Helper()
		full := filepath.Join(stubs, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return full
	}
	stubFiles := []string{
		writeStub("android/os/Build.java", `package android.os;
public final class Build {
    public static final class VERSION { public static int SDK_INT = 33; }
}
`),
		writeStub("android/os/Bundle.java", `package android.os;
public class Bundle {}
`),
		writeStub("android/content/Context.java", `package android.content;
public class Context {
    public Context getApplicationContext() { return this; }
}
`),
		writeStub("android/app/Application.java", `package android.app;
import android.content.Context;
import android.os.Bundle;
import java.util.*;
public class Application extends Context {
    public interface ActivityLifecycleCallbacks {
        void onActivityCreated(Activity a, Bundle b);
        void onActivityStarted(Activity a);
        void onActivityResumed(Activity a);
        void onActivityPaused(Activity a);
        void onActivityStopped(Activity a);
        void onActivitySaveInstanceState(Activity a, Bundle b);
        void onActivityDestroyed(Activity a);
    }
    public final List<ActivityLifecycleCallbacks> callbacks = new ArrayList<>();
    public void registerActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) { callbacks.add(cb); }
    public void unregisterActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) { callbacks.remove(cb); }
    public void dispatchPaused(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityPaused(a); }
    public void dispatchStopped(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityStopped(a); }
    public void dispatchDestroyed(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityDestroyed(a); }
}
`),
		writeStub("android/app/Activity.java", `package android.app;
import android.content.Context;
public class Activity extends Context {
    private final Application app;
    public boolean finishing;
    public boolean destroyed;
    public Activity(Application app) { this.app = app; }
    public Application getApplication() { return app; }
    public boolean isFinishing() { return finishing; }
    public boolean isDestroyed() { return destroyed; }
}
`),
		writeStub("android/location/Address.java", `package android.location;
import java.util.*;
public class Address {
    private boolean hasLat, hasLng;
    private double lat, lng;
    private final Map<Integer, String> lines = new LinkedHashMap<>();
    private String featureName, subThoroughfare, thoroughfare, locality, adminArea, postalCode, countryName, countryCode;
    public Address(Locale locale) {}
    public boolean hasLatitude() { return hasLat; }
    public boolean hasLongitude() { return hasLng; }
    public double getLatitude() { return lat; }
    public double getLongitude() { return lng; }
    public void setLatitude(double v) { hasLat = true; lat = v; }
    public void setLongitude(double v) { hasLng = true; lng = v; }
    public void setAddressLine(int index, String line) { lines.put(index, line); }
    public int getMaxAddressLineIndex() { return lines.isEmpty() ? -1 : Collections.max(lines.keySet()); }
    public String getAddressLine(int index) { return lines.get(index); }
    public String getFeatureName() { return featureName; }
    public String getSubThoroughfare() { return subThoroughfare; }
    public String getThoroughfare() { return thoroughfare; }
    public String getLocality() { return locality; }
    public String getAdminArea() { return adminArea; }
    public String getPostalCode() { return postalCode; }
    public String getCountryName() { return countryName; }
    public String getCountryCode() { return countryCode; }
}
`),
		writeStub("android/location/Geocoder.java", `package android.location;
import android.content.Context;
import java.io.IOException;
import java.util.*;
public class Geocoder {
    public interface GeocodeListener {
        void onGeocode(List<Address> addresses);
        default void onError(String errorMessage) {}
    }
    public static boolean present = true;
    public static int calls = 0;
    public static GeocodeListener lastListener;
    public static void reset() { calls = 0; lastListener = null; }
    public static boolean isPresent() { return present; }
    public Geocoder(Context ctx, Locale locale) {}
    public void getFromLocationName(String name, int maxResults, GeocodeListener listener) { calls++; lastListener = listener; }
    public void getFromLocationName(String name, int maxResults, double s, double w, double n, double e, GeocodeListener listener) { calls++; lastListener = listener; }
    public void getFromLocation(double lat, double lng, int maxResults, GeocodeListener listener) { calls++; lastListener = listener; }
    public List<Address> getFromLocationName(String name, int maxResults) throws IOException { calls++; return Collections.emptyList(); }
    public List<Address> getFromLocationName(String name, int maxResults, double s, double w, double n, double e) throws IOException { calls++; return Collections.emptyList(); }
    public List<Address> getFromLocation(double lat, double lng, int maxResults) throws IOException { calls++; return Collections.emptyList(); }
}
`),
		writeStub("org/json/JSONException.java", `package org.json;
public class JSONException extends Exception {
    public JSONException(String msg) { super(msg); }
}
`),
		writeStub("org/json/JSONObject.java", `package org.json;
import java.util.*;
public class JSONObject {
    public static final Object NULL = new Object();
    private final Map<String, Object> map = new LinkedHashMap<>();
    public JSONObject put(String key, Object value) throws JSONException { map.put(key, value); return this; }
    public boolean has(String key) { return map.containsKey(key); }
    public boolean isNull(String key) { return !map.containsKey(key) || map.get(key) == null || map.get(key) == NULL; }
    public Object opt(String key) { return map.get(key); }
    public Object get(String key) throws JSONException { if (!map.containsKey(key)) throw new JSONException("missing " + key); return map.get(key); }
    public String optString(String key) { Object v = map.get(key); return v instanceof String ? (String) v : ""; }
    public JSONObject getJSONObject(String key) throws JSONException { Object v = get(key); if (!(v instanceof JSONObject)) throw new JSONException("not object"); return (JSONObject) v; }
    public JSONArray getJSONArray(String key) throws JSONException { Object v = get(key); if (!(v instanceof JSONArray)) throw new JSONException("not array"); return (JSONArray) v; }
    public Iterator<String> keys() { return map.keySet().iterator(); }
}
`),
		writeStub("org/json/JSONArray.java", `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public JSONObject getJSONObject(int i) throws JSONException { Object v = items.get(i); if (!(v instanceof JSONObject)) throw new JSONException("not object"); return (JSONObject) v; }
}
`),
		writeStub("dev/gofastr/nativeui/ExtensionHost.java", `package dev.gofastr.nativeui;
import android.app.Activity;
public interface ExtensionHost {
    Activity activity();
    void post(Runnable work);
    void postDelayed(Runnable work, long delayMillis);
    void removeCallbacks(Runnable work);
    void execute(Runnable work);
}
`),
		writeStub("dev/gofastr/nativeui/Extensions.java", `package dev.gofastr.nativeui;
import java.util.*;
import java.util.function.Consumer;
import org.json.JSONObject;
public final class Extensions {
    public interface Factory {
        Map<String, String> capabilities(ExtensionHost host);
    }
    public interface ServiceFactory extends Factory {
        default Map<String, List<String>> supportedOperations(ExtensionHost host) { return Collections.emptyMap(); }
        void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;
    }
}
`),
	}
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	compileArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, stubFiles...)
	compileArgs = append(compileArgs, "GeocodingPolicy.java", "GofastrGeocoding.java", filepath.Join("testdata", "GofastrGeocodingAdapterTest.java"))
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrGeocoding adapter JVM fixture: %v\n%s", err, output)
	}
	for _, scenario := range []string{"api33", "legacyForwardPause", "legacyReverseDestroy", "legacyBoundedForwardTimeout"} {
		t.Run(scenario, func(t *testing.T) {
			output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.GofastrGeocodingAdapterTest", scenario).CombinedOutput()
			if err != nil {
				t.Fatalf("run GofastrGeocodingAdapterTest: %v\n%s", err, output)
			}
			t.Logf("%s", strings.TrimSpace(string(output)))
		})
	}
}

func TestAndroidGeocodingCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	androidJar, api := findAndroidJar(33)
	if androidJar == "" {
		t.Skip("Android SDK platform API 33+ unavailable")
	}
	dir := t.TempDir()
	rendererDir := filepath.Join(dir, "renderer")
	if err := os.MkdirAll(rendererDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rendererNames, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, name := range rendererNames {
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
	sources = append(sources, "GeocodingPolicy.java", "GofastrGeocoding.java")
	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac against android-%d failed: %v\n%s", api, err, output)
	}
	t.Logf("compiled GofastrGeocoding.java and GeocodingPolicy.java against android-%d", api)
}

func findAndroidJar(minAPI int) (string, int) {
	var roots []string
	for _, env := range []string{"ANDROID_SDK_ROOT", "ANDROID_HOME"} {
		if value := strings.TrimSpace(os.Getenv(env)); value != "" {
			roots = append(roots, value)
		}
	}
	bestJar, bestAPI := "", 0
	for _, root := range roots {
		platformsDir := filepath.Join(root, "platforms")
		entries, err := os.ReadDir(platformsDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err != nil || api < minAPI || api <= bestAPI {
				continue
			}
			jar := filepath.Join(platformsDir, entry.Name(), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() {
				bestJar, bestAPI = jar, api
			}
		}
	}
	return bestJar, bestAPI
}
