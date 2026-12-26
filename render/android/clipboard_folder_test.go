package android_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/android/streambind"
)

func TestAndroidClipboardFileBoundsMatchSharedGoPolicy(t *testing.T) {
	t.Parallel()
	source := readAndroidSrc(t, "ClipboardAccess.java")
	for name, want := range map[string]int{
		"MAX_FILES":            sharing.MaxFiles,
		"MAX_FILES_BYTES":      sharing.MaxBytes,
		"MAX_FILENAME_BYTES":   200,
		"MAX_MEDIA_TYPE_BYTES": 128,
	} {
		if got := parseJavaInt(t, source, name); got != want {
			t.Errorf("ClipboardAccess.%s = %d, want %d", name, got, want)
		}
	}
}

func TestAndroidClipboardFilesHelloDowngrade(t *testing.T) {
	t.Parallel()
	requireJDK(t)
	connectMethod := javaSectionBetween(t, readAndroidSrc(t, "GofastrActivity.java"), "    private JSONObject connect(", "    private JSONObject request(")
	dir := t.TempDir()
	src := writeJavaFile(t, dir, "ClipboardHelloDowngradeCheck.java", `import java.util.*;
public class ClipboardHelloDowngradeCheck {
`+androidConnectPeers+`
    static final class VideoPlayer { static final String CAPABILITY = "video/v1", PICTURE_IN_PICTURE = "picture-in-picture"; }
    static class JSONObject extends LinkedHashMap<String, Object> {
        JSONObject() {}
        JSONObject(Map<String, ?> values) { super(values); }
        boolean has(String k) { return containsKey(k); }
        JSONObject getJSONObject(String k) { return (JSONObject) get(k); }
        JSONObject optJSONObject(String k) { return getJSONObject(k); }
        String optString(String k) { Object v = get(k); return v == null ? "" : v.toString(); }
    }
    static class JSONArray extends ArrayList<String> { JSONArray(List<String> v) { super(v); } }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject r = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) r.put((String) fields[i], fields[i + 1]);
            return r;
        }
    }
    final int mode; int attempts;
    ClipboardHelloDowngradeCheck(int mode) { this.mode = mode; }
    JSONObject command(JSONObject req) throws Exception {
        attempts++;
        JSONObject hello = req.getJSONObject("hello"), caps = hello.getJSONObject("capabilities"), ops = hello.optJSONObject("operations");
        if (mode == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        if ((mode == 0 || mode == 6) && caps.has("viewport/v1")) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"viewport/v1\""));
        if (mode == 1 && caps.has("lifecycle/v1")) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        List<?> clipOps = ops == null ? null : (List<?>) ops.get("clipboard/v1");
        if (mode == 2 && clipOps != null && (clipOps.contains("read-files") || clipOps.contains("write-files")))
            return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"clipboard/v1\""));
        if (mode == 3 && clipOps != null && (clipOps.contains("read-files") || clipOps.contains("write-files")))
            return JSON.object("error", JSON.object("message", "nativeui: invalid operations for capability \"clipboard/v1\""));
        if (mode == 4 && clipOps != null && (clipOps.contains("read-files") || clipOps.contains("write-files") || clipOps.contains("read-image") || clipOps.contains("write-image")))
            return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"clipboard/v1\""));
        return hello;
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) throws Exception {
        Map<String, String> caps = Map.of("lifecycle/v1", "available", "clipboard/v1", "available");
        List<String> fullOps = List.of("read", "write", "read-image", "write-image", "read-files", "write-files");
        List<String> imageOps = List.of("read", "write", "read-image", "write-image");
        Map<String, List<String>> ops = Map.of("clipboard/v1", fullOps);

        ClipboardHelloDowngradeCheck modern = new ClipboardHelloDowngradeCheck(5);
        JSONObject r5 = modern.connect(caps, ops);
        check(modern.attempts == 1 && fullOps.equals(r5.getJSONObject("operations").get("clipboard/v1")), "modern");

        for (int m : new int[]{2, 3}) {
            ClipboardHelloDowngradeCheck oldFiles = new ClipboardHelloDowngradeCheck(m);
            JSONObject r = oldFiles.connect(caps, ops);
            check(oldFiles.attempts == 2 && imageOps.equals(r.getJSONObject("operations").get("clipboard/v1")), "mode " + m);
        }
        ClipboardHelloDowngradeCheck readOnlyFiles = new ClipboardHelloDowngradeCheck(2);
        JSONObject rRO = readOnlyFiles.connect(caps, Map.of("clipboard/v1", List.of("read", "write", "read-image", "write-image", "read-files")));
        check(readOnlyFiles.attempts == 2 && imageOps.equals(rRO.getJSONObject("operations").get("clipboard/v1")), "read-only");

        ClipboardHelloDowngradeCheck textOnly = new ClipboardHelloDowngradeCheck(4);
        JSONObject r4 = textOnly.connect(caps, ops);
        check(textOnly.attempts == 3 && List.of("read", "write").equals(r4.getJSONObject("operations").get("clipboard/v1")), "mode 4");

        ClipboardHelloDowngradeCheck preLifecycle = new ClipboardHelloDowngradeCheck(1);
        JSONObject r1 = preLifecycle.connect(caps, ops);
        check(preLifecycle.attempts == 2 && List.of("read", "write").equals(r1.getJSONObject("operations").get("clipboard/v1")), "mode 1");

        ClipboardHelloDowngradeCheck legacy = new ClipboardHelloDowngradeCheck(0);
        JSONObject r0 = legacy.connect(caps, ops);
        check(legacy.attempts == 2 && !r0.has("operations") && "available".equals(r0.getJSONObject("capabilities").get("clipboard/v1")), "mode 0");

        Map<String, String> withViewport = Map.of("navigation/v1", "available", "clipboard/v1", "available", "viewport/v1", "available");
        for (int m : new int[]{0, 5, 6}) {
            ClipboardHelloDowngradeCheck peer = new ClipboardHelloDowngradeCheck(m);
            JSONObject reply = peer.connect(withViewport, ops), accepted = reply.getJSONObject("capabilities");
            check(!reply.has("error") && peer.attempts == (m == 5 ? 1 : 2) && accepted.has("viewport/v1") == (m == 5) && accepted.has("clipboard/v1"), "viewport " + m);
        }
    }
`+connectMethod+"\n}\n")
	runJavaClass(t, compileJava(t, dir, []string{src}), "ClipboardHelloDowngradeCheck", []string{"-Dfile.encoding=UTF-8"}, nil)
}

func TestAndroidClipboardFilesOnJVMAndGoWireRoundTrip(t *testing.T) {
	t.Parallel()
	requireJDK(t)

	dir := t.TempDir()
	javaFiles := map[string]string{
		"dev/gofastr/nativeui/ClipboardFilesCheck.java": androidClipboardFilesCheckJava,
		"dev/gofastr/nativeui/Services.java":            "package dev.gofastr.nativeui; import org.json.JSONObject; public final class Services { public static JSONObject outcome(String s, String m) { return JSON.object(\"status\", s, \"message\", m); } }",
		"android/os/Build.java":                         baseBuildStub,
		"android/os/ParcelFileDescriptor.java":          `package android.os; import java.io.*; public class ParcelFileDescriptor implements Closeable { public static final int MODE_READ_ONLY = 1, MODE_CREATE = 2, MODE_READ_WRITE = 4, MODE_TRUNCATE = 8; public final File file; public final int mode; ParcelFileDescriptor(File f, int m) { file = f; mode = m; } public static ParcelFileDescriptor open(File f, int m) throws FileNotFoundException { if ((m & MODE_READ_ONLY) != 0 && !f.exists()) throw new FileNotFoundException(f.getName()); return new ParcelFileDescriptor(f, m); } @Override public void close() {} }`,
		"android/content/Intent.java":                   "package android.content; public class Intent { public static final int FLAG_GRANT_READ_URI_PERMISSION = 1; }",
		"android/content/ContentValues.java":            "package android.content; public class ContentValues {}",
		"android/content/pm/ProviderInfo.java":          "package android.content.pm; public class ProviderInfo { public String packageName, name; public boolean exported, grantUriPermissions; }",
		"android/content/pm/PackageManager.java":        "package android.content.pm; import java.util.*; public class PackageManager { public final Map<String, ProviderInfo> providers = new HashMap<>(); public ProviderInfo resolveContentProvider(String a, int f) { return providers.get(a); } }",
		"android/net/Uri.java": `package android.net; import java.net.*; import java.nio.charset.StandardCharsets; import java.util.*;
public class Uri {
    private final String scheme, authority, raw; private final List<String> segments;
    public Uri(String scheme, String authority, List<String> segments) {
        this.scheme = scheme; this.authority = authority == null ? "" : authority; this.segments = List.copyOf(segments);
        StringBuilder sb = new StringBuilder().append(scheme).append("://").append(this.authority);
        for (String s : this.segments) sb.append('/').append(URLEncoder.encode(s, StandardCharsets.UTF_8).replace("+", "%20"));
        this.raw = sb.toString();
    }
    public static Uri content(String auth, String... segs) { return new Uri("content", auth, Arrays.asList(segs)); }
    public static Uri file(String path) { List<String> p = new ArrayList<>(); for (String s : path.split("/")) if (!s.isEmpty()) p.add(s); return new Uri("file", "", p); }
    public static Uri parse(String raw) {
        int sep = raw.indexOf("://"); String sc = raw.substring(0, sep), rest = raw.substring(sep + 3);
        int sl = rest.indexOf('/'); String au = sl >= 0 ? rest.substring(0, sl) : rest, path = sl >= 0 ? rest.substring(sl + 1) : "";
        List<String> parts = new ArrayList<>();
        if (!path.isEmpty()) for (String p : path.split("/")) parts.add(URLDecoder.decode(p, StandardCharsets.UTF_8));
        return new Uri(sc, au, parts);
    }
    public String getScheme() { return scheme; } public String getAuthority() { return authority; }
    public List<String> getPathSegments() { return segments; } public String getLastPathSegment() { return segments.isEmpty() ? null : segments.get(segments.size() - 1); }
    @Override public String toString() { return raw; } @Override public boolean equals(Object o) { return o instanceof Uri && raw.equals(((Uri) o).raw); } @Override public int hashCode() { return raw.hashCode(); }
    public static final class Builder {
        private String scheme, authority; private final List<String> segments = new ArrayList<>();
        public Builder scheme(String s) { scheme = s; return this; } public Builder authority(String a) { authority = a; return this; }
        public Builder appendPath(String seg) { segments.add(seg); return this; } public Uri build() { return new Uri(scheme, authority, segments); }
    }
}`,
		"android/database/Cursor.java":          "package android.database; public interface Cursor extends AutoCloseable { boolean moveToFirst(); int getColumnIndex(String c); boolean isNull(int c); String getString(int c); long getLong(int c); @Override void close(); }",
		"android/database/MatrixCursor.java":    `package android.database; import java.util.*; public class MatrixCursor implements Cursor { private final String[] columns; private final List<Object[]> rows = new ArrayList<>(); private int index = -1; public MatrixCursor(String[] c) { columns = c; } public void addRow(Object[] v) { rows.add(v); } @Override public boolean moveToFirst() { index = rows.isEmpty() ? -1 : 0; return index == 0; } @Override public int getColumnIndex(String col) { for (int i = 0; i < columns.length; i++) if (columns[i] != null && columns[i].equals(col)) return i; return -1; } @Override public boolean isNull(int c) { return rows.get(index)[c] == null; } @Override public String getString(int c) { Object v = rows.get(index)[c]; return v == null ? null : v.toString(); } @Override public long getLong(int c) { Object v = rows.get(index)[c]; return v instanceof Number ? ((Number) v).longValue() : 0L; } @Override public void close() {} }`,
		"android/provider/OpenableColumns.java": "package android.provider; public interface OpenableColumns { String DISPLAY_NAME = \"_display_name\", SIZE = \"_size\"; }",
		"android/webkit/MimeTypeMap.java":       `package android.webkit; import java.util.*; public class MimeTypeMap { private static final MimeTypeMap S = new MimeTypeMap(); private static final Map<String, String> EXT = Map.of("txt", "text/plain", "pdf", "application/pdf", "json", "application/json", "png", "image/png", "jpg", "image/jpeg"); public static MimeTypeMap getSingleton() { return S; } public static String getFileExtensionFromUrl(String url) { if (url == null) return ""; int dot = url.lastIndexOf('.'), sl = url.lastIndexOf('/'); if (dot <= sl || dot < 0 || dot == url.length() - 1) return ""; String ext = url.substring(dot + 1); for (int i = 0; i < ext.length(); i++) if (!Character.isLetterOrDigit(ext.charAt(i))) return ""; return ext; } public String getMimeTypeFromExtension(String ext) { return EXT.get(ext); } }`,
		"android/content/ContentProvider.java":  `package android.content; import android.database.Cursor; import android.net.Uri; import android.os.ParcelFileDescriptor; import java.io.FileNotFoundException; public abstract class ContentProvider { private Context ctx; public void attachContext(Context c) { ctx = c; } public Context getContext() { return ctx; } public abstract boolean onCreate(); public abstract String getType(Uri uri); public String[] getStreamTypes(Uri uri, String f) { return null; } public abstract Cursor query(Uri u, String[] p, String s, String[] a, String o); public abstract ParcelFileDescriptor openFile(Uri u, String m) throws FileNotFoundException; public abstract Uri insert(Uri u, ContentValues v); public abstract int update(Uri u, ContentValues v, String w, String[] a); public abstract int delete(Uri u, String w, String[] a); }`,
		"android/content/ClipDescription.java":  `package android.content; public class ClipDescription { public static final String MIMETYPE_TEXT_PLAIN = "text/plain"; private final String[] mimeTypes; public ClipDescription(String[] m) { mimeTypes = m == null ? new String[0] : m.clone(); } public int getMimeTypeCount() { return mimeTypes.length; } public String getMimeType(int i) { return mimeTypes[i]; } public boolean hasMimeType(String t) { for (String c : mimeTypes) if (c.equals(t) || (t.endsWith("/*") && c.startsWith(t.substring(0, t.length() - 1)))) return true; return false; } }`,
		"android/content/ClipData.java": `package android.content; import android.net.Uri; import java.util.*;
public class ClipData {
    private final ClipDescription description; private final List<Item> items = new ArrayList<>();
    public ClipData(CharSequence label, String[] m, Item item) { description = new ClipDescription(m); if (item != null) items.add(item); }
    public ClipData(String[] m, Item... items) { description = new ClipDescription(m); this.items.addAll(Arrays.asList(items)); }
    public static ClipData newPlainText(CharSequence l, CharSequence t) { return new ClipData(l, new String[]{ClipDescription.MIMETYPE_TEXT_PLAIN}, new Item(t)); }
    public static ClipData newUri(ContentResolver r, CharSequence l, Uri u) { String t = r.getType(u); return new ClipData(l, t == null ? new String[]{"text/uri-list"} : new String[]{t}, new Item(u)); }
    public void addItem(Item i) { items.add(i); } public ClipDescription getDescription() { return description; }
    public int getItemCount() { return items.size(); } public Item getItemAt(int i) { return items.get(i); }
    public static class Item {
        private final CharSequence text; private final Uri uri; private final Intent intent;
        public Item(CharSequence t) { this(t, null, null); } public Item(Uri u) { this(null, null, u); } public Item(Intent i) { this(null, i, null); }
        public Item(CharSequence t, Intent i, Uri u) { text = t; intent = i; uri = u; }
        public CharSequence getText() { return text; } public Uri getUri() { return uri; } public Intent getIntent() { return intent; }
    }
}`,
		"android/content/ClipboardManager.java": `package android.content; public class ClipboardManager { public int reads, writes, clears; public ClipData clip; public Runnable onRead = () -> {}, onWrite = () -> {}; public ClipData getPrimaryClip() { reads++; onRead.run(); return clip; } public void setPrimaryClip(ClipData c) { onWrite.run(); writes++; clip = c; } public void clearPrimaryClip() { clears++; clip = null; } }`,
		"android/content/ContentResolver.java": `package android.content; import android.database.*; import android.net.Uri; import android.os.ParcelFileDescriptor; import android.provider.OpenableColumns; import java.io.*; import java.util.*; import java.util.function.Supplier;
public class ContentResolver {
    public static final String SCHEME_CONTENT = "content";
    public ContentProvider localProvider; public String localAuthority;
    public final Map<Uri, String> types = new HashMap<>(), names = new HashMap<>();
    public final Set<Uri> ignoresProjection = new HashSet<>();
    public final Map<Uri, Long> reportedSizes = new HashMap<>();
    public final Map<Uri, Supplier<Cursor>> cursors = new HashMap<>();
    public final Map<Uri, Supplier<InputStream>> streams = new HashMap<>();
    public final Map<Uri, RuntimeException> typeErrors = new HashMap<>(), queryErrors = new HashMap<>(), openErrors = new HashMap<>();
    public int typeQueries, metadataQueries, streamOpens;
    public Runnable onTypeQuery = () -> {}, onOpenStream = () -> {};
    public String getType(Uri u) { typeQueries++; onTypeQuery.run(); if (typeErrors.containsKey(u)) throw typeErrors.get(u); if (types.containsKey(u)) return types.get(u); return localProvider != null && localAuthority != null && localAuthority.equals(u.getAuthority()) ? localProvider.getType(u) : null; }
    public Cursor query(Uri u, String[] proj, String sel, String[] args, String sort) {
        metadataQueries++;
        if (queryErrors.containsKey(u)) throw queryErrors.get(u);
        if (cursors.containsKey(u)) return cursors.get(u).get();
        if (names.containsKey(u) || reportedSizes.containsKey(u)) {
            String[] cols = ignoresProjection.contains(u) ? new String[]{"_id", OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE} : proj == null ? new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE} : proj;
            MatrixCursor c = new MatrixCursor(cols); Object[] row = new Object[cols.length];
            for (int i = 0; i < cols.length; i++) {
                if ("_id".equals(cols[i])) row[i] = 42;
                if (OpenableColumns.DISPLAY_NAME.equals(cols[i])) row[i] = names.get(u);
                if (OpenableColumns.SIZE.equals(cols[i])) row[i] = reportedSizes.get(u);
            }
            c.addRow(row); return c;
        }
        return localProvider != null && localAuthority != null && localAuthority.equals(u.getAuthority()) ? localProvider.query(u, proj, sel, args, sort) : null;
    }
    public InputStream openInputStream(Uri u) throws FileNotFoundException {
        streamOpens++; onOpenStream.run();
        if (openErrors.containsKey(u)) throw openErrors.get(u);
        if (streams.containsKey(u)) return streams.get(u).get();
        if (localProvider != null && localAuthority != null && localAuthority.equals(u.getAuthority())) return new FileInputStream(localProvider.openFile(u, "r").file);
        return null;
    }
}`,
		"android/content/Context.java":        `package android.content; import android.content.pm.PackageManager; import android.net.Uri; import java.io.File; import java.util.*; public class Context { public ClipboardManager manager; public ContentResolver resolver; public PackageManager packageManager; public File cacheDir; public String packageName = "dev.test"; public final List<Uri> revokedUris = new ArrayList<>(); public <T> T getSystemService(Class<T> type) { return type.cast(manager); } public ContentResolver getContentResolver() { return resolver; } public PackageManager getPackageManager() { return packageManager; } public File getCacheDir() { return cacheDir; } public String getPackageName() { return packageName; } public void revokeUriPermission(Uri u, int f) { revokedUris.add(u); } }`,
		"android/graphics/Bitmap.java":        "package android.graphics; import java.io.OutputStream; public class Bitmap { public enum CompressFormat { PNG } public int getWidth() { return 1; } public int getHeight() { return 1; } public void recycle() {} public boolean compress(CompressFormat f, int q, OutputStream o) { return false; } }",
		"android/graphics/BitmapFactory.java": "package android.graphics; public class BitmapFactory { public static class Options { public boolean inJustDecodeBounds; public int outWidth, outHeight; } public static Bitmap decodeByteArray(byte[] d, int o, int l, Options opts) { return null; } public static Bitmap decodeByteArray(byte[] d, int o, int l) { return null; } }",
		"android/util/Base64.java":            "package android.util; public final class Base64 { public static final int NO_WRAP = 2; public static byte[] decode(String s, int f) { return java.util.Base64.getDecoder().decode(s); } public static String encodeToString(byte[] i, int f) { return java.util.Base64.getEncoder().encodeToString(i); } }",
	}
	for _, name := range []string{"ClipboardAccess.java", "ClipboardText.java", "Bounded.java", "JSON.java", "TransferProvider.java"} {
		javaFiles["dev/gofastr/nativeui/"+name] = readAndroidSrc(t, name)
	}
	sources := append(writeJavaFiles(t, dir, orgJSONStubs), writeJavaFiles(t, dir, javaFiles)...)
	classes := compileJava(t, dir, sources)

	binary := make([]byte, 256)
	for i := range binary {
		binary[i] = byte(i)
	}
	roundTripDocs := []files.Document{
		{Name: "résumé.txt", MediaType: "text/plain", Data: []byte("héllo from Go\nline 2")},
		{Name: "report.pdf", MediaType: "application/pdf", Data: append([]byte("%PDF-1.7\n"), binary...)},
	}
	roundTripWrite := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: roundTripDocs}
	must(t, roundTripWrite.Validate())
	quotedWrite := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: []files.Document{{Name: "quoted.txt", MediaType: `text/plain; note="a;b"`, Data: []byte("quoted semicolon value")}}}
	must(t, quotedWrite.Validate())

	unicodeBlankNames := []string{"\u00A0", "\u2003", "\u3000"}
	unicodeBlankWrites := make([]sharing.Clipboard, 0, len(unicodeBlankNames))
	for _, blankName := range unicodeBlankNames {
		req := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: []files.Document{{Name: blankName, MediaType: "text/plain", Data: []byte("x")}}}
		if req.Validate() == nil {
			t.Fatalf("Go sharing contract unexpectedly accepted Unicode-whitespace-only name %q", blankName)
		}
		unicodeBlankWrites = append(unicodeBlankWrites, req)
	}

	wireEnvelope := mustVal(json.Marshal(struct {
		RoundTrip          sharing.Clipboard   `json:"roundTrip"`
		QuotedMediaType    sharing.Clipboard   `json:"quotedMediaType"`
		UnicodeBlankWrites []sharing.Clipboard `json:"unicodeBlankWrites"`
	}{roundTripWrite, quotedWrite, unicodeBlankWrites}))(t)

	stdout := runJavaClass(t, classes, "dev.gofastr.nativeui.ClipboardFilesCheck", []string{"-Dfile.encoding=UTF-8"}, wireEnvelope)
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 8 {
		t.Fatalf("expected 8 wire JSON outputs, got %d:\n%s", len(lines), stdout)
	}
	parseResult := func(line string) nativeui.ServiceResult {
		t.Helper()
		var r nativeui.ServiceResult
		must(t, json.Unmarshal([]byte(line), &r))
		return r
	}
	checkRead := func(line string, want []files.Document) nativeui.ServiceResult {
		t.Helper()
		r := parseResult(line)
		if r.Status != nativeui.EffectCompleted || r.Clipboard == nil {
			t.Fatalf("unexpected read-files result: %+v", r)
		}
		must(t, (sharing.Clipboard{Operation: sharing.ClipboardReadFiles}).Accept(*r.Clipboard))
		if !reflect.DeepEqual(r.Clipboard.Files, want) {
			t.Fatalf("documents mismatch:\ngot:  %+v\nwant: %+v", r.Clipboard.Files, want)
		}
		return r
	}
	writeResult := parseResult(lines[0])
	if writeResult.Status != nativeui.EffectCompleted || writeResult.Clipboard != nil {
		t.Fatalf("unexpected write-files result: %+v", writeResult)
	}
	readResult := checkRead(lines[1], roundTripDocs)
	if qWrite := parseResult(lines[2]); qWrite.Status != nativeui.EffectCompleted || qWrite.Clipboard != nil {
		t.Fatalf("unexpected quoted write result: %+v", qWrite)
	}
	checkRead(lines[3], []files.Document{{Name: "quoted.txt", MediaType: "text/plain", Data: []byte("quoted semicolon value")}})
	checkRead(lines[4], []files.Document{
		{Name: "file-1", MediaType: "text/plain", Data: []byte("nbsp")},
		{Name: "file-2", MediaType: "text/plain", Data: []byte("emsp")},
		{Name: "file-3", MediaType: "text/plain", Data: []byte("ideo")},
	})
	for i, blankName := range unicodeBlankNames {
		if br := parseResult(lines[5+i]); br.Status != nativeui.EffectFailed || br.Clipboard != nil {
			t.Fatalf("expected failed for %q, got %+v", blankName, br)
		}
	}
	verifyAndroidRuntimeClipboardFilesSettlement(t, roundTripDocs, writeResult, readResult)
}

func verifyAndroidRuntimeClipboardFilesSettlement(t *testing.T, docs []files.Document, writeOutcome, readOutcome nativeui.ServiceResult) {
	t.Helper()
	var settledWrite, settledRead nativeui.ServiceResult
	app := mustVal(nativeui.New("/clip", nativeui.Route{
		Path: "/clip",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Clipboard", Text: "Files", Actions: []nativeui.Action{{ID: "copy", Label: "Copy files"}, {ID: "paste", Label: "Paste files"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"copy": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: docs}}}, nil
			},
			"paste": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "paste", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"copy": func(_ context.Context, _ nativeui.Request, o nativeui.ServiceResult) (nativeui.Result, error) {
				settledWrite = o
				return nativeui.Result{}, nil
			},
			"paste": func(_ context.Context, _ nativeui.Request, o nativeui.ServiceResult) (nativeui.Result, error) {
				settledRead = o
				return nativeui.Result{}, nil
			},
		},
	}))(t)
	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)
	hello := sendRuntimeJSON(t, rt, nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityClipboard: nativeui.SupportAvailable},
		Operations:   map[nativeui.Capability][]string{nativeui.CapabilityClipboard: {sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles, sharing.ClipboardWriteFiles}},
	}})
	open := sendRuntimeJSON(t, rt, nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/clip"})
	runService := func(action string, outcome nativeui.ServiceResult) {
		act := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: open.Instance, RequestID: "req-" + action, Action: action}
		sendRuntimeJSON(t, rt, act)
		act.Kind = "complete"
		issued := sendRuntimeJSON(t, rt, act)
		if issued.ServiceID == "" || issued.Response.Service == nil || issued.Response.Service.Clipboard == nil {
			t.Fatalf("%s not admitted: %+v", action, issued)
		}
		res := nativeui.Command{Kind: "service-result", Connection: hello.Connection, Instance: open.Instance, RequestID: "res-" + action, ServiceID: issued.ServiceID, ServiceResult: &outcome}
		sendRuntimeJSON(t, rt, res)
		res.Kind = "complete"
		sendRuntimeJSON(t, rt, res)
	}
	runService("copy", writeOutcome)
	if settledWrite.Status != nativeui.EffectCompleted {
		t.Fatalf("settled write status = %q", settledWrite.Status)
	}
	runService("paste", readOutcome)
	if settledRead.Status != nativeui.EffectCompleted || settledRead.Clipboard == nil || !reflect.DeepEqual(settledRead.Clipboard.Files, docs) {
		t.Fatalf("settled read mismatch: %+v", settledRead)
	}
}

func TestFolderImportProtocol(t *testing.T) {
	if !strings.Contains(readAndroidSrc(t, "GofastrActivity.java"), "if (services.supportsFolderImport()) fileOps.add(FolderImport.OPERATION);") ||
		!strings.Contains(readAndroidSrc(t, "FolderImport.java"), `OPERATION = "`+nativeui.FileFolderImportOperation+`"`) {
		t.Fatal("missing Android folder-import declaration")
	}
	for _, scenario := range []string{"completed", "cancelled", "unsafe", "over-budget"} {
		t.Run(scenario, func(t *testing.T) {
			pick := &files.FolderPick{Title: "Choose", Extensions: []string{".txt"}, Recursive: true, MaxFiles: 2, MaxBytes: 3, MaxTotalBytes: 5}
			var handles []*files.Handle
			calls := 0
			app := mustVal(nativeui.New("/files", nativeui.Route{
				Path: "/files",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Files", Text: "Import", Actions: []nativeui.Action{{ID: "pick", Label: "Choose"}}}, nil
				},
				Actions: map[string]nativeui.Handle{"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick", FolderPick: pick}}, nil
				}},
				Files: map[string]nativeui.FileRespond{"pick": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
					calls++
					handles = result.Handles
					return nativeui.Result{}, nil
				}},
			}))(t)
			rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)
			hello := sendRuntimeJSON(t, rt, nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: "android",
				Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityFiles: nativeui.SupportAvailable},
				Operations:   map[nativeui.Capability][]string{nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileFolderImportOperation}},
			}})
			open := sendRuntimeJSON(t, rt, nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/files"})
			action := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: open.Instance, RequestID: "ask", Action: "pick"}
			sendRuntimeJSON(t, rt, action)
			action.Kind = "complete"
			reply := sendRuntimeJSON(t, rt, action)
			id := reply.FileID
			defer streambind.Release(id)
			if id == "" || reply.Response == nil || reply.Response.Files == nil || !reflect.DeepEqual(reply.Response.Files.FolderPick, pick) {
				t.Fatalf("folder request lost on wire: %+v", reply)
			}

			dir := t.TempDir()
			begin := func(name string) error { return streambind.BeginImport(id, dir, name, "text/plain") }
			write := func(data string) error { return streambind.WriteImport(id, []byte(data), len(data)) }
			if begin("a.txt") != nil || write("one") != nil || streambind.FinishImport(id) != nil {
				t.Fatal("first snapshot failed")
			}
			status := nativeui.EffectFailed
			if scenario == "unsafe" {
				if begin("sub/../b.txt") == nil {
					t.Fatal("unsafe relative name accepted")
				}
			} else {
				must(t, begin("sub/b.txt"))
				if scenario == "over-budget" {
					if write("two") == nil {
						t.Fatal("combined limit exceeded")
					}
				} else {
					must(t, write("ok"))
				}
			}
			switch scenario {
			case "completed":
				if streambind.FinishImport(id) != nil || streambind.FinishMultiImport(id) != nil {
					t.Fatal("folder finalization failed")
				}
				status = nativeui.EffectCompleted
			case "cancelled":
				status = nativeui.EffectCancelled
			}
			if status != nativeui.EffectCompleted {
				streambind.Cancel(id)
				streambind.Release(id)
			}
			sendRuntimeJSON(t, rt, nativeui.Command{Kind: "file-result", Connection: hello.Connection, Instance: open.Instance, RequestID: "receipt", FileID: id, FileResult: &nativeui.FileResult{Status: status}})
			if status == nativeui.EffectCompleted {
				if calls != 1 || len(handles) != 2 || handles[0].Info().Name != "a.txt" || handles[1].Info().Name != "sub/b.txt" {
					t.Fatalf("wrong folder handles: %v", handles)
				}
				reader := mustVal(handles[1].Open())(t)
				data, err := io.ReadAll(reader)
				reader.Close()
				for _, h := range handles {
					h.Close()
				}
				if err != nil || string(data) != "ok" {
					t.Fatalf("snapshot = %q, %v", data, err)
				}
			} else if calls != 0 || streambind.FinishMultiImport(id) == nil {
				t.Fatal("discarded folder remained accessible")
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Fatalf("scratch files after settlement: %v, %v", entries, err)
			}
		})
	}
}

const androidClipboardFilesCheckJava = `package dev.gofastr.nativeui;
import android.content.*;
import android.content.pm.*;
import android.database.*;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;
import android.util.Base64;
import org.json.*;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.*;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.atomic.*;

public class ClipboardFilesCheck {
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static Context createContext(File cacheDir, boolean withMgr, boolean withRes, boolean withProv) {
        Context ctx = new Context(); ctx.cacheDir = cacheDir; ctx.packageName = "dev.test";
        ctx.manager = withMgr ? new ClipboardManager() : null;
        if (withRes) {
            ContentResolver r = new ContentResolver();
            if (withProv) { TransferProvider p = new TransferProvider(); p.attachContext(ctx); p.onCreate(); r.localProvider = p; r.localAuthority = "dev.test.transfers"; }
            ctx.resolver = r;
        }
        PackageManager pm = new PackageManager();
        if (withProv) {
            ProviderInfo info = new ProviderInfo(); info.packageName = "dev.test"; info.name = TransferProvider.class.getName();
            info.exported = false; info.grantUriPermissions = true; pm.providers.put("dev.test.transfers", info);
        }
        ctx.packageManager = pm;
        return ctx;
    }
    static JSONObject performSync(ClipboardAccess cb, JSONObject req, ClipboardAccess.Owner owner) {
        JSONObject[] box = new JSONObject[1];
        cb.perform(req, owner, v -> { check(box[0] == null, "callback fired twice"); box[0] = v; });
        check(box[0] != null, "callback did not fire");
        return box[0];
    }
    static JSONObject doc(String name, String mt, byte[] data) { return JSON.object("name", name, "mediaType", mt, "data", Base64.encodeToString(data, Base64.NO_WRAP)); }
    static JSONObject writeReq(JSONObject... docs) { JSONArray a = new JSONArray(); for (JSONObject d : docs) a.put(d); return JSON.object("operation", "write-files", "files", a); }
    static Uri putDoc(Context ctx, String seg, String mime, String name, byte[] data) {
        Uri u = Uri.content("dev.ext", seg); ctx.resolver.types.put(u, mime);
        if (name != null) ctx.resolver.names.put(u, name);
        if (data != null) ctx.resolver.streams.put(u, () -> new ByteArrayInputStream(data));
        return u;
    }
    static Uri putText(Context ctx, String seg, String mime, String name, String body) { return putDoc(ctx, seg, mime, name, body.getBytes(StandardCharsets.UTF_8)); }
    static ClipData clipOf(String mime, Uri... uris) {
        ClipData.Item[] items = new ClipData.Item[uris.length];
        for (int i = 0; i < uris.length; i++) items[i] = new ClipData.Item(uris[i]);
        return new ClipData(new String[]{mime}, items);
    }
    static int countStagedFiles(File cacheDir) {
        File[] dirs = new File(cacheDir, "mobile-transfers").listFiles(); if (dirs == null) return 0;
        int n = 0; for (File d : dirs) { File[] fs = d.listFiles(); if (fs != null) n += fs.length; }
        return n;
    }
    static void deleteTree(File root) {
        if (root == null || !root.exists()) return;
        File[] cs = root.listFiles(); if (cs != null) for (File c : cs) deleteTree(c);
        root.delete();
    }
    static void expectStatus(JSONObject out, String status, boolean expectClip) {
        check(status.equals(out.optString("status")) && (out.optJSONObject("clipboard") != null) == expectClip && !out.optString("message").contains("secret-leak"), "unexpected " + status + ": " + out);
    }
    public static void main(String[] args) throws Exception {
        String goWireInput = new String(System.in.readAllBytes(), StandardCharsets.UTF_8).trim();
        File cacheDir = Files.createTempDirectory("android-clipboard-files").toFile();
        try { testDiscovery(cacheDir); testWriteFiles(cacheDir); testReadFiles(cacheDir); testGoWireRoundTrip(cacheDir, goWireInput); }
        finally { deleteTree(cacheDir); }
    }
    static void testDiscovery(File cacheDir) {
        List<String> img = List.of("read", "write", "read-image", "write-image"), ro = List.of("read", "write", "read-image", "write-image", "read-files");
        check(new ClipboardAccess(createContext(cacheDir, false, true, true), Runnable::run, Runnable::run).operations().isEmpty(), "no mgr");
        check(new ClipboardAccess(createContext(cacheDir, true, false, true), Runnable::run, Runnable::run).operations().equals(img), "no resolver");
        Context noProv = createContext(cacheDir, true, true, false);
        check(new ClipboardAccess(noProv, Runnable::run, Runnable::run).operations().equals(ro) && noProv.manager.reads == 0 && noProv.manager.writes == 0, "no provider");
        Context exp = createContext(cacheDir, true, true, true); exp.packageManager.providers.get("dev.test.transfers").exported = true;
        check(new ClipboardAccess(exp, Runnable::run, Runnable::run).operations().equals(ro), "exported");
        for (String badName : new String[]{"com.other.OtherProvider", null}) {
            Context c = createContext(cacheDir, true, true, true); c.packageManager.providers.get("dev.test.transfers").name = badName;
            check(!TransferProvider.available(c) && new ClipboardAccess(c, Runnable::run, Runnable::run).operations().equals(ro), "bad provider " + badName);
        }
        Context full = createContext(cacheDir, true, true, true);
        check(new ClipboardAccess(full, Runnable::run, Runnable::run).operations().equals(List.of("read", "write", "read-image", "write-image", "read-files", "write-files")) && full.manager.reads == 0 && full.manager.writes == 0, "full");
    }
    static void testWriteFiles(File root) throws Exception {
        File cacheDir = new File(root, "write"); cacheDir.mkdirs();
        Context ctx = createContext(cacheDir, true, true, true);
        ClipboardAccess cb = new ClipboardAccess(ctx, Runnable::run, Runnable::run);
        AtomicBoolean focused = new AtomicBoolean(true); AtomicInteger gen = new AtomicInteger(1);
        int g = gen.get(); ClipboardAccess.Owner owner = new ClipboardAccess.Owner(() -> gen.get() == g, focused::get);

        JSONObject single = writeReq(doc("note.txt", "text/plain", "hello".getBytes(StandardCharsets.UTF_8)));
        expectStatus(performSync(cb, single, null), "cancelled", false);
        focused.set(false); expectStatus(performSync(cb, single, owner), "cancelled", false); focused.set(true);
        check(ctx.manager.writes == 0 && countStagedFiles(cacheDir) == 0, "unowned touched");

        expectStatus(performSync(new ClipboardAccess(createContext(cacheDir, true, true, false), Runnable::run, Runnable::run), single, owner), "unsupported", false);
        Context wrongProv = createContext(cacheDir, true, true, true); wrongProv.packageManager.providers.get("dev.test.transfers").name = "com.other.OtherProvider";
        expectStatus(performSync(new ClipboardAccess(wrongProv, Runnable::run, Runnable::run), single, owner), "unsupported", false);

        byte[] halfMiB = new byte[512 << 10], overMiB = new byte[(1 << 20) + 1]; Arrays.fill(halfMiB, (byte) 'a'); Arrays.fill(overMiB, (byte) 'b');
        JSONArray five = new JSONArray(); for (int i = 0; i < 5; i++) five.put(doc("f" + i + ".txt", "text/plain", new byte[]{1}));
        List<JSONObject> bads = new ArrayList<>(List.of(
            JSON.object("operation", "write-files"), JSON.object("operation", "write-files", "files", new JSONArray()),
            JSON.object("operation", "write-files", "files", five), writeReq(doc("empty.txt", "text/plain", new byte[0])),
            writeReq(doc("big.bin", "application/octet-stream", overMiB)),
            writeReq(doc("a.bin", "application/octet-stream", halfMiB), doc("b.bin", "application/octet-stream", halfMiB), doc("c.bin", "application/octet-stream", new byte[]{1})),
            JSON.object("operation", "write-files", "files", new JSONArray().put(JSON.object("name", "bad.txt", "mediaType", "text/plain", "data", "not!base64"))),
            JSON.object("operation", "write-files", "files", new JSONArray().put(JSON.object("name", "bad.txt", "mediaType", "text/plain", "data", "ABC")))));
        for (String mt : new String[]{"invalid", "", "text/plain;", "text/plain; a=b;", "text/plain; a=b c", "text/plain; note=\"unterminated", "text/plain; note=\"a\"extra", "text/plain; note=\"a\\", "text/plain\n"})
            bads.add(writeReq(doc("bad.txt", mt, new byte[]{1})));
        for (String nm : new String[]{"", "   ", "\u00A0", "\u2003", "\u3000", "\u00a0\u2003\u3000", " \u00A0\u2003\u3000 ", ".", "..", "../secret.txt", "dir/file.txt", "dir\\file.txt", "C:file.txt", "a:stream", "null\0byte.txt", "line\nbreak.txt", "\ud800broken.txt", "x".repeat(201)})
            bads.add(writeReq(doc(nm, "text/plain", new byte[]{1})));
        for (JSONObject b : bads) expectStatus(performSync(cb, b, owner), "failed", false);
        check(ctx.manager.writes == 0 && countStagedFiles(cacheDir) == 0, "invalid touched");

        for (String blank : new String[]{"\u00A0", "\u2003", "\u3000", " \u00A0\u2003\u3000 "}) {
            boolean threw = false; try { TransferProvider.createClipboard(ctx, blank, "text/plain"); } catch (IOException e) { threw = true; }
            check(threw, "createClipboard accepted blank");
        }
        check(countStagedFiles(cacheDir) == 0, "blank staged");

        for (String qt : new String[]{"text/plain; note=\"a;b\"", "text/plain; note=\"a;b\"; charset=utf-8", "text/plain; note=\"a\\\";b\"", "text/plain; note=\"\""}) {
            expectStatus(performSync(cb, writeReq(doc("quoted.txt", qt, "ok".getBytes(StandardCharsets.UTF_8))), owner), "completed", false);
            check("text/plain".equals(ctx.manager.clip.getDescription().getMimeType(0)), "quoted mime " + qt);
        }
        ctx.manager.writes = 0; ctx.revokedUris.clear();

        byte[] quarter = new byte[(1 << 20) / 4]; Arrays.fill(quarter, (byte) 0x42);
        String[] wantNames = {"résumé.txt", "dup.bin", "dup.bin", "data.json"}, wantTypes = {"text/plain", "application/octet-stream", "application/pdf", "application/json"};
        expectStatus(performSync(cb, writeReq(doc(wantNames[0], wantTypes[0], quarter), doc(wantNames[1], wantTypes[1], quarter), doc(wantNames[2], wantTypes[2], quarter), doc(wantNames[3], wantTypes[3], quarter)), owner), "completed", false);
        check(ctx.manager.writes == 1 && ctx.manager.clip != null && ctx.manager.clip.getItemCount() == 4 && countStagedFiles(cacheDir) == 4, "4-file batch");
        ClipDescription desc = ctx.manager.clip.getDescription();
        check(desc.getMimeTypeCount() == 4, "4 mimes");
        List<Uri> batch1Uris = new ArrayList<>();
        for (int i = 0; i < 4; i++) {
            check(wantTypes[i].equals(desc.getMimeType(i)), "mime order " + i);
            Uri uri = ctx.manager.clip.getItemAt(i).getUri(); batch1Uris.add(uri);
            check("content".equals(uri.getScheme()) && "dev.test.transfers".equals(uri.getAuthority()) && uri.getPathSegments().get(0).startsWith("cb-") && wantTypes[i].equals(ctx.resolver.getType(uri)), "uri " + i);
            try (Cursor c = ctx.resolver.query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) { check(c != null && c.moveToFirst() && wantNames[i].equals(c.getString(0)), "name " + i); }
            try (ParcelFileDescriptor pfd = ctx.resolver.localProvider.openFile(uri, "r")) { check(pfd != null, "read open"); }
            for (String m : new String[]{"w", "rw"}) {
                boolean threw = false; try { ctx.resolver.localProvider.openFile(uri, m); } catch (FileNotFoundException e) { threw = true; }
                check(threw, "allowed mode " + m);
            }
        }
        expectStatus(performSync(cb, single, owner), "completed", false);
        check(countStagedFiles(cacheDir) == 1 && ctx.revokedUris.containsAll(batch1Uris), "overwrite cleanup");
        try (InputStream in = ctx.resolver.openInputStream(ctx.manager.clip.getItemAt(0).getUri())) { check(Arrays.equals("hello".getBytes(StandardCharsets.UTF_8), in.readAllBytes()), "new batch read"); }

        List<File> fillers = new ArrayList<>();
        try {
            while (countStagedFiles(cacheDir) < 63) { File f = TransferProvider.create(ctx, "filler.bin"); try (FileOutputStream o = new FileOutputStream(f)) { o.write(1); } fillers.add(f); }
            int wb = ctx.manager.writes;
            expectStatus(performSync(cb, writeReq(doc("first.txt", "text/plain", new byte[]{1, 2}), doc("second.txt", "text/plain", new byte[]{3, 4})), owner), "failed", false);
            check(ctx.manager.writes == wb && countStagedFiles(cacheDir) == 63, "partial staging rollback");
        } finally { for (File f : fillers) TransferProvider.remove(f); }

        ctx.manager.onWrite = () -> { throw new SecurityException("secret-leak"); }; expectStatus(performSync(cb, single, owner), "denied", false); check(countStagedFiles(cacheDir) == 1, "sec leak");
        ctx.manager.onWrite = () -> { throw new IllegalStateException("secret-leak"); }; expectStatus(performSync(cb, single, owner), "failed", false); check(countStagedFiles(cacheDir) == 1, "rt leak");
        ctx.manager.onWrite = () -> {};

        Queue<Runnable> wq = new ArrayDeque<>(), mq = new ArrayDeque<>();
        ClipboardAccess async = new ClipboardAccess(ctx, wq::add, mq::add);
        int wb = ctx.manager.writes, g2 = gen.incrementAndGet(); JSONObject[] aOut = new JSONObject[1];
        async.perform(writeReq(doc("a.txt", "text/plain", new byte[]{1}), doc("b.txt", "text/plain", new byte[]{2})), new ClipboardAccess.Owner(() -> gen.get() == g2, focused::get), v -> aOut[0] = v);
        check(wq.size() == 1, "enqueue worker"); wq.poll().run(); check(countStagedFiles(cacheDir) == 3 && mq.size() == 1, "staged");
        gen.incrementAndGet(); mq.poll().run(); expectStatus(aOut[0], "cancelled", false);
        check(ctx.manager.writes == wb && countStagedFiles(cacheDir) == 1, "async cancel rollback");

        expectStatus(performSync(cb, JSON.object("operation", "write", "text", "plain"), null), "completed", false);
        check(countStagedFiles(cacheDir) == 0, "text write cleanup");
        int g3 = gen.incrementAndGet();
        expectStatus(performSync(cb, single, new ClipboardAccess.Owner(() -> gen.get() == g3, focused::get)), "completed", false);
        check(countStagedFiles(cacheDir) == 1, "re-staged"); cb.dispose(); check(countStagedFiles(cacheDir) == 0, "dispose cleanup");
    }
    static void testReadFiles(File root) throws Exception {
        File cacheDir = new File(root, "read"); cacheDir.mkdirs();
        Context ctx = createContext(cacheDir, true, true, true);
        ClipboardAccess cb = new ClipboardAccess(ctx, Runnable::run, Runnable::run);
        AtomicBoolean focused = new AtomicBoolean(true); AtomicInteger gen = new AtomicInteger(1);
        ClipboardAccess.Owner owner = new ClipboardAccess.Owner(() -> gen.get() == 1, focused::get);
        JSONObject readReq = JSON.object("operation", "read-files");

        for (ClipData c : new ClipData[]{null, new ClipData(new String[0]), ClipData.newPlainText("", "just text"),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item("one"), new ClipData.Item("two")),
            new ClipData(new String[]{"text/vnd.android.intent"}, new ClipData.Item(new Intent()))}) {
            ctx.manager.clip = c; expectStatus(performSync(cb, readReq, owner), "unsupported", false);
        }
        Uri validUri = putText(ctx, "doc1", "text/plain", "doc1.txt", "ok");
        int ob = ctx.resolver.streamOpens, tb = ctx.resolver.typeQueries;
        for (ClipData rej : new ClipData[]{
            new ClipData(new String[]{"text/plain"}, new ClipData.Item(Uri.file("/etc/passwd"))),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item(Uri.parse("http://example.com/a.txt"))),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item(null, new Intent(), validUri)),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item(validUri), new ClipData.Item("extra text")),
            new ClipData(new String[]{"text/plain"}, new ClipData.Item("leading text"), new ClipData.Item(validUri)),
            clipOf("text/plain", validUri, validUri, validUri, validUri, validUri)}) {
            ctx.manager.clip = rej; expectStatus(performSync(cb, readReq, owner), "failed", false);
        }
        check(ctx.resolver.streamOpens == ob && ctx.resolver.typeQueries == tb, "rejected touched resolver");

        Uri lying = putDoc(ctx, "lying.bin", "application/octet-stream", "lying.bin", null);
        ctx.resolver.reportedSizes.put(lying, 10L);
        AtomicInteger served = new AtomicInteger(); AtomicBoolean closed = new AtomicBoolean();
        ctx.resolver.streams.put(lying, () -> new InputStream() {
            int rem = 10 << 20;
            @Override public int read() { if (rem <= 0) return -1; rem--; served.incrementAndGet(); return 'x'; }
            @Override public int read(byte[] b, int o, int l) { if (rem <= 0) return -1; int n = Math.min(l, rem); Arrays.fill(b, o, o + n, (byte) 'x'); rem -= n; served.addAndGet(n); return n; }
            @Override public void close() { closed.set(true); }
        });
        ctx.manager.clip = clipOf("application/octet-stream", lying); expectStatus(performSync(cb, readReq, owner), "failed", false);
        check(closed.get() && served.get() <= (1 << 20) + 32768, "lying stream");

        ctx.manager.clip = clipOf("application/octet-stream", putDoc(ctx, "big1.bin", "application/octet-stream", "big1.bin", new byte[600 << 10]), putDoc(ctx, "big2.bin", "application/octet-stream", "big2.bin", new byte[500 << 10]));
        expectStatus(performSync(cb, readReq, owner), "failed", false);
        ctx.manager.clip = clipOf("text/plain", putDoc(ctx, "empty.txt", "text/plain", "empty.txt", new byte[0]));
        expectStatus(performSync(cb, readReq, owner), "failed", false);

        Uri u1 = putText(ctx, "s1", "text/plain; charset=utf-8", "../../etc/passwd", "one");
        Uri u2 = putText(ctx, "s2", "*/*", "dir/sub\\report:12:30\u0007.txt", "two");
        Uri u3 = putText(ctx, "s3", null, "..", "three");
        Uri u4 = putText(ctx, "s4", "application/json", "a".repeat(250) + ".txt", "four");
        ctx.manager.clip = clipOf("text/plain", u1, u2, u3, u4);
        JSONObject san = performSync(cb, readReq, owner); expectStatus(san, "completed", true);
        JSONArray of = san.optJSONObject("clipboard").optJSONArray("files");
        String bn = of.optJSONObject(3).optString("name");
        check(of.length() == 4 && "passwd".equals(of.optJSONObject(0).optString("name")) && "text/plain".equals(of.optJSONObject(0).optString("mediaType"))
            && "report_12_30.txt".equals(of.optJSONObject(1).optString("name")) && "application/octet-stream".equals(of.optJSONObject(1).optString("mediaType"))
            && "file-3".equals(of.optJSONObject(2).optString("name")) && "application/octet-stream".equals(of.optJSONObject(2).optString("mediaType"))
            && bn.getBytes(StandardCharsets.UTF_8).length <= 200 && bn.endsWith(".txt"), "sanitized");

        ctx.resolver.names.put(u1, "invoice.txt"); ctx.resolver.ignoresProjection.add(u1); ctx.resolver.names.put(u2, "\u00a0\u2003\u2028\u3000");
        ctx.manager.clip = clipOf("text/plain", u1, u2);
        JSONArray nf = performSync(cb, readReq, owner).optJSONObject("clipboard").optJSONArray("files");
        check("invoice.txt".equals(nf.optJSONObject(0).optString("name")) && "file-2".equals(nf.optJSONObject(1).optString("name")), "projection/blank");

        ctx.manager.clip = clipOf("text/plain", putText(ctx, "ws1", "text/plain", "\u00A0", "a"), putText(ctx, "ws2", "text/plain", "\u2003", "b"), putText(ctx, "ws3", "text/plain", "\u3000", "c"), putText(ctx, "ws4", "text/plain", "\u00A0trimmed.txt\u2003", "d"));
        JSONArray wf = performSync(cb, readReq, owner).optJSONObject("clipboard").optJSONArray("files");
        check(wf.length() == 4 && "file-1".equals(wf.optJSONObject(0).optString("name")) && "file-2".equals(wf.optJSONObject(1).optString("name"))
            && "file-3".equals(wf.optJSONObject(2).optString("name")) && "trimmed.txt".equals(wf.optJSONObject(3).optString("name")), "unicode ws");

        Uri reordered = putText(ctx, "42", "application/pdf", null, "%PDF-1.7");
        ctx.resolver.cursors.put(reordered, () -> { MatrixCursor c = new MatrixCursor(new String[]{"_id", OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE}); c.addRow(new Object[]{42, "invoice.pdf", 123L}); return c; });
        ctx.manager.clip = clipOf("application/pdf", reordered);
        check("invoice.pdf".equals(performSync(cb, readReq, owner).optJSONObject("clipboard").optJSONArray("files").optJSONObject(0).optString("name")), "reordered col");

        Uri omittedCol = Uri.content("dev.ext"); ctx.resolver.types.put(omittedCol, "text/plain");
        ctx.resolver.cursors.put(omittedCol, () -> { MatrixCursor c = new MatrixCursor(new String[]{"_id", OpenableColumns.SIZE}); c.addRow(new Object[]{99, 123L}); return c; });
        ctx.resolver.streams.put(omittedCol, () -> new ByteArrayInputStream("body".getBytes(StandardCharsets.UTF_8)));
        ctx.manager.clip = clipOf("text/plain", omittedCol);
        check("file-1".equals(performSync(cb, readReq, owner).optJSONObject("clipboard").optJSONArray("files").optJSONObject(0).optString("name")), "omitted col");

        Uri nullCol = Uri.content("dev.null"); ctx.resolver.types.put(nullCol, "text/plain");
        ctx.resolver.cursors.put(nullCol, () -> { MatrixCursor c = new MatrixCursor(new String[]{"_id", OpenableColumns.DISPLAY_NAME}); c.addRow(new Object[]{7, null}); return c; });
        ctx.resolver.streams.put(nullCol, () -> new ByteArrayInputStream("body".getBytes(StandardCharsets.UTF_8)));
        ctx.manager.clip = clipOf("text/plain", nullCol);
        check("file-1".equals(performSync(cb, readReq, owner).optJSONObject("clipboard").optJSONArray("files").optJSONObject(0).optString("name")), "null col");

        Uri dOpen = putDoc(ctx, "denied-open", "text/plain", null, null); ctx.resolver.openErrors.put(dOpen, new SecurityException("secret-leak"));
        ctx.manager.clip = clipOf("text/plain", dOpen); expectStatus(performSync(cb, readReq, owner), "denied", false);
        Uri dType = Uri.content("dev.ext", "denied-type"); ctx.resolver.typeErrors.put(dType, new SecurityException("secret-leak"));
        ctx.manager.clip = clipOf("text/plain", dType); expectStatus(performSync(cb, readReq, owner), "denied", false);
        Uri dQuery = putDoc(ctx, "denied-query", "text/plain", null, null); ctx.resolver.queryErrors.put(dQuery, new SecurityException("secret-leak"));
        ctx.manager.clip = clipOf("text/plain", dQuery); expectStatus(performSync(cb, readReq, owner), "denied", false);

        Uri ioErr = putDoc(ctx, "io-err", "text/plain", null, null); AtomicBoolean ioClosed = new AtomicBoolean();
        ctx.resolver.streams.put(ioErr, () -> new InputStream() { @Override public int read() throws IOException { throw new IOException("secret-leak"); } @Override public void close() { ioClosed.set(true); } });
        ctx.manager.clip = clipOf("text/plain", ioErr); expectStatus(performSync(cb, readReq, owner), "failed", false); check(ioClosed.get(), "io closed");
        ctx.manager.clip = clipOf("text/plain", putDoc(ctx, "null-stream", "text/plain", null, null)); expectStatus(performSync(cb, readReq, owner), "failed", false);

        ctx.manager.onRead = () -> { throw new SecurityException("secret-leak"); }; expectStatus(performSync(cb, readReq, owner), "denied", false);
        ctx.manager.onRead = () -> { throw new IllegalStateException("secret-leak"); }; expectStatus(performSync(cb, readReq, owner), "failed", false);
        ctx.manager.onRead = () -> {};

        Queue<Runnable> wq = new ArrayDeque<>(), mq = new ArrayDeque<>();
        ClipboardAccess async = new ClipboardAccess(ctx, wq::add, mq::add);
        ctx.manager.clip = clipOf("text/plain", validUri, validUri);
        int tqb = ctx.resolver.typeQueries, sob = ctx.resolver.streamOpens, gLost = gen.incrementAndGet(); JSONObject[] aOut = new JSONObject[1];
        async.perform(readReq, new ClipboardAccess.Owner(() -> gen.get() == gLost, focused::get), v -> aOut[0] = v);
        gen.incrementAndGet(); CompletableFuture.runAsync(wq.remove()).get();
        check(ctx.resolver.typeQueries == tqb && ctx.resolver.streamOpens == sob, "queued focus loss");
        mq.remove().run(); expectStatus(aOut[0], "cancelled", false);

        int gMid = gen.incrementAndGet(), omb = ctx.resolver.streamOpens;
        ctx.resolver.onOpenStream = () -> gen.incrementAndGet();
        expectStatus(performSync(cb, readReq, new ClipboardAccess.Owner(() -> gen.get() == gMid, focused::get)), "cancelled", false);
        ctx.resolver.onOpenStream = () -> {};
        check(ctx.resolver.streamOpens == omb + 1, "mid-batch cancel");
    }
    static void testGoWireRoundTrip(File root, String goWireInput) throws Exception {
        File cacheDir = new File(root, "roundtrip"); cacheDir.mkdirs();
        Context ctx = createContext(cacheDir, true, true, true);
        ClipboardAccess cb = new ClipboardAccess(ctx, Runnable::run, Runnable::run);
        ClipboardAccess.Owner owner = new ClipboardAccess.Owner(() -> true, () -> true);
        JSONObject env = new JSONObject(goWireInput);
        JSONObject wr = performSync(cb, env.optJSONObject("roundTrip"), owner);
        JSONObject rr = performSync(cb, JSON.object("operation", "read-files"), owner);
        JSONObject qwr = performSync(cb, env.optJSONObject("quotedMediaType"), owner);
        JSONObject qrr = performSync(cb, JSON.object("operation", "read-files"), owner);
        ctx.manager.clip = clipOf("text/plain", putText(ctx, "nbsp", "text/plain", "\u00A0", "nbsp"), putText(ctx, "emsp", "text/plain", "\u2003", "emsp"), putText(ctx, "ideo", "text/plain", "\u3000", "ideo"));
        JSONObject urr = performSync(cb, JSON.object("operation", "read-files"), owner);
        JSONArray bw = env.optJSONArray("unicodeBlankWrites");
        List<JSONObject> brs = new ArrayList<>();
        for (int i = 0; i < bw.length(); i++) brs.add(performSync(cb, bw.optJSONObject(i), owner));
        cb.dispose();
        for (JSONObject o : List.of(wr, rr, qwr, qrr, urr)) System.out.println(o.toString());
        for (JSONObject o : brs) System.out.println(o.toString());
    }
}
`
