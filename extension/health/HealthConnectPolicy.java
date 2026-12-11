package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.time.Duration;
import java.time.Instant;
import java.time.OffsetDateTime;
import java.time.format.DateTimeParseException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

/**
 * Pure-Java policy, validation, scope mapping, record normalization, and
 * single-settlement lifecycle coordinator for the Android Health Connect
 * service extension (gofastr.health/v1).
 */
final class HealthConnectPolicy {
    static final String CAPABILITY = "gofastr.health/v1";
    static final int MIN_API_LEVEL = 34;
    static final int MAX_SCOPES = 8;
    static final int MAX_RECORDS = 64;
    static final long MAX_WINDOW_SECONDS = 31L * 24L * 60L * 60L;
    static final int MAX_OPAQUE_ID_BYTES = 128;
    static final double MAX_STEPS = 1_000_000.0;
    static final double MAX_HEART_RATE_BPM = 300.0;
    static final double MAX_WEIGHT_KG = 1000.0;
    static final double MAX_SLEEP_MINUTES = 31.0 * 24.0 * 60.0;

    static final String OP_STATUS = "status";
    static final String OP_AUTHORIZE = "authorize";
    static final String OP_READ = "read";
    static final String OP_WRITE = "write";

    static final String TYPE_STEPS = "steps";
    static final String TYPE_HEART_RATE = "heart-rate";
    static final String TYPE_WEIGHT = "weight";
    static final String TYPE_SLEEP = "sleep";

    static final String UNIT_COUNT = "count";
    static final String UNIT_BPM = "bpm";
    static final String UNIT_KG = "kg";
    static final String UNIT_MIN = "min";

    static final String ACCESS_READ = "read";
    static final String ACCESS_WRITE = "write";

    static final String STATE_GRANTED = "granted";
    static final String STATE_DENIED = "denied";
    static final String STATE_UNAVAILABLE = "unavailable";

    static final String STATUS_COMPLETED = "completed";
    static final String STATUS_CANCELLED = "cancelled";
    static final String STATUS_DENIED = "denied";
    static final String STATUS_UNSUPPORTED = "unsupported";
    static final String STATUS_FAILED = "failed";

    static final List<String> SUPPORTED_OPERATIONS = Collections.unmodifiableList(
        Arrays.asList(OP_STATUS, OP_AUTHORIZE, OP_READ, OP_WRITE));

    static final String PERM_READ_STEPS = "android.permission.health.READ_STEPS";
    static final String PERM_WRITE_STEPS = "android.permission.health.WRITE_STEPS";
    static final String PERM_READ_HEART_RATE = "android.permission.health.READ_HEART_RATE";
    static final String PERM_WRITE_HEART_RATE = "android.permission.health.WRITE_HEART_RATE";
    static final String PERM_READ_WEIGHT = "android.permission.health.READ_WEIGHT";
    static final String PERM_WRITE_WEIGHT = "android.permission.health.WRITE_WEIGHT";
    static final String PERM_READ_SLEEP = "android.permission.health.READ_SLEEP";
    static final String PERM_WRITE_SLEEP = "android.permission.health.WRITE_SLEEP";

    enum ProviderError {
        SECURITY,
        UNSUPPORTED,
        FAILED
    }

    static final class Scope {
        final String type;
        final String access;

        Scope(String type, String access) {
            this.type = type;
            this.access = access;
        }

        String key() {
            return type + "/" + access;
        }
    }

    static final class PermissionStatus {
        final String type;
        final String access;
        final String state;

        PermissionStatus(String type, String access, String state) {
            this.type = type;
            this.access = access;
            this.state = state;
        }
    }

    static final class Record {
        final String id;
        final String type;
        final Instant startTime;
        final Instant endTime;
        final double value;
        final String unit;

        Record(String id, String type, Instant startTime, Instant endTime, double value, String unit) {
            this.id = id;
            this.type = type;
            this.startTime = startTime;
            this.endTime = endTime;
            this.value = value;
            this.unit = unit;
        }
    }

    static final class ReadQuery {
        final String type;
        final Instant startTime;
        final Instant endTime;
        final int maxRecords;

        ReadQuery(String type, Instant startTime, Instant endTime, int maxRecords) {
            this.type = type;
            this.startTime = startTime;
            this.endTime = endTime;
            this.maxRecords = maxRecords;
        }

        boolean containsSample(Instant time) {
            return time != null && !time.isBefore(startTime) && time.isBefore(endTime);
        }
    }

    static final class WriteSpec {
        final String type;
        final Instant startTime;
        final Instant endTime;
        final double value;
        final String unit;

        WriteSpec(String type, Instant startTime, Instant endTime, double value, String unit) {
            this.type = type;
            this.startTime = startTime;
            this.endTime = endTime;
            this.value = value;
            this.unit = unit;
        }
    }

    static final class Request {
        final String operation;
        final List<Scope> scopes;
        final ReadQuery readQuery;
        final WriteSpec writeSpec;

        private Request(String operation, List<Scope> scopes, ReadQuery readQuery, WriteSpec writeSpec) {
            this.operation = operation;
            this.scopes = scopes;
            this.readQuery = readQuery;
            this.writeSpec = writeSpec;
        }

        static Request status(List<Scope> scopes) {
            return new Request(OP_STATUS, validateScopes(scopes), null, null);
        }

        static Request authorize(List<Scope> scopes) {
            return new Request(OP_AUTHORIZE, validateScopes(scopes), null, null);
        }

        static Request read(String type, String startTime, String endTime, int maxRecords) {
            return new Request(OP_READ, Collections.emptyList(), validateRead(type, startTime, endTime, maxRecords), null);
        }

        static Request write(String type, String startTime, String endTime, double value, String unit) {
            return new Request(OP_WRITE, Collections.emptyList(), null, validateWrite(type, startTime, endTime, value, unit));
        }
    }

    static final class Outcome {
        final String status;
        final String message;
        final String operation;
        final List<PermissionStatus> permissions;
        final List<Record> records;
        final String recordId;
        final boolean written;

        private Outcome(String status, String message, String operation,
                        List<PermissionStatus> permissions, List<Record> records,
                        String recordId, boolean written) {
            this.status = status;
            this.message = message;
            this.operation = operation;
            this.permissions = permissions;
            this.records = records;
            this.recordId = recordId;
            this.written = written;
        }

        static Outcome completedPermissions(String operation, List<PermissionStatus> permissions) {
            return new Outcome(STATUS_COMPLETED, "", operation,
                Collections.unmodifiableList(new ArrayList<>(permissions)),
                Collections.emptyList(), "", false);
        }

        static Outcome completedRead(List<Record> records) {
            return new Outcome(STATUS_COMPLETED, "", OP_READ,
                Collections.emptyList(),
                Collections.unmodifiableList(new ArrayList<>(records)),
                "", false);
        }

        static Outcome completedWrite(String recordId) {
            return new Outcome(STATUS_COMPLETED, "", OP_WRITE,
                Collections.emptyList(), Collections.emptyList(), recordId, true);
        }

        static Outcome error(String status, String message) {
            return new Outcome(status, message == null ? "" : message, "",
                Collections.emptyList(), Collections.emptyList(), "", false);
        }
    }

    interface Provider {
        int sdkInt();
        boolean hasHealthConnectService();
        boolean isPermissionDeclared(String permission);
        boolean hasPermission(String permission);
        void requestPermissions(String[] permissions, Consumer<Map<String, Boolean>> callback);
        void readRecords(ReadQuery query, BooleanSupplier isActive,
                         Consumer<List<Record>> onSuccess, Consumer<ProviderError> onError);
        void writeRecord(WriteSpec spec, Consumer<String> onSuccess, Consumer<ProviderError> onError);
    }

    static boolean isAvailable(Provider provider) {
        return provider != null && provider.sdkInt() >= MIN_API_LEVEL && provider.hasHealthConnectService();
    }

    static String capabilityState(Provider provider) {
        return isAvailable(provider) ? "available" : "unavailable";
    }

    static List<String> supportedOperations(Provider provider) {
        return isAvailable(provider) ? SUPPORTED_OPERATIONS : Collections.emptyList();
    }

    static String canonicalUnit(String type) {
        if (type == null) return null;
        switch (type) {
            case TYPE_STEPS: return UNIT_COUNT;
            case TYPE_HEART_RATE: return UNIT_BPM;
            case TYPE_WEIGHT: return UNIT_KG;
            case TYPE_SLEEP: return UNIT_MIN;
            default: return null;
        }
    }

    static String androidPermission(String type, String access) {
        if (type == null || access == null) return null;
        boolean read = ACCESS_READ.equals(access);
        boolean write = ACCESS_WRITE.equals(access);
        if (!read && !write) return null;
        switch (type) {
            case TYPE_STEPS: return read ? PERM_READ_STEPS : PERM_WRITE_STEPS;
            case TYPE_HEART_RATE: return read ? PERM_READ_HEART_RATE : PERM_WRITE_HEART_RATE;
            case TYPE_WEIGHT: return read ? PERM_READ_WEIGHT : PERM_WRITE_WEIGHT;
            case TYPE_SLEEP: return read ? PERM_READ_SLEEP : PERM_WRITE_SLEEP;
            default: return null;
        }
    }

    static List<Scope> validateScopes(List<Scope> scopes) {
        if (scopes == null || scopes.isEmpty() || scopes.size() > MAX_SCOPES) {
            throw new IllegalArgumentException("Health scopes count must be between 1 and 8.");
        }
        List<Scope> validated = new ArrayList<>(scopes.size());
        Set<String> seen = new LinkedHashSet<>();
        for (Scope scope : scopes) {
            if (scope == null || androidPermission(scope.type, scope.access) == null) {
                throw new IllegalArgumentException("Unsupported health scope.");
            }
            if (!seen.add(scope.key())) {
                throw new IllegalArgumentException("Duplicate health scope.");
            }
            validated.add(scope);
        }
        return Collections.unmodifiableList(validated);
    }

    static Instant parseInstant(String raw) {
        if (raw == null || raw.isEmpty() || raw.length() > 64 || raw.indexOf('T') < 0) {
            throw new IllegalArgumentException("Timestamp must be RFC3339.");
        }
        try {
            Instant instant = OffsetDateTime.parse(raw).toInstant();
            if (instant.getEpochSecond() < 0) {
                throw new IllegalArgumentException("Timestamp must not precede Unix epoch.");
            }
            return instant;
        } catch (DateTimeParseException e) {
            throw new IllegalArgumentException("Invalid RFC3339 timestamp.");
        }
    }

    static ReadQuery validateRead(String type, String startRaw, String endRaw, int maxRecords) {
        if (canonicalUnit(type) == null) {
            throw new IllegalArgumentException("Unsupported health record type.");
        }
        Instant start = parseInstant(startRaw);
        Instant end = parseInstant(endRaw);
        if (!end.isAfter(start)) {
            throw new IllegalArgumentException("Read endTime must be after startTime.");
        }
        if (Duration.between(start, end).compareTo(Duration.ofSeconds(MAX_WINDOW_SECONDS)) > 0) {
            throw new IllegalArgumentException("Read window must not exceed 31 days.");
        }
        if (maxRecords < 1 || maxRecords > MAX_RECORDS) {
            throw new IllegalArgumentException("maxRecords must be between 1 and 64.");
        }
        return new ReadQuery(type, start, end, maxRecords);
    }

    static WriteSpec validateWrite(String type, String startRaw, String endRaw, double value, String unit) {
        String expectedUnit = canonicalUnit(type);
        if (expectedUnit == null) {
            throw new IllegalArgumentException("Unsupported health record type.");
        }
        if (!expectedUnit.equals(unit)) {
            throw new IllegalArgumentException("Record unit does not match record type.");
        }
        Instant start = parseInstant(startRaw);
        Instant end = parseInstant(endRaw);
        boolean strictEnd = TYPE_STEPS.equals(type) || TYPE_SLEEP.equals(type);
        if (strictEnd ? !end.isAfter(start) : end.isBefore(start)) {
            throw new IllegalArgumentException("Invalid record time range.");
        }
        if (TYPE_WEIGHT.equals(type) && !start.equals(end)) {
            throw new IllegalArgumentException("Weight write requires equal start and end times.");
        }
        Duration span = Duration.between(start, end);
        if (span.compareTo(Duration.ofSeconds(MAX_WINDOW_SECONDS)) > 0) {
            throw new IllegalArgumentException("Record time span exceeds 31 days.");
        }
        validateValue(type, value, true, span);
        return new WriteSpec(type, start, end, value, unit);
    }

    static void validateValue(String type, double value, boolean forWrite, Duration span) {
        if (!Double.isFinite(value) || value < 0.0) {
            throw new IllegalArgumentException("Health value must be finite and non-negative.");
        }
        switch (type) {
            case TYPE_STEPS:
                if (Math.rint(value) != value) {
                    throw new IllegalArgumentException("Steps count must be an integer.");
                }
                if (forWrite && value < 1.0) {
                    throw new IllegalArgumentException("Steps write value must be at least 1.");
                }
                if (value > MAX_STEPS) {
                    throw new IllegalArgumentException("Steps value exceeds bound.");
                }
                return;
            case TYPE_HEART_RATE:
                if (forWrite && (value < 1.0 || Math.rint(value) != value)) {
                    throw new IllegalArgumentException("Heart rate write value must be a whole number of bpm of at least 1.");
                }
                if (value > MAX_HEART_RATE_BPM) {
                    throw new IllegalArgumentException("Heart rate value exceeds bound.");
                }
                return;
            case TYPE_WEIGHT:
                if (forWrite && value <= 0.0) {
                    throw new IllegalArgumentException("Weight write value must be positive.");
                }
                if (value > MAX_WEIGHT_KG) {
                    throw new IllegalArgumentException("Weight value exceeds bound.");
                }
                return;
            case TYPE_SLEEP:
                if (forWrite && value <= 0.0) {
                    throw new IllegalArgumentException("Sleep write value must be positive.");
                }
                if (value > MAX_SLEEP_MINUTES) {
                    throw new IllegalArgumentException("Sleep value exceeds bound.");
                }
                if (forWrite && span != null) {
                    double durationMinutes = span.toMillis() / 60000.0;
                    if (Math.abs(value - durationMinutes) > 1.0) {
                        throw new IllegalArgumentException("Sleep duration must match startTime..endTime.");
                    }
                }
                return;
            default:
                throw new IllegalArgumentException("Unsupported health record type.");
        }
    }

    static List<Record> normalizeRecords(ReadQuery query, List<Record> rawRecords) {
        if (rawRecords == null || rawRecords.isEmpty()) {
            return Collections.emptyList();
        }
        int limit = Math.min(query.maxRecords, MAX_RECORDS);
        String expectedUnit = canonicalUnit(query.type);
        List<Record> out = new ArrayList<>(Math.min(limit, rawRecords.size()));
        int index = 0;
        for (Record rec : rawRecords) {
            if (out.size() >= limit) break;
            if (rec == null || !query.type.equals(rec.type) || !expectedUnit.equals(rec.unit)) {
                continue;
            }
            if (rec.startTime == null || rec.endTime == null || rec.endTime.isBefore(rec.startTime)) {
                continue;
            }
            if (TYPE_HEART_RATE.equals(query.type)
                && (!rec.startTime.equals(rec.endTime) || !query.containsSample(rec.startTime))) {
                continue;
            }
            if (rec.startTime.getEpochSecond() < 0 || rec.endTime.getEpochSecond() < 0) {
                continue;
            }
            Duration span = Duration.between(rec.startTime, rec.endTime);
            if (span.compareTo(Duration.ofSeconds(MAX_WINDOW_SECONDS)) > 0) {
                continue;
            }
            try {
                validateValue(rec.type, rec.value, false, span);
            } catch (IllegalArgumentException ignored) {
                continue;
            }
            String fallbackSeed = rec.type + "|" + rec.startTime + "|" + rec.endTime + "|" + rec.value + "|" + index;
            String id = sanitizeOpaqueId(rec.id, fallbackSeed);
            out.add(new Record(id, rec.type, rec.startTime, rec.endTime, rec.value, expectedUnit));
            index++;
        }
        return out;
    }

    static boolean isValidOpaqueId(String id) {
        if (id == null || id.isEmpty() || id.length() > MAX_OPAQUE_ID_BYTES) return false;
        if (".".equals(id) || "..".equals(id) || id.contains("..")) return false;
        for (int i = 0; i < id.length(); i++) {
            char c = id.charAt(i);
            boolean ok = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
                || c == '.' || c == '_' || c == '-';
            if (!ok) return false;
        }
        return true;
    }

    static String sanitizeOpaqueId(String rawId, String fallbackSeed) {
        if (isValidOpaqueId(rawId)) {
            return rawId;
        }
        String seed = (rawId != null && !rawId.isEmpty()) ? rawId : fallbackSeed;
        if (seed == null || seed.isEmpty()) {
            return null;
        }
        return "hc-" + sha256Prefix(seed);
    }

    private static String sha256Prefix(String value) {
        try {
            MessageDigest digest = MessageDigest.getInstance("SHA-256");
            byte[] hash = digest.digest(value.getBytes(StandardCharsets.UTF_8));
            StringBuilder hex = new StringBuilder(32);
            for (int i = 0; i < 16; i++) {
                hex.append(Character.forDigit((hash[i] >>> 4) & 0xf, 16));
                hex.append(Character.forDigit(hash[i] & 0xf, 16));
            }
            return hex.toString();
        } catch (NoSuchAlgorithmException e) {
            return Integer.toHexString(value.hashCode());
        }
    }

    static Outcome mapProviderError(ProviderError error, String operation) {
        if (error == ProviderError.SECURITY) {
            return Outcome.error(STATUS_DENIED, "Health Connect access was denied.");
        }
        if (error == ProviderError.UNSUPPORTED) {
            return Outcome.error(STATUS_UNSUPPORTED, "Health Connect does not support this operation.");
        }
        if (OP_WRITE.equals(operation)) {
            return Outcome.error(STATUS_FAILED, "The health record could not be written.");
        }
        return Outcome.error(STATUS_FAILED, "Health Connect records could not be read.");
    }

    /**
     * Enforces single settlement and per-type permissions. Submitted writes
     * settle only when the provider answers.
     */
    static final class Coordinator {
        private static final class ActiveTask {
            final Consumer<Outcome> callback;
            final Runnable onSettled;
            boolean awaitingPermission;
            boolean submittedWrite;
            boolean settled;

            ActiveTask(Consumer<Outcome> callback, Runnable onSettled) {
                this.callback = callback;
                this.onSettled = onSettled;
            }
        }

        private final Provider provider;
        private ActiveTask active;
        private boolean disposed;

        Coordinator(Provider provider) {
            this.provider = provider;
        }

        boolean isAwaitingPermission() {
            synchronized (this) {
                return active != null && !active.settled && active.awaitingPermission;
            }
        }

        void perform(Request request, boolean admittedAction, Consumer<Outcome> callback, Runnable onSettled) {
            if (OP_AUTHORIZE.equals(request.operation) && !admittedAction) {
                deliver(new ActiveTask(callback, onSettled),
                    Outcome.error(STATUS_CANCELLED, "Health Connect authorization requires a foreground user action."));
                return;
            }
            ActiveTask previous = null;
            ActiveTask task = new ActiveTask(callback, onSettled);
            Outcome rejected = null;
            synchronized (this) {
                if (disposed) {
                    rejected = Outcome.error(STATUS_CANCELLED, "Health service is disposed.");
                } else if (active != null && active.submittedWrite) {
                    rejected = Outcome.error(STATUS_FAILED, "A health write is still pending.");
                } else {
                    if (active != null && !active.settled) {
                        previous = active;
                        previous.settled = true;
                    }
                    active = task;
                }
            }
            if (rejected != null) {
                deliver(task, rejected);
                return;
            }
            if (previous != null) {
                deliver(previous, Outcome.error(STATUS_CANCELLED, "Superseded by a newer health operation."));
            }
            if (provider == null || provider.sdkInt() < MIN_API_LEVEL) {
                settle(task, Outcome.error(STATUS_UNSUPPORTED, "Health Connect requires Android 14 or newer."));
                return;
            }
            if (!provider.hasHealthConnectService()) {
                settle(task, Outcome.error(STATUS_UNSUPPORTED, "Health Connect is unavailable on this device."));
                return;
            }
            switch (request.operation) {
                case OP_STATUS:
                    performStatus(task, request.scopes);
                    return;
                case OP_AUTHORIZE:
                    performAuthorize(task, request.scopes);
                    return;
                case OP_READ:
                    performRead(task, request.readQuery);
                    return;
                case OP_WRITE:
                    performWrite(task, request.writeSpec);
                    return;
                default:
                    settle(task, Outcome.error(STATUS_FAILED, "Unsupported health operation."));
            }
        }

        private void performStatus(ActiveTask task, List<Scope> scopes) {
            List<PermissionStatus> statuses = new ArrayList<>(scopes.size());
            for (Scope scope : scopes) {
                String permission = androidPermission(scope.type, scope.access);
                String state;
                if (!provider.isPermissionDeclared(permission)) {
                    state = STATE_UNAVAILABLE;
                } else if (provider.hasPermission(permission)) {
                    state = STATE_GRANTED;
                } else {
                    state = STATE_DENIED;
                }
                statuses.add(new PermissionStatus(scope.type, scope.access, state));
            }
            settle(task, Outcome.completedPermissions(OP_STATUS, statuses));
        }

        private void performAuthorize(ActiveTask task, List<Scope> scopes) {
            List<String> missing = new ArrayList<>();
            for (Scope scope : scopes) {
                String permission = androidPermission(scope.type, scope.access);
                if (provider.isPermissionDeclared(permission) && !provider.hasPermission(permission)) {
                    missing.add(permission);
                }
            }
            if (missing.isEmpty()) {
                List<PermissionStatus> statuses = new ArrayList<>(scopes.size());
                for (Scope scope : scopes) {
                    String permission = androidPermission(scope.type, scope.access);
                    String state = provider.isPermissionDeclared(permission) ? STATE_GRANTED : STATE_UNAVAILABLE;
                    statuses.add(new PermissionStatus(scope.type, scope.access, state));
                }
                settle(task, Outcome.completedPermissions(OP_AUTHORIZE, statuses));
                return;
            }
            synchronized (this) {
                if (!isCurrentLocked(task)) return;
                task.awaitingPermission = true;
            }
            provider.requestPermissions(missing.toArray(new String[0]), grants -> {
                Map<String, Boolean> safeGrants = grants == null ? Collections.emptyMap() : grants;
                List<PermissionStatus> statuses = new ArrayList<>(scopes.size());
                for (Scope scope : scopes) {
                    String permission = androidPermission(scope.type, scope.access);
                    String state;
                    if (!provider.isPermissionDeclared(permission)) {
                        state = STATE_UNAVAILABLE;
                    } else if (Boolean.TRUE.equals(safeGrants.get(permission)) || provider.hasPermission(permission)) {
                        state = STATE_GRANTED;
                    } else {
                        state = STATE_DENIED;
                    }
                    statuses.add(new PermissionStatus(scope.type, scope.access, state));
                }
                settle(task, Outcome.completedPermissions(OP_AUTHORIZE, statuses));
            });
        }

        private void performRead(ActiveTask task, ReadQuery query) {
            String permission = androidPermission(query.type, ACCESS_READ);
            if (!provider.isPermissionDeclared(permission)) {
                settle(task, Outcome.error(STATUS_UNSUPPORTED, "The requested health read permission is not declared."));
                return;
            }
            if (!provider.hasPermission(permission)) {
                settle(task, Outcome.error(STATUS_DENIED, "Health Connect read permission is required."));
                return;
            }
            provider.readRecords(
                query,
                () -> {
                    synchronized (this) {
                        return isCurrentLocked(task);
                    }
                },
                rawRecords -> settle(task, Outcome.completedRead(normalizeRecords(query, rawRecords))),
                err -> settle(task, mapProviderError(err, OP_READ))
            );
        }

        private void performWrite(ActiveTask task, WriteSpec spec) {
            String permission = androidPermission(spec.type, ACCESS_WRITE);
            if (!provider.isPermissionDeclared(permission)) {
                settle(task, Outcome.error(STATUS_UNSUPPORTED, "The requested health write permission is not declared."));
                return;
            }
            if (!provider.hasPermission(permission)) {
                settle(task, Outcome.error(STATUS_DENIED, "Health Connect write permission is required."));
                return;
            }
            synchronized (this) {
                if (!isCurrentLocked(task)) return;
                task.submittedWrite = true;
            }
            provider.writeRecord(
                spec,
                rawId -> {
                    if (rawId == null || rawId.isEmpty()) {
                        settle(task, Outcome.error(STATUS_FAILED, "Health Connect did not return a record identifier."));
                        return;
                    }
                    String opaqueId = sanitizeOpaqueId(rawId, null);
                    if (opaqueId == null) {
                        settle(task, Outcome.error(STATUS_FAILED, "Health Connect returned an invalid record identifier."));
                        return;
                    }
                    settle(task, Outcome.completedWrite(opaqueId));
                },
                err -> settle(task, mapProviderError(err, OP_WRITE))
            );
        }

        /** Cancels reads on pause. Permission dialogs and submitted writes stay pending. */
        void onPause() {
            ActiveTask cancelled = null;
            synchronized (this) {
                if (active != null && !active.settled && !active.awaitingPermission && !active.submittedWrite) {
                    cancelled = active;
                    active.settled = true;
                    active = null;
                }
            }
            if (cancelled != null) {
                deliver(cancelled, Outcome.error(STATUS_CANCELLED, "Health operation cancelled while paused."));
            }
        }

        /** Cancels work that can still be abandoned when the hosting owner is lost. */
        void onOwnerLost() {
            cancelActive("Health operation cancelled.");
        }

        /** Cancels abandonable work and prevents future operations on this coordinator. */
        void dispose() {
            ActiveTask cancelled = null;
            synchronized (this) {
                disposed = true;
                if (active != null && !active.settled && !active.submittedWrite) {
                    cancelled = active;
                    active.settled = true;
                    active = null;
                }
            }
            if (cancelled != null) {
                deliver(cancelled, Outcome.error(STATUS_CANCELLED, "Health service disposed."));
            }
        }

        private void cancelActive(String message) {
            ActiveTask cancelled = null;
            synchronized (this) {
                if (active != null && !active.settled && !active.submittedWrite) {
                    cancelled = active;
                    active.settled = true;
                    active = null;
                }
            }
            if (cancelled != null) {
                deliver(cancelled, Outcome.error(STATUS_CANCELLED, message));
            }
        }

        private boolean isCurrentLocked(ActiveTask task) {
            return !disposed && active == task && !task.settled;
        }

        private void settle(ActiveTask task, Outcome outcome) {
            boolean shouldDeliver;
            synchronized (this) {
                shouldDeliver = active == task && !task.settled;
                if (shouldDeliver) {
                    task.settled = true;
                    active = null;
                }
            }
            if (shouldDeliver) {
                deliver(task, outcome);
            }
        }

        private static void deliver(ActiveTask task, Outcome outcome) {
            if (task.onSettled != null) {
                task.onSettled.run();
            }
            task.callback.accept(outcome);
        }
    }

    private HealthConnectPolicy() {}
}
