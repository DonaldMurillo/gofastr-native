package dev.gofastr.nativeui;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.app.job.JobService;
import android.content.ComponentName;
import android.content.Context;
import android.os.Handler;
import android.os.PersistableBundle;
import java.util.HashMap;
import java.util.Map;
import java.util.UUID;
import java.util.regex.Pattern;
import org.json.JSONObject;

/** Runs app-declared named jobs independently of the original refresh job. */
public abstract class NamedBackgroundJobs extends JobService {
    protected interface Work {
        void execute() throws Exception;
        void cancel();
    }

    protected abstract Map<String, Integer> jobIDs();
    protected abstract GofastrActivity.Backend createBackend();
    protected abstract Work prepareJob(String name, long timeoutMillis) throws Exception;

    private static final String NAME = "name", GENERATION = "generation";
    private static final Pattern NAME_PATTERN = Pattern.compile("[a-z][a-z0-9_-]{0,63}");
    private static final Pattern GENERATION_PATTERN = Pattern.compile("[0-9a-f-]{36}");
    // One worker and one waiting delivery per declared name. The lock also
    // serializes scheduler writes with admission and completion in this process.
    private static final Map<Integer, Slot> active = new HashMap<>();

    private static final class Slot {
        Run worker;
        Run waiting;
    }

    static JSONObject perform(Context context, Map<String, Integer> ids, JSONObject request) {
        try {
            String op = requiredString(request, "operation");
            String name = requiredString(request, NAME);
            Integer id = ids.get(name);
            if (id == null) return failure("This background job was not declared in the app build.");

            ComponentName component = component(context);
            JobInfo replacement = null;
            switch (op) {
                case "schedule":
                    replacement = buildJob(component, id, name, request.getJSONObject("spec"));
                    break;
                case "cancel":
                case "status":
                    if (request.has("spec")) throw new IllegalArgumentException();
                    break;
                default:
                    throw new IllegalArgumentException();
            }

            synchronized (active) {
                JobScheduler scheduler = BackgroundJobs.scheduler(context);
                if (replacement != null) {
                    if (BackgroundJobs.restricted(context)) {
                        return JSON.object("status", "denied", "permission", "restricted",
                                "message", "Background activity is restricted for this app in battery settings.");
                    }
                    for (JobInfo job : scheduler.getAllPendingJobs()) {
                        String owner = owner(job, component);
                        if (owner != null && !Integer.valueOf(job.getId()).equals(ids.get(owner))) {
                            scheduler.cancel(job.getId());
                            retire(job.getId());
                        }
                    }
                }
                JobInfo existing = scheduler.getPendingJob(id);
                if (existing != null && !name.equals(owner(existing, component))) {
                    return failure("The background job ID is already in use.");
                }
                boolean scheduled = existing != null;
                if (replacement != null) {
                    if (scheduler.schedule(replacement) != JobScheduler.RESULT_SUCCESS) {
                        return failure("Android could not schedule the background job.");
                    }
                    retire(id);
                    scheduled = true;
                } else if ("cancel".equals(op)) {
                    if (scheduled) scheduler.cancel(id);
                    retire(id);
                    scheduled = false;
                }
                return JSON.object("status", "completed", "backgroundJob",
                        JSON.object(NAME, name, "scheduled", scheduled));
            }
        } catch (Exception error) {
            return failure("The background job request could not be processed.");
        }
    }

    private static JobInfo buildJob(ComponentName component, int id, String name, JSONObject spec) throws Exception {
        int interval = minutes(spec, "intervalMinutes");
        int delay = minutes(spec, "delayMinutes");
        PersistableBundle extras = new PersistableBundle();
        extras.putString(NAME, name);
        extras.putString(GENERATION, UUID.randomUUID().toString());
        JobInfo.Builder builder = new JobInfo.Builder(id, component).setExtras(extras).setPersisted(true);
        switch (requiredString(spec, "kind")) {
            case "periodic":
                if (interval < 15 || delay != 0) throw new IllegalArgumentException();
                builder.setPeriodic(interval * 60_000L);
                break;
            case "one-shot":
                if (interval != 0) throw new IllegalArgumentException();
                builder.setMinimumLatency(delay * 60_000L);
                break;
            default:
                throw new IllegalArgumentException();
        }
        switch (spec.has("network") ? requiredString(spec, "network") : "") {
            case "": break;
            case "connected": builder.setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY); break;
            case "unmetered": builder.setRequiredNetworkType(JobInfo.NETWORK_TYPE_UNMETERED); break;
            default: throw new IllegalArgumentException();
        }
        if (spec.has("requiresCharging")) {
            Object charging = spec.get("requiresCharging");
            if (!(charging instanceof Boolean)) throw new IllegalArgumentException();
            builder.setRequiresCharging((Boolean) charging);
        }
        return builder.build();
    }

    private static int minutes(JSONObject spec, String key) throws Exception {
        if (!spec.has(key)) return 0;
        Object value = spec.get(key);
        if (!(value instanceof Integer) || (int) value < 0 || (int) value > BackgroundJobs.MAX_MINUTES) {
            throw new IllegalArgumentException();
        }
        return (int) value;
    }

    private static String requiredString(JSONObject object, String key) throws Exception {
        Object value = object.get(key);
        if (!(value instanceof String)) throw new IllegalArgumentException();
        return (String) value;
    }

    private static JSONObject failure(String message) {
        return JSON.object("status", "failed", "message", message);
    }

    private static ComponentName component(Context context) {
        String pkg = context.getPackageName();
        return new ComponentName(pkg, pkg + ".NamedBackgroundService");
    }

    private static String owner(JobInfo job, ComponentName component) {
        if (job == null || !component.equals(job.getService())) return null;
        PersistableBundle extras = job.getExtras();
        String name = extras.getString(NAME);
        String generation = extras.getString(GENERATION);
        return name != null && NAME_PATTERN.matcher(name).matches() &&
                generation != null && GENERATION_PATTERN.matcher(generation).matches() ? name : null;
    }

    private static void retire(int id) {
        Slot slot = active.get(id);
        if (slot != null) {
            slot.worker.stop();
            slot.waiting = null;
        }
    }

    @Override public boolean onStartJob(JobParameters parameters) {
        Run run = new Run(parameters);
        synchronized (active) {
            JobInfo job = run.pending();
            if (job == null) return false;
            if (!Integer.valueOf(run.id).equals(jobIDs().get(run.name))) {
                // An update can remove a declaration while Android still holds
                // the old job. Remove it even if it would otherwise repeat.
                BackgroundJobs.scheduler(this).cancel(run.id);
                return false;
            }
            Slot slot = active.get(run.id);
            if (slot == null) {
                slot = new Slot();
                active.put(run.id, slot);
                run.start(slot);
            } else {
                slot.worker.stop();
                slot.waiting = run;
            }
            return true;
        }
    }

    @Override public boolean onStopJob(JobParameters parameters) {
        synchronized (active) {
            Slot slot = active.get(parameters.getJobId());
            if (slot == null) return false;
            Run run = slot.waiting;
            if (run != null && run.matches(parameters)) {
                slot.waiting = null;
            } else {
                run = slot.worker;
                if (!run.matches(parameters) || run.stopped) return false;
                run.stop();
            }
            JobInfo job = run.pending();
            // A current one-shot can retry after losing a constraint. Android
            // supplies the next period for periodic work without an early retry.
            return job != null && !job.isPeriodic();
        }
    }

    private final class Run {
        final JobParameters parameters;
        final int id;
        final String name, generation;
        boolean stopped;
        Work work;

        Run(JobParameters parameters) {
            this.parameters = parameters;
            id = parameters.getJobId();
            name = parameters.getExtras().getString(NAME);
            generation = parameters.getExtras().getString(GENERATION);
        }

        boolean matches(JobParameters other) {
            return generation.equals(other.getExtras().getString(GENERATION));
        }

        JobInfo pending() {
            JobInfo job = BackgroundJobs.scheduler(NamedBackgroundJobs.this).getPendingJob(id);
            return name != null && name.equals(owner(job, component(NamedBackgroundJobs.this))) &&
                    generation != null && generation.equals(job.getExtras().getString(GENERATION)) ? job : null;
        }

        void stop() {
            if (stopped) return;
            stopped = true;
            Work running = work;
            if (running != null) new Thread(running::cancel, "gofastr-named-job-stop").start();
        }

        void start(Slot slot) {
            slot.worker = this;
            new Thread(() -> execute(slot), "gofastr-named-job").start();
        }

        void execute(Slot slot) {
            GofastrActivity.Backend backend = null;
            try {
                GofastrActivity.Backend candidate = createBackend();
                BackendRuntime.acquire(candidate, getFilesDir().getAbsolutePath() + "/app");
                backend = candidate;
                synchronized (active) {
                    if (stopped || pending() == null) return;
                }
                Work prepared = prepareJob(name, BackgroundJobs.RUN_MILLIS);
                synchronized (active) {
                    if (!stopped && pending() != null) work = prepared;
                }
                if (work == null) prepared.cancel();
                else prepared.execute();
            } catch (Exception ignored) {
                // Handler failures end this attempt. App work can record its
                // own result, and periodic jobs still get their next period.
            } finally {
                if (backend != null) try { BackendRuntime.release(backend); } catch (Exception ignored) {}
                new Handler(getMainLooper()).post(() -> finish(slot));
            }
        }

        void finish(Slot slot) {
            synchronized (active) {
                if (!stopped && pending() != null) jobFinished(parameters, false);
                Run waiting = slot.waiting;
                slot.waiting = null;
                if (waiting != null) waiting.start(slot);
                else active.remove(id);
            }
        }
    }
}
