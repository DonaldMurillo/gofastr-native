package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidMediaPickerWiringAndManifest(t *testing.T) {
	t.Parallel()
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
		`boolean pickMedia = services.supportsMediaPick();`,
		`if (savePhotos || pickMedia) caps.put(PhotoLibrary.CAPABILITY, "available");`,
		`PhotoLibrary.mergeOperations(`,
		`pickPhotos, savePhotos, pickMedia);`,
	} {
		if !strings.Contains(hello, want) {
			t.Errorf("GofastrActivity hello is missing %q", want)
		}
	}
	if !strings.Contains(activity, `if (!foreground && files != null && (files.has("multiPick") || files.has("folderPick") || files.has("mediaPick")))`) {
		t.Error("GofastrActivity is missing backgrounded mediaPick cancellation guard")
	}
	if strings.Contains(hello, "getContentResolver") || strings.Contains(hello, "MediaStore") {
		t.Fatal("media picker discovery must not query MediaStore or ContentResolver")
	}

	services := read("Services.java")
	for _, want := range []string{
		`private final MediaPicker mediaPicker;`,
		`boolean supportsMediaPick() { return fileBridge != null && MediaPicker.available(host); }`,
		`void fileSettled(String id) { multiImport.settled(id); mediaPicker.settled(id); }`,
		`JSONObject media=outcome.optJSONObject("media");`,
		`if(media!=null)GofastrActivity.put(outcome,"media",media);`,
		`if (request.has("mediaPick")) {`,
		`mediaPicker.start(id, request.optJSONObject("mediaPick"), admittedAction && foreground, owner, taskCallback(this::finish));`,
		`if(mediaPicker.cancelCopy())return true;`,
		`mediaPicker.resume();`,
		`mediaPicker.pause();`,
		`mediaPicker.ownerLost(owner);`,
		`mediaPicker.dispose();`,
		`if (!mediaPicker.onActivityResult(status, data)) {`,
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
		"READ_MEDIA_VIDEO",
		"READ_MEDIA_VISUAL_USER_SELECTED",
	} {
		if bytes.Contains(manifest, []byte(forbidden)) {
			t.Fatalf("manifest must not declare broad storage permission %s", forbidden)
		}
	}
}

func TestAndroidMediaPickerLegacyHelloDowngrade(t *testing.T) {
	t.Parallel()
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "MediaPickerHelloChecks", `
import java.util.*;

class MediaPickerHelloChecks {
`+androidHelloCapabilities+`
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

    final String mode;
    int calls;
    MediaPickerHelloChecks(String mode) { this.mode = mode; }

    static JSONObject error(String message) {
        return JSON.object("error", JSON.object("message", message));
    }

    @SuppressWarnings("unchecked")
    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        JSONObject caps = hello.getJSONObject("capabilities");
        JSONObject ops = hello.optJSONObject("operations");
        if ("pre-ops".equals(mode) && ops != null) throw new Exception("nativeui: invalid command");
        if ("lifecycle".equals(mode) && caps.has("lifecycle/v1")) {
            return error("nativeui: invalid capability \"lifecycle/v1\"");
        }
        if (ops != null && ops.has("photos/v1")) {
            List<String> photoOps = (List<String>) ops.get("photos/v1");
            if (photoOps.contains("pick-media")) {
                if ("invalid-op".equals(mode)) {
                    return error("nativeui: invalid operation \"pick-media\" for capability \"photos/v1\"");
                }
                if ("invalid-ops-generic".equals(mode)) {
                    return error("nativeui: invalid operation for capability \"photos/v1\"");
                }
                if ("requires-stream".equals(mode)) {
                    return error("nativeui: media pick requires streamed files");
                }
            }
        }
        return hello;
    }

    static void check(boolean cond, String msg) {
        if (!cond) throw new AssertionError(msg);
    }

    public static void main(String[] args) throws Exception {
        Map<String, String> caps = Map.of("photos/v1", "available", "files/v1", "available", "lifecycle/v1", "available");

        // 1. Modern runtime keeps library, save, and pick-media on first try.
        Map<String, List<String>> allPhotoOps = Map.of(
                "photos/v1", List.of("library", "save", "pick-media"),
                "files/v1", List.of("stream"),
                "deviceinfo/v1", List.of("info", "battery"));
        MediaPickerHelloChecks modern = new MediaPickerHelloChecks("modern");
        JSONObject res = modern.connect(caps, allPhotoOps);
        check(modern.calls == 1, "modern calls");
        check(List.of("library", "save", "pick-media").equals(res.getJSONObject("operations").get("photos/v1")), "modern ops: " + res);

        // 2. Selective downgrade strips ONLY pick-media while preserving library and save.
        for (String mode : List.of("invalid-op", "invalid-ops-generic", "requires-stream", "lifecycle")) {
            MediaPickerHelloChecks peer = new MediaPickerHelloChecks(mode);
            JSONObject downgraded = peer.connect(caps, allPhotoOps);
            check(peer.calls == 2, mode + " calls=" + peer.calls);
            check("available".equals(downgraded.getJSONObject("capabilities").get("photos/v1")), mode + " cap=" + downgraded);
            check(List.of("library", "save").equals(downgraded.getJSONObject("operations").get("photos/v1")), mode + " ops=" + downgraded);
        }

        // 3. Save+pick-media without library preserves save after selective downgrade.
        Map<String, List<String>> saveAndPick = Map.of(
                "photos/v1", List.of("save", "pick-media"),
                "files/v1", List.of("stream"),
                "deviceinfo/v1", List.of("info", "battery"));
        MediaPickerHelloChecks savePeer = new MediaPickerHelloChecks("invalid-op");
        JSONObject saveDowngraded = savePeer.connect(caps, saveAndPick);
        check(savePeer.calls == 2, "save+pick calls");
        check("available".equals(saveDowngraded.getJSONObject("capabilities").get("photos/v1")), "save+pick cap");
        check(List.of("save").equals(saveDowngraded.getJSONObject("operations").get("photos/v1")), "save+pick ops");

        // 4. Pick-media only (API 24-28 without extension/photos) removes photos/v1 ops and downgrades capability to unavailable.
        Map<String, List<String>> pickOnly = Map.of(
                "photos/v1", List.of("pick-media"),
                "files/v1", List.of("stream"),
                "deviceinfo/v1", List.of("info", "battery"));
        for (String mode : List.of("invalid-op", "lifecycle")) {
            MediaPickerHelloChecks onlyPeer = new MediaPickerHelloChecks(mode);
            JSONObject onlyDowngraded = onlyPeer.connect(caps, pickOnly);
            check(onlyPeer.calls == 2, mode + " pick-only calls");
            check("unavailable".equals(onlyDowngraded.getJSONObject("capabilities").get("photos/v1")), mode + " pick-only cap: " + onlyDowngraded);
            check(!onlyDowngraded.getJSONObject("operations").has("photos/v1"), mode + " pick-only ops: " + onlyDowngraded);
        }

        // 5. Legacy pre-operations runtime downgrades save+pick-media without library to unavailable, keeps available with library.
        MediaPickerHelloChecks legacyNoLib = new MediaPickerHelloChecks("pre-ops");
        JSONObject leg1 = legacyNoLib.connect(caps, saveAndPick);
        check(!leg1.has("operations") && "unavailable".equals(leg1.getJSONObject("capabilities").get("photos/v1")), "legacy no-lib: " + leg1);

        MediaPickerHelloChecks legacyWithLib = new MediaPickerHelloChecks("pre-ops");
        JSONObject leg2 = legacyWithLib.connect(caps, allPhotoOps);
        check(!leg2.has("operations") && "available".equals(leg2.getJSONObject("capabilities").get("photos/v1")), "legacy with-lib: " + leg2);
    }
`+connect+"\n}")
}

func TestAndroidMediaPickerBehaviorJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	var jpgBuf, pngBuf, bigPngBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 14, 10))); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&bigPngBuf, image.NewRGBA(image.Rect(0, 0, 128, 96))); err != nil {
		t.Fatal(err)
	}
	webpBytes := make([]byte, 30)
	copy(webpBytes[0:4], "RIFF")
	binary.LittleEndian.PutUint32(webpBytes[4:8], 22)
	copy(webpBytes[8:12], "WEBP")
	copy(webpBytes[12:16], "VP8X")
	binary.LittleEndian.PutUint32(webpBytes[16:20], 10)
	webpBytes[24] = 255 // width = 256
	webpBytes[27] = 127 // height = 128

	mp4Bytes := make([]byte, 24)
	binary.BigEndian.PutUint32(mp4Bytes[0:4], 24)
	copy(mp4Bytes[4:8], "ftyp")
	copy(mp4Bytes[8:12], "isom")
	copy(mp4Bytes[16:20], "isom")
	copy(mp4Bytes[20:24], "mp42")

	movBytes := make([]byte, 20)
	binary.BigEndian.PutUint32(movBytes[0:4], 20)
	copy(movBytes[4:8], "ftyp")
	copy(movBytes[8:12], "qt  ")
	copy(movBytes[16:20], "qt  ")

	webmBytes := []byte{
		0x1A, 0x45, 0xDF, 0xA3, 0x9F,
		0x42, 0x86, 0x81, 0x01,
		0x42, 0xF7, 0x81, 0x01,
		0x42, 0xF2, 0x81, 0x04,
		0x42, 0xF3, 0x81, 0x08,
		0x42, 0x82, 0x84, 'w', 'e', 'b', 'm',
		0x42, 0x87, 0x81, 0x04,
		0x42, 0x85, 0x81, 0x02,
	}

	dir := t.TempDir()
	files := map[string]string{}
	for _, name := range []string{"MediaPicker.java", "PhotoLibrary.java", "MultiImport.java", "FolderImport.java", "SimpleFoldTable.java", "StreamFiles.java", "JSON.java"} {
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Join("dev", "gofastr", "nativeui", name)] = string(raw)
	}

	// Build minimal Android stubs covering MediaPicker + PhotoLibrary + MultiImport.
	stubs := androidMultiImportStubs()
	stubs["android/os/Build.java"] = `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`
	stubs["android/os/Environment.java"] = `package android.os;
public class Environment {
    public static final String DIRECTORY_PICTURES = "Pictures";
}`
	stubs["android/content/ContentValues.java"] = `package android.content;
import java.util.*;
public class ContentValues {
    public final Map<String, Object> map = new LinkedHashMap<>();
    public void put(String key, String value) { map.put(key, value); }
    public void put(String key, Integer value) { map.put(key, value); }
}`
	stubs["android/provider/MediaStore.java"] = `package android.provider;
import android.net.Uri;
public class MediaStore {
    public static final String ACTION_PICK_IMAGES = "android.provider.action.PICK_IMAGES";
    public static final String EXTRA_PICK_IMAGES_MAX = "android.provider.extra.PICK_IMAGES_MAX";
    public static int maxLimit = 100;
    public static int getPickImagesMaxLimit() { return maxLimit; }
    public static class Images {
        public static class Media {
            public static final Uri EXTERNAL_CONTENT_URI = new Uri("content", "media/external/images/media");
            public static final String DISPLAY_NAME = "_display_name";
            public static final String MIME_TYPE = "mime_type";
            public static final String RELATIVE_PATH = "relative_path";
            public static final String IS_PENDING = "is_pending";
        }
    }
}`
	stubs["android/media/MediaMetadataRetriever.java"] = `package android.media;
import android.content.Context;
import android.net.Uri;
import java.io.IOException;
public class MediaMetadataRetriever implements AutoCloseable {
    public static final int METADATA_KEY_DURATION = 9;
    public static final int METADATA_KEY_VIDEO_WIDTH = 18;
    public static final int METADATA_KEY_VIDEO_HEIGHT = 19;
    public static final int METADATA_KEY_VIDEO_ROTATION = 24;
    public void setDataSource(Context context, Uri uri) {}
    public String extractMetadata(int keyCode) { return null; }
    public void release() throws IOException {}
    public void close() throws IOException {}
}`
	stubs["android/util/Base64.java"] = `package android.util;
public class Base64 {
    public static final int DEFAULT = 0;
    public static byte[] decode(String input, int flags) { return java.util.Base64.getMimeDecoder().decode(input); }
}`
	stubs["android/util/Log.java"] = `package android.util;
public class Log {
    public static int e(String tag, String msg) { return 0; }
    public static int e(String tag, String msg, Throwable tr) { return 0; }
}`
	stubs["android/graphics/Bitmap.java"] = `package android.graphics;
public class Bitmap {
    public int getWidth() { return 1; }
    public int getHeight() { return 1; }
    public void recycle() {}
}`
	stubs["android/graphics/BitmapFactory.java"] = `package android.graphics;
public class BitmapFactory {
    public static class Options {
        public boolean inJustDecodeBounds;
        public int outWidth;
        public int outHeight;
        public String outMimeType;
    }
    public static Bitmap decodeByteArray(byte[] data, int offset, int length, Options opts) { return null; }
    public static Bitmap decodeByteArray(byte[] data, int offset, int length) { return null; }
}`
	stubs["dev/gofastr/nativeui/Services.java"] = `package dev.gofastr.nativeui;
import org.json.JSONObject;
public class Services {
    public static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}`
	// Extend ContentResolver stub with MediaStore methods required by PhotoLibrary.java.
	stubs["android/content/pm/PackageManager.java"] = `package android.content.pm;
import android.content.Intent;
@FunctionalInterface
public interface PackageManager {
    Object resolve(Intent intent);
}`
	stubs["android/content/ContentResolver.java"] = `package android.content;
import android.content.res.AssetFileDescriptor;
import android.database.Cursor;
import android.net.Uri;
import android.os.CancellationSignal;
import android.os.ParcelFileDescriptor;
import java.io.IOException;
import java.io.OutputStream;
public class ContentResolver {
    public static final String SCHEME_CONTENT = "content";
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String sortOrder, CancellationSignal signal) { return null; }
    public String getType(Uri uri) { return null; }
    public AssetFileDescriptor openAssetFileDescriptor(Uri uri, String mode, CancellationSignal signal) throws IOException { return null; }
    public ParcelFileDescriptor openFileDescriptor(Uri uri, String mode, CancellationSignal signal) throws IOException { return null; }
    public Uri insert(Uri url, ContentValues values) { return null; }
    public OutputStream openOutputStream(Uri uri) throws IOException { return null; }
    public int update(Uri uri, ContentValues values, String where, String[] args) { return 0; }
    public int delete(Uri uri, String where, String[] args) { return 0; }
}`
	// Extend Context stub with getContentResolver().
	stubs["android/content/Context.java"] = `package android.content;
import android.content.pm.PackageManager;
public class Context {
    private final PackageManager pm;
    public Context(PackageManager pm) { this.pm = pm; }
    public PackageManager getPackageManager() { return pm; }
    public ContentResolver getContentResolver() { return null; }
}`
	// Extend Intent stub with int extra + ACTION_GET_CONTENT + getType + getCategories.
	stubs["android/content/Intent.java"] = `package android.content;
import android.content.pm.PackageManager;
import android.net.Uri;
import java.util.*;
public class Intent {
    public static final String ACTION_OPEN_DOCUMENT = "android.intent.action.OPEN_DOCUMENT";
    public static final String ACTION_OPEN_DOCUMENT_TREE = "android.intent.action.OPEN_DOCUMENT_TREE";
    public static final String ACTION_GET_CONTENT = "android.intent.action.GET_CONTENT";
    public static final String CATEGORY_OPENABLE = "android.intent.category.OPENABLE";
    public static final String EXTRA_ALLOW_MULTIPLE = "android.intent.extra.ALLOW_MULTIPLE";
    public static final String EXTRA_MIME_TYPES = "android.intent.extra.MIME_TYPES";
    public static final String EXTRA_TITLE = "android.intent.extra.TITLE";

    public final String action;
    public final Set<String> categories = new LinkedHashSet<>();
    public final Map<String, Object> extras = new LinkedHashMap<>();
    public String type;
    public Uri data;
    public ClipData clipData;

    public Intent(String action) { this.action = action; }
    public Intent addCategory(String category) { categories.add(category); return this; }
    public Intent setType(String type) { this.type = type; return this; }
    public Intent putExtra(String name, boolean value) { extras.put(name, value); return this; }
    public Intent putExtra(String name, int value) { extras.put(name, value); return this; }
    public Intent putExtra(String name, String value) { extras.put(name, value); return this; }
    public Intent putExtra(String name, String[] value) { extras.put(name, value); return this; }
    public Uri getData() { return data; }
    public ClipData getClipData() { return clipData; }
    public Object resolveActivity(PackageManager pm) { return pm == null ? null : pm.resolve(this); }
    public static String normalizeMimeType(String type) {
        if (type == null) return null;
        String trimmed = type.trim().toLowerCase(Locale.ROOT);
        int semi = trimmed.indexOf(';');
        if (semi >= 0) trimmed = trimmed.substring(0, semi).trim();
        return trimmed.isEmpty() ? null : trimmed;
    }
    public static Intent withData(Uri uri) { Intent i = new Intent("result"); i.data = uri; return i; }
    public static Intent withClip(Uri... uris) {
        Intent i = new Intent("result");
        ClipData.Item[] items = new ClipData.Item[uris.length];
        for (int k = 0; k < uris.length; k++) items[k] = new ClipData.Item(uris[k]);
        i.clipData = new ClipData(items);
        return i;
    }
}`
	// Extend JSONObject/JSONArray stubs so JSON serialization works cleanly for Go cross-validation.
	stubs["org/json/JSONObject.java"] = `package org.json;
import java.util.*;
public class JSONObject {
    public final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(String raw) {}
    public JSONObject(Map<?, ?> values) {
        if (values != null) {
            for (Map.Entry<?, ?> e : values.entrySet()) fields.put(String.valueOf(e.getKey()), e.getValue());
        }
    }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    public JSONObject put(String key, Object value) { fields.put(key, value); return this; }
    public boolean has(String key) { return fields.containsKey(key); }
    public Object opt(String key) { return fields.get(key); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) {
        Object v = fields.get(key);
        return v instanceof String ? (String) v : fallback;
    }
    public long optLong(String key, long fallback) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).longValue() : fallback;
    }
    public int optInt(String key, int fallback) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).intValue() : fallback;
    }
    public boolean optBoolean(String key) { return Boolean.TRUE.equals(fields.get(key)); }
    public JSONArray optJSONArray(String key) {
        Object v = fields.get(key);
        return v instanceof JSONArray ? (JSONArray) v : null;
    }
    public JSONObject optJSONObject(String key) {
        Object v = fields.get(key);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public String toJson() {
        StringBuilder sb = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> e : fields.entrySet()) {
            if (!first) sb.append(',');
            first = false;
            sb.append('"').append(escape(e.getKey())).append("\":");
            sb.append(valueToJson(e.getValue()));
        }
        return sb.append('}').toString();
    }
    static String valueToJson(Object v) {
        if (v == null) return "null";
        if (v instanceof JSONObject) return ((JSONObject) v).toJson();
        if (v instanceof JSONArray) return ((JSONArray) v).toJson();
        if (v instanceof Number || v instanceof Boolean) return v.toString();
        return "\"" + escape(v.toString()) + "\"";
    }
    static String escape(String s) {
        return s.replace("\\", "\\\\").replace("\"", "\\\"");
    }
    public String toString() { return toJson(); }
}`
	stubs["org/json/JSONArray.java"] = `package org.json;
import java.util.*;
public class JSONArray {
    public final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(Collection<?> values) { items.addAll(values); }
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public Object opt(int index) { return index >= 0 && index < items.size() ? items.get(index) : null; }
    public String optString(int index) { return optString(index, ""); }
    public String optString(int index, String fallback) {
        Object v = opt(index);
        return v instanceof String ? (String) v : fallback;
    }
    public JSONObject optJSONObject(int index) {
        Object v = opt(index);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public String toJson() {
        StringBuilder sb = new StringBuilder("[");
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(JSONObject.valueToJson(items.get(i)));
        }
        return sb.append(']').toString();
    }
    public String toString() { return toJson(); }
}`

	for rel, src := range stubs {
		files[filepath.FromSlash(rel)] = src
	}

	fixture := strings.NewReplacer(
		"__JPG_B64__", base64.StdEncoding.EncodeToString(jpgBuf.Bytes()),
		"__PNG_B64__", base64.StdEncoding.EncodeToString(pngBuf.Bytes()),
		"__BIG_PNG_B64__", base64.StdEncoding.EncodeToString(bigPngBuf.Bytes()),
		"__WEBP_B64__", base64.StdEncoding.EncodeToString(webpBytes),
		"__MP4_B64__", base64.StdEncoding.EncodeToString(mp4Bytes),
		"__MOV_B64__", base64.StdEncoding.EncodeToString(movBytes),
		"__WEBM_B64__", base64.StdEncoding.EncodeToString(webmBytes),
	).Replace(androidMediaPickerFixture)
	files[filepath.Join("dev", "gofastr", "nativeui", "AndroidMediaPickerChecks.java")] = fixture

	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir}
	for rel, src := range files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android MediaPicker checks: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.AndroidMediaPickerChecks").CombinedOutput()
	if err != nil {
		t.Fatalf("Android MediaPicker checks failed: %v\n%s", err, output)
	}

	// Cross-check the exact mixed-batch JSON emitted by MediaPicker.java against Go's photos.MediaPickRequest.Accept!
	var wireResult struct {
		Status string                  `json:"status"`
		Media  *photos.MediaPickResult `json:"media"`
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(output)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wireResult); err != nil {
		t.Fatalf("decode MediaPicker wire JSON: %v\nraw: %s", err, output)
	}
	if wireResult.Status != "completed" || wireResult.Media == nil || len(wireResult.Media.Items) != 6 {
		t.Fatalf("unexpected MediaPicker wire output: %+v", wireResult)
	}
	goReq := photos.MediaPickRequest{
		Title:             "Choose media",
		Kinds:             []photos.MediaKind{photos.MediaPhoto, photos.MediaVideo},
		MaxItems:          6,
		MaxItemBytes:      1 << 20,
		MaxTotalBytes:     4 << 20,
		MaxImageDimension: 256,
	}
	stagedDir := t.TempDir()
	id := "android-cross-check"
	transfer := filebridge.ClaimMultiImport(id, goReq.MaxItems, goReq.MaxItemBytes, goReq.MaxTotalBytes, goReq.AcceptFile)
	defer filebridge.Release(id)
	rawBytes := [][]byte{jpgBuf.Bytes(), pngBuf.Bytes(), webpBytes, mp4Bytes, movBytes, webmBytes}
	for i, item := range wireResult.Media.Items {
		if err := filebridge.BeginImport(id, stagedDir, item.Name, item.MediaType); err != nil {
			t.Fatalf("item %d BeginImport(%q, %q): %v", i, item.Name, item.MediaType, err)
		}
		if err := filebridge.WriteImport(id, rawBytes[i]); err != nil {
			t.Fatalf("item %d WriteImport: %v", i, err)
		}
		if err := filebridge.FinishImport(id); err != nil {
			t.Fatalf("item %d FinishImport: %v", i, err)
		}
	}
	if err := filebridge.FinishMultiImport(id); err != nil {
		t.Fatal(err)
	}
	handles := transfer.BorrowMultiImport()
	for i := range wireResult.Media.Items {
		wireResult.Media.Items[i].Handle = handles[i]
	}
	if err := goReq.Accept(*wireResult.Media); err != nil {
		t.Fatalf("Go MediaPickRequest.Accept rejected Android MediaPicker output: %v", err)
	}
}

const androidMediaPickerFixture = `package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.res.AssetFileDescriptor;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.os.CancellationSignal;
import android.os.OperationCanceledException;
import android.os.ParcelFileDescriptor;
import android.provider.MediaStore;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.function.Predicate;

public final class AndroidMediaPickerChecks {
    static final byte[] JPG = Base64.getDecoder().decode("__JPG_B64__");
    static final byte[] PNG = Base64.getDecoder().decode("__PNG_B64__");
    static final byte[] BIG_PNG = Base64.getDecoder().decode("__BIG_PNG_B64__");
    static final byte[] WEBP = Base64.getDecoder().decode("__WEBP_B64__");
    static final byte[] MP4 = Base64.getDecoder().decode("__MP4_B64__");
    static final byte[] MOV = Base64.getDecoder().decode("__MOV_B64__");
    static final byte[] WEBM = Base64.getDecoder().decode("__WEBM_B64__");

    static void check(boolean cond, String msg) {
        if (!cond) throw new AssertionError(msg);
    }

    static JSONObject pickJson(String title, List<String> kinds, int maxItems, long maxItemBytes, long maxTotalBytes, int maxImageDim) {
        JSONObject obj = JSON.object(
                "title", title,
                "kinds", new JSONArray(kinds),
                "maxItems", maxItems,
                "maxItemBytes", maxItemBytes,
                "maxTotalBytes", maxTotalBytes);
        if (maxImageDim != 0) obj.put("maxImageDimension", maxImageDim);
        return obj;
    }

    static final class StreamedFile {
        final String name;
        final String mediaType;
        final ByteArrayOutputStream data = new ByteArrayOutputStream();
        boolean finished;
        StreamedFile(String name, String mediaType) { this.name = name; this.mediaType = mediaType; }
    }

    static final class FakeBridge implements StreamFiles.Bridge {
        final int chunkSize;
        final List<StreamedFile> files = new ArrayList<>();
        final List<String> cancelledIds = new ArrayList<>();
        final List<String> releasedIds = new ArrayList<>();
        StreamedFile open;
        int finishMultiCalls;

        FakeBridge(int chunkSize) { this.chunkSize = chunkSize; }
        @Override public int chunkSize() { return chunkSize; }
        @Override public void beginImport(String id, String directory, String name, String mediaType) throws Exception {
            if (open != null) throw new IOException("previous file still open");
            open = new StreamedFile(name, mediaType);
            files.add(open);
        }
        @Override public void writeImport(String id, byte[] bytes, int count) throws Exception {
            if (open == null) throw new IOException("no open file");
            open.data.write(bytes, 0, count);
        }
        @Override public void finishImport(String id) throws Exception {
            if (open == null) throw new IOException("no open file");
            open.finished = true;
            open = null;
        }
        @Override public void finishMultiImport(String id) throws Exception {
            if (open != null || files.isEmpty()) throw new IOException("cannot finish batch");
            finishMultiCalls++;
        }
        @Override public int readExport(String id, byte[] bytes) { throw new UnsupportedOperationException(); }
        @Override public void cancel(String id) { cancelledIds.add(id); }
        @Override public void release(String id) { releasedIds.add(id); files.clear(); open = null; }
    }

    static final class ProviderItem {
        final String name;
        final String mime;
        final byte[] bytes;
        final long cursorSize;
        final long afdSize;
        final MediaPicker.VideoMetadata videoMeta;
        ProviderItem(String name, String mime, byte[] bytes, long cursorSize, long afdSize, MediaPicker.VideoMetadata videoMeta) {
            this.name = name; this.mime = mime; this.bytes = bytes;
            this.cursorSize = cursorSize; this.afdSize = afdSize; this.videoMeta = videoMeta;
        }
        static ProviderItem of(String name, String mime, byte[] bytes) {
            return new ProviderItem(name, mime, bytes, bytes.length, bytes.length, null);
        }
        static ProviderItem video(String name, String mime, byte[] bytes, MediaPicker.VideoMetadata meta) {
            return new ProviderItem(name, mime, bytes, bytes.length, bytes.length, meta);
        }
    }

    static final class FakeResolver extends ContentResolver {
        final Map<Uri, ProviderItem> items = new LinkedHashMap<>();
        int openCalls;
        void put(Uri uri, ProviderItem item) { items.put(uri, item); }
        @Override public Cursor query(Uri uri, String[] projection, String selection, String[] args, String sortOrder, CancellationSignal signal) {
            if (signal != null && signal.isCanceled()) throw new OperationCanceledException();
            ProviderItem item = items.get(uri);
            return item == null ? null : new Cursor(item.name, item.cursorSize);
        }
        @Override public String getType(Uri uri) {
            ProviderItem item = items.get(uri);
            return item == null ? null : item.mime;
        }
        @Override public AssetFileDescriptor openAssetFileDescriptor(Uri uri, String mode, CancellationSignal signal) throws IOException {
            if (signal != null && signal.isCanceled()) throw new OperationCanceledException();
            openCalls++;
            ProviderItem item = items.get(uri);
            if (item == null) return null;
            return new AssetFileDescriptor(item.afdSize, new ByteArrayInputStream(item.bytes), new ParcelFileDescriptor());
        }
    }

    static final class FakeHost implements MediaPicker.Host {
        final FakeResolver resolver;
        final Deque<Runnable> workers = new ArrayDeque<>();
        final Deque<Runnable> main = new ArrayDeque<>();
        final List<Intent> launched = new ArrayList<>();
        Predicate<Object> canCopy = o -> true;
        RuntimeException launchError;
        int sdkInt = 34;
        int pickMaxLimit = 100;
        boolean photoPickerAvailable = true;
        int progressShown, progressDismissed;
        Runnable cancelAction;

        FakeHost(FakeResolver resolver) { this.resolver = resolver; }
        @Override public void launchPicker(Intent intent) {
            if (launchError != null) throw launchError;
            launched.add(intent);
        }
        @Override public boolean canCopyFor(Object owner) { return canCopy.test(owner); }
        @Override public Runnable showProgress(String title, Runnable onCancel) {
            progressShown++;
            cancelAction = onCancel;
            boolean[] dismissed = {false};
            return () -> { if (!dismissed[0]) { dismissed[0] = true; progressDismissed++; } };
        }
        @Override public ContentResolver contentResolver() { return resolver; }
        @Override public String cacheDirectory() { return "/cache"; }
        @Override public void runOnWorker(Runnable task) { workers.add(task); }
        @Override public void runOnMain(Runnable task) { main.add(task); }
        @Override public int sdkInt() { return sdkInt; }
        @Override public int pickImagesMaxLimit() { return pickMaxLimit; }
        @Override public boolean photoPickerAvailable() { return photoPickerAvailable; }
        @Override public MediaPicker.VideoMetadata probeVideoMetadata(Uri uri) {
            ProviderItem item = resolver.items.get(uri);
            return item == null ? null : item.videoMeta;
        }
        void drain() {
            while (!workers.isEmpty() || !main.isEmpty()) {
                while (!workers.isEmpty()) workers.remove().run();
                while (!main.isEmpty()) main.remove().run();
            }
        }
    }

    static void testIntentsAndDiscovery() {
        // Discovery checks both ACTION_PICK_IMAGES (API 33+) and ACTION_GET_CONTENT.
        Build.VERSION.SDK_INT = 34;
        Context withPickImages = new Context(intent -> MediaStore.ACTION_PICK_IMAGES.equals(intent.action) ? new Object() : null);
        Context withGetContent = new Context(intent -> Intent.ACTION_GET_CONTENT.equals(intent.action) ? new Object() : null);
        Context withNone = new Context(intent -> null);
        check(MediaPicker.available(withPickImages), "API 34 with ACTION_PICK_IMAGES must be available");
        check(MediaPicker.available(withGetContent), "API 34 with ACTION_GET_CONTENT fallback must be available");
        check(!MediaPicker.available(withNone), "no picker handler must be unavailable");

        Build.VERSION.SDK_INT = 32;
        check(!MediaPicker.photoPickerAvailable(withPickImages), "API 32 must not use ACTION_PICK_IMAGES");
        check(MediaPicker.available(withGetContent), "API 32 with ACTION_GET_CONTENT must be available");
        Build.VERSION.SDK_INT = 34;

        // API 33+ photo-only, video-only, mixed, single-item, and system max clamp.
        MediaPicker.Request photoReq = MediaPicker.Request.parse(pickJson("Photos", List.of("photo"), 5, 1024, 4096, 0));
        Intent iPhoto = MediaPicker.pickerIntent(photoReq, 33, 100, true);
        check(MediaStore.ACTION_PICK_IMAGES.equals(iPhoto.action), "API 33 photo action");
        check("image/*".equals(iPhoto.type), "API 33 photo type");
        check(Integer.valueOf(5).equals(iPhoto.extras.get(MediaStore.EXTRA_PICK_IMAGES_MAX)), "API 33 photo max=5");

        MediaPicker.Request videoReq = MediaPicker.Request.parse(pickJson("Videos", List.of("video"), 10, 1024, 4096, 0));
        Intent iVideo = MediaPicker.pickerIntent(videoReq, 34, 6, true);
        check(MediaStore.ACTION_PICK_IMAGES.equals(iVideo.action), "API 34 video action");
        check("video/*".equals(iVideo.type), "API 34 video type");
        check(Integer.valueOf(6).equals(iVideo.extras.get(MediaStore.EXTRA_PICK_IMAGES_MAX)), "API 34 clamped to getPickImagesMaxLimit=6");

        MediaPicker.Request mixedReq = MediaPicker.Request.parse(pickJson("Mixed", List.of("photo", "video"), 4, 1024, 4096, 0));
        Intent iMixed = MediaPicker.pickerIntent(mixedReq, 34, 100, true);
        check(MediaStore.ACTION_PICK_IMAGES.equals(iMixed.action), "API 34 mixed action");
        check(iMixed.type == null, "API 34 mixed must omit setType so both photos and videos show");
        check(Integer.valueOf(4).equals(iMixed.extras.get(MediaStore.EXTRA_PICK_IMAGES_MAX)), "API 34 mixed max=4");

        MediaPicker.Request singleReq = MediaPicker.Request.parse(pickJson("One", List.of("photo"), 1, 1024, 1024, 0));
        Intent iSingle = MediaPicker.pickerIntent(singleReq, 33, 100, true);
        check(!iSingle.extras.containsKey(MediaStore.EXTRA_PICK_IMAGES_MAX), "API 33 maxItems=1 must omit EXTRA_PICK_IMAGES_MAX");

        // API 33+ fallback when Photo Picker is absent on device.
        Intent iFallback = MediaPicker.pickerIntent(mixedReq, 34, 100, false);
        check(Intent.ACTION_GET_CONTENT.equals(iFallback.action), "API 34 fallback to ACTION_GET_CONTENT");
        check(Boolean.TRUE.equals(iFallback.extras.get(Intent.EXTRA_ALLOW_MULTIPLE)), "API 34 fallback maxItems>1 sets EXTRA_ALLOW_MULTIPLE");
        Intent iFallbackSingle = MediaPicker.pickerIntent(singleReq, 34, 100, false);
        check(Intent.ACTION_GET_CONTENT.equals(iFallbackSingle.action), "API 34 single fallback action");
        check(!iFallbackSingle.extras.containsKey(Intent.EXTRA_ALLOW_MULTIPLE), "API 34 single fallback must omit EXTRA_ALLOW_MULTIPLE");

        // API 24-32 intents: ACTION_GET_CONTENT + CATEGORY_OPENABLE + gated EXTRA_ALLOW_MULTIPLE + EXTRA_MIME_TYPES.
        for (int api : new int[]{24, 32}) {
            Intent s = MediaPicker.pickerIntent(singleReq, api, 0, false);
            check(Intent.ACTION_GET_CONTENT.equals(s.action) && s.categories.contains(Intent.CATEGORY_OPENABLE), "API " + api + " single");
            check(!s.extras.containsKey(Intent.EXTRA_ALLOW_MULTIPLE), "API " + api + " maxItems=1 must omit EXTRA_ALLOW_MULTIPLE");

            Intent p = MediaPicker.pickerIntent(photoReq, api, 0, false);
            check(Intent.ACTION_GET_CONTENT.equals(p.action) && p.categories.contains(Intent.CATEGORY_OPENABLE), "API " + api + " photo");
            check(Boolean.TRUE.equals(p.extras.get(Intent.EXTRA_ALLOW_MULTIPLE)), "API " + api + " allow multiple");
            check(Arrays.equals(new String[]{"image/*"}, (String[]) p.extras.get(Intent.EXTRA_MIME_TYPES)), "API " + api + " photo mime");

            Intent v = MediaPicker.pickerIntent(videoReq, api, 0, false);
            check(Boolean.TRUE.equals(v.extras.get(Intent.EXTRA_ALLOW_MULTIPLE)), "API " + api + " video allow multiple");
            check(Arrays.equals(new String[]{"video/*"}, (String[]) v.extras.get(Intent.EXTRA_MIME_TYPES)), "API " + api + " video mime");

            Intent m = MediaPicker.pickerIntent(mixedReq, api, 0, false);
            check(Boolean.TRUE.equals(m.extras.get(Intent.EXTRA_ALLOW_MULTIPLE)), "API " + api + " mixed allow multiple");
            check("*/*".equals(m.type) && Arrays.equals(new String[]{"image/*", "video/*"}, (String[]) m.extras.get(Intent.EXTRA_MIME_TYPES)),
                    "API " + api + " mixed mime");
        }

        // PhotoLibrary.mergeOperations deduplication and ordering.
        check(PhotoLibrary.mergeOperations(null, false, true, true).equals(List.of("save", "pick-media")), "merge save+pick-media");
        check(PhotoLibrary.mergeOperations(null, true, true, true).equals(List.of("library", "save", "pick-media")), "merge all 3");
        check(PhotoLibrary.mergeOperations(null, false, false, true).equals(List.of("pick-media")), "merge pick-media only");
    }

    static JSONObject testOrderedMixedStreaming() {
        FakeResolver resolver = new FakeResolver();
        Uri u1 = Uri.content("media/1");
        Uri u2 = Uri.content("media/2");
        Uri u3 = Uri.content("media/3");
        Uri u4 = Uri.content("media/4");
        Uri u5 = Uri.content("media/5");
        Uri u6 = Uri.content("media/6");
        resolver.put(u1, ProviderItem.of("1000000042", "image/jpeg", JPG)); // extensionless Photo Picker ID
        resolver.put(u2, ProviderItem.of("chart.png", "image/png", PNG));
        resolver.put(u3, ProviderItem.of("../evil/secret.webp", "image/webp", WEBP)); // unsafe name sanitized
        resolver.put(u4, ProviderItem.video("clip.mp4", "video/mp4", MP4, new MediaPicker.VideoMetadata(1920, 1080, 4200)));
        resolver.put(u5, ProviderItem.video("movie.mov", "video/quicktime", MOV, new MediaPicker.VideoMetadata(1280, 720, 1500)));
        resolver.put(u6, ProviderItem.of("stream.webm", "application/octet-stream", WEBM)); // octet-stream resolved by magic bytes

        FakeBridge bridge = new FakeBridge(32); // small chunk exercises multi-chunk streaming!
        FakeHost host = new FakeHost(resolver);
        MediaPicker picker = new MediaPicker(bridge, host);
        Object owner = new Object();
        List<JSONObject> outcomes = new ArrayList<>();

        picker.start("mixed-1", pickJson("Choose media", List.of("photo", "video"), 6, 1 << 20, 4 << 20, 256), true, owner, outcomes::add);
        check(picker.busy() && host.launched.size() == 1, "picker launched");
        // Pause while picker is on screen must NOT cancel!
        picker.pause();
        check(picker.busy() && outcomes.isEmpty(), "pause during PICKING must not cancel");

        check(picker.onActivityResult(Activity.RESULT_OK, Intent.withClip(u1, u2, u3, u4, u5, u6)), "result consumed");
        check(host.workers.isEmpty(), "copy must wait for resume");
        picker.resume();
        host.drain();

        check(outcomes.size() == 1, "single outcome");
        JSONObject out = outcomes.get(0);
        check("completed".equals(out.optString("status")), "mixed status: " + out);
        check(!out.has("message"), "file outcome must not contain message");
        check(!out.toJson().contains("content://") && !out.toJson().contains("/cache") && !out.toJson().contains("evil"),
                "wire output leaked URI, path, or traversal name: " + out);
        check(bridge.finishMultiCalls == 1 && bridge.files.size() == 6, "6 files streamed");
        check("1000000042.jpg".equals(bridge.files.get(0).name) && Arrays.equals(JPG, bridge.files.get(0).data.toByteArray()), "item 0");
        check("chart.png".equals(bridge.files.get(1).name) && Arrays.equals(PNG, bridge.files.get(1).data.toByteArray()), "item 1");
        check("photo-3.webp".equals(bridge.files.get(2).name) && Arrays.equals(WEBP, bridge.files.get(2).data.toByteArray()), "item 2");
        check("clip.mp4".equals(bridge.files.get(3).name) && Arrays.equals(MP4, bridge.files.get(3).data.toByteArray()), "item 3");
        check("movie.mov".equals(bridge.files.get(4).name) && Arrays.equals(MOV, bridge.files.get(4).data.toByteArray()), "item 4");
        check("stream.webm".equals(bridge.files.get(5).name) && Arrays.equals(WEBM, bridge.files.get(5).data.toByteArray()), "item 5");

        JSONArray items = out.optJSONObject("media").optJSONArray("items");
        check(items.length() == 6, "6 metadata items");
        check(items.optJSONObject(0).optInt("width", 0) == 16 && items.optJSONObject(0).optInt("height", 0) == 12, "jpg dims");
        check(items.optJSONObject(1).optInt("width", 0) == 14 && items.optJSONObject(1).optInt("height", 0) == 10, "png dims");
        check(items.optJSONObject(2).optInt("width", 0) == 256 && items.optJSONObject(2).optInt("height", 0) == 128, "webp dims");
        check(items.optJSONObject(3).optLong("durationMillis", 0) == 4200 && items.optJSONObject(3).optInt("width", 0) == 1920, "mp4 meta");
        picker.settled("mixed-1");
        return out;
    }

    static byte[] ftyp(String major, String... compat) {
        int size = 16 + 4 * compat.length;
        byte[] buf = new byte[size];
        buf[0] = (byte) (size >>> 24);
        buf[1] = (byte) (size >>> 16);
        buf[2] = (byte) (size >>> 8);
        buf[3] = (byte) size;
        buf[4] = 'f'; buf[5] = 't'; buf[6] = 'y'; buf[7] = 'p';
        byte[] mb = major.getBytes(StandardCharsets.US_ASCII);
        System.arraycopy(mb, 0, buf, 8, 4);
        for (int i = 0; i < compat.length; i++) {
            byte[] cb = compat[i].getBytes(StandardCharsets.US_ASCII);
            System.arraycopy(cb, 0, buf, 16 + 4 * i, 4);
        }
        return buf;
    }

    static byte[] ebmlHeader(String docType) {
        byte[] dt = docType.getBytes(StandardCharsets.US_ASCII);
        byte[] body = new byte[4 + 3 + dt.length];
        body[0] = 0x42; body[1] = (byte) 0x86; body[2] = (byte) 0x81; body[3] = 0x01;
        body[4] = 0x42; body[5] = (byte) 0x82; body[6] = (byte) (0x80 | dt.length);
        System.arraycopy(dt, 0, body, 7, dt.length);
        byte[] out = new byte[5 + body.length];
        out[0] = 0x1A; out[1] = 0x45; out[2] = (byte) 0xDF; out[3] = (byte) 0xA3;
        out[4] = (byte) (0x80 | body.length);
        System.arraycopy(body, 0, out, 5, body.length);
        return out;
    }

    static byte[] vp8xWebP(int w, int h) {
        byte[] buf = new byte[30];
        buf[0] = 'R'; buf[1] = 'I'; buf[2] = 'F'; buf[3] = 'F';
        buf[4] = 22;
        buf[8] = 'W'; buf[9] = 'E'; buf[10] = 'B'; buf[11] = 'P';
        buf[12] = 'V'; buf[13] = 'P'; buf[14] = '8'; buf[15] = 'X';
        buf[16] = 10;
        int wm1 = w - 1;
        int hm1 = h - 1;
        buf[24] = (byte) wm1;
        buf[25] = (byte) (wm1 >>> 8);
        buf[26] = (byte) (wm1 >>> 16);
        buf[27] = (byte) hm1;
        buf[28] = (byte) (hm1 >>> 8);
        buf[29] = (byte) (hm1 >>> 16);
        return buf;
    }

    static byte[] jpegSof(int w, int h) {
        return new byte[]{
                (byte) 0xFF, (byte) 0xD8,
                (byte) 0xFF, (byte) 0xC0, 0x00, 0x0B, 0x08,
                (byte) (h >>> 8), (byte) h,
                (byte) (w >>> 8), (byte) w,
                0x01, 0x01, 0x11, 0x00,
                (byte) 0xFF, (byte) 0xD9
        };
    }

    static void testContainerSniffingAndParity() {
        // Accepted video containers: MP4 video brands, QuickTime, and strict WebM (1-byte & 8-byte VINT).
        for (String brand : new String[]{"isom", "mp42", "avc1", "M4V "}) {
            byte[] data = ftyp(brand, "isom");
            check("video/mp4".equals(MediaPicker.sniffMediaType(data, data.length)), "accept MP4 brand " + brand);
        }
        byte[] qt = ftyp("qt  ", "qt  ");
        check("video/quicktime".equals(MediaPicker.sniffMediaType(qt, qt.length)), "accept QuickTime qt");
        check("video/webm".equals(MediaPicker.sniffMediaType(WEBM, WEBM.length)), "accept standard WebM");
        byte[] webm8 = new byte[]{
                0x1A, 0x45, (byte) 0xDF, (byte) 0xA3,
                0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0B,
                0x42, (byte) 0x86, (byte) 0x81, 0x01,
                0x42, (byte) 0x82, (byte) 0x84, 'w', 'e', 'b', 'm'
        };
        check("video/webm".equals(MediaPicker.sniffMediaType(webm8, webm8.length)), "accept 8-byte VINT WebM");

        // Rejected ISO-BMFF brands (HEIC/HEIF, AVIF, M4A, unknown, rejected compat brand, truncated ftyp).
        byte[] truncFtyp = ftyp("isom", "mp42");
        truncFtyp[3] = 32; // claims 32 bytes in a 20-byte buffer
        for (byte[] bad : new byte[][]{
                ftyp("heic", "mif1", "heic"),
                ftyp("mif1", "heic"),
                ftyp("avif", "mif1", "avif"),
                ftyp("M4A ", "M4A ", "isom"),
                ftyp("XXXX", "isom"),
                ftyp("isom", "heic"),
                ftyp("isom", "avif"),
                ftyp("isom", "mif1"),
                ftyp("isom", "M4A "),
                truncFtyp,
                new byte[]{0, 0, 0, 12, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'},
        }) {
            check(MediaPicker.sniffMediaType(bad, bad.length) == null, "must reject non-video ISO-BMFF header");
        }

        // Rejected EBML headers (Matroska, 4-byte stub, truncated header, missing DocType).
        for (byte[] bad : new byte[][]{
                ebmlHeader("matroska"),
                new byte[]{0x1A, 0x45, (byte) 0xDF, (byte) 0xA3},
                new byte[]{0x1A, 0x45, (byte) 0xDF, (byte) 0xA3, (byte) 0x9F, 0x42, (byte) 0x86, (byte) 0x81, 0x01, 0x42, (byte) 0x82, (byte) 0x84, 'w', 'e', 'b', 'm'},
                new byte[]{0x1A, 0x45, (byte) 0xDF, (byte) 0xA3, (byte) 0x84, 0x42, (byte) 0x86, (byte) 0x81, 0x01},
        }) {
            check(MediaPicker.sniffMediaType(bad, bad.length) == null, "must reject non-WebM or truncated EBML header");
        }
    }

    static void expectRejectedPick(String id, List<String> kinds, int maxImageDim, ProviderItem item, String label) {
        FakeResolver r = new FakeResolver();
        Uri u = Uri.content("reject/" + id);
        r.put(u, item);
        FakeBridge b = new FakeBridge(32);
        FakeHost h = new FakeHost(r);
        MediaPicker p = new MediaPicker(b, h);
        List<JSONObject> out = new ArrayList<>();
        p.start(id, pickJson("Pick", kinds, 2, 1 << 20, 2 << 20, maxImageDim), true, new Object(), out::add);
        p.onActivityResult(Activity.RESULT_OK, Intent.withData(u));
        p.resume();
        h.drain();
        check(out.size() == 1 && "failed".equals(out.get(0).optString("status")) && !out.get(0).has("media"),
                label + " must fail: " + out);
        check(b.finishMultiCalls == 0 && b.releasedIds.contains(id) && b.files.isEmpty(),
                label + " must clean up and release");
    }

    static void testRejectionsAndCleanup() {
        // 0a. Mixed ["photo", "video"] pick rejects HEIC, MIF1, AVIF, M4A, unknown ftyp, Matroska, and 4-byte EBML stub.
        expectRejectedPick("heic-mixed", List.of("photo", "video"), 0,
                ProviderItem.of("photo.heic", "image/heic", ftyp("heic", "mif1", "heic")), "HEIC in mixed pick");
        expectRejectedPick("mif1-mixed", List.of("photo", "video"), 0,
                ProviderItem.of("photo.heif", "image/heif", ftyp("mif1", "heic")), "MIF1 in mixed pick");
        expectRejectedPick("avif-mixed", List.of("photo", "video"), 0,
                ProviderItem.of("photo.avif", "image/avif", ftyp("avif", "mif1", "avif")), "AVIF in mixed pick");
        expectRejectedPick("m4a-mixed", List.of("photo", "video"), 0,
                ProviderItem.of("song.m4a", "audio/mp4", ftyp("M4A ", "M4A ", "isom")), "M4A in mixed pick");
        expectRejectedPick("unk-ftyp", List.of("photo", "video"), 0,
                ProviderItem.of("clip.mp4", "video/mp4", ftyp("XXXX", "isom")), "unknown ftyp in mixed pick");
        expectRejectedPick("mkv-mixed", List.of("photo", "video"), 0,
                ProviderItem.of("movie.mkv", "video/x-matroska", ebmlHeader("matroska")), "Matroska in mixed pick");
        expectRejectedPick("ebml-stub", List.of("photo", "video"), 0,
                ProviderItem.of("stub.webm", "video/webm", new byte[]{0x1A, 0x45, (byte) 0xDF, (byte) 0xA3}), "4-byte EBML stub");

        // 0b. With maxImageDimension == 0: truncated JPEG, chunkless WebP, corrupt PNG, and >16384 dimensions all rejected.
        expectRejectedPick("trunc-jpg", List.of("photo"), 0,
                ProviderItem.of("trunc.jpg", "image/jpeg", new byte[]{(byte) 0xFF, (byte) 0xD8, (byte) 0xFF}), "truncated 3-byte JPEG");
        expectRejectedPick("chunkless-webp", List.of("photo"), 0,
                ProviderItem.of("empty.webp", "image/webp", new byte[]{'R', 'I', 'F', 'F', 4, 0, 0, 0, 'W', 'E', 'B', 'P'}), "12-byte chunkless WebP");
        expectRejectedPick("corrupt-png", List.of("photo"), 0,
                ProviderItem.of("bad.png", "image/png", new byte[]{(byte) 0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0, 'B', 'A', 'D', '!'}), "corrupt PNG");
        expectRejectedPick("huge-webp", List.of("photo"), 0,
                ProviderItem.of("huge.webp", "image/webp", vp8xWebP(16385, 16)), "WebP > 16384 dim with maxImageDimension=0");
        expectRejectedPick("huge-jpg", List.of("photo"), 0,
                ProviderItem.of("huge.jpg", "image/jpeg", jpegSof(16385, 16)), "JPEG > 16384 dim with maxImageDimension=0");

        // 1. Disallowed kind: MP4 disguised as image/jpeg on photo-only request.
        {
            FakeResolver r = new FakeResolver();
            Uri u1 = Uri.content("ok/1"), u2 = Uri.content("bad/2");
            r.put(u1, ProviderItem.of("ok.jpg", "image/jpeg", JPG));
            r.put(u2, ProviderItem.of("spoof.jpg", "image/jpeg", MP4));
            FakeBridge b = new FakeBridge(64);
            FakeHost h = new FakeHost(r);
            MediaPicker p = new MediaPicker(b, h);
            List<JSONObject> out = new ArrayList<>();
            p.start("kind-mismatch", pickJson("Photos", List.of("photo"), 4, 1 << 20, 4 << 20, 0), true, new Object(), out::add);
            p.onActivityResult(Activity.RESULT_OK, Intent.withClip(u1, u2));
            p.resume();
            h.drain();
            check(out.size() == 1 && "failed".equals(out.get(0).optString("status")) && !out.get(0).has("media"), "disallowed kind must fail whole");
            check(b.finishMultiCalls == 0 && b.releasedIds.contains("kind-mismatch") && b.files.isEmpty(), "whole-batch cleanup required");
        }

        // 2. Non-media text bytes disguised as .jpg rejected.
        {
            FakeResolver r = new FakeResolver();
            Uri u = Uri.content("bad/text");
            r.put(u, ProviderItem.of("fake.jpg", "image/jpeg", "hello plain text document".getBytes(StandardCharsets.UTF_8)));
            FakeBridge b = new FakeBridge(64);
            FakeHost h = new FakeHost(r);
            MediaPicker p = new MediaPicker(b, h);
            List<JSONObject> out = new ArrayList<>();
            p.start("non-media", pickJson("Mixed", List.of("photo", "video"), 2, 1 << 20, 2 << 20, 0), true, new Object(), out::add);
            p.onActivityResult(Activity.RESULT_OK, Intent.withData(u));
            p.resume();
            h.drain();
            check(out.size() == 1 && "failed".equals(out.get(0).optString("status")), "non-media bytes must fail");
            check(b.finishMultiCalls == 0 && b.releasedIds.contains("non-media"), "non-media must release");
        }

        // 3. Oversized photo dimension rejected when maxImageDimension is set.
        {
            FakeResolver r = new FakeResolver();
            Uri u = Uri.content("big/png");
            r.put(u, ProviderItem.of("big.png", "image/png", BIG_PNG)); // 128x96
            FakeBridge b = new FakeBridge(64);
            FakeHost h = new FakeHost(r);
            MediaPicker p = new MediaPicker(b, h);
            List<JSONObject> out = new ArrayList<>();
            p.start("big-dim", pickJson("Small", List.of("photo"), 2, 1 << 20, 2 << 20, 64), true, new Object(), out::add);
            p.onActivityResult(Activity.RESULT_OK, Intent.withData(u));
            p.resume();
            h.drain();
            check(out.size() == 1 && "failed".equals(out.get(0).optString("status")), "oversized photo dim must fail");
            check(b.finishMultiCalls == 0 && b.releasedIds.contains("big-dim"), "oversized dim must release");
        }

        // 4. Per-item byte cap & combined byte cap (streaming and declared) clean up whole batch.
        {
            FakeResolver r = new FakeResolver();
            Uri u1 = Uri.content("cap/1"), u2 = Uri.content("cap/2");
            // Unknown cursor/afd size forces streaming-time enforcement on u2 after u1 already streamed!
            r.put(u1, new ProviderItem("a.jpg", "image/jpeg", JPG, -1, AssetFileDescriptor.UNKNOWN_LENGTH, null));
            r.put(u2, new ProviderItem("b.png", "image/png", PNG, -1, AssetFileDescriptor.UNKNOWN_LENGTH, null));
            FakeBridge b = new FakeBridge(64);
            FakeHost h = new FakeHost(r);
            MediaPicker p = new MediaPicker(b, h);
            List<JSONObject> out = new ArrayList<>();
            long totalCap = JPG.length + PNG.length - 1;
            p.start("total-cap", pickJson("Tight", List.of("photo"), 2, Math.max(JPG.length, PNG.length), totalCap, 0), true, new Object(), out::add);
            p.onActivityResult(Activity.RESULT_OK, Intent.withClip(u1, u2));
            p.resume();
            h.drain();
            check(out.size() == 1 && "failed".equals(out.get(0).optString("status")), "combined byte cap must fail");
            check(b.finishMultiCalls == 0 && b.releasedIds.contains("total-cap") && b.files.isEmpty(), "earlier streamed file must be cleaned up");
        }

        // 5. Over-count rejected before touching provider.
        {
            FakeResolver r = new FakeResolver();
            Uri u1 = Uri.content("cnt/1"), u2 = Uri.content("cnt/2");
            FakeBridge b = new FakeBridge(64);
            FakeHost h = new FakeHost(r);
            MediaPicker p = new MediaPicker(b, h);
            List<JSONObject> out = new ArrayList<>();
            p.start("over-count", pickJson("One", List.of("photo"), 1, 1 << 20, 1 << 20, 0), true, new Object(), out::add);
            p.onActivityResult(Activity.RESULT_OK, Intent.withClip(u1, u2));
            check(out.size() == 1 && "failed".equals(out.get(0).optString("status")) && r.openCalls == 0 && b.releasedIds.contains("over-count"),
                    "over-count must fail before opening provider");
        }

        // 6. Empty and cancelled picker results settle as cancelled.
        {
            FakeResolver r = new FakeResolver();
            FakeBridge b = new FakeBridge(64);
            FakeHost h = new FakeHost(r);
            MediaPicker p = new MediaPicker(b, h);
            List<JSONObject> out = new ArrayList<>();
            p.start("cancel-1", pickJson("Pick", List.of("photo"), 2, 1 << 20, 2 << 20, 0), true, new Object(), out::add);
            p.onActivityResult(Activity.RESULT_CANCELED, null);
            check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && b.releasedIds.contains("cancel-1"), "RESULT_CANCELED");

            out.clear();
            p.start("empty-1", pickJson("Pick", List.of("photo"), 2, 1 << 20, 2 << 20, 0), true, new Object(), out::add);
            p.onActivityResult(Activity.RESULT_OK, new Intent("empty"));
            check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && b.releasedIds.contains("empty-1"), "empty RESULT_OK");
        }

        // 7. Single active request, pause during COPYING, ownerLost, dispose, and stale callback fencing.
        {
            FakeResolver r = new FakeResolver();
            Uri u = Uri.content("life/1");
            r.put(u, ProviderItem.of("a.jpg", "image/jpeg", JPG));
            FakeBridge b = new FakeBridge(64);
            FakeHost h = new FakeHost(r);
            MediaPicker p = new MediaPicker(b, h);
            Object owner = new Object();
            List<JSONObject> out1 = new ArrayList<>(), out2 = new ArrayList<>();

            // Unadmitted action rejected immediately.
            p.start("unadmitted", pickJson("Pick", List.of("photo"), 2, 1 << 20, 2 << 20, 0), false, owner, out1::add);
            check(out1.size() == 1 && "cancelled".equals(out1.get(0).optString("status")) && b.releasedIds.contains("unadmitted"), "unadmitted");

            // Single active request guard + pause during COPYING cancels and fences stale worker completion.
            out1.clear();
            p.start("active-1", pickJson("Pick", List.of("photo"), 2, 1 << 20, 2 << 20, 0), true, owner, out1::add);
            p.start("active-2", pickJson("Pick", List.of("photo"), 2, 1 << 20, 2 << 20, 0), true, owner, out2::add);
            check(out2.size() == 1 && "failed".equals(out2.get(0).optString("status")) && b.releasedIds.contains("active-2"), "concurrent start must fail");

            p.onActivityResult(Activity.RESULT_OK, Intent.withData(u));
            p.resume();
            check(h.workers.size() == 1 && h.progressShown == 1, "copy scheduled");
            p.pause(); // cancels active copy!
            check(out1.size() == 1 && "cancelled".equals(out1.get(0).optString("status")) && h.progressDismissed == 1, "pause during copy cancels");
            h.drain(); // stale worker finishes after cancel -> must not deliver second callback!
            check(out1.size() == 1, "stale worker completion must be fenced");
            check(!p.onActivityResult(Activity.RESULT_OK, Intent.withData(u)), "late activityResult when IDLE must return false");

            // Dispose suppresses late callback and releases pending settlement.
            out1.clear();
            p.start("disp-1", pickJson("Pick", List.of("photo"), 2, 1 << 20, 2 << 20, 0), true, owner, out1::add);
            p.onActivityResult(Activity.RESULT_OK, Intent.withData(u));
            p.resume();
            p.dispose();
            h.drain();
            check(out1.isEmpty() && b.releasedIds.contains("disp-1"), "dispose suppresses callbacks and releases");
        }
    }

    public static void main(String[] args) {
        testIntentsAndDiscovery();
        testContainerSniffingAndParity();
        JSONObject mixed = testOrderedMixedStreaming();
        testRejectionsAndCleanup();
        System.out.println(mixed.toJson());
    }
}
`
