package dev.gofastr.nativeui;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.content.ComponentName;
import android.content.Context;
import android.os.Handler;
import android.os.PersistableBundle;
import android.system.Os;
import android.util.Log;
import java.io.File;
import java.nio.file.Files;
import java.util.Arrays;
import java.util.List;
import java.util.Map;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;
import org.json.JSONObject;

public final class NamedBackgroundJobsFixture {
    private static final int SYNC = 0x40000100, UPLOAD = 0x40000200, REMOVED = 0x40000300;
    private static final Map<String, Integer> IDS = Map.of("sync", SYNC, "upload", UPLOAD);
    private static final Context HOST = new Context();

    public static void main(String[] args) throws Exception {
        schedulesAndConstraints();
        replacementAndRestart();
        cancellationDuringPreparation();
        retryAfterConstraintLoss();
        persistedProgressAndIndependence();
        failureErrorCodeSanitization();
        processRestartAndInterruptedReconciliation();
        simulatedDeviceRebootPersistence();
        failedStatusWritesPreserveHistory();
        workerReportsStorageFailures();
        interruptedScheduleReplacement();
        interruptedCancellation();
        cancellationBeforeSchedulerWrite();
        missingPersistedSchedule();
    }

    private static void schedulesAndConstraints() {
        JSONObject initialStatus = perform("status", "sync", null);
        JSONObject idle = state(initialStatus, "sync", false);
        check("idle".equals(idle.getString("phase")), "initial idle phase");

        JSONObject refresh = BackgroundJobs.perform(HOST, JSON.object("operation", "schedule", "intervalMinutes", 30L));
        check(refresh.getJSONObject("refresh").getBoolean("scheduled"), "legacy refresh schedule");
        JobInfo legacy = pending(BackgroundJobs.JOB_ID);
        check(legacy.persisted && legacy.interval == 30 * 60_000L, "legacy periodic job configuration");

        JSONObject syncState = state(schedule("sync", periodic(45)), "sync", true);
        check("scheduled".equals(syncState.getString("phase")) && syncState.optBoolean("persisted", false),
                "scheduled sync phase and persisted flag");
        JSONObject uploadState = state(schedule("upload", JSON.object("kind", "one-shot", "delayMinutes", 8,
                "network", "connected")), "upload", true);
        check("scheduled".equals(uploadState.getString("phase")) && uploadState.optBoolean("persisted", false),
                "scheduled upload phase and persisted flag");
        JobInfo sync = pending(SYNC), upload = pending(UPLOAD);
        check(sync.persisted && sync.interval == 45 * 60_000L &&
                sync.charging && sync.network == JobInfo.NETWORK_TYPE_UNMETERED, "periodic constraints");
        check(upload.persisted && upload.interval == 0 && upload.latency == 8 * 60_000L &&
                !upload.charging && upload.network == JobInfo.NETWORK_TYPE_ANY, "one-shot constraints");
        check(pending(BackgroundJobs.JOB_ID) == legacy, "named scheduling replaced legacy refresh");
        check(BackgroundJobs.perform(HOST, JSON.object("operation", "status")).getJSONObject("refresh")
                .getBoolean("scheduled"), "legacy status");

        int writes = Context.jobs.writes;
        for (JSONObject invalid : List.of(periodic(14), periodic(10081),
                JSON.object("kind", "periodic", "intervalMinutes", 15, "delayMinutes", 1),
                JSON.object("kind", "one-shot", "intervalMinutes", 15),
                JSON.object("kind", "one-shot", "delayMinutes", 1.5),
                JSON.object("kind", "one-shot", "network", "cellular"),
                JSON.object("kind", "one-shot", "requiresCharging", "true"))) {
            checkStatus(schedule("sync", invalid), "failed");
        }
        checkStatus(schedule("undeclared", periodic(15)), "failed");
        checkStatus(perform("cancel", "sync", periodic(15)), "failed");
        check(Context.jobs.writes == writes, "validation allowed scheduler mutations");

        Context.activity.restricted = true;
        JSONObject denied = schedule("sync", periodic(60));
        checkStatus(denied, "denied");
        check("restricted".equals(denied.getString("permission")), "restriction permission");
        state(perform("status", "sync", null), "sync", true);
        JSONObject cancelled = state(perform("cancel", "upload", null), "upload", false);
        check("cancelled".equals(cancelled.getString("phase")), "cancel phase");
        state(perform("cancel", "upload", null), "upload", false);
        check(pending(SYNC) == sync, "restriction or sibling cancel changed the periodic job");
        Context.activity.restricted = false;

        Context.jobs.reject = true;
        checkStatus(schedule("sync", periodic(60)), "failed");
        check(pending(SYNC) == sync, "failed reschedule changed the current schedule");
        Context.jobs.reject = false;
        JobInfo foreign = new JobInfo.Builder(UPLOAD, new ComponentName("fixture", "fixture.Other")).build();
        Context.jobs.schedule(foreign);
        checkStatus(schedule("upload", periodic(15)), "failed");
        checkStatus(perform("cancel", "upload", null), "failed");
        check(pending(UPLOAD) == foreign, "collision overwrote or cancelled another component");
        Context.jobs.cancel(UPLOAD);
        BackgroundJobs.perform(HOST, JSON.object("operation", "cancel"));
        check(pending(BackgroundJobs.JOB_ID) == null && pending(SYNC) == sync, "legacy cancel changed named work");
    }

    private static void replacementAndRestart() throws Exception {
        state(schedule("upload", oneShot()), "upload", true);
        JobInfo original = pending(UPLOAD);
        // Retain only the OS records when creating a new scheduler and service.
        List<JobInfo> persisted = Context.jobs.getAllPendingJobs();
        Context.jobs = new JobScheduler();
        for (JobInfo job : persisted) if (job.persisted) Context.jobs.schedule(job);
        Service service = new Service();
        state(perform("status", "sync", null), "sync", true);
        state(perform("status", "upload", null), "upload", true);

        JobParameters old = new JobParameters(original);
        check(service.onStartJob(old), "persisted one-shot did not start in new service");
        Delivery oldWork = service.take();
        await(oldWork.started, "old run entered Go");
        JobParameters periodic = new JobParameters(pending(SYNC));
        check(service.onStartJob(periodic), "periodic job did not start independently");
        Delivery periodicWork = service.take();
        await(periodicWork.started, "periodic run entered Go");
        check(service.starts.get() == 1, "overlapping jobs started Go twice");

        state(schedule("upload", oneShot()), "upload", true);
        JobParameters next = new JobParameters(pending(UPLOAD));
        check(!old.getExtras().getString("generation").equals(next.getExtras().getString("generation")),
                "reschedule reused generation");
        await(oldWork.cancelled, "replacement cancelled old run");
        check(!service.onStartJob(old) && !service.onStopJob(old), "stale OS callbacks accepted");
        check(service.onStartJob(next), "replacement could not queue");
        check(service.deliveries.poll(200, TimeUnit.MILLISECONDS) == null,
                "replacement started before the old worker exited");
        oldWork.release.countDown();
        Handler.drainOne();
        check(service.completions.isEmpty(), "stale worker finished the replacement");
        Delivery nextWork = service.take();
        await(nextWork.started, "replacement entered Go");
        check(nextWork.cancelled.getCount() == 1, "old cancellation leaked into replacement");
        nextWork.release.countDown();
        Handler.drainOne();
        check(service.completions.equals(List.of(next)), "replacement did not settle once");
        JSONObject finishedUpload = state(perform("status", "upload", null), "upload", false);
        check("succeeded".equals(finishedUpload.getString("phase")), "completed one-shot did not retain succeeded phase");
        check(finishedUpload.optInt("attemptCount", 0) >= 2, "attemptCount did not increment monotonically");
        check(finishedUpload.optLong("lastRunAtMillis", 0) > 0, "lastRunAtMillis was not recorded");
        check(service.stops.get() == 0, "Go stopped while the periodic job still ran");

        check(!service.onStopJob(periodic), "periodic constraint loss requested an early retry");
        await(periodicWork.cancelled, "periodic run cancelled");
        periodicWork.release.countDown();
        Handler.drainOne();
        check(service.completions.equals(List.of(next)) && service.stops.get() == 1, "stopped run settled or leaked its lease");
        JSONObject periodicAfterStop = state(perform("status", "sync", null), "sync", true);
        check("scheduled".equals(periodicAfterStop.getString("phase")), "preempted periodic job did not reconcile to scheduled");

        Context.jobs.schedule(new JobInfo.Builder(REMOVED, original.getService())
                .setExtras(original.getExtras()).setPersisted(true).setPeriodic(30 * 60_000L).build());
        check(!service.onStartJob(new JobParameters(pending(REMOVED))) && pending(REMOVED) == null,
                "obsolete job ID dispatched or stayed scheduled");
        checkStatus(NamedBackgroundJobs.perform(HOST, Map.of("sync", SYNC, "upload", UPLOAD, "removed", REMOVED),
                JSON.object("operation", "schedule", "name", "removed", "spec", periodic(30))), "completed");
        check(pending(REMOVED) != null, "fixture could not install removed declaration");
        state(schedule("upload", oneShot()), "upload", true);
        check(pending(REMOVED) == null, "scheduling did not prune a removed name");
    }

    private static void cancellationDuringPreparation() throws Exception {
        Service service = new Service();
        CountDownLatch preparing = new CountDownLatch(1);
        service.prepareGate = preparing;
        JobParameters old = new JobParameters(pending(UPLOAD));
        check(service.onStartJob(old), "one-shot did not start");
        Delivery oldWork = service.take();
        JSONObject cancelled = state(perform("cancel", "upload", null), "upload", false);
        check("cancelled".equals(cancelled.getString("phase")), "cancel during prep phase");
        check(!service.onStopJob(old), "cancelled one-shot asked to retry");
        preparing.countDown();
        await(oldWork.cancelled, "cancel before Go preparation was lost");
        Handler.drainOne();
        check(oldWork.started.getCount() == 1 && service.completions.isEmpty(),
                "cancelled run invoked its handler or settled");
        state(perform("status", "sync", null), "sync", true);
    }

    private static void retryAfterConstraintLoss() throws Exception {
        Service service = new Service();
        state(schedule("upload", oneShot()), "upload", true);
        int attemptsBefore = perform("status", "upload", null).getJSONObject("backgroundJob").optInt("attemptCount", 0);
        JobInfo job = pending(UPLOAD);
        JobParameters first = new JobParameters(job);
        check(service.onStartJob(first), "initial one-shot delivery");
        Delivery stopped = service.take();
        await(stopped.started, "initial delivery entered Go");
        check(service.onStopJob(new JobParameters(job)), "pending one-shot did not ask to retry");
        await(stopped.cancelled, "constraint loss did not cancel current execution");
        JobParameters retry = new JobParameters(job);
        check(service.onStartJob(retry), "retry could not queue");
        check(service.deliveries.poll(200, TimeUnit.MILLISECONDS) == null,
                "retry started before the stopped worker exited");
        stopped.release.countDown();
        Handler.drainOne();
        check(service.completions.isEmpty(), "stopped attempt settled the retry");
        Delivery retried = service.take();
        await(retried.started, "retry entered Go");
        retried.release.countDown();
        Handler.drainOne();
        check(service.completions.equals(List.of(retry)), "retry did not finish once");
        JSONObject afterRetry = state(perform("status", "upload", null), "upload", false);
        check("succeeded".equals(afterRetry.getString("phase")), "retried one-shot phase");
        check(afterRetry.optInt("attemptCount", 0) == attemptsBefore + 2, "retried attemptCount");
    }

    private static void persistedProgressAndIndependence() throws Exception {
        Context storeA = isolatedContext("progress-independence");
        Context.jobs = new JobScheduler();
        Context.bootPermission = true;

        state(perform(storeA, "schedule", "sync", periodic(30)), "sync", true);
        state(perform(storeA, "schedule", "upload", JSON.object("kind", "one-shot", "delayMinutes", 2,
                "network", "connected")), "upload", true);

        Service service = new Service(storeA.getFilesDir());
        JobParameters uploadParams = new JobParameters(pending(UPLOAD));
        check(service.onStartJob(uploadParams), "upload did not start for progress test");
        Delivery uploadWork = service.take();
        await(uploadWork.started, "upload entered Go");

        // Emit valid progress and verify persistence to disk and status readback.
        uploadWork.emitProgress(2, 5, "Uploading café");
        // Invalid progress updates must be rejected without clobbering stored progress.
        uploadWork.emitProgress(-1, 5, "Negative");
        uploadWork.emitProgress(6, 5, "Exceeds total");
        uploadWork.emitProgress(3, 5, "bad\ncontrol");
        uploadWork.emitProgress(3, 5, "x".repeat(129));

        JSONObject runningUpload = state(perform(storeA, "status", "upload", null), "upload", true);
        check("running".equals(runningUpload.getString("phase")), "upload running phase");
        JSONObject progress = runningUpload.getJSONObject("progress");
        check(progress.getLong("completed") == 2 && progress.getLong("total") == 5
                && "Uploading café".equals(progress.getString("label")), "persisted progress mismatch");

        // Verify persisted JSON file exists on disk under app-private filesDir.
        File uploadFile = new File(new File(storeA.getFilesDir(), "gofastr-jobs"), "upload.json");
        check(uploadFile.isFile() && uploadFile.length() > 0, "upload status file was not written");

        // Independently rescheduling sync must NOT disturb upload's schedule, phase, or progress!
        state(perform(storeA, "schedule", "sync", periodic(60)), "sync", true);
        JSONObject uploadAfterSyncReschedule = state(perform(storeA, "status", "upload", null), "upload", true);
        check("running".equals(uploadAfterSyncReschedule.getString("phase")), "sync reschedule disturbed upload phase");
        check(uploadAfterSyncReschedule.getJSONObject("progress").getLong("completed") == 2,
                "sync reschedule disturbed upload progress");

        // Final progress before completion is retained after one-shot finishes.
        uploadWork.emitProgress(5, 5, "Uploaded");
        uploadWork.release.countDown();
        Handler.drainOne();
        JSONObject doneUpload = state(perform(storeA, "status", "upload", null), "upload", false);
        check("succeeded".equals(doneUpload.getString("phase")), "upload succeeded phase");
        JSONObject finalProgress = doneUpload.getJSONObject("progress");
        check(finalProgress.getLong("completed") == 5 && finalProgress.getLong("total") == 5
                && "Uploaded".equals(finalProgress.getString("label")), "final progress lost on completion");

        // Indeterminate progress (total == 0) is accepted, and cancelling upload leaves sync intact.
        state(perform(storeA, "schedule", "upload", oneShot()), "upload", true);
        JSONObject rescheduledUpload = state(perform(storeA, "status", "upload", null), "upload", true);
        check("scheduled".equals(rescheduledUpload.getString("phase")) && !rescheduledUpload.has("progress"),
                "reschedule did not clear stale progress");
        check(rescheduledUpload.optInt("attemptCount", 0) == 1, "reschedule reset attemptCount");

        JobParameters secondParams = new JobParameters(pending(UPLOAD));
        check(service.onStartJob(secondParams), "second upload did not start");
        Delivery secondWork = service.take();
        await(secondWork.started, "second upload entered Go");
        secondWork.emitProgress(7, 0, "Working");
        JSONObject indeterminate = perform(storeA, "status", "upload", null).getJSONObject("backgroundJob").getJSONObject("progress");
        check(indeterminate.getLong("completed") == 7 && indeterminate.getLong("total") == 0
                && "Working".equals(indeterminate.getString("label")), "indeterminate progress mismatch");

        // Cancel upload: phase=cancelled, scheduled=false, in-flight progress cleared, sync untouched.
        JSONObject cancelledUpload = state(perform(storeA, "cancel", "upload", null), "upload", false);
        check("cancelled".equals(cancelledUpload.getString("phase")) && !cancelledUpload.has("progress"),
                "cancel did not set cancelled phase or clear in-flight progress");
        await(secondWork.cancelled, "cancel stopped running upload");
        secondWork.release.countDown();
        Handler.drainOne();

        JSONObject syncIntact = state(perform(storeA, "status", "sync", null), "sync", true);
        check("scheduled".equals(syncIntact.getString("phase")) && pending(SYNC) != null,
                "cancelling upload disturbed sync");
    }

    private static void failureErrorCodeSanitization() throws Exception {
        Context store = isolatedContext("error-sanitization");
        Context.jobs = new JobScheduler();
        Context.bootPermission = true;

        state(perform(store, "schedule", "upload", oneShot()), "upload", true);
        Service service = new Service(store.getFilesDir());
        service.failErrorCode = "network_unavailable";
        service.failMessage = "dial tcp 10.0.0.1:443: /private/secret";
        JobParameters params = new JobParameters(pending(UPLOAD));
        check(service.onStartJob(params), "failing one-shot did not start");
        Delivery work = service.take();
        await(work.started, "failing work entered Go");
        work.emitProgress(1, 3, "Connecting");
        work.release.countDown();
        Handler.drainOne();

        JSONObject failed = state(perform(store, "status", "upload", null), "upload", false);
        check("failed".equals(failed.getString("phase")), "failed phase missing");
        check("network_unavailable".equals(failed.getString("lastErrorCode")), "safe error code lost");
        check(failed.getJSONObject("progress").getLong("completed") == 1, "last progress lost on failure");

        // Unsafe error code (stack trace / OS path) must be sanitized to "failed".
        state(perform(store, "schedule", "upload", oneShot()), "upload", true);
        JSONObject cleared = state(perform(store, "status", "upload", null), "upload", true);
        check(!cleared.has("lastErrorCode") && !cleared.has("progress"),
                "rescheduling after failure did not clear stale error code or progress");
        check(cleared.optInt("attemptCount", 0) == 1, "rescheduling after failure lost attemptCount");

        service.failErrorCode = "java.lang.RuntimeException: /data/user/0/secret\n\tat Foo.bar";
        JobParameters unsafeParams = new JobParameters(pending(UPLOAD));
        check(service.onStartJob(unsafeParams), "second failing one-shot did not start");
        Delivery unsafeWork = service.take();
        await(unsafeWork.started, "unsafe work entered Go");
        unsafeWork.release.countDown();
        Handler.drainOne();

        JSONObject sanitized = state(perform(store, "status", "upload", null), "upload", false);
        check("failed".equals(sanitized.getString("phase")) && "failed".equals(sanitized.getString("lastErrorCode")),
                "unsafe error code was not sanitized to failed");
        check(sanitized.optInt("attemptCount", 0) == 2, "failure attemptCount not monotonic");
    }

    private static void processRestartAndInterruptedReconciliation() throws Exception {
        Context beforeRestart = isolatedContext("process-restart");
        Context.jobs = new JobScheduler();
        Context.bootPermission = true;

        // 1. Periodic sync job scheduled and interrupted mid-run when previous process crashed.
        state(perform(beforeRestart, "schedule", "sync", periodic(30)), "sync", true);
        JobInfo syncJob = pending(SYNC);
        String syncGen = syncJob.getExtras().getString("generation");
        check(NamedBackgroundJobs.recordStart(beforeRestart, "sync", syncGen, 1_700_000_001_000L),
                "recordStart failed for sync");
        check(NamedBackgroundJobs.recordProgress(beforeRestart, "sync", syncGen, 3, 10, "Syncing"),
                "recordProgress failed for sync");

        // 2. One-shot upload job finished before restart (no longer pending in JobScheduler).
        state(perform(beforeRestart, "schedule", "upload", oneShot()), "upload", true);
        JobInfo uploadJob = pending(UPLOAD);
        String uploadGen = uploadJob.getExtras().getString("generation");
        check(NamedBackgroundJobs.recordStart(beforeRestart, "upload", uploadGen, 1_700_000_002_000L),
                "recordStart failed for upload");
        check(NamedBackgroundJobs.recordProgress(beforeRestart, "upload", uploadGen, 4, 4, "Done"),
                "recordProgress failed for upload");
        check(NamedBackgroundJobs.recordComplete(beforeRestart, "upload", uploadGen, 1_700_000_003_000L),
                "recordComplete failed for upload");
        Context.jobs.cancel(UPLOAD); // one-shot finished and is no longer pending

        // Simulate process restart: new Context reading same filesDir, pending OS jobs retained, no in-process workers.
        List<JobInfo> surviving = Context.jobs.getAllPendingJobs();
        Context.jobs = new JobScheduler();
        for (JobInfo job : surviving) Context.jobs.schedule(job);
        Context afterRestart = new Context(beforeRestart.getFilesDir());

        // Interrupted running job still pending in JobScheduler reconciles cleanly to scheduled
        // while retaining attemptCount and lastRunAtMillis.
        JSONObject reconciledSync = state(perform(afterRestart, "status", "sync", null), "sync", true);
        check("scheduled".equals(reconciledSync.getString("phase")), "interrupted pending job did not reconcile to scheduled");
        check(reconciledSync.optInt("attemptCount", 0) == 1, "interrupted job lost attemptCount");
        check(reconciledSync.optLong("lastRunAtMillis", 0) == 1_700_000_001_000L, "interrupted job lost lastRunAtMillis");
        check(reconciledSync.optBoolean("persisted", false), "interrupted job lost persisted flag");

        // Completed one-shot job no longer pending retains succeeded phase, final progress, and metadata.
        JSONObject restoredUpload = state(perform(afterRestart, "status", "upload", null), "upload", false);
        check("succeeded".equals(restoredUpload.getString("phase")), "completed one-shot lost succeeded phase after restart");
        check(!restoredUpload.optBoolean("persisted", false), "completed one-shot reported boot persistence without a schedule");
        check(restoredUpload.optInt("attemptCount", 0) == 1, "completed one-shot lost attemptCount after restart");
        check(restoredUpload.optLong("lastRunAtMillis", 0) == 1_700_000_003_000L, "completed one-shot lost timestamp");
        JSONObject restoredProgress = restoredUpload.getJSONObject("progress");
        check(restoredProgress.getLong("completed") == 4 && restoredProgress.getLong("total") == 4
                && "Done".equals(restoredProgress.getString("label")), "completed one-shot lost final progress");

        // Interrupted running job that is NO LONGER pending reconciles to failed/interrupted.
        check(NamedBackgroundJobs.recordStart(afterRestart, "upload", uploadGen, 1_700_000_004_000L),
                "recordStart failed for unscheduled crash test");
        JSONObject crashedUnpending = state(perform(afterRestart, "status", "upload", null), "upload", false);
        check(!crashedUnpending.getBoolean("scheduled") && "failed".equals(crashedUnpending.getString("phase"))
                && "interrupted".equals(crashedUnpending.getString("lastErrorCode"))
                && crashedUnpending.optInt("attemptCount", 0) == 2,
                "interrupted unpending job did not reconcile to failed/interrupted");
    }

    private static void simulatedDeviceRebootPersistence() throws Exception {
        Context beforeReboot = isolatedContext("device-reboot");
        Context.jobs = new JobScheduler();

        // Schedule sync WITH RECEIVE_BOOT_COMPLETED -> setPersisted(true) succeeds -> persisted=true.
        Context.bootPermission = true;
        JSONObject persistedSync = state(perform(beforeReboot, "schedule", "sync", periodic(30)), "sync", true);
        check(persistedSync.optBoolean("persisted", false) && pending(SYNC).isPersisted(),
                "persisted job did not report persisted=true");
        String syncGen = pending(SYNC).getExtras().getString("generation");
        NamedBackgroundJobs.recordStart(beforeReboot, "sync", syncGen, 1_700_000_010_000L);
        NamedBackgroundJobs.recordProgress(beforeReboot, "sync", syncGen, 10, 10, "Synced");
        NamedBackgroundJobs.recordComplete(beforeReboot, "sync", syncGen, 1_700_000_011_000L);

        // Schedule upload WITHOUT RECEIVE_BOOT_COMPLETED -> non-persisted -> persisted=false.
        Context.bootPermission = false;
        JSONObject nonPersistedUpload = state(perform(beforeReboot, "schedule", "upload", periodic(45)), "upload", true);
        check(!nonPersistedUpload.optBoolean("persisted", false) && !pending(UPLOAD).isPersisted(),
                "non-persisted job falsely claimed persisted=true");
        String uploadGen = pending(UPLOAD).getExtras().getString("generation");
        NamedBackgroundJobs.recordStart(beforeReboot, "upload", uploadGen, 1_700_000_012_000L);
        NamedBackgroundJobs.recordProgress(beforeReboot, "upload", uploadGen, 2, 2, "Uploaded");
        NamedBackgroundJobs.recordComplete(beforeReboot, "upload", uploadGen, 1_700_000_013_000L);

        // Simulate OS reboot: JobScheduler retains ONLY jobs where isPersisted() == true!
        List<JobInfo> allBeforeReboot = Context.jobs.getAllPendingJobs();
        Context.jobs = new JobScheduler();
        for (JobInfo job : allBeforeReboot) {
            if (job.isPersisted()) Context.jobs.schedule(job);
        }
        Context afterReboot = new Context(beforeReboot.getFilesDir());

        // Persisted job survives reboot with scheduled=true, persisted=true, and durable history.
        JSONObject syncAfterReboot = state(perform(afterReboot, "status", "sync", null), "sync", true);
        check(syncAfterReboot.optBoolean("persisted", false), "persisted sync lost persisted flag after reboot");
        check("succeeded".equals(syncAfterReboot.getString("phase")), "persisted sync lost phase after reboot");
        check(syncAfterReboot.optInt("attemptCount", 0) == 1 && syncAfterReboot.optLong("lastRunAtMillis", 0) == 1_700_000_011_000L,
                "persisted sync lost run history after reboot");

        // Non-persisted job was dropped by OS on reboot: honest scheduled=false, persisted=false, history preserved!
        JSONObject uploadAfterReboot = state(perform(afterReboot, "status", "upload", null), "upload", false);
        check(!uploadAfterReboot.optBoolean("persisted", false), "non-persisted upload claimed persisted after reboot");
        check("succeeded".equals(uploadAfterReboot.getString("phase")), "non-persisted upload lost terminal phase after reboot");
        check(uploadAfterReboot.optInt("attemptCount", 0) == 1 && uploadAfterReboot.optLong("lastRunAtMillis", 0) == 1_700_000_013_000L,
                "non-persisted upload lost run history after reboot");

        // Also verify fallback when bootPermission=true but JobScheduler rejects setPersisted(true).
        Context.bootPermission = true;
        Context.jobs.rejectPersisted = true;
        JSONObject fallback = state(perform(afterReboot, "schedule", "upload", oneShot()), "upload", true);
        check(!fallback.optBoolean("persisted", false) && !pending(UPLOAD).isPersisted(),
                "fallback after setPersisted rejection falsely claimed persisted=true");
        Context.jobs.rejectPersisted = false;

        // Reboot again: non-persisted scheduled job reconciles cleanly from scheduled -> idle with scheduled=false.
        List<JobInfo> secondRebootJobs = Context.jobs.getAllPendingJobs();
        Context.jobs = new JobScheduler();
        for (JobInfo job : secondRebootJobs) {
            if (job.isPersisted()) Context.jobs.schedule(job);
        }
        JSONObject lostScheduled = state(perform(afterReboot, "status", "upload", null), "upload", false);
        check("idle".equals(lostScheduled.getString("phase")) && !lostScheduled.optBoolean("persisted", false)
                && lostScheduled.optInt("attemptCount", 0) == 1,
                "dropped non-persisted scheduled job did not reconcile cleanly to idle with history");
    }

    private static Context isolatedContext(String name) {
        File dir = new File(Context.filesDir, name);
        dir.mkdirs();
        return new Context(dir);
    }

    private static void failedStatusWritesPreserveHistory() throws Exception {
        Context store = isolatedContext("failed-writes");
        Context.jobs = new JobScheduler();
        Context.bootPermission = true;
        state(perform(store, "schedule", "sync", periodic(30)), "sync", true);
        JobInfo job = pending(SYNC);
        String generation = job.getExtras().getString("generation");
        check(NamedBackgroundJobs.recordStart(store, "sync", generation, 100L), "start fixture");
        check(NamedBackgroundJobs.recordProgress(store, "sync", generation, 3, 10, "Saved"), "progress fixture");
        File target = new File(store.getFilesDir(), "gofastr-jobs/sync.json");
        byte[] committed = Files.readAllBytes(target.toPath());
        File blocked = new File(target.getParentFile(), "sync.json.tmp");
        Files.createDirectory(blocked.toPath());
        File blocker = new File(blocked, "blocker");
        Files.createFile(blocker.toPath());
        try {
            check(!NamedBackgroundJobs.recordProgress(store, "sync", generation, 4, 10, "New"), "reported a rejected write as saved");
            check(!NamedBackgroundJobs.recordStart(store, "sync", generation, 200L), "reported a rejected start as saved");
        } finally {
            Files.delete(blocker.toPath());
            Files.delete(blocked.toPath());
        }
        check(Arrays.equals(committed, Files.readAllBytes(target.toPath())), "write failure changed committed progress or attempts");
        Os.rejectRename = true;
        try {
            check(!NamedBackgroundJobs.recordComplete(store, "sync", generation, 200L), "reported a rejected completion as saved");
            check(!NamedBackgroundJobs.recordFailure(store, "sync", generation, "timeout", 200L), "reported a rejected failure as saved");
            checkStatus(perform(store, "cancel", "sync", null), "failed");
            check(pending(SYNC) == job, "cancel changed the schedule without a committed intent");
            checkStatus(perform(store, "schedule", "sync", periodic(45)), "failed");
        } finally {
            Os.rejectRename = false;
        }
        check(Arrays.equals(committed, Files.readAllBytes(target.toPath())), "replacement failure changed committed progress or attempts");
    }

    private static void interruptedScheduleReplacement() throws Exception {
        Context store = isolatedContext("interrupted-replacement");
        Context.jobs = new JobScheduler();
        Context.bootPermission = true;
        state(perform(store, "schedule", "sync", periodic(30)), "sync", true);
        String generation = pending(SYNC).getExtras().getString("generation");
        check(NamedBackgroundJobs.recordStart(store, "sync", generation, 100L), "start fixture");
        check(NamedBackgroundJobs.recordProgress(store, "sync", generation, 3, 10, "Saved"), "progress fixture");
        check(NamedBackgroundJobs.recordFailure(store, "sync", generation, "timeout", 200L), "failure fixture");
        // Android accepted the replacement before the process committed its record.
        PersistableBundle extras = new PersistableBundle();
        extras.putString("name", "sync");
        extras.putString("generation", "10ca225e-abab-4220-94aa-dc38b7055034");
        JobInfo replacement = new JobInfo.Builder(SYNC, pending(SYNC).getService())
                .setExtras(extras).setPeriodic(45 * 60_000L).build();
        Context.jobs.schedule(replacement);
        Context restarted = new Context(store.getFilesDir());
        JSONObject repaired = state(perform(restarted, "status", "sync", null), "sync", true);
        check("scheduled".equals(repaired.getString("phase")) && !repaired.has("progress")
                && !repaired.has("lastErrorCode") && !repaired.optBoolean("persisted", false),
                "replacement inherited the old generation's phase, progress, error, or persistence");
        check(repaired.getInt("attemptCount") == 1 && repaired.getLong("lastRunAtMillis") == 200L,
                "replacement lost run history");
        check(!NamedBackgroundJobs.recordComplete(restarted, "sync", generation, 300L), "old generation could still record completion");
    }

    private static void workerReportsStorageFailures() throws Exception {
        Context store = isolatedContext("worker-storage-failure");
        Context.jobs = new JobScheduler();
        Context.bootPermission = true;
        state(perform(store, "schedule", "upload", oneShot()), "upload", true);
        JobParameters params = new JobParameters(pending(UPLOAD));
        Service service = new Service(store.getFilesDir());

        Os.rejectRename = true;
        try {
            check(service.onStartJob(params), "job delivery was rejected");
            Delivery blocked = service.take();
            Handler.drainOne();
            check(blocked.started.getCount() == 1 && blocked.cancelled.getCount() == 0,
                    "handler ran without a committed start");
            check(pending(UPLOAD) != null, "one-shot admission failure was not retried");
        } finally {
            Os.rejectRename = false;
        }

        check(service.onStartJob(params), "job retry was rejected");
        Delivery work = service.take();
        await(work.started, "retry entered handler");
        check(work.emitProgress(2, 5, "Saved"), "progress write failed");
        Os.rejectRename = true;
        try {
            check(!work.emitProgress(3, 5, "Rejected"), "handler received success for a rejected progress write");
            int errorsBeforeCompletion = Log.errors;
            work.release.countDown();
            Handler.drainOne();
            check(Log.errors == errorsBeforeCompletion + 1, "failed completion was not logged");
            check(pending(UPLOAD) == null, "completed handler was retried after a rejected status write");
        } finally {
            Os.rejectRename = false;
        }
        JSONObject recovered = state(perform(new Context(store.getFilesDir()), "status", "upload", null), "upload", false);
        check("failed".equals(recovered.getString("phase")) && "interrupted".equals(recovered.getString("lastErrorCode"))
                && recovered.getInt("attemptCount") == 1 && recovered.getJSONObject("progress").getLong("completed") == 2,
                "completion failure hid the last committed run history");
    }

    private static void interruptedCancellation() throws Exception {
        Context store = isolatedContext("interrupted-cancel");
        Context.jobs = new JobScheduler();
        Context.bootPermission = true;
        state(perform(store, "schedule", "sync", periodic(30)), "sync", true);
        String generation = pending(SYNC).getExtras().getString("generation");
        check(NamedBackgroundJobs.recordStart(store, "sync", generation, 100L), "start fixture");
        check(NamedBackgroundJobs.recordProgress(store, "sync", generation, 3, 10, "Saved"), "progress fixture");
        File blocked = new File(store.getFilesDir(), "gofastr-jobs/sync.json.tmp");
        Context.jobs.afterCancel = () -> check(blocked.mkdir(), "block the cancellation status write");
        JSONObject response;
        try {
            response = perform(store, "cancel", "sync", null);
        } finally {
            Files.deleteIfExists(blocked.toPath());
        }
        Context restarted = new Context(store.getFilesDir());
        JSONObject repaired = state(perform(restarted, "status", "sync", null), "sync", false);
        check("cancelled".equals(repaired.getString("phase")) && !repaired.has("progress")
                && !repaired.optBoolean("persisted", false), "restart lost the cancellation transition");
        check(repaired.getInt("attemptCount") == 1 && repaired.getLong("lastRunAtMillis") == 100L,
                "cancellation lost run history");
        checkStatus(response, "failed");
    }

    private static void missingPersistedSchedule() {
        Context store = isolatedContext("missing-persisted-schedule");
        Context.jobs = new JobScheduler();
        Context.bootPermission = true;
        state(perform(store, "schedule", "sync", periodic(30)), "sync", true);
        Context.jobs = new JobScheduler();
        JSONObject missing = state(perform(new Context(store.getFilesDir()), "status", "sync", null), "sync", false);
        check("idle".equals(missing.getString("phase")) && !missing.optBoolean("persisted", false),
                "missing schedule still reported persisted");
    }

    private static void cancellationBeforeSchedulerWrite() {
        Context store = isolatedContext("cancel-before-scheduler");
        Context.jobs = new JobScheduler() {
            @Override public synchronized void cancel(int id) {
                throw new IllegalStateException("scheduler cancellation did not start");
            }
        };
        Context.bootPermission = true;
        state(perform(store, "schedule", "sync", periodic(30)), "sync", true);
        checkStatus(perform(store, "cancel", "sync", null), "failed");
        Context restarted = new Context(store.getFilesDir());
        JSONObject stillScheduled = state(perform(restarted, "status", "sync", null), "sync", true);
        check("scheduled".equals(stillScheduled.getString("phase")), "status replayed an unconfirmed cancellation");
        Context.jobs = new JobScheduler();
        JSONObject removed = state(perform(restarted, "status", "sync", null), "sync", false);
        check("idle".equals(removed.getString("phase")), "an abandoned intent turned a later removal into cancellation");
    }

    private static final class Delivery implements NamedBackgroundJobs.Work {
        final CountDownLatch started = new CountDownLatch(1), release = new CountDownLatch(1),
                cancelled = new CountDownLatch(1);
        final String failMessage, failErrorCode;
        volatile NamedBackgroundJobs.ProgressListener progressListener;

        Delivery() { this(null, ""); }
        Delivery(String failMessage, String failErrorCode) {
            this.failMessage = failMessage;
            this.failErrorCode = failErrorCode == null ? "" : failErrorCode;
        }
        public void setProgressListener(NamedBackgroundJobs.ProgressListener listener) {
            this.progressListener = listener;
        }
        boolean emitProgress(long completed, long total, String label) {
            NamedBackgroundJobs.ProgressListener listener = progressListener;
            return listener != null && listener.onProgress(completed, total, label);
        }
        public String lastErrorCode() { return failErrorCode; }
        public void execute() throws Exception {
            started.countDown();
            await(release, "release worker");
            if (failMessage != null) throw new RuntimeException(failMessage);
        }
        public void cancel() { cancelled.countDown(); }
    }

    private static final class Service extends NamedBackgroundJobs {
        final BlockingQueue<Delivery> deliveries = new LinkedBlockingQueue<>();
        final AtomicInteger starts = new AtomicInteger(), stops = new AtomicInteger();
        final File customDir;
        CountDownLatch prepareGate;
        String failMessage;
        String failErrorCode = "";

        Service() { this(null); }
        Service(File customDir) { this.customDir = customDir; }

        @Override public File getFilesDir() {
            return customDir != null ? customDir : super.getFilesDir();
        }
        protected Map<String, Integer> jobIDs() { return IDS; }
        protected GofastrActivity.Backend createBackend() {
            return new GofastrActivity.Backend() {
                public void start(String dir) { starts.incrementAndGet(); }
                public void stop() { stops.incrementAndGet(); }
            };
        }
        protected Work prepareJob(String name, long budget) throws Exception {
            check(IDS.containsKey(name) && budget == 25_000, "invalid Go dispatch");
            Delivery delivery = new Delivery(failMessage, failErrorCode);
            deliveries.add(delivery);
            if (prepareGate != null) await(prepareGate, "release preparation");
            return delivery;
        }
        Delivery take() throws Exception {
            Delivery delivery = deliveries.poll(5, TimeUnit.SECONDS);
            check(delivery != null, "job was not prepared");
            return delivery;
        }
    }

    private static JobInfo pending(int id) { return Context.jobs.getPendingJob(id); }
    private static JSONObject oneShot() { return JSON.object("kind", "one-shot"); }
    private static JSONObject periodic(int minutes) {
        return JSON.object("kind", "periodic", "intervalMinutes", minutes,
                "network", "unmetered", "requiresCharging", true);
    }
    private static JSONObject schedule(String name, JSONObject spec) { return perform("schedule", name, spec); }
    private static JSONObject perform(String op, String name, JSONObject spec) {
        return perform(HOST, op, name, spec);
    }
    private static JSONObject perform(Context context, String op, String name, JSONObject spec) {
        JSONObject request = JSON.object("operation", op, "name", name);
        if (spec != null) request.put("spec", spec);
        return NamedBackgroundJobs.perform(context, IDS, request);
    }
    private static JSONObject state(JSONObject result, String name, boolean scheduled) {
        checkStatus(result, "completed");
        JSONObject state = result.getJSONObject("backgroundJob");
        check(name.equals(state.getString("name")) && state.getBoolean("scheduled") == scheduled, "unexpected status for " + name);
        return state;
    }
    private static void checkStatus(JSONObject result, String expected) {
        check(expected.equals(result.getString("status")), "expected " + expected + " but got " + result.getString("status"));
    }
    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
    private static void await(CountDownLatch latch, String operation) throws Exception {
        check(latch.await(5, TimeUnit.SECONDS), operation + " timed out");
    }
}
