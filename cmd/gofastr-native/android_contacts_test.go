package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidContactsPicker(t *testing.T) {
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidContactsPicker.java"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(fixture)
	for _, class := range []string{"Contacts", "JSON"} {
		data, err := renderandroid.Sources.ReadFile(class + ".java")
		if err != nil {
			t.Fatal(err)
		}
		// Only substitute the Android/JSON environment. Run the production
		// picker, result parser and settlement logic on the JVM.
		body := strings.TrimPrefix(string(data), "\ufeff")
		start := strings.Index(body, "final class "+class+" {")
		if start < 0 {
			t.Fatalf("missing %s class", class)
		}
		source = strings.Replace(source, "// "+class+"_SOURCE", "static "+body[start:], 1)
	}
	path := filepath.Join(t.TempDir(), "AndroidContactsPicker.java")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd := exec.Command(java, "-Dfile.encoding=UTF-8", path)
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("contact picker fixture: %v\nstdout:\n%s\nstderr:\n%s", err, output, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	requests := []contacts.Request{
		{Fields: []contacts.Field{contacts.Email}},
		{Multiple: true, Fields: []contacts.Field{contacts.Phone, contacts.Email, contacts.Postal, contacts.Organization}},
		{Multiple: true},
	}
	if len(lines) != len(requests) {
		t.Fatalf("got %d wire results, want %d", len(lines), len(requests))
	}
	for i, line := range lines {
		var result nativeui.ServiceResult
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode result %d: %v", i, err)
		}
		if result.Status != nativeui.EffectCompleted {
			t.Fatalf("result %d: got status %q", i, result.Status)
		}
		if err := requests[i].Accept(result.Contacts); err != nil {
			t.Fatalf("invalid contacts/v1 result %d: %v", i, err)
		}
	}
}

func TestAndroidContactsBuildGating(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.Contacts = enabled
		if err := validateDeviceFeatures(a, "android-emu"); err != nil {
			t.Fatalf("enabled=%t: %v", enabled, err)
		}
		if err := validateDeviceFeatures(a, "android-device"); err != nil {
			t.Fatalf("enabled=%t android-device: %v", enabled, err)
		}
		manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		wellFormed(t, "Android contacts manifest", manifest)
		for _, value := range []string{
			`android.permission.READ_CONTACTS`,
			`<provider android:authorities="com.android.contacts" />`,
			`vnd.android.cursor.dir/contact`,
		} {
			if strings.Contains(string(manifest), value) != enabled {
				t.Errorf("contacts enabled=%t: wrong manifest declaration for %q", enabled, value)
			}
		}
		for _, forbidden := range []string{"WRITE_CONTACTS", "GET_ACCOUNTS"} {
			if strings.Contains(string(manifest), forbidden) {
				t.Errorf("contacts manifest must never declare %s", forbidden)
			}
		}
		host, err := render("templates/android/NativeActivity.java.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		wantHook := "boolean contactsProviderEnabled() { return " + strconv.FormatBool(enabled) + "; }"
		if !strings.Contains(string(host), wantHook) {
			t.Errorf("generated host missing %q", wantHook)
		}
		if enabled {
			for _, platform := range []string{"ios-sim", "ios-device", "windows", "macos", "linux"} {
				if validateDeviceFeatures(a, platform) == nil {
					t.Errorf("--contacts accepted on %s", platform)
				}
			}
			webview := a
			webview.Renderer = "webview"
			if validateDeviceFeatures(webview, "android-emu") == nil {
				t.Error("--contacts accepted on webview renderer")
			}
		}
	}

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"doctor", "--platform", "android-emu", "--contacts"}, &stdout, &stderr); code != 2 {
		t.Fatalf("doctor accepted --contacts: code=%d stderr=%s", code, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"build", "--platform", "windows", "--renderer", "native", "--pkg", "../../examples/notes/notesnative", "--contacts", "--dry-run"}, &stdout, &stderr); code != 2 {
		t.Fatalf("desktop accepted --contacts: code=%d stderr=%s", code, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	outDir := filepath.Join(t.TempDir(), "unwritten")
	if code := run(context.Background(), []string{"build", "--platform", "android-emu", "--renderer", "native", "--pkg", "../../examples/notes/notesnative", "--contacts", "--out", outDir, "--dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("native Android dry-run with --contacts failed: code=%d stderr=%s", code, &stderr)
	}
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote output directory")
	}
}

func TestAndroidContactsHostWiring(t *testing.T) {
	activityBytes, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	servicesBytes, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(activityBytes)
	services := string(servicesBytes)

	for _, tc := range []struct {
		name, source, start, end, want string
	}{
		{"default hook false", activity, "protected boolean calendarProviderEnabled()", "protected boolean secureStorageEnabled()", "protected boolean contactsProviderEnabled() { return false; }"},
		{"discovery wiring", activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);", "List<String> contactModes = Contacts.modes(this, contactsProviderEnabled());"},
		{"protected screen lock", activity, "private void lockProtectedFrames()", "private void reopenLocked()", "services.cancelContacts();"},
		{"Services constructor", services, "Services(GofastrActivity host,", "boolean supportsFileStreams()", "this.contacts=new Contacts(host,host.workers,host.contactsProviderEnabled());"},
		{"Services run gate", services, `else if(request.has("contacts"))`, `else if(request.has("extension"))`, `contacts.start(request.getJSONObject("contacts"),admittedAction && foreground,owner,taskCallback(this::finish));`},
		{"Services back", services, "boolean back()", "void resume()", "contacts.cancel()"},
		{"Services resume", services, "void resume()", "void pause()", "contacts.resume();"},
		{"Services pause", services, "void pause()", "void stopped()", "contacts.pause();"},
		{"Services stopped", services, "void stopped()", "void ownerLost(", "contacts.stopped();"},
		{"Services ownerLost", services, "void ownerLost(", "void save(", "contacts.ownerLost(owner);"},
		{"Services dispose", services, "void dispose()", "void activityResult(", "contacts.dispose();"},
		{"Services activityResult", services, "void activityResult(", "void permissionsResult(", "if(contacts.activityResult(code,status,data))return;"},
		{"Services permissionsResult", services, "void permissionsResult(", "\n}", "if(contacts.permissionsResult(code,grants))return;"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			section := androidJavaSection(t, tc.source, tc.start, tc.end)
			if !strings.Contains(section, tc.want) {
				t.Errorf("missing %q in:\n%s", tc.want, section)
			}
		})
	}
}

func TestAndroidContactsExpandedProvider(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	contactsSource, err := renderandroid.Sources.ReadFile("Contacts.java")
	if err != nil {
		t.Fatal(err)
	}
	jsonSource, err := renderandroid.Sources.ReadFile("JSON.java")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(contactsSource), "android.util.Log") {
		t.Fatal("Contacts.java must not log contact data")
	}

	dir := t.TempDir()
	files := map[string]string{
		"dev/gofastr/nativeui/Contacts.java":              string(contactsSource),
		"dev/gofastr/nativeui/JSON.java":                  string(jsonSource),
		"dev/gofastr/nativeui/ContactsExpandedCheck.java": androidContactsExpandedCheck,
		"android/Manifest.java": `package android;
public final class Manifest {
    public static final class permission {
        public static final String READ_CONTACTS = "android.permission.READ_CONTACTS";
    }
}`,
		"android/os/Build.java": `package android.os;
public class Build {
    public static class VERSION {
        public static int SDK_INT = 34;
    }
}`,
		"android/os/Process.java": `package android.os;
public class Process {
    public static int myPid() { return 101; }
    public static int myUid() { return 202; }
}`,
		"android/os/OperationCanceledException.java": `package android.os;
public class OperationCanceledException extends RuntimeException {}`,
		"android/os/CancellationSignal.java": `package android.os;
public class CancellationSignal {
    private volatile boolean canceled;
    public void cancel() { canceled = true; }
    public boolean isCanceled() { return canceled; }
    public void throwIfCanceled() { if (canceled) throw new OperationCanceledException(); }
}`,
		"android/net/Uri.java": `package android.net;
import java.util.List;
public class Uri {
    public final String raw;
    private final java.net.URI parsed;
    public Uri(String raw) { this.raw = raw; this.parsed = java.net.URI.create(raw); }
    public static Uri withAppendedPath(Uri base, String path) { return new Uri(base.raw + "/" + path); }
    public String getScheme() { return parsed.getScheme(); }
    public String getEncodedAuthority() { return parsed.getRawAuthority(); }
    public String getEncodedPath() { return parsed.getRawPath(); }
    public String getEncodedQuery() { return parsed.getRawQuery(); }
    public String getEncodedFragment() { return parsed.getRawFragment(); }
    public List<String> getPathSegments() { return List.of(parsed.getPath().substring(1).split("/")); }
    public String getLastPathSegment() { List<String> s = getPathSegments(); return s.get(s.size() - 1); }
    @Override public boolean equals(Object o) { return o instanceof Uri && raw.equals(((Uri) o).raw); }
    @Override public int hashCode() { return raw.hashCode(); }
    @Override public String toString() { return raw; }
}`,
		"android/content/ActivityNotFoundException.java": `package android.content;
public class ActivityNotFoundException extends RuntimeException {}`,
		"android/content/Intent.java": `package android.content;
import android.content.pm.PackageManager;
import android.net.Uri;
import java.util.*;
public class Intent {
    public static final String ACTION_PICK = "android.intent.action.PICK";
    public static final String EXTRA_ALLOW_MULTIPLE = "android.intent.extra.ALLOW_MULTIPLE";
    public static final int FLAG_GRANT_READ_URI_PERMISSION = 1;
    public final String action;
    public final Uri data;
    public String type;
    public String packageName, className;
    public final Map<String, Object> extras = new HashMap<>();
    public Intent(String action) { this(action, null); }
    public Intent(String action, Uri data) { this.action = action; this.data = data; }
    public Intent setType(String type) { this.type = type; return this; }
    public Intent setClassName(String pkg, String cls) { packageName = pkg; className = cls; return this; }
    public Intent putExtra(String key, Object value) { extras.put(key, value); return this; }
    public Intent putStringArrayListExtra(String key, ArrayList<String> list) { return putExtra(key, list); }
    public Object resolveActivity(PackageManager pm) { return pm.resolveActivity(this, PackageManager.MATCH_DEFAULT_ONLY); }
    public Uri getData() { return data; }
}`,
		"android/content/pm/ResolveInfo.java": `package android.content.pm;
public class ResolveInfo {
    public static class ActivityInfo {
        public String packageName, name;
        public boolean exported = true;
    }
    public final ActivityInfo activityInfo = new ActivityInfo();
    public ResolveInfo(String pkg, String cls) { activityInfo.packageName = pkg; activityInfo.name = cls; }
}`,
		"android/content/pm/PackageManager.java": `package android.content.pm;
import android.content.Intent;
import android.provider.ContactsContract;
import java.util.*;
public class PackageManager {
    public static final int MATCH_DEFAULT_ONLY = 1;
    public static final int MATCH_SYSTEM_ONLY = 2;
    public static final int PERMISSION_GRANTED = 0;
    public static final int PERMISSION_DENIED = -1;
    public boolean session;
    public boolean hasContactsProvider;
    public boolean revokedByPolicy;
    public boolean untrustedContactPicker;
    public final Set<Object> activities = new HashSet<>();
    public int resolveProviderCalls;
    public Object resolveContentProvider(String authority, int flags) {
        resolveProviderCalls++;
        return hasContactsProvider && "com.android.contacts".equals(authority) ? this : null;
    }
    public boolean isPermissionRevokedByPolicy(String permission, String pkg) {
        return revokedByPolicy;
    }
    public Object resolveActivity(Intent intent, int flags) {
        if ("android.provider.action.PICK_CONTACTS".equals(intent.action)) {
            return session && android.os.Build.VERSION.SDK_INT >= 37 ? this : null;
        }
        return activities.contains(intent.data == null ? intent.type : intent.data) ? this : null;
    }
    public List<ResolveInfo> queryIntentActivities(Intent intent, int flags) {
        if (!ContactsContract.Contacts.CONTENT_URI.equals(intent.data) || !activities.contains(intent.data)) {
            return List.of();
        }
        List<ResolveInfo> matches = new ArrayList<>();
        if ((flags & MATCH_SYSTEM_ONLY) == 0) matches.add(new ResolveInfo("third.party", "ThirdPartyPicker"));
        matches.add(new ResolveInfo("android", "ForwardIntentToManagedProfile"));
        if (!untrustedContactPicker) matches.add(new ResolveInfo("system.contacts", "SystemPicker"));
        return matches;
    }
}`,
		"android/database/Cursor.java": `package android.database;
import java.util.*;
public class Cursor implements AutoCloseable {
    public static final int FIELD_TYPE_INTEGER = 1;
    public final List<Map<String, Object>> rows;
    public final List<String> columns;
    public boolean closed;
    public int rowsVisited;
    int index = -1;
    public Cursor(List<Map<String, Object>> rows, List<String> columns) {
        this.rows = rows;
        this.columns = columns;
    }
    public boolean moveToNext() {
        if (++index >= rows.size()) return false;
        rowsVisited++;
        return true;
    }
    public String[] getColumnNames() { return columns.toArray(new String[0]); }
    private Object get(int column) { return rows.get(index).get(columns.get(column)); }
    public boolean isNull(int column) { return get(column) == null; }
    public int getType(int column) { return get(column) instanceof Number ? FIELD_TYPE_INTEGER : 0; }
    public String getString(int column) { Object v = get(column); return v == null ? null : v.toString(); }
    public int getInt(int column) { return ((Number) get(column)).intValue(); }
    public long getLong(int column) { return ((Number) get(column)).longValue(); }
    @Override public void close() { closed = true; }
}`,
		"android/content/ContentProviderClient.java": `package android.content;
import android.database.Cursor;
import android.net.Uri;
import android.os.CancellationSignal;
import java.util.*;
public class ContentProviderClient implements AutoCloseable {
    public interface Handler {
        Cursor query(Uri uri, String[] projection, String selection, String[] args, String sort, CancellationSignal signal);
    }
    public final Handler handler;
    public boolean closed;
    public ContentProviderClient(Handler handler) { this.handler = handler; }
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String sort) {
        return handler.query(uri, projection, selection, args, sort, null);
    }
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String sort, CancellationSignal signal) {
        if (signal != null) signal.throwIfCanceled();
        return handler.query(uri, projection, selection, args, sort, signal);
    }
    @Override public void close() { closed = true; }
}`,
		"android/content/ContentResolver.java": `package android.content;
import android.net.Uri;
public class ContentResolver {
    public ContentProviderClient provider;
    public int acquired;
    public ContentProviderClient acquireUnstableContentProviderClient(Uri uri) {
        acquired++;
        return provider;
    }
    public ContentProviderClient acquireUnstableContentProviderClient(String authority) {
        acquired++;
        return provider;
    }
}`,
		"android/content/Context.java": `package android.content;
import android.content.pm.PackageManager;
import android.net.Uri;
public class Context {
    public final PackageManager pm = new PackageManager();
    public final ContentResolver resolver = new ContentResolver();
    public int readContactsGrant = PackageManager.PERMISSION_DENIED;
    public int checkPermissionCalls;
    public Uri grantedUri;
    public String getPackageName() { return "dev.gofastr.test"; }
    public PackageManager getPackageManager() { return pm; }
    public Object getResources() { return null; }
    public ContentResolver getContentResolver() { return resolver; }
    public int checkSelfPermission(String permission) {
        checkPermissionCalls++;
        return readContactsGrant;
    }
    public int checkUriPermission(Uri uri, int pid, int uid, int flags) {
        return grantedUri != null && grantedUri.equals(uri) ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED;
    }
}`,
		"android/app/Activity.java": `package android.app;
import android.content.Context;
import android.content.Intent;
import java.util.*;
public class Activity extends Context {
    public static final int RESULT_OK = -1;
    public static final int RESULT_CANCELED = 0;
    public Intent lastIntent;
    public int lastCode;
    public int launches;
    public int permissionRequests;
    public String[] lastPermissions;
    public int lastPermissionCode;
    public final Queue<Runnable> uiQueue = new ArrayDeque<>();
    public boolean deferUi;
    public void startActivityForResult(Intent intent, int code) {
        lastIntent = intent;
        lastCode = code;
        launches++;
    }
    public void requestPermissions(String[] permissions, int code) {
        permissionRequests++;
        lastPermissions = permissions;
        lastPermissionCode = code;
    }
    public void runOnUiThread(Runnable r) {
        if (deferUi) uiQueue.add(r);
        else r.run();
    }
}`,
		"android/widget/Button.java": `package android.widget;
public class Button {
    public boolean enabled = true;
    public CharSequence text = "";
    public void setEnabled(boolean e) { enabled = e; }
    public void setText(CharSequence t) { text = t; }
}`,
		"android/widget/ListView.java": `package android.widget;
public class ListView {
    public void setItemChecked(int pos, boolean checked) {}
}`,
		"android/app/AlertDialog.java": `package android.app;
import android.content.Context;
import android.widget.Button;
import android.widget.ListView;
public class AlertDialog {
    public static final int BUTTON_POSITIVE = -1;
    public ListView getListView() { return new ListView(); }
    public Button getButton(int which) { return new Button(); }
    public void show() {}
    public void dismiss() {}
    public interface OnMultiChoiceClickListener { void onClick(Object dialog, int which, boolean isChecked); }
    public interface OnClickListener { void onClick(Object dialog, int which); }
    public interface OnCancelListener { void onCancel(Object dialog); }
    public static class Builder {
        public Builder(Context c) {}
        public Builder setTitle(CharSequence t) { return this; }
        public Builder setMultiChoiceItems(CharSequence[] items, boolean[] checked, OnMultiChoiceClickListener l) { return this; }
        public Builder setPositiveButton(CharSequence t, OnClickListener l) { return this; }
        public Builder setNegativeButton(CharSequence t, OnClickListener l) { return this; }
        public Builder setOnCancelListener(OnCancelListener l) { return this; }
        public AlertDialog create() { return new AlertDialog(); }
    }
}`,
		"android/provider/ContactsContract.java": `package android.provider;
import android.net.Uri;
public final class ContactsContract {
    public static final String AUTHORITY = "com.android.contacts";
    public static final class Contacts {
        public static final Uri CONTENT_URI = new Uri("content://com.android.contacts/contacts");
        public static final Uri CONTENT_LOOKUP_URI = Uri.withAppendedPath(CONTENT_URI, "lookup");
        public static Uri getLookupUri(long id, String key) {
            return Uri.withAppendedPath(Uri.withAppendedPath(CONTENT_LOOKUP_URI, key), Long.toString(id));
        }
        public static boolean isEnterpriseContactId(long id) { return id >= 1_000_000_000; }
        public static final String _ID = "_id";
        public static final String LOOKUP_KEY = "lookup";
        public static final String DISPLAY_NAME_PRIMARY = "display_name";
    }
    public static final class Data {
        public static final Uri CONTENT_URI = new Uri("content://com.android.contacts/data");
        public static final String CONTACT_ID = "contact_id";
        public static final String MIMETYPE = "mimetype";
        public static final String DATA1 = "data1";
        public static final String DATA2 = "data2";
        public static final String DATA3 = "data3";
    }
    public static final class CommonDataKinds {
        public static final class Phone {
            public static final String CONTENT_ITEM_TYPE = "vnd.android.cursor.item/phone_v2";
            public static final String DISPLAY_NAME = Contacts.DISPLAY_NAME_PRIMARY;
            public static final Uri CONTENT_URI = new Uri("content://com.android.contacts/data/phones");
            public static CharSequence getTypeLabel(Object res, int type, String label) {
                return type == 0 && label != null ? label : "Mobile";
            }
        }
        public static final class Email {
            public static final String CONTENT_ITEM_TYPE = "vnd.android.cursor.item/email_v2";
            public static final Uri CONTENT_URI = new Uri("content://com.android.contacts/data/emails");
            public static CharSequence getTypeLabel(Object res, int type, String label) {
                return type == 0 && label != null ? label : "Work";
            }
        }
        public static final class StructuredPostal {
            public static final String CONTENT_TYPE = "vnd.android.cursor.dir/postal-address_v2";
            public static final String CONTENT_ITEM_TYPE = "vnd.android.cursor.item/postal-address_v2";
            public static final String FORMATTED_ADDRESS = Data.DATA1;
            public static final String DISPLAY_NAME = Contacts.DISPLAY_NAME_PRIMARY;
        }
        public static final class Organization {
            public static final String CONTENT_ITEM_TYPE = "vnd.android.cursor.item/organization";
        }
        public static final class StructuredName {
            public static final String CONTENT_ITEM_TYPE = "vnd.android.cursor.item/name";
            public static final String GIVEN_NAME = Data.DATA2;
            public static final String FAMILY_NAME = Data.DATA3;
        }
    }
}`,
		"org/json/JSONException.java": `package org.json;
public class JSONException extends Exception {
    public JSONException(String message) { super(message); }
}`,
		"org/json/JSONObject.java": `package org.json;
import java.util.*;
public class JSONObject {
    final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(Map<String, ?> values) { fields.putAll(values); }
    public JSONObject(String unused) { throw new UnsupportedOperationException(); }
    public JSONObject put(String name, Object value) { fields.put(name, value); return this; }
    public JSONObject optJSONObject(String name) { return (JSONObject) fields.get(name); }
    public JSONArray optJSONArray(String name) { return (JSONArray) fields.get(name); }
    public String optString(String name) { Object v = fields.get(name); return v == null ? "" : v.toString(); }
    public boolean optBoolean(String name) { Object v = fields.get(name); return v instanceof Boolean && (Boolean) v; }
    public boolean has(String name) { return fields.containsKey(name); }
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
            else out.append(c);
        }
        return out.append('"').toString();
    }
}`,
		"org/json/JSONArray.java": `package org.json;
import java.util.*;
public class JSONArray {
    final List<Object> values = new ArrayList<>();
    public JSONArray put(Object value) { values.add(value); return this; }
    public int length() { return values.size(); }
    public String optString(int index) { Object v = values.get(index); return v == null ? "" : v.toString(); }
    public JSONObject optJSONObject(int index) { return (JSONObject) values.get(index); }
    @Override public String toString() {
        StringJoiner j = new StringJoiner(",", "[", "]");
        values.forEach(v -> j.add(JSONObject.encode(v)));
        return j.toString();
    }
}`,
	}
	var sources []string
	for rel, body := range files {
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
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("javac expanded contacts checks: %v\n%s", err, output)
	}
	for _, tc := range []struct {
		name   string
		status nativeui.EffectStatus
		count  int
	}{
		{name: "untrusted-picker", status: nativeui.EffectUnsupported},
		{name: "invalid-picker-result", status: nativeui.EffectFailed},
		{name: "stale-selection", status: nativeui.EffectCompleted, count: 1},
		{name: "candidate-scan-limit", status: nativeui.EffectCompleted, count: contacts.MaxContacts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output, err := exec.Command(java, "-Dfile.encoding=UTF-8", "-cp", classes,
				"dev.gofastr.nativeui.ContactsExpandedCheck", tc.name).CombinedOutput()
			if err != nil {
				t.Fatalf("expanded contacts %s: %v\n%s", tc.name, err, output)
			}
			var result nativeui.ServiceResult
			if err := json.Unmarshal(output, &result); err != nil {
				t.Fatalf("decode %s outcome: %v\n%s", tc.name, err, output)
			}
			if result.Status != tc.status {
				t.Fatalf("status = %q, want %q", result.Status, tc.status)
			}
			if tc.count == 0 {
				if result.Contacts != nil || result.Message == "" {
					t.Fatal("rejected selection must carry only a status and message")
				}
				return
			}
			request := contacts.Request{Multiple: true, Fields: []contacts.Field{contacts.Phone}}
			if err := request.Accept(result.Contacts); err != nil {
				t.Fatal(err)
			}
			if got := len(result.Contacts.Contacts); got != tc.count {
				t.Fatalf("contact count = %d, want %d", got, tc.count)
			}
			if tc.name == "stale-selection" {
				contact := result.Contacts.Contacts[0]
				if contact.GivenName != "Current name" || len(contact.Phones) != 1 || contact.Phones[0].Value != "+1-555-0102" {
					t.Fatalf("contact result used stale identity or data: %+v", contact)
				}
			}
		})
	}
	var stderr strings.Builder
	cmd := exec.Command(java, "-Dfile.encoding=UTF-8", "-cp", classes, "dev.gofastr.nativeui.ContactsExpandedCheck")
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("expanded contacts checks failed: %v\nstdout:\n%s\nstderr:\n%s", err, output, stderr.String())
	}

	// Validate every completed JSON wire payload emitted by the JVM fixture against Go's contacts contract.
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	expectedRequests := []contacts.Request{
		{Fields: []contacts.Field{contacts.Phone}},
		{Fields: []contacts.Field{contacts.Phone, contacts.Email, contacts.Postal, contacts.Organization}},
		{Fields: []contacts.Field{contacts.Phone, contacts.Organization}},
		{},
		{Multiple: true, Fields: []contacts.Field{contacts.Phone, contacts.Email, contacts.Postal, contacts.Organization}},
		{Multiple: true, Fields: []contacts.Field{contacts.Phone}},
	}
	if len(lines) != len(expectedRequests) {
		t.Fatalf("got %d completed wire payloads, want %d:\n%s", len(lines), len(expectedRequests), string(output))
	}
	for i, line := range lines {
		var result nativeui.ServiceResult
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode payload %d: %v\n%s", i, err, line)
		}
		if result.Status != nativeui.EffectCompleted {
			t.Fatalf("payload %d status=%q", i, result.Status)
		}
		if err := expectedRequests[i].Accept(result.Contacts); err != nil {
			t.Fatalf("Go contract rejected payload %d: %v\n%s", i, err, line)
		}
	}
}

const androidContactsExpandedCheck = `package dev.gofastr.nativeui;

import android.Manifest;
import android.app.Activity;
import android.content.ContentProviderClient;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.net.Uri;
import android.os.CancellationSignal;
import android.provider.ContactsContract;
import android.provider.ContactsContract.CommonDataKinds.Email;
import android.provider.ContactsContract.CommonDataKinds.Organization;
import android.provider.ContactsContract.CommonDataKinds.Phone;
import android.provider.ContactsContract.CommonDataKinds.StructuredName;
import android.provider.ContactsContract.CommonDataKinds.StructuredPostal;
import android.provider.ContactsContract.Data;
import org.json.JSONArray;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.function.Consumer;

public class ContactsExpandedCheck {
    static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    static JSONObject req(boolean multiple, String... fields) {
        JSONArray arr = new JSONArray();
        for (String f : fields) arr.put(f);
        return JSON.object("multiple", multiple, "fields", arr);
    }

    static Map<String, Object> contactRow(long id, String lookup, String display) {
        Map<String, Object> m = new HashMap<>();
        m.put(ContactsContract.Contacts._ID, id);
        m.put(ContactsContract.Contacts.LOOKUP_KEY, lookup);
        m.put(ContactsContract.Contacts.DISPLAY_NAME_PRIMARY, display);
        return m;
    }

    static Map<String, Object> dataRow(long contactId, String mime, Object d1, Object d2, Object d3) {
        Map<String, Object> m = new HashMap<>();
        m.put(Data.CONTACT_ID, contactId);
        m.put(ContactsContract.Contacts.LOOKUP_KEY, "lk-" + contactId);
        m.put(Data.MIMETYPE, mime);
        m.put(Data.DATA1, d1);
        m.put(Data.DATA2, d2);
        m.put(Data.DATA3, d3);
        return m;
    }

    static JSONObject take(List<JSONObject> results, String status) {
        check(results.size() == 1, "expected 1 outcome, got " + results);
        JSONObject out = results.remove(0);
        check(status.equals(out.optString("status")), "expected " + status + ", got " + out);
        check(out.has("contacts") == "completed".equals(status), "unexpected contacts payload in " + out);
        return out;
    }

    static void drain(Queue<Runnable> work) {
        while (!work.isEmpty()) work.remove().run();
    }

    public static void main(String[] args) {
        if (args.length > 0) {
            switch (args[0]) {
                case "untrusted-picker": testUntrustedPicker(); return;
                case "invalid-picker-result": testInvalidPickerResults(); return;
                case "stale-selection": testStaleSelection(); return;
                case "candidate-scan-limit": testCandidateScanLimit(); return;
                default: throw new AssertionError("unknown scenario");
            }
        }
        testDefaultPermissionFreeMode();
        testDiscoveryWithoutPrompting();
        testAdmittedForegroundGate();
        testPermissionFlows();
        testSingleMultiFieldAndBounds();
        testMultipleSelectionAndCap();
        testLifecycleCancellationAndErrors();
    }

    static Activity providerHost() {
        Activity host = new Activity();
        host.pm.hasContactsProvider = true;
        host.pm.activities.add(ContactsContract.Contacts.CONTENT_URI);
        host.readContactsGrant = PackageManager.PERMISSION_GRANTED;
        return host;
    }

    static void testUntrustedPicker() {
        Activity host = providerHost();
        host.pm.untrustedContactPicker = true;
        List<JSONObject> results = new ArrayList<>();
        Contacts contacts = new Contacts(host, Runnable::run, true);
        contacts.start(req(false, "phone", "email"), results::add);
        check(host.launches == 0 && host.resolver.acquired == 0, "launched an untrusted or cross-profile picker");
        System.out.println(take(results, "unsupported"));
    }

    static void testInvalidPickerResults() {
        Activity host = providerHost();
        List<JSONObject> results = new ArrayList<>();
        long enterpriseId = 1_000_000_007L;
        Uri enterpriseUri = ContactsContract.Contacts.getLookupUri(enterpriseId, "c-lk-7");
        int[] queries = {0};
        int[] dataQueries = {0};
        host.resolver.provider = new ContentProviderClient((uri, proj, sel, args, sort, sig) -> {
            queries[0]++;
            if (Data.CONTENT_URI.equals(uri)) {
                dataQueries[0]++;
                return new Cursor(List.of(dataRow(7, Phone.CONTENT_ITEM_TYPE, "+1-555-0700", 0, "Home")), List.of(proj));
            }
            if (enterpriseUri.equals(uri)) {
                return new Cursor(List.of(contactRow(enterpriseId, "c-lk-7", "Work contact")), List.of(proj));
            }
            return new Cursor(List.of(contactRow(7, "lk-7", "Ada")), List.of(proj));
        });
        Contacts contacts = new Contacts(host, Runnable::run, true);
        List<String> invalid = List.of(
            "content://example.invalid/contacts/7",
            "content://10@" + ContactsContract.AUTHORITY + "/contacts/7",
            "content://com.android.contacts/data/7",
            "content://com.android.contacts/contacts",
            "content://com.android.contacts/contacts/7?directory=2",
            "content://com.android.contacts/contacts/7#fragment",
            "content://com.android.contacts/contacts/8",
            "content://com.android.contacts/contacts/lookup/lk-8/7",
            "content://com.android.contacts/contacts/lookup/lk-7/8",
            enterpriseUri.toString()
        );
        JSONObject rejected = null;
        for (int i = 0; i < invalid.size(); i++) {
            Uri uri = new Uri(invalid.get(i));
            contacts.start(req(false, "phone", "email"), results::add);
            check(contacts.activityResult(host.lastCode, Activity.RESULT_OK, new Intent(null, uri)), "result lost");
            check(dataQueries[0] == 0, "rejected picker result reached the Data query");
            if (i < 6) check(queries[0] == 0, "invalid source was queried");
            rejected = take(results, "failed");
            check("The selected contacts could not be read.".equals(rejected.optString("message")), "source error changed");
        }
        int before = queries[0];
        contacts.start(req(false, "phone", "email"), results::add);
        host.readContactsGrant = PackageManager.PERMISSION_DENIED;
        contacts.activityResult(host.lastCode, Activity.RESULT_OK,
            new Intent(null, new Uri("content://com.android.contacts/contacts/7")));
        take(results, "denied");
        check(queries[0] == before, "queried a result after READ_CONTACTS was revoked");
        check("system.contacts".equals(host.lastIntent.packageName) && "SystemPicker".equals(host.lastIntent.className),
            "expanded picker was not bound to the resolved system activity");
        System.out.println(rejected);
    }

    static void testStaleSelection() {
        Activity host = providerHost();
        List<JSONObject> results = new ArrayList<>();
        Queue<Runnable> work = new ArrayDeque<>();
        Map<String, Object> original = contactRow(1, "lk-1", "Old identity");
        Map<String, Object> replacement = contactRow(1, "replacement", "Different person");
        List<Map<String, Object>> providerContacts = new ArrayList<>(List.of(
            original, contactRow(2, "lk-2", "Old name")));
        Uri stale = ContactsContract.Contacts.getLookupUri(1, "lk-1");
        Uri current = ContactsContract.Contacts.getLookupUri(2, "lk-2");
        List<String[]> dataQueries = new ArrayList<>();
        host.resolver.provider = new ContentProviderClient((uri, proj, sel, args, sort, sig) -> {
            if (ContactsContract.Contacts.CONTENT_URI.equals(uri)) return new Cursor(providerContacts, List.of(proj));
            if (stale.equals(uri)) return new Cursor(List.of(providerContacts.get(0)), List.of(proj));
            if (current.equals(uri)) return new Cursor(List.of(providerContacts.get(1)), List.of(proj));
            check(Data.CONTENT_URI.equals(uri), "unexpected query URI");
            dataQueries.add(args);
            Map<String, Object> wrongIdentity = dataRow(2, Phone.CONTENT_ITEM_TYPE, "+1-555-9999", 0, "Other");
            wrongIdentity.put(ContactsContract.Contacts.LOOKUP_KEY, "replaced-after-lookup");
            return new Cursor(List.of(
                wrongIdentity, dataRow(1, Phone.CONTENT_ITEM_TYPE, "+1-555-0101", 0, "Old"),
                dataRow(2, Phone.CONTENT_ITEM_TYPE, "+1-555-0102", 0, "Home")), List.of(proj));
        });
        final List<Contacts.ContactSummary>[] presented = new List[1];
        final Consumer<List<Contacts.ContactSummary>>[] confirmRef = new Consumer[1];
        Contacts contacts = new Contacts(host, work::add, true, (h, shown, limit, confirm, cancel) -> {
            presented[0] = shown;
            confirmRef[0] = confirm;
            return () -> {};
        });
        contacts.start(req(true, "phone"), results::add);
        drain(work);
        check(dataQueries.isEmpty(), "Data queried before confirmation");
        providerContacts.set(0, replacement);
        providerContacts.set(1, contactRow(2, "lk-2", "Current name"));
        confirmRef[0].accept(presented[0]);
        drain(work);
        check(dataQueries.size() == 1 && !List.of(dataQueries.get(0)).contains("1")
            && List.of(dataQueries.get(0)).containsAll(List.of("2", "lk-2")), "Data query included a stale or unverified identity");
        JSONObject result = take(results, "completed");
        providerContacts.set(0, original);
        contacts.start(req(true, "phone"), results::add);
        drain(work);
        providerContacts.set(0, replacement);
        confirmRef[0].accept(List.of(presented[0].get(0)));
        drain(work);
        take(results, "cancelled");
        check(dataQueries.size() == 1, "all-stale selection reached Data");
        System.out.println(result);
    }

    static void testCandidateScanLimit() {
        Activity host = providerHost();
        List<JSONObject> results = new ArrayList<>();
        List<Map<String, Object>> rows = new ArrayList<>();
        for (int i = 1; i <= 55; i++) rows.add(contactRow(i, "lk-" + i, "Person " + i));
        Map<String, Object> nullId = contactRow(1, "missing-id", "Missing ID");
        nullId.remove(ContactsContract.Contacts._ID);
        rows.add(nullId);
        rows.add(contactRow(-1, "invalid-id", "Invalid ID"));
        Map<String, Object> textId = contactRow(1, "text-id", "Text ID");
        textId.put(ContactsContract.Contacts._ID, "999bad");
        rows.add(textId);
        rows.add(contactRow(1000, null, "Missing lookup"));
        while (rows.size() < 500) rows.add(rows.get(0));
        rows.add(contactRow(56, "lk-56", "Outside cap"));
        Cursor[] listCursor = {null};
        host.resolver.provider = new ContentProviderClient((uri, proj, sel, args, sort, sig) -> {
            if (ContactsContract.Contacts.CONTENT_URI.equals(uri)) {
                listCursor[0] = new Cursor(rows, List.of(proj));
                return listCursor[0];
            }
            if (Data.CONTENT_URI.equals(uri)) return new Cursor(List.of(), List.of(proj));
            int id = Integer.parseInt(uri.getLastPathSegment());
            return new Cursor(List.of(rows.get(id - 1)), List.of(proj));
        });
        Contacts contacts = new Contacts(host, Runnable::run, true, (h, shown, limit, confirm, cancel) -> {
            check(listCursor[0].closed && listCursor[0].rowsVisited == 500, "candidate scan exceeded 500 raw rows");
            check(shown.size() == 55 && limit == 50, "wrong candidate list or selection limit");
            confirm.accept(shown);
            return () -> {};
        });
        contacts.start(req(true, "phone"), results::add);
        System.out.println(take(results, "completed"));
    }

    static void testDefaultPermissionFreeMode() {
        Activity host = new Activity();
        host.pm.activities.add(Phone.CONTENT_URI);
        host.pm.activities.add(Email.CONTENT_URI);
        host.pm.hasContactsProvider = true;

        // Default mode (providerEnabled = false): never advertises expanded operations or prompts.
        List<String> defaultModes = Contacts.modes(host, false);
        check(defaultModes.equals(List.of("single-phone", "single-email")), "default modes=" + defaultModes);
        check(host.checkPermissionCalls == 0 && host.permissionRequests == 0, "discovery touched permission");

        Queue<Runnable> work = new ArrayDeque<>();
        List<JSONObject> results = new ArrayList<>();
        Contacts contacts = new Contacts(host, work::add, false);

        // Expanded requests settle unsupported without prompting.
        for (JSONObject r : List.of(
                req(false, "phone", "email"),
                req(false, "postal"),
                req(false, "organization"),
                req(false),
                req(true, "phone"))) {
            contacts.start(r, true, "owner", results::add);
            take(results, "unsupported");
        }
        check(host.permissionRequests == 0 && host.launches == 0, "default mode launched or prompted for expanded request");

        // Single-phone legacy pick still works permission-free.
        Uri phoneRow = new Uri("content://com.android.contacts/data/99");
        host.grantedUri = phoneRow;
        host.resolver.provider = new ContentProviderClient((uri, proj, sel, a, sort, sig) -> {
            Map<String, Object> row = new HashMap<>();
            row.put(ContactsContract.Contacts.LOOKUP_KEY, "legacy-key");
            row.put(Phone.DISPLAY_NAME, "Ada Lovelace");
            row.put(Data.DATA1, "+1-555-0100");
            row.put(Data.DATA2, 0);
            row.put(Data.DATA3, "Mobile");
            return new Cursor(List.of(row), List.of(proj));
        });
        contacts.start(req(false, "phone"), true, "owner", results::add);
        check(host.permissionRequests == 0 && Phone.CONTENT_URI.equals(host.lastIntent.data), "default phone picker changed");
        check(contacts.activityResult(host.lastCode, Activity.RESULT_OK, new Intent(null, phoneRow)), "phone pick lost");
        drain(work);
        JSONObject completed = take(results, "completed");
        System.out.println(completed);
    }

    static void testDiscoveryWithoutPrompting() {
        Activity host = providerHost();
        List<String> modes = Contacts.modes(host, true);
        check(modes.equals(List.of("single-phone", "single-email", "single-postal", "multiple", "phone", "email", "postal", "organization")),
                "expanded modes=" + modes);
        check(host.checkPermissionCalls == 0 && host.permissionRequests == 0, "discovery prompted or checked permission");
        check(host.pm.resolveProviderCalls == 1, "discovery did not query PackageManager");

        // Without contacts provider, expanded operations are omitted.
        host.pm.hasContactsProvider = false;
        host.pm.activities.add(Phone.CONTENT_URI);
        check(Contacts.modes(host, true).equals(List.of("single-phone")), "missing provider advertised expanded modes");
    }

    static void testAdmittedForegroundGate() {
        Activity host = new Activity();
        host.pm.hasContactsProvider = true;
        host.pm.activities.add(ContactsContract.Contacts.CONTENT_URI);
        host.readContactsGrant = PackageManager.PERMISSION_GRANTED;
        Queue<Runnable> work = new ArrayDeque<>();
        List<JSONObject> results = new ArrayList<>();
        Contacts contacts = new Contacts(host, work::add, true);

        contacts.start(req(false, "phone", "email"), false, "owner", results::add);
        take(results, "cancelled");
        check(host.launches == 0 && host.permissionRequests == 0 && host.resolver.acquired == 0,
                "unadmitted request touched OS");
    }

    static void testPermissionFlows() {
        Activity host = new Activity();
        host.pm.hasContactsProvider = true;
        host.pm.activities.add(ContactsContract.Contacts.CONTENT_URI);
        host.pm.activities.add(Phone.CONTENT_URI);
        Queue<Runnable> work = new ArrayDeque<>();
        List<JSONObject> results = new ArrayList<>();
        Contacts contacts = new Contacts(host, work::add, true);

        // Even with providerEnabled=true, single-phone uses permission-free legacy picker without prompting.
        contacts.start(req(false, "phone"), true, "owner", results::add);
        check(host.permissionRequests == 0 && Phone.CONTENT_URI.equals(host.lastIntent.data),
                "opt-in build prompted for single-phone legacy pick");
        check(contacts.activityResult(host.lastCode, Activity.RESULT_CANCELED, null), "cancel lost");
        take(results, "cancelled");

        // Policy-revoked READ_CONTACTS settles denied immediately without prompting.
        host.pm.revokedByPolicy = true;
        contacts.start(req(false, "phone", "email"), true, "owner", results::add);
        take(results, "denied");
        check(host.permissionRequests == 0, "revoked permission prompted");
        host.pm.revokedByPolicy = false;

        // Permission denied settles denied once and does NOT retry in a loop.
        contacts.start(req(false, "phone", "email"), true, "owner", results::add);
        check(host.permissionRequests == 1 && Manifest.permission.READ_CONTACTS.equals(host.lastPermissions[0]),
                "did not request READ_CONTACTS");
        // Pause while permission prompt is up must NOT cancel the pick.
        contacts.pause();
        check(results.isEmpty(), "pause during permission prompt cancelled pick");
        check(contacts.permissionsResult(host.lastPermissionCode, new int[]{PackageManager.PERMISSION_DENIED}),
                "permission denial lost");
        take(results, "denied");
        check(host.permissionRequests == 1 && host.launches == 1, "denied permission looped or launched picker");

        // Interrupted permission (empty grants) settles cancelled.
        contacts.start(req(false, "organization"), true, "owner", results::add);
        check(contacts.permissionsResult(host.lastPermissionCode, new int[0]), "interrupted permission lost");
        take(results, "cancelled");

        // Permission granted while paused waits for resume() before launching ACTION_PICK.
        contacts.start(req(false, "organization"), true, "owner", results::add);
        contacts.pause();
        host.readContactsGrant = PackageManager.PERMISSION_GRANTED;
        int launchesBefore = host.launches;
        check(contacts.permissionsResult(host.lastPermissionCode, new int[]{PackageManager.PERMISSION_GRANTED}),
                "permission grant lost");
        check(host.launches == launchesBefore, "launched picker while paused");
        contacts.resume();
        check(host.launches == launchesBefore + 1 && ContactsContract.Contacts.CONTENT_URI.equals(host.lastIntent.data),
                "did not launch contact picker after resume");
        check(contacts.activityResult(host.lastCode, Activity.RESULT_CANCELED, null), "cancel lost");
        take(results, "cancelled");
    }

    static void testSingleMultiFieldAndBounds() {
        Activity host = new Activity();
        host.pm.hasContactsProvider = true;
        host.pm.activities.add(ContactsContract.Contacts.CONTENT_URI);
        host.readContactsGrant = PackageManager.PERMISSION_GRANTED;
        Queue<Runnable> work = new ArrayDeque<>();
        List<JSONObject> results = new ArrayList<>();
        Contacts contacts = new Contacts(host, work::add, true);

        String lookupKey = "raw-secret%2Flookup";
        Uri pickedUri = ContactsContract.Contacts.getLookupUri(77, lookupKey);
        Uri rowUri = Uri.withAppendedPath(ContactsContract.Contacts.CONTENT_URI, "77");
        Uri lookupWithoutId = Uri.withAppendedPath(ContactsContract.Contacts.CONTENT_LOOKUP_URI, lookupKey);
        List<String[]> seenProjections = new ArrayList<>();
        List<String[]> seenArgs = new ArrayList<>();
        List<Map<String, Object>> dataRows = new ArrayList<>();
        dataRows.add(dataRow(77L, StructuredName.CONTENT_ITEM_TYPE, null, "Ada\u0007", "Lovelace"));
        // 25 phone rows -> must cap at 20 and skip duplicates.
        for (int i = 0; i < 25; i++) {
            dataRows.add(dataRow(77L, Phone.CONTENT_ITEM_TYPE, "+1-555-01" + String.format("%02d", i), 0, "Line " + i));
        }
        dataRows.add(dataRow(77L, Phone.CONTENT_ITEM_TYPE, "+1-555-0100", 0, "Line 0")); // duplicate
        dataRows.add(dataRow(77L, Email.CONTENT_ITEM_TYPE, "ada@example.invalid", 0, "Work"));
        // Postal with CRLF, disallowed control char, and >2048 bytes -> normalized and truncated cleanly.
        dataRows.add(dataRow(77L, StructuredPostal.CONTENT_ITEM_TYPE, "10 Downing\r\n\u0000" + "é".repeat(1200), null, null));
        // Organization >512 UTF-8 bytes -> truncated cleanly on codepoint boundary.
        dataRows.add(dataRow(77L, Organization.CONTENT_ITEM_TYPE, "é".repeat(300), null, null));
        // Unrelated contact row returned by sloppy provider -> must be ignored.
        dataRows.add(dataRow(999L, Phone.CONTENT_ITEM_TYPE, "+1-555-9999", 0, "Other"));
        for (Map<String, Object> row : dataRows) {
            if (Long.valueOf(77).equals(row.get(Data.CONTACT_ID))) row.put(ContactsContract.Contacts.LOOKUP_KEY, lookupKey);
        }

        ContentProviderClient client = new ContentProviderClient((uri, proj, sel, args, sort, sig) -> {
            if (List.of(pickedUri, rowUri, lookupWithoutId).contains(uri)) {
                return new Cursor(List.of(contactRow(77L, lookupKey, "Ada Display")), List.of(proj));
            }
            check(Data.CONTENT_URI.equals(uri), "unexpected query uri " + uri);
            seenProjections.add(proj);
            seenArgs.add(args);
            return new Cursor(dataRows, List.of(proj));
        });
        host.resolver.provider = client;

        // 1. All 4 fields requested.
        contacts.start(req(false, "phone", "email", "postal", "organization"), true, "owner", results::add);
        check(ContactsContract.Contacts.CONTENT_URI.equals(host.lastIntent.data), "expected Contacts.CONTENT_URI pick");
        check(contacts.activityResult(host.lastCode, Activity.RESULT_OK, new Intent(null, pickedUri)), "pick lost");
        drain(work);
        JSONObject full = take(results, "completed");
        check(client.closed, "provider not closed");
        JSONObject c = full.optJSONObject("contacts").optJSONArray("contacts").optJSONObject(0);
        String firstId = c.optString("id");
        check(firstId.startsWith("contact-") && !firstId.contains("raw-secret") && !firstId.contains("77") && !firstId.contains("content://"),
                "leaked raw id/URI: " + firstId);
        check("Ada".equals(c.optString("givenName")) && "Lovelace".equals(c.optString("familyName")),
                "structured name missing/unsanitized: " + c);
        check(c.optJSONArray("phones").length() == 20, "phones not capped at 20: " + c.optJSONArray("phones").length());
        check(c.optString("organization").getBytes(StandardCharsets.UTF_8).length <= 512, "org exceeded 512 bytes");
        String postal = c.optJSONArray("postal").optString(0);
        check(postal.getBytes(StandardCharsets.UTF_8).length <= 2048 && !postal.contains("\r") && !postal.contains("\u0000"),
                "postal not normalized/bounded");
        System.out.println(full);

        // 2. Partial fields (phone + organization) -> provider sneaks email & postal rows; must NOT be queried OR returned!
        seenArgs.clear();
        contacts.start(req(false, "phone", "organization"), true, "owner", results::add);
        check(contacts.activityResult(host.lastCode, Activity.RESULT_OK, new Intent(null, rowUri)), "pick lost");
        drain(work);
        JSONObject partial = take(results, "completed");
        List<String> queriedArgs = List.of(seenArgs.get(0));
        check(!queriedArgs.contains(Email.CONTENT_ITEM_TYPE) && !queriedArgs.contains(StructuredPostal.CONTENT_ITEM_TYPE),
                "queried unrequested mime types: " + queriedArgs);
        JSONObject c2 = partial.optJSONObject("contacts").optJSONArray("contacts").optJSONObject(0);
        check(firstId.equals(c2.optString("id")), "opaque ID not stable within process");
        check(!c2.has("emails") && !c2.has("postal") && c2.has("phones") && c2.has("organization"),
                "unrequested field leaked: " + c2);
        System.out.println(partial);

        // 3. Names-only (empty fields) -> Data.DATA1 must NOT even be projected!
        seenProjections.clear();
        contacts.start(req(false), true, "owner", results::add);
        check(contacts.activityResult(host.lastCode, Activity.RESULT_OK, new Intent(null, lookupWithoutId)), "pick lost");
        drain(work);
        JSONObject namesOnly = take(results, "completed");
        check(!List.of(seenProjections.get(0)).contains(Data.DATA1), "names-only projected DATA1");
        JSONObject c3 = namesOnly.optJSONObject("contacts").optJSONArray("contacts").optJSONObject(0);
        check(!c3.has("phones") && !c3.has("emails") && !c3.has("postal") && !c3.has("organization"),
                "names-only leaked optional field: " + c3);
        System.out.println(namesOnly);
    }

    static void testMultipleSelectionAndCap() {
        Activity host = new Activity();
        host.pm.hasContactsProvider = true;
        host.readContactsGrant = PackageManager.PERMISSION_GRANTED;
        Queue<Runnable> work = new ArrayDeque<>();
        List<JSONObject> results = new ArrayList<>();

        List<Map<String, Object>> allContacts = new ArrayList<>();
        List<Map<String, Object>> allData = new ArrayList<>();
        for (int i = 1; i <= 55; i++) {
            allContacts.add(contactRow(i, "lk-" + i, "Person " + i));
            allData.add(dataRow(i, StructuredName.CONTENT_ITEM_TYPE, null, "First" + i, "Last" + i));
            allData.add(dataRow(i, Phone.CONTENT_ITEM_TYPE, "+1-555-" + String.format("%04d", i), 0, "Mobile"));
            allData.add(dataRow(i, Email.CONTENT_ITEM_TYPE, "p" + i + "@example.invalid", 0, "Work"));
            allData.add(dataRow(i, StructuredPostal.CONTENT_ITEM_TYPE, i + " Main St\nCity", null, null));
            allData.add(dataRow(i, Organization.CONTENT_ITEM_TYPE, "Org " + i, null, null));
        }

        host.resolver.provider = new ContentProviderClient((uri, proj, sel, args, sort, sig) -> {
            if (ContactsContract.Contacts.CONTENT_URI.equals(uri)) {
                return new Cursor(allContacts, List.of(proj));
            }
            if (Data.CONTENT_URI.equals(uri)) return new Cursor(allData, List.of(proj));
            int id = Integer.parseInt(uri.getLastPathSegment());
            check(ContactsContract.Contacts.getLookupUri(id, "lk-" + id).equals(uri), "unexpected lookup URI");
            return new Cursor(List.of(allContacts.get(id - 1)), List.of(proj));
        });

        // Confirm 2 contacts with all 4 fields.
        final List<Contacts.ContactSummary>[] presented = new List[1];
        final Consumer<List<Contacts.ContactSummary>>[] confirmRef = new Consumer[1];
        final Runnable[] cancelRef = new Runnable[1];
        final int[] dismissCount = {0};

        Contacts contacts = new Contacts(host, work::add, true, (h, candidates, limit, onConfirm, onCancel) -> {
            check(limit == 50, "expected limit 50, got " + limit);
            presented[0] = candidates;
            confirmRef[0] = onConfirm;
            cancelRef[0] = onCancel;
            return () -> dismissCount[0]++;
        });

        contacts.start(req(true, "phone", "email", "postal", "organization"), true, "owner", results::add);
        check(results.isEmpty() && work.size() == 1, "contacts list loaded on UI thread");
        drain(work);
        check(presented[0].size() == 55, "expected 55 candidates");
        confirmRef[0].accept(List.of(presented[0].get(1), presented[0].get(0)));
        drain(work);
        JSONObject two = take(results, "completed");
        JSONArray arr = two.optJSONObject("contacts").optJSONArray("contacts");
        check(arr.length() == 2 && "First2".equals(arr.optJSONObject(0).optString("givenName"))
                && "First1".equals(arr.optJSONObject(1).optString("givenName")),
                "multi-select order lost: " + two);
        System.out.println(two);

        // Attempting to confirm 55 contacts is defensively capped at MaxContacts = 50.
        contacts.start(req(true, "phone"), true, "owner", results::add);
        drain(work);
        confirmRef[0].accept(presented[0]);
        drain(work);
        JSONObject capped = take(results, "completed");
        JSONArray fifty = capped.optJSONObject("contacts").optJSONArray("contacts");
        check(fifty.length() == 50, "expected 50 contacts cap, got " + fifty.length());
        check(!fifty.optJSONObject(0).has("emails") && fifty.optJSONObject(0).has("phones"), "unrequested field in multi");
        System.out.println(capped);

        // User cancels dialog -> cancelled, no Data query.
        int acquiredBefore = host.resolver.acquired;
        contacts.start(req(true, "phone"), true, "owner", results::add);
        drain(work);
        check(host.resolver.acquired == acquiredBefore + 1, "expected only contacts list query");
        cancelRef[0].run();
        take(results, "cancelled");
        check(host.resolver.acquired == acquiredBefore + 1, "cancelled dialog queried Data");

        // Empty contacts table -> settles cancelled cleanly.
        host.resolver.provider = new ContentProviderClient((uri, proj, sel, args, sort, sig) ->
                new Cursor(List.of(), List.of(proj)));
        contacts.start(req(true, "phone"), true, "owner", results::add);
        drain(work);
        take(results, "cancelled");
    }

    static void testLifecycleCancellationAndErrors() {
        Activity host = new Activity();
        host.pm.hasContactsProvider = true;
        host.pm.activities.add(ContactsContract.Contacts.CONTENT_URI);
        host.readContactsGrant = PackageManager.PERMISSION_GRANTED;
        Queue<Runnable> work = new ArrayDeque<>();
        List<JSONObject> results = new ArrayList<>();
        final int[] dismissCount = {0};
        final Runnable[] cancelRef = new Runnable[1];
        final Consumer<List<Contacts.ContactSummary>>[] confirmRef = new Consumer[1];

        Contacts contacts = new Contacts(host, work::add, true, (h, candidates, limit, onConfirm, onCancel) -> {
            confirmRef[0] = onConfirm;
            cancelRef[0] = onCancel;
            return () -> dismissCount[0]++;
        });

        List<Map<String, Object>> oneContact = List.of(contactRow(1L, "lk-1", "Ada"));
        host.resolver.provider = new ContentProviderClient((uri, proj, sel, args, sort, sig) ->
                ContactsContract.Contacts.CONTENT_URI.equals(uri)
                        ? new Cursor(oneContact, List.of(proj))
                        : new Cursor(List.of(), List.of(proj)));

        // Pause during CHOOSING dismisses dialog and settles cancelled once; late confirm ignored.
        contacts.start(req(true, "phone"), true, "owner-A", results::add);
        drain(work);
        contacts.pause();
        take(results, "cancelled");
        check(dismissCount[0] == 1, "pause did not dismiss multi-picker dialog");
        confirmRef[0].accept(List.of(new Contacts.ContactSummary(1L, "contact-1", "Ada")));
        cancelRef[0].run();
        check(results.isEmpty(), "double settlement after pause");

        // Owner loss cancels only matching owner.
        contacts.start(req(true, "phone"), true, "owner-A", results::add);
        drain(work);
        contacts.ownerLost("owner-B");
        check(results.isEmpty(), "unrelated owner cancelled active pick");
        contacts.ownerLost("owner-A");
        take(results, "cancelled");
        check(dismissCount[0] == 2, "ownerLost did not dismiss dialog");

        // Back (cancel()) cancels active dialog.
        contacts.start(req(true, "phone"), true, "owner-A", results::add);
        drain(work);
        check(contacts.cancel(), "cancel() returned false while active");
        take(results, "cancelled");
        check(dismissCount[0] == 3, "cancel() did not dismiss dialog");

        // Dispose dismisses dialog, settles NOTHING, and drops late callbacks.
        contacts.start(req(true, "phone"), true, "owner-A", results::add);
        drain(work);
        contacts.dispose();
        check(dismissCount[0] == 4 && results.isEmpty(), "dispose settled or leaked dialog");
        cancelRef[0].run();
        check(results.isEmpty(), "disposed picker settled late callback");

        // Pause during READING cancels CancellationSignal and drops late worker result.
        CancellationSignal[] seenSignal = new CancellationSignal[1];
        host.resolver.provider = new ContentProviderClient((uri, proj, sel, args, sort, sig) -> {
            seenSignal[0] = sig;
            return new Cursor(oneContact, List.of(proj));
        });
        contacts.start(req(true, "phone"), true, "owner-A", results::add);
        contacts.pause();
        take(results, "cancelled");
        drain(work);
        check(results.isEmpty(), "paused worker settled twice");

        // Unavailable provider -> unsupported.
        host.resolver.provider = null;
        contacts.start(req(true, "phone"), true, "owner-A", results::add);
        drain(work);
        take(results, "unsupported");

        // Missing contact row on ACTION_PICK URI -> failed.
        Uri missingUri = new Uri("content://com.android.contacts/contacts/404");
        host.resolver.provider = new ContentProviderClient((uri, proj, sel, args, sort, sig) ->
                new Cursor(List.of(), List.of(proj)));
        contacts.start(req(false, "phone", "email"), true, "owner-A", results::add);
        // Pause while external ACTION_PICK is open must NOT cancel!
        contacts.pause();
        check(results.isEmpty(), "pause during ACTION_PICK cancelled pick");
        check(contacts.activityResult(host.lastCode, Activity.RESULT_OK, new Intent(null, missingUri)), "result lost");
        drain(work);
        take(results, "failed");

        // SecurityException from provider -> denied.
        host.resolver.provider = new ContentProviderClient((uri, proj, sel, args, sort, sig) -> {
            throw new SecurityException("revoked");
        });
        contacts.start(req(true, "phone"), true, "owner-A", results::add);
        drain(work);
        take(results, "denied");
    }
}
`

func TestAndroidContactsConnectLegacyHelloFallback(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "ContactsHelloChecks", `
import java.util.*;

class ContactsHelloChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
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

    final int mode;
    int calls;
    ContactsHelloChecks(int mode) { this.mode = mode; }

    @SuppressWarnings("unchecked")
    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (mode == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject ops = hello.optJSONObject("operations");
        if (ops != null && ops.has("contacts/v1")) {
            List<String> contactOps = (List<String>) ops.get("contacts/v1");
            if (mode == 2 && contactOps.contains("multiple")) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"contacts/v1\""));
            }
            if (mode == 1) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid operations for capability \"contacts/v1\""));
            }
        }
        return hello;
    }

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    void verify(int wantCalls, List<String> wantOps, boolean wantOperationsMap) throws Exception {
        Map<String, String> caps = new LinkedHashMap<>();
        caps.put("lifecycle/v1", "available");
        caps.put("contacts/v1", "available");
        Map<String, List<String>> ops = new LinkedHashMap<>();
        ops.put("contacts/v1", List.of("single-phone", "single-email", "single-postal", "multiple", "phone", "email", "postal", "organization"));

        JSONObject accepted = connect(caps, ops);
        JSONObject acceptedCaps = accepted.getJSONObject("capabilities");
        JSONObject acceptedOps = accepted.optJSONObject("operations");
        check(calls == wantCalls, "mode " + mode + " calls=" + calls + ", want " + wantCalls);
        check("available".equals(acceptedCaps.optString("contacts/v1")), "contacts/v1 capability lost");
        check((acceptedOps != null) == wantOperationsMap, "mode " + mode + " operations=" + acceptedOps);
        if (acceptedOps != null) {
            check(Objects.equals(acceptedOps.get("contacts/v1"), wantOps),
                    "mode " + mode + " got contacts ops=" + acceptedOps.get("contacts/v1") + ", want " + wantOps);
        }
    }

    public static void main(String[] args) throws Exception {
        List<String> expanded = List.of("single-phone", "single-email", "single-postal", "multiple", "phone", "email", "postal", "organization");
        List<String> legacy = List.of("single-phone", "single-email", "single-postal");
        // Mode 3: current runtime accepts expanded contacts/v1 operations on first try.
        new ContactsHelloChecks(3).verify(1, expanded, true);
        // Mode 2: older runtime rejects expanded contacts ops -> downgrades cleanly to legacy ops.
        new ContactsHelloChecks(2).verify(2, legacy, true);
        // Mode 1: runtime rejects any contacts ops -> downgrades to legacy, then removes contacts/v1 ops while keeping capability.
        new ContactsHelloChecks(1).verify(3, null, true);
        // Mode 0: legacy runtime rejects operations field -> removes operations map cleanly.
        new ContactsHelloChecks(0).verify(2, null, false);
    }
    `+connect+"\n}")
}
