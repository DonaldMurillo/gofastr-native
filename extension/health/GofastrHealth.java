package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.content.Context;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.health.connect.HealthConnectException;
import android.health.connect.HealthConnectManager;
import android.health.connect.InsertRecordsResponse;
import android.health.connect.ReadRecordsRequestUsingFilters;
import android.health.connect.ReadRecordsResponse;
import android.health.connect.TimeInstantRangeFilter;
import android.health.connect.datatypes.HeartRateRecord;
import android.health.connect.datatypes.Metadata;
import android.health.connect.datatypes.Record;
import android.health.connect.datatypes.SleepSessionRecord;
import android.health.connect.datatypes.StepsRecord;
import android.health.connect.datatypes.WeightRecord;
import android.health.connect.datatypes.units.Mass;
import android.os.Build;
import android.os.Bundle;
import android.os.Looper;
import android.os.OutcomeReceiver;
import java.time.Duration;
import java.time.Instant;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.Executor;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Compiled native Android Health Connect service extension (gofastr.health/v1).
 *
 * <p>Uses Android 14 (API 34+) platform {@link HealthConnectManager} guarded
 * behind {@link Build.VERSION#SDK_INT}, settling cleanly as {@code unsupported}
 * on older Android releases. Discovery never prompts for permissions.
 */
public final class GofastrHealth implements Extensions.ServiceFactory {
    private static final Set<String> KEYS_SCOPES = new HashSet<>(Arrays.asList("operation", "scopes"));
    private static final Set<String> KEYS_READ = new HashSet<>(Arrays.asList("operation", "type", "startTime", "endTime", "maxRecords"));
    private static final Set<String> KEYS_WRITE = new HashSet<>(Arrays.asList("operation", "record"));
    private static final Set<String> KEYS_SCOPE_ITEM = new HashSet<>(Arrays.asList("type", "access"));
    private static final Set<String> KEYS_RECORD_ITEM = new HashSet<>(Arrays.asList("type", "startTime", "endTime", "value", "unit"));

    public GofastrHealth() {}

    @Override
    public Map<String, String> capabilities(ExtensionHost host) {
        String state = isHealthConnectAvailable(host) ? "available" : "unavailable";
        return Collections.singletonMap(HealthConnectPolicy.CAPABILITY, state);
    }

    @Override
    public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        if (!isHealthConnectAvailable(host)) {
            return Collections.emptyMap();
        }
        return Collections.singletonMap(HealthConnectPolicy.CAPABILITY, HealthConnectPolicy.SUPPORTED_OPERATIONS);
    }

    @Override
    public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) {
        perform(host, request, false, result);
    }

    @Override
    public void perform(ExtensionHost host, JSONObject request, boolean admittedAction, Consumer<JSONObject> result) {
        if (host == null || host.activity() == null) {
            deliver(host, result, errorOutcome(HealthConnectPolicy.STATUS_FAILED, "Health host is unavailable."));
            return;
        }
        if (Build.VERSION.SDK_INT < HealthConnectPolicy.MIN_API_LEVEL) {
            deliver(host, result, errorOutcome(HealthConnectPolicy.STATUS_UNSUPPORTED, "Health Connect requires Android 14 or newer."));
            return;
        }
        HealthConnectPolicy.Request parsed;
        try {
            parsed = parseRequest(request);
        } catch (IllegalArgumentException e) {
            deliver(host, result, errorOutcome(HealthConnectPolicy.STATUS_FAILED, "The health request is invalid."));
            return;
        }

        Activity activity = host.activity();
        Application application = activity.getApplication();
        AndroidProvider provider = new AndroidProvider(host, activity);
        HealthConnectPolicy.Coordinator coordinator = new HealthConnectPolicy.Coordinator(provider);

        Application.ActivityLifecycleCallbacks[] holder = new Application.ActivityLifecycleCallbacks[1];
        Runnable unregister = () -> {
            Application.ActivityLifecycleCallbacks registered = holder[0];
            holder[0] = null;
            if (application != null && registered != null) {
                application.unregisterActivityLifecycleCallbacks(registered);
            }
        };
        if (application != null) {
            holder[0] = new Application.ActivityLifecycleCallbacks() {
                @Override public void onActivityCreated(Activity a, Bundle state) {}
                @Override public void onActivityStarted(Activity a) {}
                @Override public void onActivityResumed(Activity a) {}
                @Override public void onActivityPaused(Activity a) {
                    if (a == activity) {
                        coordinator.onPause();
                    }
                }
                @Override public void onActivityStopped(Activity a) {}
                @Override public void onActivitySaveInstanceState(Activity a, Bundle outState) {}
                @Override public void onActivityDestroyed(Activity a) {
                    if (a != activity) return;
                    if (!a.isChangingConfigurations() || !coordinator.isAwaitingPermission()) {
                        coordinator.onOwnerLost();
                    }
                    unregister.run();
                }
            };
            application.registerActivityLifecycleCallbacks(holder[0]);
        }

        coordinator.perform(
            parsed,
            admittedAction,
            outcome -> deliver(host, result, encodeOutcome(outcome)),
            unregister
        );
    }

    private static boolean isHealthConnectAvailable(ExtensionHost host) {
        if (host == null || host.activity() == null || Build.VERSION.SDK_INT < HealthConnectPolicy.MIN_API_LEVEL) {
            return false;
        }
        return Api34.hasManager(host.activity());
    }

    private static void deliver(ExtensionHost host, Consumer<JSONObject> result, JSONObject payload) {
        if (result == null) return;
        if (host != null && Looper.myLooper() != Looper.getMainLooper()) {
            host.post(() -> result.accept(payload));
        } else {
            result.accept(payload);
        }
    }

    private static HealthConnectPolicy.Request parseRequest(JSONObject request) {
        if (request == null) {
            throw new IllegalArgumentException("Missing health request.");
        }
        String operation = request.optString("operation", "");
        switch (operation) {
            case HealthConnectPolicy.OP_STATUS:
            case HealthConnectPolicy.OP_AUTHORIZE: {
                requireAllowedKeys(request, KEYS_SCOPES);
                JSONArray array = request.optJSONArray("scopes");
                if (array == null || array.length() == 0 || array.length() > HealthConnectPolicy.MAX_SCOPES) {
                    throw new IllegalArgumentException("Invalid scopes array.");
                }
                List<HealthConnectPolicy.Scope> scopes = new ArrayList<>(array.length());
                for (int i = 0; i < array.length(); i++) {
                    JSONObject item = array.optJSONObject(i);
                    if (item == null) {
                        throw new IllegalArgumentException("Invalid scope entry.");
                    }
                    requireAllowedKeys(item, KEYS_SCOPE_ITEM);
                    scopes.add(new HealthConnectPolicy.Scope(
                        item.optString("type", ""),
                        item.optString("access", "")
                    ));
                }
                return HealthConnectPolicy.OP_STATUS.equals(operation)
                    ? HealthConnectPolicy.Request.status(scopes)
                    : HealthConnectPolicy.Request.authorize(scopes);
            }
            case HealthConnectPolicy.OP_READ: {
                requireAllowedKeys(request, KEYS_READ);
                int maxRecords = request.optInt("maxRecords", 0);
                return HealthConnectPolicy.Request.read(
                    request.optString("type", ""),
                    request.optString("startTime", ""),
                    request.optString("endTime", ""),
                    maxRecords
                );
            }
            case HealthConnectPolicy.OP_WRITE: {
                requireAllowedKeys(request, KEYS_WRITE);
                JSONObject rec = request.optJSONObject("record");
                if (rec == null) {
                    throw new IllegalArgumentException("Missing record.");
                }
                requireAllowedKeys(rec, KEYS_RECORD_ITEM);
                double value = rec.optDouble("value", Double.NaN);
                return HealthConnectPolicy.Request.write(
                    rec.optString("type", ""),
                    rec.optString("startTime", ""),
                    rec.optString("endTime", ""),
                    value,
                    rec.optString("unit", "")
                );
            }
            default:
                throw new IllegalArgumentException("Unsupported operation.");
        }
    }

    private static void requireAllowedKeys(JSONObject object, Set<String> allowed) {
        Iterator<String> keys = object.keys();
        while (keys.hasNext()) {
            if (!allowed.contains(keys.next())) {
                throw new IllegalArgumentException("Unexpected field.");
            }
        }
    }

    private static JSONObject errorOutcome(String status, String message) {
        JSONObject json = new JSONObject();
        try {
            json.put("status", status);
            if (message != null && !message.isEmpty()) {
                json.put("message", message);
            }
        } catch (JSONException ignored) {}
        return json;
    }

    private static JSONObject encodeOutcome(HealthConnectPolicy.Outcome outcome) {
        if (!HealthConnectPolicy.STATUS_COMPLETED.equals(outcome.status)) {
            return errorOutcome(outcome.status, outcome.message);
        }
        try {
            JSONObject body = new JSONObject();
            body.put("operation", outcome.operation);
            if (HealthConnectPolicy.OP_STATUS.equals(outcome.operation)
                || HealthConnectPolicy.OP_AUTHORIZE.equals(outcome.operation)) {
                JSONArray permissions = new JSONArray();
                for (HealthConnectPolicy.PermissionStatus status : outcome.permissions) {
                    JSONObject item = new JSONObject();
                    item.put("type", status.type);
                    item.put("access", status.access);
                    item.put("state", status.state);
                    permissions.put(item);
                }
                body.put("permissions", permissions);
            } else if (HealthConnectPolicy.OP_READ.equals(outcome.operation)) {
                JSONArray records = new JSONArray();
                for (HealthConnectPolicy.Record rec : outcome.records) {
                    JSONObject item = new JSONObject();
                    item.put("id", rec.id);
                    item.put("type", rec.type);
                    item.put("startTime", rec.startTime.toString());
                    item.put("endTime", rec.endTime.toString());
                    item.put("value", rec.value);
                    item.put("unit", rec.unit);
                    records.put(item);
                }
                body.put("records", records);
            } else if (HealthConnectPolicy.OP_WRITE.equals(outcome.operation)) {
                body.put("recordId", outcome.recordId);
                body.put("written", outcome.written);
            }
            JSONObject envelope = new JSONObject();
            envelope.put("status", HealthConnectPolicy.STATUS_COMPLETED);
            envelope.put("result", body);
            return envelope;
        } catch (JSONException e) {
            return errorOutcome(HealthConnectPolicy.STATUS_FAILED, "Health result could not be encoded.");
        }
    }

    private static final class AndroidProvider implements HealthConnectPolicy.Provider {
        private final ExtensionHost host;
        private final Activity activity;
        private Set<String> declaredPermissions;

        AndroidProvider(ExtensionHost host, Activity activity) {
            this.host = host;
            this.activity = activity;
        }

        @Override
        public int sdkInt() {
            return Build.VERSION.SDK_INT;
        }

        @Override
        public boolean hasHealthConnectService() {
            return Build.VERSION.SDK_INT >= HealthConnectPolicy.MIN_API_LEVEL && Api34.hasManager(activity);
        }

        @Override
        public boolean isPermissionDeclared(String permission) {
            if (permission == null || permission.isEmpty()) return false;
            if (declaredPermissions == null) {
                declaredPermissions = loadDeclaredPermissions(activity);
            }
            return declaredPermissions.contains(permission);
        }

        @Override
        public boolean hasPermission(String permission) {
            return permission != null
                && activity.checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED;
        }

        @Override
        public void requestPermissions(String[] permissions, Consumer<Map<String, Boolean>> callback) {
            host.requestExtensionPermissions(permissions, callback);
        }

        @Override
        public void readRecords(
            HealthConnectPolicy.ReadQuery query,
            BooleanSupplier isActive,
            Consumer<List<HealthConnectPolicy.Record>> onSuccess,
            Consumer<HealthConnectPolicy.ProviderError> onError
        ) {
            if (Build.VERSION.SDK_INT < HealthConnectPolicy.MIN_API_LEVEL) {
                onError.accept(HealthConnectPolicy.ProviderError.UNSUPPORTED);
                return;
            }
            Executor callbacks = work -> {
                if (!isActive.getAsBoolean()) return;
                host.execute(() -> {
                    if (isActive.getAsBoolean()) work.run();
                });
            };
            Api34.readRecords(activity, callbacks, query, onSuccess, onError);
        }

        @Override
        public void writeRecord(
            HealthConnectPolicy.WriteSpec spec,
            Consumer<String> onSuccess,
            Consumer<HealthConnectPolicy.ProviderError> onError
        ) {
            if (Build.VERSION.SDK_INT < HealthConnectPolicy.MIN_API_LEVEL) {
                onError.accept(HealthConnectPolicy.ProviderError.UNSUPPORTED);
                return;
            }
            Api34.writeRecord(activity, activity.getMainExecutor(), spec, onSuccess, onError);
        }

        private static Set<String> loadDeclaredPermissions(Context context) {
            Set<String> set = new HashSet<>();
            try {
                PackageInfo info = context.getPackageManager().getPackageInfo(
                    context.getPackageName(), PackageManager.GET_PERMISSIONS);
                if (info != null && info.requestedPermissions != null) {
                    set.addAll(Arrays.asList(info.requestedPermissions));
                }
            } catch (Exception ignored) {}
            return set;
        }
    }

    /**
     * Isolates Android 14 (API 34+) HealthConnectManager references so ART on
     * API 24-33 never loads API 34 platform classes during verification.
     */
    private static final class Api34 {
        static boolean hasManager(Context context) {
            try {
                return manager(context) != null;
            } catch (Throwable ignored) {
                return false;
            }
        }

        private static HealthConnectManager manager(Context context) {
            Object service = context.getSystemService(Context.HEALTHCONNECT_SERVICE);
            return service instanceof HealthConnectManager ? (HealthConnectManager) service : null;
        }

        static void readRecords(
            Context context,
            Executor executor,
            HealthConnectPolicy.ReadQuery query,
            Consumer<List<HealthConnectPolicy.Record>> onSuccess,
            Consumer<HealthConnectPolicy.ProviderError> onError
        ) {
            HealthConnectManager mgr = manager(context);
            if (mgr == null) {
                onError.accept(HealthConnectPolicy.ProviderError.UNSUPPORTED);
                return;
            }
            try {
                TimeInstantRangeFilter range = new TimeInstantRangeFilter.Builder()
                    .setStartTime(query.startTime)
                    .setEndTime(query.endTime)
                    .build();
                switch (query.type) {
                    case HealthConnectPolicy.TYPE_STEPS: {
                        ReadRecordsRequestUsingFilters<StepsRecord> req =
                            new ReadRecordsRequestUsingFilters.Builder<>(StepsRecord.class)
                                .setTimeRangeFilter(range)
                                .setPageSize(query.maxRecords)
                                .build();
                        mgr.readRecords(req, executor, new OutcomeReceiver<ReadRecordsResponse<StepsRecord>, HealthConnectException>() {
                            @Override public void onResult(ReadRecordsResponse<StepsRecord> response) {
                                List<HealthConnectPolicy.Record> out = new ArrayList<>();
                                if (response != null && response.getRecords() != null) {
                                    for (StepsRecord r : response.getRecords()) {
                                        if (out.size() >= query.maxRecords) break;
                                        out.add(new HealthConnectPolicy.Record(
                                            recordId(r),
                                            HealthConnectPolicy.TYPE_STEPS,
                                            r.getStartTime(),
                                            r.getEndTime(),
                                            (double) r.getCount(),
                                            HealthConnectPolicy.UNIT_COUNT
                                        ));
                                    }
                                }
                                onSuccess.accept(out);
                            }
                            @Override public void onError(HealthConnectException error) {
                                onError.accept(mapException(error));
                            }
                        });
                        return;
                    }
                    case HealthConnectPolicy.TYPE_HEART_RATE:
                        readHeartRate(mgr, executor, range, query, onSuccess, onError);
                        return;
                    case HealthConnectPolicy.TYPE_WEIGHT: {
                        ReadRecordsRequestUsingFilters<WeightRecord> req =
                            new ReadRecordsRequestUsingFilters.Builder<>(WeightRecord.class)
                                .setTimeRangeFilter(range)
                                .setPageSize(query.maxRecords)
                                .build();
                        mgr.readRecords(req, executor, new OutcomeReceiver<ReadRecordsResponse<WeightRecord>, HealthConnectException>() {
                            @Override public void onResult(ReadRecordsResponse<WeightRecord> response) {
                                List<HealthConnectPolicy.Record> out = new ArrayList<>();
                                if (response != null && response.getRecords() != null) {
                                    for (WeightRecord r : response.getRecords()) {
                                        if (out.size() >= query.maxRecords) break;
                                        if (r.getWeight() == null) continue;
                                        Instant when = r.getTime();
                                        out.add(new HealthConnectPolicy.Record(
                                            recordId(r),
                                            HealthConnectPolicy.TYPE_WEIGHT,
                                            when,
                                            when,
                                            r.getWeight().getInGrams() / 1000.0,
                                            HealthConnectPolicy.UNIT_KG
                                        ));
                                    }
                                }
                                onSuccess.accept(out);
                            }
                            @Override public void onError(HealthConnectException error) {
                                onError.accept(mapException(error));
                            }
                        });
                        return;
                    }
                    case HealthConnectPolicy.TYPE_SLEEP: {
                        ReadRecordsRequestUsingFilters<SleepSessionRecord> req =
                            new ReadRecordsRequestUsingFilters.Builder<>(SleepSessionRecord.class)
                                .setTimeRangeFilter(range)
                                .setPageSize(query.maxRecords)
                                .build();
                        mgr.readRecords(req, executor, new OutcomeReceiver<ReadRecordsResponse<SleepSessionRecord>, HealthConnectException>() {
                            @Override public void onResult(ReadRecordsResponse<SleepSessionRecord> response) {
                                List<HealthConnectPolicy.Record> out = new ArrayList<>();
                                if (response != null && response.getRecords() != null) {
                                    for (SleepSessionRecord r : response.getRecords()) {
                                        if (out.size() >= query.maxRecords) break;
                                        Instant start = r.getStartTime();
                                        Instant end = r.getEndTime();
                                        if (start == null || end == null || end.isBefore(start)) continue;
                                        double minutes = Duration.between(start, end).toMillis() / 60000.0;
                                        out.add(new HealthConnectPolicy.Record(
                                            recordId(r),
                                            HealthConnectPolicy.TYPE_SLEEP,
                                            start,
                                            end,
                                            minutes,
                                            HealthConnectPolicy.UNIT_MIN
                                        ));
                                    }
                                }
                                onSuccess.accept(out);
                            }
                            @Override public void onError(HealthConnectException error) {
                                onError.accept(mapException(error));
                            }
                        });
                        return;
                    }
                    default:
                        onError.accept(HealthConnectPolicy.ProviderError.UNSUPPORTED);
                }
            } catch (SecurityException e) {
                onError.accept(HealthConnectPolicy.ProviderError.SECURITY);
            } catch (RuntimeException e) {
                onError.accept(HealthConnectPolicy.ProviderError.FAILED);
            }
        }

        private static final int MAX_HEART_RATE_PAGES = 16;
        private static final long NO_PAGE_TOKEN = -1L;

        private static void readHeartRate(
            HealthConnectManager manager,
            Executor executor,
            TimeInstantRangeFilter range,
            HealthConnectPolicy.ReadQuery query,
            Consumer<List<HealthConnectPolicy.Record>> onSuccess,
            Consumer<HealthConnectPolicy.ProviderError> onError
        ) {
            class PageReader implements OutcomeReceiver<ReadRecordsResponse<HeartRateRecord>, HealthConnectException> {
                private final List<HealthConnectPolicy.Record> samples = new ArrayList<>();
                private int pagesRequested;

                void readPage(long token) {
                    try {
                        ReadRecordsRequestUsingFilters.Builder<HeartRateRecord> request =
                            new ReadRecordsRequestUsingFilters.Builder<>(HeartRateRecord.class)
                                .setTimeRangeFilter(range)
                                .setPageSize(query.maxRecords);
                        if (token != NO_PAGE_TOKEN) request.setPageToken(token);
                        pagesRequested++;
                        manager.readRecords(request.build(), executor, this);
                    } catch (SecurityException e) {
                        onError.accept(HealthConnectPolicy.ProviderError.SECURITY);
                    } catch (RuntimeException e) {
                        onError.accept(HealthConnectPolicy.ProviderError.FAILED);
                    }
                }

                @Override public void onResult(ReadRecordsResponse<HeartRateRecord> response) {
                    if (response != null && response.getRecords() != null) {
                        for (HeartRateRecord record : response.getRecords()) {
                            if (samples.size() >= query.maxRecords) break;
                            appendHeartRateSamples(record, query, samples);
                        }
                    }
                    long next = response == null ? NO_PAGE_TOKEN : response.getNextPageToken();
                    if (samples.size() >= query.maxRecords || next == NO_PAGE_TOKEN
                        || pagesRequested >= MAX_HEART_RATE_PAGES) {
                        onSuccess.accept(samples);
                        return;
                    }
                    readPage(next);
                }

                @Override public void onError(HealthConnectException error) {
                    onError.accept(mapException(error));
                }
            }
            new PageReader().readPage(NO_PAGE_TOKEN);
        }

        private static void appendHeartRateSamples(HeartRateRecord record, HealthConnectPolicy.ReadQuery query,
                                                   List<HealthConnectPolicy.Record> out) {
            List<HeartRateRecord.HeartRateSample> samples = record.getSamples();
            if (samples == null) return;
            String baseId = recordId(record);
            for (int i = 0; i < samples.size() && out.size() < query.maxRecords; i++) {
                HeartRateRecord.HeartRateSample sample = samples.get(i);
                if (sample == null) continue;
                Instant when = sample.getTime();
                if (!query.containsSample(when)) continue;
                String sampleId = samples.size() == 1 || baseId.isEmpty() ? baseId : baseId + "." + i;
                out.add(new HealthConnectPolicy.Record(sampleId, HealthConnectPolicy.TYPE_HEART_RATE,
                    when, when, sample.getBeatsPerMinute(), HealthConnectPolicy.UNIT_BPM));
            }
        }

        private static HeartRateRecord heartRateRecord(Metadata metadata, HealthConnectPolicy.WriteSpec spec) {
            HeartRateRecord.HeartRateSample sample = new HeartRateRecord.HeartRateSample(
                (long) spec.value, spec.startTime);
            return new HeartRateRecord.Builder(
                metadata, spec.startTime, spec.endTime, Collections.singletonList(sample)).build();
        }

        private static WeightRecord weightRecord(Metadata metadata, HealthConnectPolicy.WriteSpec spec) {
            return new WeightRecord.Builder(
                metadata, spec.startTime, Mass.fromGrams(spec.value * 1000.0)).build();
        }

        static void writeRecord(
            Context context,
            Executor executor,
            HealthConnectPolicy.WriteSpec spec,
            Consumer<String> onSuccess,
            Consumer<HealthConnectPolicy.ProviderError> onError
        ) {
            HealthConnectManager mgr = manager(context);
            if (mgr == null) {
                onError.accept(HealthConnectPolicy.ProviderError.UNSUPPORTED);
                return;
            }
            try {
                Metadata metadata = new Metadata.Builder()
                    .setRecordingMethod(Metadata.RECORDING_METHOD_MANUAL_ENTRY)
                    .build();
                Record record;
                switch (spec.type) {
                    case HealthConnectPolicy.TYPE_STEPS:
                        record = new StepsRecord.Builder(
                            metadata, spec.startTime, spec.endTime, Math.round(spec.value)
                        ).build();
                        break;
                    case HealthConnectPolicy.TYPE_HEART_RATE:
                        record = heartRateRecord(metadata, spec);
                        break;
                    case HealthConnectPolicy.TYPE_WEIGHT:
                        record = weightRecord(metadata, spec);
                        break;
                    case HealthConnectPolicy.TYPE_SLEEP:
                        record = new SleepSessionRecord.Builder(
                            metadata, spec.startTime, spec.endTime
                        ).build();
                        break;
                    default:
                        onError.accept(HealthConnectPolicy.ProviderError.UNSUPPORTED);
                        return;
                }
                mgr.insertRecords(
                    Collections.singletonList(record),
                    executor,
                    new OutcomeReceiver<InsertRecordsResponse, HealthConnectException>() {
                        @Override public void onResult(InsertRecordsResponse response) {
                            String id = "";
                            if (response != null && response.getRecords() != null && !response.getRecords().isEmpty()) {
                                id = recordId(response.getRecords().get(0));
                            }
                            onSuccess.accept(id);
                        }
                        @Override public void onError(HealthConnectException error) {
                            onError.accept(mapException(error));
                        }
                    }
                );
            } catch (SecurityException e) {
                onError.accept(HealthConnectPolicy.ProviderError.SECURITY);
            } catch (RuntimeException e) {
                onError.accept(HealthConnectPolicy.ProviderError.FAILED);
            }
        }

        private static String recordId(Record record) {
            if (record == null || record.getMetadata() == null || record.getMetadata().getId() == null) {
                return "";
            }
            return record.getMetadata().getId();
        }

        private static HealthConnectPolicy.ProviderError mapException(HealthConnectException error) {
            if (error == null) return HealthConnectPolicy.ProviderError.FAILED;
            int code = error.getErrorCode();
            if (code == HealthConnectException.ERROR_SECURITY) {
                return HealthConnectPolicy.ProviderError.SECURITY;
            }
            if (code == HealthConnectException.ERROR_UNSUPPORTED_OPERATION) {
                return HealthConnectPolicy.ProviderError.UNSUPPORTED;
            }
            return HealthConnectPolicy.ProviderError.FAILED;
        }
    }
}
