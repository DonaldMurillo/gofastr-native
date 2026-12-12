package dev.gofastr.nativeui;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.content.ComponentName;
import android.os.Handler;
import android.os.PersistableBundle;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;
import org.json.JSONObject;

public final class JobRestartChecks extends NamedBackgroundJobs {
    private static final Map<String, Integer> IDS = Map.of("sync", 101, "upload", 102, "cleanup", 103, "temporary", 104);
    private final ComponentName service = new ComponentName(getPackageName(), getPackageName() + ".NamedBackgroundService");
    private final LinkedBlockingQueue<Attempt> running = new LinkedBlockingQueue<>();

    public static void main(String[] args) throws Exception {
        new JobRestartChecks().runStage(args[0]);
    }

    private void runStage(String stage) throws Exception {
        JSONObject periodic = JSON.object("kind", "periodic", "intervalMinutes", 30);
        JSONObject once = JSON.object("kind", "one-shot", "delayMinutes", 8);
        switch (stage) {
            case "interrupt":
                request("schedule", "sync", periodic);
                request("schedule", "upload", periodic);
                request("schedule", "cleanup", once);
                bootPermission = false;
                request("schedule", "temporary", once);
                snapshot("initial");
                Attempt interrupted = start("sync");
                assert interrupted.listener.onProgress(2, 5, "Syncing");
                report();
                // Exit with the worker still in execute(), before any completion callback.
                System.exit(0);
                break;
            case "restart":
                restore("initial", false);
                JobInfo sync = pending("sync"), upload = pending("upload");
                jobs.reject = true;
                assert "failed".equals(perform("schedule", "upload", once).getString("status"));
                jobs.reject = false;
                assert pending("upload") == upload;
                request("schedule", "upload", once);
                assert !generation(upload).equals(generation(pending("upload")));
                request("cancel", "cleanup", null);
                assert pending("cleanup") == null && pending("sync") == sync;
                report();
                snapshot("updated");
                break;
            case "boot":
                restore("updated", true);
                assert pending("sync").interval == 30 * 60_000L;
                assert !pending("upload").isPeriodic() && pending("upload").latency == 8 * 60_000L;
                assert pending("cleanup") == null && pending("temporary") == null;
                JSONObject initial = read("initial");
                for (String name : new String[]{"cleanup", "upload"}) {
                    JobParameters stale = new JobParameters(job(initial.getJSONObject(name)));
                    assert !onStartJob(stale) && !onStopJob(stale) : name;
                }
                report();
                // Periodic attempts share a generation. An old callback must
                // not be able to update the next attempt's progress.
                Attempt first = start("sync");
                first.finish();
                Attempt next = start("sync");
                assert next.listener.onProgress(4, 5, "Syncing");
                assert !first.listener.onProgress(1, 5, "Late") : "previous attempt changed current progress";
                Attempt oneShot = start("upload");
                assert oneShot.listener.onProgress(5, 5, "Done");
                oneShot.finish();
                next.finish();
                snapshot("finished");
                break;
            case "verify":
                restore("finished", true);
                report();
                break;
            default:
                throw new AssertionError(stage);
        }
    }

    private JSONObject perform(String op, String name, JSONObject spec) {
        JSONObject request = JSON.object("operation", op, "name", name);
        if (spec != null) request.put("spec", spec);
        return NamedBackgroundJobs.perform(this, IDS, request);
    }

    private JSONObject request(String op, String name, JSONObject spec) {
        JSONObject result = perform(op, name, spec);
        assert "completed".equals(result.getString("status")) : result;
        return result.getJSONObject("backgroundJob");
    }

    private void report() {
        int writes = jobs.writes;
        JSONObject states = new JSONObject();
        for (String name : IDS.keySet()) states.put(name, request("status", name, null));
        assert jobs.writes == writes : "status changed the scheduler";
        System.out.println(states);
    }

    // Model the OS separately from the app store. Never reconstruct a
    // schedule or generation from the adapter's own status records.
    private void snapshot(String file) throws Exception {
        JSONObject snapshot = new JSONObject();
        for (JobInfo job : jobs.getAllPendingJobs()) {
            String name = job.getExtras().getString("name");
            assert job.getService().equals(service) && job.getId() == IDS.get(name);
            snapshot.put(name, JSON.object("id", job.getId(), "name", name, "generation", generation(job),
                    "persisted", job.isPersisted(), "interval", job.interval, "latency", job.latency));
        }
        Files.writeString(path(file), snapshot.toString());
    }

    private Path path(String file) { return getFilesDir().toPath().resolve(file + ".json"); }
    private JSONObject read(String file) throws Exception { return new JSONObject(Files.readString(path(file))); }
    private JobInfo pending(String name) { return jobs.getPendingJob(IDS.get(name)); }
    private String generation(JobInfo job) { return job.getExtras().getString("generation"); }

    private JobInfo job(JSONObject record) {
        PersistableBundle extras = new PersistableBundle();
        extras.putString("name", record.getString("name"));
        extras.putString("generation", record.getString("generation"));
        JobInfo.Builder builder = new JobInfo.Builder(record.getInt("id"), service)
                .setExtras(extras).setPersisted(record.getBoolean("persisted"));
        long interval = record.getLong("interval");
        if (interval > 0) builder.setPeriodic(interval);
        else builder.setMinimumLatency(record.getLong("latency"));
        return builder.build();
    }

    private void restore(String file, boolean reboot) throws Exception {
        JSONObject snapshot = read(file);
        for (String name : IDS.keySet()) {
            if (!snapshot.has(name)) continue;
            JobInfo job = job(snapshot.getJSONObject(name));
            if (!reboot || job.isPersisted()) jobs.schedule(job);
        }
    }

    @Override protected Map<String, Integer> jobIDs() { return IDS; }
    @Override protected GofastrActivity.Backend createBackend() {
        return new GofastrActivity.Backend() {
            public void start(String dir) {}
            public void stop() {}
        };
    }
    @Override protected Work prepareJob(String name, long budget) { return new Attempt(name); }

    private Attempt start(String name) throws Exception {
        assert onStartJob(new JobParameters(pending(name))) : name;
        Attempt attempt = running.poll(5, TimeUnit.SECONDS);
        assert attempt != null && attempt.name.equals(name) : name;
        return attempt;
    }

    private final class Attempt implements Work {
        final String name;
        final CountDownLatch release = new CountDownLatch(1);
        ProgressListener listener;

        Attempt(String name) { this.name = name; }
        public void setProgressListener(ProgressListener listener) { this.listener = listener; }
        public void execute() throws Exception {
            running.add(this);
            if (!release.await(10, TimeUnit.SECONDS)) throw new AssertionError(name);
        }
        public void cancel() { release.countDown(); }
        void finish() throws Exception {
            release.countDown();
            Handler.drainOne();
        }
    }
}
