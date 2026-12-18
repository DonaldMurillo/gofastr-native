package android_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func parseClipboardJavaInt(t *testing.T, source, name string) int {
	t.Helper()
	re := regexp.MustCompile(`(?m)^\s*static\s+final\s+int\s+` + regexp.QuoteMeta(name) + `\s*=\s*([^;]+);`)
	match := re.FindStringSubmatch(source)
	if len(match) != 2 {
		t.Fatalf("missing Java constant %s", name)
	}
	expr := strings.TrimSpace(strings.Split(match[1], "//")[0])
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
		t.Fatalf("parse %s %q: %v", name, expr, err)
	}
	return val
}

func TestAndroidClipboardFileBoundsMatchSharedGoPolicy(t *testing.T) {
	t.Parallel()
	src, err := renderandroid.Sources.ReadFile("ClipboardAccess.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(src)
	for name, want := range map[string]int{
		"MAX_FILES":            sharing.MaxFiles,
		"MAX_FILES_BYTES":      sharing.MaxBytes,
		"MAX_FILENAME_BYTES":   200,
		"MAX_MEDIA_TYPE_BYTES": 128,
	} {
		if got := parseClipboardJavaInt(t, source, name); got != want {
			t.Errorf("ClipboardAccess.%s = %d, want %d", name, got, want)
		}
	}
}

func TestAndroidClipboardFilesHelloDowngrade(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	activityBytes, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(activityBytes)
	start := strings.Index(activity, "    private JSONObject connect(")
	end := strings.Index(activity, "    private JSONObject request(")
	if start < 0 || end <= start {
		t.Fatal("could not locate GofastrActivity.connect")
	}
	connectMethod := activity[start:end]

	dir := t.TempDir()
	source := `import java.util.*;

public class ClipboardHelloDowngradeCheck {
    static final class BluetoothLE { static final String CAPABILITY = "bluetooth-le/v1", GATT_CAPABILITY = "bluetooth-le-gatt/v1", CONNECT = "connect", SCAN = "scan"; }
    static final class MotionSensors { static final String CAPABILITY = "motion/v1"; static final String STEPS = "steps"; }
    static final class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static final class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static final class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static final class NfcReader { static final String CAPABILITY = "nfc/v1"; static final String WRITE_NDEF = "write-ndef"; }
    static final class AudioObserver { static final String CAPABILITY = "audio/v1"; static final String SELECT_ROUTE = "select-route"; }
    static final class BackgroundLocation { static final String AUTHORIZE = "authorize-background", START = "start-background", STOP = "stop-background", OBSERVE = "observe-background"; }
    static final class Passkeys { static final String CAPABILITY = "passkeys/v1"; }
    static final class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static final class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static final class Grids { static final String CAPABILITY = "grid/v1"; }
    static final class VideoPlayer { static final String CAPABILITY = "video/v1", PICTURE_IN_PICTURE = "picture-in-picture"; }
    static final class RichText { static final String CAPABILITY = "rich-text/v1"; }
    static final class PhotoLibrary { static final String CAPABILITY = "photos/v1", LIBRARY = "library", PICK_MEDIA = "pick-media"; }

    static class JSONObject extends LinkedHashMap<String, Object> {
        JSONObject() {}
        JSONObject(Map<String, ?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { Object v = get(key); return v == null ? "" : v.toString(); }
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

    final int mode;
    int attempts;
    ClipboardHelloDowngradeCheck(int mode) { this.mode = mode; }

    JSONObject command(JSONObject request) throws Exception {
        attempts++;
        JSONObject hello = request.getJSONObject("hello");
        if (mode == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if ((mode == 0 || mode == 6) && caps.has("viewport/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"viewport/v1\""));
        }
        if (mode == 1 && caps.has("lifecycle/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        }
        JSONObject ops = hello.optJSONObject("operations");
        List<?> clipOps = ops == null ? null : (List<?>) ops.get("clipboard/v1");
        if (mode == 2 && clipOps != null && (clipOps.contains("read-files") || clipOps.contains("write-files"))) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"clipboard/v1\""));
        }
        if (mode == 3 && clipOps != null && (clipOps.contains("read-files") || clipOps.contains("write-files"))) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid operations for capability \"clipboard/v1\""));
        }
        if (mode == 4 && clipOps != null && (clipOps.contains("read-files") || clipOps.contains("write-files")
                || clipOps.contains("read-image") || clipOps.contains("write-image"))) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"clipboard/v1\""));
        }
        return hello;
    }

    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    public static void main(String[] args) throws Exception {
        Map<String, String> caps = Map.of("lifecycle/v1", "available", "clipboard/v1", "available");
        List<String> fullOps = List.of("read", "write", "read-image", "write-image", "read-files", "write-files");
        Map<String, List<String>> ops = Map.of("clipboard/v1", fullOps);

        // Modern runtime accepts all six clipboard operations on attempt 1.
        ClipboardHelloDowngradeCheck modern = new ClipboardHelloDowngradeCheck(5);
        JSONObject r5 = modern.connect(caps, ops);
        check(modern.attempts == 1, "modern attempts=" + modern.attempts);
        check(fullOps.equals(r5.getJSONObject("operations").get("clipboard/v1")), "modern ops=" + r5);

        // Older runtime rejecting read-files/write-files strips only file ops, keeping text + image ops.
        List<String> imageOps = List.of("read", "write", "read-image", "write-image");
        for (int m : new int[]{2, 3}) {
            ClipboardHelloDowngradeCheck oldFiles = new ClipboardHelloDowngradeCheck(m);
            JSONObject r = oldFiles.connect(caps, ops);
            check(oldFiles.attempts == 2, "mode " + m + " attempts=" + oldFiles.attempts);
            check(imageOps.equals(r.getJSONObject("operations").get("clipboard/v1")), "mode " + m + " ops=" + r);
        }

        // Read-files-only advertisement (when TransferProvider is unavailable) also strips cleanly.
        ClipboardHelloDowngradeCheck readOnlyFiles = new ClipboardHelloDowngradeCheck(2);
        JSONObject rReadOnly = readOnlyFiles.connect(caps, Map.of("clipboard/v1", List.of("read", "write", "read-image", "write-image", "read-files")));
        check(readOnlyFiles.attempts == 2, "read-only attempts=" + readOnlyFiles.attempts);
        check(imageOps.equals(rReadOnly.getJSONObject("operations").get("clipboard/v1")), "read-only ops=" + rReadOnly);

        // Even older runtime rejecting image ops too steps down cleanly to read/write.
        ClipboardHelloDowngradeCheck textOnly = new ClipboardHelloDowngradeCheck(4);
        JSONObject r4 = textOnly.connect(caps, ops);
        check(textOnly.attempts == 3, "mode 4 attempts=" + textOnly.attempts);
        check(List.of("read", "write").equals(r4.getJSONObject("operations").get("clipboard/v1")), "mode 4 ops=" + r4);

        // Pre-lifecycle runtime downgrades clipboard/v1 to read/write.
        ClipboardHelloDowngradeCheck preLifecycle = new ClipboardHelloDowngradeCheck(1);
        JSONObject r1 = preLifecycle.connect(caps, ops);
        check(preLifecycle.attempts == 2, "mode 1 attempts=" + preLifecycle.attempts);
        check(List.of("read", "write").equals(r1.getJSONObject("operations").get("clipboard/v1")), "mode 1 ops=" + r1);

        // Pre-operations runtime strips operations map completely.
        ClipboardHelloDowngradeCheck legacy = new ClipboardHelloDowngradeCheck(0);
        JSONObject r0 = legacy.connect(caps, ops);
        check(legacy.attempts == 2, "mode 0 attempts=" + legacy.attempts);
        check(!r0.has("operations") && "available".equals(r0.getJSONObject("capabilities").get("clipboard/v1")), "mode 0=" + r0);

        // Both legacy hello paths retain clipboard support when viewport/v1 is rejected.
        Map<String, String> withViewport = Map.of("navigation/v1", "available", "clipboard/v1", "available", "viewport/v1", "available");
        for (int m : new int[]{0, 5, 6}) {
            ClipboardHelloDowngradeCheck peer = new ClipboardHelloDowngradeCheck(m);
            JSONObject reply = peer.connect(withViewport, ops);
            JSONObject accepted = reply.getJSONObject("capabilities");
            check(!reply.has("error") && peer.attempts == (m == 5 ? 1 : 2), "viewport hello mode " + m + ": " + reply);
            check(accepted.has("viewport/v1") == (m == 5) && accepted.has("clipboard/v1"), "viewport contract " + accepted);
        }
    }
` + connectMethod + "\n}\n"

	srcPath := filepath.Join(dir, "ClipboardHelloDowngradeCheck.java")
	if err := os.WriteFile(srcPath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes, srcPath).CombinedOutput(); err != nil {
		t.Fatalf("javac hello downgrade check: %v\n%s", err, out)
	}
	if out, err := exec.Command(java, "-Dfile.encoding=UTF-8", "-cp", classes, "ClipboardHelloDowngradeCheck").CombinedOutput(); err != nil {
		t.Fatalf("java hello downgrade check: %v\n%s", err, out)
	}
}

func TestAndroidClipboardFilesOnJVMAndGoWireRoundTrip(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	dir := t.TempDir()
	javaFiles := map[string]string{
		"dev/gofastr/nativeui/ClipboardFilesCheck.java": androidClipboardFilesCheckJava,
		"dev/gofastr/nativeui/Services.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public final class Services {
    public static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}`,
		"android/os/Build.java": `package android.os;
public final class Build {
    public static final class VERSION {
        public static int SDK_INT = 34;
    }
}`,
		"android/os/ParcelFileDescriptor.java": `package android.os;
import java.io.*;
public class ParcelFileDescriptor implements Closeable {
    public static final int MODE_READ_ONLY = 1;
    public static final int MODE_CREATE = 2;
    public static final int MODE_READ_WRITE = 4;
    public static final int MODE_TRUNCATE = 8;
    public final File file;
    public final int mode;
    ParcelFileDescriptor(File file, int mode) { this.file = file; this.mode = mode; }
    public static ParcelFileDescriptor open(File file, int mode) throws FileNotFoundException {
        if ((mode & MODE_READ_ONLY) != 0 && !file.exists()) throw new FileNotFoundException(file.getName());
        return new ParcelFileDescriptor(file, mode);
    }
    @Override public void close() {}
}`,
		"android/content/Intent.java": `package android.content;
public class Intent {
    public static final int FLAG_GRANT_READ_URI_PERMISSION = 1;
}`,
		"android/content/ContentValues.java": `package android.content;
public class ContentValues {}`,
		"android/content/pm/ProviderInfo.java": `package android.content.pm;
public class ProviderInfo {
    public String packageName;
    public String name;
    public boolean exported;
    public boolean grantUriPermissions;
}`,
		"android/content/pm/PackageManager.java": `package android.content.pm;
import java.util.*;
public class PackageManager {
    public final Map<String, ProviderInfo> providers = new HashMap<>();
    public ProviderInfo resolveContentProvider(String authority, int flags) {
        return providers.get(authority);
    }
}`,
		"android/net/Uri.java": `package android.net;
import java.net.URLDecoder;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.*;
public class Uri {
    private final String scheme;
    private final String authority;
    private final List<String> segments;
    private final String raw;

    public Uri(String scheme, String authority, List<String> segments) {
        this.scheme = scheme;
        this.authority = authority == null ? "" : authority;
        this.segments = List.copyOf(segments);
        StringBuilder sb = new StringBuilder();
        sb.append(scheme).append("://").append(this.authority);
        for (String s : this.segments) {
            sb.append('/').append(URLEncoder.encode(s, StandardCharsets.UTF_8).replace("+", "%20"));
        }
        this.raw = sb.toString();
    }

    public static Uri content(String authority, String... segments) {
        return new Uri("content", authority, Arrays.asList(segments));
    }

    public static Uri file(String path) {
        List<String> parts = new ArrayList<>();
        for (String p : path.split("/")) if (!p.isEmpty()) parts.add(p);
        return new Uri("file", "", parts);
    }

    public static Uri parse(String raw) {
        int sep = raw.indexOf("://");
        String scheme = raw.substring(0, sep);
        String rest = raw.substring(sep + 3);
        int slash = rest.indexOf('/');
        String auth = slash >= 0 ? rest.substring(0, slash) : rest;
        String path = slash >= 0 ? rest.substring(slash + 1) : "";
        List<String> parts = new ArrayList<>();
        if (!path.isEmpty()) {
            for (String p : path.split("/")) {
                parts.add(URLDecoder.decode(p, StandardCharsets.UTF_8));
            }
        }
        return new Uri(scheme, auth, parts);
    }

    public String getScheme() { return scheme; }
    public String getAuthority() { return authority; }
    public List<String> getPathSegments() { return segments; }
    public String getLastPathSegment() { return segments.isEmpty() ? null : segments.get(segments.size() - 1); }
    @Override public String toString() { return raw; }
    @Override public boolean equals(Object o) { return o instanceof Uri && raw.equals(((Uri) o).raw); }
    @Override public int hashCode() { return raw.hashCode(); }

    public static final class Builder {
        private String scheme, authority;
        private final List<String> segments = new ArrayList<>();
        public Builder scheme(String s) { this.scheme = s; return this; }
        public Builder authority(String a) { this.authority = a; return this; }
        public Builder appendPath(String seg) { this.segments.add(seg); return this; }
        public Uri build() { return new Uri(scheme, authority, segments); }
    }
}`,
		"android/database/Cursor.java": `package android.database;
public interface Cursor extends AutoCloseable {
    boolean moveToFirst();
    int getColumnIndex(String columnName);
    boolean isNull(int columnIndex);
    String getString(int columnIndex);
    long getLong(int columnIndex);
    @Override void close();
}`,
		"android/database/MatrixCursor.java": `package android.database;
import java.util.*;
public class MatrixCursor implements Cursor {
    private final String[] columns;
    private final List<Object[]> rows = new ArrayList<>();
    private int index = -1;
    public MatrixCursor(String[] columns) { this.columns = columns; }
    public void addRow(Object[] values) { rows.add(values); }
    @Override public boolean moveToFirst() { index = rows.isEmpty() ? -1 : 0; return index == 0; }
    @Override public int getColumnIndex(String columnName) {
        for (int i = 0; i < columns.length; i++) {
            if (columns[i] != null && columns[i].equals(columnName)) return i;
        }
        return -1;
    }
    @Override public boolean isNull(int c) { return rows.get(index)[c] == null; }
    @Override public String getString(int c) { Object v = rows.get(index)[c]; return v == null ? null : v.toString(); }
    @Override public long getLong(int c) { Object v = rows.get(index)[c]; return v instanceof Number ? ((Number) v).longValue() : 0L; }
    @Override public void close() {}
}`,
		"android/provider/OpenableColumns.java": `package android.provider;
public interface OpenableColumns {
    String DISPLAY_NAME = "_display_name";
    String SIZE = "_size";
}`,
		"android/webkit/MimeTypeMap.java": `package android.webkit;
import java.util.*;
public class MimeTypeMap {
    private static final MimeTypeMap SINGLETON = new MimeTypeMap();
    private static final Map<String, String> EXT = Map.of(
        "txt", "text/plain",
        "pdf", "application/pdf",
        "json", "application/json",
        "png", "image/png",
        "jpg", "image/jpeg"
    );
    public static MimeTypeMap getSingleton() { return SINGLETON; }
    public static String getFileExtensionFromUrl(String url) {
        if (url == null) return "";
        int dot = url.lastIndexOf('.');
        int slash = url.lastIndexOf('/');
        if (dot <= slash || dot < 0 || dot == url.length() - 1) return "";
        String ext = url.substring(dot + 1);
        for (int i = 0; i < ext.length(); i++) {
            char c = ext.charAt(i);
            if (!Character.isLetterOrDigit(c)) return "";
        }
        return ext;
    }
    public String getMimeTypeFromExtension(String ext) { return EXT.get(ext); }
}`,
		"android/content/ContentProvider.java": `package android.content;
import android.database.Cursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import java.io.FileNotFoundException;
public abstract class ContentProvider {
    private Context attachedContext;
    public void attachContext(Context context) { this.attachedContext = context; }
    public Context getContext() { return attachedContext; }
    public abstract boolean onCreate();
    public abstract String getType(Uri uri);
    public String[] getStreamTypes(Uri uri, String mimeTypeFilter) { return null; }
    public abstract Cursor query(Uri uri, String[] projection, String selection, String[] args, String order);
    public abstract ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException;
    public abstract Uri insert(Uri uri, ContentValues values);
    public abstract int update(Uri uri, ContentValues values, String where, String[] args);
    public abstract int delete(Uri uri, String where, String[] args);
}`,
		"android/content/ClipDescription.java": `package android.content;
public class ClipDescription {
    public static final String MIMETYPE_TEXT_PLAIN = "text/plain";
    private final String[] mimeTypes;
    public ClipDescription(String[] mimeTypes) { this.mimeTypes = mimeTypes == null ? new String[0] : mimeTypes.clone(); }
    public int getMimeTypeCount() { return mimeTypes.length; }
    public String getMimeType(int index) { return mimeTypes[index]; }
    public boolean hasMimeType(String type) {
        for (String candidate : mimeTypes) {
            if (candidate.equals(type)) return true;
            if (type.endsWith("/*") && candidate.startsWith(type.substring(0, type.length() - 1))) return true;
        }
        return false;
    }
}`,
		"android/content/ClipData.java": `package android.content;
import android.net.Uri;
import java.util.*;
public class ClipData {
    private final ClipDescription description;
    private final List<Item> items = new ArrayList<>();
    public ClipData(CharSequence label, String[] mimeTypes, Item item) {
        this.description = new ClipDescription(mimeTypes);
        if (item != null) this.items.add(item);
    }
    public ClipData(String[] mimeTypes, Item... items) {
        this.description = new ClipDescription(mimeTypes);
        this.items.addAll(Arrays.asList(items));
    }
    public static ClipData newPlainText(CharSequence label, CharSequence text) {
        return new ClipData(label, new String[]{ClipDescription.MIMETYPE_TEXT_PLAIN}, new Item(text));
    }
    public static ClipData newUri(ContentResolver resolver, CharSequence label, Uri uri) {
        String type = resolver.getType(uri);
        String[] types = type == null ? new String[]{"text/uri-list"} : new String[]{type};
        return new ClipData(label, types, new Item(uri));
    }
    public void addItem(Item item) { items.add(item); }
    public ClipDescription getDescription() { return description; }
    public int getItemCount() { return items.size(); }
    public Item getItemAt(int index) { return items.get(index); }

    public static class Item {
        private final CharSequence text;
        private final Uri uri;
        private final Intent intent;
        public Item(CharSequence text) { this(text, null, null); }
        public Item(Uri uri) { this(null, null, uri); }
        public Item(Intent intent) { this(null, intent, null); }
        public Item(CharSequence text, Intent intent, Uri uri) { this.text = text; this.intent = intent; this.uri = uri; }
        public CharSequence getText() { return text; }
        public Uri getUri() { return uri; }
        public Intent getIntent() { return intent; }
    }
}`,
		"android/content/ClipboardManager.java": `package android.content;
public class ClipboardManager {
    public int reads, writes, clears;
    public ClipData clip;
    public Runnable onRead = () -> {};
    public Runnable onWrite = () -> {};
    public ClipData getPrimaryClip() { reads++; onRead.run(); return clip; }
    public void setPrimaryClip(ClipData clip) { onWrite.run(); writes++; this.clip = clip; }
    public void clearPrimaryClip() { clears++; clip = null; }
}`,
		"android/content/ContentResolver.java": `package android.content;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;
import java.io.*;
import java.util.*;
import java.util.function.Supplier;
public class ContentResolver {
    public static final String SCHEME_CONTENT = "content";
    public ContentProvider localProvider;
    public String localAuthority;
    public final Map<Uri, String> types = new HashMap<>();
    public final Map<Uri, String> names = new HashMap<>();
    public final Set<Uri> ignoresProjection = new HashSet<>();
    public final Map<Uri, Long> reportedSizes = new HashMap<>();
    public final Map<Uri, Supplier<Cursor>> cursors = new HashMap<>();
    public final Map<Uri, Supplier<InputStream>> streams = new HashMap<>();
    public final Map<Uri, RuntimeException> typeErrors = new HashMap<>();
    public final Map<Uri, RuntimeException> queryErrors = new HashMap<>();
    public final Map<Uri, RuntimeException> openErrors = new HashMap<>();
    public int typeQueries, metadataQueries, streamOpens;
    public Runnable onTypeQuery = () -> {};
    public Runnable onOpenStream = () -> {};

    public String getType(Uri uri) {
        typeQueries++;
        onTypeQuery.run();
        if (typeErrors.containsKey(uri)) throw typeErrors.get(uri);
        if (types.containsKey(uri)) return types.get(uri);
        if (localProvider != null && localAuthority != null && localAuthority.equals(uri.getAuthority())) {
            return localProvider.getType(uri);
        }
        return null;
    }

    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String sort) {
        metadataQueries++;
        if (queryErrors.containsKey(uri)) throw queryErrors.get(uri);
        if (cursors.containsKey(uri)) return cursors.get(uri).get();
        if (names.containsKey(uri) || reportedSizes.containsKey(uri)) {
            String[] cols = ignoresProjection.contains(uri)
                ? new String[]{"_id", OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE}
                : projection == null ? new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE} : projection;
            MatrixCursor cursor = new MatrixCursor(cols);
            Object[] row = new Object[cols.length];
            for (int i = 0; i < cols.length; i++) {
                if ("_id".equals(cols[i])) row[i] = 42;
                if (OpenableColumns.DISPLAY_NAME.equals(cols[i])) row[i] = names.get(uri);
                if (OpenableColumns.SIZE.equals(cols[i])) row[i] = reportedSizes.get(uri);
            }
            cursor.addRow(row);
            return cursor;
        }
        if (localProvider != null && localAuthority != null && localAuthority.equals(uri.getAuthority())) {
            return localProvider.query(uri, projection, selection, args, sort);
        }
        return null;
    }

    public InputStream openInputStream(Uri uri) throws FileNotFoundException {
        streamOpens++;
        onOpenStream.run();
        if (openErrors.containsKey(uri)) throw openErrors.get(uri);
        if (streams.containsKey(uri)) return streams.get(uri).get();
        if (localProvider != null && localAuthority != null && localAuthority.equals(uri.getAuthority())) {
            ParcelFileDescriptor pfd = localProvider.openFile(uri, "r");
            return new FileInputStream(pfd.file);
        }
        return null;
    }
}`,
		"android/content/Context.java": `package android.content;
import android.content.pm.PackageManager;
import android.net.Uri;
import java.io.File;
import java.util.*;
public class Context {
    public ClipboardManager manager;
    public ContentResolver resolver;
    public PackageManager packageManager;
    public File cacheDir;
    public String packageName = "dev.test";
    public final List<Uri> revokedUris = new ArrayList<>();
    public <T> T getSystemService(Class<T> type) { return type.cast(manager); }
    public ContentResolver getContentResolver() { return resolver; }
    public PackageManager getPackageManager() { return packageManager; }
    public File getCacheDir() { return cacheDir; }
    public String getPackageName() { return packageName; }
    public void revokeUriPermission(Uri uri, int flags) { revokedUris.add(uri); }
}`,
		"android/graphics/Bitmap.java": `package android.graphics;
import java.io.OutputStream;
public class Bitmap {
    public enum CompressFormat { PNG }
    public int getWidth() { return 1; }
    public int getHeight() { return 1; }
    public void recycle() {}
    public boolean compress(CompressFormat format, int quality, OutputStream out) { return false; }
}`,
		"android/graphics/BitmapFactory.java": `package android.graphics;
public class BitmapFactory {
    public static class Options {
        public boolean inJustDecodeBounds;
        public int outWidth, outHeight;
    }
    public static Bitmap decodeByteArray(byte[] data, int off, int len, Options opts) { return null; }
    public static Bitmap decodeByteArray(byte[] data, int off, int len) { return null; }
}`,
		"android/util/Base64.java": `package android.util;
public final class Base64 {
    public static final int NO_WRAP = 2;
    public static byte[] decode(String str, int flags) { return java.util.Base64.getDecoder().decode(str); }
    public static String encodeToString(byte[] input, int flags) { return java.util.Base64.getEncoder().encodeToString(input); }
}`,
		"org/json/JSONException.java": `package org.json;
public class JSONException extends Exception {
    public JSONException(String message) { super(message); }
}`,
		"org/json/JSONObject.java": `package org.json;
import java.util.*;
public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(Map<String, ?> values) { fields.putAll(values); }
    public JSONObject(String raw) throws JSONException {
        JSONObject parsed = (JSONObject) new Parser(raw).parseValue();
        fields.putAll(parsed.fields);
    }
    public JSONObject put(String key, Object value) { fields.put(key, value); return this; }
    public boolean has(String key) { return fields.containsKey(key); }
    public Object opt(String key) { return fields.get(key); }
    public String optString(String key) { Object v = fields.get(key); return v instanceof String ? (String) v : ""; }
    public JSONObject optJSONObject(String key) { Object v = fields.get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
    public JSONArray optJSONArray(String key) { Object v = fields.get(key); return v instanceof JSONArray ? (JSONArray) v : null; }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    @Override public String toString() {
        StringJoiner j = new StringJoiner(",", "{", "}");
        fields.forEach((k, v) -> j.add(encode(k) + ":" + encode(v)));
        return j.toString();
    }
    static String encode(Object value) {
        if (value == null) return "null";
        if (!(value instanceof String)) return value.toString();
        String s = (String) value;
        StringBuilder out = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '\\') out.append("\\\\");
            else if (c == '"') out.append("\\\"");
            else if (c == '\n') out.append("\\n");
            else if (c == '\t') out.append("\\t");
            else if (c == '\r') out.append("\\r");
            else if (c < 0x20) out.append(String.format("\\u%04x", (int) c));
            else out.append(c);
        }
        return out.append('"').toString();
    }
    static final class Parser {
        final String s;
        int i;
        Parser(String s) { this.s = s; }
        void ws() { while (i < s.length() && Character.isWhitespace(s.charAt(i))) i++; }
        Object parseValue() throws JSONException {
            ws();
            if (i >= s.length()) throw new JSONException("eof");
            char c = s.charAt(i);
            if (c == '{') return parseObject();
            if (c == '[') return parseArray();
            if (c == '"') return parseString();
            if (s.startsWith("null", i)) { i += 4; return null; }
            if (s.startsWith("true", i)) { i += 4; return Boolean.TRUE; }
            if (s.startsWith("false", i)) { i += 5; return Boolean.FALSE; }
            throw new JSONException("unexpected char at " + i);
        }
        JSONObject parseObject() throws JSONException {
            i++; ws();
            JSONObject obj = new JSONObject();
            if (i < s.length() && s.charAt(i) == '}') { i++; return obj; }
            for (;;) {
                ws();
                String key = parseString();
                ws();
                if (i >= s.length() || s.charAt(i++) != ':') throw new JSONException("expected :");
                obj.put(key, parseValue());
                ws();
                if (i >= s.length()) throw new JSONException("unterminated object");
                char sep = s.charAt(i++);
                if (sep == '}') return obj;
                if (sep != ',') throw new JSONException("expected , or }");
            }
        }
        JSONArray parseArray() throws JSONException {
            i++; ws();
            JSONArray arr = new JSONArray();
            if (i < s.length() && s.charAt(i) == ']') { i++; return arr; }
            for (;;) {
                arr.put(parseValue());
                ws();
                if (i >= s.length()) throw new JSONException("unterminated array");
                char sep = s.charAt(i++);
                if (sep == ']') return arr;
                if (sep != ',') throw new JSONException("expected , or ]");
            }
        }
        String parseString() throws JSONException {
            if (i >= s.length() || s.charAt(i++) != '"') throw new JSONException("expected string");
            StringBuilder out = new StringBuilder();
            while (i < s.length()) {
                char c = s.charAt(i++);
                if (c == '"') return out.toString();
                if (c == '\\') {
                    char e = s.charAt(i++);
                    if (e == '"' || e == '\\' || e == '/') out.append(e);
                    else if (e == 'n') out.append('\n');
                    else if (e == 'r') out.append('\r');
                    else if (e == 't') out.append('\t');
                    else if (e == 'u') {
                        out.append((char) Integer.parseInt(s.substring(i, i + 4), 16));
                        i += 4;
                    } else throw new JSONException("bad escape");
                } else {
                    out.append(c);
                }
            }
            throw new JSONException("unterminated string");
        }
    }
}`,
		"org/json/JSONArray.java": `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> values = new ArrayList<>();
    public JSONArray put(Object value) { values.add(value); return this; }
    public int length() { return values.size(); }
    public JSONObject optJSONObject(int index) {
        Object v = index >= 0 && index < values.size() ? values.get(index) : null;
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    @Override public String toString() {
        StringJoiner j = new StringJoiner(",", "[", "]");
        values.forEach(v -> j.add(JSONObject.encode(v)));
        return j.toString();
    }
}`,
	}

	for _, name := range []string{"ClipboardAccess.java", "ClipboardText.java", "Bounded.java", "JSON.java", "TransferProvider.java"} {
		data, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		javaFiles["dev/gofastr/nativeui/"+name] = string(data)
	}

	var sources []string
	for rel, body := range javaFiles {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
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
		t.Fatalf("javac clipboard files suite: %v\n%s", err, out)
	}

	// Build Go-encoded write-files requests to test true Go -> Java -> Go wire parity.
	binary := make([]byte, 256)
	for i := range binary {
		binary[i] = byte(i)
	}
	roundTripDocs := []files.Document{
		{Name: "résumé.txt", MediaType: "text/plain", Data: []byte("héllo from Go\nline 2")},
		{Name: "report.pdf", MediaType: "application/pdf", Data: append([]byte("%PDF-1.7\n"), binary...)},
	}
	roundTripWrite := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: roundTripDocs}
	if err := roundTripWrite.Validate(); err != nil {
		t.Fatalf("round-trip write request failed Go validation: %v", err)
	}

	quotedMediaDocs := []files.Document{
		{Name: "quoted.txt", MediaType: `text/plain; note="a;b"`, Data: []byte("quoted semicolon value")},
	}
	quotedWrite := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: quotedMediaDocs}
	if err := quotedWrite.Validate(); err != nil {
		t.Fatalf("quoted media-type write request failed Go validation: %v", err)
	}

	unicodeBlankNames := []string{"\u00A0", "\u2003", "\u3000"}
	unicodeBlankWrites := make([]sharing.Clipboard, 0, len(unicodeBlankNames))
	for _, blankName := range unicodeBlankNames {
		req := sharing.Clipboard{
			Operation: sharing.ClipboardWriteFiles,
			Files:     []files.Document{{Name: blankName, MediaType: "text/plain", Data: []byte("x")}},
		}
		if err := req.Validate(); err == nil {
			t.Fatalf("Go sharing contract unexpectedly accepted Unicode-whitespace-only name %q", blankName)
		}
		unicodeBlankWrites = append(unicodeBlankWrites, req)
	}

	wireEnvelope, err := json.Marshal(struct {
		RoundTrip          sharing.Clipboard   `json:"roundTrip"`
		QuotedMediaType    sharing.Clipboard   `json:"quotedMediaType"`
		UnicodeBlankWrites []sharing.Clipboard `json:"unicodeBlankWrites"`
	}{
		RoundTrip:          roundTripWrite,
		QuotedMediaType:    quotedWrite,
		UnicodeBlankWrites: unicodeBlankWrites,
	})
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(java, "-Dfile.encoding=UTF-8", "-cp", classes, "dev.gofastr.nativeui.ClipboardFilesCheck")
	cmd.Stdin = bytes.NewReader(wireEnvelope)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		t.Fatalf("ClipboardFilesCheck failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr.String())
	}

	lines := strings.Split(strings.TrimSpace(string(stdout)), "\n")
	if len(lines) != 8 {
		t.Fatalf("expected 8 wire JSON outputs, got %d:\n%s", len(lines), stdout)
	}

	var writeResult, readResult nativeui.ServiceResult
	if err := json.Unmarshal([]byte(lines[0]), &writeResult); err != nil {
		t.Fatalf("unmarshal write-files result: %v\n%s", err, lines[0])
	}
	if writeResult.Status != nativeui.EffectCompleted || writeResult.Clipboard != nil {
		t.Fatalf("unexpected write-files result: %+v", writeResult)
	}
	if err := json.Unmarshal([]byte(lines[1]), &readResult); err != nil {
		t.Fatalf("unmarshal read-files result: %v\n%s", err, lines[1])
	}
	if readResult.Status != nativeui.EffectCompleted || readResult.Clipboard == nil {
		t.Fatalf("unexpected read-files result: %+v", readResult)
	}
	if err := (sharing.Clipboard{Operation: sharing.ClipboardReadFiles}).Accept(*readResult.Clipboard); err != nil {
		t.Fatalf("Go sharing contract rejected Java read-files output: %v", err)
	}
	if !reflect.DeepEqual(readResult.Clipboard.Files, roundTripDocs) {
		t.Fatalf("round-trip documents differed:\ngot:  %+v\nwant: %+v", readResult.Clipboard.Files, roundTripDocs)
	}

	// Verify quoted-string media type round-trip (text/plain; note="a;b").
	var quotedWriteResult, quotedReadResult nativeui.ServiceResult
	if err := json.Unmarshal([]byte(lines[2]), &quotedWriteResult); err != nil {
		t.Fatalf("unmarshal quoted mediaType write result: %v\n%s", err, lines[2])
	}
	if quotedWriteResult.Status != nativeui.EffectCompleted || quotedWriteResult.Clipboard != nil {
		t.Fatalf("unexpected quoted mediaType write result: %+v", quotedWriteResult)
	}
	if err := json.Unmarshal([]byte(lines[3]), &quotedReadResult); err != nil {
		t.Fatalf("unmarshal quoted mediaType read result: %v\n%s", err, lines[3])
	}
	if quotedReadResult.Status != nativeui.EffectCompleted || quotedReadResult.Clipboard == nil {
		t.Fatalf("unexpected quoted mediaType read result: %+v", quotedReadResult)
	}
	if err := (sharing.Clipboard{Operation: sharing.ClipboardReadFiles}).Accept(*quotedReadResult.Clipboard); err != nil {
		t.Fatalf("Go sharing contract rejected Java quoted mediaType read-files output: %v", err)
	}
	wantQuotedRead := []files.Document{
		{Name: "quoted.txt", MediaType: "text/plain", Data: []byte("quoted semicolon value")},
	}
	if !reflect.DeepEqual(quotedReadResult.Clipboard.Files, wantQuotedRead) {
		t.Fatalf("quoted mediaType round-trip documents differed:\ngot:  %+v\nwant: %+v", quotedReadResult.Clipboard.Files, wantQuotedRead)
	}

	// Verify Unicode-whitespace-only display names sanitize to Go-acceptable fallbacks ("file-1".."file-3").
	var unicodeReadResult nativeui.ServiceResult
	if err := json.Unmarshal([]byte(lines[4]), &unicodeReadResult); err != nil {
		t.Fatalf("unmarshal unicode whitespace read result: %v\n%s", err, lines[4])
	}
	if unicodeReadResult.Status != nativeui.EffectCompleted || unicodeReadResult.Clipboard == nil {
		t.Fatalf("unexpected unicode whitespace read result: %+v", unicodeReadResult)
	}
	if err := (sharing.Clipboard{Operation: sharing.ClipboardReadFiles}).Accept(*unicodeReadResult.Clipboard); err != nil {
		t.Fatalf("Go sharing contract rejected sanitized unicode whitespace read-files output: %v", err)
	}
	wantUnicodeRead := []files.Document{
		{Name: "file-1", MediaType: "text/plain", Data: []byte("nbsp")},
		{Name: "file-2", MediaType: "text/plain", Data: []byte("emsp")},
		{Name: "file-3", MediaType: "text/plain", Data: []byte("ideo")},
	}
	if !reflect.DeepEqual(unicodeReadResult.Clipboard.Files, wantUnicodeRead) {
		t.Fatalf("unicode whitespace read-files documents differed:\ngot:  %+v\nwant: %+v", unicodeReadResult.Clipboard.Files, wantUnicodeRead)
	}

	// Verify Java rejects Go-encoded Unicode-whitespace-only write-files requests identically to Go.
	for i, blankName := range unicodeBlankNames {
		var blankWriteResult nativeui.ServiceResult
		if err := json.Unmarshal([]byte(lines[5+i]), &blankWriteResult); err != nil {
			t.Fatalf("unmarshal unicode blank write result %d (%q): %v\n%s", i, blankName, err, lines[5+i])
		}
		if blankWriteResult.Status != nativeui.EffectFailed || blankWriteResult.Clipboard != nil {
			t.Fatalf("expected failed for Unicode-whitespace-only name %q, got %+v", blankName, blankWriteResult)
		}
	}

	// Verify full end-to-end settlement against nativeui.Runtime using the android renderer profile.
	verifyAndroidRuntimeClipboardFilesSettlement(t, roundTripDocs, writeResult, readResult)
}

func verifyAndroidRuntimeClipboardFilesSettlement(t *testing.T, docs []files.Document, writeOutcome, readOutcome nativeui.ServiceResult) {
	t.Helper()
	var settledWrite, settledRead nativeui.ServiceResult
	app, err := nativeui.New("/clip", nativeui.Route{
		Path: "/clip",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Clipboard",
				Text:  "Files",
				Actions: []nativeui.Action{
					{ID: "copy", Label: "Copy files"},
					{ID: "paste", Label: "Paste files"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"copy": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:        "copy",
					Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: docs},
				}}, nil
			},
			"paste": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:        "paste",
					Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles},
				}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"copy": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				settledWrite = outcome
				return nativeui.Result{}, nil
			},
			"paste": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				settledRead = outcome
				return nativeui.Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	send := func(cmd nativeui.Command) nativeui.Reply {
		t.Helper()
		cmd.Version = nativeui.ProtocolVersion
		raw, err := json.Marshal(cmd)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := runtime.CommandJSON(t.Context(), string(raw))
		if err != nil {
			t.Fatal(err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(resp), &reply); err != nil || reply.Error != nil {
			t.Fatalf("%s failed: %v, reply=%s", cmd.Kind, err, resp)
		}
		return reply
	}

	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityClipboard:  nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{
			nativeui.CapabilityClipboard: {
				sharing.ClipboardRead, sharing.ClipboardWrite,
				sharing.ClipboardReadImage, sharing.ClipboardWriteImage,
				sharing.ClipboardReadFiles, sharing.ClipboardWriteFiles,
			},
		},
	}})
	open := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/clip"})

	// Run copy (write-files)
	copyAct := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: open.Instance, RequestID: "req-copy", Action: "copy"}
	send(copyAct)
	copyAct.Kind = "complete"
	copyIssued := send(copyAct)
	if copyIssued.ServiceID == "" || copyIssued.Response.Service == nil || copyIssued.Response.Service.Clipboard == nil {
		t.Fatalf("write-files not admitted: %+v", copyIssued)
	}
	copyRes := nativeui.Command{
		Kind: "service-result", Connection: hello.Connection, Instance: open.Instance,
		RequestID: "res-copy", ServiceID: copyIssued.ServiceID, ServiceResult: &writeOutcome,
	}
	send(copyRes)
	copyRes.Kind = "complete"
	send(copyRes)
	if settledWrite.Status != nativeui.EffectCompleted {
		t.Fatalf("settled write status = %q", settledWrite.Status)
	}

	// Run paste (read-files)
	pasteAct := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: open.Instance, RequestID: "req-paste", Action: "paste"}
	send(pasteAct)
	pasteAct.Kind = "complete"
	pasteIssued := send(pasteAct)
	if pasteIssued.ServiceID == "" || pasteIssued.Response.Service == nil || pasteIssued.Response.Service.Clipboard == nil {
		t.Fatalf("read-files not admitted: %+v", pasteIssued)
	}
	pasteRes := nativeui.Command{
		Kind: "service-result", Connection: hello.Connection, Instance: open.Instance,
		RequestID: "res-paste", ServiceID: pasteIssued.ServiceID, ServiceResult: &readOutcome,
	}
	send(pasteRes)
	pasteRes.Kind = "complete"
	send(pasteRes)
	if settledRead.Status != nativeui.EffectCompleted || settledRead.Clipboard == nil || !reflect.DeepEqual(settledRead.Clipboard.Files, docs) {
		t.Fatalf("settled read mismatch: %+v", settledRead)
	}
}

const androidClipboardFilesCheckJava = `package dev.gofastr.nativeui;

import android.content.*;
import android.content.pm.PackageManager;
import android.content.pm.ProviderInfo;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.Build;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;
import android.util.Base64;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.*;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;

public class ClipboardFilesCheck {
    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static Context createContext(File cacheDir, boolean withManager, boolean withResolver, boolean withProvider) {
        Context ctx = new Context();
        ctx.cacheDir = cacheDir;
        ctx.packageName = "dev.test";
        ctx.manager = withManager ? new ClipboardManager() : null;
        if (withResolver) {
            ContentResolver resolver = new ContentResolver();
            if (withProvider) {
                TransferProvider provider = new TransferProvider();
                provider.attachContext(ctx);
                provider.onCreate();
                resolver.localProvider = provider;
                resolver.localAuthority = "dev.test.transfers";
            }
            ctx.resolver = resolver;
        }
        PackageManager pm = new PackageManager();
        if (withProvider) {
            ProviderInfo info = new ProviderInfo();
            info.packageName = "dev.test";
            info.name = TransferProvider.class.getName();
            info.exported = false;
            info.grantUriPermissions = true;
            pm.providers.put("dev.test.transfers", info);
        }
        ctx.packageManager = pm;
        return ctx;
    }

    private static JSONObject performSync(ClipboardAccess clipboard, JSONObject request, ClipboardAccess.Owner owner) {
        JSONObject[] box = new JSONObject[1];
        clipboard.perform(request, owner, value -> {
            check(box[0] == null, "callback fired more than once");
            box[0] = value;
        });
        check(box[0] != null, "callback did not fire");
        return box[0];
    }

    private static JSONObject doc(String name, String mediaType, byte[] data) {
        return JSON.object("name", name, "mediaType", mediaType, "data", Base64.encodeToString(data, Base64.NO_WRAP));
    }

    private static JSONObject writeReq(JSONObject... docs) {
        JSONArray arr = new JSONArray();
        for (JSONObject d : docs) arr.put(d);
        return JSON.object("operation", "write-files", "files", arr);
    }

    private static int countStagedFiles(File cacheDir) {
        File transfers = new File(cacheDir, "mobile-transfers");
        File[] dirs = transfers.listFiles();
        if (dirs == null) return 0;
        int count = 0;
        for (File d : dirs) {
            File[] files = d.listFiles();
            if (files != null) count += files.length;
        }
        return count;
    }

    private static void deleteTree(File root) {
        if (root == null || !root.exists()) return;
        File[] children = root.listFiles();
        if (children != null) for (File c : children) deleteTree(c);
        root.delete();
    }

    private static void expectStatus(JSONObject out, String status, boolean expectClipboard) {
        check(status.equals(out.optString("status")), "expected " + status + ", got " + out);
        check((out.optJSONObject("clipboard") != null) == expectClipboard, "unexpected clipboard field in " + out);
        check(!out.optString("message").contains("secret-leak"), "exception message leaked: " + out);
    }

    public static void main(String[] args) throws Exception {
        String goWireInput = new String(System.in.readAllBytes(), StandardCharsets.UTF_8).trim();
        File cacheDir = Files.createTempDirectory("android-clipboard-files").toFile();
        try {
            testDiscovery(cacheDir);
            testWriteFiles(cacheDir);
            testReadFiles(cacheDir);
            testGoWireRoundTrip(cacheDir, goWireInput);
        } finally {
            deleteTree(cacheDir);
        }
    }

    private static void testDiscovery(File cacheDir) {
        Context noMgr = createContext(cacheDir, false, true, true);
        check(new ClipboardAccess(noMgr, Runnable::run, Runnable::run).operations().isEmpty(), "no manager");

        Context noResolver = createContext(cacheDir, true, false, true);
        check(new ClipboardAccess(noResolver, Runnable::run, Runnable::run).operations()
            .equals(List.of("read", "write", "read-image", "write-image")), "no resolver");

        Context noProvider = createContext(cacheDir, true, true, false);
        check(new ClipboardAccess(noProvider, Runnable::run, Runnable::run).operations()
            .equals(List.of("read", "write", "read-image", "write-image", "read-files")), "no provider");
        check(noProvider.manager.reads == 0 && noProvider.manager.writes == 0, "discovery touched clipboard");

        // Exported provider is rejected for write-files.
        Context exportedProvider = createContext(cacheDir, true, true, true);
        exportedProvider.packageManager.providers.get("dev.test.transfers").exported = true;
        check(new ClipboardAccess(exportedProvider, Runnable::run, Runnable::run).operations()
            .equals(List.of("read", "write", "read-image", "write-image", "read-files")), "exported provider");

        // Another provider sharing the authority name (wrong class name or null name) is rejected.
        Context wrongClassProvider = createContext(cacheDir, true, true, true);
        wrongClassProvider.packageManager.providers.get("dev.test.transfers").name = "com.other.OtherProvider";
        check(!TransferProvider.available(wrongClassProvider), "wrong provider class accepted");
        check(new ClipboardAccess(wrongClassProvider, Runnable::run, Runnable::run).operations()
            .equals(List.of("read", "write", "read-image", "write-image", "read-files")), "wrong provider class ops");

        Context nullClassProvider = createContext(cacheDir, true, true, true);
        nullClassProvider.packageManager.providers.get("dev.test.transfers").name = null;
        check(!TransferProvider.available(nullClassProvider), "null provider class accepted");
        check(new ClipboardAccess(nullClassProvider, Runnable::run, Runnable::run).operations()
            .equals(List.of("read", "write", "read-image", "write-image", "read-files")), "null provider class ops");

        Context full = createContext(cacheDir, true, true, true);
        check(new ClipboardAccess(full, Runnable::run, Runnable::run).operations()
            .equals(List.of("read", "write", "read-image", "write-image", "read-files", "write-files")), "full ops");
        check(full.manager.reads == 0 && full.manager.writes == 0, "full discovery touched clipboard");
    }

    private static void testWriteFiles(File root) throws Exception {
        File cacheDir = new File(root, "write");
        cacheDir.mkdirs();
        Context ctx = createContext(cacheDir, true, true, true);
        ClipboardAccess clipboard = new ClipboardAccess(ctx, Runnable::run, Runnable::run);
        AtomicBoolean focused = new AtomicBoolean(true);
        AtomicInteger generation = new AtomicInteger(1);
        int g = generation.get();
        ClipboardAccess.Owner owner = new ClipboardAccess.Owner(() -> generation.get() == g, focused::get);

        // Unowned / unfocused -> cancelled without touching disk or clipboard.
        JSONObject single = writeReq(doc("note.txt", "text/plain", "hello".getBytes(StandardCharsets.UTF_8)));
        expectStatus(performSync(clipboard, single, null), "cancelled", false);
        focused.set(false);
        expectStatus(performSync(clipboard, single, owner), "cancelled", false);
        focused.set(true);
        check(ctx.manager.writes == 0 && countStagedFiles(cacheDir) == 0, "unowned write touched clipboard or disk");

        // Missing provider or wrong provider class -> unsupported.
        Context noProv = createContext(cacheDir, true, true, false);
        expectStatus(performSync(new ClipboardAccess(noProv, Runnable::run, Runnable::run), single, owner), "unsupported", false);
        Context wrongProv = createContext(cacheDir, true, true, true);
        wrongProv.packageManager.providers.get("dev.test.transfers").name = "com.other.OtherProvider";
        expectStatus(performSync(new ClipboardAccess(wrongProv, Runnable::run, Runnable::run), single, owner), "unsupported", false);

        // Invalid batches -> failed without touching clipboard or disk.
        byte[] halfMiB = new byte[512 << 10];
        Arrays.fill(halfMiB, (byte) 'a');
        byte[] overMiB = new byte[(1 << 20) + 1];
        Arrays.fill(overMiB, (byte) 'b');
        JSONArray fiveFiles = new JSONArray();
        for (int i = 0; i < 5; i++) fiveFiles.put(doc("f" + i + ".txt", "text/plain", new byte[]{1}));

        JSONObject[] badRequests = new JSONObject[]{
            JSON.object("operation", "write-files"),
            JSON.object("operation", "write-files", "files", new JSONArray()),
            JSON.object("operation", "write-files", "files", fiveFiles),
            writeReq(doc("empty.txt", "text/plain", new byte[0])),
            writeReq(doc("big.bin", "application/octet-stream", overMiB)),
            writeReq(doc("a.bin", "application/octet-stream", halfMiB), doc("b.bin", "application/octet-stream", halfMiB), doc("c.bin", "application/octet-stream", new byte[]{1})),
            JSON.object("operation", "write-files", "files", new JSONArray().put(JSON.object("name", "bad.txt", "mediaType", "text/plain", "data", "not!base64"))),
            JSON.object("operation", "write-files", "files", new JSONArray().put(JSON.object("name", "bad.txt", "mediaType", "text/plain", "data", "ABC"))),
            writeReq(doc("bad.txt", "invalid", new byte[]{1})),
            writeReq(doc("bad.txt", "", new byte[]{1})),
            writeReq(doc("bad.txt", "text/plain;", new byte[]{1})),
            writeReq(doc("bad.txt", "text/plain; a=b;", new byte[]{1})),
            writeReq(doc("bad.txt", "text/plain; a=b c", new byte[]{1})),
            writeReq(doc("bad.txt", "text/plain; note=\"unterminated", new byte[]{1})),
            writeReq(doc("bad.txt", "text/plain; note=\"a\"extra", new byte[]{1})),
            writeReq(doc("bad.txt", "text/plain; note=\"a\\", new byte[]{1})),
            writeReq(doc("bad.txt", "text/plain\n", new byte[]{1})),
            writeReq(doc("", "text/plain", new byte[]{1})),
            writeReq(doc("   ", "text/plain", new byte[]{1})),
            writeReq(doc("\u00A0", "text/plain", new byte[]{1})),
            writeReq(doc("\u2003", "text/plain", new byte[]{1})),
            writeReq(doc("\u3000", "text/plain", new byte[]{1})),
            writeReq(doc("\u00a0\u2003\u3000", "text/plain", new byte[]{1})),
            writeReq(doc(" \u00A0\u2003\u3000 ", "text/plain", new byte[]{1})),
            writeReq(doc(".", "text/plain", new byte[]{1})),
            writeReq(doc("..", "text/plain", new byte[]{1})),
            writeReq(doc("../secret.txt", "text/plain", new byte[]{1})),
            writeReq(doc("dir/file.txt", "text/plain", new byte[]{1})),
            writeReq(doc("dir\\file.txt", "text/plain", new byte[]{1})),
            writeReq(doc("C:file.txt", "text/plain", new byte[]{1})),
            writeReq(doc("a:stream", "text/plain", new byte[]{1})),
            writeReq(doc("null\0byte.txt", "text/plain", new byte[]{1})),
            writeReq(doc("line\nbreak.txt", "text/plain", new byte[]{1})),
            writeReq(doc("\ud800broken.txt", "text/plain", new byte[]{1})),
            writeReq(doc("x".repeat(201), "text/plain", new byte[]{1})),
        };
        for (JSONObject bad : badRequests) {
            expectStatus(performSync(clipboard, bad, owner), "failed", false);
        }
        check(ctx.manager.writes == 0 && countStagedFiles(cacheDir) == 0, "invalid write-files touched clipboard or disk");

        // TransferProvider.createClipboard directly rejects Unicode-whitespace-only names.
        for (String blank : new String[]{"\u00A0", "\u2003", "\u3000", " \u00A0\u2003\u3000 "}) {
            boolean threw = false;
            try {
                TransferProvider.createClipboard(ctx, blank, "text/plain");
            } catch (IOException expected) {
                threw = true;
            }
            check(threw, "TransferProvider.createClipboard accepted Unicode-whitespace-only name");
        }
        check(countStagedFiles(cacheDir) == 0, "rejected TransferProvider.createClipboard staged a file");

        // Quoted RFC 2045 parameter values containing semicolons and escapes are accepted.
        for (String quotedType : new String[]{
            "text/plain; note=\"a;b\"",
            "text/plain; note=\"a;b\"; charset=utf-8",
            "text/plain; note=\"a\\\";b\"",
            "text/plain; note=\"\"",
        }) {
            JSONObject quotedReq = writeReq(doc("quoted.txt", quotedType, "ok".getBytes(StandardCharsets.UTF_8)));
            expectStatus(performSync(clipboard, quotedReq, owner), "completed", false);
            check("text/plain".equals(ctx.manager.clip.getDescription().getMimeType(0)), "quoted mime not normalized: " + quotedType);
        }
        ctx.manager.writes = 0;
        ctx.revokedUris.clear();

        // Valid 4-file batch at exact 1 MiB limit, with duplicate filenames, UTF-8 name, and mixed MIME types.
        byte[] quarter = new byte[(1 << 20) / 4];
        Arrays.fill(quarter, (byte) 0x42);
        JSONObject batch4 = writeReq(
            doc("résumé.txt", "text/plain", quarter),
            doc("dup.bin", "application/octet-stream", quarter),
            doc("dup.bin", "application/pdf", quarter),
            doc("data.json", "application/json", quarter)
        );
        expectStatus(performSync(clipboard, batch4, owner), "completed", false);
        check(ctx.manager.writes == 1 && ctx.manager.clip != null && ctx.manager.clip.getItemCount() == 4, "4-file clip count");
        check(countStagedFiles(cacheDir) == 4, "expected 4 staged files");

        ClipDescription desc = ctx.manager.clip.getDescription();
        check(desc.getMimeTypeCount() == 4, "expected 4 distinct MIME types, got " + desc.getMimeTypeCount());
        check("text/plain".equals(desc.getMimeType(0))
            && "application/octet-stream".equals(desc.getMimeType(1))
            && "application/pdf".equals(desc.getMimeType(2))
            && "application/json".equals(desc.getMimeType(3)), "MIME type order mismatch");

        // Check TransferProvider read-only enforcement, getType, and query DISPLAY_NAME for every staged URI.
        List<Uri> batch1Uris = new ArrayList<>();
        String[] wantNames = {"résumé.txt", "dup.bin", "dup.bin", "data.json"};
        String[] wantTypes = {"text/plain", "application/octet-stream", "application/pdf", "application/json"};
        for (int i = 0; i < 4; i++) {
            Uri uri = ctx.manager.clip.getItemAt(i).getUri();
            batch1Uris.add(uri);
            check("content".equals(uri.getScheme()) && "dev.test.transfers".equals(uri.getAuthority()), "staged URI authority: " + uri);
            check(uri.getPathSegments().get(0).startsWith("cb-"), "staged dir missing cb- prefix: " + uri);
            check(wantTypes[i].equals(ctx.resolver.getType(uri)), "provider getType mismatch for " + i + ": " + ctx.resolver.getType(uri));
            try (Cursor c = ctx.resolver.query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
                check(c != null && c.moveToFirst() && wantNames[i].equals(c.getString(0)), "provider display name mismatch for " + i);
            }
            // Read-only enforcement!
            try (ParcelFileDescriptor pfd = ctx.resolver.localProvider.openFile(uri, "r")) {
                check(pfd != null, "read open failed");
            }
            for (String mode : new String[]{"w", "rw"}) {
                boolean threw = false;
                try {
                    ctx.resolver.localProvider.openFile(uri, mode);
                } catch (FileNotFoundException expected) {
                    threw = true;
                }
                check(threw, "TransferProvider allowed non-read mode " + mode + " on clipboard file");
            }
        }

        // Overwrite with a new 1-file batch cleans up and revokes all 4 old files without breaking the new batch.
        expectStatus(performSync(clipboard, single, owner), "completed", false);
        check(countStagedFiles(cacheDir) == 1, "old batch not cleaned up, count=" + countStagedFiles(cacheDir));
        for (Uri oldUri : batch1Uris) {
            check(ctx.revokedUris.contains(oldUri), "old URI not revoked: " + oldUri);
        }
        Uri currentUri = ctx.manager.clip.getItemAt(0).getUri();
        try (InputStream in = ctx.resolver.openInputStream(currentUri)) {
            check(Arrays.equals("hello".getBytes(StandardCharsets.UTF_8), in.readAllBytes()), "new batch unreadable after old cleanup");
        }

        // Rollback on partial staging failure: fill TransferProvider to 63 files so file 2 of 2 hits the 64-file cap!
        List<File> fillers = new ArrayList<>();
        try {
            while (countStagedFiles(cacheDir) < 63) {
                File f = TransferProvider.create(ctx, "filler.bin");
                try (FileOutputStream out = new FileOutputStream(f)) { out.write(1); }
                fillers.add(f);
            }
            int writesBefore = ctx.manager.writes;
            JSONObject twoFiles = writeReq(
                doc("first.txt", "text/plain", new byte[]{1, 2}),
                doc("second.txt", "text/plain", new byte[]{3, 4})
            );
            expectStatus(performSync(clipboard, twoFiles, owner), "failed", false);
            check(ctx.manager.writes == writesBefore, "partial staging failure touched clipboard");
            check(countStagedFiles(cacheDir) == 63, "partial staging failure leaked file 1, count=" + countStagedFiles(cacheDir));
        } finally {
            for (File f : fillers) TransferProvider.remove(f);
        }

        // Rollback on setPrimaryClip SecurityException and RuntimeException.
        ctx.manager.onWrite = () -> { throw new SecurityException("secret-leak"); };
        expectStatus(performSync(clipboard, single, owner), "denied", false);
        check(countStagedFiles(cacheDir) == 1, "SecurityException leaked candidate staged file");
        ctx.manager.onWrite = () -> { throw new IllegalStateException("secret-leak"); };
        expectStatus(performSync(clipboard, single, owner), "failed", false);
        check(countStagedFiles(cacheDir) == 1, "RuntimeException leaked candidate staged file");
        ctx.manager.onWrite = () -> {};

        // Async focus loss between worker staging and main setPrimaryClip cancels and cleans up candidate batch.
        Queue<Runnable> workerQ = new ArrayDeque<>();
        Queue<Runnable> mainQ = new ArrayDeque<>();
        ClipboardAccess async = new ClipboardAccess(ctx, workerQ::add, mainQ::add);
        int writesBefore = ctx.manager.writes;
        JSONObject[] asyncOut = new JSONObject[1];
        int g2 = generation.incrementAndGet();
        ClipboardAccess.Owner asyncOwner = new ClipboardAccess.Owner(() -> generation.get() == g2, focused::get);
        async.perform(writeReq(doc("a.txt", "text/plain", new byte[]{1}), doc("b.txt", "text/plain", new byte[]{2})), asyncOwner, v -> asyncOut[0] = v);
        check(workerQ.size() == 1, "write-files did not enqueue worker");
        workerQ.poll().run();
        check(countStagedFiles(cacheDir) == 3 && mainQ.size() == 1, "worker did not stage candidates");
        generation.incrementAndGet(); // Focus lost!
        mainQ.poll().run();
        expectStatus(asyncOut[0], "cancelled", false);
        check(ctx.manager.writes == writesBefore && countStagedFiles(cacheDir) == 1, "cancelled async write leaked staged files");

        // Text write cleans up staged clipboard files; dispose cleans up staged clipboard files.
        expectStatus(performSync(clipboard, JSON.object("operation", "write", "text", "plain"), null), "completed", false);
        check(countStagedFiles(cacheDir) == 0, "text write did not clean up staged clipboard files");

        int g3 = generation.incrementAndGet();
        ClipboardAccess.Owner owner3 = new ClipboardAccess.Owner(() -> generation.get() == g3, focused::get);
        expectStatus(performSync(clipboard, single, owner3), "completed", false);
        check(countStagedFiles(cacheDir) == 1, "re-staged file missing");
        clipboard.dispose();
        check(countStagedFiles(cacheDir) == 0, "dispose did not remove staged clipboard files");
    }

    private static void testReadFiles(File root) throws Exception {
        File cacheDir = new File(root, "read");
        cacheDir.mkdirs();
        Context ctx = createContext(cacheDir, true, true, true);
        ClipboardAccess clipboard = new ClipboardAccess(ctx, Runnable::run, Runnable::run);
        AtomicBoolean focused = new AtomicBoolean(true);
        AtomicInteger generation = new AtomicInteger(1);
        ClipboardAccess.Owner owner = new ClipboardAccess.Owner(() -> generation.get() == 1, focused::get);
        JSONObject readReq = JSON.object("operation", "read-files");

        // Empty / null / text-only / multi-text / intent-only clipboards -> unsupported.
        for (ClipData emptyOrText : new ClipData[]{
            null,
            new ClipData(new String[0]),
            ClipData.newPlainText("", "just text"),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item("one"), new ClipData.Item("two")),
            new ClipData(new String[]{"text/vnd.android.intent"}, new ClipData.Item(new Intent())),
        }) {
            ctx.manager.clip = emptyOrText;
            expectStatus(performSync(clipboard, readReq, owner), "unsupported", false);
        }

        // Reject file://, http://, URI+Intent, mixed URI+text, and >4 URI items WITHOUT opening any stream!
        Uri validUri = Uri.content("dev.ext", "doc1");
        ctx.resolver.types.put(validUri, "text/plain");
        ctx.resolver.names.put(validUri, "doc1.txt");
        ctx.resolver.streams.put(validUri, () -> new ByteArrayInputStream("ok".getBytes(StandardCharsets.UTF_8)));

        int opensBefore = ctx.resolver.streamOpens;
        int typesBefore = ctx.resolver.typeQueries;
        for (ClipData rejected : new ClipData[]{
            new ClipData(new String[]{"text/plain"}, new ClipData.Item(Uri.file("/etc/passwd"))),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item(Uri.parse("http://example.com/a.txt"))),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item(null, new Intent(), validUri)),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item(validUri), new ClipData.Item("extra text")),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item("leading text"), new ClipData.Item(validUri)),
            new ClipData(new String[]{"text/plain"},
                new ClipData.Item(validUri), new ClipData.Item(validUri),
                new ClipData.Item(validUri), new ClipData.Item(validUri), new ClipData.Item(validUri)),
        }) {
            ctx.manager.clip = rejected;
            expectStatus(performSync(clipboard, readReq, owner), "failed", false);
        }
        check(ctx.resolver.streamOpens == opensBefore && ctx.resolver.typeQueries == typesBefore,
            "rejected clip touched ContentResolver");

        // Strict streaming >1 MiB cap when metadata LIES (OpenableColumns.SIZE = 10) or omits SIZE!
        Uri lyingUri = Uri.content("dev.ext", "lying.bin");
        ctx.resolver.types.put(lyingUri, "application/octet-stream");
        ctx.resolver.names.put(lyingUri, "lying.bin");
        ctx.resolver.reportedSizes.put(lyingUri, 10L); // Lies about size!
        AtomicInteger bytesServed = new AtomicInteger();
        AtomicBoolean streamClosed = new AtomicBoolean();
        ctx.resolver.streams.put(lyingUri, () -> new InputStream() {
            int remaining = 10 << 20; // 10 MiB stream
            @Override public int read() {
                if (remaining <= 0) return -1;
                remaining--; bytesServed.incrementAndGet(); return 'x';
            }
            @Override public int read(byte[] b, int off, int len) {
                if (remaining <= 0) return -1;
                int n = Math.min(len, remaining);
                Arrays.fill(b, off, off + n, (byte) 'x');
                remaining -= n; bytesServed.addAndGet(n); return n;
            }
            @Override public void close() { streamClosed.set(true); }
        });
        ctx.manager.clip = new ClipData(new String[]{"application/octet-stream"}, new ClipData.Item(lyingUri));
        expectStatus(performSync(clipboard, readReq, owner), "failed", false);
        check(streamClosed.get(), "oversized stream was not closed");
        check(bytesServed.get() <= (1 << 20) + 32768, "read too much from deceptive stream: " + bytesServed.get());

        // Combined multi-file >1 MiB cap across 2 files (600 KiB + 500 KiB > 1 MiB).
        Uri big1 = Uri.content("dev.ext", "big1.bin");
        Uri big2 = Uri.content("dev.ext", "big2.bin");
        ctx.resolver.types.put(big1, "application/octet-stream");
        ctx.resolver.types.put(big2, "application/octet-stream");
        ctx.resolver.names.put(big1, "big1.bin");
        ctx.resolver.names.put(big2, "big2.bin");
        ctx.resolver.streams.put(big1, () -> new ByteArrayInputStream(new byte[600 << 10]));
        ctx.resolver.streams.put(big2, () -> new ByteArrayInputStream(new byte[500 << 10]));
        ctx.manager.clip = new ClipData(new String[]{"application/octet-stream"}, new ClipData.Item(big1), new ClipData.Item(big2));
        expectStatus(performSync(clipboard, readReq, owner), "failed", false);

        // 0-byte file rejected.
        Uri zeroUri = Uri.content("dev.ext", "empty.txt");
        ctx.resolver.types.put(zeroUri, "text/plain");
        ctx.resolver.names.put(zeroUri, "empty.txt");
        ctx.resolver.streams.put(zeroUri, () -> new ByteArrayInputStream(new byte[0]));
        ctx.manager.clip = new ClipData(new String[]{"text/plain"}, new ClipData.Item(zeroUri));
        expectStatus(performSync(clipboard, readReq, owner), "failed", false);

        // Display name sanitization + MIME type fallback across a 4-file read!
        Uri u1 = Uri.content("dev.ext", "s1");
        Uri u2 = Uri.content("dev.ext", "s2");
        Uri u3 = Uri.content("dev.ext", "s3");
        Uri u4 = Uri.content("dev.ext", "s4");
        ctx.resolver.types.put(u1, "text/plain; charset=utf-8");
        ctx.resolver.names.put(u1, "../../etc/passwd");
        ctx.resolver.streams.put(u1, () -> new ByteArrayInputStream("one".getBytes(StandardCharsets.UTF_8)));

        ctx.resolver.types.put(u2, "*/*"); // Wildcard -> fallback application/octet-stream
        ctx.resolver.names.put(u2, "dir/sub\\report:12:30\u0007.txt");
        ctx.resolver.streams.put(u2, () -> new ByteArrayInputStream("two".getBytes(StandardCharsets.UTF_8)));

        ctx.resolver.types.put(u3, null); // Null -> fallback application/octet-stream (multi-file)
        ctx.resolver.names.put(u3, ".."); // Traversal dot -> fallback file-3
        ctx.resolver.streams.put(u3, () -> new ByteArrayInputStream("three".getBytes(StandardCharsets.UTF_8)));

        ctx.resolver.types.put(u4, "application/json");
        ctx.resolver.names.put(u4, "a".repeat(250) + ".txt"); // Oversized name -> bounded <= 200 bytes preserving .txt
        ctx.resolver.streams.put(u4, () -> new ByteArrayInputStream("four".getBytes(StandardCharsets.UTF_8)));

        ctx.manager.clip = new ClipData(new String[]{"text/plain"},
            new ClipData.Item(u1), new ClipData.Item(u2), new ClipData.Item(u3), new ClipData.Item(u4));
        JSONObject sanitized = performSync(clipboard, readReq, owner);
        expectStatus(sanitized, "completed", true);
        JSONArray outFiles = sanitized.optJSONObject("clipboard").optJSONArray("files");
        check(outFiles != null && outFiles.length() == 4, "expected 4 sanitized files");
        check("passwd".equals(outFiles.optJSONObject(0).optString("name")) && "text/plain".equals(outFiles.optJSONObject(0).optString("mediaType")), "file 0: " + outFiles.optJSONObject(0));
        check("report_12_30.txt".equals(outFiles.optJSONObject(1).optString("name")) && "application/octet-stream".equals(outFiles.optJSONObject(1).optString("mediaType")), "file 1: " + outFiles.optJSONObject(1));
        check("file-3".equals(outFiles.optJSONObject(2).optString("name")) && "application/octet-stream".equals(outFiles.optJSONObject(2).optString("mediaType")), "file 2: " + outFiles.optJSONObject(2));
        String boundedName = outFiles.optJSONObject(3).optString("name");
        check(boundedName.getBytes(StandardCharsets.UTF_8).length <= 200 && boundedName.endsWith(".txt"), "file 3 name not bounded: " + boundedName);

        ctx.resolver.names.put(u1, "invoice.txt");
        ctx.resolver.ignoresProjection.add(u1);
        ctx.resolver.names.put(u2, "\u00a0\u2003\u2028\u3000");
        ctx.manager.clip = new ClipData(new String[]{"text/plain"}, new ClipData.Item(u1), new ClipData.Item(u2));
        JSONObject named = performSync(clipboard, readReq, owner);
        expectStatus(named, "completed", true);
        JSONArray namedFiles = named.optJSONObject("clipboard").optJSONArray("files");
        check("invoice.txt".equals(namedFiles.optJSONObject(0).optString("name")), "ignored provider projection changed display name");
        check("file-2".equals(namedFiles.optJSONObject(1).optString("name")), "Unicode blank display name did not fall back");

        // Unicode-whitespace-only display names fall back to file-1..file-3; leading/trailing Unicode space is trimmed.
        Uri ws1 = Uri.content("dev.ext", "ws1");
        Uri ws2 = Uri.content("dev.ext", "ws2");
        Uri ws3 = Uri.content("dev.ext", "ws3");
        Uri ws4 = Uri.content("dev.ext", "ws4");
        ctx.resolver.types.put(ws1, "text/plain");
        ctx.resolver.names.put(ws1, "\u00A0");
        ctx.resolver.streams.put(ws1, () -> new ByteArrayInputStream("a".getBytes(StandardCharsets.UTF_8)));
        ctx.resolver.types.put(ws2, "text/plain");
        ctx.resolver.names.put(ws2, "\u2003");
        ctx.resolver.streams.put(ws2, () -> new ByteArrayInputStream("b".getBytes(StandardCharsets.UTF_8)));
        ctx.resolver.types.put(ws3, "text/plain");
        ctx.resolver.names.put(ws3, "\u3000");
        ctx.resolver.streams.put(ws3, () -> new ByteArrayInputStream("c".getBytes(StandardCharsets.UTF_8)));
        ctx.resolver.types.put(ws4, "text/plain");
        ctx.resolver.names.put(ws4, "\u00A0trimmed.txt\u2003");
        ctx.resolver.streams.put(ws4, () -> new ByteArrayInputStream("d".getBytes(StandardCharsets.UTF_8)));
        ctx.manager.clip = new ClipData(new String[]{"text/plain"},
            new ClipData.Item(ws1), new ClipData.Item(ws2), new ClipData.Item(ws3), new ClipData.Item(ws4));
        JSONObject wsOut = performSync(clipboard, readReq, owner);
        expectStatus(wsOut, "completed", true);
        JSONArray wsFiles = wsOut.optJSONObject("clipboard").optJSONArray("files");
        check(wsFiles != null && wsFiles.length() == 4, "expected 4 unicode-space files");
        check("file-1".equals(wsFiles.optJSONObject(0).optString("name")), "nbsp name: " + wsFiles.optJSONObject(0));
        check("file-2".equals(wsFiles.optJSONObject(1).optString("name")), "emsp name: " + wsFiles.optJSONObject(1));
        check("file-3".equals(wsFiles.optJSONObject(2).optString("name")), "ideographic space name: " + wsFiles.optJSONObject(2));
        check("trimmed.txt".equals(wsFiles.optJSONObject(3).optString("name")), "trimmed unicode space name: " + wsFiles.optJSONObject(3));

        // Provider ignoring projection and returning [_id, _display_name, _size] -> resolves _display_name by index.
        Uri reorderedUri = Uri.content("dev.ext", "42");
        ctx.resolver.types.put(reorderedUri, "application/pdf");
        ctx.resolver.cursors.put(reorderedUri, () -> {
            MatrixCursor c = new MatrixCursor(new String[]{"_id", OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE});
            c.addRow(new Object[]{42, "invoice.pdf", 123L});
            return c;
        });
        ctx.resolver.streams.put(reorderedUri, () -> new ByteArrayInputStream("%PDF-1.7".getBytes(StandardCharsets.UTF_8)));
        ctx.manager.clip = new ClipData(new String[]{"application/pdf"}, new ClipData.Item(reorderedUri));
        JSONObject reorderedOut = performSync(clipboard, readReq, owner);
        expectStatus(reorderedOut, "completed", true);
        JSONArray reorderedFiles = reorderedOut.optJSONObject("clipboard").optJSONArray("files");
        check(reorderedFiles != null && reorderedFiles.length() == 1
            && "invoice.pdf".equals(reorderedFiles.optJSONObject(0).optString("name")),
            "expected invoice.pdf from column index lookup, got " + reorderedOut);

        // Provider omitting _display_name altogether (and URI without path segment) -> safe fallback file-1, not column 0.
        Uri omittedColUri = Uri.content("dev.ext");
        ctx.resolver.types.put(omittedColUri, "text/plain");
        ctx.resolver.cursors.put(omittedColUri, () -> {
            MatrixCursor c = new MatrixCursor(new String[]{"_id", OpenableColumns.SIZE});
            c.addRow(new Object[]{99, 123L});
            return c;
        });
        ctx.resolver.streams.put(omittedColUri, () -> new ByteArrayInputStream("body".getBytes(StandardCharsets.UTF_8)));
        ctx.manager.clip = new ClipData(new String[]{"text/plain"}, new ClipData.Item(omittedColUri));
        JSONObject omittedColOut = performSync(clipboard, readReq, owner);
        expectStatus(omittedColOut, "completed", true);
        JSONArray omittedColFiles = omittedColOut.optJSONObject("clipboard").optJSONArray("files");
        check(omittedColFiles != null && omittedColFiles.length() == 1
            && "file-1".equals(omittedColFiles.optJSONObject(0).optString("name")),
            "expected file-1 when _display_name column omitted, got " + omittedColOut);

        // Provider returning null in _display_name column (and URI without path segment) -> safe fallback file-1.
        Uri nullColUri = Uri.content("dev.null");
        ctx.resolver.types.put(nullColUri, "text/plain");
        ctx.resolver.cursors.put(nullColUri, () -> {
            MatrixCursor c = new MatrixCursor(new String[]{"_id", OpenableColumns.DISPLAY_NAME});
            c.addRow(new Object[]{7, null});
            return c;
        });
        ctx.resolver.streams.put(nullColUri, () -> new ByteArrayInputStream("body".getBytes(StandardCharsets.UTF_8)));
        ctx.manager.clip = new ClipData(new String[]{"text/plain"}, new ClipData.Item(nullColUri));
        JSONObject nullColOut = performSync(clipboard, readReq, owner);
        expectStatus(nullColOut, "completed", true);
        JSONArray nullColFiles = nullColOut.optJSONObject("clipboard").optJSONArray("files");
        check(nullColFiles != null && nullColFiles.length() == 1
            && "file-1".equals(nullColFiles.optJSONObject(0).optString("name")),
            "expected file-1 when _display_name value is null, got " + nullColOut);

        // SecurityException / IOException / null stream / RuntimeException handling without crashing or leaking text.
        Uri deniedOpen = Uri.content("dev.ext", "denied-open");
        ctx.resolver.types.put(deniedOpen, "text/plain");
        ctx.resolver.openErrors.put(deniedOpen, new SecurityException("secret-leak"));
        ctx.manager.clip = new ClipData(new String[]{"text/plain"}, new ClipData.Item(deniedOpen));
        expectStatus(performSync(clipboard, readReq, owner), "denied", false);

        Uri deniedType = Uri.content("dev.ext", "denied-type");
        ctx.resolver.typeErrors.put(deniedType, new SecurityException("secret-leak"));
        ctx.manager.clip = new ClipData(new String[]{"text/plain"}, new ClipData.Item(deniedType));
        expectStatus(performSync(clipboard, readReq, owner), "denied", false);

        Uri deniedQuery = Uri.content("dev.ext", "denied-query");
        ctx.resolver.types.put(deniedQuery, "text/plain");
        ctx.resolver.queryErrors.put(deniedQuery, new SecurityException("secret-leak"));
        ctx.manager.clip = new ClipData(new String[]{"text/plain"}, new ClipData.Item(deniedQuery));
        expectStatus(performSync(clipboard, readReq, owner), "denied", false);

        Uri ioErr = Uri.content("dev.ext", "io-err");
        ctx.resolver.types.put(ioErr, "text/plain");
        AtomicBoolean ioClosed = new AtomicBoolean();
        ctx.resolver.streams.put(ioErr, () -> new InputStream() {
            @Override public int read() throws IOException { throw new IOException("secret-leak"); }
            @Override public void close() { ioClosed.set(true); }
        });
        ctx.manager.clip = new ClipData(new String[]{"text/plain"}, new ClipData.Item(ioErr));
        expectStatus(performSync(clipboard, readReq, owner), "failed", false);
        check(ioClosed.get(), "failed IO stream was not closed");

        Uri nullStream = Uri.content("dev.ext", "null-stream");
        ctx.resolver.types.put(nullStream, "text/plain");
        ctx.manager.clip = new ClipData(new String[]{"text/plain"}, new ClipData.Item(nullStream));
        expectStatus(performSync(clipboard, readReq, owner), "failed", false);

        ctx.manager.onRead = () -> { throw new SecurityException("secret-leak"); };
        expectStatus(performSync(clipboard, readReq, owner), "denied", false);
        ctx.manager.onRead = () -> { throw new IllegalStateException("secret-leak"); };
        expectStatus(performSync(clipboard, readReq, owner), "failed", false);
        ctx.manager.onRead = () -> {};

        // Focus gating: queued focus loss makes zero provider calls; focus loss mid-batch cancels before file 2.
        Queue<Runnable> workerQ = new ArrayDeque<>();
        Queue<Runnable> mainQ = new ArrayDeque<>();
        ClipboardAccess async = new ClipboardAccess(ctx, workerQ::add, mainQ::add);
        ctx.manager.clip = new ClipData(new String[]{"text/plain"}, new ClipData.Item(validUri), new ClipData.Item(validUri));
        int tqBefore = ctx.resolver.typeQueries;
        int soBefore = ctx.resolver.streamOpens;
        int gLost = generation.incrementAndGet();
        ClipboardAccess.Owner lostOwner = new ClipboardAccess.Owner(() -> generation.get() == gLost, focused::get);
        JSONObject[] asyncOut = new JSONObject[1];
        async.perform(readReq, lostOwner, v -> asyncOut[0] = v);
        generation.incrementAndGet(); // Focus lost while queued!
        CompletableFuture.runAsync(workerQ.remove()).get();
        check(ctx.resolver.typeQueries == tqBefore && ctx.resolver.streamOpens == soBefore, "focus loss still touched provider");
        mainQ.remove().run();
        expectStatus(asyncOut[0], "cancelled", false);

        // Focus lost during file 1 stream open cancels before file 2 is touched!
        int gMid = generation.incrementAndGet();
        ClipboardAccess.Owner midOwner = new ClipboardAccess.Owner(() -> generation.get() == gMid, focused::get);
        int opensMidBefore = ctx.resolver.streamOpens;
        ctx.resolver.onOpenStream = () -> generation.incrementAndGet();
        expectStatus(performSync(clipboard, readReq, midOwner), "cancelled", false);
        ctx.resolver.onOpenStream = () -> {};
        check(ctx.resolver.streamOpens == opensMidBefore + 1, "focus loss during file 1 still opened file 2");
    }

    private static void testGoWireRoundTrip(File root, String goWireInput) throws Exception {
        File cacheDir = new File(root, "roundtrip");
        cacheDir.mkdirs();
        Context ctx = createContext(cacheDir, true, true, true);
        ClipboardAccess clipboard = new ClipboardAccess(ctx, Runnable::run, Runnable::run);
        ClipboardAccess.Owner owner = new ClipboardAccess.Owner(() -> true, () -> true);

        JSONObject envelope = new JSONObject(goWireInput);
        JSONObject writeResult = performSync(clipboard, envelope.optJSONObject("roundTrip"), owner);
        JSONObject readResult = performSync(clipboard, JSON.object("operation", "read-files"), owner);

        JSONObject quotedWriteResult = performSync(clipboard, envelope.optJSONObject("quotedMediaType"), owner);
        JSONObject quotedReadResult = performSync(clipboard, JSON.object("operation", "read-files"), owner);

        // Read-files with Unicode-whitespace-only provider display names -> Go validates sanitized wire output.
        Uri nbspUri = Uri.content("dev.ext", "nbsp");
        Uri emspUri = Uri.content("dev.ext", "emsp");
        Uri ideoUri = Uri.content("dev.ext", "ideo");
        ctx.resolver.types.put(nbspUri, "text/plain");
        ctx.resolver.names.put(nbspUri, "\u00A0");
        ctx.resolver.streams.put(nbspUri, () -> new ByteArrayInputStream("nbsp".getBytes(StandardCharsets.UTF_8)));
        ctx.resolver.types.put(emspUri, "text/plain");
        ctx.resolver.names.put(emspUri, "\u2003");
        ctx.resolver.streams.put(emspUri, () -> new ByteArrayInputStream("emsp".getBytes(StandardCharsets.UTF_8)));
        ctx.resolver.types.put(ideoUri, "text/plain");
        ctx.resolver.names.put(ideoUri, "\u3000");
        ctx.resolver.streams.put(ideoUri, () -> new ByteArrayInputStream("ideo".getBytes(StandardCharsets.UTF_8)));
        ctx.manager.clip = new ClipData(new String[]{"text/plain"},
            new ClipData.Item(nbspUri), new ClipData.Item(emspUri), new ClipData.Item(ideoUri));
        JSONObject unicodeReadResult = performSync(clipboard, JSON.object("operation", "read-files"), owner);

        JSONArray blankWrites = envelope.optJSONArray("unicodeBlankWrites");
        List<JSONObject> blankResults = new ArrayList<>();
        for (int i = 0; i < blankWrites.length(); i++) {
            blankResults.add(performSync(clipboard, blankWrites.optJSONObject(i), owner));
        }

        clipboard.dispose();

        System.out.println(writeResult.toString());
        System.out.println(readResult.toString());
        System.out.println(quotedWriteResult.toString());
        System.out.println(quotedReadResult.toString());
        System.out.println(unicodeReadResult.toString());
        for (JSONObject blankResult : blankResults) {
            System.out.println(blankResult.toString());
        }
    }
}
`
