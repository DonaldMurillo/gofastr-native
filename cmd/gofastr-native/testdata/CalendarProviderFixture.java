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
    static JSONObject update(String id, String destination, boolean allDay) {
        JSONObject request = add(destination, allDay);
        request.values.put("operation", "update");
        request.values.put("identifier", id);
        return request;
    }
    static JSONObject delete(String id) {
        return JSON.object("operation", "delete", "identifier", id);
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
        calendar(delete(EVENT_ID + "42"));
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
            && allDay.getBoolean("allDay") && !allDay.getBoolean("canModify"), "all-day result " + allDay);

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

    void mutationPermissions() throws Exception {
        Provider p = host.provider;
        p.event(42, 7, 700);
        JSONObject change = update(EVENT_ID + "42", "", false);
        calendar(change);
        check(host.requested.equals(List.of(READ, WRITE)), "update must request both missing grants");
        host.grants.add(READ);
        calendar.permissionsResult(new int[]{0, -1});
        result("denied");
        JSONObject remove = delete(EVENT_ID + "42");
        calendar(remove);
        check(host.requested.equals(List.of(WRITE)), "delete must request only the missing grant");
        calendar.permissionsResult(new int[0]);
        result("cancelled");
        check(p.queries == 0 && p.batches == 0, "denied or interrupted mutation reached the provider");
        calendar(change);
        host.grants.add(WRITE);
        calendar.permissionsResult(new int[]{0});
        calendar.permissionsResult(new int[]{0});
        check(outcomes.isEmpty() && p.batches == 0, "mutation ran on the UI thread");
        drain();
        check(completed().optString("identifier").equals(EVENT_ID + "42") && p.batches == 1,
            "grant did not lead to a single confirmed update");
        host.grants.remove(READ);
        calendar(remove);
        check(host.requested.equals(List.of(READ)), "write-only grant must not bypass event checks");
        calendar.dispose();
        calendar.permissionsResult(new int[]{0});
        drain();
        check(outcomes.isEmpty() && p.batches == 1, "late permission result reached the provider");
    }

    void mutationEligibility() throws Exception {
        host.grants.addAll(List.of(READ, WRITE));
        Provider p = host.provider;
        p.event(42, 7, 500);
        p.event(43, 8, 200);
        p.event(44, 7, 700).put(Events.IS_ORGANIZER, 0);
        p.event(45, 7, 700).put(Events.RRULE, "FREQ=DAILY");
        p.event(46, 7, 700).put(Events.ORIGINAL_ID, 45);
        p.event(47, 7, 700).put(Events.RDATE, "20260308");
        p.event(48, 7, 700).put(Events.ORIGINAL_SYNC_ID, "remote");
        p.event(49, 7, 700).put(Events.ORIGINAL_INSTANCE_TIME, FROM);
        p.event(50, 7, 700).put(Events.EXDATE, "20260309");
        p.event(51, 7, 700).put(Events.EXRULE, "FREQ=DAILY");
        p.event(52, 7, 700).put(Events.DELETED, 1);
        p.event(53, 7, 700).put(Events.STATUS, Events.STATUS_CANCELED);
        ContentValues guest = p.event(54, 7, 700);
        guest.put(Events.IS_ORGANIZER, 0);
        guest.put(Events.GUESTS_CAN_MODIFY, 1);
        for (long id = 42; id <= 54; id++) p.instances.add(row(id, FROM, TO, 0, "Event " + id, null, null));
        p.instances.add(row(45L, FROM + 1, TO, 0, "Another occurrence", null, null));
        calendar(READ_REQUEST);
        drain();
        JSONArray events = completed().array("events");
        check(events.size() == 14, "read lost occurrences");
        for (JSONObject event : events) {
            String id = event.optString("identifier");
            check(event.getBoolean("canModify") == (id.equals(EVENT_ID + "42") || id.equals(EVENT_ID + "54")),
                "wrong editability for " + event);
        }
        check(events.get(3).optString("identifier").equals(events.get(13).optString("identifier")),
            "recurring occurrences lost their stable shared identifier");
        for (long id = 43; id <= 53; id++) {
            calendar(update(EVENT_ID + id, "", false));
            drain();
            result("failed");
            calendar(delete(EVENT_ID + id));
            drain();
            result("failed");
        }
        calendar(delete(EVENT_ID + "404"));
        drain();
        result("failed");
        calendar(update(EVENT_ID + "42", CALENDAR_ID + "8", false));
        drain();
        result("unsupported");
        check(p.batches == 0, "invalid source or a calendar change triggered a write");
    }

    void confirmedMutations() throws Exception {
        host.grants.addAll(List.of(READ, WRITE));
        Provider p = host.provider;
        ContentValues stored = p.event(42, 7, 700);
        stored.put(Events.EVENT_TIMEZONE, "Asia/Tokyo");
        stored.put("unrelated", "preserve");
        String id = EVENT_ID + "42";
        calendar(update(id, "", false));
        drain();
        check(completed().values.equals(Map.of("identifier", id)), "timed update changed its identifier");
        check(stored.get(Events.DTSTART).equals(FROM + 7 * 3600000) && stored.get(Events.DTEND).equals(FROM + 8 * 3600000)
            && stored.get(Events.EVENT_TIMEZONE).equals("Asia/Tokyo") && stored.get("unrelated").equals("preserve"),
            "timed update changed unrelated data or lost the supplied instants");
        calendar(update(id, CALENDAR_ID + "7", true));
        drain();
        check(completed().optString("identifier").equals(id), "all-day update changed its identifier");
        check(stored.get(Events.CALENDAR_ID).equals(7L) && stored.get(Events.DTSTART).equals(FROM)
            && stored.get(Events.DTEND).equals(TO) && stored.get(Events.ALL_DAY).equals(1)
            && stored.get(Events.EVENT_TIMEZONE).equals("UTC") && stored.get(Events.EVENT_END_TIMEZONE).equals("UTC")
            && stored.get(Events.TITLE).equals("Meeting") && stored.get(Events.EVENT_LOCATION).equals("Office")
            && stored.get(Events.DESCRIPTION).equals("Bring a draft"), "all-day replacement fields were wrong");
        calendar(update(id, "", false));
        drain();
        completed();
        check(stored.get(Events.ALL_DAY).equals(0) && stored.get(Events.EVENT_TIMEZONE).equals(TimeZone.getDefault().getID()),
            "timed conversion kept all-day timezone");
        calendar(delete(id));
        drain();
        check(completed().values.isEmpty() && !p.events.containsKey(42L), "delete did not return an empty calendar result");
        calendar(delete(id));
        drain();
        result("failed");
        check(p.batches == 4 && p.inserts == 0 && p.lastCursor.closed, "mutation retried, inserted a row or leaked a cursor");
    }

    void rejectsInvalidMutations() throws Exception {
        for (String id : List.of("", EVENT_ID + "0", EVENT_ID + "042", EVENT_ID + "9223372036854775808",
                CALENDAR_ID + "42", "content://com.android.calendar/events/42")) {
            rejects(delete(id));
        }
        rejects(update(EVENT_ID + "42", EVENT_ID + "7", false));
        for (String[] invalid : new String[][]{
                {"title", " "}, {"title", "\u00e9".repeat(101)}, {"location", "x".repeat(201)},
                {"notes", "x".repeat(2001)}, {"notes", "one\ntwo"},
                {"start", "2026-03-08T00:01:00Z"}, {"end", "2026-03-09T00:01:00Z"},
                {"end", "2026-03-08T00:00:00-08:00"}, {"end", "10000-03-09T00:00:00Z"}}) {
            JSONObject request = update(EVENT_ID + "42", "", true);
            request.getJSONObject("event").values.put(invalid[0], invalid[1]);
            rejects(request);
        }
        JSONObject reversed = update(EVENT_ID + "42", "", false);
        reversed.getJSONObject("event").values.put("end", "2026-03-08T08:59:59.999999999+02:00");
        rejects(reversed);
        check(host.prompts == 0 && host.provider.queries == 0 && outcomes.isEmpty(), "invalid request accessed the provider");
    }

    void rejects(JSONObject request) throws Exception {
        try { calendar(request); throw new AssertionError("accepted invalid mutation " + request); }
        catch (IllegalArgumentException expected) {}
    }

    void mutationFailures() throws Exception {
        Provider p = host.provider;
        ContentValues stored = p.event(42, 7, 700);
        JSONObject change = update(EVENT_ID + "42", "", false);
        JSONObject remove = delete(EVENT_ID + "42");
        host.providerAvailable = false;
        calendar(change);
        result("unsupported");
        check(host.prompts == 0, "unavailable provider prompted");
        host.providerAvailable = true;
        host.grants.addAll(List.of(READ, WRITE));
        for (String unavailable : List.of("absent", "null cursor")) {
            p.failure = unavailable;
            calendar(remove);
            drain();
            result("unsupported");
        }
        for (String failure : List.of("denied", "remote exception", "zero count", "multiple count",
                "short result", "null result", "wrong guard count", "null count", "expected count")) {
            p.failure = failure;
            int batches = p.batches;
            for (JSONObject request : List.of(change, remove)) {
                calendar(request);
                drain();
                result(failure.equals("denied") ? "denied" : "failed");
            }
            check(p.batches == batches + 2, "unconfirmed operation retried");
        }
        p.failure = "";
        p.beforeBatch = () -> stored.put(Events.RRULE, "FREQ=DAILY");
        calendar(remove);
        drain();
        result("failed");
        check(p.events.get(42L) == stored, "event became recurring before delete");
        stored.remove(Events.RRULE);
        p.beforeBatch = () -> stored.put(Calendars.CALENDAR_ACCESS_LEVEL, 200);
        calendar(change);
        drain();
        result("failed");
        check(!stored.containsKey(Events.TITLE), "event became read-only before update");
        stored.put(Calendars.CALENDAR_ACCESS_LEVEL, 700);
        int batches = p.batches;
        p.afterEventQuery = calendar::dispose;
        calendar(change);
        drain();
        check(p.batches == batches && outcomes.isEmpty() && p.lastCursor.closed, "disposed preflight reached the mutation");
        p.afterEventQuery = () -> {};
        calendar(remove);
        host.workers.remove().run();
        calendar.dispose();
        drain();
        check(p.batches == batches + 1 && outcomes.isEmpty(), "disposed task delivered a late completion");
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
        new CalendarProviderFixture().mutationPermissions();
        new CalendarProviderFixture().mutationEligibility();
        new CalendarProviderFixture().confirmedMutations();
        new CalendarProviderFixture().rejectsInvalidMutations();
        new CalendarProviderFixture().mutationFailures();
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
    static class OperationApplicationException extends Exception {}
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
    static class ContentProviderResult {
        final Integer count;
        ContentProviderResult(Integer count) { this.count = count; }
    }
    static class ContentProviderOperation {
        final String kind;
        final Uri uri;
        final ContentValues values = new ContentValues();
        String where;
        String[] args;
        int expected;
        ContentProviderOperation(String kind, Uri uri) { this.kind = kind; this.uri = uri; }
        static Builder newAssertQuery(Uri uri) { return new Builder("assert", uri); }
        static Builder newUpdate(Uri uri) { return new Builder("update", uri); }
        static Builder newDelete(Uri uri) { return new Builder("delete", uri); }
        static class Builder {
            final ContentProviderOperation operation;
            Builder(String kind, Uri uri) { operation = new ContentProviderOperation(kind, uri); }
            Builder withSelection(String where, String[] args) { operation.where = where; operation.args = args; return this; }
            Builder withExpectedCount(int count) { operation.expected = count; return this; }
            Builder withValue(String key, Object value) { operation.values.put(key, value); return this; }
            Builder withValues(ContentValues values) { operation.values.putAll(values); return this; }
            ContentProviderOperation build() { return operation; }
        }
    }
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
        ContentProviderResult[] applyBatch(ArrayList<ContentProviderOperation> batch)
                throws RemoteException, OperationApplicationException { return provider.applyBatch(batch); }
        public void close() {}
    }
    static class Provider {
        static final List<String> ACCESS_COLUMNS = List.of("calendar_id", "calendar_access_level", "deleted", "eventStatus",
            "isOrganizer", "guestsCanModify", "original_id", "original_sync_id", "originalInstanceTime",
            "rrule", "rdate", "exrule", "exdate");
        static final List<String> TARGET_COLUMNS = List.of("_id", "allDay");
        static final List<String> INSTANCE_COLUMNS = List.of("event_id", "begin", "end", "allDay", "title",
            "eventLocation", "description");
        final List<Object[]> calendars = new ArrayList<>(), instances = new ArrayList<>();
        final Map<Long, ContentValues> events = new HashMap<>();
        int queries, inserts, batches;
        String failure = "", selected;
        List<Long> range;
        Cursor lastCursor;
        ContentValues lastValues;
        Runnable beforeBatch = () -> {}, afterEventQuery = () -> {};

        ContentValues event(long id, long calendar, int access) {
            ContentValues row = new ContentValues();
            row.put(Events._ID, id);
            row.put(Events.CALENDAR_ID, calendar);
            row.put(Events.ALL_DAY, 0);
            row.put(Events.IS_ORGANIZER, 1);
            row.put(Calendars.CALENDAR_ACCESS_LEVEL, access);
            events.put(id, row);
            return row;
        }

        void checkProjection(String[] columns, List<String> prefix) {
            List<String> expected = new ArrayList<>(prefix);
            expected.addAll(ACCESS_COLUMNS);
            check(Arrays.asList(columns).equals(expected), "unexpected calendar projection " + Arrays.toString(columns));
        }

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
                return lastCursor = new Cursor(columns, calendars);
            }
            if (uri.equals(Events.CONTENT_URI)) {
                checkProjection(columns, TARGET_COLUMNS);
                check(where.equals("_id = ?") && args.length == 1 && sort == null, "unscoped event lookup");
                ContentValues event = events.get(Long.parseLong(args[0]));
                List<Object[]> rows = event == null ? List.of()
                    : Collections.singletonList(Arrays.stream(columns).map(event::get).toArray());
                lastCursor = new Cursor(columns, rows);
                afterEventQuery.run();
                return lastCursor;
            }
            String[] path = uri.value.split("/");
            check(uri.value.startsWith(Instances.CONTENT_URI.value + "/") && path.length == 7, "unbounded query: " + uri.value);
            range = List.of(Long.parseLong(path[5]), Long.parseLong(path[6]));
            checkProjection(columns, INSTANCE_COLUMNS);
            check(where.contains("visible = 1") && where.contains("calendar_access_level >= ?")
                && where.contains("eventStatus != ?") && Arrays.equals(args, new String[]{"200", "2"})
                && sort.equals("begin ASC, event_id ASC"), "missing instance filter or ordering");
            List<Object[]> projected = new ArrayList<>();
            for (Object[] instance : instances) {
                ContentValues event = events.get((Long) instance[0]);
                Object[] row = Arrays.copyOf(instance, columns.length);
                if (event != null) {
                    for (int i = instance.length; i < columns.length; i++) row[i] = event.get(columns[i]);
                }
                projected.add(row);
            }
            return lastCursor = new Cursor(columns, projected);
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

        ContentProviderResult[] applyBatch(ArrayList<ContentProviderOperation> batch)
                throws RemoteException, OperationApplicationException {
            batches++;
            check(batch.size() == 2, "expected a guard and one mutation");
            ContentProviderOperation guard = batch.get(0), write = batch.get(1);
            check(guard.kind.equals("assert") && guard.uri.equals(Events.CONTENT_URI)
                && guard.where.equals("_id = ?") && guard.args.length == 1 && guard.expected == 1, "unscoped guard");
            long id = Long.parseLong(guard.args[0]);
            check(write.uri.equals(ContentUris.withAppendedId(Events.CONTENT_URI, id)) && write.expected == 1
                && (write.kind.equals("update") || write.kind.equals("delete")), "unscoped event mutation");
            Set<String> checked = new HashSet<>(TARGET_COLUMNS);
            checked.addAll(ACCESS_COLUMNS);
            check(guard.values.keySet().equals(checked), "guard missed event eligibility columns");
            check(!write.values.containsKey(Events.CALENDAR_ID), "mutation tried to move the event");
            beforeBatch.run();
            beforeBatch = () -> {};
            ContentValues stored = events.get(id);
            if (stored == null || !guard.values.entrySet().stream()
                    .allMatch(e -> Objects.equals(e.getValue(), Objects.toString(stored.get(e.getKey()), null)))) {
                throw new OperationApplicationException();
            }
            ContentProviderResult one = new ContentProviderResult(1);
            switch (failure) {
                case "denied": throw new SecurityException();
                case "remote exception": throw new RemoteException();
                case "expected count": throw new OperationApplicationException();
                case "zero count": return new ContentProviderResult[]{one, new ContentProviderResult(0)};
                case "multiple count": return new ContentProviderResult[]{one, new ContentProviderResult(2)};
                case "wrong guard count": return new ContentProviderResult[]{new ContentProviderResult(0), one};
                case "short result": return new ContentProviderResult[]{one};
                case "null result": return null;
                case "null count": return new ContentProviderResult[]{one, new ContentProviderResult(null)};
                default:
                    if (write.kind.equals("delete")) events.remove(id);
                    else stored.putAll(write.values);
                    return new ContentProviderResult[]{one, one};
            }
        }
    }
    static class Cursor implements AutoCloseable {
        final List<String> columns;
        final List<Object[]> rows;
        int visited;
        boolean closed;
        Cursor(String[] columns, List<Object[]> rows) { this.columns = Arrays.asList(columns); this.rows = rows; }
        boolean moveToNext() { if (visited == rows.size()) return false; visited++; return true; }
        int getColumnIndexOrThrow(String column) {
            int index = columns.indexOf(column);
            check(index >= 0, "missing cursor column " + column);
            return index;
        }
        Object value(int column) { return rows.get(visited - 1)[column]; }
        boolean isNull(int column) { return value(column) == null; }
        long getLong(int column) { return isNull(column) ? 0 : ((Number) value(column)).longValue(); }
        int getInt(int column) { return isNull(column) ? 0 : ((Number) value(column)).intValue(); }
        String getString(int column) { return Objects.toString(value(column), null); }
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
        static final String _ID = "_id", TITLE = "title", EVENT_LOCATION = "eventLocation", DESCRIPTION = "description",
            DTSTART = "dtstart", DTEND = "dtend", ALL_DAY = "allDay", EVENT_TIMEZONE = "eventTimezone",
            EVENT_END_TIMEZONE = "eventEndTimezone", CALENDAR_ID = "calendar_id", STATUS = "eventStatus",
            DELETED = "deleted", IS_ORGANIZER = "isOrganizer", GUESTS_CAN_MODIFY = "guestsCanModify",
            RRULE = "rrule", RDATE = "rdate", EXRULE = "exrule", EXDATE = "exdate", ORIGINAL_ID = "original_id",
            ORIGINAL_SYNC_ID = "original_sync_id", ORIGINAL_INSTANCE_TIME = "originalInstanceTime";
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
