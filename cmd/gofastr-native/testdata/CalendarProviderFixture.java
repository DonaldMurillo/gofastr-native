import java.util.*;

// Run the real calendar adapter against a controlled provider and activity.
class CalendarProviderFixture {
    private static final int CALENDAR = 407;
    private static final String READ = Manifest.permission.READ_CALENDAR;
    private static final String WRITE = Manifest.permission.WRITE_CALENDAR;
    private static final String CALENDAR_ID = "android-calendar:";
    private static final String EVENT_ID = "android-event:";

    final GofastrActivity host = new GofastrActivity();
    final CalendarEvents calendar = new CalendarEvents(host);
    final List<JSONObject> outcomes = new ArrayList<>();
    int activityCode;

    // Production source

    void finish(JSONObject result) { outcomes.add(result); }
    static JSONObject outcome(String status, String message) { return Services.outcome(status, message); }

    static void check(boolean ok, String context) {
        if (!ok) throw new AssertionError(context);
    }

    JSONObject result(String expected) {
        check(outcomes.size() == 1, "expected one outcome, got " + outcomes);
        JSONObject value = outcomes.remove(0);
        check(expected.equals(value.optString("status")), "expected " + expected + ", got " + value);
        check(expected.equals("completed") || !value.values.containsKey("calendar"), "failure carried a calendar payload");
        return value;
    }

    JSONObject completed() { return result("completed").getJSONObject("calendar"); }
    void status(String expected) throws Exception {
        int prompts = host.prompts;
        int queries = host.provider.queries;
        calendar(JSON.object("operation", "status"));
        check(expected.equals(completed().optString("authorization")), "expected authorization " + expected);
        check(host.prompts == prompts && host.provider.queries == queries, "status accessed permission UI or provider");
    }

    void drain() {
        while (!host.workers.isEmpty()) host.workers.remove().run();
        while (!host.main.isEmpty()) host.main.remove().run();
    }

    static JSONObject read(String from, String to, int limit) {
        return JSON.object("operation", "read", "from", from, "to", to, "limit", limit);
    }
    static JSONObject add(String destination, boolean allDay) {
        String start = allDay ? "2026-03-08T00:00:00-08:00" : "2026-03-08T09:00:00+02:00";
        String end = allDay ? "2026-03-09T00:00:00-07:00" : "2026-03-08T10:00:00+02:00";
        return add(destination, allDay, start, end);
    }

    static JSONObject add(String destination, boolean allDay, String start, String end) {
        return JSON.object("operation", "add", "calendarIdentifier", destination,
            "event", JSON.object("title", "Meeting", "start", start, "end", end,
                "allDay", allDay, "location", "Office", "notes", "Bring a draft"));
    }
    static final JSONObject CALENDARS_REQUEST = JSON.object("operation", "calendars");
    static final JSONObject READ_REQUEST = read("2026-03-08T00:00:00Z", "2026-03-09T00:00:00Z", 0);
    static final long FROM = 1772928000000L, DAY = 86400000L, TO = FROM + DAY;

    void permissions() throws Exception {
        status("notDetermined");
        host.restricted.add(WRITE);
        status("restricted");
        calendar(add("", false));
        result("denied");
        check(host.prompts == 0, "policy denial must precede the permission prompt");
        calendar(READ_REQUEST);
        check(host.requested.equals(List.of(READ)) && host.provider.queries == 0, "read prompt scope");
        calendar.permissionsResult(new int[0]);
        result("cancelled");
        host.restricted.clear();
        status("notDetermined");

        calendar(CALENDARS_REQUEST);
        check(host.requested.equals(List.of(READ)), "calendar discovery prompt scope");
        calendar.permissionsResult(new int[]{-1});
        result("denied");
        status("denied");
        check(host.provider.queries == 0 && host.provider.inserts == 0, "queried without permission");

        calendar(READ_REQUEST);
        host.grants.add(READ);
        calendar.permissionsResult(new int[]{0});
        check(host.provider.queries == 0 && outcomes.isEmpty(), "queried on the UI thread");
        drain();
        completed();
        status("notDetermined");

        calendar(add("", false));
        check(host.requested.equals(List.of(WRITE)), "add must request only missing permission");
        calendar.permissionsResult(new int[]{-1});
        result("denied");
        status("denied");
        check(host.provider.inserts == 0, "wrote after denied add");
        host.grants.add(WRITE);
        status("full");
        host.grants.remove(READ);
        status("writeOnly");
        calendar(add("", false));
        check(host.requested.equals(List.of(READ)), "write-only access cannot resolve a destination");
        calendar.permissionsResult(new int[]{-1});
        result("denied");
        host.grants.clear();
        calendar(add("", false));
        check(host.requested.equals(List.of(READ, WRITE)), "add needs both permissions on first use");
        host.grants.add(READ);
        calendar.permissionsResult(new int[]{0, -1});
        result("denied");
        check(host.provider.inserts == 0, "wrote on a partial permission grant");

        host.provider.calendars.add(row(6L, "Personal", 700, 0));
        calendar(add("", false));
        host.grants.add(WRITE);
        calendar.permissionsResult(new int[]{0});
        calendar.permissionsResult(new int[]{0});
        drain();
        check(completed().optString("identifier").equals(EVENT_ID + "42") && host.provider.inserts == 1,
            "grant did not lead to exactly one confirmed insert");
    }

    void editor() throws Exception {
        host.enabled = false;
        JSONObject request = add(CALENDAR_ID + "7", true);
        request.values.put("operation", "edit");
        calendar(request);
        result("unsupported");
        check(host.launches == 0, "editor accepted a programmatic destination");
        request.values.remove("calendarIdentifier");
        calendar(request);
        check(host.launches == 1 && host.prompts == 0 && host.provider.queries == 0, "editor requested provider access");
        check(host.editor.action.equals(Intent.ACTION_INSERT)
            && host.editor.data.equals(Events.CONTENT_URI)
            && host.editor.extras.get("begin").equals(FROM)
            && host.editor.extras.get("end").equals(TO), "editor all-day dates or intent wrong");
        check(CalendarEvents.editorClosed().getJSONObject("calendar").values.equals(Map.of("editorOutcome", "closed")),
            "editor closure must not carry a saved identifier");
        host.editorAvailable = false;
        calendar(request);
        result("unsupported");
        calendar(READ_REQUEST);
        result("unsupported");
        check(host.prompts == 0, "disabled provider request prompted");
    }

    void boundedReads() throws Exception {
        host.grants.add(READ);
        Provider p = host.provider;
        p.instances.add(row(1L, FROM - DAY, FROM, 0, "touches lower bound", null, null));
        p.instances.add(row(2L, FROM - 10, FROM + 10, 0, "overlaps", null, null));
        p.instances.add(row(3L, FROM, FROM, 0, "instant", null, null));
        p.instances.add(row(4L, FROM, TO, 1, "all day", "Office", "Draft"));
        p.instances.add(row(5L, FROM + 1, TO, 1, "bad all-day date", null, null));
        p.instances.add(row(6L, FROM + 1, FROM + 2, 0, "overlong", null, "é".repeat(1001)));
        p.instances.add(row(7L, FROM + 1, FROM + 2, 0, "bad note", null, "one\ntwo"));
        p.instances.add(row(8L, TO, TO + 1, 0, "exclusive upper bound", null, null));
        calendar(READ_REQUEST);
        drain();
        JSONArray events = completed().array("events");
        check(p.range.equals(List.of(FROM, TO)), "wrong Instances query range");
        check(events.length() == 3 && events.get(0).optString("identifier").equals(EVENT_ID + "2")
            && events.get(1).optString("identifier").equals(EVENT_ID + "3"), "unexpected overlap results " + events);
        JSONObject allDay = events.get(2);
        check(allDay.optString("start").equals("2026-03-08T00:00:00.000Z")
            && allDay.optString("end").equals("2026-03-09T00:00:00.000Z")
            && allDay.getBoolean("allDay") && !allDay.values.containsKey("canModify"), "all-day result " + allDay);

        calendar(read("2026-03-08T00:00:00.000000001Z", "2026-03-08T00:00:00.000000002Z", 1));
        drain();
        check(completed().array("events").length() == 1 && p.range.equals(List.of(FROM, FROM + 1)),
            "sub-millisecond range rounded out valid events");
        p.instances.clear();
        for (long i = 1; i <= 120; i++) p.instances.add(row(i, FROM, TO, 0, "Event " + i, null, null));
        for (int limit : new int[]{0, 1, 100}) {
            calendar(read("2026-03-08T00:00:00Z", "2026-03-09T00:00:00Z", limit));
            drain();
            int count = limit == 0 ? 20 : limit;
            check(completed().array("events").length() == count && p.lastCursor.visited == count, "read result limit");
            check(p.lastCursor.closed, "read cursor leaked");
        }
        p.instances.clear();
        for (long i = 1; i <= 1100; i++) p.instances.add(row(i, FROM, TO, 0, "", null, null));
        calendar(READ_REQUEST);
        drain();
        check(completed().array("events").length() == 0 && p.lastCursor.visited == 1000, "row scan limit");
        int queries = p.queries;
        for (JSONObject bad : List.of(
                read("2026-03-08T00:00:00Z", "2027-03-09T00:00:00.000000001Z", 1),
                read("2026-03-08T00:00:00Z", "2026-03-09T00:00:00Z", 101))) {
            try { calendar(bad); throw new AssertionError("accepted invalid range " + bad); }
            catch (IllegalArgumentException expected) {}
        }
        check(p.queries == queries && host.prompts == 0, "invalid read accessed the provider");
    }

    void destinationsAndInsert() throws Exception {
        host.grants.addAll(List.of(READ, WRITE));
        Provider p = host.provider;
        p.calendars.add(row(5L, "Read only", 200, 1));
        p.calendars.add(row(6L, "Primary", 700, 1));
        p.calendars.add(row(7L, "Work", 500, 0));
        p.calendars.add(row(7L, "Duplicate", 500, 0));
        p.calendars.add(row(8L, " ", 500, 0));
        calendar(CALENDARS_REQUEST);
        drain();
        JSONArray choices = completed().array("calendars");
        check(choices.length() == 2 && choices.get(0).optString("identifier").equals(CALENDAR_ID + "6"),
            "incorrect writable calendars " + choices);

        String selected = choices.get(1).optString("identifier");
        calendar(add(selected, true));
        check(outcomes.isEmpty() && p.inserts == 0, "add settled before the provider insert");
        drain();
        check(completed().optString("identifier").equals(EVENT_ID + "42"), "insert did not return event id");
        check(p.inserts == 1 && p.selected.equals("7") && p.lastValues.get("calendar_id").equals(7L)
            && p.lastValues.get("dtstart").equals(FROM) && p.lastValues.get("dtend").equals(TO)
            && p.lastValues.get("allDay").equals(1) && p.lastValues.get("eventTimezone").equals("UTC")
            && p.lastValues.get("title").equals("Meeting") && p.lastValues.get("description").equals("Bring a draft"),
            "wrong provider insert " + p.lastValues);
        calendar(add("", false));
        drain();
        completed();
        check(p.lastValues.get("calendar_id").equals(6L) && p.lastValues.get("dtstart").equals(FROM + 7 * 3600000),
            "default did not use primary calendar or timed instant");
        p.calendars.removeIf(row -> ((Long) row[0]) == 7L);
        calendar(add(selected, false));
        drain();
        result("failed");
        check(p.inserts == 2, "stale destination triggered a write");
        p.calendars.add(row(7L, "Work", 200, 0));
        calendar(add(selected, false));
        drain();
        result("failed");
        check(p.inserts == 2, "lost calendar access triggered a write");
        p.calendars.clear();
        calendar(CALENDARS_REQUEST);
        drain();
        check(completed().array("calendars").length() == 0, "empty calendar list was an error");
        p.calendars.add(row(6L, "Primary", 700, 1));
        p.calendars.add(row(9L, "Another primary", 700, 1));
        calendar(add("", false));
        drain();
        result("failed");
        check(p.inserts == 2, "ambiguous default triggered a write");
        p.calendars.clear();
        p.calendars.add(row(7L, "Work", 500, 0));
        p.calendars.add(row(9L, "Personal", 500, 0));
        calendar(add("", false));
        drain();
        result("failed");
        check(p.inserts == 2, "multiple writable calendars without a primary triggered a write");
        try { calendar(add("content://com.android.calendar/calendars/6", false)); throw new AssertionError("accepted a raw URI"); }
        catch (IllegalArgumentException expected) {}
        for (long i = 10; i < 130; i++) p.calendars.add(row(i, "Calendar " + i, 700, 0));
        calendar(CALENDARS_REQUEST);
        drain();
        check(completed().array("calendars").length() == 100, "calendar list limit");
    }

    void rejectsInvalidAllDayEvents() throws Exception {
        host.grants.addAll(List.of(READ, WRITE));
        host.provider.calendars.add(row(7L, "Work", 500, 0));
        for (String[] bounds : new String[][]{
                {"2026-03-08T00:01:00Z", "2026-03-09T00:00:00Z"},
                {"2026-03-08T00:00:00Z", "2026-03-09T00:01:00Z"},
                {"2026-03-08T00:00:00Z", "2026-03-08T00:00:00Z"}}) {
            try {
                calendar(add(CALENDAR_ID + "7", true, bounds[0], bounds[1]));
                throw new AssertionError("accepted invalid all-day bounds " + Arrays.toString(bounds));
            } catch (IllegalArgumentException expected) {}
            drain();
            check(host.provider.inserts == 0 && outcomes.isEmpty(), "invalid all-day event reached the provider");
        }
    }

    void providerFailures() throws Exception {
        host.providerAvailable = false;
        status("notDetermined");
        calendar(READ_REQUEST);
        result("unsupported");
        check(host.prompts == 0, "missing provider triggered a prompt");
        host.providerAvailable = true;
        host.grants.addAll(List.of(READ, WRITE));
        Provider p = host.provider;
        p.calendars.add(row(6L, "Personal", 700, 0));
        for (String unavailable : List.of("absent", "null cursor")) {
            p.failure = unavailable;
            calendar(READ_REQUEST);
            drain();
            result("unsupported");
        }
        for (String failure : List.of("denied", "remote exception", "null insert", "foreign insert")) {
            p.failure = failure;
            calendar(add("", false));
            drain();
            result(failure.equals("denied") ? "denied" : "failed");
        }
        check(p.inserts == 4, "failed inserts were retried");
        p.failure = "";
        calendar(add("", false));
        calendar.dispose();
        drain();
        check(outcomes.isEmpty() && p.inserts == 4, "disposed task still wrote or settled");
    }

    public static void main(String[] args) throws Exception {
        new CalendarProviderFixture().permissions();
        new CalendarProviderFixture().editor();
        new CalendarProviderFixture().boundedReads();
        new CalendarProviderFixture().destinationsAndInsert();
        new CalendarProviderFixture().rejectsInvalidAllDayEvents();
        new CalendarProviderFixture().providerFailures();
    }

    static Object[] row(Object... values) { return values; }
    static class Services {
        static JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); }
    }
    Consumer<JSONObject> taskCallback(Consumer<JSONObject> callback) { return callback; }

    static class Manifest {
        static class permission { static final String READ_CALENDAR = "read", WRITE_CALENDAR = "write"; }
    }
    static class Context { static final int MODE_PRIVATE = 0; }
    static class ActivityNotFoundException extends RuntimeException {}
    static class PackageManager {
        static final int PERMISSION_GRANTED = 0;
        final GofastrActivity host;
        PackageManager(GofastrActivity host) { this.host = host; }
        Object resolveContentProvider(String authority, int flags) {
            check(authority.equals(CalendarContract.AUTHORITY), "queried unexpected authority");
            return host.providerAvailable ? this : null;
        }
        boolean isPermissionRevokedByPolicy(String permission, String app) { return host.restricted.contains(permission); }
    }
    static class SharedPreferences {
        final Set<String> decisions = new HashSet<>();
        boolean getBoolean(String key, boolean fallback) { return decisions.contains(key) || fallback; }
        Editor edit() { return new Editor(); }
        class Editor {
            void putBoolean(String key, boolean value) { if (value) decisions.add(key); }
            void apply() {}
        }
    }
    static class CancellationSignal {
        boolean cancelled;
        void cancel() { cancelled = true; }
        void throwIfCanceled() { if (cancelled) throw new OperationCanceledException(); }
    }
    static class OperationCanceledException extends RuntimeException {}
    static class RemoteException extends Exception {}
    static class Tasks extends ArrayDeque<Runnable> {
        void execute(Runnable task) { add(task); }
        void post(Runnable task) { add(task); }
    }
    static class GofastrActivity {
        final Set<String> grants = new HashSet<>(), restricted = new HashSet<>();
        List<String> requested;
        final SharedPreferences preferences = new SharedPreferences();
        final Provider provider = new Provider();
        final ContentResolver resolver = new ContentResolver(provider);
        final PackageManager manager = new PackageManager(this);
        final Tasks workers = new Tasks(), main = new Tasks();
        boolean enabled = true, providerAvailable = true, editorAvailable = true;
        int prompts, launches;
        Intent editor;
        boolean calendarProviderEnabled() { return enabled; }
        String getPackageName() { return "fixture"; }
        int checkSelfPermission(String permission) { return grants.contains(permission) ? 0 : -1; }
        boolean shouldShowRequestPermissionRationale(String permission) { return false; }
        SharedPreferences getSharedPreferences(String name, int mode) { return preferences; }
        PackageManager getPackageManager() { return manager; }
        ContentResolver getContentResolver() { return resolver; }
        void requestPermissions(String[] permissions, int code) {
            check(code == CalendarEvents.PERMISSION_REQUEST, "wrong permission request code");
            prompts++;
            requested = Arrays.asList(permissions);
        }
        void startActivityForResult(Intent intent, int code) {
            check(code == CALENDAR, "wrong editor code");
            if (!editorAvailable) throw new ActivityNotFoundException();
            launches++;
            editor = intent;
        }
    }
    static class Intent {
        static final String ACTION_INSERT = "insert";
        final String action;
        final Uri data;
        final Map<String, Object> extras = new HashMap<>();
        Intent(String action, Uri data) { this.action = action; this.data = data; }
        Intent putExtra(String key, Object value) { extras.put(key, value); return this; }
    }
    static class ContentValues extends HashMap<String, Object> {}
    static class ContentResolver {
        final Provider provider;
        ContentResolver(Provider provider) { this.provider = provider; }
        ContentProviderClient acquireUnstableContentProviderClient(String authority) {
            return provider.failure.equals("absent") ? null : new ContentProviderClient(provider);
        }
    }
    static class ContentProviderClient implements AutoCloseable {
        final Provider provider;
        ContentProviderClient(Provider provider) { this.provider = provider; }
        Cursor query(Uri uri, String[] projection, String where, String[] args, String sort, CancellationSignal signal) {
            signal.throwIfCanceled();
            return provider.query(uri, projection, where, args, sort);
        }
        Uri insert(Uri uri, ContentValues values) throws RemoteException { return provider.insert(uri, values); }
        public void close() {}
    }
    static class Provider {
        final List<Object[]> calendars = new ArrayList<>(), instances = new ArrayList<>();
        int queries, inserts;
        String failure = "", selected;
        List<Long> range;
        Cursor lastCursor;
        ContentValues lastValues;
        Cursor query(Uri uri, String[] columns, String where, String[] args, String sort) {
            queries++;
            if (failure.equals("null cursor")) return null;
            if (uri.equals(Calendars.CONTENT_URI)) {
                check(Arrays.equals(columns, new String[]{"_id", "calendar_displayName", "calendar_access_level", "isPrimary"}),
                    "queried extra calendar data");
                check(sort.equals("_id ASC") && args[0].equals("500") && where.startsWith("calendar_access_level >= ?"),
                    "missing calendar ACL filter");
                selected = args.length == 2 ? args[1] : "";
                check(selected.isEmpty() == !where.contains("_id = ?"), "destination must be a bound parameter");
                // Return all rows so tests also exercise the adapter's ACL and ID checks.
                return lastCursor = new Cursor(calendars);
            }
            String[] path = uri.value.split("/");
            check(uri.value.startsWith(Instances.CONTENT_URI.value + "/") && path.length == 7, "unbounded query: " + uri.value);
            range = List.of(Long.parseLong(path[5]), Long.parseLong(path[6]));
            check(Arrays.equals(columns, new String[]{"event_id", "begin", "end", "allDay", "title", "eventLocation", "description"}),
                "queried extra event data");
            check(where.contains("visible = 1") && where.contains("calendar_access_level >= ?")
                && where.contains("eventStatus != ?") && Arrays.equals(args, new String[]{"200", "2"})
                && sort.equals("begin ASC, event_id ASC"), "missing instance filter or ordering");
            return lastCursor = new Cursor(instances);
        }
        Uri insert(Uri uri, ContentValues values) throws RemoteException {
            check(uri.equals(Events.CONTENT_URI), "insert outside the events collection");
            inserts++;
            lastValues = values;
            switch (failure) {
                case "denied": throw new SecurityException();
                case "remote exception": throw new RemoteException();
                case "null insert": return null;
                case "foreign insert": return new Uri("content://other/events/42");
                default: return ContentUris.withAppendedId(uri, 42);
            }
        }
    }
    static class Cursor implements AutoCloseable {
        final List<Object[]> rows;
        int visited;
        boolean closed;
        Cursor(List<Object[]> rows) { this.rows = rows; }
        boolean moveToNext() { if (visited == rows.size()) return false; visited++; return true; }
        Object value(int column) { return rows.get(visited - 1)[column]; }
        boolean isNull(int column) { return value(column) == null; }
        long getLong(int column) { return ((Number) value(column)).longValue(); }
        int getInt(int column) { return ((Number) value(column)).intValue(); }
        String getString(int column) { return (String) value(column); }
        public void close() { closed = true; }
    }
    static class Uri {
        final String value;
        Uri(String value) { this.value = value; }
        Builder buildUpon() { return new Builder(value); }
        public boolean equals(Object other) { return other instanceof Uri && value.equals(((Uri) other).value); }
        public int hashCode() { return value.hashCode(); }
        static class Builder {
            String value;
            Builder(String value) { this.value = value; }
            Uri build() { return new Uri(value); }
        }
    }
    static class ContentUris {
        static void appendId(Uri.Builder builder, long id) { builder.value += "/" + id; }
        static Uri withAppendedId(Uri uri, long id) { return new Uri(uri.value + "/" + id); }
        static long parseId(Uri uri) { return Long.parseLong(uri.value.substring(uri.value.lastIndexOf('/') + 1)); }
    }
    static class CalendarContract {
        static final String AUTHORITY = "com.android.calendar", EXTRA_EVENT_BEGIN_TIME = "begin",
            EXTRA_EVENT_END_TIME = "end", EXTRA_EVENT_ALL_DAY = "allDay";
    }
    static class Events {
        static final Uri CONTENT_URI = new Uri("content://com.android.calendar/events");
        static final String TITLE = "title", EVENT_LOCATION = "eventLocation", DESCRIPTION = "description",
            DTSTART = "dtstart", DTEND = "dtend", ALL_DAY = "allDay", EVENT_TIMEZONE = "eventTimezone",
            CALENDAR_ID = "calendar_id", STATUS = "eventStatus";
        static final int STATUS_CANCELED = 2;
    }
    static class Instances extends Events {
        static final Uri CONTENT_URI = new Uri("content://com.android.calendar/instances/when");
        static final String BEGIN = "begin", END = "end", EVENT_ID = "event_id", VISIBLE = "visible";
        static final String CALENDAR_ACCESS_LEVEL = Calendars.CALENDAR_ACCESS_LEVEL;
    }
    static class Calendars {
        static final Uri CONTENT_URI = new Uri("content://com.android.calendar/calendars");
        static final String _ID = "_id", CALENDAR_DISPLAY_NAME = "calendar_displayName",
            CALENDAR_ACCESS_LEVEL = "calendar_access_level", IS_PRIMARY = "isPrimary";
        static final int CAL_ACCESS_READ = 200, CAL_ACCESS_CONTRIBUTOR = 500;
    }
    static class JSON {
        static JSONObject object(Object... pairs) {
            JSONObject value = new JSONObject();
            for (int i = 0; i < pairs.length; i += 2) value.values.put((String) pairs[i], pairs[i + 1]);
            return value;
        }
    }
    static class JSONObject {
        final Map<String, Object> values = new LinkedHashMap<>();
        String optString(String key) { return (String) values.getOrDefault(key, ""); }
        String getString(String key) { return (String) Objects.requireNonNull(values.get(key)); }
        boolean getBoolean(String key) { return (boolean) values.get(key); }
        int optInt(String key) { return (int) values.getOrDefault(key, 0); }
        JSONObject getJSONObject(String key) { return (JSONObject) values.get(key); }
        JSONArray array(String key) { return (JSONArray) values.get(key); }
        public String toString() { return values.toString(); }
    }
    static class JSONArray extends ArrayList<JSONObject> {
        int length() { return size(); }
        void put(JSONObject value) { add(value); }
    }
}
