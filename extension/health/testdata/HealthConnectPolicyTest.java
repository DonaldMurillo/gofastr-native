package dev.gofastr.nativeui;

import java.time.Instant;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

/**
 * JVM fixture exercising unmodified HealthConnectPolicy.java across discovery,
 * per-type authorization, read/write bounds, permission revocation, API < 34
 * refusal, opaque ID sanitization, and single-settlement lifecycle cleanup.
 */
public final class HealthConnectPolicyTest {
    private static final class FakeProvider implements HealthConnectPolicy.Provider {
        int sdk = 34;
        boolean serviceAvailable = true;
        final Set<String> declared = new HashSet<>(Arrays.asList(
            HealthConnectPolicy.PERM_READ_STEPS,
            HealthConnectPolicy.PERM_WRITE_STEPS,
            HealthConnectPolicy.PERM_READ_HEART_RATE,
            HealthConnectPolicy.PERM_WRITE_HEART_RATE,
            HealthConnectPolicy.PERM_READ_WEIGHT,
            HealthConnectPolicy.PERM_WRITE_WEIGHT,
            HealthConnectPolicy.PERM_READ_SLEEP,
            HealthConnectPolicy.PERM_WRITE_SLEEP
        ));
        final Set<String> granted = new HashSet<>();

        int permissionChecks;
        int permissionRequests;
        String[] lastRequestedPermissions;
        Consumer<Map<String, Boolean>> pendingPermissionCallback;

        int readCalls;
        HealthConnectPolicy.ReadQuery lastReadQuery;
        BooleanSupplier isReadActive;
        Consumer<List<HealthConnectPolicy.Record>> pendingReadSuccess;
        Consumer<HealthConnectPolicy.ProviderError> pendingReadError;

        int writeCalls;
        HealthConnectPolicy.WriteSpec lastWriteSpec;
        Consumer<String> pendingWriteSuccess;
        Consumer<HealthConnectPolicy.ProviderError> pendingWriteError;

        @Override public int sdkInt() { return sdk; }
        @Override public boolean hasHealthConnectService() { return serviceAvailable; }
        @Override public boolean isPermissionDeclared(String permission) { return declared.contains(permission); }
        @Override public boolean hasPermission(String permission) {
            permissionChecks++;
            return granted.contains(permission);
        }
        @Override public void requestPermissions(String[] permissions, Consumer<Map<String, Boolean>> callback) {
            permissionRequests++;
            lastRequestedPermissions = permissions;
            pendingPermissionCallback = callback;
        }
        @Override public void readRecords(
            HealthConnectPolicy.ReadQuery query,
            BooleanSupplier isActive,
            Consumer<List<HealthConnectPolicy.Record>> onSuccess,
            Consumer<HealthConnectPolicy.ProviderError> onError
        ) {
            readCalls++;
            lastReadQuery = query;
            isReadActive = isActive;
            pendingReadSuccess = onSuccess;
            pendingReadError = onError;
        }
        @Override public void writeRecord(
            HealthConnectPolicy.WriteSpec spec,
            Consumer<String> onSuccess,
            Consumer<HealthConnectPolicy.ProviderError> onError
        ) {
            writeCalls++;
            lastWriteSpec = spec;
            pendingWriteSuccess = onSuccess;
            pendingWriteError = onError;
        }
    }

    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    private static void expectIllegal(Runnable run, String message) {
        try {
            run.run();
        } catch (IllegalArgumentException expected) {
            return;
        }
        throw new AssertionError("expected IllegalArgumentException: " + message);
    }

    private static void testCapabilityDiscoveryAndApiGuard() {
        FakeProvider provider = new FakeProvider();
        check("available".equals(HealthConnectPolicy.capabilityState(provider)), "API 34 with service must be available");
        check(HealthConnectPolicy.supportedOperations(provider).equals(
            Arrays.asList("status", "authorize", "read", "write")), "supported operations mismatch");
        check(provider.permissionChecks == 0 && provider.permissionRequests == 0,
            "capability discovery must never check or request permissions");

        provider.serviceAvailable = false;
        check("unavailable".equals(HealthConnectPolicy.capabilityState(provider)), "missing service must be unavailable");
        check(HealthConnectPolicy.supportedOperations(provider).isEmpty(), "unavailable must report no operations");

        provider.serviceAvailable = true;
        provider.sdk = 33;
        check("unavailable".equals(HealthConnectPolicy.capabilityState(provider)), "API < 34 must be unavailable");
        check(HealthConnectPolicy.supportedOperations(provider).isEmpty(), "API < 34 must report no operations");

        List<HealthConnectPolicy.Outcome> outcomes = new ArrayList<>();
        int[] teardowns = {0};
        HealthConnectPolicy.Coordinator coordinator = new HealthConnectPolicy.Coordinator(provider);
        coordinator.perform(
            HealthConnectPolicy.Request.status(Collections.singletonList(
                new HealthConnectPolicy.Scope("steps", "read"))),
            true,
            outcomes::add,
            () -> teardowns[0]++
        );
        check(outcomes.size() == 1 && "unsupported".equals(outcomes.get(0).status), "API 33 must settle unsupported");
        check(teardowns[0] == 1, "teardown must run once");
        check(provider.permissionChecks == 0 && provider.permissionRequests == 0, "API 33 must not touch permissions");
    }

    private static void testScopePermissionMappingAndValidation() {
        check(HealthConnectPolicy.PERM_READ_STEPS.equals(HealthConnectPolicy.androidPermission("steps", "read")), "steps read");
        check(HealthConnectPolicy.PERM_WRITE_STEPS.equals(HealthConnectPolicy.androidPermission("steps", "write")), "steps write");
        check(HealthConnectPolicy.PERM_READ_HEART_RATE.equals(HealthConnectPolicy.androidPermission("heart-rate", "read")), "hr read");
        check(HealthConnectPolicy.PERM_WRITE_HEART_RATE.equals(HealthConnectPolicy.androidPermission("heart-rate", "write")), "hr write");
        check(HealthConnectPolicy.PERM_READ_WEIGHT.equals(HealthConnectPolicy.androidPermission("weight", "read")), "weight read");
        check(HealthConnectPolicy.PERM_WRITE_WEIGHT.equals(HealthConnectPolicy.androidPermission("weight", "write")), "weight write");
        check(HealthConnectPolicy.PERM_READ_SLEEP.equals(HealthConnectPolicy.androidPermission("sleep", "read")), "sleep read");
        check(HealthConnectPolicy.PERM_WRITE_SLEEP.equals(HealthConnectPolicy.androidPermission("sleep", "write")), "sleep write");
        check(HealthConnectPolicy.androidPermission("glucose", "read") == null, "unknown type");
        check(HealthConnectPolicy.androidPermission("steps", "delete") == null, "unknown access");

        expectIllegal(() -> HealthConnectPolicy.validateScopes(Collections.emptyList()), "empty scopes");
        expectIllegal(() -> HealthConnectPolicy.validateScopes(Arrays.asList(
            new HealthConnectPolicy.Scope("steps", "read"),
            new HealthConnectPolicy.Scope("steps", "read")
        )), "duplicate scopes");

        expectIllegal(() -> HealthConnectPolicy.Request.read("steps", "2026-04-01T00:00:00Z", "2026-04-01T00:00:00Z", 10), "equal times");
        expectIllegal(() -> HealthConnectPolicy.Request.read("steps", "2026-03-01T00:00:00Z", "2026-04-01T00:00:01Z", 10), ">31d window");
        expectIllegal(() -> HealthConnectPolicy.Request.read("steps", "2026-04-01T00:00:00Z", "2026-04-02T00:00:00Z", 0), "maxRecords 0");
        expectIllegal(() -> HealthConnectPolicy.Request.read("steps", "2026-04-01T00:00:00Z", "2026-04-02T00:00:00Z", 65), "maxRecords 65");

        expectIllegal(() -> HealthConnectPolicy.Request.write("steps", "2026-04-01T08:00:00Z", "2026-04-01T09:00:00Z", 12.5, "count"), "fractional steps");
        expectIllegal(() -> HealthConnectPolicy.Request.write("steps", "2026-04-01T08:00:00Z", "2026-04-01T09:00:00Z", 100, "bpm"), "unit mismatch");
        expectIllegal(() -> HealthConnectPolicy.Request.write("weight", "2026-04-01T08:00:00Z", "2026-04-01T08:00:00Z", Double.NaN, "kg"), "NaN value");
        expectIllegal(() -> HealthConnectPolicy.Request.write("weight", "2026-04-01T08:00:00Z", "2026-04-01T08:00:00Z", -1.0, "kg"), "negative value");
        expectIllegal(() -> HealthConnectPolicy.Request.write("heart-rate", "2026-04-01T08:00:00Z", "2026-04-01T08:00:00Z", 350.0, "bpm"), "hr > 300");
        expectIllegal(() -> HealthConnectPolicy.Request.write("sleep", "2026-04-01T00:00:00Z", "2026-04-01T01:00:00Z", 400.0, "min"), "sleep duration mismatch");
    }

    private static void testStatusAndAuthorize() {
        FakeProvider provider = new FakeProvider();
        provider.granted.add(HealthConnectPolicy.PERM_READ_STEPS);
        provider.declared.remove(HealthConnectPolicy.PERM_WRITE_SLEEP);

        HealthConnectPolicy.Coordinator coordinator = new HealthConnectPolicy.Coordinator(provider);
        List<HealthConnectPolicy.Scope> scopes = Arrays.asList(
            new HealthConnectPolicy.Scope("steps", "read"),
            new HealthConnectPolicy.Scope("heart-rate", "read"),
            new HealthConnectPolicy.Scope("sleep", "write")
        );

        List<HealthConnectPolicy.Outcome> statusOut = new ArrayList<>();
        coordinator.perform(HealthConnectPolicy.Request.status(scopes), false, statusOut::add, null);
        check(provider.permissionRequests == 0, "status must never prompt");
        check(statusOut.size() == 1 && "completed".equals(statusOut.get(0).status), "status completed");
        check("granted".equals(statusOut.get(0).permissions.get(0).state), "steps/read granted");
        check("denied".equals(statusOut.get(0).permissions.get(1).state), "heart-rate/read denied");
        check("unavailable".equals(statusOut.get(0).permissions.get(2).state), "sleep/write unavailable");

        List<HealthConnectPolicy.Outcome> staleAuth = new ArrayList<>();
        coordinator.perform(HealthConnectPolicy.Request.authorize(scopes), false, staleAuth::add, null);
        check(staleAuth.size() == 1 && "cancelled".equals(staleAuth.get(0).status),
            "authorize without a current foreground action must settle as cancelled");
        check(provider.permissionRequests == 0, "a stale or non-action request must never prompt");

        // Authorize must request ONLY the missing declared permission (heart-rate/read).
        List<HealthConnectPolicy.Outcome> authOut = new ArrayList<>();
        coordinator.perform(HealthConnectPolicy.Request.authorize(scopes), true, authOut::add, null);
        check(provider.permissionRequests == 1, "authorize must request missing permissions");
        check(provider.lastRequestedPermissions.length == 1
            && HealthConnectPolicy.PERM_READ_HEART_RATE.equals(provider.lastRequestedPermissions[0]),
            "authorize must only request missing declared permissions");

        // Pause while permission dialog is showing must NOT cancel authorize.
        coordinator.onPause();
        check(authOut.isEmpty() && coordinator.isAwaitingPermission(), "pause must keep permission prompt alive");

        provider.granted.add(HealthConnectPolicy.PERM_READ_HEART_RATE);
        Map<String, Boolean> grants = new HashMap<>();
        grants.put(HealthConnectPolicy.PERM_READ_HEART_RATE, Boolean.TRUE);
        provider.pendingPermissionCallback.accept(grants);
        // Second callback must be ignored (single settlement).
        provider.pendingPermissionCallback.accept(Collections.emptyMap());
        check(authOut.size() == 1 && "completed".equals(authOut.get(0).status), "authorize settled once");
        check("granted".equals(authOut.get(0).permissions.get(0).state), "steps granted");
        check("granted".equals(authOut.get(0).permissions.get(1).state), "heart-rate granted");
        check("unavailable".equals(authOut.get(0).permissions.get(2).state), "sleep unavailable");

        // Authorize when already granted must not prompt again.
        List<HealthConnectPolicy.Outcome> alreadyGranted = new ArrayList<>();
        coordinator.perform(
            HealthConnectPolicy.Request.authorize(Collections.singletonList(
                new HealthConnectPolicy.Scope("steps", "read"))),
            true,
            alreadyGranted::add,
            null
        );
        check(provider.permissionRequests == 1, "already-granted authorize must not prompt");
        check(alreadyGranted.size() == 1 && "granted".equals(alreadyGranted.get(0).permissions.get(0).state), "granted");
    }

    private static void testReadAndWritePermissionsAndBounds() {
        FakeProvider provider = new FakeProvider();
        HealthConnectPolicy.Coordinator coordinator = new HealthConnectPolicy.Coordinator(provider);

        // Read without permission -> denied, never prompts or calls readRecords.
        List<HealthConnectPolicy.Outcome> deniedRead = new ArrayList<>();
        coordinator.perform(
            HealthConnectPolicy.Request.read("steps", "2026-04-01T00:00:00Z", "2026-04-02T00:00:00Z", 64),
            true,
            deniedRead::add,
            null
        );
        check(deniedRead.size() == 1 && "denied".equals(deniedRead.get(0).status), "ungranted read denied");
        check(provider.readCalls == 0 && provider.permissionRequests == 0, "no provider read or prompt when denied");

        // Grant steps/read and verify cap at 64 + bad-record filtering + opaque ID sanitization.
        provider.granted.add(HealthConnectPolicy.PERM_READ_STEPS);
        List<HealthConnectPolicy.Outcome> readOut = new ArrayList<>();
        coordinator.perform(
            HealthConnectPolicy.Request.read("steps", "2026-04-01T00:00:00Z", "2026-04-02T00:00:00Z", 64),
            true,
            readOut::add,
            null
        );
        check(provider.readCalls == 1, "read invoked");
        List<HealthConnectPolicy.Record> raw = new ArrayList<>();
        Instant base = Instant.parse("2026-04-01T00:00:00Z");
        // Invalid records that must be filtered out:
        raw.add(new HealthConnectPolicy.Record("bad-neg", "steps", base, base.plusSeconds(60), -5.0, "count"));
        raw.add(new HealthConnectPolicy.Record("bad-nan", "steps", base, base.plusSeconds(60), Double.NaN, "count"));
        raw.add(new HealthConnectPolicy.Record("bad-unit", "steps", base, base.plusSeconds(60), 10.0, "bpm"));
        raw.add(new HealthConnectPolicy.Record("bad-type", "weight", base, base.plusSeconds(60), 70.0, "kg"));
        // Path-like raw ID must be hashed into opaque token:
        raw.add(new HealthConnectPolicy.Record("/data/user/0/secret", "steps", base, base.plusSeconds(60), 100.0, "count"));
        for (int i = 0; i < 80; i++) {
            raw.add(new HealthConnectPolicy.Record("rec-" + i, "steps", base.plusSeconds(i * 60L), base.plusSeconds((i + 1) * 60L), 10.0 + i, "count"));
        }
        provider.pendingReadSuccess.accept(raw);
        // Late error after success must be ignored.
        provider.pendingReadError.accept(HealthConnectPolicy.ProviderError.FAILED);
        check(readOut.size() == 1 && "completed".equals(readOut.get(0).status), "read settled once");
        check(readOut.get(0).records.size() == 64, "records capped at 64, got " + readOut.get(0).records.size());
        String sanitized = readOut.get(0).records.get(0).id;
        check(sanitized.startsWith("hc-") && HealthConnectPolicy.isValidOpaqueId(sanitized),
            "unsafe OS ID must be sanitized: " + sanitized);

        // Revoked permission before next read -> denied.
        provider.granted.remove(HealthConnectPolicy.PERM_READ_STEPS);
        List<HealthConnectPolicy.Outcome> revoked = new ArrayList<>();
        coordinator.perform(
            HealthConnectPolicy.Request.read("steps", "2026-04-01T00:00:00Z", "2026-04-02T00:00:00Z", 5),
            true,
            revoked::add,
            null
        );
        check(revoked.size() == 1 && "denied".equals(revoked.get(0).status), "revoked read denied");

        // Write without permission -> denied.
        List<HealthConnectPolicy.Outcome> deniedWrite = new ArrayList<>();
        coordinator.perform(
            HealthConnectPolicy.Request.write("weight", "2026-04-01T08:00:00Z", "2026-04-01T08:00:00Z", 72.5, "kg"),
            true,
            deniedWrite::add,
            null
        );
        check(deniedWrite.size() == 1 && "denied".equals(deniedWrite.get(0).status), "ungranted write denied");

        // Grant write and verify completion + single settlement.
        provider.granted.add(HealthConnectPolicy.PERM_WRITE_WEIGHT);
        List<HealthConnectPolicy.Outcome> writeOut = new ArrayList<>();
        coordinator.perform(
            HealthConnectPolicy.Request.write("weight", "2026-04-01T08:00:00Z", "2026-04-01T08:00:00Z", 72.5, "kg"),
            true,
            writeOut::add,
            null
        );
        check(provider.writeCalls == 1, "write invoked");
        provider.pendingWriteSuccess.accept("550e8400-e29b-41d4-a716-446655440000");
        provider.pendingWriteSuccess.accept("duplicate-ignored");
        check(writeOut.size() == 1 && "completed".equals(writeOut.get(0).status)
            && writeOut.get(0).written && "550e8400-e29b-41d4-a716-446655440000".equals(writeOut.get(0).recordId),
            "write completed once with opaque ID");

        // Security error from provider maps to denied without leaking exception text.
        List<HealthConnectPolicy.Outcome> secErr = new ArrayList<>();
        coordinator.perform(
            HealthConnectPolicy.Request.write("weight", "2026-04-01T08:00:00Z", "2026-04-01T08:00:00Z", 72.5, "kg"),
            true,
            secErr::add,
            null
        );
        provider.pendingWriteError.accept(HealthConnectPolicy.ProviderError.SECURITY);
        check(secErr.size() == 1 && "denied".equals(secErr.get(0).status), "security error mapped to denied");
    }

    private static void testLifecycleCancellationAndDispose() {
        FakeProvider provider = new FakeProvider();
        provider.granted.add(HealthConnectPolicy.PERM_READ_STEPS);
        HealthConnectPolicy.Coordinator coordinator = new HealthConnectPolicy.Coordinator(provider);

        // Pause cancels in-flight read and fences late async result.
        List<HealthConnectPolicy.Outcome> pausedRead = new ArrayList<>();
        int[] teardowns = {0};
        coordinator.perform(
            HealthConnectPolicy.Request.read("steps", "2026-04-01T00:00:00Z", "2026-04-02T00:00:00Z", 10),
            true,
            pausedRead::add,
            () -> teardowns[0]++
        );
        check(provider.isReadActive.getAsBoolean(), "pending read must accept provider callbacks");
        coordinator.onPause();
        check(!provider.isReadActive.getAsBoolean(), "paused read must stop accepting provider callbacks");
        provider.pendingReadSuccess.accept(Collections.emptyList());
        check(pausedRead.size() == 1 && "cancelled".equals(pausedRead.get(0).status), "pause cancelled read once");
        check(teardowns[0] == 1, "teardown ran once on pause");

        // Owner loss cancels in-flight authorize permission prompt and fences late callback.
        List<HealthConnectPolicy.Outcome> lostAuth = new ArrayList<>();
        coordinator.perform(
            HealthConnectPolicy.Request.authorize(Collections.singletonList(
                new HealthConnectPolicy.Scope("weight", "read"))),
            true,
            lostAuth::add,
            () -> teardowns[0]++
        );
        coordinator.onOwnerLost();
        provider.pendingPermissionCallback.accept(Collections.singletonMap(HealthConnectPolicy.PERM_READ_WEIGHT, Boolean.TRUE));
        check(lostAuth.size() == 1 && "cancelled".equals(lostAuth.get(0).status), "owner loss cancelled authorize");
        check(teardowns[0] == 2, "teardown ran once on owner loss");

        // Dispose cancels active work and refuses subsequent work cleanly.
        List<HealthConnectPolicy.Outcome> disposedRead = new ArrayList<>();
        coordinator.perform(
            HealthConnectPolicy.Request.read("steps", "2026-04-01T00:00:00Z", "2026-04-02T00:00:00Z", 10),
            true,
            disposedRead::add,
            () -> teardowns[0]++
        );
        coordinator.dispose();
        provider.pendingReadSuccess.accept(Collections.emptyList());
        check(disposedRead.size() == 1 && "cancelled".equals(disposedRead.get(0).status), "dispose cancelled read");

        List<HealthConnectPolicy.Outcome> afterDispose = new ArrayList<>();
        coordinator.perform(
            HealthConnectPolicy.Request.status(Collections.singletonList(
                new HealthConnectPolicy.Scope("steps", "read"))),
            true,
            afterDispose::add,
            () -> teardowns[0]++
        );
        check(afterDispose.size() == 1 && "cancelled".equals(afterDispose.get(0).status), "post-dispose settled cancelled");
        check(teardowns[0] == 4, "teardown ran for every settled task");
    }

    private static void testSubmittedWriteSurvivesPause() {
        FakeProvider provider = new FakeProvider();
        provider.granted.add(HealthConnectPolicy.PERM_WRITE_WEIGHT);
        HealthConnectPolicy.Coordinator coordinator = new HealthConnectPolicy.Coordinator(provider);
        List<HealthConnectPolicy.Outcome> outcomes = new ArrayList<>();
        int[] teardowns = {0};
        coordinator.perform(
            HealthConnectPolicy.Request.write("weight", "2026-04-01T08:00:00Z", "2026-04-01T09:00:00+01:00", 72.5, "kg"),
            true,
            outcomes::add, () -> teardowns[0]++);
        check(provider.writeCalls == 1, "write must reach the provider");
        check(provider.lastWriteSpec.startTime.equals(provider.lastWriteSpec.endTime)
            && provider.lastWriteSpec.value == 72.5, "weight must reach the provider as a point in time");
        coordinator.onPause();
        check(outcomes.isEmpty() && teardowns[0] == 0, "submitted write must stay pending across pause");
        coordinator.onOwnerLost();
        check(outcomes.isEmpty(), "owner loss must not fabricate a cancellation for a submitted write");
        provider.pendingWriteSuccess.accept("inserted");
        provider.pendingWriteError.accept(HealthConnectPolicy.ProviderError.FAILED);
        check(outcomes.size() == 1 && teardowns[0] == 1, "write must settle and clean up once");
        check(outcomes.get(0).written && "inserted".equals(outcomes.get(0).recordId),
            "successful insert must settle as written after pause");
    }

    private static void testHeartRateSampleWindow() {
        Instant start = Instant.parse("2026-04-01T08:00:00Z");
        Instant end = start.plusSeconds(3600);
        HealthConnectPolicy.ReadQuery query = HealthConnectPolicy.validateRead("heart-rate",
            start.toString(), end.toString(), 2);
        // The samples belong to an interval that extends past the end of the query.
        List<HealthConnectPolicy.Record> samples = Arrays.asList(
            heartRateSample("before", start.minusSeconds(1)),
            heartRateSample("after", end.plusSeconds(1)),
            heartRateSample("start", start),
            heartRateSample("end", end),
            heartRateSample("inside", end.minusNanos(1)));
        List<HealthConnectPolicy.Record> records = HealthConnectPolicy.normalizeRecords(query, samples);
        check(records.size() == 2 && "start".equals(records.get(0).id) && "inside".equals(records.get(1).id),
            "only samples in the half-open query may consume the record limit");
    }

    private static HealthConnectPolicy.Record heartRateSample(String id, Instant time) {
        return new HealthConnectPolicy.Record(id, "heart-rate", time, time, 72.0, "bpm");
    }

    private static void testWeightWriteMapping() {
        expectIllegal(() -> HealthConnectPolicy.Request.write(
            "weight", "2026-04-01T08:00:00Z", "2026-04-01T08:01:00Z", 72.5, "kg"), "weight interval");
    }

    private static void testHeartRateWriteMapping() {
        expectIllegal(() -> HealthConnectPolicy.Request.write(
            "heart-rate", "2026-04-01T08:00:00Z", "2026-04-01T08:01:00Z", 72.5, "bpm"), "fractional bpm");
        FakeProvider provider = new FakeProvider();
        provider.granted.add(HealthConnectPolicy.PERM_WRITE_HEART_RATE);
        HealthConnectPolicy.Coordinator coordinator = new HealthConnectPolicy.Coordinator(provider);
        HealthConnectPolicy.Request request = HealthConnectPolicy.Request.write(
            "heart-rate", "2026-04-01T08:00:00Z", "2026-04-01T08:01:00Z", 73, "bpm");
        coordinator.perform(request, true, outcome -> {}, null);
        check(provider.writeCalls == 1 && provider.lastWriteSpec.value == 73
            && provider.lastWriteSpec.endTime.equals(Instant.parse("2026-04-01T08:01:00Z")),
            "whole bpm and interval must reach the provider intact");
    }

    public static void main(String[] args) {
        if (args.length > 0) {
            for (String scenario : args) {
                switch (scenario) {
                    case "default": runDefault(); break;
                    case "write-pause": testSubmittedWriteSurvivesPause(); break;
                    case "sample-window": testHeartRateSampleWindow(); break;
                    case "weight-write": testWeightWriteMapping(); break;
                    case "heart-rate-write": testHeartRateWriteMapping(); break;
                    default: throw new IllegalArgumentException(scenario);
                }
            }
            return;
        }
        runDefault();
    }

    private static void runDefault() {
        testCapabilityDiscoveryAndApiGuard();
        testScopePermissionMappingAndValidation();
        testStatusAndAuthorize();
        testReadAndWritePermissionsAndBounds();
        testLifecycleCancellationAndDispose();
        System.out.println("HealthConnectPolicyTest: PASS");
    }
}
