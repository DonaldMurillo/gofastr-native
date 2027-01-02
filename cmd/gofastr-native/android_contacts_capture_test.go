package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/inspectcmd"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestAndroidContactsPicker(t *testing.T) {
	t.Parallel()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	source := readTestdata(t, "AndroidContactsPicker.java")
	for _, class := range []string{"Contacts", "JSON"} {
		body := strings.TrimPrefix(readAndroidSource(t, class+".java"), "\ufeff")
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
	cmd := exec.Command(java, javacheck.JavaArgs("-Dfile.encoding=UTF-8", path)...)
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("contact picker fixture: %v\nstdout:\n%s\nstderr:\n%s", err, output, stderr.String())
	}
	verifyContactsWireResults(t, string(output), []contacts.Request{
		{Fields: []contacts.Field{contacts.Email}},
		{Multiple: true, Fields: []contacts.Field{contacts.Phone, contacts.Email, contacts.Postal, contacts.Organization}},
		{Multiple: true},
	})
}

func verifyContactsWireResults(t *testing.T, output string, requests []contacts.Request) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != len(requests) {
		t.Fatalf("got %d wire results, want %d:\n%s", len(lines), len(requests), output)
	}
	for i, line := range lines {
		var result nativeui.ServiceResult
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode result %d: %v\n%s", i, err, line)
		}
		if result.Status != nativeui.EffectCompleted {
			t.Fatalf("result %d status=%q", i, result.Status)
		}
		if err := requests[i].Accept(result.Contacts); err != nil {
			t.Fatalf("contacts/v1 contract rejected result %d: %v\n%s", i, err, line)
		}
	}
}

func TestAndroidContactsBuildGating(t *testing.T) {
	t.Parallel()
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.Contacts = enabled
		for _, p := range []string{"android-emu", "android-device"} {
			if err := validateDeviceFeatures(a, p); err != nil {
				t.Fatalf("enabled=%t %s: %v", enabled, p, err)
			}
		}
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "Android contacts manifest", manifest)
		for _, v := range []string{`android.permission.READ_CONTACTS`, `<provider android:authorities="com.android.contacts" />`, `vnd.android.cursor.dir/contact`} {
			if strings.Contains(string(manifest), v) != enabled {
				t.Errorf("enabled=%t: wrong manifest declaration for %q", enabled, v)
			}
		}
		assertNotContainsAny(t, "contacts manifest", string(manifest), "WRITE_CONTACTS", "GET_ACCOUNTS")
		host := renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a)
		assertContainsAll(t, "NativeActivity", string(host), "boolean contactsProviderEnabled() { return "+strconv.FormatBool(enabled)+"; }")
		if enabled {
			for _, p := range []string{"ios-sim", "ios-device", "windows", "macos", "linux"} {
				if validateDeviceFeatures(a, p) == nil {
					t.Errorf("--contacts accepted on %s", p)
				}
			}
			wv := a
			wv.Renderer = "webview"
			if validateDeviceFeatures(wv, "android-emu") == nil {
				t.Error("--contacts accepted on webview renderer")
			}
		}
	}
	assertAndroidFeatureCLIGating(t, "../../examples/notes/notesnative", "--contacts")
}

func TestAndroidContactsHostWiring(t *testing.T) {
	t.Parallel()
	activity, services := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java")
	assertAndroidJavaSections(t, []androidSectionCheck{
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
	})
}

func TestAndroidContactsExpandedProvider(t *testing.T) {
	t.Parallel()
	if strings.Contains(readAndroidSource(t, "Contacts.java"), "android.util.Log") {
		t.Fatal("Contacts.java must not log contact data")
	}
	classes := compileAndroidJavac(t, androidFiles(
		androidStubs("json", "r", "os"),
		androidRenderSources(t, "Contacts.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/ContactsExpandedCheck.java": androidContactsExpandedCheck,
			"android/content/ActivityNotFoundException.java":  androidSDKStubGroups["content-base"]["android/content/ActivityNotFoundException.java"],
			"android/net/Uri.java": `package android.net;
import java.util.List;
public class Uri {
    public final String raw; private final java.net.URI parsed;
    public Uri(String r) { raw = r; parsed = java.net.URI.create(r); }
    public static Uri withAppendedPath(Uri b, String p) { return new Uri(b.raw + "/" + p); }
    public String getScheme() { return parsed.getScheme(); } public String getEncodedAuthority() { return parsed.getRawAuthority(); }
    public String getEncodedPath() { return parsed.getRawPath(); } public String getEncodedQuery() { return parsed.getRawQuery(); }
    public String getEncodedFragment() { return parsed.getRawFragment(); }
    public List<String> getPathSegments() { return List.of(parsed.getPath().substring(1).split("/")); }
    public String getLastPathSegment() { List<String> s = getPathSegments(); return s.get(s.size() - 1); }
    @Override public boolean equals(Object o) { return o instanceof Uri && raw.equals(((Uri) o).raw); }
    @Override public int hashCode() { return raw.hashCode(); } @Override public String toString() { return raw; }
}`,
			"android/content/Intent.java": `package android.content;
import android.content.pm.PackageManager; import android.net.Uri; import java.util.*;
public class Intent {
    public static final String ACTION_PICK = "android.intent.action.PICK", EXTRA_ALLOW_MULTIPLE = "android.intent.extra.ALLOW_MULTIPLE";
    public static final int FLAG_GRANT_READ_URI_PERMISSION = 1;
    public final String action; public final Uri data; public String type, packageName, className; public final Map<String, Object> extras = new HashMap<>();
    public Intent(String a) { this(a, null); } public Intent(String a, Uri d) { action = a; data = d; }
    public Intent setType(String t) { type = t; return this; } public Intent setClassName(String p, String c) { packageName = p; className = c; return this; }
    public Intent putExtra(String k, Object v) { extras.put(k, v); return this; }
    public Intent putStringArrayListExtra(String k, ArrayList<String> l) { return putExtra(k, l); }
    public Object resolveActivity(PackageManager pm) { return pm.resolveActivity(this, PackageManager.MATCH_DEFAULT_ONLY); }
    public Uri getData() { return data; }
}`,
			"android/content/pm/ResolveInfo.java": `package android.content.pm;
public class ResolveInfo {
    public static class ActivityInfo { public String packageName, name; public boolean exported = true; }
    public final ActivityInfo activityInfo = new ActivityInfo();
    public ResolveInfo(String p, String c) { activityInfo.packageName = p; activityInfo.name = c; }
}`,
			"android/content/pm/PackageManager.java": `package android.content.pm;
import android.content.Intent; import android.provider.ContactsContract; import java.util.*;
public class PackageManager {
    public static final int MATCH_DEFAULT_ONLY = 1, MATCH_SYSTEM_ONLY = 2, PERMISSION_GRANTED = 0, PERMISSION_DENIED = -1;
    public boolean session, hasContactsProvider, revokedByPolicy, untrustedContactPicker; public final Set<Object> activities = new HashSet<>(); public int resolveProviderCalls;
    public Object resolveContentProvider(String a, int f) { resolveProviderCalls++; return hasContactsProvider && "com.android.contacts".equals(a) ? this : null; }
    public boolean isPermissionRevokedByPolicy(String p, String pkg) { return revokedByPolicy; }
    public Object resolveActivity(Intent i, int f) {
        if ("android.provider.action.PICK_CONTACTS".equals(i.action)) return session && android.os.Build.VERSION.SDK_INT >= 37 ? this : null;
        return activities.contains(i.data == null ? i.type : i.data) ? this : null;
    }
    public List<ResolveInfo> queryIntentActivities(Intent i, int f) {
        if (!ContactsContract.Contacts.CONTENT_URI.equals(i.data) || !activities.contains(i.data)) return List.of();
        List<ResolveInfo> m = new ArrayList<>();
        if ((f & MATCH_SYSTEM_ONLY) == 0) m.add(new ResolveInfo("third.party", "ThirdPartyPicker"));
        m.add(new ResolveInfo("android", "ForwardIntentToManagedProfile"));
        if (!untrustedContactPicker) m.add(new ResolveInfo("system.contacts", "SystemPicker"));
        return m;
    }
}`,
			"android/database/Cursor.java": `package android.database;
import java.util.*;
public class Cursor implements AutoCloseable {
    public static final int FIELD_TYPE_INTEGER = 1;
    public final List<Map<String, Object>> rows; public final List<String> columns; public boolean closed; public int rowsVisited; int index = -1;
    public Cursor(List<Map<String, Object>> r, List<String> c) { rows = r; columns = c; }
    public boolean moveToNext() { if (++index >= rows.size()) return false; rowsVisited++; return true; }
    public String[] getColumnNames() { return columns.toArray(new String[0]); }
    private Object get(int c) { return rows.get(index).get(columns.get(c)); }
    public boolean isNull(int c) { return get(c) == null; } public int getType(int c) { return get(c) instanceof Number ? FIELD_TYPE_INTEGER : 0; }
    public String getString(int c) { Object v = get(c); return v == null ? null : v.toString(); }
    public int getInt(int c) { return ((Number) get(c)).intValue(); } public long getLong(int c) { return ((Number) get(c)).longValue(); }
    @Override public void close() { closed = true; }
}`,
			"android/content/ContentProviderClient.java": `package android.content;
import android.database.Cursor; import android.net.Uri; import android.os.CancellationSignal;
public class ContentProviderClient implements AutoCloseable {
    public interface Handler { Cursor query(Uri u, String[] p, String s, String[] a, String o, CancellationSignal sig); }
    public final Handler handler; public boolean closed;
    public ContentProviderClient(Handler h) { handler = h; }
    public Cursor query(Uri u, String[] p, String s, String[] a, String o) { return handler.query(u, p, s, a, o, null); }
    public Cursor query(Uri u, String[] p, String s, String[] a, String o, CancellationSignal sig) { if (sig != null) sig.throwIfCanceled(); return handler.query(u, p, s, a, o, sig); }
    @Override public void close() { closed = true; }
}`,
			"android/content/ContentResolver.java": `package android.content; import android.net.Uri; public class ContentResolver { public ContentProviderClient provider; public int acquired; public ContentProviderClient acquireUnstableContentProviderClient(Uri u) { acquired++; return provider; } public ContentProviderClient acquireUnstableContentProviderClient(String a) { acquired++; return provider; } }`,
			"android/content/Context.java": `package android.content;
import android.content.pm.PackageManager; import android.net.Uri;
public class Context {
    public final PackageManager pm = new PackageManager(); public final ContentResolver resolver = new ContentResolver();
    public int readContactsGrant = PackageManager.PERMISSION_DENIED, checkPermissionCalls; public Uri grantedUri;
    public String getPackageName() { return "dev.gofastr.test"; } public PackageManager getPackageManager() { return pm; }
    public Object getResources() { return null; } public ContentResolver getContentResolver() { return resolver; }
    public int checkSelfPermission(String p) { checkPermissionCalls++; return readContactsGrant; }
    public int checkUriPermission(Uri u, int pid, int uid, int f) { return grantedUri != null && grantedUri.equals(u) ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED; }
}`,
			"android/app/Activity.java": `package android.app;
import android.content.*; import java.util.*;
public class Activity extends Context {
    public static final int RESULT_OK = -1, RESULT_CANCELED = 0;
    public Intent lastIntent; public int lastCode, launches, permissionRequests, lastPermissionCode; public String[] lastPermissions;
    public final Queue<Runnable> uiQueue = new ArrayDeque<>(); public boolean deferUi;
    public void startActivityForResult(Intent i, int c) { lastIntent = i; lastCode = c; launches++; }
    public void requestPermissions(String[] p, int c) { permissionRequests++; lastPermissions = p; lastPermissionCode = c; }
    public void runOnUiThread(Runnable r) { if (deferUi) uiQueue.add(r); else r.run(); }
}`,
			"android/widget/Button.java":   `package android.widget; public class Button { public boolean enabled = true; public CharSequence text = ""; public void setEnabled(boolean e){enabled=e;} public void setText(CharSequence t){text=t;} }`,
			"android/widget/ListView.java": `package android.widget; public class ListView { public void setItemChecked(int p, boolean c) {} }`,
			"android/app/AlertDialog.java": `package android.app;
import android.content.Context; import android.widget.*;
public class AlertDialog {
    public static final int BUTTON_POSITIVE = -1;
    public ListView getListView() { return new ListView(); } public Button getButton(int w) { return new Button(); }
    public void show() {} public void dismiss() {}
    public interface OnMultiChoiceClickListener { void onClick(Object d, int w, boolean c); }
    public interface OnClickListener { void onClick(Object d, int w); }
    public interface OnCancelListener { void onCancel(Object d); }
    public static class Builder {
        public Builder(Context c) {} public Builder setTitle(CharSequence t) { return this; }
        public Builder setMultiChoiceItems(CharSequence[] i, boolean[] c, OnMultiChoiceClickListener l) { return this; }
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
        public static final Uri CONTENT_URI = new Uri("content://com.android.contacts/contacts"), CONTENT_LOOKUP_URI = Uri.withAppendedPath(CONTENT_URI, "lookup");
        public static Uri getLookupUri(long id, String k) { return Uri.withAppendedPath(Uri.withAppendedPath(CONTENT_LOOKUP_URI, k), Long.toString(id)); }
        public static boolean isEnterpriseContactId(long id) { return id >= 1_000_000_000; }
        public static final String _ID = "_id", LOOKUP_KEY = "lookup", DISPLAY_NAME_PRIMARY = "display_name";
    }
    public static final class Data {
        public static final Uri CONTENT_URI = new Uri("content://com.android.contacts/data");
        public static final String CONTACT_ID = "contact_id", MIMETYPE = "mimetype", DATA1 = "data1", DATA2 = "data2", DATA3 = "data3";
    }
    public static final class CommonDataKinds {
        public static final class Phone { public static final String CONTENT_ITEM_TYPE="vnd.android.cursor.item/phone_v2", DISPLAY_NAME=Contacts.DISPLAY_NAME_PRIMARY; public static final Uri CONTENT_URI=new Uri("content://com.android.contacts/data/phones"); public static CharSequence getTypeLabel(Object r,int t,String l){return t==0&&l!=null?l:"Mobile";} }
        public static final class Email { public static final String CONTENT_ITEM_TYPE="vnd.android.cursor.item/email_v2"; public static final Uri CONTENT_URI=new Uri("content://com.android.contacts/data/emails"); public static CharSequence getTypeLabel(Object r,int t,String l){return t==0&&l!=null?l:"Work";} }
        public static final class StructuredPostal { public static final String CONTENT_TYPE="vnd.android.cursor.dir/postal-address_v2", CONTENT_ITEM_TYPE="vnd.android.cursor.item/postal-address_v2", FORMATTED_ADDRESS=Data.DATA1, DISPLAY_NAME=Contacts.DISPLAY_NAME_PRIMARY; }
        public static final class Organization { public static final String CONTENT_ITEM_TYPE="vnd.android.cursor.item/organization"; }
        public static final class StructuredName { public static final String CONTENT_ITEM_TYPE="vnd.android.cursor.item/name", GIVEN_NAME=Data.DATA2, FAMILY_NAME=Data.DATA3; }
    }
}`,
		},
	))
	for _, tc := range []struct {
		name   string
		status nativeui.EffectStatus
		count  int
	}{
		{"untrusted-picker", nativeui.EffectUnsupported, 0},
		{"invalid-picker-result", nativeui.EffectFailed, 0},
		{"stale-selection", nativeui.EffectCompleted, 1},
		{"candidate-scan-limit", nativeui.EffectCompleted, contacts.MaxContacts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.ContactsExpandedCheck", tc.name)
			var res nativeui.ServiceResult
			if err := json.Unmarshal(out, &res); err != nil {
				t.Fatalf("decode %s: %v\n%s", tc.name, err, out)
			}
			if res.Status != tc.status {
				t.Fatalf("status = %q, want %q", res.Status, tc.status)
			}
			if tc.count == 0 {
				if res.Contacts != nil || res.Message == "" {
					t.Fatal("rejected selection must carry only status and message")
				}
				return
			}
			if err := (contacts.Request{Multiple: true, Fields: []contacts.Field{contacts.Phone}}).Accept(res.Contacts); err != nil {
				t.Fatal(err)
			}
			if len(res.Contacts.Contacts) != tc.count {
				t.Fatalf("contact count = %d, want %d", len(res.Contacts.Contacts), tc.count)
			}
			if tc.name == "stale-selection" {
				c := res.Contacts.Contacts[0]
				if c.GivenName != "Current name" || len(c.Phones) != 1 || c.Phones[0].Value != "+1-555-0102" {
					t.Fatalf("stale contact data: %+v", c)
				}
			}
		})
	}
	verifyContactsWireResults(t, string(runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.ContactsExpandedCheck")), []contacts.Request{
		{Fields: []contacts.Field{contacts.Phone}},
		{Fields: []contacts.Field{contacts.Phone, contacts.Email, contacts.Postal, contacts.Organization}},
		{Fields: []contacts.Field{contacts.Phone, contacts.Organization}},
		{},
		{Multiple: true, Fields: []contacts.Field{contacts.Phone, contacts.Email, contacts.Postal, contacts.Organization}},
		{Multiple: true, Fields: []contacts.Field{contacts.Phone}},
	})
}

const androidContactsExpandedCheck = `package dev.gofastr.nativeui;
import android.Manifest; import android.app.Activity; import android.content.*; import android.content.pm.PackageManager;
import android.database.Cursor; import android.net.Uri; import android.os.CancellationSignal; import android.provider.ContactsContract;
import android.provider.ContactsContract.CommonDataKinds.*; import android.provider.ContactsContract.Data;
import org.json.*; import java.nio.charset.StandardCharsets; import java.util.*; import java.util.function.Consumer;
public class ContactsExpandedCheck {
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static JSONObject req(boolean m, String... f) { JSONArray a = new JSONArray(); for (String s : f) a.put(s); return JSON.object("multiple", m, "fields", a); }
    static Map<String, Object> contactRow(long id, String lk, String d) { Map<String, Object> m = new HashMap<>(); m.put(ContactsContract.Contacts._ID, id); m.put(ContactsContract.Contacts.LOOKUP_KEY, lk); m.put(ContactsContract.Contacts.DISPLAY_NAME_PRIMARY, d); return m; }
    static Map<String, Object> dataRow(long id, String mime, Object d1, Object d2, Object d3) {
        Map<String, Object> m = new HashMap<>(); m.put(Data.CONTACT_ID, id); m.put(ContactsContract.Contacts.LOOKUP_KEY, "lk-" + id); m.put(Data.MIMETYPE, mime); m.put(Data.DATA1, d1); m.put(Data.DATA2, d2); m.put(Data.DATA3, d3); return m;
    }
    static JSONObject take(List<JSONObject> r, String s) {
        check(r.size() == 1, "1 outcome: " + r); JSONObject o = r.remove(0);
        check(s.equals(o.optString("status")) && o.has("contacts") == "completed".equals(s), "want " + s + " got " + o); return o;
    }
    static void drain(Queue<Runnable> w) { while (!w.isEmpty()) w.remove().run(); }
    static Activity providerHost() { Activity h = new Activity(); h.pm.hasContactsProvider = true; h.pm.activities.add(ContactsContract.Contacts.CONTENT_URI); h.readContactsGrant = PackageManager.PERMISSION_GRANTED; return h; }
    public static void main(String[] args) {
        if (args.length > 0) {
            switch (args[0]) {
                case "untrusted-picker": testUntrustedPicker(); return;
                case "invalid-picker-result": testInvalidPickerResults(); return;
                case "stale-selection": testStaleSelection(); return;
                case "candidate-scan-limit": testCandidateScanLimit(); return;
                default: throw new AssertionError("unknown");
            }
        }
        testDefaultPermissionFreeMode(); testDiscoveryWithoutPrompting(); testAdmittedForegroundGate(); testPermissionFlows();
        testSingleMultiFieldAndBounds(); testMultipleSelectionAndCap(); testLifecycleCancellationAndErrors();
    }
    static void testUntrustedPicker() {
        Activity h = providerHost(); h.pm.untrustedContactPicker = true; List<JSONObject> r = new ArrayList<>();
        new Contacts(h, Runnable::run, true).start(req(false, "phone", "email"), r::add);
        check(h.launches == 0 && h.resolver.acquired == 0, "untrusted"); System.out.println(take(r, "unsupported"));
    }
    static void testInvalidPickerResults() {
        Activity h = providerHost(); List<JSONObject> r = new ArrayList<>(); long eid = 1_000_000_007L; Uri eUri = ContactsContract.Contacts.getLookupUri(eid, "c-lk-7");
        int[] q = {0}, dq = {0};
        h.resolver.provider = new ContentProviderClient((u, p, s, a, o, sig) -> {
            q[0]++; if (Data.CONTENT_URI.equals(u)) { dq[0]++; return new Cursor(List.of(dataRow(7, Phone.CONTENT_ITEM_TYPE, "+1-555-0700", 0, "Home")), List.of(p)); }
            if (eUri.equals(u)) return new Cursor(List.of(contactRow(eid, "c-lk-7", "Work")), List.of(p));
            return new Cursor(List.of(contactRow(7, "lk-7", "Ada")), List.of(p));
        });
        Contacts c = new Contacts(h, Runnable::run, true);
        List<String> inv = List.of("content://example.invalid/contacts/7", "content://10@" + ContactsContract.AUTHORITY + "/contacts/7", "content://com.android.contacts/data/7",
            "content://com.android.contacts/contacts", "content://com.android.contacts/contacts/7?directory=2", "content://com.android.contacts/contacts/7#fragment",
            "content://com.android.contacts/contacts/8", "content://com.android.contacts/contacts/lookup/lk-8/7", "content://com.android.contacts/contacts/lookup/lk-7/8", eUri.toString());
        JSONObject rej = null;
        for (int i = 0; i < inv.size(); i++) {
            c.start(req(false, "phone", "email"), r::add); check(c.activityResult(h.lastCode, Activity.RESULT_OK, new Intent(null, new Uri(inv.get(i)))), "res");
            check(dq[0] == 0 && (i >= 6 || q[0] == 0), "invalid queried"); rej = take(r, "failed"); check("The selected contacts could not be read.".equals(rej.optString("message")), "msg");
        }
        int b = q[0]; c.start(req(false, "phone", "email"), r::add); h.readContactsGrant = PackageManager.PERMISSION_DENIED;
        c.activityResult(h.lastCode, Activity.RESULT_OK, new Intent(null, new Uri("content://com.android.contacts/contacts/7")));
        take(r, "denied"); check(q[0] == b && "system.contacts".equals(h.lastIntent.packageName) && "SystemPicker".equals(h.lastIntent.className), "revoked/bound");
        System.out.println(rej);
    }
    @SuppressWarnings("unchecked")
    static void testStaleSelection() {
        Activity h = providerHost(); List<JSONObject> r = new ArrayList<>(); Queue<Runnable> w = new ArrayDeque<>();
        Map<String, Object> orig = contactRow(1, "lk-1", "Old identity"), repl = contactRow(1, "replacement", "Different person");
        List<Map<String, Object>> pc = new ArrayList<>(List.of(orig, contactRow(2, "lk-2", "Old name")));
        Uri stale = ContactsContract.Contacts.getLookupUri(1, "lk-1"), cur = ContactsContract.Contacts.getLookupUri(2, "lk-2"); List<String[]> dqs = new ArrayList<>();
        h.resolver.provider = new ContentProviderClient((u, p, s, a, o, sig) -> {
            if (ContactsContract.Contacts.CONTENT_URI.equals(u)) return new Cursor(pc, List.of(p));
            if (stale.equals(u)) return new Cursor(List.of(pc.get(0)), List.of(p));
            if (cur.equals(u)) return new Cursor(List.of(pc.get(1)), List.of(p));
            check(Data.CONTENT_URI.equals(u), "uri"); dqs.add(a);
            Map<String, Object> wi = dataRow(2, Phone.CONTENT_ITEM_TYPE, "+1-555-9999", 0, "Other"); wi.put(ContactsContract.Contacts.LOOKUP_KEY, "replaced-after-lookup");
            return new Cursor(List.of(wi, dataRow(1, Phone.CONTENT_ITEM_TYPE, "+1-555-0101", 0, "Old"), dataRow(2, Phone.CONTENT_ITEM_TYPE, "+1-555-0102", 0, "Home")), List.of(p));
        });
        List<Contacts.ContactSummary>[] pres = new List[1]; Consumer<List<Contacts.ContactSummary>>[] conf = new Consumer[1];
        Contacts c = new Contacts(h, w::add, true, (ho, sh, lim, cf, cn) -> { pres[0] = sh; conf[0] = cf; return () -> {}; });
        c.start(req(true, "phone"), r::add); drain(w); check(dqs.isEmpty(), "early");
        pc.set(0, repl); pc.set(1, contactRow(2, "lk-2", "Current name")); conf[0].accept(pres[0]); drain(w);
        check(dqs.size() == 1 && !List.of(dqs.get(0)).contains("1") && List.of(dqs.get(0)).containsAll(List.of("2", "lk-2")), "stale data");
        JSONObject res = take(r, "completed"); pc.set(0, orig);
        c.start(req(true, "phone"), r::add); drain(w); pc.set(0, repl); conf[0].accept(List.of(pres[0].get(0))); drain(w);
        take(r, "cancelled"); check(dqs.size() == 1, "all-stale"); System.out.println(res);
    }
    static void testCandidateScanLimit() {
        Activity h = providerHost(); List<JSONObject> r = new ArrayList<>(); List<Map<String, Object>> rows = new ArrayList<>();
        for (int i = 1; i <= 55; i++) rows.add(contactRow(i, "lk-" + i, "Person " + i));
        Map<String, Object> ni = contactRow(1, "missing-id", "Missing"); ni.remove(ContactsContract.Contacts._ID); rows.add(ni);
        rows.add(contactRow(-1, "invalid-id", "Invalid")); Map<String, Object> ti = contactRow(1, "text-id", "Text"); ti.put(ContactsContract.Contacts._ID, "999bad"); rows.add(ti);
        rows.add(contactRow(1000, null, "Missing lk")); while (rows.size() < 500) rows.add(rows.get(0)); rows.add(contactRow(56, "lk-56", "Outside"));
        Cursor[] lc = {null};
        h.resolver.provider = new ContentProviderClient((u, p, s, a, o, sig) -> {
            if (ContactsContract.Contacts.CONTENT_URI.equals(u)) return lc[0] = new Cursor(rows, List.of(p));
            if (Data.CONTENT_URI.equals(u)) return new Cursor(List.of(), List.of(p));
            return new Cursor(List.of(rows.get(Integer.parseInt(u.getLastPathSegment()) - 1)), List.of(p));
        });
        new Contacts(h, Runnable::run, true, (ho, sh, lim, cf, cn) -> { check(lc[0].closed && lc[0].rowsVisited == 500 && sh.size() == 55 && lim == 50, "scan cap"); cf.accept(sh); return () -> {}; }).start(req(true, "phone"), r::add);
        System.out.println(take(r, "completed"));
    }
    static void testDefaultPermissionFreeMode() {
        Activity h = new Activity(); h.pm.activities.add(Phone.CONTENT_URI); h.pm.activities.add(Email.CONTENT_URI); h.pm.hasContactsProvider = true;
        check(Contacts.modes(h, false).equals(List.of("single-phone", "single-email")) && h.checkPermissionCalls == 0 && h.permissionRequests == 0, "default modes");
        Queue<Runnable> w = new ArrayDeque<>(); List<JSONObject> r = new ArrayList<>(); Contacts c = new Contacts(h, w::add, false);
        for (JSONObject rq : List.of(req(false, "phone", "email"), req(false, "postal"), req(false, "organization"), req(false), req(true, "phone"))) { c.start(rq, true, "o", r::add); take(r, "unsupported"); }
        check(h.permissionRequests == 0 && h.launches == 0, "default no launch");
        Uri pr = new Uri("content://com.android.contacts/data/99"); h.grantedUri = pr;
        h.resolver.provider = new ContentProviderClient((u, p, s, a, o, sig) -> {
            Map<String, Object> row = new HashMap<>(); row.put(ContactsContract.Contacts.LOOKUP_KEY, "legacy-key"); row.put(Phone.DISPLAY_NAME, "Ada Lovelace");
            row.put(Data.DATA1, "+1-555-0100"); row.put(Data.DATA2, 0); row.put(Data.DATA3, "Mobile"); return new Cursor(List.of(row), List.of(p));
        });
        c.start(req(false, "phone"), true, "o", r::add); check(h.permissionRequests == 0 && Phone.CONTENT_URI.equals(h.lastIntent.data) && c.activityResult(h.lastCode, Activity.RESULT_OK, new Intent(null, pr)), "legacy phone");
        drain(w); System.out.println(take(r, "completed"));
    }
    static void testDiscoveryWithoutPrompting() {
        Activity h = providerHost();
        check(Contacts.modes(h, true).equals(List.of("single-phone", "single-email", "single-postal", "multiple", "phone", "email", "postal", "organization")) && h.checkPermissionCalls == 0 && h.permissionRequests == 0 && h.pm.resolveProviderCalls == 1, "expanded");
        h.pm.hasContactsProvider = false; h.pm.activities.add(Phone.CONTENT_URI); check(Contacts.modes(h, true).equals(List.of("single-phone")), "no provider");
    }
    static void testAdmittedForegroundGate() {
        Activity h = providerHost(); List<JSONObject> r = new ArrayList<>();
        new Contacts(h, new ArrayDeque<Runnable>()::add, true).start(req(false, "phone", "email"), false, "o", r::add);
        take(r, "cancelled"); check(h.launches == 0 && h.permissionRequests == 0 && h.resolver.acquired == 0, "unadmitted");
    }
    static void testPermissionFlows() {
        Activity h = new Activity(); h.pm.hasContactsProvider = true; h.pm.activities.add(ContactsContract.Contacts.CONTENT_URI); h.pm.activities.add(Phone.CONTENT_URI);
        List<JSONObject> r = new ArrayList<>(); Contacts c = new Contacts(h, new ArrayDeque<Runnable>()::add, true);
        c.start(req(false, "phone"), true, "o", r::add); check(h.permissionRequests == 0 && Phone.CONTENT_URI.equals(h.lastIntent.data) && c.activityResult(h.lastCode, Activity.RESULT_CANCELED, null), "legacy"); take(r, "cancelled");
        h.pm.revokedByPolicy = true; c.start(req(false, "phone", "email"), true, "o", r::add); take(r, "denied"); check(h.permissionRequests == 0, "revoked"); h.pm.revokedByPolicy = false;
        c.start(req(false, "phone", "email"), true, "o", r::add); check(h.permissionRequests == 1 && Manifest.permission.READ_CONTACTS.equals(h.lastPermissions[0]), "prompt");
        c.pause(); check(r.isEmpty() && c.permissionsResult(h.lastPermissionCode, new int[]{PackageManager.PERMISSION_DENIED}), "deny"); take(r, "denied"); check(h.permissionRequests == 1 && h.launches == 1, "no loop");
        c.start(req(false, "organization"), true, "o", r::add); check(c.permissionsResult(h.lastPermissionCode, new int[0]), "empty"); take(r, "cancelled");
        c.start(req(false, "organization"), true, "o", r::add); c.pause(); h.readContactsGrant = PackageManager.PERMISSION_GRANTED; int lb = h.launches;
        check(c.permissionsResult(h.lastPermissionCode, new int[]{PackageManager.PERMISSION_GRANTED}) && h.launches == lb, "paused grant");
        c.resume(); check(h.launches == lb + 1 && ContactsContract.Contacts.CONTENT_URI.equals(h.lastIntent.data) && c.activityResult(h.lastCode, Activity.RESULT_CANCELED, null), "resumed"); take(r, "cancelled");
    }
    static void testSingleMultiFieldAndBounds() {
        Activity h = providerHost(); Queue<Runnable> w = new ArrayDeque<>(); List<JSONObject> r = new ArrayList<>(); Contacts c = new Contacts(h, w::add, true);
        String lk = "raw-secret%2Flookup"; Uri pUri = ContactsContract.Contacts.getLookupUri(77, lk), rUri = Uri.withAppendedPath(ContactsContract.Contacts.CONTENT_URI, "77"), lUri = Uri.withAppendedPath(ContactsContract.Contacts.CONTENT_LOOKUP_URI, lk);
        List<String[]> projs = new ArrayList<>(), qArgs = new ArrayList<>(); List<Map<String, Object>> dr = new ArrayList<>();
        dr.add(dataRow(77L, StructuredName.CONTENT_ITEM_TYPE, null, "Ada\u0007", "Lovelace"));
        for (int i = 0; i < 25; i++) dr.add(dataRow(77L, Phone.CONTENT_ITEM_TYPE, "+1-555-01" + String.format("%02d", i), 0, "Line " + i));
        dr.add(dataRow(77L, Phone.CONTENT_ITEM_TYPE, "+1-555-0100", 0, "Line 0")); dr.add(dataRow(77L, Email.CONTENT_ITEM_TYPE, "ada@example.invalid", 0, "Work"));
        dr.add(dataRow(77L, StructuredPostal.CONTENT_ITEM_TYPE, "10 Downing\r\n\u0000" + "é".repeat(1200), null, null));
        dr.add(dataRow(77L, Organization.CONTENT_ITEM_TYPE, "é".repeat(300), null, null)); dr.add(dataRow(999L, Phone.CONTENT_ITEM_TYPE, "+1-555-9999", 0, "Other"));
        for (Map<String, Object> row : dr) if (Long.valueOf(77).equals(row.get(Data.CONTACT_ID))) row.put(ContactsContract.Contacts.LOOKUP_KEY, lk);
        ContentProviderClient cl = new ContentProviderClient((u, p, s, a, o, sig) -> {
            if (List.of(pUri, rUri, lUri).contains(u)) return new Cursor(List.of(contactRow(77L, lk, "Ada Display")), List.of(p));
            check(Data.CONTENT_URI.equals(u), "uri " + u); projs.add(p); qArgs.add(a); return new Cursor(dr, List.of(p));
        });
        h.resolver.provider = cl;
        c.start(req(false, "phone", "email", "postal", "organization"), true, "o", r::add); check(c.activityResult(h.lastCode, Activity.RESULT_OK, new Intent(null, pUri)), "p1"); drain(w);
        JSONObject full = take(r, "completed"), c1 = full.optJSONObject("contacts").optJSONArray("contacts").optJSONObject(0); String id1 = c1.optString("id"), postal = c1.optJSONArray("postal").optString(0);
        check(cl.closed && id1.startsWith("contact-") && !id1.contains("raw-secret") && !id1.contains("77") && !id1.contains("content://")
            && "Ada".equals(c1.optString("givenName")) && "Lovelace".equals(c1.optString("familyName")) && c1.optJSONArray("phones").length() == 20
            && c1.optString("organization").getBytes(StandardCharsets.UTF_8).length <= 512 && postal.getBytes(StandardCharsets.UTF_8).length <= 2048 && !postal.contains("\r") && !postal.contains("\u0000"), "bounds");
        System.out.println(full);
        qArgs.clear(); c.start(req(false, "phone", "organization"), true, "o", r::add); check(c.activityResult(h.lastCode, Activity.RESULT_OK, new Intent(null, rUri)), "p2"); drain(w);
        JSONObject part = take(r, "completed"), c2 = part.optJSONObject("contacts").optJSONArray("contacts").optJSONObject(0);
        check(!List.of(qArgs.get(0)).contains(Email.CONTENT_ITEM_TYPE) && !List.of(qArgs.get(0)).contains(StructuredPostal.CONTENT_ITEM_TYPE) && id1.equals(c2.optString("id")) && !c2.has("emails") && !c2.has("postal") && c2.has("phones") && c2.has("organization"), "partial");
        System.out.println(part);
        projs.clear(); c.start(req(false), true, "o", r::add); check(c.activityResult(h.lastCode, Activity.RESULT_OK, new Intent(null, lUri)), "p3"); drain(w);
        JSONObject nm = take(r, "completed"), c3 = nm.optJSONObject("contacts").optJSONArray("contacts").optJSONObject(0);
        check(!List.of(projs.get(0)).contains(Data.DATA1) && !c3.has("phones") && !c3.has("emails") && !c3.has("postal") && !c3.has("organization"), "namesOnly");
        System.out.println(nm);
    }
    @SuppressWarnings("unchecked")
    static void testMultipleSelectionAndCap() {
        Activity h = providerHost(); Queue<Runnable> w = new ArrayDeque<>(); List<JSONObject> r = new ArrayList<>();
        List<Map<String, Object>> ac = new ArrayList<>(), ad = new ArrayList<>();
        for (int i = 1; i <= 55; i++) {
            ac.add(contactRow(i, "lk-" + i, "Person " + i)); ad.add(dataRow(i, StructuredName.CONTENT_ITEM_TYPE, null, "First" + i, "Last" + i));
            ad.add(dataRow(i, Phone.CONTENT_ITEM_TYPE, "+1-555-" + String.format("%04d", i), 0, "Mobile")); ad.add(dataRow(i, Email.CONTENT_ITEM_TYPE, "p" + i + "@example.invalid", 0, "Work"));
            ad.add(dataRow(i, StructuredPostal.CONTENT_ITEM_TYPE, i + " Main St\nCity", null, null)); ad.add(dataRow(i, Organization.CONTENT_ITEM_TYPE, "Org " + i, null, null));
        }
        h.resolver.provider = new ContentProviderClient((u, p, s, a, o, sig) -> {
            if (ContactsContract.Contacts.CONTENT_URI.equals(u)) return new Cursor(ac, List.of(p));
            if (Data.CONTENT_URI.equals(u)) return new Cursor(ad, List.of(p));
            int id = Integer.parseInt(u.getLastPathSegment()); check(ContactsContract.Contacts.getLookupUri(id, "lk-" + id).equals(u), "lk"); return new Cursor(List.of(ac.get(id - 1)), List.of(p));
        });
        List<Contacts.ContactSummary>[] pres = new List[1]; Consumer<List<Contacts.ContactSummary>>[] conf = new Consumer[1]; Runnable[] canc = new Runnable[1]; int[] dis = {0};
        Contacts c = new Contacts(h, w::add, true, (ho, cand, lim, cf, cn) -> { check(lim == 50, "lim"); pres[0] = cand; conf[0] = cf; canc[0] = cn; return () -> dis[0]++; });
        c.start(req(true, "phone", "email", "postal", "organization"), true, "o", r::add); check(r.isEmpty() && w.size() == 1, "worker"); drain(w); check(pres[0].size() == 55, "55");
        conf[0].accept(List.of(pres[0].get(1), pres[0].get(0))); drain(w);
        JSONObject two = take(r, "completed"); JSONArray a2 = two.optJSONObject("contacts").optJSONArray("contacts");
        check(a2.length() == 2 && "First2".equals(a2.optJSONObject(0).optString("givenName")) && "First1".equals(a2.optJSONObject(1).optString("givenName")), "order"); System.out.println(two);
        c.start(req(true, "phone"), true, "o", r::add); drain(w); conf[0].accept(pres[0]); drain(w);
        JSONObject cap = take(r, "completed"); JSONArray a50 = cap.optJSONObject("contacts").optJSONArray("contacts");
        check(a50.length() == 50 && !a50.optJSONObject(0).has("emails") && a50.optJSONObject(0).has("phones"), "cap50"); System.out.println(cap);
        int ab = h.resolver.acquired; c.start(req(true, "phone"), true, "o", r::add); drain(w); check(h.resolver.acquired == ab + 1, "list only");
        canc[0].run(); take(r, "cancelled"); check(h.resolver.acquired == ab + 1, "cancel no data");
        h.resolver.provider = new ContentProviderClient((u, p, s, a, o, sig) -> new Cursor(List.of(), List.of(p)));
        c.start(req(true, "phone"), true, "o", r::add); drain(w); take(r, "cancelled");
    }
    @SuppressWarnings("unchecked")
    static void testLifecycleCancellationAndErrors() {
        Activity h = providerHost(); Queue<Runnable> w = new ArrayDeque<>(); List<JSONObject> r = new ArrayList<>(); int[] dis = {0};
        Runnable[] canc = new Runnable[1]; Consumer<List<Contacts.ContactSummary>>[] conf = new Consumer[1];
        Contacts c = new Contacts(h, w::add, true, (ho, ca, l, cf, cn) -> { conf[0] = cf; canc[0] = cn; return () -> dis[0]++; });
        List<Map<String, Object>> one = List.of(contactRow(1L, "lk-1", "Ada"));
        h.resolver.provider = new ContentProviderClient((u, p, s, a, o, sig) -> ContactsContract.Contacts.CONTENT_URI.equals(u) ? new Cursor(one, List.of(p)) : new Cursor(List.of(), List.of(p)));
        c.start(req(true, "phone"), true, "A", r::add); drain(w); c.pause(); take(r, "cancelled"); check(dis[0] == 1, "pause dis");
        conf[0].accept(List.of(new Contacts.ContactSummary(1L, "contact-1", "Ada"))); canc[0].run(); check(r.isEmpty(), "late");
        c.start(req(true, "phone"), true, "A", r::add); drain(w); c.ownerLost("B"); check(r.isEmpty(), "other"); c.ownerLost("A"); take(r, "cancelled"); check(dis[0] == 2, "owner");
        c.start(req(true, "phone"), true, "A", r::add); drain(w); check(c.cancel(), "back"); take(r, "cancelled"); check(dis[0] == 3, "back dis");
        c.start(req(true, "phone"), true, "A", r::add); drain(w); c.dispose(); check(dis[0] == 4 && r.isEmpty(), "dispose"); canc[0].run(); check(r.isEmpty(), "disp late");
        c.start(req(true, "phone"), true, "A", r::add); c.pause(); take(r, "cancelled"); drain(w); check(r.isEmpty(), "pause read");
        h.resolver.provider = null; c.start(req(true, "phone"), true, "A", r::add); drain(w); take(r, "unsupported");
        h.resolver.provider = new ContentProviderClient((u, p, s, a, o, sig) -> new Cursor(List.of(), List.of(p)));
        c.start(req(false, "phone", "email"), true, "A", r::add); c.pause(); check(r.isEmpty() && c.activityResult(h.lastCode, Activity.RESULT_OK, new Intent(null, new Uri("content://com.android.contacts/contacts/404"))), "missing"); drain(w); take(r, "failed");
        h.resolver.provider = new ContentProviderClient((u, p, s, a, o, sig) -> { throw new SecurityException("revoked"); });
        c.start(req(true, "phone"), true, "A", r::add); drain(w); take(r, "denied");
    }
}`

func TestAndroidContactsConnectLegacyHelloFallback(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "ContactsHelloChecks", "", `
    void verify(int wc, List<String> wo, boolean wm) throws Exception {
        JSONObject acc = connect(avail("lifecycle/v1", "contacts/v1"),
            Map.of("contacts/v1", List.of("single-phone", "single-email", "single-postal", "multiple", "phone", "email", "postal", "organization")));
        JSONObject ops = acc.optJSONObject("operations");
        check(calls == wc && "available".equals(acc.getJSONObject("capabilities").optString("contacts/v1")) && (ops != null) == wm && (ops == null || Objects.equals(ops.get("contacts/v1"), wo)), "acc=" + acc);
    }
    public static void main(String[] args) throws Exception {
        new ContactsHelloChecks().verify(1, List.of("single-phone", "single-email", "single-postal", "multiple", "phone", "email", "postal", "organization"), true);
        new ContactsHelloChecks().rgop("contacts/v1", "multiple").verify(2, List.of("single-phone", "single-email", "single-postal"), true);
        new ContactsHelloChecks().errOp("contacts/v1", "nativeui: invalid operations for capability \"contacts/v1\"").verify(3, null, true);
        new ContactsHelloChecks().ro().verify(2, null, false);
    }`)
}

func TestAndroidDocumentScanBuildGating(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.AndroidDocumentScan = enabled
		for _, p := range []string{"android-emu", "android-device"} {
			must(t, validateDeviceFeatures(a, p))
		}
		if bytes.Contains(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a), []byte("protected boolean documentScanEnabled() { return true; }")) != enabled {
			t.Errorf("enabled=%t: unexpected documentScanEnabled override", enabled)
		}
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "Android document scan manifest", manifest)
		assertContainsAll(t, "manifest", string(manifest), `<intent><action android:name="android.media.action.IMAGE_CAPTURE" /></intent>`, `dev.gofastr.nativeui.TransferProvider`)
		assertNotContainsAny(t, "manifest", string(manifest), `android.permission.CAMERA`)
		if enabled {
			noCam := a
			noCam.CameraUsage = ""
			if validateDeviceFeatures(noCam, "android-emu") == nil {
				t.Fatal("document scan accepted without camera")
			}
			if validateDeviceFeatures(a, "ios-sim") == nil || validateDeviceFeatures(a, "ios-device") == nil {
				t.Fatal("iOS accepted --android-document-scan")
			}
			wv := a
			wv.Renderer = "webview"
			if validateDeviceFeatures(wv, "android-emu") == nil {
				t.Fatal("WebView accepted --android-document-scan")
			}
		}
	}
	assertAndroidFeatureCLIGating(t, "../../examples/gallery/gallerynative", "--android-document-scan")
}

func TestAndroidDocumentScanHostWiring(t *testing.T) {
	activity, services := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java")
	assertAndroidJavaSections(t, []androidSectionCheck{
		{"capability advertisement", activity, "Map<String,List<String>> operations =", "JSONObject reply = connect(caps, operations);", `services.supportsDocumentScan()`},
		{"operation list", activity, "Map<String,List<String>> operations =", "JSONObject reply = connect(caps, operations);", `if (services.supportsDocumentScan()) fileOps.add("scan-document");`},
		{"protected screen lock", activity, "private void lockProtectedFrames()", "private void reopenLocked()", `services.cancelDocumentScan();`},
		{"files owner admission", activity, "private void apply(Frame ", "private void ack(", `services.files(id,response.optJSONObject("files"),admittedAction,f==current?f:null,`},
		{"show owner loss", activity, "private void show(Frame ", "private void toolbar()", `services.ownerLost(current);`},
		{"frame disposal owner loss", activity, "void dispose() {", "\n    }", `services.ownerLost(this);`},
		{"Services files dispatch", services, "public void files(", "private void streamFiles(", `documentScan.start(id, scan.optLong("maxPages", -1), scan.optLong("maxBytes", -1), admittedAction, owner,`},
		{"Services back", services, "boolean back()", "void resume()", `documentScan.cancel()`},
		{"Services resume", services, "void resume()", "void pause()", `documentScan.resume();`},
		{"Services pause", services, "void pause()", "void stopped()", `documentScan.pause();`},
		{"Services ownerLost", services, "void ownerLost(", "void save(", `documentScan.ownerLost(owner);`},
		{"Services save", services, "void save(", "void dispose()", `documentScan.save(state);`},
		{"Services dispose", services, "void dispose()", "void activityResult(", `documentScan.dispose();`},
		{"Services activityResult", services, "void activityResult(", "void permissionsResult(", `if(documentScan.activityResult(code,status))return;`},
		{"Services permissionsResult", services, "void permissionsResult(", "\n}", `if(documentScan.permissionsResult(code,grants))return;`},
	})
}

func TestAndroidDocumentScanLegacyHelloAndServicesDispatch(t *testing.T) {
	filesMethod := androidJavaSection(t, readAndroidSource(t, "Services.java"), "    public void files(", "    private void streamFiles(")
	runAndroidHelloFixture(t, "DocumentScanHostChecks", "import java.io.*;\nimport java.util.function.Consumer;\n", `
    static class FilesHost {
        interface ThrowingSupplier { JSONObject get() throws Exception; }
        static class Uri {} static class OpenableColumns { static final String DISPLAY_NAME = "name"; }
        static class Cursor implements Closeable { boolean moveToFirst(){return false;} String getString(int i){return "";} public void close(){} }
        static class ContentResolver { String getType(Uri u){return null;} Cursor query(Uri u,String[] p,String s,String[] a,String o){return null;} InputStream openInputStream(Uri u){return null;} OutputStream openOutputStream(Uri u,String m){return null;} }
        static class Extensions { interface Factory {} interface FileFactory extends Factory { void acquire(Object h,JSONObject p,Consumer<JSONObject> cb); } static Factory get(String n){return null;} }
        static class Intent { static final String ACTION_OPEN_DOCUMENT="open", ACTION_CREATE_DOCUMENT="create", CATEGORY_OPENABLE="openable", EXTRA_TITLE="title"; Intent(String a){} Intent addCategory(String c){return this;} Intent setType(String t){return this;} void putExtra(String k,String v){} }
        static class DocumentBookmarks { static boolean handles(JSONObject r){return false;} void perform(String id,JSONObject r,boolean a,Object o,Consumer<JSONObject> cb){} }
        static class DocumentScan { String gotId; long gotMaxPages, gotMaxBytes; boolean gotAdmitted; Object gotOwner; void start(String id,long mp,long mb,boolean a,Object o,Consumer<String> s){gotId=id;gotMaxPages=mp;gotMaxBytes=mb;gotAdmitted=a;gotOwner=o;s.accept("completed");} }
        static class Host { ContentResolver getContentResolver(){return new ContentResolver();} void startActivityForResult(Intent i,int c){} }
        static class Base64 { static final int DEFAULT=0; static byte[] decode(String s,int f){return new byte[0];} }
        static class MultiImport { void startFolder(String id,JSONObject p,boolean a,Object o,Consumer<JSONObject> cb){} void start(String id,JSONObject p,boolean a,Object o,Consumer<JSONObject> cb){} }
        static class MediaPicker { void start(String id,JSONObject p,boolean a,Object o,Consumer<JSONObject> cb){} }
        static final int EXPORT = 402; final DocumentBookmarks bookmarks = new DocumentBookmarks(); final DocumentScan documentScan = new DocumentScan();
        final MultiImport multiImport = new MultiImport(); final MediaPicker mediaPicker = new MediaPicker(); final Host host = new Host();
        boolean foreground = true, fileTask; int activityCode; Consumer<Uri> picked; JSONObject settled;
        boolean begin(Consumer<JSONObject> cb){return true;} void finish(JSONObject o){settled=o;} void failed(Exception e){throw new AssertionError(e);}
        void streamFiles(String id,JSONObject r){throw new AssertionError("stream");} void choose(Intent i,Consumer<Uri> cb){throw new AssertionError("choose");}
        void background(ThrowingSupplier op){} Consumer<JSONObject> taskCallback(Consumer<JSONObject> cb){return cb;}
        static byte[] read(InputStream in,int m){return new byte[0];} static JSONObject document(String n,String t,byte[] b){return new JSONObject();}
`+filesMethod+`
    }
    public static void main(String[] args) throws Exception {
        Map<String, String> caps = avail("files/v1", "lifecycle/v1", "deviceinfo/v1"); JSONObject c1 = JSON.object("connection", "c1");
        Map<String, List<String>> ops = Map.of("files/v1", List.of("stream", "scan-document"), "deviceinfo/v1", List.of("info", "battery", "locale"));
        var h0 = new DocumentScanHostChecks().ok(c1); check("c1".equals(h0.connect(caps, ops).optString("connection")) && h0.calls == 1 && List.of("stream", "scan-document").equals(h0.lastHello.getJSONObject("operations").get("files/v1")), "modern");
        var h1 = new DocumentScanHostChecks().ok(c1).ro(); check("c1".equals(h1.connect(caps, ops).optString("connection")) && h1.calls == 2 && !h1.lastHello.has("operations"), "legacy");
        var h2 = new DocumentScanHostChecks().ok(c1).rc("lifecycle/v1"); check("c1".equals(h2.connect(caps, ops).optString("connection")) && h2.calls == 2 && List.of("stream", "scan-document").equals(h2.lastHello.getJSONObject("operations").get("files/v1")), "mid");
        FilesHost svc = new FilesHost(); Object owner = new Object();
        svc.files("file-9", JSON.object("documentScan", JSON.object("maxPages", 4, "maxBytes", 3_000_000_000L)), true, owner, out -> {});
        check("file-9".equals(svc.documentScan.gotId) && svc.documentScan.gotMaxPages == 4 && svc.documentScan.gotMaxBytes == 3_000_000_000L && svc.documentScan.gotAdmitted && svc.documentScan.gotOwner == owner && svc.settled != null && "completed".equals(svc.settled.optString("status")) && svc.settled.size() == 1, "dispatch: " + svc.settled);
    }`)
}

func TestAndroidDocumentScanLifecycleAndPdf(t *testing.T) {
	readJava := func(name, cut string) (string, string) {
		raw := readAndroidSource(t, name)
		var imp strings.Builder
		for _, line := range strings.Split(raw, "\n") {
			if strings.HasPrefix(line, "import java.") {
				imp.WriteString(line + "\n")
			}
		}
		_, body, ok := strings.Cut(raw, cut)
		if !ok {
			t.Fatalf("missing %q in %s", cut, name)
		}
		return imp.String(), body
	}
	si, sb := readJava("DocumentScan.java", "final class DocumentScan")
	pi, pb := readJava("DocumentScanPdf.java", "final class DocumentScanPdf")
	bi, bb := readJava("Bounded.java", "public final class Bounded")
	var combined strings.Builder
	seen := map[string]bool{}
	for _, block := range []string{si, pi, bi, "import java.util.ArrayDeque;\nimport java.util.HashMap;\nimport java.util.Map;\nimport java.util.UUID;\n"} {
		for _, line := range strings.Split(block, "\n") {
			if line != "" && !seen[line] {
				seen[line] = true
				combined.WriteString(line + "\n")
			}
		}
	}
	combined.WriteString(readTestdata(t, "DocumentScanFixture.java"))
	combined.WriteString("\nfinal class DocumentScan" + sb + "\nfinal class DocumentScanPdf" + pb + "\nfinal class Bounded" + bb)
	runAndroidJavaFixture(t, "DocumentScanFixture", combined.String())
}

func TestAndroidIntentCameraPermission(t *testing.T) {
	t.Parallel()
	src := readAndroidSource(t, "Services.java")
	capture := androidJavaSection(t, src, "    public void capture(", "    private void calendar(")
	permissions := androidJavaSection(t, src, "    void permissionsResult(", "\n}")
	runAndroidJavaFixture(t, "CameraPermission", `import java.io.File; import java.util.Arrays; import java.util.function.Consumer;
class CameraPermission {
    static class Manifest { static class permission { static final String CAMERA = "android.permission.CAMERA"; } }
    static class PackageInfo { String[] requestedPermissions; }
    static class PackageManager { static final int GET_PERMISSIONS=1, PERMISSION_GRANTED=0; static class NameNotFoundException extends Exception {} PackageInfo info=new PackageInfo(); PackageInfo getPackageInfo(String n,int f){return info;} }
    static class Uri {} static class ClipData { static ClipData newRawUri(String l,Uri u){return new ClipData();} }
    static class Intent { static final int FLAG_GRANT_READ_URI_PERMISSION=1, FLAG_GRANT_WRITE_URI_PERMISSION=2; Intent(String a){} Intent putExtra(String k,Uri u){return this;} Intent addFlags(int f){return this;} void setClipData(ClipData c){} }
    static class MediaStore { static final String ACTION_IMAGE_CAPTURE="capture", EXTRA_OUTPUT="output"; }
    static class DocumentScan { static Intent cameraIntent(Uri u){return new Intent(MediaStore.ACTION_IMAGE_CAPTURE).putExtra(MediaStore.EXTRA_OUTPUT,u);} boolean permissionsResult(int c,int[] g){return false;} }
    static class Contacts { boolean permissionsResult(int c,int[] g){return false;} }
    static class TransferProvider { static File create(Host h,String n){return new File(n);} static Uri uri(Host h,File f){return new Uri();} }
    static class DeviceLocation { static final int PERMISSION_REQUEST=497; void permissionsResult(int[] g){throw new AssertionError("wrong");} }
    static class BackgroundLocation { boolean permissionsResult(int c,int[] g){return false;} }
    static class CalendarEvents { static final int PERMISSION_REQUEST=409; int calls; int[] received; void permissionsResult(int[] g){calls++;received=g;} }
    static class BluetoothLE { void permissionsResult(int c,int[] g){} }
    static class JSON { static String object(String k,String v){return v;} }
    static class Context {
        PackageManager manager=new PackageManager(); boolean granted; int requests, launches;
        String getPackageName(){return "test";} PackageManager getPackageManager(){return manager;} boolean canUseCamera(){return true;}
        int checkSelfPermission(String p){return granted?0:-1;}
        void requestPermissions(String[] n,int c){if(c!=CAMERA||!Arrays.equals(n,new String[]{Manifest.permission.CAMERA}))throw new AssertionError(); requests++;}
        void startActivityForResult(Intent i,int c){if(manager.info.requestedPermissions!=null&&!granted)throw new SecurityException("denied"); launches++;}
    }
    static class Host extends Context {}
    static final int CAMERA=403, MICROPHONE=405, NOTIFICATION=406;
    final DeviceLocation location=new DeviceLocation(); final BackgroundLocation backgroundLocation=new BackgroundLocation();
    final CalendarEvents calendar=new CalendarEvents(); final Contacts contacts=new Contacts();
    final DocumentScan documentScan=new DocumentScan(); final BluetoothLE bluetoothLE=new BluetoothLE(); final Host host=new Host();
    Runnable permissionGranted; Consumer<Uri> picked; File cameraFile; Object result=new Object(); String status; int activityCode;
    String outcome(String s,String m){return s;} void finish(String v){status=v;} void releaseCapture(){cameraFile=null;} void failed(Exception e){throw new AssertionError(e);}
`+capture+permissions+`
    public static void main(String[] args) {
        for (String mode : new String[]{"undeclared","granted","allow","deny"}) {
            CameraPermission s = new CameraPermission(); Host h = s.host;
            if (!"undeclared".equals(mode)) h.manager.info.requestedPermissions = new String[]{Manifest.permission.CAMERA};
            h.granted = "granted".equals(mode); Consumer<Uri> cb = u -> {}; s.capture(cb);
            boolean prompts = "allow".equals(mode) || "deny".equals(mode);
            if (h.requests != (prompts ? 1 : 0) || h.launches != (prompts ? 0 : 1)) throw new AssertionError(mode);
            if ("allow".equals(mode)) { h.granted = true; s.permissionsResult(CAMERA, new int[]{0}); }
            if ("deny".equals(mode)) { s.permissionsResult(CAMERA, new int[]{-1}); if (!"denied".equals(s.status) || h.launches != 0) throw new AssertionError(mode); }
            else if (h.launches != 1 || s.picked != cb || s.activityCode != CAMERA) throw new AssertionError(mode);
            if (s.calendar.calls != 0) throw new AssertionError("cal");
        }
        CameraPermission s = new CameraPermission(); Runnable op = () -> { throw new AssertionError("wrong"); }; s.permissionGranted = op;
        int[] g = {0, -1}; s.permissionsResult(409, g);
        if (s.calendar.calls != 1 || !Arrays.equals(s.calendar.received, g) || s.permissionGranted != op || s.status != null || s.host.launches != 0) throw new AssertionError("cal fwd");
    }
}`)
}

func TestAndroidClipboardWiring(t *testing.T) {
	for file, expected := range map[string][]string{
		"GofastrActivity.java": {
			`clipboardModes = services.clipboardOperations()`, `operations.put("clipboard/v1", clipboardModes)`, `private volatile long clipboardGeneration;`,
			`kind.equals("action") ? clipboardOwner(f) : null`, `if (!focused && current != null && !current.modal) clipboardGeneration++`,
			`if (!focused && current == frame) clipboardGeneration++`, `if(current!=frame)clipboardGeneration++`,
			`applyMutation(f,response,settled,req,actionGeneration,generation,brightnessReceipt!=null,scope,clipboardOwner,orientationLease,orientationReceipt!=null)`,
			`apply(frame, response, reply, actionGeneration, generation, brightnessResult, scope, clipboardOwner, orientationLease, orientationReceipt)`,
			`apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE,false,null,null,ScreenOrientation.INELIGIBLE,false)`,
			`ClipboardAccess.requiresOwner(service)`, `settleService(f,reply.optString("serviceId"),ClipboardAccess.cancelled(service))`,
			`services.run(service,admittedAction,f==current?f:null,scope,clipboardOwner,lease == null ? ScreenOrientation.INELIGIBLE : lease,actionGeneration,result ->`,
			`mutate(f,"service-result",JSON.object("serviceId",id,"serviceResult",result)`,
			`if (operations.containsKey("clipboard/v1")) hello.getJSONObject("operations").put("clipboard/v1", new JSONArray(Arrays.asList("read", "write")));`,
			`omitClipboardOperations(hello, clipboardOps, "read-files", "write-files")`,
		},
		"Services.java": {
			`clipboard=new ClipboardAccess(host,host.workers,host.main::post)`, `return clipboard.operations()`,
			`clipboard.perform(request.getJSONObject("clipboard"),clipboardOwner,taskCallback(this::finish))`, `clipboard.dispose()`,
		},
		"TransferProvider.java": {
			`static boolean available(Context context)`, `static File createClipboard(Context context,String name,String mediaType)`,
			`if(type==null && "png".equals(lower))return "image/png";`, `public String[] getStreamTypes(Uri uri,String mimeTypeFilter)`,
			`if(!mode.equals("r") && "clipboard.png".equals(file.getName()))throw new FileNotFoundException();`,
			`if(!mode.equals("r") && file.getParentFile().getName().startsWith(CLIPBOARD_PREFIX))throw new FileNotFoundException();`,
		},
	} {
		src := readAndroidSource(t, file)
		assertContainsAll(t, file, src, expected...)
		if file == "GofastrActivity.java" {
			assertAndroidJavaSections(t, []androidSectionCheck{
				{"pause", src, "    @Override protected void onPause()", "    @Override protected void onSaveInstanceState(", "clipboardGeneration++;"},
				{"destroy", src, "    @Override protected void onDestroy()", "    JSONObject command(", "clipboardGeneration++;"},
				{"navigation", src, "    private void open(", "    private void show(", "clipboardGeneration++;"},
				{"presentation", src, "    private void present(", "    private void watch(", "clipboardGeneration++;"},
			})
		}
	}
	wantOps := []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles, sharing.ClipboardWriteFiles}
	for _, p := range inspectcmd.InspectProfiles() {
		if p.Name == "android" && !slices.Equal(p.Operations[string(nativeui.CapabilityClipboard)], wantOps) {
			t.Fatalf("android clipboard ops = %v, want %v", p.Operations[string(nativeui.CapabilityClipboard)], wantOps)
		}
	}
}

func TestAndroidClipboardOnJVM(t *testing.T) {
	activity, access, text, bounded := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "ClipboardAccess.java"), readAndroidSource(t, "ClipboardText.java"), readAndroidSource(t, "Bounded.java")
	imports := androidJavaSection(t, access, "import java.io.ByteArrayOutputStream;", "/**") + androidJavaSection(t, text, "import java.nio.CharBuffer;", "/**")
	cutClass := func(src, marker string) string {
		_, body, ok := strings.Cut(src, marker)
		if !ok {
			t.Fatalf("missing %s", marker)
		}
		return body
	}
	injected := "    static final class Bounded" + cutClass(bounded, "public final class Bounded") +
		"\n    static final class ClipboardText" + cutClass(text, "final class ClipboardText") +
		"\n    static final class ClipboardAccess" + cutClass(access, "final class ClipboardAccess") +
		androidJavaSection(t, activity, "    private boolean clipboardWindowFocused(", "    private void mutate(")
	runAndroidJavaFixture(t, "AndroidClipboardFixture", imports+strings.Replace(readTestdata(t, "AndroidClipboardFixture.java"), "    // Production clipboard adapter and ownership checks", injected, 1))
}
