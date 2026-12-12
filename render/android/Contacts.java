package dev.gofastr.nativeui;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.ContentProviderClient;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.os.CancellationSignal;
import android.os.OperationCanceledException;
import android.os.Process;
import android.provider.ContactsContract;
import android.provider.ContactsContract.Data;
import android.provider.ContactsContract.CommonDataKinds.Email;
import android.provider.ContactsContract.CommonDataKinds.Organization;
import android.provider.ContactsContract.CommonDataKinds.Phone;
import android.provider.ContactsContract.CommonDataKinds.StructuredName;
import android.provider.ContactsContract.CommonDataKinds.StructuredPostal;
import android.widget.Button;
import android.widget.ListView;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.StringJoiner;
import java.util.concurrent.Executor;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.Consumer;
import java.util.regex.Pattern;

import static android.provider.ContactsContract.Contacts.DISPLAY_NAME_PRIMARY;
import static android.provider.ContactsContract.Contacts.LOOKUP_KEY;

/** Permission-free contact selection, plus opt-in READ_CONTACTS provider flows. */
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
    private static final int MAX_PROVIDER_SCAN_ROWS = MAX_CONTACTS * (MAX_VALUES * 4 + 4);
    private static final int MAX_PICKER_CANDIDATES = 500;
    private static final Pattern CONTACT_ITEM_PATH =
        Pattern.compile("/contacts/(?:[1-9][0-9]{0,18}|lookup/[^/]+(?:/[1-9][0-9]{0,18})?)");
    private static final String[] CONTACT_PROJECTION = {ContactsContract.Contacts._ID, LOOKUP_KEY, DISPLAY_NAME_PRIMARY};
    private static final int MAX_TEXT = 512;
    private static final int MAX_POSTAL = 2048;
    // Leave room in the 8 MiB command envelope for JSON metadata.
    private static final int MAX_SELECTION_BYTES = 7 << 20;
    private static final AtomicInteger nextCode = new AtomicInteger(4096);

    private static final Object OPAQUE_LOCK = new Object();
    private static final Map<String, String> OPAQUE_IDS = new LinkedHashMap<String, String>(64, 0.75f, true) {
        @Override protected boolean removeEldestEntry(Map.Entry<String, String> eldest) {
            return size() > 2048;
        }
    };
    private static final AtomicInteger NEXT_OPAQUE_ID = new AtomicInteger(1);

    interface MultiPicker {
        Runnable show(Activity host, List<ContactSummary> candidates, int limit,
                Consumer<List<ContactSummary>> onConfirm, Runnable onCancel);
    }

    static final class ContactSummary {
        final long contactId;
        final String lookupKey;
        final String displayName;

        ContactSummary(long contactId, String lookupKey, String displayName) {
            this.contactId = contactId;
            this.lookupKey = lookupKey;
            this.displayName = displayName;
        }
    }

    private enum Mode { SESSION, LEGACY, PROVIDER_SINGLE, PROVIDER_MULTIPLE }
    private enum Phase { READY, PERMISSION, PICKER, LOADING, CHOOSING, READING }

    private final Object lock = new Object();
    private final Activity host;
    private final Executor worker;
    private final boolean providerEnabled;
    private final MultiPicker multiPicker;
    private boolean foreground = true;
    private Pick pending;

    Contacts(Activity host, Executor worker) {
        this(host, worker, false, Contacts::showDefaultMultiPicker);
    }

    Contacts(Activity host, Executor worker, boolean providerEnabled) {
        this(host, worker, providerEnabled, Contacts::showDefaultMultiPicker);
    }

    Contacts(Activity host, Executor worker, boolean providerEnabled, MultiPicker multiPicker) {
        this.host = host;
        this.worker = worker;
        this.providerEnabled = providerEnabled;
        this.multiPicker = multiPicker == null ? Contacts::showDefaultMultiPicker : multiPicker;
    }

    static List<String> modes(Context context) {
        return modes(context, false);
    }

    static List<String> modes(Context context, boolean providerEnabled) {
        boolean session = supportsSession(context, new Intent(PICK_SESSION));
        boolean provider = providerEnabled && hasContactsProvider(context);
        boolean providerSingle = provider && !session && contactPicker(context) != null;
        List<String> modes = new ArrayList<>();
        for (Field field : new Field[]{Field.PHONE, Field.EMAIL, Field.POSTAL}) {
            if (session || providerSingle || legacyPicker(context, field) != null) modes.add("single-" + field.name);
        }
        if (session) modes.add("session");
        if (provider) {
            modes.add("multiple");
            modes.add(Field.PHONE.name);
            modes.add(Field.EMAIL.name);
            modes.add(Field.POSTAL.name);
            modes.add(Field.ORGANIZATION.name);
        }
        return modes;
    }

    static boolean supportsSinglePhone(Context context) {
        return supportsSession(context, new Intent(PICK_SESSION)) || legacyPicker(context, Field.PHONE) != null;
    }

    private static boolean hasContactsProvider(Context context) {
        try {
            PackageManager pm = context.getPackageManager();
            return pm != null && pm.resolveContentProvider(ContactsContract.AUTHORITY, 0) != null;
        } catch (RuntimeException e) {
            return false;
        }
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

    private static Intent contactPicker(Context context) {
        Intent intent = new Intent(Intent.ACTION_PICK, ContactsContract.Contacts.CONTENT_URI);
        for (ResolveInfo match : context.getPackageManager().queryIntentActivities(
                intent, PackageManager.MATCH_DEFAULT_ONLY | PackageManager.MATCH_SYSTEM_ONLY)) {
            // The framework package supplies cross-profile forwarding activities.
            if (match.activityInfo != null && match.activityInfo.exported
                    && !"android".equals(match.activityInfo.packageName)) {
                return intent.setClassName(match.activityInfo.packageName, match.activityInfo.name);
            }
        }
        return null;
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

        Object boundedValue(Context context, Cursor cursor, int index) {
            String value = boundText(cursor.getString(index), this == POSTAL ? MAX_POSTAL : MAX_TEXT, this == POSTAL);
            if (value.trim().isEmpty()) return null;
            if (this == POSTAL || this == ORGANIZATION) return value;

            int type = cursor.isNull(index + 1) ? 0 : cursor.getInt(index + 1);
            String customLabel = cursor.getString(index + 2);
            CharSequence label = this == PHONE
                ? Phone.getTypeLabel(context.getResources(), type, customLabel)
                : Email.getTypeLabel(context.getResources(), type, customLabel);
            return JSON.object("label", boundText(label == null ? "" : label.toString(), MAX_TEXT, false), "value", value);
        }
    }

    private static final class Pick {
        final int code = nextCode.getAndIncrement();
        final Consumer<JSONObject> settle;
        final Object owner;
        final Map<String, Field> requested = new LinkedHashMap<>();
        final boolean multiple;
        Mode mode;
        Phase phase = Phase.READY;
        Field legacy;
        CancellationSignal signal;
        Runnable dismissDialog;
        List<ContactSummary> candidates;
        volatile boolean cancelled;
        boolean settled;

        Pick(JSONObject request, Object owner, Consumer<JSONObject> settle) {
            this.owner = owner;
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
        start(request, true, null, settle);
    }

    void start(JSONObject request, boolean admitted, Object owner, Consumer<JSONObject> settle) {
        if (!admitted) {
            settle.accept(JSON.object("status", "cancelled", "message", "Contact selection requires a foreground screen action."));
            return;
        }
        Pick pick;
        try {
            pick = new Pick(request, owner, settle);
        } catch (RuntimeException e) {
            settle.accept(failed());
            return;
        }
        synchronized (lock) {
            if (pending != null) {
                settle.accept(failed());
                return;
            }
            foreground = true;
        }
        try {
            Intent session = pick.sessionIntent();
            if (supportsSession(host, session) && launch(session, pick, Mode.SESSION)) return;

            if (!pick.multiple && pick.requested.size() == 1) {
                pick.legacy = pick.requested.values().iterator().next();
                Intent legacy = legacyPicker(host, pick.legacy);
                if (legacy != null && launch(legacy, pick, Mode.LEGACY)) return;
                pick.legacy = null;
            }
            if (!providerEnabled) {
                settle.accept(unsupported("No picker supports this contact request."));
                return;
            }
            if (!hasContactsProvider(host)) {
                settle.accept(unsupported("No contacts provider is available."));
                return;
            }
            if (!pick.multiple && contactPicker(host) == null) {
                settle.accept(unsupported("No picker supports this contact request."));
                return;
            }
            startProviderPick(pick);
        } catch (SecurityException e) {
            clearIfPending(pick);
            settle.accept(denied());
        } catch (RuntimeException e) {
            clearIfPending(pick);
            settle.accept(failed());
        }
    }

    private void startProviderPick(Pick pick) {
        if (host.checkSelfPermission(Manifest.permission.READ_CONTACTS) == PackageManager.PERMISSION_GRANTED) {
            synchronized (lock) {
                pending = pick;
                pick.phase = Phase.READY;
            }
            launchProviderPick(pick);
            return;
        }
        if (isPermissionRevoked(Manifest.permission.READ_CONTACTS)) {
            pick.settle.accept(denied());
            return;
        }
        synchronized (lock) {
            pending = pick;
            pick.phase = Phase.PERMISSION;
        }
        try {
            host.requestPermissions(new String[]{Manifest.permission.READ_CONTACTS}, pick.code);
        } catch (RuntimeException e) {
            clearIfPending(pick);
            throw e;
        }
    }

    private boolean isPermissionRevoked(String permission) {
        try {
            PackageManager pm = host.getPackageManager();
            return pm != null && pm.isPermissionRevokedByPolicy(permission, host.getPackageName());
        } catch (RuntimeException e) {
            return false;
        }
    }

    private void launchProviderPick(Pick pick) {
        synchronized (lock) {
            if (pending != pick || pick.cancelled || pick.settled) return;
        }
        if (!pick.multiple) {
            try {
                Intent picker = contactPicker(host);
                if (picker == null || !launch(picker, pick, Mode.PROVIDER_SINGLE)) {
                    finish(pick, unsupported("No picker supports this contact request."));
                }
            } catch (SecurityException e) {
                finish(pick, denied());
            } catch (RuntimeException e) {
                finish(pick, failed());
            }
            return;
        }
        CancellationSignal signal = new CancellationSignal();
        synchronized (lock) {
            if (pending != pick || pick.cancelled || pick.settled) return;
            pick.mode = Mode.PROVIDER_MULTIPLE;
            pick.phase = Phase.LOADING;
            pick.signal = signal;
        }
        try {
            worker.execute(() -> loadProviderCandidates(pick, signal));
        } catch (RuntimeException e) {
            finish(pick, failed());
        }
    }

    private boolean launch(Intent intent, Pick pick, Mode mode) {
        synchronized (lock) {
            pending = pick;
            pick.mode = mode;
            pick.phase = Phase.PICKER;
        }
        try {
            host.startActivityForResult(intent, pick.code);
            return true;
        } catch (RuntimeException e) {
            // The provider path settles launch failures. The other paths can fall back.
            if (mode != Mode.PROVIDER_SINGLE) clearIfPending(pick);
            if (e instanceof ActivityNotFoundException) return false;
            throw e;
        }
    }

    boolean permissionsResult(int code, int[] grants) {
        Pick pick;
        boolean activeForeground;
        synchronized (lock) {
            pick = pending;
            if (pick == null || pick.code != code || pick.phase != Phase.PERMISSION) return false;
            activeForeground = foreground;
            if (grants != null && grants.length == 1 && grants[0] == PackageManager.PERMISSION_GRANTED) {
                pick.phase = Phase.READY;
            }
        }
        if (grants == null || grants.length != 1) {
            finish(pick, JSON.object("status", "cancelled", "message", "Contacts permission request was interrupted."));
            return true;
        }
        if (grants[0] != PackageManager.PERMISSION_GRANTED
                || host.checkSelfPermission(Manifest.permission.READ_CONTACTS) != PackageManager.PERMISSION_GRANTED) {
            finish(pick, denied());
            return true;
        }
        if (activeForeground) {
            launchProviderPick(pick);
        }
        return true;
    }

    boolean activityResult(int code, int status, Intent data) {
        Pick pick;
        CancellationSignal signal = null;
        synchronized (lock) {
            pick = pending;
            if (pick == null || pick.code != code || pick.phase != Phase.PICKER) return false;
            if (status == Activity.RESULT_OK) {
                pick.phase = Phase.READING;
                if (pick.mode == Mode.PROVIDER_SINGLE) {
                    signal = new CancellationSignal();
                    pick.signal = signal;
                }
            }
        }
        if (status != Activity.RESULT_OK) {
            finish(pick, JSON.object("status", "cancelled"));
            return true;
        }
        try {
            Uri uri = data == null ? null : data.getData();
            CancellationSignal activeSignal = signal;
            worker.execute(() -> {
                JSONObject outcome = pick.mode == Mode.PROVIDER_SINGLE
                    ? readProviderSingle(pick, uri, activeSignal)
                    : readResult(pick, uri);
                finish(pick, outcome);
            });
        } catch (RuntimeException e) {
            finish(pick, failed());
        }
        return true;
    }

    void resume() {
        Pick toLaunch = null;
        Pick toPresent = null;
        List<ContactSummary> candidates = null;
        synchronized (lock) {
            foreground = true;
            if (pending != null && !pending.cancelled && !pending.settled) {
                if (pending.phase == Phase.READY) {
                    toLaunch = pending;
                } else if (pending.phase == Phase.CHOOSING && pending.dismissDialog == null && pending.candidates != null) {
                    toPresent = pending;
                    candidates = pending.candidates;
                }
            }
        }
        if (toLaunch != null) launchProviderPick(toLaunch);
        if (toPresent != null) showMultiPicker(toPresent, candidates);
    }

    void pause() {
        Pick toCancel = null;
        synchronized (lock) {
            foreground = false;
            if (pending != null && pending.phase != Phase.PICKER && pending.phase != Phase.PERMISSION) {
                toCancel = pending;
            }
        }
        if (toCancel != null) finish(toCancel, JSON.object("status", "cancelled"));
    }

    void stopped() {
        Pick toCancel = null;
        synchronized (lock) {
            foreground = false;
            if (pending != null && pending.phase != Phase.PICKER && pending.phase != Phase.PERMISSION) {
                toCancel = pending;
            }
        }
        if (toCancel != null) finish(toCancel, JSON.object("status", "cancelled"));
    }

    void ownerLost(Object owner) {
        if (owner == null) return;
        Pick toCancel = null;
        synchronized (lock) {
            if (pending != null && pending.owner == owner) {
                toCancel = pending;
            }
        }
        if (toCancel != null) finish(toCancel, JSON.object("status", "cancelled"));
    }

    boolean cancel() {
        Pick toCancel;
        synchronized (lock) {
            toCancel = pending;
        }
        if (toCancel == null) return false;
        finish(toCancel, JSON.object("status", "cancelled"));
        return true;
    }

    void dispose() {
        CancellationSignal signal = null;
        Runnable dismiss = null;
        synchronized (lock) {
            if (pending != null) {
                pending.cancelled = true;
                pending.settled = true;
                signal = pending.signal;
                pending.signal = null;
                dismiss = pending.dismissDialog;
                pending.dismissDialog = null;
                pending.candidates = null;
                pending = null;
            }
        }
        if (signal != null) signal.cancel();
        if (dismiss != null) dismiss.run();
    }

    private void clearIfPending(Pick pick) {
        synchronized (lock) {
            if (pending == pick) pending = null;
        }
    }

    private void finish(Pick pick, JSONObject outcome) {
        CancellationSignal signal;
        Runnable dismiss;
        synchronized (lock) {
            if (pending != pick || pick.settled) return;
            pick.settled = true;
            pick.cancelled = true;
            pending = null;
            signal = pick.signal;
            pick.signal = null;
            dismiss = pick.dismissDialog;
            pick.dismissDialog = null;
            pick.candidates = null;
        }
        if (signal != null) signal.cancel();
        if (dismiss != null) {
            try { dismiss.run(); } catch (RuntimeException ignored) {}
        }
        pick.settle.accept(outcome);
    }

    private void loadProviderCandidates(Pick pick, CancellationSignal signal) {
        List<ContactSummary> candidates = new ArrayList<>();
        try {
            signal.throwIfCanceled();
            try (ContentProviderClient provider = host.getContentResolver()
                    .acquireUnstableContentProviderClient(ContactsContract.AUTHORITY)) {
                if (provider == null) {
                    finish(pick, unsupported("No contacts provider is available."));
                    return;
                }
                Set<Long> seen = new HashSet<>();
                try (Cursor cursor = provider.query(ContactsContract.Contacts.CONTENT_URI, CONTACT_PROJECTION,
                        null, null, DISPLAY_NAME_PRIMARY + " COLLATE NOCASE ASC", signal)) {
                    checkColumns(cursor, CONTACT_PROJECTION);
                    for (int rows = 0; rows < MAX_PICKER_CANDIDATES && cursor.moveToNext(); rows++) {
                        signal.throwIfCanceled();
                        ContactSummary summary = readContactSummary(cursor);
                        if (summary != null && seen.add(summary.contactId)) candidates.add(summary);
                    }
                }
            }
        } catch (OperationCanceledException e) {
            finish(pick, JSON.object("status", "cancelled"));
            return;
        } catch (SecurityException e) {
            finish(pick, denied());
            return;
        } catch (UnsupportedOperationException e) {
            finish(pick, unsupported("The contacts provider cannot share this selection."));
            return;
        } catch (Exception e) {
            finish(pick, failed());
            return;
        }
        if (candidates.isEmpty()) {
            finish(pick, JSON.object("status", "cancelled", "message", "No contacts are available to select."));
            return;
        }
        try {
            host.runOnUiThread(() -> presentMultiPicker(pick, candidates));
        } catch (RuntimeException e) {
            finish(pick, failed());
        }
    }

    private void presentMultiPicker(Pick pick, List<ContactSummary> candidates) {
        boolean showNow;
        synchronized (lock) {
            if (pending != pick || pick.cancelled || pick.settled || pick.phase != Phase.LOADING) return;
            pick.signal = null;
            pick.phase = Phase.CHOOSING;
            pick.candidates = candidates;
            showNow = foreground;
        }
        if (showNow) showMultiPicker(pick, candidates);
    }

    private void showMultiPicker(Pick pick, List<ContactSummary> candidates) {
        synchronized (lock) {
            if (pending != pick || pick.cancelled || pick.settled || pick.phase != Phase.CHOOSING || pick.dismissDialog != null) {
                return;
            }
        }
        try {
            Runnable dismiss = multiPicker.show(host, candidates, MAX_CONTACTS,
                chosen -> confirmMultiPicker(pick, chosen),
                () -> finish(pick, JSON.object("status", "cancelled")));
            boolean stale;
            synchronized (lock) {
                stale = pending != pick || pick.cancelled || pick.settled || pick.phase != Phase.CHOOSING;
                if (!stale) pick.dismissDialog = dismiss;
            }
            if (stale && dismiss != null) {
                try { dismiss.run(); } catch (RuntimeException ignored) {}
            }
        } catch (RuntimeException e) {
            finish(pick, failed());
        }
    }

    private void confirmMultiPicker(Pick pick, List<ContactSummary> chosen) {
        List<ContactSummary> bounded = new ArrayList<>();
        if (chosen != null) {
            Set<Long> seen = new HashSet<>();
            for (ContactSummary summary : chosen) {
                if (summary == null || summary.contactId <= 0 || !seen.add(summary.contactId)) continue;
                bounded.add(summary);
                if (bounded.size() == MAX_CONTACTS) break;
            }
        }
        if (bounded.isEmpty()) {
            finish(pick, JSON.object("status", "cancelled"));
            return;
        }
        CancellationSignal signal = new CancellationSignal();
        synchronized (lock) {
            if (pending != pick || pick.cancelled || pick.settled || pick.phase != Phase.CHOOSING) return;
            pick.dismissDialog = null;
            pick.candidates = null;
            pick.phase = Phase.READING;
            pick.signal = signal;
        }
        try {
            worker.execute(() -> finish(pick, readProviderMultiple(pick, bounded, signal)));
        } catch (RuntimeException e) {
            finish(pick, failed());
        }
    }

    private static Runnable showDefaultMultiPicker(Activity host, List<ContactSummary> candidates, int limit,
            Consumer<List<ContactSummary>> onConfirm, Runnable onCancel) {
        CharSequence[] labels = new CharSequence[candidates.size()];
        for (int i = 0; i < candidates.size(); i++) {
            String name = candidates.get(i).displayName;
            labels[i] = name.isEmpty() ? "Unnamed contact" : name;
        }
        boolean[] checked = new boolean[candidates.size()];
        int[] selectedCount = {0};
        boolean[] done = {false};
        AlertDialog dialog = new AlertDialog.Builder(host)
            .setTitle("Choose contacts (up to " + limit + ")")
            .setMultiChoiceItems(labels, checked, (dialogInterface, which, isChecked) -> {
                AlertDialog active = (AlertDialog) dialogInterface;
                if (isChecked) {
                    if (selectedCount[0] >= limit) {
                        checked[which] = false;
                        ListView list = active.getListView();
                        if (list != null) list.setItemChecked(which, false);
                    } else {
                        checked[which] = true;
                        selectedCount[0]++;
                    }
                } else {
                    checked[which] = false;
                    if (selectedCount[0] > 0) selectedCount[0]--;
                }
                Button positive = active.getButton(AlertDialog.BUTTON_POSITIVE);
                if (positive != null) {
                    positive.setEnabled(selectedCount[0] > 0);
                    positive.setText(selectedCount[0] > 0 ? "Select (" + selectedCount[0] + ")" : "Select");
                }
            })
            .setPositiveButton("Select", (dialogInterface, which) -> {
                if (done[0]) return;
                done[0] = true;
                List<ContactSummary> chosen = new ArrayList<>();
                for (int i = 0; i < checked.length && chosen.size() < limit; i++) {
                    if (checked[i]) chosen.add(candidates.get(i));
                }
                if (chosen.isEmpty()) onCancel.run();
                else onConfirm.accept(chosen);
            })
            .setNegativeButton("Cancel", (dialogInterface, which) -> {
                if (done[0]) return;
                done[0] = true;
                onCancel.run();
            })
            .setOnCancelListener(dialogInterface -> {
                if (done[0]) return;
                done[0] = true;
                onCancel.run();
            })
            .create();
        dialog.show();
        Button positive = dialog.getButton(AlertDialog.BUTTON_POSITIVE);
        if (positive != null) positive.setEnabled(false);
        return () -> {
            done[0] = true;
            dialog.dismiss();
        };
    }

    private JSONObject readProviderSingle(Pick pick, Uri uri, CancellationSignal signal) {
        try {
            if (!isLocalContactItem(uri)) return failed();
            if (host.checkSelfPermission(Manifest.permission.READ_CONTACTS) != PackageManager.PERMISSION_GRANTED) {
                return denied();
            }
            signal.throwIfCanceled();
            try (ContentProviderClient provider = host.getContentResolver()
                    .acquireUnstableContentProviderClient(ContactsContract.AUTHORITY)) {
                if (provider == null) return unsupported("The selected contacts provider is unavailable.");
                ContactSummary selected = readContactItem(provider, uri, signal);
                if (selected == null) return failed();
                JSONObject selection = readProviderData(host, provider, Collections.singletonList(selected), pick.requested, signal);
                return JSON.object("status", "completed", "contacts", selection);
            }
        } catch (OperationCanceledException e) {
            return JSON.object("status", "cancelled");
        } catch (SecurityException e) {
            return denied();
        } catch (UnsupportedOperationException e) {
            return unsupported("The contacts provider cannot share this selection.");
        } catch (Exception e) {
            // Provider exceptions may contain contact values or private URIs.
            return failed();
        }
    }

    private JSONObject readProviderMultiple(Pick pick, List<ContactSummary> selected, CancellationSignal signal) {
        try {
            signal.throwIfCanceled();
            try (ContentProviderClient provider = host.getContentResolver()
                    .acquireUnstableContentProviderClient(ContactsContract.AUTHORITY)) {
                if (provider == null) return unsupported("The selected contacts provider is unavailable.");
                List<ContactSummary> confirmed = new ArrayList<>();
                for (ContactSummary summary : selected) {
                    signal.throwIfCanceled();
                    Uri lookupUri = ContactsContract.Contacts.getLookupUri(summary.contactId, summary.lookupKey);
                    if (!isLocalContactItem(lookupUri)) continue;
                    ContactSummary current = readContactItem(provider, lookupUri, signal);
                    if (current != null) confirmed.add(current);
                }
                if (confirmed.isEmpty()) {
                    return JSON.object("status", "cancelled", "message", "The selected contacts are no longer available.");
                }
                JSONObject selection = readProviderData(host, provider, confirmed, pick.requested, signal);
                return JSON.object("status", "completed", "contacts", selection);
            }
        } catch (OperationCanceledException e) {
            return JSON.object("status", "cancelled");
        } catch (SecurityException e) {
            return denied();
        } catch (UnsupportedOperationException e) {
            return unsupported("The contacts provider cannot share this selection.");
        } catch (Exception e) {
            return failed();
        }
    }

    private static boolean isLocalContactItem(Uri uri) {
        return uri != null && "content".equals(uri.getScheme())
            && ContactsContract.AUTHORITY.equals(uri.getEncodedAuthority())
            && uri.getEncodedQuery() == null && uri.getEncodedFragment() == null
            && uri.getEncodedPath() != null && CONTACT_ITEM_PATH.matcher(uri.getEncodedPath()).matches();
    }

    private static ContactSummary readContactSummary(Cursor cursor) {
        if (cursor.getType(0) != Cursor.FIELD_TYPE_INTEGER) return null;
        long id = cursor.getLong(0);
        String lookupKey = cursor.getString(1);
        if (id <= 0 || ContactsContract.Contacts.isEnterpriseContactId(id)
                || lookupKey == null || lookupKey.isEmpty()) return null;
        return new ContactSummary(id, lookupKey, boundText(cursor.getString(2), MAX_TEXT, false));
    }

    private static ContactSummary readContactItem(ContentProviderClient provider, Uri uri, CancellationSignal signal)
            throws Exception {
        try (Cursor cursor = provider.query(uri, CONTACT_PROJECTION, null, null, null, signal)) {
            checkColumns(cursor, CONTACT_PROJECTION);
            if (!cursor.moveToNext()) return null;
            ContactSummary summary = readContactSummary(cursor);
            if (summary == null || cursor.moveToNext()) return null;
            Uri rowUri = Uri.withAppendedPath(ContactsContract.Contacts.CONTENT_URI, Long.toString(summary.contactId));
            Uri lookupUri = ContactsContract.Contacts.getLookupUri(summary.contactId, summary.lookupKey);
            Uri lookupWithoutId = Uri.withAppendedPath(ContactsContract.Contacts.CONTENT_LOOKUP_URI, summary.lookupKey);
            return uri.equals(rowUri) || uri.equals(lookupUri) || uri.equals(lookupWithoutId) ? summary : null;
        }
    }

    private static JSONObject readProviderData(Context context, ContentProviderClient provider,
            List<ContactSummary> selected, Map<String, Field> requested, CancellationSignal signal) throws Exception {
        if (selected.isEmpty() || selected.size() > MAX_CONTACTS) throw new IOException("Invalid contact count");
        Map<Long, JSONObject> contacts = new LinkedHashMap<>();
        Map<Long, Set<String>> dedup = new HashMap<>();
        Map<Long, String> lookupKeys = new HashMap<>();
        StringJoiner identities = new StringJoiner(" OR ", "(", ")");
        List<String> args = new ArrayList<>();
        for (ContactSummary summary : selected) {
            contacts.put(summary.contactId, contact(opaqueContactId("lookup:" + summary.lookupKey), summary.displayName));
            dedup.put(summary.contactId, new HashSet<>());
            lookupKeys.put(summary.contactId, summary.lookupKey);
            identities.add("(" + Data.CONTACT_ID + " = ? AND " + LOOKUP_KEY + " = ?)");
            args.add(Long.toString(summary.contactId));
            args.add(summary.lookupKey);
        }
        List<String> mimes = new ArrayList<>();
        mimes.add(StructuredName.CONTENT_ITEM_TYPE);
        mimes.addAll(requested.keySet());
        String[] projection = requested.isEmpty()
            ? new String[]{Data.CONTACT_ID, Data.MIMETYPE, StructuredName.GIVEN_NAME, StructuredName.FAMILY_NAME, LOOKUP_KEY}
            : new String[]{Data.CONTACT_ID, Data.MIMETYPE, Data.DATA1, Data.DATA2, Data.DATA3, LOOKUP_KEY};
        // Keep the identity in the query in case it changes after confirmation.
        String where = identities + " AND "
            + Data.MIMETYPE + " IN (" + placeholders(mimes.size()) + ")";
        args.addAll(mimes);

        Set<Long> named = new HashSet<>();
        try (Cursor cursor = provider.query(Data.CONTENT_URI, projection, where, args.toArray(new String[0]), null, signal)) {
            checkColumns(cursor, projection);
            int rows = 0;
            while (cursor.moveToNext()) {
                signal.throwIfCanceled();
                if (++rows > MAX_PROVIDER_SCAN_ROWS) break;
                if (cursor.isNull(0)) continue;
                long contactId = cursor.getLong(0);
                JSONObject contact = contacts.get(contactId);
                if (contact == null || !lookupKeys.get(contactId).equals(cursor.getString(projection.length - 1))) continue;
                String mime = cursor.getString(1);
                if (StructuredName.CONTENT_ITEM_TYPE.equals(mime)) {
                    if (!named.contains(contactId)) {
                        int givenIdx = requested.isEmpty() ? 2 : 3;
                        int familyIdx = requested.isEmpty() ? 3 : 4;
                        String given = boundText(cursor.getString(givenIdx), MAX_TEXT, false);
                        String family = boundText(cursor.getString(familyIdx), MAX_TEXT, false);
                        if (!given.isEmpty() || !family.isEmpty()) {
                            contact.put("givenName", given);
                            contact.put("familyName", family);
                            named.add(contactId);
                        }
                    }
                    continue;
                }
                Field field = requested.get(mime);
                if (field == null) continue;
                Object value = field.boundedValue(context, cursor, 2);
                if (value == null) continue;
                addBounded(contact, dedup.get(contactId), field, value);
            }
        }
        JSONArray resultContacts = new JSONArray();
        for (JSONObject item : contacts.values()) resultContacts.put(item);
        JSONObject result = JSON.object("contacts", resultContacts);
        if (result.toString().getBytes(StandardCharsets.UTF_8).length > MAX_SELECTION_BYTES) {
            throw new IOException("Contact selection too large");
        }
        return result;
    }

    private static String placeholders(int count) {
        StringBuilder sb = new StringBuilder(count * 2 - 1);
        for (int i = 0; i < count; i++) {
            if (i > 0) sb.append(',');
            sb.append('?');
        }
        return sb.toString();
    }

    private static void addBounded(JSONObject contact, Set<String> seen, Field field, Object value) throws Exception {
        if (field == Field.ORGANIZATION) {
            if (!contact.has(field.key)) contact.put(field.key, value);
            return;
        }
        String key = field.key + "\u0000" + value.toString();
        if (!seen.add(key)) return;
        JSONArray values = contact.optJSONArray(field.key);
        if (values == null) {
            values = new JSONArray();
            contact.put(field.key, values);
        }
        if (values.length() < MAX_VALUES) values.put(value);
    }

    private static String opaqueContactId(String key) {
        synchronized (OPAQUE_LOCK) {
            return OPAQUE_IDS.computeIfAbsent(key, ignored -> "contact-" + NEXT_OPAQUE_ID.getAndIncrement());
        }
    }

    private JSONObject readResult(Pick pick, Uri uri) {
        try {
            if (uri == null || !"content".equals(uri.getScheme())) return failed();
            if (pick.legacy == null && !isSession(uri)) return failed();
            if (host.checkUriPermission(uri, Process.myPid(), Process.myUid(),
                    Intent.FLAG_GRANT_READ_URI_PERMISSION) != PackageManager.PERMISSION_GRANTED) return denied();

            try (ContentProviderClient provider = host.getContentResolver().acquireUnstableContentProviderClient(uri)) {
                if (provider == null) return unsupported("The selected contacts provider is unavailable.");
                JSONObject selection = pick.legacy == null
                    ? readSession(host, provider, uri, pick)
                    : readLegacy(host, provider, uri, pick.legacy);
                return JSON.object("status", "completed", "contacts", selection);
            }
        } catch (SecurityException e) {
            return denied();
        } catch (UnsupportedOperationException e) {
            return unsupported("The contacts provider cannot share this selection.");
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

    private static JSONObject unsupported(String message) {
        return JSON.object("status", "unsupported", "message", message);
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

    private static String boundText(String raw, int maxBytes, boolean multiline) {
        if (raw == null || raw.isEmpty()) return "";
        String normalized = multiline ? raw.replace("\r\n", "\n").replace('\r', '\n') : raw;
        StringBuilder out = new StringBuilder(Math.min(normalized.length(), maxBytes));
        int bytes = 0;
        for (int i = 0; i < normalized.length();) {
            int cp = normalized.codePointAt(i);
            i += Character.charCount(cp);
            if (cp >= Character.MIN_SURROGATE && cp <= Character.MAX_SURROGATE) continue;
            if (Character.isISOControl(cp) && !(multiline && (cp == '\t' || cp == '\n'))) continue;
            int cpBytes = cp <= 0x7F ? 1 : cp <= 0x7FF ? 2 : cp <= 0xFFFF ? 3 : 4;
            if (bytes + cpBytes > maxBytes) break;
            out.appendCodePoint(cp);
            bytes += cpBytes;
        }
        return out.toString();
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
