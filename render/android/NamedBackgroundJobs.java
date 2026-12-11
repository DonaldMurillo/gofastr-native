package dev.gofastr.nativeui;

import android.Manifest;
import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.app.job.JobService;
import android.content.ComponentName;
import android.content.Context;
import android.content.pm.PackageManager;
import android.os.Handler;
import android.os.PersistableBundle;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.TimeoutException;
import java.util.regex.Pattern;
import org.json.JSONObject;

/** Runs app-declared named jobs independently of the original refresh job. */
public abstract class NamedBackgroundJobs extends JobService {
    protected interface ProgressListener {
        void onProgress(long completed, long total, String label);
    }

    protected interface Work {
        void execute() throws Exception;
        void cancel();
        default void setProgressListener(ProgressListener listener) {}
        default String lastErrorCode() { return ""; }
    }

    protected abstract Map<String, Integer> jobIDs();
    protected abstract GofastrActivity.Backend createBackend();
    protected abstract Work prepareJob(String name, long timeoutMillis) throws Exception;

    private static final String NAME = "name", GENERATION = "generation";
    private static final String STORE_DIR = "gofastr-jobs";
    private static final int MAX_RECORD_BYTES = 4096;
    static final int MAX_PROGRESS_LABEL_BYTES = 128;
    static final int MAX_ERROR_CODE_BYTES = 64;

    static final String PHASE_IDLE = "idle";
    static final String PHASE_SCHEDULED = "scheduled";
    static final String PHASE_RUNNING = "running";
    static final String PHASE_SUCCEEDED = "succeeded";
    static final String PHASE_FAILED = "failed";
    static final String PHASE_CANCELLED = "cancelled";

    static final String ERROR_FAILED = "failed";
    static final String ERROR_TIMEOUT = "timeout";
    static final String ERROR_CANCELLED = "cancelled";
    static final String ERROR_INTERRUPTED = "interrupted";

    private static final Pattern NAME_PATTERN = Pattern.compile("[a-z][a-z0-9_-]{0,63}");
    private static final Pattern GENERATION_PATTERN = Pattern.compile("[0-9a-f-]{36}");
    private static final Pattern ERROR_CODE_PATTERN = Pattern.compile("[a-z][a-z0-9_-]{0,63}");
    // One worker and one waiting delivery per declared name. The lock also
    // serializes scheduler writes, status store I/O, admission, and completion.
    private static final Map<Integer, Slot> active = new HashMap<>();

    private static final class Slot {
        Run worker;
        Run waiting;
    }

    private static final class Record {
        final String name;
        String phase = PHASE_IDLE;
        boolean hasProgress;
        long progressCompleted;
        long progressTotal;
        String progressLabel = "";
        long lastRunAtMillis;
        int attemptCount;
        String lastErrorCode = "";
        boolean persisted;
        String generation = "";

        Record(String name) {
            this.name = name;
        }

        void clearProgress() {
            hasProgress = false;
            progressCompleted = 0;
            progressTotal = 0;
            progressLabel = "";
        }
    }

    static JSONObject perform(Context context, Map<String, Integer> ids, JSONObject request) {
        try {
            String op = requiredString(request, "operation");
            String name = requiredString(request, NAME);
            if (!NAME_PATTERN.matcher(name).matches()) throw new IllegalArgumentException();
            Integer id = ids.get(name);
            if (id == null) return failure("This background job was not declared in the app build.");

            ComponentName component = component(context);
            JSONObject spec = null;
            boolean allowPersist = false;
            JobInfo replacement = null;
            switch (op) {
                case "schedule":
                    spec = request.getJSONObject("spec");
                    allowPersist = canPersistAcrossBoot(context);
                    replacement = buildJob(component, id, name, spec, allowPersist);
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
                    JobInfo scheduledJob = scheduleWithPersistenceFallback(scheduler, component, id, name, spec, replacement, allowPersist);
                    if (scheduledJob == null) {
                        return failure("Android could not schedule the background job.");
                    }
                    retire(id);
                    boolean persisted = scheduledJob.isPersisted();
                    Record record = loadRecordOrNew(context, name);
                    record.phase = PHASE_SCHEDULED;
                    record.clearProgress();
                    record.lastErrorCode = "";
                    record.persisted = persisted;
                    record.generation = safeGeneration(scheduledJob);
                    saveRecord(context, record);
                    return JSON.object("status", "completed", "backgroundJob", stateJson(record, true, persisted));
                }
                if ("cancel".equals(op)) {
                    if (scheduled) scheduler.cancel(id);
                    retire(id);
                    Record record = loadRecordOrNew(context, name);
                    record.phase = PHASE_CANCELLED;
                    record.clearProgress();
                    record.persisted = false;
                    record.generation = "";
                    saveRecord(context, record);
                    return JSON.object("status", "completed", "backgroundJob", stateJson(record, false, false));
                }
                Record reconciled = reconcileRecord(context, name, existing, isRunningInProcess(id, name));
                boolean persisted = scheduled ? existing.isPersisted() : reconciled.persisted;
                return JSON.object("status", "completed", "backgroundJob", stateJson(reconciled, scheduled, persisted));
            }
        } catch (Exception error) {
            return failure("The background job request could not be processed.");
        }
    }

    static boolean recordStart(Context context, String name, String generation, long nowMillis, boolean persisted) {
        if (!validName(name)) return false;
        synchronized (active) {
            Record record = loadRecordOrNew(context, name);
            record.phase = PHASE_RUNNING;
            record.attemptCount = record.attemptCount < Integer.MAX_VALUE ? record.attemptCount + 1 : Integer.MAX_VALUE;
            record.lastRunAtMillis = Math.max(record.lastRunAtMillis, Math.max(0L, nowMillis));
            record.lastErrorCode = "";
            record.clearProgress();
            record.persisted = persisted;
            if (generation != null && GENERATION_PATTERN.matcher(generation).matches()) {
                record.generation = generation;
            }
            saveRecord(context, record);
            return true;
        }
    }

    static boolean recordProgress(Context context, String name, String generation, long completed, long total, String label) {
        if (!validName(name)) return false;
        if (completed < 0 || total < 0 || (total > 0 && completed > total)) return false;
        String safeLabel = label == null ? "" : label;
        if (!validLabel(safeLabel)) return false;
        synchronized (active) {
            Record record = loadRecord(context, name);
            if (record == null || !PHASE_RUNNING.equals(record.phase)) return false;
            if (!generationMatches(record, generation)) return false;
            record.hasProgress = true;
            record.progressCompleted = completed;
            record.progressTotal = total;
            record.progressLabel = safeLabel;
            saveRecord(context, record);
            return true;
        }
    }

    static boolean recordComplete(Context context, String name, String generation, long nowMillis) {
        if (!validName(name)) return false;
        synchronized (active) {
            Record record = loadRecordOrNew(context, name);
            if (!generationMatches(record, generation)) return false;
            if (PHASE_CANCELLED.equals(record.phase)) return false;
            record.phase = PHASE_SUCCEEDED;
            record.lastErrorCode = "";
            record.lastRunAtMillis = Math.max(record.lastRunAtMillis, Math.max(0L, nowMillis));
            saveRecord(context, record);
            return true;
        }
    }

    static boolean recordFailure(Context context, String name, String generation, String errorCode, long nowMillis) {
        if (!validName(name)) return false;
        String safeCode = safeErrorCode(errorCode);
        synchronized (active) {
            Record record = loadRecordOrNew(context, name);
            if (!generationMatches(record, generation)) return false;
            if (PHASE_CANCELLED.equals(record.phase)) return false;
            record.phase = PHASE_FAILED;
            record.lastErrorCode = safeCode;
            record.lastRunAtMillis = Math.max(record.lastRunAtMillis, Math.max(0L, nowMillis));
            saveRecord(context, record);
            return true;
        }
    }

    static JSONObject reconcileAfterRestart(Context context, String name, JobInfo pending) {
        if (!validName(name)) throw new IllegalArgumentException();
        synchronized (active) {
            int id = pending != null ? pending.getId() : -1;
            Record reconciled = reconcileRecord(context, name, pending, id >= 0 && isRunningInProcess(id, name));
            boolean scheduled = pending != null;
            boolean persisted = scheduled ? pending.isPersisted() : reconciled.persisted;
            return stateJson(reconciled, scheduled, persisted);
        }
    }

    private static void reconcilePreempted(Context context, String name, String generation, boolean persisted) {
        if (!validName(name)) return;
        Record record = loadRecord(context, name);
        if (record == null || !PHASE_RUNNING.equals(record.phase)) return;
        if (!generationMatches(record, generation)) return;
        record.phase = PHASE_SCHEDULED;
        record.persisted = persisted;
        saveRecord(context, record);
    }

    private static Record reconcileRecord(Context context, String name, JobInfo pending, boolean runningInProcess) {
        boolean scheduled = pending != null;
        Record stored = loadRecord(context, name);
        if (stored == null) {
            Record fresh = new Record(name);
            fresh.phase = scheduled ? PHASE_SCHEDULED : PHASE_IDLE;
            fresh.persisted = scheduled && pending.isPersisted();
            fresh.generation = scheduled ? safeGeneration(pending) : "";
            return fresh;
        }
        boolean dirty = false;
        if (PHASE_RUNNING.equals(stored.phase) && !runningInProcess) {
            if (scheduled) {
                stored.phase = PHASE_SCHEDULED;
                stored.persisted = pending.isPersisted();
                stored.generation = safeGeneration(pending);
            } else {
                stored.phase = PHASE_FAILED;
                if (stored.lastErrorCode.isEmpty()) stored.lastErrorCode = ERROR_INTERRUPTED;
            }
            dirty = true;
        } else if (PHASE_SCHEDULED.equals(stored.phase)) {
            if (scheduled) {
                boolean livePersisted = pending.isPersisted();
                if (stored.persisted != livePersisted) {
                    stored.persisted = livePersisted;
                    dirty = true;
                }
            } else {
                stored.phase = PHASE_IDLE;
                stored.generation = "";
                dirty = true;
            }
        } else if (PHASE_IDLE.equals(stored.phase) || PHASE_CANCELLED.equals(stored.phase)) {
            if (scheduled) {
                stored.phase = PHASE_SCHEDULED;
                stored.persisted = pending.isPersisted();
                stored.generation = safeGeneration(pending);
                dirty = true;
            }
        } else if (PHASE_SUCCEEDED.equals(stored.phase) || PHASE_FAILED.equals(stored.phase)) {
            if (scheduled) {
                boolean livePersisted = pending.isPersisted();
                if (stored.persisted != livePersisted) {
                    stored.persisted = livePersisted;
                    dirty = true;
                }
            }
        }
        if (dirty) saveRecord(context, stored);
        return stored;
    }

    private static boolean isRunningInProcess(int id, String name) {
        Slot slot = active.get(id);
        return slot != null && slot.worker != null && !slot.worker.stopped && name.equals(slot.worker.name);
    }

    private static boolean generationMatches(Record record, String generation) {
        return generation == null || generation.isEmpty() || record.generation.isEmpty() || generation.equals(record.generation);
    }

    private static boolean canPersistAcrossBoot(Context context) {
        try {
            return context.checkSelfPermission(Manifest.permission.RECEIVE_BOOT_COMPLETED)
                    == PackageManager.PERMISSION_GRANTED;
        } catch (Exception ignored) {
            return false;
        }
    }

    private static JobInfo scheduleWithPersistenceFallback(JobScheduler scheduler, ComponentName component,
            int id, String name, JSONObject spec, JobInfo initial, boolean allowPersist) throws Exception {
        try {
            return scheduler.schedule(initial) == JobScheduler.RESULT_SUCCESS ? initial : null;
        } catch (IllegalArgumentException | SecurityException error) {
            if (!allowPersist) throw error;
            JobInfo fallback = buildJob(component, id, name, spec, false);
            return scheduler.schedule(fallback) == JobScheduler.RESULT_SUCCESS ? fallback : null;
        }
    }

    private static JobInfo buildJob(ComponentName component, int id, String name, JSONObject spec, boolean persisted) throws Exception {
        int interval = minutes(spec, "intervalMinutes");
        int delay = minutes(spec, "delayMinutes");
        PersistableBundle extras = new PersistableBundle();
        extras.putString(NAME, name);
        extras.putString(GENERATION, UUID.randomUUID().toString());
        JobInfo.Builder builder = new JobInfo.Builder(id, component).setExtras(extras).setPersisted(persisted);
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

    private static JSONObject stateJson(Record record, boolean scheduled, boolean persisted) {
        JSONObject state = JSON.object(NAME, record.name, "scheduled", scheduled, "phase", record.phase);
        if (persisted) putJson(state, "persisted", true);
        if (record.hasProgress) {
            JSONObject progress = JSON.object("completed", record.progressCompleted, "total", record.progressTotal);
            if (!record.progressLabel.isEmpty()) putJson(progress, "label", record.progressLabel);
            putJson(state, "progress", progress);
        }
        if (record.lastRunAtMillis > 0) putJson(state, "lastRunAtMillis", record.lastRunAtMillis);
        if (record.attemptCount > 0) putJson(state, "attemptCount", record.attemptCount);
        if (!record.lastErrorCode.isEmpty()) putJson(state, "lastErrorCode", record.lastErrorCode);
        return state;
    }

    private static void putJson(JSONObject object, String key, Object value) {
        try {
            object.put(key, value);
        } catch (Exception e) {
            throw new IllegalStateException("Invalid job JSON value", e);
        }
    }

    private static File recordFile(Context context, String name) {
        File filesDir = context == null ? null : context.getFilesDir();
        if (filesDir == null || !validName(name)) return null;
        return new File(new File(filesDir, STORE_DIR), name + ".json");
    }

    private static Record loadRecordOrNew(Context context, String name) {
        Record existing = loadRecord(context, name);
        return existing != null ? existing : new Record(name);
    }

    private static Record loadRecord(Context context, String name) {
        File file = recordFile(context, name);
        if (file == null || !file.isFile()) return null;
        try {
            byte[] raw = readBounded(file, MAX_RECORD_BYTES);
            if (raw == null) return null;
            JSONObject obj = new JSONObject(new String(raw, StandardCharsets.UTF_8));
            Record record = new Record(name);
            String phase = obj.optString("phase");
            record.phase = validPhase(phase) ? phase : PHASE_IDLE;
            long lastRun = obj.optLong("lastRunAtMillis", 0L);
            record.lastRunAtMillis = Math.max(0L, lastRun);
            long attempts = obj.optLong("attemptCount", 0L);
            record.attemptCount = attempts < 0 ? 0 : (int) Math.min(attempts, Integer.MAX_VALUE);
            String errorCode = obj.optString("lastErrorCode");
            record.lastErrorCode = errorCode != null && ERROR_CODE_PATTERN.matcher(errorCode).matches() ? errorCode : "";
            record.persisted = obj.has("persisted") && Boolean.TRUE.equals(obj.get("persisted"));
            String generation = obj.optString(GENERATION);
            record.generation = generation != null && GENERATION_PATTERN.matcher(generation).matches() ? generation : "";
            if (obj.has("progress")) {
                JSONObject progress = obj.getJSONObject("progress");
                long completed = progress.optLong("completed", -1L);
                long total = progress.optLong("total", -1L);
                String label = progress.optString("label");
                if (label == null) label = "";
                if (completed >= 0 && total >= 0 && (total == 0 || completed <= total) && validLabel(label)) {
                    record.hasProgress = true;
                    record.progressCompleted = completed;
                    record.progressTotal = total;
                    record.progressLabel = label;
                }
            }
            return record;
        } catch (Exception ignored) {
            return null;
        }
    }

    private static void saveRecord(Context context, Record record) {
        File target = recordFile(context, record.name);
        if (target == null) return;
        File dir = target.getParentFile();
        if (dir != null && !dir.exists() && !dir.mkdirs() && !dir.isDirectory()) return;
        JSONObject obj = JSON.object(NAME, record.name, "phase", record.phase, "persisted", record.persisted);
        if (record.hasProgress) {
            JSONObject progress = JSON.object("completed", record.progressCompleted, "total", record.progressTotal);
            if (!record.progressLabel.isEmpty()) putJson(progress, "label", record.progressLabel);
            putJson(obj, "progress", progress);
        }
        if (record.lastRunAtMillis > 0) putJson(obj, "lastRunAtMillis", record.lastRunAtMillis);
        if (record.attemptCount > 0) putJson(obj, "attemptCount", record.attemptCount);
        if (!record.lastErrorCode.isEmpty()) putJson(obj, "lastErrorCode", record.lastErrorCode);
        if (!record.generation.isEmpty()) putJson(obj, GENERATION, record.generation);
        byte[] bytes = obj.toString().getBytes(StandardCharsets.UTF_8);
        File tmp = new File(dir, record.name + ".json.tmp");
        try {
            try (FileOutputStream out = new FileOutputStream(tmp)) {
                out.write(bytes);
                out.flush();
                try { out.getFD().sync(); } catch (IOException ignored) {}
            }
            if (!tmp.renameTo(target)) {
                if (target.exists() && !target.delete()) {
                    tmp.delete();
                    return;
                }
                if (!tmp.renameTo(target)) tmp.delete();
            }
        } catch (Exception ignored) {
            tmp.delete();
        }
    }

    private static byte[] readBounded(File file, int maxBytes) throws IOException {
        if (file.length() > maxBytes) return null;
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buffer = new byte[512];
        int total = 0;
        try (FileInputStream in = new FileInputStream(file)) {
            int read;
            while ((read = in.read(buffer)) != -1) {
                total += read;
                if (total > maxBytes) return null;
                out.write(buffer, 0, read);
            }
        }
        return out.toByteArray();
    }

    private static boolean validName(String name) {
        return name != null && NAME_PATTERN.matcher(name).matches();
    }

    private static boolean validPhase(String phase) {
        return PHASE_IDLE.equals(phase) || PHASE_SCHEDULED.equals(phase) || PHASE_RUNNING.equals(phase)
                || PHASE_SUCCEEDED.equals(phase) || PHASE_FAILED.equals(phase) || PHASE_CANCELLED.equals(phase);
    }

    private static boolean validLabel(String label) {
        if (label == null) return false;
        if (label.getBytes(StandardCharsets.UTF_8).length > MAX_PROGRESS_LABEL_BYTES) return false;
        for (int i = 0; i < label.length(); ) {
            int cp = label.codePointAt(i);
            int type = Character.getType(cp);
            if (Character.isISOControl(cp) || type == Character.CONTROL || type == Character.SURROGATE) return false;
            i += Character.charCount(cp);
        }
        return true;
    }

    private static String safeErrorCode(String code) {
        if (code != null && code.length() <= MAX_ERROR_CODE_BYTES && ERROR_CODE_PATTERN.matcher(code).matches()) {
            return code;
        }
        return ERROR_FAILED;
    }

    private static String safeGeneration(JobInfo job) {
        if (job == null || job.getExtras() == null) return "";
        String generation = job.getExtras().getString(GENERATION);
        return generation != null && GENERATION_PATTERN.matcher(generation).matches() ? generation : "";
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
            if (job != null) {
                reconcilePreempted(this, run.name, run.generation, job.isPersisted());
            }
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
            boolean startedRun = false;
            Work prepared = null;
            try {
                GofastrActivity.Backend candidate = createBackend();
                BackendRuntime.acquire(candidate, getFilesDir().getAbsolutePath() + "/app");
                backend = candidate;
                synchronized (active) {
                    if (stopped || pending() == null) return;
                }
                prepared = prepareJob(name, BackgroundJobs.RUN_MILLIS);
                boolean shouldRun = false;
                synchronized (active) {
                    JobInfo live = pending();
                    if (!stopped && live != null) {
                        work = prepared;
                        shouldRun = true;
                        startedRun = true;
                        recordStart(NamedBackgroundJobs.this, name, generation, System.currentTimeMillis(), live.isPersisted());
                    }
                }
                if (!shouldRun) {
                    prepared.cancel();
                    return;
                }
                prepared.setProgressListener((completed, total, label) -> {
                    synchronized (active) {
                        if (stopped || pending() == null) return;
                        recordProgress(NamedBackgroundJobs.this, name, generation, completed, total, label);
                    }
                });
                prepared.execute();
                synchronized (active) {
                    if (!stopped && pending() != null) {
                        recordComplete(NamedBackgroundJobs.this, name, generation, System.currentTimeMillis());
                    }
                }
            } catch (Exception error) {
                synchronized (active) {
                    if (!stopped && pending() != null) {
                        if (!startedRun) {
                            JobInfo live = pending();
                            recordStart(NamedBackgroundJobs.this, name, generation, System.currentTimeMillis(),
                                    live != null && live.isPersisted());
                        }
                        String code = prepared == null ? "" : prepared.lastErrorCode();
                        if (code == null || code.isEmpty()) {
                            code = error instanceof TimeoutException ? ERROR_TIMEOUT : ERROR_FAILED;
                        }
                        recordFailure(NamedBackgroundJobs.this, name, generation, code, System.currentTimeMillis());
                    }
                }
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
