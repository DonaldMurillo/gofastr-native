package dev.gofastr.nativeui;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.content.ComponentName;
import android.content.Context;
import android.os.Handler;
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
    }

    private static void schedulesAndConstraints() {
        JSONObject refresh = BackgroundJobs.perform(HOST, JSON.object("operation", "schedule", "intervalMinutes", 30L));
        check(refresh.getJSONObject("refresh").getBoolean("scheduled"), "legacy refresh schedule");
        JobInfo legacy = pending(BackgroundJobs.JOB_ID);
        check(legacy.persisted && legacy.interval == 30 * 60_000L, "legacy periodic job configuration");

        state(schedule("sync", periodic(45)), "sync", true);
        state(schedule("upload", JSON.object("kind", "one-shot", "delayMinutes", 8,
                "network", "connected")), "upload", true);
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
        state(perform("cancel", "upload", null), "upload", false);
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
        state(perform("status", "upload", null), "upload", false);
        check(service.stops.get() == 0, "Go stopped while the periodic job still ran");

        check(!service.onStopJob(periodic), "periodic constraint loss requested an early retry");
        await(periodicWork.cancelled, "periodic run cancelled");
        periodicWork.release.countDown();
        Handler.drainOne();
        check(service.completions.equals(List.of(next)) && service.stops.get() == 1, "stopped run settled or leaked its lease");
        state(perform("status", "sync", null), "sync", true);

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
        state(perform("cancel", "upload", null), "upload", false);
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
        state(perform("status", "upload", null), "upload", false);
    }

    private static final class Delivery implements NamedBackgroundJobs.Work {
        final CountDownLatch started = new CountDownLatch(1), release = new CountDownLatch(1),
                cancelled = new CountDownLatch(1);
        public void execute() throws Exception { started.countDown(); await(release, "release worker"); }
        public void cancel() { cancelled.countDown(); }
    }

    private static final class Service extends NamedBackgroundJobs {
        final BlockingQueue<Delivery> deliveries = new LinkedBlockingQueue<>();
        final AtomicInteger starts = new AtomicInteger(), stops = new AtomicInteger();
        CountDownLatch prepareGate;
        protected Map<String, Integer> jobIDs() { return IDS; }
        protected GofastrActivity.Backend createBackend() {
            return new GofastrActivity.Backend() {
                public void start(String dir) { starts.incrementAndGet(); }
                public void stop() { stops.incrementAndGet(); }
            };
        }
        protected Work prepareJob(String name, long budget) throws Exception {
            check(IDS.containsKey(name) && budget == 25_000, "invalid Go dispatch");
            Delivery delivery = new Delivery();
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
        JSONObject request = JSON.object("operation", op, "name", name);
        if (spec != null) request.put("spec", spec);
        return NamedBackgroundJobs.perform(HOST, IDS, request);
    }
    private static void state(JSONObject result, String name, boolean scheduled) {
        checkStatus(result, "completed");
        JSONObject state = result.getJSONObject("backgroundJob");
        check(name.equals(state.getString("name")) && state.getBoolean("scheduled") == scheduled, "unexpected status for " + name);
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
