import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.Executor;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.Consumer;
import java.util.regex.Pattern;

// Synthetic Android environment for executable provider and activity-result checks.
class AndroidContactsPicker {
    static final String LOOKUP_KEY = "lookup", DISPLAY_NAME_PRIMARY = "display_name", SESSION = "android.provider.action.PICK_CONTACTS";
    static final Uri GRANTED = new Uri("content://10@example.com/sessions/one");
    static final Uri PHONE_ROW = new Uri("content://synthetic.contacts/data/42");

    static class Build { static class VERSION { static int SDK_INT = 34; } }
    static class Manifest { static class permission { static final String READ_CONTACTS = "android.permission.READ_CONTACTS"; } }
    static class OperationCanceledException extends RuntimeException {}
    static class CancellationSignal {
        private volatile boolean cancelled;
        void cancel() { cancelled = true; }
        void throwIfCanceled() { if (cancelled) throw new OperationCanceledException(); }
    }
    static class Button { void setEnabled(boolean enabled) {} void setText(CharSequence text) {} }
    static class ListView { void setItemChecked(int pos, boolean checked) {} }
    static class AlertDialog {
        static final int BUTTON_POSITIVE = -1;
        ListView getListView() { return new ListView(); }
        Button getButton(int which) { return new Button(); }
        void show() {}
        void dismiss() {}
        interface OnMultiChoiceClickListener { void onClick(Object dialog, int which, boolean isChecked); }
        interface OnClickListener { void onClick(Object dialog, int which); }
        interface OnCancelListener { void onCancel(Object dialog); }
        static class Builder {
            Builder(Context c) {}
            Builder setTitle(CharSequence t) { return this; }
            Builder setMultiChoiceItems(CharSequence[] items, boolean[] checked, OnMultiChoiceClickListener l) { return this; }
            Builder setPositiveButton(CharSequence t, OnClickListener l) { return this; }
            Builder setNegativeButton(CharSequence t, OnClickListener l) { return this; }
            Builder setOnCancelListener(OnCancelListener l) { return this; }
            AlertDialog create() { return new AlertDialog(); }
        }
    }
    static class ContactsContract {
        static final String AUTHORITY = "com.android.contacts";
        static class Contacts {
            static final Uri CONTENT_URI = new Uri("content://com.android.contacts/contacts");
            static final Uri CONTENT_LOOKUP_URI = Uri.withAppendedPath(CONTENT_URI, "lookup");
            static final String _ID = "_id";
            static Uri getLookupUri(long id, String key) {
                return Uri.withAppendedPath(Uri.withAppendedPath(CONTENT_LOOKUP_URI, key), Long.toString(id));
            }
            static boolean isEnterpriseContactId(long id) { return id >= 1_000_000_000; }
        }
    }
    static class Process {
        static int myPid() { return 123; }
        static int myUid() { return 456; }
    }
    static class Uri {
        final java.net.URI value;
        Uri(String value) { this.value = java.net.URI.create(value); }
        static Uri withAppendedPath(Uri uri, String path) { return new Uri(uri.value + "/" + path); }
        String getScheme() { return value.getScheme(); }
        String getEncodedAuthority() { return value.getRawAuthority(); }
        String getEncodedPath() { return value.getRawPath(); }
        String getEncodedQuery() { return value.getRawQuery(); }
        String getEncodedFragment() { return value.getRawFragment(); }
        List<String> getPathSegments() { return List.of(value.getPath().substring(1).split("/")); }
        String getLastPathSegment() { return getPathSegments().get(getPathSegments().size() - 1); }
    }
    static class Intent {
        static final String ACTION_PICK = "android.intent.action.PICK", EXTRA_ALLOW_MULTIPLE = "android.intent.extra.ALLOW_MULTIPLE";
        static final int FLAG_GRANT_READ_URI_PERMISSION = 1;
        final String action;
        final Uri data;
        String type;
        final Map<String, Object> extras = new HashMap<>();
        Intent(String action) { this(action, null); }
        Intent(String action, Uri data) { this.action = action; this.data = data; }
        Intent setType(String type) { this.type = type; return this; }
        Intent setClassName(String pkg, String cls) { throw new AssertionError("unexpected expanded picker"); }
        Intent putExtra(String key, Object value) { extras.put(key, value); return this; }
        Intent putStringArrayListExtra(String key, ArrayList<String> list) { return putExtra(key, list); }
        Object resolveActivity(PackageManager pm) { return pm.resolveActivity(this, PackageManager.MATCH_DEFAULT_ONLY); }
        Uri getData() { return data; }
    }
    static class ActivityNotFoundException extends RuntimeException {}
    static class ResolveInfo {
        static class ActivityInfo {
            boolean exported;
            String packageName, name;
        }
        ActivityInfo activityInfo;
    }
    static class PackageManager {
        static final int MATCH_DEFAULT_ONLY = 1, MATCH_SYSTEM_ONLY = 2, PERMISSION_GRANTED = 0;
        boolean session;
        final Set<Object> legacy = new HashSet<>();
        Object resolveContentProvider(String authority, int flags) { return null; }
        boolean isPermissionRevokedByPolicy(String permission, String pkg) { return false; }
        List<ResolveInfo> queryIntentActivities(Intent intent, int flags) {
            throw new AssertionError("unexpected expanded picker lookup");
        }
        Object resolveActivity(Intent intent, int flags) {
            if (SESSION.equals(intent.action)) {
                check(flags == (MATCH_DEFAULT_ONLY | MATCH_SYSTEM_ONLY), "session discovery must match the system picker");
                check(Build.VERSION.SDK_INT >= 37, "session picker probed on an old OS");
                return session ? this : null;
            }
            check(Intent.ACTION_PICK.equals(intent.action), "unexpected pick action");
            return legacy.contains(intent.data == null ? intent.type : intent.data) ? this : null;
        }
    }
    static class Context {
        final PackageManager pm = new PackageManager();
        final ContentResolver resolver = new ContentResolver();
        Uri granted;
        String getPackageName() { return "dev.gofastr.test"; }
        int checkSelfPermission(String permission) { return -1; }
        PackageManager getPackageManager() { return pm; }
        Object getResources() { return null; }
        ContentResolver getContentResolver() { return resolver; }
        int checkUriPermission(Uri uri, int pid, int uid, int flags) {
            check(pid == Process.myPid() && uid == Process.myUid()
                && flags == Intent.FLAG_GRANT_READ_URI_PERMISSION, "expected a read grant for this app");
            return granted == uri ? PackageManager.PERMISSION_GRANTED : -1;
        }
    }
    static class Activity extends Context {
        static final int RESULT_OK = -1, RESULT_CANCELED = 0;
        int code, launches;
        Intent intent;
        RuntimeException sessionLaunchError;
        void requestPermissions(String[] permissions, int code) {}
        void runOnUiThread(Runnable r) { r.run(); }
        void startActivityForResult(Intent intent, int code) {
            if (SESSION.equals(intent.action) && sessionLaunchError != null) throw sessionLaunchError;
            this.intent = intent;
            this.code = code;
            launches++;
        }
    }
    static class ContentResolver {
        Uri expected;
        ContentProviderClient provider;
        int acquired;
        ContentProviderClient acquireUnstableContentProviderClient(String authority) { return provider; }
        ContentProviderClient acquireUnstableContentProviderClient(Uri uri) {
            check(uri == expected, "queried a different URI from the one granted by the picker");
            acquired++;
            return provider;
        }
    }
    static class ContentProviderClient implements AutoCloseable {
        final List<Map<String, Object>> rows;
        RuntimeException error;
        Cursor cursor;
        boolean closed, nullCursor, badColumns;
        ContentProviderClient(List<Map<String, Object>> rows) { this.rows = rows; }
        Cursor query(Uri uri, String[] projection, String selection, String[] args, String sort, CancellationSignal signal) {
            return query(uri, projection, selection, args, sort);
        }
        Cursor query(Uri uri, String[] projection, String selection, String[] args, String sort) {
            check(selection == null && args == null && sort == null, "picker URI already scopes the query");
            if (error != null) throw error;
            if (nullCursor) return null;
            cursor = new Cursor(rows, List.of(projection));
            cursor.badColumns = badColumns;
            return cursor;
        }
        public void close() { closed = true; }
    }
    static class Cursor implements AutoCloseable {
        static final int FIELD_TYPE_INTEGER = 1;
        final List<Map<String, Object>> rows;
        final List<String> columns;
        boolean closed, badColumns;
        int index = -1;
        Cursor(List<Map<String, Object>> rows, List<String> columns) { this.rows = rows; this.columns = columns; }
        Object get(int column) { return rows.get(index).get(columns.get(column)); }
        boolean moveToNext() { return ++index < rows.size(); }
        String[] getColumnNames() {
            String[] names = columns.toArray(new String[0]);
            if (badColumns) names[0] = "renamed_lookup";
            return names;
        }
        String getString(int column) { return (String) get(column); }
        boolean isNull(int column) { return get(column) == null; }
        int getType(int column) { return get(column) instanceof Number ? FIELD_TYPE_INTEGER : 0; }
        int getInt(int column) { return (int) get(column); }
        long getLong(int column) { return ((Number) get(column)).longValue(); }
        public void close() { closed = true; }
    }
    static class Data {
        static final Uri CONTENT_URI = new Uri("content://com.android.contacts/data");
        static final String CONTACT_ID = "contact_id", MIMETYPE = "mimetype", DATA1 = "data1", DATA2 = "data2", DATA3 = "data3";
    }
    static class Phone {
        static final String CONTENT_ITEM_TYPE = "vnd.android.cursor.item/phone_v2", DISPLAY_NAME = DISPLAY_NAME_PRIMARY;
        static final Uri CONTENT_URI = new Uri("content://synthetic.contacts/data/phones");
        static CharSequence getTypeLabel(Object resources, int type, String label) { return type == 0 && label != null ? label : "Phone"; }
    }
    static class Email {
        static final String CONTENT_ITEM_TYPE = "vnd.android.cursor.item/email_v2";
        static final Uri CONTENT_URI = new Uri("content://synthetic.contacts/data/emails");
        static CharSequence getTypeLabel(Object resources, int type, String label) { return type == 0 && label != null ? label : "Email"; }
    }
    static class StructuredPostal {
        static final String CONTENT_TYPE = "vnd.android.cursor.dir/postal-address_v2", CONTENT_ITEM_TYPE = "vnd.android.cursor.item/postal-address_v2";
        static final String FORMATTED_ADDRESS = Data.DATA1, DISPLAY_NAME = DISPLAY_NAME_PRIMARY;
    }
    static class Organization { static final String CONTENT_ITEM_TYPE = "vnd.android.cursor.item/organization"; }
    static class StructuredName {
        static final String CONTENT_ITEM_TYPE = "vnd.android.cursor.item/name", GIVEN_NAME = Data.DATA2, FAMILY_NAME = Data.DATA3;
    }
    static class JSONObject {
        final Map<String, Object> fields;
        JSONObject() { this(Map.of()); }
        JSONObject(Map<String, ?> fields) { this.fields = new LinkedHashMap<>(fields); }
        JSONObject(String unused) { throw new UnsupportedOperationException(); }
        JSONObject put(String name, Object value) { fields.put(name, value); return this; }
        JSONObject optJSONObject(String name) { return (JSONObject) fields.get(name); }
        JSONArray optJSONArray(String name) { return (JSONArray) fields.get(name); }
        String optString(String name) { return (String) fields.getOrDefault(name, ""); }
        boolean optBoolean(String name) { return (boolean) fields.getOrDefault(name, false); }
        boolean has(String name) { return fields.containsKey(name); }
        Iterator<String> keys() { return fields.keySet().iterator(); }
        public String toString() {
            StringJoiner json = new StringJoiner(",", "{", "}");
            fields.forEach((key, value) -> json.add(encode(key) + ":" + encode(value)));
            return json.toString();
        }
    }
    static class JSONArray {
        final List<Object> values = new ArrayList<>();
        JSONArray put(Object value) { values.add(value); return this; }
        int length() { return values.size(); }
        String optString(int index) { return (String) values.get(index); }
        JSONObject object(int index) { return (JSONObject) values.get(index); }
        public String toString() {
            StringJoiner json = new StringJoiner(",", "[", "]");
            values.forEach(value -> json.add(encode(value)));
            return json.toString();
        }
    }
    static String encode(Object value) {
        if (!(value instanceof String)) return value.toString();
        return "\"" + ((String) value).replace("\\", "\\\\").replace("\"", "\\\"").replace("\t", "\\t").replace("\n", "\\n") + "\"";
    }

    // JSON_SOURCE
    // Contacts_SOURCE

    final Activity host = new Activity();
    final Queue<Runnable> work = new ArrayDeque<>();
    final Contacts picker = new Contacts(host, work::add);
    final List<JSONObject> results = new ArrayList<>();

    static void check(boolean success, String description) {
        if (!success) throw new AssertionError(description);
    }
    static JSONObject request(boolean multiple, String... fields) {
        JSONArray values = new JSONArray();
        for (String field : fields) values.put(field);
        return JSON.object("multiple", multiple, "fields", values);
    }
    static Map<String, Object> row(String id, String name, String mime, String value) {
        return Map.of(LOOKUP_KEY, id, DISPLAY_NAME_PRIMARY, name, Data.MIMETYPE, mime, Data.DATA1, value);
    }
    void start(JSONObject request) { picker.start(request, results::add); }
    JSONObject expect(String status) {
        check(results.size() == 1, "expected exactly one outcome, got " + results);
        JSONObject result = results.remove(0);
        check(status.equals(result.optString("status")), "expected " + status + ", got " + result);
        check(result.has("contacts") == status.equals("completed"), "unexpected contact payload");
        return result;
    }
    ContentProviderClient provider(Uri uri, List<Map<String, Object>> rows) {
        host.granted = uri;
        host.resolver.expected = uri;
        host.resolver.provider = new ContentProviderClient(rows);
        return host.resolver.provider;
    }
    void selected(Uri uri) {
        Intent selected = new Intent(null, uri);
        check(picker.activityResult(host.code, Activity.RESULT_OK, selected), "selection was lost");
        check(!picker.activityResult(host.code, Activity.RESULT_OK, selected), "duplicate result was handled");
        check(results.isEmpty(), "contact data read on the activity thread");
        check(work.size() == 1, "expected exactly one provider read");
        work.remove().run();
    }
    void negotiation() {
        check(Contacts.modes(host).isEmpty(), "reported a missing picker");
        check(!Contacts.supportsSinglePhone(host), "phone mode reported without a picker");
        host.pm.session = true;
        host.pm.legacy.add(StructuredPostal.CONTENT_TYPE);
        check(!Contacts.supportsSinglePhone(host), "postal picker advertised phone mode");
        host.pm.legacy.add(Phone.CONTENT_URI);
        check(Contacts.supportsSinglePhone(host), "legacy phone picker was not discovered");
        check(Contacts.modes(host).equals(List.of("single-phone", "single-postal")), "unexpected API 34 modes");
        start(request(true, "phone", "email"));
        expect("unsupported");
        start(request(false, "organization"));
        expect("unsupported");
        start(request(false, "email"));
        expect("unsupported");
        check(host.launches == 0, "unsupported requests opened a picker");
        start(request(false, "phone"));
        check(host.intent.data == Phone.CONTENT_URI, "old Android phone picker changed");
        int cancelled = host.code;
        check(picker.activityResult(cancelled, Activity.RESULT_CANCELED, null), "cancellation lost");
        expect("cancelled");
        check(host.resolver.acquired == 0, "cancelled selection read the provider");

        Build.VERSION.SDK_INT = 37;
        host.pm.legacy.remove(Phone.CONTENT_URI);
        check(Contacts.supportsSinglePhone(host), "session phone picker was not discovered");
        host.pm.legacy.add(Phone.CONTENT_URI);
        host.pm.legacy.add(Email.CONTENT_URI);
        check(Contacts.modes(host).equals(List.of("single-phone", "single-email", "single-postal", "session")), "missing session modes");
        host.sessionLaunchError = new ActivityNotFoundException();
        start(request(false, "email"));
        check(host.intent.data == Email.CONTENT_URI, "vanished system picker did not fall back to the email picker");
        check(!picker.activityResult(cancelled, Activity.RESULT_OK, new Intent(null, PHONE_ROW)), "late result claimed a newer pick");
        provider(PHONE_ROW, List.of(row("", "Synthetic Contact", Email.CONTENT_ITEM_TYPE, "a@example.invalid")));
        selected(PHONE_ROW);
        JSONObject completed = expect("completed");
        JSONObject contact = completed.optJSONObject("contacts").optJSONArray("contacts").object(0);
        check(contact.optString("id").equals("42") && contact.has("emails"), "legacy row id or email was lost");
        System.out.println(completed);
        start(request(true, "email"));
        expect("unsupported");

        host.sessionLaunchError = new SecurityException();
        int launches = host.launches;
        start(request(false, "phone"));
        expect("denied");
        check(host.launches == launches, "permission denial fell back to another picker");
        host.sessionLaunchError = null;
        host.pm.session = false;
        start(request(false, "postal"));
        check(StructuredPostal.CONTENT_TYPE.equals(host.intent.type), "postal row picker did not launch");
        provider(PHONE_ROW, List.of(row("legacy", "Synthetic Contact", StructuredPostal.CONTENT_ITEM_TYPE, "123 Test Street")));
        selected(PHONE_ROW);
        check(expect("completed").optJSONObject("contacts").optJSONArray("contacts").object(0).has("postal"), "postal row missing");
        host.pm.session = true;
    }
    void sessions() {
        start(request(true, "phone", "email", "postal", "organization"));
        check(SESSION.equals(host.intent.action)
            && Boolean.TRUE.equals(host.intent.extras.get(Intent.EXTRA_ALLOW_MULTIPLE))
            && Integer.valueOf(50).equals(host.intent.extras.get("android.provider.extra.PICK_CONTACTS_SELECTION_LIMIT")),
            "multi-select intent options missing");
        check(host.intent.extras.get("android.provider.extra.PICK_CONTACTS_REQUESTED_DATA_FIELDS").equals(List.of(
            Phone.CONTENT_ITEM_TYPE, Email.CONTENT_ITEM_TYPE, StructuredPostal.CONTENT_ITEM_TYPE, Organization.CONTENT_ITEM_TYPE)),
            "requested MIME types changed");
        String id = "opaque/%2B:一";
        Map<String, Object> phone = new HashMap<>(row(id, "", Phone.CONTENT_ITEM_TYPE, "555-0100"));
        phone.put(Data.DATA2, 0);
        phone.put(Data.DATA3, "Synthetic label");
        var provider = provider(GRANTED, List.of(
            phone,
            row("b", "Synthetic B", Email.CONTENT_ITEM_TYPE, "b@example.invalid"),
            row(id, "Synthetic A", Organization.CONTENT_ITEM_TYPE, "Test Company"),
            row(id, "Synthetic A", Organization.CONTENT_ITEM_TYPE, "Later Company"),
            row(id, "Synthetic A", StructuredPostal.CONTENT_ITEM_TYPE, "123 Test Street\n\tExample Town"),
            row(id, "Synthetic A", Phone.CONTENT_ITEM_TYPE, "555-0101"),
            row("not-selected", "Ignore", "unexpected-mime", "unexpected value")));
        selected(GRANTED);
        JSONObject result = expect("completed");
        JSONArray contacts = result.optJSONObject("contacts").optJSONArray("contacts");
        JSONObject a = contacts.object(0), b = contacts.object(1);
        check(contacts.length() == 2 && a.optString("id").equals(id) && a.optString("givenName").equals("Synthetic A"),
            "selected contacts were not grouped by opaque lookup key");
        check(a.optJSONArray("phones").length() == 2
            && a.optJSONArray("phones").object(0).optString("label").equals("Synthetic label")
            && a.optString("organization").equals("Test Company") && a.optJSONArray("postal").length() == 1
            && !a.has("emails") && b.has("emails") && !b.has("phones"), "selected optional values changed");
        check(provider.closed && provider.cursor.closed, "provider and cursor must be closed");
        System.out.println(result);

        start(request(true));
        check(host.intent.extras.get("android.provider.extra.PICK_CONTACTS_REQUESTED_DATA_FIELDS").equals(List.of(
            StructuredName.CONTENT_ITEM_TYPE)), "names-only request asked for optional fields");
        provider = provider(GRANTED, List.of(
            row("b", "Synthetic B", StructuredName.CONTENT_ITEM_TYPE, "Synthetic B"),
            row("b", "Synthetic B", Email.CONTENT_ITEM_TYPE, "b@example.invalid")));
        selected(GRANTED);
        result = expect("completed");
        b = result.optJSONObject("contacts").optJSONArray("contacts").object(0);
        check(!b.has("emails") && !provider.cursor.columns.contains(Data.DATA1), "names-only request read optional values");
        System.out.println(result);
    }
    void failures() {
        JSONObject request = request(false, "phone", "email");
        List<Map<String, Object>> one = List.of(row("a", "Synthetic A", Phone.CONTENT_ITEM_TYPE, "555-0100"));
        var provider = provider(GRANTED, one);
        host.granted = null;
        int acquired = host.resolver.acquired;
        start(request);
        selected(GRANTED);
        expect("denied");
        check(host.resolver.acquired == acquired, "ungranted provider was queried");
        host.granted = GRANTED;
        provider.error = new SecurityException();
        start(request);
        selected(GRANTED);
        expect("denied");
        check(provider.closed, "provider was leaked after denial");

        host.resolver.provider = null;
        start(request);
        selected(GRANTED);
        expect("unsupported");
        provider(GRANTED, one).error = new UnsupportedOperationException();
        start(request);
        selected(GRANTED);
        expect("unsupported");
        provider(GRANTED, one).error = new IllegalStateException();
        start(request);
        selected(GRANTED);
        expect("failed");
        provider(GRANTED, one).nullCursor = true;
        start(request);
        selected(GRANTED);
        expect("failed");
        provider(GRANTED, one).badColumns = true;
        start(request);
        selected(GRANTED);
        check(host.resolver.provider.cursor.index == -1, "read a cursor with unexpected column names");
        expect("failed");
        start(request);
        selected(PHONE_ROW);
        expect("failed");
        start(request);
        selected(null);
        expect("failed");

        start(request);
        picker.dispose();
        check(!picker.activityResult(host.code, Activity.RESULT_OK, new Intent(null, GRANTED))
            && work.isEmpty() && results.isEmpty(), "disposed picker accepted a result");
    }
    void bounds() {
        List<Map<String, Object>> rows = new ArrayList<>();
        for (int i = 0; i < 51; i++) rows.add(row("contact-" + i, "Synthetic", Phone.CONTENT_ITEM_TYPE, "555-0100"));
        rejected(request(true, "phone"), rows);
        rejected(request(false, "phone"), rows.subList(0, 2));
        check(Integer.valueOf(1).equals(host.intent.extras.get("android.provider.extra.PICK_CONTACTS_SELECTION_LIMIT")),
            "single-select picker limit missing");
        rejected(request(false, "phone"), Collections.nCopies(21, rows.get(0)));
        rejected(request(false, "phone"), List.of(row("opaque", "é".repeat(257), Phone.CONTENT_ITEM_TYPE, "555-0100")));
        rejected(request(false, "phone"), List.of(row("opaque\u0085key", "Synthetic", Phone.CONTENT_ITEM_TYPE, "555-0100")));
        rejected(request(false, "postal"), List.of(row("opaque", "Synthetic", StructuredPostal.CONTENT_ITEM_TYPE, "x".repeat(2049))));
        rejected(request(false, "organization"), List.of(row("opaque", "Synthetic", Organization.CONTENT_ITEM_TYPE, "\ud800")));
        rejected(request(true, "organization"), Collections.nCopies(4001, row("opaque", "Synthetic", Organization.CONTENT_ITEM_TYPE, "Synthetic")));
        rejected(request(false, "phone"), List.of());

        rows.clear();
        String value = "\"".repeat(512);
        String address = "\"".repeat(2048);
        for (int i = 0; i < 50; i++) {
            String id = "contact-" + i;
            for (int j = 0; j < 20; j++) {
                Map<String, Object> phone = new HashMap<>(row(id, "", Phone.CONTENT_ITEM_TYPE, value));
                phone.put(Data.DATA3, value);
                rows.add(phone);
                Map<String, Object> email = new HashMap<>(row(id, "", Email.CONTENT_ITEM_TYPE, value));
                email.put(Data.DATA3, value);
                rows.add(email);
                rows.add(row(id, "", StructuredPostal.CONTENT_ITEM_TYPE, address));
            }
        }
        rejected(request(true, "phone", "email", "postal"), rows);
    }
    void rejected(JSONObject request, List<Map<String, Object>> rows) {
        provider(GRANTED, rows);
        start(request);
        selected(GRANTED);
        expect("failed");
    }
    void legacyFailures() {
        host.pm.session = false;
        JSONObject request = request(false, "phone");
        Map<String, Object> phone = row("legacy", "Synthetic Contact", Phone.CONTENT_ITEM_TYPE, "555-0100");

        provider(PHONE_ROW, List.of(phone, phone));
        start(request);
        check(host.intent.data == Phone.CONTENT_URI, "expected the legacy phone picker");
        selected(PHONE_ROW);
        expect("failed");

        Uri file = new Uri("file:///synthetic/42");
        provider(file, List.of(phone));
        int acquired = host.resolver.acquired;
        start(request);
        selected(file);
        expect("failed");
        check(host.resolver.acquired == acquired, "opened a provider for a non-content URI");
    }
    public static void main(String[] args) {
        AndroidContactsPicker fixture = new AndroidContactsPicker();
        fixture.negotiation();
        fixture.sessions();
        fixture.failures();
        fixture.bounds();
        fixture.legacyFailures();
    }
}
