package dev.gofastr.nativeui;

import android.Manifest;
import android.content.ContentProviderClient;
import android.content.ContentProviderOperation;
import android.content.ContentProviderResult;
import android.content.ContentUris;
import android.content.ContentValues;
import android.content.Context;
import android.content.Intent;
import android.content.OperationApplicationException;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.net.Uri;
import android.os.CancellationSignal;
import android.os.OperationCanceledException;
import android.os.RemoteException;
import android.provider.CalendarContract;
import android.provider.CalendarContract.Calendars;
import android.provider.CalendarContract.Events;
import android.provider.CalendarContract.Instances;
import org.json.JSONArray;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Date;
import java.util.GregorianCalendar;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.TimeZone;
import java.util.function.Consumer;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** The permission-free editor and opt-in calendar/v1 provider operations. */
final class CalendarEvents {
    static final int PERMISSION_REQUEST = 409;
    private static final String READ = Manifest.permission.READ_CALENDAR;
    private static final String WRITE = Manifest.permission.WRITE_CALENDAR;
    private static final String CALENDAR_ID = "android-calendar:";
    private static final String EVENT_ID = "android-event:";
    private static final int MAX_RESULTS = 100, MAX_SCANNED_ROWS = 1000;
    private static final long DAY = 86_400_000L;
    private static final long GO_ZERO = calendarDay(1, 1, 1) * DAY;
    private static final long YEAR_10000 = calendarDay(10000, 1, 1) * DAY;
    private static final String WRITABLE = Calendars.CALENDAR_ACCESS_LEVEL + " >= ?";
    private static final String CONTRIBUTOR = Integer.toString(Calendars.CAL_ACCESS_CONTRIBUTOR);
    private static final String[] RECURRENCE_RULES = {Events.RRULE, Events.RDATE, Events.EXRULE, Events.EXDATE};
    private static final String[] DESTINATIONS = {
        Calendars._ID, Calendars.CALENDAR_DISPLAY_NAME, Calendars.CALENDAR_ACCESS_LEVEL, Calendars.IS_PRIMARY
    };
    private static final String[] EVENT_ACCESS = {
        Events.CALENDAR_ID, Calendars.CALENDAR_ACCESS_LEVEL, Events.DELETED, Events.STATUS, Events.IS_ORGANIZER,
        Events.GUESTS_CAN_MODIFY, Events.ORIGINAL_ID, Events.ORIGINAL_SYNC_ID, Events.ORIGINAL_INSTANCE_TIME
    };
    private static final String[] OCCURRENCES = withEventAccess(
        Instances.EVENT_ID, Instances.BEGIN, Instances.END, Instances.ALL_DAY,
        Instances.TITLE, Instances.EVENT_LOCATION, Instances.DESCRIPTION
    );
    private static final String[] MUTATION_TARGET = withEventAccess(Events._ID, Events.ALL_DAY);
    private static final String BY_EVENT_ID = Events._ID + " = ?";

    private final GofastrActivity host;
    private Runnable afterPermission;
    private Consumer<JSONObject> permissionCompletion;
    private List<String> requestedPermissions;
    private CancellationSignal inFlight;

    CalendarEvents(GofastrActivity host) { this.host = host; }

    static Intent editor(JSONObject request) throws Exception {
        Event event = new Event(request);
        return new Intent(Intent.ACTION_INSERT, Events.CONTENT_URI)
            .putExtra(CalendarContract.EXTRA_EVENT_BEGIN_TIME, event.begin)
            .putExtra(CalendarContract.EXTRA_EVENT_END_TIME, event.end)
            .putExtra(CalendarContract.EXTRA_EVENT_ALL_DAY, event.allDay)
            .putExtra(Events.TITLE, event.title)
            .putExtra(Events.EVENT_LOCATION, event.location)
            .putExtra(Events.DESCRIPTION, event.notes);
    }

    static JSONObject editorClosed() {
        return JSON.object("status", "completed", "message", "Calendar editor closed. The save outcome is unknown.",
            "calendar", JSON.object("editorOutcome", "closed"));
    }

    void perform(JSONObject request, Consumer<JSONObject> complete) throws Exception {
        String op = request.optString("operation");
        ProviderOperation operation;
        boolean writes = false;
        switch (op) {
            case "status":
                complete.accept(completed("authorization", authorization()));
                return;
            case "read":
                ReadRange range = new ReadRange(request);
                operation = (provider, cancel) -> read(provider, cancel, range);
                break;
            case "calendars":
                operation = CalendarEvents::calendars;
                break;
            case "add": {
                long calendarId = selectedCalendar(request);
                Event event = new Event(request);
                operation = (provider, cancel) -> add(provider, cancel, calendarId, event);
                writes = true;
                break;
            }
            case "update":
            case "delete": {
                long id = providerId(request.optString("identifier"), EVENT_ID);
                boolean updating = "update".equals(op);
                long selected = updating ? selectedCalendar(request) : 0;
                Event event = updating ? new Event(request) : null;
                operation = (provider, cancel) -> change(provider, cancel, id, selected, event);
                writes = true;
                break;
            }
            default:
                complete.accept(Services.outcome("unsupported", "This calendar operation is unavailable on Android."));
                return;
        }
        if (host.getPackageManager().resolveContentProvider(CalendarContract.AUTHORITY, 0) == null) {
            complete.accept(unavailable());
            return;
        }
        List<String> missing = new ArrayList<>(2);
        if (!granted(READ)) missing.add(READ);
        if (writes && !granted(WRITE)) missing.add(WRITE);
        for (String permission : missing) {
            if (restricted(permission)) {
                complete.accept(Services.outcome("denied", "Device policy blocks calendar access."));
                return;
            }
        }
        if (missing.isEmpty()) {
            run(operation, complete);
        } else {
            requestedPermissions = missing;
            permissionCompletion = complete;
            afterPermission = () -> run(operation, complete);
            try {
                host.requestPermissions(missing.toArray(new String[0]), PERMISSION_REQUEST);
            } catch (RuntimeException e) {
                clearPermissionRequest();
                throw e;
            }
        }
    }

    private boolean granted(String permission) {
        return host.checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED;
    }

    private SharedPreferences preferences() {
        return host.getSharedPreferences("gofastr.calendar", Context.MODE_PRIVATE);
    }

    private String authorization() {
        boolean read = granted(READ), write = granted(WRITE);
        if (read && write) return "full";
        if ((!read && restricted(READ)) || (!write && restricted(WRITE))) return "restricted";
        if (write) return "writeOnly";
        if (decisionKnown(WRITE) || (!read && decisionKnown(READ))) return "denied";
        return "notDetermined";
    }

    private boolean restricted(String permission) {
        return host.getPackageManager().isPermissionRevokedByPolicy(permission, host.getPackageName());
    }

    private boolean decisionKnown(String permission) {
        return host.shouldShowRequestPermissionRationale(permission) || preferences().getBoolean(permission, false);
    }

    void permissionsResult(int[] grants) {
        if (afterPermission == null) return;
        List<String> permissions = requestedPermissions;
        Runnable next = afterPermission;
        Consumer<JSONObject> complete = permissionCompletion;
        clearPermissionRequest();
        if (grants.length != permissions.size()) {
            complete.accept(Services.outcome("cancelled", "Calendar permission request was interrupted."));
            return;
        }
        SharedPreferences.Editor preferences = preferences().edit();
        boolean allowed = true;
        for (int i = 0; i < grants.length; i++) {
            String permission = permissions.get(i);
            preferences.putBoolean(permission, true);
            allowed &= grants[i] == PackageManager.PERMISSION_GRANTED && granted(permission);
        }
        preferences.apply();
        if (allowed) next.run();
        else complete.accept(denied());
    }

    private void clearPermissionRequest() {
        requestedPermissions = null;
        afterPermission = null;
        permissionCompletion = null;
    }

    void dispose() {
        clearPermissionRequest();
        CancellationSignal cancel = inFlight;
        inFlight = null;
        if (cancel != null) cancel.cancel();
    }

    private interface ProviderOperation {
        JSONObject run(ContentProviderClient provider, CancellationSignal cancel) throws RemoteException;
    }

    private void run(ProviderOperation operation, Consumer<JSONObject> complete) {
        CancellationSignal cancel = new CancellationSignal();
        inFlight = cancel;
        host.workers.execute(() -> {
            JSONObject result = execute(operation, cancel);
            host.main.post(() -> {
                if (inFlight != cancel) return;
                inFlight = null;
                complete.accept(result);
            });
        });
    }

    private JSONObject execute(ProviderOperation operation, CancellationSignal cancel) {
        try {
            cancel.throwIfCanceled();
            try (ContentProviderClient provider = host.getContentResolver()
                    .acquireUnstableContentProviderClient(CalendarContract.AUTHORITY)) {
                return provider == null ? unavailable() : operation.run(provider, cancel);
            }
        } catch (OperationCanceledException e) {
            return Services.outcome("cancelled", "Calendar request was interrupted.");
        } catch (SecurityException e) {
            return denied();
        } catch (RemoteException | RuntimeException e) {
            return Services.outcome("failed", "The calendar provider could not complete the request.");
        }
    }

    private static JSONObject unavailable() { return Services.outcome("unsupported", "No calendar provider is available."); }
    private static JSONObject denied() { return Services.outcome("denied", "Calendar access was denied."); }
    private static JSONObject completed(String field, Object value) {
        return JSON.object("status", "completed", "calendar", JSON.object(field, value));
    }

    private static JSONObject read(ContentProviderClient provider, CancellationSignal cancel, ReadRange range) throws RemoteException {
        Uri.Builder uri = Instances.CONTENT_URI.buildUpon();
        ContentUris.appendId(uri, range.from);
        ContentUris.appendId(uri, range.until);
        String readable = Instances.VISIBLE + " = 1 AND " + Instances.CALENDAR_ACCESS_LEVEL + " >= ?"
            + " AND (" + Instances.STATUS + " IS NULL OR " + Instances.STATUS + " != ?)";
        String order = Instances.BEGIN + " ASC, " + Instances.EVENT_ID + " ASC";
        JSONArray events = new JSONArray();
        SimpleDateFormat format = new SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss.SSS'Z'", Locale.ROOT);
        GregorianCalendar utc = new GregorianCalendar(TimeZone.getTimeZone("UTC"), Locale.ROOT);
        utc.setGregorianChange(new Date(Long.MIN_VALUE));
        format.setCalendar(utc);
        try (Cursor rows = provider.query(uri.build(), OCCURRENCES, readable,
                new String[]{Integer.toString(Calendars.CAL_ACCESS_READ), Integer.toString(Events.STATUS_CANCELED)}, order, cancel)) {
            if (rows == null) return unavailable();
            for (int i = 0; i < MAX_SCANNED_ROWS && events.length() < range.limit && rows.moveToNext(); i++) {
                cancel.throwIfCanceled();
                long id = rows.getLong(0), start = rows.getLong(1), end = rows.getLong(2);
                if (id <= 0 || rows.isNull(1) || rows.isNull(2) || start <= GO_ZERO || end >= YEAR_10000
                    || end < start || start >= range.until || end < range.fromCeiling
                    || (end == range.from && end != start)) continue;
                boolean allDay = rows.getInt(3) == 1;
                if (allDay && (start % DAY != 0 || end % DAY != 0 || end == start)) continue;
                String title = rows.getString(4), location = rows.getString(5), notes = rows.getString(6);
                if (!validTitle(title) || !calendarText(location, 200) || !calendarText(notes, 2000)) continue;
                events.put(JSON.object("identifier", EVENT_ID + id, "title", title,
                    "start", format.format(new Date(start)), "end", format.format(new Date(end)),
                    "allDay", allDay, "location", location, "notes", notes, "canModify", canModify(rows)));
            }
        }
        return completed("events", events);
    }

    private static JSONObject calendars(ContentProviderClient provider, CancellationSignal cancel) throws RemoteException {
        JSONArray calendars = new JSONArray();
        Set<Long> seen = new HashSet<>();
        try (Cursor rows = writableCalendars(provider, cancel, 0)) {
            if (rows == null) return unavailable();
            for (int i = 0; i < MAX_SCANNED_ROWS && calendars.length() < MAX_RESULTS && rows.moveToNext(); i++) {
                cancel.throwIfCanceled();
                long id = rows.getLong(0);
                String title = rows.getString(1);
                if (id > 0 && rows.getInt(2) >= Calendars.CAL_ACCESS_CONTRIBUTOR && validTitle(title) && seen.add(id)) {
                    calendars.put(JSON.object("identifier", CALENDAR_ID + id, "title", title));
                }
            }
        }
        return completed("calendars", calendars);
    }

    private static Cursor writableCalendars(ContentProviderClient provider, CancellationSignal cancel, long selected) throws RemoteException {
        String where = selected == 0 ? WRITABLE : WRITABLE + " AND " + Calendars._ID + " = ?";
        String[] args = selected == 0 ? new String[]{CONTRIBUTOR} : new String[]{CONTRIBUTOR, Long.toString(selected)};
        return provider.query(Calendars.CONTENT_URI, DESTINATIONS, where, args, Calendars._ID + " ASC", cancel);
    }

    private static JSONObject add(ContentProviderClient provider, CancellationSignal cancel, long selected, Event event) throws RemoteException {
        long chosen;
        try (Cursor rows = writableCalendars(provider, cancel, selected)) {
            if (rows == null) return unavailable();
            chosen = choose(rows, selected, cancel);
        }
        if (chosen == 0) {
            return Services.outcome("failed", selected == 0 ? "Choose a writable calendar." : "The selected calendar is no longer writable.");
        }
        ContentValues values = event.values();
        values.put(Events.CALENDAR_ID, chosen);
        values.put(Events.EVENT_TIMEZONE, event.allDay ? "UTC" : TimeZone.getDefault().getID());
        cancel.throwIfCanceled();
        Uri saved = provider.insert(Events.CONTENT_URI, values);
        if (saved != null) {
            long id = ContentUris.parseId(saved);
            if (id > 0 && saved.equals(ContentUris.withAppendedId(Events.CONTENT_URI, id))) {
                return completed("identifier", EVENT_ID + id);
            }
        }
        return Services.outcome("failed", "The calendar provider did not confirm the save.");
    }

    private static String[] withEventAccess(String... columns) {
        String[] projection = Arrays.copyOf(columns, columns.length + EVENT_ACCESS.length + RECURRENCE_RULES.length);
        System.arraycopy(EVENT_ACCESS, 0, projection, columns.length, EVENT_ACCESS.length);
        System.arraycopy(RECURRENCE_RULES, 0, projection, columns.length + EVENT_ACCESS.length, RECURRENCE_RULES.length);
        return projection;
    }

    private static boolean canModify(Cursor rows) {
        if (rows.getLong(rows.getColumnIndexOrThrow(Events.CALENDAR_ID)) <= 0
            || rows.getInt(rows.getColumnIndexOrThrow(Calendars.CALENDAR_ACCESS_LEVEL)) < Calendars.CAL_ACCESS_CONTRIBUTOR
            || rows.getInt(rows.getColumnIndexOrThrow(Events.DELETED)) != 0
            || rows.getInt(rows.getColumnIndexOrThrow(Events.STATUS)) == Events.STATUS_CANCELED
            || (rows.getInt(rows.getColumnIndexOrThrow(Events.IS_ORGANIZER)) != 1
                && rows.getInt(rows.getColumnIndexOrThrow(Events.GUESTS_CAN_MODIFY)) != 1)) return false;
        for (String rule : RECURRENCE_RULES) {
            if (hasText(rows.getString(rows.getColumnIndexOrThrow(rule)))) return false;
        }
        return rows.isNull(rows.getColumnIndexOrThrow(Events.ORIGINAL_ID))
            && !hasText(rows.getString(rows.getColumnIndexOrThrow(Events.ORIGINAL_SYNC_ID)))
            && rows.isNull(rows.getColumnIndexOrThrow(Events.ORIGINAL_INSTANCE_TIME));
    }

    private static boolean hasText(String value) {
        return value != null && !value.isEmpty();
    }

    private static JSONObject change(ContentProviderClient provider, CancellationSignal cancel,
                                    long id, long selected, Event event) throws RemoteException {
        String[] args = {Long.toString(id)};
        ContentProviderOperation.Builder guard = ContentProviderOperation.newAssertQuery(Events.CONTENT_URI)
            .withSelection(BY_EVENT_ID, args).withExpectedCount(1);
        boolean wasAllDay;
        try (Cursor rows = provider.query(Events.CONTENT_URI, MUTATION_TARGET, BY_EVENT_ID, args, null, cancel)) {
            if (rows == null) return unavailable();
            if (!rows.moveToNext() || rows.getLong(0) != id || !canModify(rows)) {
                return Services.outcome("failed", "The selected event is gone or cannot be changed.");
            }
            if (selected != 0 && selected != rows.getLong(rows.getColumnIndexOrThrow(Events.CALENDAR_ID))) {
                return Services.outcome("unsupported", "Android updates events in their current calendar.");
            }
            wasAllDay = rows.getInt(1) == 1;
            for (int i = 0; i < MUTATION_TARGET.length; i++) {
                guard.withValue(MUTATION_TARGET[i], rows.getString(i));
            }
            if (rows.moveToNext()) return unconfirmedChange();
        }

        Uri target = ContentUris.withAppendedId(Events.CONTENT_URI, id);
        ContentProviderOperation.Builder mutation;
        if (event == null) {
            mutation = ContentProviderOperation.newDelete(target);
        } else {
            ContentValues values = event.values();
            if (event.allDay || wasAllDay) {
                String zone = event.allDay ? "UTC" : TimeZone.getDefault().getID();
                values.put(Events.EVENT_TIMEZONE, zone);
                values.put(Events.EVENT_END_TIMEZONE, zone);
            }
            mutation = ContentProviderOperation.newUpdate(target).withValues(values);
        }
        // The provider evaluates the assertion and single-row mutation in one
        // batch, so a concurrent change in eligibility can abort the write.
        ArrayList<ContentProviderOperation> batch = new ArrayList<>(2);
        batch.add(guard.build());
        batch.add(mutation.withExpectedCount(1).build());
        cancel.throwIfCanceled();
        try {
            ContentProviderResult[] results = provider.applyBatch(batch);
            if (results == null || results.length != 2 || !confirmedOne(results[0]) || !confirmedOne(results[1])) {
                return unconfirmedChange();
            }
        } catch (OperationApplicationException e) {
            return unconfirmedChange();
        }
        return event == null ? JSON.object("status", "completed", "calendar", JSON.object())
            : completed("identifier", EVENT_ID + id);
    }

    private static boolean confirmedOne(ContentProviderResult result) {
        return result != null && Integer.valueOf(1).equals(result.count);
    }

    private static JSONObject unconfirmedChange() {
        return Services.outcome("failed", "The calendar provider did not confirm the change.");
    }

    private static long choose(Cursor rows, long selected, CancellationSignal cancel) {
        long only = 0, primary = 0;
        boolean multiple = false, multiplePrimary = false;
        for (int i = 0; rows.moveToNext(); i++) {
            cancel.throwIfCanceled();
            if (i == MAX_SCANNED_ROWS) return 0;
            long id = rows.getLong(0);
            if (id <= 0 || rows.getInt(2) < Calendars.CAL_ACCESS_CONTRIBUTOR) continue;
            if (selected != 0) {
                if (id == selected) return id;
                continue;
            }
            multiple |= only != 0 && only != id;
            only = id;
            if (rows.getInt(3) == 1) {
                multiplePrimary |= primary != 0 && primary != id;
                primary = id;
            }
        }
        if (multiplePrimary) return 0;
        if (primary != 0) return primary;
        return multiple ? 0 : only;
    }

    private static long selectedCalendar(JSONObject request) {
        String value = request.optString("calendarIdentifier");
        return value.isEmpty() ? 0 : providerId(value, CALENDAR_ID);
    }

    private static long providerId(String value, String prefix) {
        if (!value.startsWith(prefix)) throw new IllegalArgumentException("Invalid calendar identifier");
        String id = value.substring(prefix.length());
        if (!id.matches("[1-9][0-9]{0,18}")) throw new IllegalArgumentException("Invalid calendar identifier");
        return Long.parseLong(id);
    }

    private static final class Event {
        final String title, location, notes;
        final long begin, end;
        final boolean allDay;

        Event(JSONObject request) throws Exception {
            JSONObject event = request.getJSONObject("event");
            title = event.getString("title");
            location = event.optString("location");
            notes = event.optString("notes");
            allDay = event.getBoolean("allDay");
            long[] start = calendarTime(event.getString("start"));
            long[] finish = calendarTime(event.getString("end"));
            if (!validTitle(title) || !calendarText(location, 200) || !calendarText(notes, 2000)
                || compareTime(finish, start) < 0 || (allDay && (start[2] == 0 || finish[2] == 0 || finish[1] <= start[1]))) {
                throw new IllegalArgumentException("Invalid calendar event");
            }
            // Android stores all-day events at UTC midnight of each wall date.
            begin = allDay ? start[1] : start[0];
            end = allDay ? finish[1] : finish[0];
        }

        ContentValues values() {
            ContentValues values = new ContentValues();
            values.put(Events.TITLE, title);
            values.put(Events.EVENT_LOCATION, location);
            values.put(Events.DESCRIPTION, notes);
            values.put(Events.DTSTART, begin);
            values.put(Events.DTEND, end);
            values.put(Events.ALL_DAY, allDay ? 1 : 0);
            return values;
        }
    }

    private static final class ReadRange {
        final long from, fromCeiling, until;
        final int limit;

        ReadRange(JSONObject request) throws Exception {
            long[] start = calendarTime(request.getString("from"));
            long[] finish = calendarTime(request.getString("to"));
            from = start[0];
            fromCeiling = from + (start[3] == 0 ? 0 : 1);
            until = finish[0] + (finish[3] == 0 ? 0 : 1);
            long span = finish[0] - from;
            int count = request.optInt("limit");
            if (compareTime(finish, start) <= 0 || span > 366 * DAY
                || (span == 366 * DAY && finish[3] > start[3]) || count < 0 || count > MAX_RESULTS) {
                throw new IllegalArgumentException("Invalid calendar range");
            }
            limit = count == 0 ? 20 : count;
        }
    }

    private static int compareTime(long[] a, long[] b) {
        return a[0] == b[0] ? Long.compare(a[3], b[3]) : Long.compare(a[0], b[0]);
    }

    private static boolean validTitle(String text) {
        if (text == null || !calendarText(text, 200)) return false;
        return text.codePoints().anyMatch(point -> !Character.isWhitespace(point) && !Character.isSpaceChar(point));
    }

    private static boolean calendarText(String text, int maximum) {
        if (text == null) return true;
        if (text.length() > maximum || text.getBytes(StandardCharsets.UTF_8).length > maximum) return false;
        for (int i = 0; i < text.length();) {
            int point = text.codePointAt(i);
            i += Character.charCount(point);
            if (Character.isISOControl(point) || (point >= 0xd800 && point <= 0xdfff)) return false;
        }
        return true;
    }

    private static final Pattern CALENDAR_TIME = Pattern.compile("([0-9]{4})-([0-9]{2})-([0-9]{2})T([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\\.([0-9]{1,9}))?(?:Z|([+-])([0-9]{2}):([0-9]{2}))");

    /** Days since 1970-01-01 in the proleptic Gregorian calendar. */
    private static long calendarDay(long year, int month, int day) {
        year -= month <= 2 ? 1 : 0;
        long era = year / 400, yoe = year - era * 400, doy = (153 * (month + (month > 2 ? -3 : 9)) + 2) / 5 + day - 1;
        return era * 146097 + yoe * 365 + yoe / 4 - yoe / 100 + doy - 719468;
    }

    /** Millisecond instant, UTC midnight of the wall date, midnight flag, and sub-millisecond nanoseconds. */
    static long[] calendarTime(String value) {
        Matcher match = CALENDAR_TIME.matcher(value);
        if (!match.matches()) throw new IllegalArgumentException("Invalid calendar time");
        int year = Integer.parseInt(match.group(1)), month = Integer.parseInt(match.group(2)), day = Integer.parseInt(match.group(3));
        int hour = Integer.parseInt(match.group(4)), minute = Integer.parseInt(match.group(5)), second = Integer.parseInt(match.group(6));
        int[] lengths = {31, year % 4 == 0 && (year % 100 != 0 || year % 400 == 0) ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31};
        if (year < 1 || month < 1 || month > 12 || day < 1 || day > lengths[month - 1] || hour > 23 || minute > 59 || second > 59) {
            throw new IllegalArgumentException("Invalid calendar time");
        }
        long nanos = match.group(7) == null ? 0 : Long.parseLong((match.group(7) + "00000000").substring(0, 9));
        int offset = 0;
        if (match.group(8) != null) {
            int hours = Integer.parseInt(match.group(9)), minutes = Integer.parseInt(match.group(10));
            if (hours > 23 || minutes > 59) throw new IllegalArgumentException("Invalid calendar offset");
            offset = (match.group(8).equals("-") ? -1 : 1) * (hours * 60 + minutes);
        }
        long midnight = calendarDay(year, month, day) * DAY;
        long instant = midnight + (hour * 3600L + minute * 60L + second) * 1000L + nanos / 1000000L - offset * 60000L;
        if (instant == GO_ZERO && nanos % 1000000L == 0) throw new IllegalArgumentException("Zero calendar time");
        return new long[]{instant, midnight, hour == 0 && minute == 0 && second == 0 && nanos == 0 ? 1 : 0, nanos % 1000000L};
    }
}
