package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.ContentProviderClient;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.os.Process;
import android.provider.ContactsContract.Data;
import android.provider.ContactsContract.CommonDataKinds.Email;
import android.provider.ContactsContract.CommonDataKinds.Organization;
import android.provider.ContactsContract.CommonDataKinds.Phone;
import android.provider.ContactsContract.CommonDataKinds.StructuredName;
import android.provider.ContactsContract.CommonDataKinds.StructuredPostal;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.Executor;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.Consumer;

import static android.provider.ContactsContract.Contacts.DISPLAY_NAME_PRIMARY;
import static android.provider.ContactsContract.Contacts.LOOKUP_KEY;

/** Permission-free contact selection. Only the URI granted by the picker is read. */
final class Contacts {
    // Android 17 ContactsPickerSessionContract strings. The intent protocol can
    // be used without raising the minimum compile SDK.
    private static final int SESSION_API = 37;
    private static final String PICK_SESSION = "android.provider.action.PICK_CONTACTS";
    private static final String REQUESTED_FIELDS = "android.provider.extra.PICK_CONTACTS_REQUESTED_DATA_FIELDS";
    private static final String SELECTION_LIMIT = "android.provider.extra.PICK_CONTACTS_SELECTION_LIMIT";
    private static final int MAX_CONTACTS = 50;
    private static final int MAX_VALUES = 20;
    private static final int MAX_ROWS = MAX_CONTACTS * MAX_VALUES * 4;
    private static final int MAX_TEXT = 512;
    private static final int MAX_POSTAL = 2048;
    // Leave room in the 8 MiB command envelope for JSON metadata.
    private static final int MAX_SELECTION_BYTES = 7 << 20;
    private static final AtomicInteger nextCode = new AtomicInteger(4096);

    private final Activity host;
    private final Executor worker;
    private Pick pending;

    Contacts(Activity host, Executor worker) {
        this.host = host;
        this.worker = worker;
    }

    static List<String> modes(Context context) {
        boolean session = supportsSession(context, new Intent(PICK_SESSION));
        List<String> modes = new ArrayList<>();
        for (Field field : new Field[]{Field.PHONE, Field.EMAIL, Field.POSTAL}) {
            if (session || legacyPicker(context, field) != null) modes.add("single-" + field.name);
        }
        if (session) modes.add("session");
        return modes;
    }

    static boolean supportsSinglePhone(Context context) {
        return supportsSession(context, new Intent(PICK_SESSION)) || legacyPicker(context, Field.PHONE) != null;
    }

    private static boolean supportsSession(Context context, Intent intent) {
        return Build.VERSION.SDK_INT >= SESSION_API && context.getPackageManager().resolveActivity(
            intent, PackageManager.MATCH_DEFAULT_ONLY | PackageManager.MATCH_SYSTEM_ONLY) != null;
    }

    private static Intent legacyPicker(Context context, Field field) {
        Intent intent;
        switch (field) {
            case PHONE: intent = new Intent(Intent.ACTION_PICK, Phone.CONTENT_URI); break;
            case EMAIL: intent = new Intent(Intent.ACTION_PICK, Email.CONTENT_URI); break;
            case POSTAL: intent = new Intent(Intent.ACTION_PICK).setType(StructuredPostal.CONTENT_TYPE); break;
            default: return null;
        }
        return intent.resolveActivity(context.getPackageManager()) == null ? null : intent;
    }

    private enum Field {
        PHONE("phone", "phones", Phone.CONTENT_ITEM_TYPE),
        EMAIL("email", "emails", Email.CONTENT_ITEM_TYPE),
        POSTAL("postal", "postal", StructuredPostal.CONTENT_ITEM_TYPE),
        ORGANIZATION("organization", "organization", Organization.CONTENT_ITEM_TYPE);

        final String name, key, mime;

        Field(String name, String key, String mime) {
            this.name = name;
            this.key = key;
            this.mime = mime;
        }

        static Field named(String name) {
            for (Field field : values()) if (field.name.equals(name)) return field;
            throw new IllegalArgumentException("Unknown contact field");
        }

        Object value(Context context, Cursor cursor, int index) throws IOException {
            String value = text(cursor.getString(index), this == POSTAL ? MAX_POSTAL : MAX_TEXT);
            if (value.trim().isEmpty()) return null;
            if (this == POSTAL || this == ORGANIZATION) return value;

            int type = cursor.isNull(index + 1) ? 0 : cursor.getInt(index + 1);
            String customLabel = cursor.getString(index + 2);
            CharSequence label = this == PHONE
                ? Phone.getTypeLabel(context.getResources(), type, customLabel)
                : Email.getTypeLabel(context.getResources(), type, customLabel);
            return JSON.object("label", text(label == null ? "" : label.toString(), MAX_TEXT), "value", value);
        }
    }

    private static final class Pick {
        final int code = nextCode.getAndIncrement();
        final Consumer<JSONObject> settle;
        final Map<String, Field> requested = new LinkedHashMap<>();
        final boolean multiple;
        Field legacy;

        Pick(JSONObject request, Consumer<JSONObject> settle) {
            this.settle = settle;
            multiple = request.optBoolean("multiple");
            JSONArray fields = JSON.array(request, "fields");
            for (int i = 0; i < fields.length(); i++) {
                Field field = Field.named(fields.optString(i));
                if (requested.put(field.mime, field) != null) throw new IllegalArgumentException("Duplicate contact field");
            }
        }

        Intent sessionIntent() {
            ArrayList<String> mimeTypes = new ArrayList<>(requested.keySet());
            if (mimeTypes.isEmpty()) mimeTypes.add(StructuredName.CONTENT_ITEM_TYPE);
            return new Intent(PICK_SESSION)
                .putStringArrayListExtra(REQUESTED_FIELDS, mimeTypes)
                .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, multiple)
                .putExtra(SELECTION_LIMIT, multiple ? MAX_CONTACTS : 1);
        }
    }

    void start(JSONObject request, Consumer<JSONObject> settle) {
        try {
            Pick pick = new Pick(request, settle);
            Intent session = pick.sessionIntent();
            if (supportsSession(host, session) && launch(session, pick)) return;

            if (!pick.multiple && pick.requested.size() == 1) {
                pick.legacy = pick.requested.values().iterator().next();
                Intent legacy = legacyPicker(host, pick.legacy);
                if (legacy != null && launch(legacy, pick)) return;
            }
            settle.accept(JSON.object("status", "unsupported", "message", "No picker supports this contact request."));
        } catch (SecurityException e) {
            settle.accept(denied());
        } catch (RuntimeException e) {
            settle.accept(failed());
        }
    }

    private boolean launch(Intent intent, Pick pick) {
        pending = pick;
        try {
            host.startActivityForResult(intent, pick.code);
            return true;
        } catch (ActivityNotFoundException e) {
            pending = null;
            return false;
        } catch (RuntimeException e) {
            pending = null;
            throw e;
        }
    }

    boolean activityResult(int code, int status, Intent data) {
        Pick pick = pending;
        if (pick == null || pick.code != code) return false;
        pending = null;
        if (status != Activity.RESULT_OK) {
            pick.settle.accept(JSON.object("status", "cancelled"));
        } else {
            try {
                Uri uri = data == null ? null : data.getData();
                worker.execute(() -> pick.settle.accept(readResult(pick, uri)));
            } catch (RuntimeException e) {
                pick.settle.accept(failed());
            }
        }
        return true;
    }

    void dispose() {
        pending = null;
    }

    private JSONObject readResult(Pick pick, Uri uri) {
        try {
            if (uri == null || !"content".equals(uri.getScheme())) return failed();
            if (pick.legacy == null && !isSession(uri)) return failed();
            if (host.checkUriPermission(uri, Process.myPid(), Process.myUid(),
                    Intent.FLAG_GRANT_READ_URI_PERMISSION) != PackageManager.PERMISSION_GRANTED) return denied();

            try (ContentProviderClient provider = host.getContentResolver().acquireUnstableContentProviderClient(uri)) {
                if (provider == null) return JSON.object("status", "unsupported", "message", "The selected contacts provider is unavailable.");
                JSONObject selection = pick.legacy == null
                    ? readSession(host, provider, uri, pick)
                    : readLegacy(host, provider, uri, pick.legacy);
                return JSON.object("status", "completed", "contacts", selection);
            }
        } catch (SecurityException e) {
            return denied();
        } catch (UnsupportedOperationException e) {
            return JSON.object("status", "unsupported", "message", "The contacts provider cannot share this selection.");
        } catch (Exception e) {
            // Provider exceptions may contain contact values or private URIs.
            return failed();
        }
    }

    private static boolean isSession(Uri uri) {
        // Keep the picker-supplied URI intact (including profile/authority).
        List<String> path = uri.getPathSegments();
        return path.size() == 2 && "sessions".equals(path.get(0));
    }

    private static JSONObject denied() {
        return JSON.object("status", "denied", "message", "Access to the selected contacts was denied.");
    }

    private static JSONObject failed() {
        return JSON.object("status", "failed", "message", "The selected contacts could not be read.");
    }

    private static String text(String value, int maximum) throws IOException {
        if (value == null) return "";
        if (value.length() > maximum || value.getBytes(StandardCharsets.UTF_8).length > maximum) {
            throw new IOException("Contact text too long");
        }
        for (int i = 0; i < value.length();) {
            int cp = value.codePointAt(i);
            if (Character.isISOControl(cp) && !(maximum == MAX_POSTAL && (cp == '\t' || cp == '\n'))
                    || cp >= Character.MIN_SURROGATE && cp <= Character.MAX_SURROGATE) {
                throw new IOException("Invalid contact text");
            }
            i += Character.charCount(cp);
        }
        return value;
    }

    private static JSONObject readLegacy(Context context, ContentProviderClient provider, Uri uri, Field field)
            throws Exception {
        String[] projection = field == Field.POSTAL
            ? new String[]{LOOKUP_KEY, StructuredPostal.DISPLAY_NAME, StructuredPostal.FORMATTED_ADDRESS}
            : new String[]{LOOKUP_KEY, Phone.DISPLAY_NAME, Data.DATA1, Data.DATA2, Data.DATA3};
        try (Cursor cursor = provider.query(uri, projection, null, null, null)) {
            checkColumns(cursor, projection);
            if (!cursor.moveToNext()) throw new IOException("No contact row");
            String id = cursor.getString(0);
            if (id == null || id.isEmpty() || id.length() > MAX_TEXT
                    || id.getBytes(StandardCharsets.UTF_8).length > MAX_TEXT) id = uri.getLastPathSegment();
            id = text(id, MAX_TEXT);
            if (id.isEmpty()) throw new IOException("No contact identifier");
            JSONObject contact = contact(id, text(cursor.getString(1), MAX_TEXT));
            Object value = field.value(context, cursor, 2);
            if (value == null || cursor.moveToNext()) throw new IOException("Expected one selected contact detail");
            add(contact, field, value);
            return JSON.object("contacts", new JSONArray().put(contact));
        }
    }

    private static JSONObject readSession(Context context, ContentProviderClient provider, Uri uri, Pick pick)
            throws Exception {
        boolean labels = pick.requested.containsKey(Field.PHONE.mime) || pick.requested.containsKey(Field.EMAIL.mime);
        List<String> columns = new ArrayList<>();
        columns.add(LOOKUP_KEY);
        columns.add(DISPLAY_NAME_PRIMARY);
        columns.add(Data.MIMETYPE);
        if (!pick.requested.isEmpty()) columns.add(Data.DATA1);
        if (labels) {
            columns.add(Data.DATA2);
            columns.add(Data.DATA3);
        }
        Map<String, JSONObject> contacts = new LinkedHashMap<>();
        int limit = pick.multiple ? MAX_CONTACTS : 1;
        String[] projection = columns.toArray(new String[0]);
        try (Cursor cursor = provider.query(uri, projection, null, null, null)) {
            checkColumns(cursor, projection);
            int rows = 0;
            while (cursor.moveToNext()) {
                if (++rows > MAX_ROWS) throw new IOException("Too many contact rows");
                String mime = cursor.getString(2);
                Field field = pick.requested.get(mime);
                if (field == null && !(pick.requested.isEmpty() && StructuredName.CONTENT_ITEM_TYPE.equals(mime))) continue;
                String id = text(cursor.getString(0), MAX_TEXT);
                if (id.isEmpty()) throw new IOException("No contact lookup key");
                String name = text(cursor.getString(1), MAX_TEXT);
                JSONObject contact = contacts.get(id);
                if (contact == null) {
                    if (contacts.size() == limit) throw new IOException("Too many contacts");
                    contact = contact(id, name);
                    contacts.put(id, contact);
                } else if (contact.optString("givenName").isEmpty() && !name.isEmpty()) {
                    contact.put("givenName", name);
                }
                if (field != null && (field != Field.ORGANIZATION || !contact.has(field.key))) {
                    Object value = field.value(context, cursor, 3);
                    if (value != null) add(contact, field, value);
                }
            }
        }
        if (contacts.isEmpty()) throw new IOException("No selected contacts");
        JSONArray selected = new JSONArray();
        for (JSONObject contact : contacts.values()) selected.put(contact);
        JSONObject result = JSON.object("contacts", selected);
        if (result.toString().getBytes(StandardCharsets.UTF_8).length > MAX_SELECTION_BYTES) {
            throw new IOException("Contact selection too large");
        }
        return result;
    }

    private static void checkColumns(Cursor cursor, String[] projection) throws IOException {
        if (cursor == null || !Arrays.equals(projection, cursor.getColumnNames())) {
            throw new IOException("Unexpected contacts cursor columns");
        }
    }

    private static JSONObject contact(String id, String name) {
        return JSON.object("id", id, "givenName", name, "familyName", "");
    }

    private static void add(JSONObject contact, Field field, Object value) throws Exception {
        if (field == Field.ORGANIZATION) {
            contact.put(field.key, value);
            return;
        }
        JSONArray values = contact.optJSONArray(field.key);
        if (values == null) {
            values = new JSONArray();
            contact.put(field.key, values);
        }
        if (values.length() == MAX_VALUES) throw new IOException("Too many contact values");
        values.put(value);
    }
}
