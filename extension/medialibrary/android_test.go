package medialibrary_test

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidMediaLibraryPolicyJVM(t *testing.T) {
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
		"MediaLibraryPolicy.java", filepath.Join("testdata", "MediaLibraryPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile media library policy and tests: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.MediaLibraryPolicyTest").CombinedOutput()
	if err != nil {
		t.Fatalf("run MediaLibraryPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidGofastrMediaLibraryAdapterJVM(t *testing.T) {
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
		writeStub("android/Manifest.java", `package android;
public final class Manifest {
    public static final class permission {
        public static final String READ_EXTERNAL_STORAGE = "android.permission.READ_EXTERNAL_STORAGE";
    }
}
`),
		writeStub("android/os/Build.java", `package android.os;
public final class Build {
    public static final class VERSION { public static int SDK_INT = 34; }
}
`),
		writeStub("android/os/Bundle.java", `package android.os;
import java.util.HashMap;
public class Bundle extends HashMap<String, Object> {
    public void putInt(String key, int value) { put(key, value); }
}
`),
		writeStub("android/os/CancellationSignal.java", `package android.os;
public final class CancellationSignal {
    public interface OnCancelListener { void onCancel(); }
    private volatile boolean canceled;
    private OnCancelListener listener;
    public void cancel() {
        OnCancelListener notify;
        synchronized (this) {
            if (canceled) return;
            canceled = true;
            notify = listener;
        }
        if (notify != null) notify.onCancel();
    }
    public boolean isCanceled() { return canceled; }
    public void setOnCancelListener(OnCancelListener listener) {
        boolean notify;
        synchronized (this) {
            this.listener = listener;
            notify = canceled;
        }
        if (notify && listener != null) listener.onCancel();
    }
}
`),
		writeStub("android/os/OperationCanceledException.java", `package android.os;
public class OperationCanceledException extends RuntimeException {}
`),
		writeStub("android/util/Base64.java", `package android.util;
public final class Base64 {
    public static final int NO_WRAP = 2;
    public static int encodes;
    public static String encodeToString(byte[] data, int flags) {
        if (flags != NO_WRAP) throw new AssertionError("thumbnail requires unwrapped, padded Base64");
        encodes++;
        return java.util.Base64.getEncoder().encodeToString(data);
    }
}
`),
		writeStub("android/util/Size.java", `package android.util;
public final class Size {
    private final int width, height;
    public Size(int width, int height) { this.width = width; this.height = height; }
    public int getWidth() { return width; }
    public int getHeight() { return height; }
}
`),
		writeStub("android/net/Uri.java", `package android.net;
public final class Uri {
    private final String raw;
    public Uri(String raw) { this.raw = raw; }
    public static Uri parse(String s) { return new Uri(s); }
    public String getScheme() { return java.net.URI.create(raw).getScheme(); }
    public String getAuthority() { return java.net.URI.create(raw).getAuthority(); }
    @Override public String toString() { return raw; }
}
`),
		writeStub("android/content/ContentUris.java", `package android.content;
import android.net.Uri;
public final class ContentUris {
    public static Uri withAppendedId(Uri base, long id) { return Uri.parse(base.toString() + "/" + id); }
}
`),
		writeStub("android/content/pm/PackageInfo.java", `package android.content.pm;
public class PackageInfo {
    public String[] requestedPermissions;
}
`),
		writeStub("android/content/pm/PackageManager.java", `package android.content.pm;
import java.util.*;
public class PackageManager {
    public static final int PERMISSION_GRANTED = 0;
    public static final int PERMISSION_DENIED = -1;
    public static final int GET_PERMISSIONS = 4096;
    private final Set<String> declared;
    public PackageManager(Set<String> declared) { this.declared = declared; }
    public PackageInfo getPackageInfo(String pkg, int flags) {
        PackageInfo info = new PackageInfo();
        info.requestedPermissions = declared.toArray(new String[0]);
        return info;
    }
}
`),
		writeStub("android/content/Intent.java", `package android.content;
import android.content.pm.PackageManager;
public class Intent {
    public static final String ACTION_OPEN_DOCUMENT = "android.intent.action.OPEN_DOCUMENT";
    public static final String CATEGORY_OPENABLE = "android.intent.category.OPENABLE";
    public static final String EXTRA_MIME_TYPES = "android.intent.extra.MIME_TYPES";
    private final String action;
    public Intent(String action) { this.action = action; }
    public Intent addCategory(String c) { return this; }
    public Intent setType(String t) { return this; }
    public Intent putExtra(String k, String[] v) { return this; }
    public Object resolveActivity(PackageManager pm) { return new Object(); }
}
`),
		writeStub("android/database/Cursor.java", `package android.database;
import java.io.Closeable;
import java.util.*;
public class Cursor implements Closeable {
    private final List<String> columns;
    private final List<Object[]> rows;
    private int index = -1;
    public Cursor(List<String> columns, List<Object[]> rows) {
        this.columns = columns;
        this.rows = rows;
    }
    public boolean moveToFirst() { index = 0; return !rows.isEmpty(); }
    public boolean moveToNext() { index++; return index < rows.size(); }
    public int getColumnIndex(String name) { return columns.indexOf(name); }
    public boolean isNull(int i) { return i < 0 || rows.get(index)[i] == null; }
    public String getString(int i) { Object v = rows.get(index)[i]; return v == null ? null : v.toString(); }
    public long getLong(int i) { Object v = rows.get(index)[i]; return v instanceof Number ? ((Number) v).longValue() : 0L; }
    public int getInt(int i) { Object v = rows.get(index)[i]; return v instanceof Number ? ((Number) v).intValue() : 0; }
    @Override public void close() {}
}
`),
		writeStub("android/graphics/Bitmap.java", `package android.graphics;
import java.io.OutputStream;
public class Bitmap {
    public enum Config { ARGB_8888 }
    public enum CompressFormat { JPEG }
    private final int width, height;
    private final byte[] encoded;
    private boolean recycled;
    public Bitmap(int width, int height, byte[] encoded) {
        this.width = width;
        this.height = height;
        this.encoded = encoded;
    }
    public int getWidth() { return width; }
    public int getHeight() { return height; }
    public boolean isRecycled() { return recycled; }
    public void recycle() { recycled = true; }
    public boolean compress(CompressFormat fmt, int quality, OutputStream out) {
        try { out.write(encoded); return true; } catch (Exception e) { return false; }
    }
    public static Bitmap createScaledBitmap(Bitmap src, int dstW, int dstH, boolean filter) {
        return new Bitmap(dstW, dstH, src.encoded);
    }
}
`),
		writeStub("android/graphics/BitmapFactory.java", `package android.graphics;
public final class BitmapFactory {
    public static class Options {
        public boolean inJustDecodeBounds;
        public int outWidth;
        public int outHeight;
        public int inSampleSize;
        public Bitmap.Config inPreferredConfig;
    }
    public static Bitmap decodeFile(String path, Options opts) {
        if (opts != null && opts.inJustDecodeBounds) { opts.outWidth = 64; opts.outHeight = 48; return null; }
        return new Bitmap(64, 48, new byte[]{(byte)0xff,(byte)0xd8,(byte)0xff,(byte)0xd9});
    }
    public static Bitmap decodeByteArray(byte[] data, int off, int len, Options opts) {
        if (opts != null && opts.inJustDecodeBounds) { opts.outWidth = 64; opts.outHeight = 48; return null; }
        return new Bitmap(64, 48, data);
    }
}
`),
		writeStub("android/media/MediaMetadataRetriever.java", `package android.media;
import android.content.Context;
import android.graphics.Bitmap;
import android.net.Uri;
public class MediaMetadataRetriever {
    public void setDataSource(String path) {}
    public void setDataSource(Context ctx, Uri uri) {}
    public Bitmap getFrameAtTime(long timeUs) {
        return new Bitmap(64, 48, new byte[]{(byte)0xff,(byte)0xd8,(byte)0xff,(byte)0xd9});
    }
    public void release() {}
}
`),
		writeStub("android/provider/OpenableColumns.java", `package android.provider;
public interface OpenableColumns {
    String DISPLAY_NAME = "_display_name";
}
`),
		writeStub("android/provider/MediaStore.java", `package android.provider;
import android.net.Uri;
public final class MediaStore {
    public interface MediaColumns {
        String _ID = "_id";
        String DISPLAY_NAME = "_display_name";
        String MIME_TYPE = "mime_type";
        String SIZE = "_size";
        String WIDTH = "width";
        String HEIGHT = "height";
        String DATE_ADDED = "date_added";
        String DATE_MODIFIED = "date_modified";
        String OWNER_PACKAGE_NAME = "owner_package_name";
    }
    public static final class Images {
        public interface ImageColumns extends MediaColumns {
            String BUCKET_ID = "bucket_id";
            String BUCKET_DISPLAY_NAME = "bucket_display_name";
        }
        public static final class Media {
            public static final Uri EXTERNAL_CONTENT_URI = Uri.parse("content://media/external/images/media");
        }
    }
    public static final class Video {
        public interface VideoColumns extends MediaColumns {
            String BUCKET_ID = "bucket_id";
            String BUCKET_DISPLAY_NAME = "bucket_display_name";
            String DURATION = "duration";
        }
        public static final class Media {
            public static final Uri EXTERNAL_CONTENT_URI = Uri.parse("content://media/external/video/media");
        }
    }
}
`),
		writeStub("android/content/ContentResolver.java", `package android.content;
import android.database.Cursor;
import android.graphics.Bitmap;
import android.net.Uri;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.provider.MediaStore;
import android.provider.OpenableColumns;
import android.util.Size;
import java.io.*;
import java.util.*;
public class ContentResolver {
    public static final String QUERY_ARG_LIMIT = "limit";
    private static final List<String> STORE_COLS = Arrays.asList(
            MediaStore.MediaColumns._ID,
            MediaStore.Images.ImageColumns.BUCKET_ID,
            MediaStore.Images.ImageColumns.BUCKET_DISPLAY_NAME,
            MediaStore.MediaColumns.DISPLAY_NAME,
            MediaStore.MediaColumns.MIME_TYPE,
            MediaStore.MediaColumns.SIZE,
            MediaStore.MediaColumns.WIDTH,
            MediaStore.MediaColumns.HEIGHT,
            MediaStore.Video.VideoColumns.DURATION,
            MediaStore.MediaColumns.DATE_ADDED,
            MediaStore.MediaColumns.DATE_MODIFIED,
            MediaStore.MediaColumns.OWNER_PACKAGE_NAME);

    public final List<Object[]> imageRows = new ArrayList<>();
    public final List<Object[]> videoRows = new ArrayList<>();
    public final Map<Long, String> rowOwners = new HashMap<>();
    public byte[] thumbnailBytes = new byte[]{(byte)0xff,(byte)0xd8,(byte)0xff,(byte)0xd9};
    public byte[] streamBytes = new byte[0];
    public String uriMimeType = "image/jpeg";
    public String uriDisplayName = "photo.jpg";
    public RuntimeException queryFailure;

    public static Object[] row(long id, String bucketId, String bucketName, String displayName, String mime,
            long size, int width, int height, long duration, long dateAdded, long dateModified) {
        return new Object[]{id, bucketId, bucketName, displayName, mime, size, width, height, duration, dateAdded, dateModified};
    }

    public Cursor query(Uri uri, String[] projection, String selection, String[] selectionArgs, String sortOrder) {
        return new Cursor(Collections.singletonList(OpenableColumns.DISPLAY_NAME),
                Collections.singletonList(new Object[]{uriDisplayName}));
    }

    public Cursor query(Uri uri, String[] projection, Bundle query, CancellationSignal signal) {
        return query(uri, projection, null, null, null, signal);
    }

    public Cursor query(Uri uri, String[] projection, String selection, String[] selectionArgs, String sortOrder, CancellationSignal signal) {
        if (projection.length == 1 && OpenableColumns.DISPLAY_NAME.equals(projection[0])) {
            return query(uri, projection, selection, selectionArgs, sortOrder);
        }
        if (queryFailure != null) {
            throw queryFailure;
        }
        List<Object[]> src = uri.toString().contains("/video/") ? videoRows : imageRows;
        List<Object[]> filtered = new ArrayList<>();
        boolean item = uri.toString().matches(".*/[0-9]+");
        List<String> args = selectionArgs == null ? Collections.emptyList() : Arrays.asList(selectionArgs);
        for (Object[] r : src) {
            if (item && !uri.toString().endsWith("/" + r[0])) {
                continue;
            }
            if (selection != null && !args.isEmpty()) {
                if (selection.startsWith("_id IN (") && !args.contains(r[0].toString())) {
                    continue;
                }
                if (selection.equals("bucket_id = ?") && !args.get(0).equals(r[1])) {
                    continue;
                }
            }
            Object[] row = Arrays.copyOf(r, STORE_COLS.size());
            row[STORE_COLS.size() - 1] = rowOwners.get(r[0]);
            filtered.add(row);
        }
        return new Cursor(STORE_COLS, filtered);
    }

    public String getType(Uri uri) { return uriMimeType; }
    public InputStream openInputStream(Uri uri) throws IOException { return new ByteArrayInputStream(streamBytes); }
    public Bitmap loadThumbnail(Uri uri, Size size, CancellationSignal signal) throws IOException {
        return new Bitmap(Math.min(64, size.getWidth()), Math.min(48, size.getHeight()), thumbnailBytes);
    }
}
`),
		writeStub("android/content/Context.java", `package android.content;
import java.io.File;
public class Context {
    protected File cacheDir;
    public Context getApplicationContext() { return this; }
    public File getCacheDir() { return cacheDir; }
    public String getPackageName() { return "dev.gofastr.test"; }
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
    public void dispatchResumed(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityResumed(a); }
    public void dispatchPaused(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityPaused(a); }
    public void dispatchStopped(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityStopped(a); }
    public void dispatchDestroyed(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityDestroyed(a); }
}
`),
		writeStub("android/app/Activity.java", `package android.app;
import android.content.ContentResolver;
import android.content.Context;
import android.content.pm.PackageManager;
import java.io.File;
import java.util.*;
public class Activity extends Context {
    private final Application app;
    private final ContentResolver resolver;
    public final Set<String> declaredPermissions = new HashSet<>();
    public final Set<String> grantedPermissions = new HashSet<>();
    public final Set<String> rationalePermissions = new HashSet<>();
    public boolean finishing;
    public boolean destroyed;
    public boolean windowFocus;
    public Activity(Application app, File cacheDir, ContentResolver resolver) {
        this.app = app;
        this.cacheDir = cacheDir;
        this.resolver = resolver;
    }
    public Application getApplication() { return app; }
    @Override public Context getApplicationContext() { return this; }
    public ContentResolver getContentResolver() { return resolver; }
    public PackageManager getPackageManager() { return new PackageManager(declaredPermissions); }
    public int checkSelfPermission(String perm) {
        return grantedPermissions.contains(perm) ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED;
    }
    public boolean shouldShowRequestPermissionRationale(String perm) { return rationalePermissions.contains(perm); }
    public boolean isFinishing() { return finishing; }
    public boolean isDestroyed() { return destroyed; }
    public boolean hasWindowFocus() { return windowFocus; }
}
`),
		writeStub("org/json/JSONException.java", `package org.json;
public class JSONException extends Exception {
    public JSONException(String msg) { super(msg); }
}
`),
		writeStub("org/json/JSONArray.java", `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray put(Object v) { items.add(v); return this; }
    public int length() { return items.size(); }
    public JSONObject getJSONObject(int i) throws JSONException {
        Object v = items.get(i);
        if (!(v instanceof JSONObject)) throw new JSONException("not object");
        return (JSONObject) v;
    }
}
`),
		writeStub("org/json/JSONObject.java", `package org.json;
import java.util.*;
public class JSONObject {
    private final Map<String, Object> map = new LinkedHashMap<>();
    public JSONObject put(String key, Object value) throws JSONException { map.put(key, value); return this; }
    public JSONObject put(String key, int value) throws JSONException { map.put(key, value); return this; }
    public JSONObject put(String key, long value) throws JSONException { map.put(key, value); return this; }
    public JSONObject put(String key, boolean value) throws JSONException { map.put(key, value); return this; }
    public boolean has(String key) { return map.containsKey(key); }
    public Object get(String key) throws JSONException {
        if (!map.containsKey(key)) throw new JSONException("missing " + key);
        return map.get(key);
    }
    public String getString(String key) throws JSONException {
        Object v = get(key);
        if (!(v instanceof String)) throw new JSONException("not string");
        return (String) v;
    }
    public String optString(String key, String fallback) {
        Object v = map.get(key);
        return v instanceof String ? (String) v : fallback;
    }
    public int getInt(String key) throws JSONException {
        Object v = get(key);
        if (!(v instanceof Number)) throw new JSONException("not int");
        return ((Number) v).intValue();
    }
    public JSONObject getJSONObject(String key) throws JSONException {
        Object v = get(key);
        if (!(v instanceof JSONObject)) throw new JSONException("not object");
        return (JSONObject) v;
    }
    public JSONArray getJSONArray(String key) throws JSONException {
        Object v = get(key);
        if (!(v instanceof JSONArray)) throw new JSONException("not array");
        return (JSONArray) v;
    }
    public Iterator<String> keys() { return map.keySet().iterator(); }
}
`),
		writeStub("dev/gofastr/nativeui/ExtensionHost.java", `package dev.gofastr.nativeui;
import android.app.Activity;
import android.content.Intent;
import android.net.Uri;
import java.util.Map;
import java.util.function.Consumer;
public interface ExtensionHost {
    Activity activity();
    void execute(Runnable work);
    void post(Runnable work);
    void choose(Intent intent, Consumer<Uri> picked);
    void requestExtensionPermissions(String[] names, Consumer<Map<String, Boolean>> done);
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
`),
	}
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	compileArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, stubFiles...)
	compileArgs = append(compileArgs, "MediaLibraryPolicy.java", "GofastrMediaLibrary.java", filepath.Join("testdata", "GofastrMediaLibraryAdapterTest.java"))
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrMediaLibrary adapter JVM fixture: %v\n%s", err, output)
	}
	t.Run("MinimumAPILinkage", func(t *testing.T) {
		for _, class := range []string{"MediaLibraryPolicy", "GofastrMediaLibrary"} {
			compiled, err := os.ReadFile(filepath.Join(classes, "dev", "gofastr", "nativeui", class+".class"))
			if err != nil {
				t.Fatal(err)
			}
			// A desktop JDK provides this class even when the minSdk does not.
			if bytes.Contains(compiled, []byte("java/util/Base64")) {
				t.Errorf("%s references java.util.Base64, which requires API 26", class)
			}
		}
	})
	for _, name := range []string{
		"ExistingBehavior", "MinimumAPIThumbnail", "PermissionGroups", "NarrowingDuringReads",
		"SelectedPermissionGroups", "QueuedSelectedAlbums", "QueuedSelectedItems", "QueuedSelectedThumbnail",
		"FinalSelectedAlbums", "FinalSelectedItems", "FinalSelectedThumbnail", "FinalSelectedVerificationTimeout",
		"InFlightVerificationTimeouts",
		"FinishingQueuedAlbums", "FinishingQueuedItems", "FinishingQueuedThumbnail",
		"PauseQueuedAlbums", "PauseQueuedItems", "PauseQueuedThumbnail", "PauseQueuedPicker",
		"SelectedPermissionQueriesOnWorker", "SelectedPublicationQueriesOnWorker",
		"SelectedItemRevalidation", "PickerFailures", "CursorBudget", "StagingQuota", "AdmittedActionGate",
	} {
		t.Run(name, func(t *testing.T) {
			args := []string{"-cp", classes, "dev.gofastr.nativeui.GofastrMediaLibraryAdapterTest"}
			if name != "ExistingBehavior" {
				args = append(args, name)
			}
			if output, err := exec.Command(java, args...).CombinedOutput(); err != nil {
				t.Fatalf("run adapter fixture: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidMediaLibraryCompileAgainstSDK(t *testing.T) {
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
	sources = append(sources, "MediaLibraryPolicy.java", "GofastrMediaLibrary.java")
	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac against android-%d failed: %v\n%s", api, err, output)
	}
	t.Logf("compiled GofastrMediaLibrary.java and MediaLibraryPolicy.java against android-%d", api)
}

func findAndroidJar(minAPI int) (string, int) {
	var roots []string
	for _, env := range []string{"ANDROID_SDK_ROOT", "ANDROID_HOME"} {
		if value := strings.TrimSpace(os.Getenv(env)); value != "" {
			roots = append(roots, value)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
			roots = append(roots, filepath.Join(local, "Android", "Sdk"))
		}
		roots = append(roots, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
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
