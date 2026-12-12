package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidPhotoSaveWiringAndManifest(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		source, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(source)
	}
	activity := read("GofastrActivity.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	for _, want := range []string{
		`boolean pickPhotos = "available".equals(extensionCaps.get(PhotoLibrary.CAPABILITY))`,
		`boolean savePhotos = PhotoLibrary.saveAvailable();`,
		`if (savePhotos) caps.put(PhotoLibrary.CAPABILITY, "available");`,
		`else if (!caps.containsKey(PhotoLibrary.CAPABILITY)) caps.put(PhotoLibrary.CAPABILITY, "unavailable");`,
		`List<String> photoOperations = PhotoLibrary.mergeOperations(`,
		`if (!photoOperations.isEmpty()) operations.put(PhotoLibrary.CAPABILITY, photoOperations);`,
	} {
		if !strings.Contains(hello, want) {
			t.Errorf("GofastrActivity hello is missing %q", want)
		}
	}
	if strings.Contains(hello, "getContentResolver") || strings.Contains(hello, "MediaStore") {
		t.Fatal("photo-library discovery must not query MediaStore or ContentResolver")
	}

	services := read("Services.java")
	for _, want := range []string{
		`private final PhotoLibrary photoLibrary;`,
		`this.photoLibrary=new PhotoLibrary(host,host.workers);`,
		`else if(request.has("savePhoto")) {`,
		`photoLibrary.save(savePhoto, admittedAction && foreground, taskCallback(this::finish));`,
		`photoLibrary.dispose();`,
	} {
		if !strings.Contains(services, want) {
			t.Errorf("Services.java is missing %q", want)
		}
	}

	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", nativeApp(t).forAndroid(34))
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "default native Android manifest", manifest)
	for _, forbidden := range []string{
		"WRITE_EXTERNAL_STORAGE",
		"READ_EXTERNAL_STORAGE",
		"READ_MEDIA_IMAGES",
	} {
		if bytes.Contains(manifest, []byte(forbidden)) {
			t.Fatalf("manifest must not declare broad storage permission %s", forbidden)
		}
	}
}

func TestAndroidPhotoSaveMediaStoreAndDispatch(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	var jpegBuf, pngBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 14, 10))); err != nil {
		t.Fatal(err)
	}
	jpegB64 := base64.StdEncoding.EncodeToString(jpegBuf.Bytes())
	pngB64 := base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	photoSource, err := renderandroid.Sources.ReadFile("PhotoLibrary.java")
	if err != nil {
		t.Fatal(err)
	}
	servicesSource, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	dispatch := androidJavaSection(t, string(servicesSource), `            else if(request.has("savePhoto")) {`, `            else if(request.has("extension")) {`)

	fixture := strings.NewReplacer(
		"__JPEG_B64__", jpegB64,
		"__PNG_B64__", pngB64,
		"            // Production savePhoto dispatch\n", dispatch,
	).Replace(androidPhotoSaveFixture)

	sources := map[string]string{
		"PhotoLibrary.java": string(photoSource),
		"Build.java": `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`,
		"Environment.java": `package android.os;
public class Environment {
    public static final String DIRECTORY_PICTURES = "Pictures";
}`,
		"Uri.java": `package android.net;
public class Uri {
    public final String value;
    public Uri(String value) { this.value = value; }
    public String toString() { return value; }
    public boolean equals(Object o) { return o instanceof Uri && value.equals(((Uri) o).value); }
    public int hashCode() { return value.hashCode(); }
}`,
		"ContentValues.java": `package android.content;
import java.util.LinkedHashMap;
import java.util.Map;
public class ContentValues {
    public final Map<String, Object> map = new LinkedHashMap<>();
    public void put(String key, String value) { map.put(key, value); }
    public void put(String key, Integer value) { map.put(key, value); }
    public Object get(String key) { return map.get(key); }
}`,
		"MediaStore.java": `package android.provider;
import android.net.Uri;
public class MediaStore {
    public static class Images {
        public static class Media {
            public static final Uri EXTERNAL_CONTENT_URI = new Uri("content://media/external/images/media");
            public static final String DISPLAY_NAME = "_display_name";
            public static final String MIME_TYPE = "mime_type";
            public static final String RELATIVE_PATH = "relative_path";
            public static final String IS_PENDING = "is_pending";
        }
    }
}`,
		"ContentResolver.java": `package android.content;
import android.net.Uri;
import java.io.IOException;
import java.io.OutputStream;
public class ContentResolver {
    public Uri insert(Uri url, ContentValues values) { throw new UnsupportedOperationException(); }
    public OutputStream openOutputStream(Uri uri) throws IOException { throw new UnsupportedOperationException(); }
    public int update(Uri uri, ContentValues values, String where, String[] args) { throw new UnsupportedOperationException(); }
    public int delete(Uri uri, String where, String[] args) { throw new UnsupportedOperationException(); }
}`,
		"Context.java": `package android.content;
public class Context {
    private final ContentResolver resolver;
    public Context(ContentResolver resolver) { this.resolver = resolver; }
    public ContentResolver getContentResolver() { return resolver; }
}`,
		"Base64.java": `package android.util;
public class Base64 {
    public static final int DEFAULT = 0;
    public static byte[] decode(String input, int flags) {
        return java.util.Base64.getMimeDecoder().decode(input);
    }
}`,
		"Log.java": `package android.util;
import java.io.PrintWriter;
import java.io.StringWriter;
import java.util.ArrayList;
import java.util.List;
public class Log {
    public static final List<String> errors = new ArrayList<>();
    public static int e(String tag, String msg) {
        errors.add(tag + ": " + msg);
        return 0;
    }
    public static int e(String tag, String msg, Throwable tr) {
        StringWriter stack = new StringWriter();
        tr.printStackTrace(new PrintWriter(stack));
        return e(tag, msg + "\n" + stack);
    }
}`,
		"Bitmap.java": `package android.graphics;
public class Bitmap {
    private final int width, height;
    public boolean recycled;
    public Bitmap(int width, int height) { this.width = width; this.height = height; }
    public int getWidth() { return width; }
    public int getHeight() { return height; }
    public void recycle() { recycled = true; }
}`,
		"BitmapFactory.java": `package android.graphics;
import java.io.ByteArrayInputStream;
import javax.imageio.ImageIO;
import java.awt.image.BufferedImage;
public class BitmapFactory {
    public static boolean forceOversized;
    public static boolean forceCorruptFullDecode;
    public static int fullDecodeCalls;
    public static class Options {
        public boolean inJustDecodeBounds;
        public int outWidth;
        public int outHeight;
        public String outMimeType;
    }
    public static Bitmap decodeByteArray(byte[] data, int offset, int length, Options opts) {
        if (!opts.inJustDecodeBounds) fullDecodeCalls++;
        if (forceOversized) {
            opts.outWidth = 4096;
            opts.outHeight = 4096;
            opts.outMimeType = "image/jpeg";
            return opts.inJustDecodeBounds ? null : new Bitmap(16, 12);
        }
        try {
            BufferedImage img = ImageIO.read(new ByteArrayInputStream(data, offset, length));
            if (img == null) {
                opts.outWidth = -1;
                opts.outHeight = -1;
                return null;
            }
            opts.outWidth = img.getWidth();
            opts.outHeight = img.getHeight();
            if (length >= 8 && (data[offset] & 0xFF) == 0x89 && data[offset + 1] == 'P') opts.outMimeType = "image/png";
            else if (length >= 3 && (data[offset] & 0xFF) == 0xFF && (data[offset + 1] & 0xFF) == 0xD8) opts.outMimeType = "image/jpeg";
            return opts.inJustDecodeBounds ? null : new Bitmap(img.getWidth(), img.getHeight());
        } catch (Exception e) {
            opts.outWidth = -1;
            opts.outHeight = -1;
            return null;
        }
    }
    public static Bitmap decodeByteArray(byte[] data, int offset, int length) {
        if (forceCorruptFullDecode) {
            fullDecodeCalls++;
            return null;
        }
        Options opts = new Options();
        return decodeByteArray(data, offset, length, opts);
    }
}`,
		"JSONObject.java": `package org.json;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    public final Map<String, Object> fields = new LinkedHashMap<>();
    public void put(String key, Object value) { fields.put(key, value); }
    public boolean has(String key) { return fields.containsKey(key); }
    public JSONObject optJSONObject(String key) {
        Object value = fields.get(key);
        return value instanceof JSONObject ? (JSONObject) value : null;
    }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) {
        Object value = fields.get(key);
        return value instanceof String ? (String) value : fallback;
    }
    public boolean optBoolean(String key) { return Boolean.TRUE.equals(fields.get(key)); }
    public String toString() { return fields.toString(); }
}`,
		"JSON.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public class JSON {
    public static JSONObject object(Object... fields) {
        JSONObject result = new JSONObject();
        for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
        return result;
    }
}`,
		"Services.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public class Services {
    public static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}`,
		"PhotoSaveChecks.java": fixture,
	}

	dir := t.TempDir()
	args := []string{"--release", "11", "-d", dir}
	for name, source := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android photo save checks: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.PhotoSaveChecks").CombinedOutput(); err != nil {
		t.Fatalf("Android photo save checks failed: %v\n%s", err, output)
	}
}

func TestAndroidPhotoSaveConnectLegacyHello(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "PhotoSaveHelloChecks", `
import java.util.*;

class PhotoSaveHelloChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class PhotoLibrary {
        static final String CAPABILITY = "photos/v1";
        static final String LIBRARY = "library";
    }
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

    final int level;
    int calls;
    PhotoSaveHelloChecks(int level) { this.level = level; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (level == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (level == 1 && caps.has("lifecycle/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        }
        return hello;
    }

    public static void main(String[] args) throws Exception {
        Map<String, String> caps = Map.of("photos/v1", "available", "lifecycle/v1", "available");
        Map<String, List<String>> ops = Map.of("photos/v1", List.of("save"), "deviceinfo/v1", List.of("info", "battery"));

        // Modern runtime accepts photos/v1 + save on first attempt.
        PhotoSaveHelloChecks modern = new PhotoSaveHelloChecks(2);
        JSONObject accepted = modern.connect(caps, ops);
        if (modern.calls != 1 || !"available".equals(accepted.getJSONObject("capabilities").get("photos/v1"))
                || !List.of("save").equals(accepted.getJSONObject("operations").get("photos/v1"))) {
            throw new AssertionError("modern hello failed: " + accepted);
        }

        // Pre-lifecycle runtime keeps photos/v1 + save after downgrading lifecycle/v1.
        PhotoSaveHelloChecks mid = new PhotoSaveHelloChecks(1);
        JSONObject midAccepted = mid.connect(caps, ops);
        if (mid.calls != 2 || !"available".equals(midAccepted.getJSONObject("capabilities").get("photos/v1"))
                || !List.of("save").equals(midAccepted.getJSONObject("operations").get("photos/v1"))) {
            throw new AssertionError("mid hello failed: " + midAccepted);
        }

        // Legacy pre-operations runtime drops operations and downgrades save-only photos/v1 to unavailable.
        PhotoSaveHelloChecks legacy = new PhotoSaveHelloChecks(0);
        JSONObject legacyAccepted = legacy.connect(caps, ops);
        if (legacy.calls != 2 || legacyAccepted.has("operations")
                || !"unavailable".equals(legacyAccepted.getJSONObject("capabilities").get("photos/v1"))) {
            throw new AssertionError("legacy save-only hello failed: " + legacyAccepted);
        }

        // Legacy pre-operations runtime retains photos/v1 when library pick is also supported.
        Map<String, List<String>> opsWithPick = Map.of("photos/v1", List.of("library", "save"), "deviceinfo/v1", List.of("info", "battery"));
        PhotoSaveHelloChecks legacyWithPick = new PhotoSaveHelloChecks(0);
        JSONObject legacyPickAccepted = legacyWithPick.connect(caps, opsWithPick);
        if (legacyWithPick.calls != 2 || legacyPickAccepted.has("operations")
                || !"available".equals(legacyPickAccepted.getJSONObject("capabilities").get("photos/v1"))) {
            throw new AssertionError("legacy library+save hello failed: " + legacyPickAccepted);
        }
    }
    `+connect+"\n}")
}

const androidPhotoSaveFixture = `package dev.gofastr.nativeui;

import android.content.ContentResolver;
import android.content.ContentValues;
import android.content.Context;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.os.Build;
import android.provider.MediaStore;
import android.util.Log;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.Consumer;
import org.json.JSONObject;

public class PhotoSaveChecks {
    static final String JPEG_B64 = "__JPEG_B64__";
    static final String PNG_B64 = "__PNG_B64__";

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    static final class FakeResolver extends ContentResolver {
        final Map<Uri, ContentValues> rows = new LinkedHashMap<>();
        final Map<Uri, byte[]> stored = new LinkedHashMap<>();
        final List<Uri> deleted = new ArrayList<>();
        final List<String> threadNames = new ArrayList<>();
        int nextId = 1;
        int inserts, updates, deletes;
        boolean failMidWrite;
        boolean failPublish;
        boolean throwSecurity;
        CountDownLatch writeStarted;
        CountDownLatch allowWriteFinish;

        void reset() {
            rows.clear();
            stored.clear();
            deleted.clear();
            threadNames.clear();
            inserts = updates = deletes = 0;
            failMidWrite = failPublish = throwSecurity = false;
            writeStarted = null;
            allowWriteFinish = null;
        }

        @Override public synchronized Uri insert(Uri url, ContentValues values) {
            threadNames.add(Thread.currentThread().getName());
            inserts++;
            if (throwSecurity) throw new SecurityException("denied " + values.get(MediaStore.Images.Media.DISPLAY_NAME));
            check(MediaStore.Images.Media.EXTERNAL_CONTENT_URI.equals(url), "must insert into MediaStore.Images.Media.EXTERNAL_CONTENT_URI");
            check(Integer.valueOf(1).equals(values.get(MediaStore.Images.Media.IS_PENDING)), "insert must set IS_PENDING=1");
            check("Pictures".equals(values.get(MediaStore.Images.Media.RELATIVE_PATH)), "insert must set RELATIVE_PATH=Pictures");
            Uri uri = new Uri(url.toString() + "/" + (nextId++));
            ContentValues copy = new ContentValues();
            copy.map.putAll(values.map);
            rows.put(uri, copy);
            return uri;
        }

        @Override public OutputStream openOutputStream(Uri uri) throws IOException {
            check(rows.containsKey(uri), "openOutputStream on unknown uri");
            ByteArrayOutputStream buffer = new ByteArrayOutputStream();
            return new OutputStream() {
                int written;
                @Override public void write(int b) throws IOException {
                    write(new byte[]{(byte) b}, 0, 1);
                }
                @Override public void write(byte[] b, int off, int len) throws IOException {
                    if (writeStarted != null) writeStarted.countDown();
                    if (allowWriteFinish != null) {
                        try { allowWriteFinish.await(5, TimeUnit.SECONDS); }
                        catch (InterruptedException e) { Thread.currentThread().interrupt(); throw new IOException("interrupted", e); }
                    }
                    if (failMidWrite) {
                        buffer.write(b, off, Math.min(4, len));
                        throw new IOException("simulated disk full writing " + uri);
                    }
                    buffer.write(b, off, len);
                    written += len;
                }
                @Override public void close() throws IOException {
                    synchronized (FakeResolver.this) {
                        stored.put(uri, buffer.toByteArray());
                    }
                }
            };
        }

        @Override public synchronized int update(Uri uri, ContentValues values, String where, String[] args) {
            updates++;
            if (failPublish) return 0;
            ContentValues row = rows.get(uri);
            check(row != null, "update on missing uri");
            check(Integer.valueOf(0).equals(values.get(MediaStore.Images.Media.IS_PENDING)), "update must clear IS_PENDING=0");
            row.map.putAll(values.map);
            return 1;
        }

        @Override public synchronized int delete(Uri uri, String where, String[] args) {
            deletes++;
            deleted.add(uri);
            rows.remove(uri);
            stored.remove(uri);
            return 1;
        }
    }

    static final class Harness {
        final FakeResolver resolver = new FakeResolver();
        final Context context = new Context(resolver);
        final ExecutorService workers = Executors.newSingleThreadExecutor(r -> new Thread(r, "photo-worker"));
        final PhotoLibrary photoLibrary = new PhotoLibrary(context, workers);
        boolean foreground = true;
        final AtomicReference<JSONObject> lastOutcome = new AtomicReference<>();
        CountDownLatch latch;

        static JSONObject outcome(String status, String message) {
            return Services.outcome(status, message);
        }

        Consumer<JSONObject> taskCallback(Consumer<JSONObject> target) {
            return target;
        }

        void finish(JSONObject value) {
            lastOutcome.set(value);
            if (latch != null) latch.countDown();
        }

        JSONObject dispatch(JSONObject request, boolean admittedAction) throws Exception {
            lastOutcome.set(null);
            latch = new CountDownLatch(1);
            if (false) {}
            // Production savePhoto dispatch
            else throw new AssertionError("savePhoto branch was not entered");
            check(latch.await(5, TimeUnit.SECONDS), "savePhoto did not settle in time");
            return lastOutcome.get();
        }

        void shutdown() {
            photoLibrary.dispose();
            workers.shutdownNow();
        }
    }

    public static void main(String[] args) throws Exception {
        // 1. Discovery API 29+ vs API 28.
        Build.VERSION.SDK_INT = 29;
        check(PhotoLibrary.saveAvailable(), "API 29 must advertise save");
        check(PhotoLibrary.mergeOperations(null, false, true).equals(List.of("save")), "mergeOperations(save-only)");
        check(PhotoLibrary.mergeOperations(null, true, true).equals(List.of("library", "save")), "mergeOperations(library+save)");
        check(PhotoLibrary.mergeOperations(null, true, false).equals(List.of("library")), "mergeOperations(library-only)");
        check(PhotoLibrary.mergeOperations(null, false, false).isEmpty(), "mergeOperations(none)");
        check(PhotoLibrary.mergeOperations(List.of("save"), false, true).equals(List.of("save")), "mergeOperations deduplicates");

        Build.VERSION.SDK_INT = 28;
        check(!PhotoLibrary.saveAvailable(), "API 28 must not advertise save");

        Harness h = new Harness();
        try {
            // API 28 invocation returns unsupported without touching MediaStore.
            JSONObject jpegReq = JSON.object("savePhoto", JSON.object("name", "sunset.jpg", "mediaType", "image/jpeg", "data", JPEG_B64));
            JSONObject api28 = h.dispatch(jpegReq, true);
            check("unsupported".equals(api28.optString("status")), "API 28 should return unsupported: " + api28);
            check(h.resolver.inserts == 0, "API 28 must not touch MediaStore");

            // 2. admittedAction && foreground gating on API 29+.
            Build.VERSION.SDK_INT = 34;
            h.foreground = true;
            JSONObject notAdmitted = h.dispatch(jpegReq, false);
            check("cancelled".equals(notAdmitted.optString("status")) && h.resolver.inserts == 0, "unadmitted action must cancel");

            h.foreground = false;
            JSONObject backgrounded = h.dispatch(jpegReq, true);
            check("cancelled".equals(backgrounded.optString("status")) && h.resolver.inserts == 0, "backgrounded activity must cancel");
            h.foreground = true;

            // 3. Atomic JPEG save: IS_PENDING=1 -> write -> IS_PENDING=0 off main thread.
            String mainThread = Thread.currentThread().getName();
            JSONObject okJpeg = h.dispatch(jpegReq, true);
            check("completed".equals(okJpeg.optString("status")), "JPEG save failed: " + okJpeg);
            JSONObject savedObj = okJpeg.optJSONObject("savePhoto");
            check(savedObj != null && savedObj.optBoolean("saved"), "JPEG save must return savePhoto.saved=true");
            check(!okJpeg.has("uri") && !okJpeg.has("path") && !okJpeg.has("file"), "result must not leak URI or path");
            check(h.resolver.inserts == 1 && h.resolver.updates == 1 && h.resolver.deletes == 0, "atomic JPEG MediaStore counts");
            check(!mainThread.equals(h.resolver.threadNames.get(0)), "MediaStore write must run off main thread");
            Uri jpegUri = h.resolver.rows.keySet().iterator().next();
            check(Integer.valueOf(0).equals(h.resolver.rows.get(jpegUri).get(MediaStore.Images.Media.IS_PENDING)), "JPEG row must be published");
            check(Arrays.equals(h.resolver.stored.get(jpegUri), Base64.getMimeDecoder().decode(JPEG_B64)), "JPEG bytes mismatch");

            // 4. Atomic PNG save.
            h.resolver.reset();
            JSONObject pngReq = JSON.object("savePhoto", JSON.object("name", "chart.png", "mediaType", "image/png", "data", PNG_B64));
            JSONObject okPng = h.dispatch(pngReq, true);
            check("completed".equals(okPng.optString("status")) && okPng.optJSONObject("savePhoto").optBoolean("saved"), "PNG save failed: " + okPng);
            Uri pngUri = h.resolver.rows.keySet().iterator().next();
            check("image/png".equals(h.resolver.rows.get(pngUri).get(MediaStore.Images.Media.MIME_TYPE)), "PNG MIME type");
            check(Arrays.equals(h.resolver.stored.get(pngUri), Base64.getMimeDecoder().decode(PNG_B64)), "PNG bytes mismatch");

            // 5. Partial-write IO failure deletes the pending MediaStore row.
            h.resolver.reset();
            h.resolver.failMidWrite = true;
            Log.errors.clear();
            JSONObject partialFail = h.dispatch(jpegReq, true);
            check("failed".equals(partialFail.optString("status")) && !partialFail.has("savePhoto"), "partial write must fail: " + partialFail);
            check(h.resolver.inserts == 1 && h.resolver.updates == 0 && h.resolver.deletes == 1 && h.resolver.rows.isEmpty(),
                    "partial write must delete pending MediaStore row");
            String failedItemUri = h.resolver.deleted.get(0).toString();
            check(!partialFail.toString().contains(failedItemUri), "failure outcome exposed the item URI");
            check(Log.errors.equals(List.of("gofastr-native: photo library save failed")),
                    "write failure must log only the fixed diagnostic");

            // 6. Publish failure (update returning 0) deletes the pending MediaStore row.
            h.resolver.reset();
            h.resolver.failPublish = true;
            JSONObject publishFail = h.dispatch(jpegReq, true);
            check("failed".equals(publishFail.optString("status")), "publish failure must fail");
            check(h.resolver.inserts == 1 && h.resolver.updates == 1 && h.resolver.deletes == 1 && h.resolver.rows.isEmpty(),
                    "publish failure must delete pending MediaStore row");

            // 7. SecurityException returns denied.
            h.resolver.reset();
            h.resolver.throwSecurity = true;
            Log.errors.clear();
            JSONObject denied = h.dispatch(jpegReq, true);
            check("denied".equals(denied.optString("status")), "SecurityException must return denied: " + denied);
            check(!denied.toString().contains("sunset.jpg") && !denied.has("savePhoto"), "denied outcome exposed photo details");
            check(Log.errors.equals(List.of("gofastr-native: photo library save denied")),
                    "denial must log only the fixed diagnostic");

            // 8. Corrupt image, bad filename, mismatched MIME, oversized dimension rejected without touching MediaStore.
            h.resolver.reset();
            String junkB64 = Base64.getEncoder().encodeToString("not-an-image".getBytes());
            for (JSONObject invalid : new JSONObject[]{
                    JSON.object("savePhoto", JSON.object("name", "bad.jpg", "mediaType", "image/jpeg", "data", junkB64)),
                    JSON.object("savePhoto", JSON.object("name", "bad.png", "mediaType", "image/jpeg", "data", JPEG_B64)),
                    JSON.object("savePhoto", JSON.object("name", "../escape.jpg", "mediaType", "image/jpeg", "data", JPEG_B64)),
                    JSON.object("savePhoto", JSON.object("name", "dir/photo.jpg", "mediaType", "image/jpeg", "data", JPEG_B64)),
                    JSON.object("savePhoto", JSON.object("name", "bad.jpg", "mediaType", "image/jpeg", "data", PNG_B64)),
                    JSON.object("savePhoto", JSON.object("name", "bad\u0000.jpg", "mediaType", "image/jpeg", "data", JPEG_B64)),
            }) {
                JSONObject res = h.dispatch(invalid, true);
                check("failed".equals(res.optString("status")), "invalid input was accepted: " + invalid + " -> " + res);
            }
            BitmapFactory.fullDecodeCalls = 0;
            BitmapFactory.forceOversized = true;
            try {
                JSONObject oversized = h.dispatch(jpegReq, true);
                check("failed".equals(oversized.optString("status")), "oversized image was accepted");
                check(BitmapFactory.fullDecodeCalls == 0, "oversized image must be rejected before full bitmap decode");
            } finally {
                BitmapFactory.forceOversized = false;
            }
            BitmapFactory.forceCorruptFullDecode = true;
            try {
                JSONObject corruptDecode = h.dispatch(jpegReq, true);
                check("failed".equals(corruptDecode.optString("status")), "un-decodable bitmap was accepted");
            } finally {
                BitmapFactory.forceCorruptFullDecode = false;
            }
            check(h.resolver.inserts == 0, "invalid images must never insert into MediaStore");

            // 9. Activity dispose() mid-write cancels, deletes the pending row, and does not settle.
            h.resolver.reset();
            h.resolver.writeStarted = new CountDownLatch(1);
            h.resolver.allowWriteFinish = new CountDownLatch(1);
            h.lastOutcome.set(null);
            h.latch = new CountDownLatch(1);
            h.photoLibrary.save(jpegReq.optJSONObject("savePhoto"), true, h::finish);
            check(h.resolver.writeStarted.await(5, TimeUnit.SECONDS), "worker did not begin write");
            h.photoLibrary.dispose();
            h.resolver.allowWriteFinish.countDown();
            h.workers.shutdown();
            check(h.workers.awaitTermination(5, TimeUnit.SECONDS), "worker did not terminate");
            check(h.resolver.deletes == 1 && h.resolver.rows.isEmpty(), "dispose mid-write must delete pending MediaStore row");
            check(h.lastOutcome.get() == null, "disposed PhotoLibrary must not deliver settlement callback");
        } finally {
            h.shutdown();
        }
    }
}
`
