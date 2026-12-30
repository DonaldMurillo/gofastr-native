package dev.gofastr.nativeui;

import java.util.*;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import org.json.*;

class ActivityStub {
    static final class Intent {}
    public void startActivityForResult(Intent intent, int requestCode) {}
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {}
}

public final class ActionOpenChecks extends ActivityStub {
    private static final JSONObject checkpointTraces = new JSONObject();
    private final OpenGate opens = new OpenGate();
    private final Map<String,ArrayList<Frame>> stacks = new LinkedHashMap<>();
    private final List<JSONObject> commands = new ArrayList<>();
    private final Set<String> unmounted = new HashSet<>();
    private final Executor snapshots = Runnable::run, workers = Runnable::run;
    private final ReadQueue screenReads = new ReadQueue();
    private final ArrayDeque<Runnable> pendingReads = new ArrayDeque<>();
    private JSONObject nextResponse = new JSONObject(), nextRead;
    private String completeError = "", directError = "";
    private String receiptId = "", lastWrite = "", lastActionID = "";
    private Runnable duringWrite, duringComplete, duringRead, duringBuild;
    private boolean loseReply, loseComplete, committed, leftSinceAction, topResumed = true;
    private final Frame parent = new Frame(), form = new Frame();
    private Frame current = form;
    private String connection = "conn", activeTab = "items", pendingRoute = "";
    private boolean foreground = true, navigationPending, destroyed, viewportEnabled, retainingOpen;
    private int watchGeneration;
    private final Executor watches = Runnable::run;
    private String watchError = "";
    private long foregroundGeneration = 3, clipboardGeneration;
    private int privacyGeneration, tabChoice, builds, writes;
    private ScreenViewport screenViewport, reportedViewport;
    private final Backend backend = new Backend();
    private final Handler main = new Handler();
    private final Services services = new Services();
    private final KeepAwake keepAwake = new KeepAwake();
    private final Orientation orientation = new Orientation();
    private Object presentation;

    private ActionOpenChecks() {
        hello(JSON.object("connection", "conn", "retainingOpen", true));
        check(retainingOpen, "missing retaining support");
        parent.instance = "parent";
        form.instance = "form";
        form.revision = 5;
        form.screen = JSON.object("route", "/new", "form", JSON.object("draft", JSON.object("changed", "Editing")),
                "actions", new JSONArray().put(JSON.object("id", "save", "commit", true)).put(JSON.object("id", "preview")));
        form.values.put("title", "Submitted");
        form.secureControls.put("secret", new FormControls.SecureTextControl(() -> form.secureChanged("secret", "")));
        stack().add(parent);
        stack().add(form);
    }

    private void hello(JSONObject reply) {
        // Hello reply
    }

    private static final class ScreenViewport { JSONObject wire() { return new JSONObject(); } }
    private static final class Backend { String root() { return "/"; } }
    private static final class Services {
        boolean waiting;
        boolean busy() { return waiting; }
        void activityResult(int requestCode, int resultCode, Intent data) {}
    }
    private static final class KeepAwake {
        static final class Scope {}
        Scope capture(Frame f) { return null; }
    }
    private static final class ClipboardAccess { static final class Owner {} }
    private static final class WindowBrightness { static final long INELIGIBLE = -1; }
    private static final class ScreenOrientation { static final long INELIGIBLE = -1; }
    private static final class Orientation { long actionLease(boolean eligible) { return 0; } }
    private static final class Log {
        static void e(String tag, String text, Exception e) { throw new AssertionError(e); }
        static void w(String tag, String text, Exception e) { throw new AssertionError(e); }
    }
    private static final class ReadQueue extends ArrayDeque<Runnable> implements Executor {
        boolean stopped;
        public void execute(Runnable r) { check(!stopped, "read after shutdown"); add(r); }
        void shutdown() { stopped = true; }
    }
    private static final class FormControls {
        static final class SecureTextControl {
            boolean readOnly, disabled;
            final Runnable onClear;
            int clears;
            SecureTextControl(Runnable clear) { onClear = clear; }
            void clear() { clears++; onClear.run(); }
        }
    }
    private static final class AlertDialog {
        static final class Builder {
            Builder(Object owner) {}
            Builder setTitle(String text) { return this; }
            Builder setMessage(String text) { return this; }
            Builder setNegativeButton(String text, java.util.function.BiConsumer<Object,Integer> handler) { return this; }
            Builder setPositiveButton(String text, java.util.function.BiConsumer<Object,Integer> handler) { return this; }
            Builder setNeutralButton(String text, java.util.function.BiConsumer<Object,Integer> handler) { return this; }
            void show() { throw new AssertionError("confirmed write prompted for discard"); }
        }
    }
    private static final class Handler {
        void post(Runnable r) { r.run(); }
        void removeCallbacks(Runnable r) {}
        void postDelayed(Runnable r, long ms) {}
    }
    private static final class ListRenderer { void setInteractive(boolean yes) {} }
    private static final class Errors { void clear(String key) {} }
    private final class Frame {
        String instance = "", dataVersion = "", message = "";
        final List<Submission> savedActions = new ArrayList<>();
        boolean retired, modal, disposed, recovered, recoveringSavedActions, checkpointDeferred, updating, uncertain, busy, settling, watching, viewHasUnsentInput;
        long revision, viewRevision, secureRevision, composerRevision, composerGeneration;
        String composerKey = "";
        JSONObject screen = new JSONObject(), editor, deferredResponse, deferredReply;
        ActionOpen actionOpen;
        Submission continuation;
        Map<String,String> values = new HashMap<>(), secureValues = new HashMap<>();
        Map<String,Long> secureRevisions = new HashMap<>();
        Map<String,FormControls.SecureTextControl> secureControls = new HashMap<>();
        final ListRenderer listRenderer = new ListRenderer();
        final Errors fieldErrors = new Errors();
        final Runnable checkpointTask = () -> checkpoint(this, null);
        boolean composerUpdatingInput, composerSending, composerAutoScrollPending, sendEnabled;
        String composerDismissedTriggerKey, composerLastActionTriggerKey, composerLastQueryKey;
        Object composerActiveTrigger;
        final class Input {
            String text = "";
            void setText(CharSequence value) {
                text = value.toString();
                if (composerChanged()) updateComposerSendState();
            }
            String getText() { return text; }
            void setSelection(int index) {}
            android.text.InputFilter[] getFilters() { return null; }
            void setFilters(android.text.InputFilter[] filters) {}
        }
        Input composerInput = new Input();
        final ComposerEditState composerEdits = new ComposerEditState();
        final ComposerField composerField = new ComposerField() {
            @Override public CharSequence draft() { return composerInput.getText(); }
            // Composer field methods
        String composerSerializedInput() { return composerInput == null ? "" : composerInput.getText(); }
        void insertIntoComposer(JSONObject insert) { composerInput.setText(composerSerializedInput() + insert.optString("text")); }
        void dismissComposerTriggerUI(boolean remember) {}
        void updateComposerSendState() { sendEnabled = canSendComposer(screen.optJSONObject("composer"), composerSerializedInput()); }
        void build() {
            builds++;
            if (duringBuild != null) duringBuild.run();
            if (screen.has("badBuild")) throw new IllegalArgumentException();
        }
        void dispose() { disposed = true; }
        void status(String text) { message = text; }
        boolean hasViewUnsentInput() { return viewHasUnsentInput; }
        void update() {
            JSONObject composer = screen.optJSONObject("composer");
            resetComposerDraft(composer);
            if (composer != null && composerInput == null) composerInput = new Input();
        }
        void scheduleRefresh() {}
        void adoptEditor(JSONObject reply, long revision) {
            if (revision == this.revision && reply.has("editor")) editor = reply.optJSONObject("editor");
        }
        // Frame methods
    }

    private JSONObject command(JSONObject cmd) {
        commands.add(cmd);
        String kind = cmd.optString("kind");
        check("conn".equals(cmd.optString("connection")), "missing connection");
        if (!kind.equals("action")) check(!cmd.has("action") && !cmd.toString().contains("private"), "leaked action input");
        switch (kind) {
            case "open":
                check(nextRead != null, "read bypassed its queue");
                if (duringRead != null) duringRead.run();
                return nextRead;
            case "checkpoint": return JSON.object("editor", JSON.object("canLeave", true));
            case "watch":
                if (!watchError.isEmpty()) {
                    String code = watchError;
                    watchError = "";
                    return JSON.object("error", JSON.object("code", code, "message", "Expired."));
                }
                return JSON.object("dataVersion", "v1");
            case "ack": case "close": return new JSONObject();
            case "action": case "respond": case "file-result": case "service-result":
                writes++;
                lastWrite = cmd.optString("requestId");
                if (duringWrite != null) { duringWrite.run(); duringWrite = null; }
                if (!directError.isEmpty()) {
                    String code = directError;
                    directError = "";
                    return JSON.object("error", JSON.object("code", code, "message", "The confirmation expired."));
                }
                if (loseReply) { loseReply = false; return JSON.object("error", JSON.object("code", "unknown")); }
                return JSON.object("response", nextResponse);
            case "complete":
                check(!lastWrite.isEmpty() && lastWrite.equals(cmd.optString("requestId")), "wrong completion");
                if (duringComplete != null) { duringComplete.run(); duringComplete = null; }
                if (loseComplete) return JSON.object("error", JSON.object("code", "transport"));
                JSONObject response = nextResponse;
                nextResponse = new JSONObject();
                if (response.has("navigation")) receiptId = lastWrite;
                JSONObject reply = JSON.object("response", response, "effectIds", JSON.object("navigation", "nav-1"),
                        "instance", "form", "requestId", lastWrite);
                if (response.has("service")) reply.put("serviceId", "service-1");
                if (response.has("files")) reply.put("fileId", "file-1");
                if (committed) reply.put("committed", true);
                committed = false;
                if (!completeError.isEmpty()) {
                    reply.remove("effectIds");
                    reply.put("error", JSON.object("code", completeError, "message", "The draft could not be stored."));
                    reply.put("editor", JSON.object("dirty", true, "draftStored", completeError.equals("unsaved_changes"),
                            "values", cmd.optJSONObject("values")));
                    completeError = "";
                }
                return reply;
            default: throw new AssertionError(kind);
        }
    }
    private void show(Frame frame) {
        current = frame;
        foregroundGeneration++;
        if (frame.screen.has("badShow")) throw new IllegalArgumentException();
    }
    private ClipboardAccess.Owner clipboardOwner(Frame f) { return null; }
    private boolean orientationForeground(Frame f) { return false; }
    private long eligibleBrightnessGeneration(Frame f) { return 0; }
    private void discardQueuedViewActions(Frame f) {}
    private boolean isFinishing() { return false; }
    private void leave(Frame f, String choice, Runnable r) { throw new AssertionError(choice); }
    private ArrayList<Frame> stack() { return stacks.computeIfAbsent(activeTab, key -> new ArrayList<>()); }
    private void toolbar() { current.updateComposerSendState(); }
    private void refresh(Frame f) {
        open(f.screen.optString("route"), new LinkedHashMap<>(f.values), "refresh", f);
    }
    private void navigate(String route) { throw new AssertionError(route); }
    private void finish() { throw new AssertionError("unexpected finish"); }
    private static void put(JSONObject o, String key, Object value) { o.put(key, value); }
    private void failure(String text, Exception e) { current.status(text); }
    private boolean error(JSONObject reply, Frame frame) {
        if (!reply.has("error")) return false;
        frame.status(reply.getJSONObject("error").optString("message"));
        return true;
    }
    private boolean flushComponentsBeforeCommit(Frame f, String action, java.util.function.Consumer<Boolean> done) {
        return false;
    }

    // Activity methods

    private static void check(boolean ok, String message) { if (!ok) throw new AssertionError(message); }
    private JSONObject navigation(String kind) {
        return JSON.object("navigation", JSON.object("kind", kind, "route", "/items/1"));
    }
    private void begin(String kind, String action) {
        nextResponse = navigation(kind);
        action(form, action, null);
    }
    private void applyMutation(Frame f, JSONObject response, JSONObject reply, JSONObject sent, long actionGeneration,
            long generation, boolean brightness, KeepAwake.Scope scope, ClipboardAccess.Owner owner, long lease, boolean orientation) {
        apply(f, response, reply, actionGeneration, generation, brightness, scope, owner, lease, orientation);
    }
    private void apply(Frame f, JSONObject response, JSONObject reply, long actionGeneration, long generation,
            boolean brightness, KeepAwake.Scope scope, ClipboardAccess.Owner owner, long lease, boolean orientation) {
        // Deferred response
        Map<String,String> effects = JSON.values(reply.optJSONObject("effectIds"));
        // Navigation effects
    }
    private void start(String kind, String action) {
        begin(kind, action);
        check(commands.size() == 2 && screenReads.size() == 1 && navigationPending, "acknowledged before the read");
    }
    private JSONObject deliver(JSONObject reply) {
        nextRead = reply;
        int index = commands.size();
        screenReads.remove().run();
        nextRead = null;
        return commands.get(index);
    }
    private JSONObject destination() { return JSON.object("instance", "next", "screen", JSON.object("route", "/items/1")); }
    private void checkReceipt(String outcome) {
        int count = 0;
        for (JSONObject cmd : commands) {
            if (!"ack".equals(cmd.optString("kind"))) continue;
            JSONObject receipt = cmd.getJSONObject("receipt");
            check("conn".equals(cmd.optString("connection")) && "form".equals(cmd.optString("instance"))
                    && receiptId.equals(cmd.optString("requestId")) && !cmd.has("values"), "receipt source");
            check("nav-1".equals(receipt.optString("id")) && "navigation/v1".equals(receipt.optString("capability"))
                    && outcome.equals(receipt.optString("status")), "incorrect receipt " + receipt);
            count++;
        }
        check(count == 1, "expected one receipt: " + commands);
    }
    private boolean closed(String id) {
        return commands.stream().anyMatch(c -> "close".equals(c.optString("kind")) && id.equals(c.optString("instance")));
    }
    private void success(String kind) {
        form.secureChanged("secret", "private");
        start(kind, "save");
        check(form.secureRevision == 1 && form.secureValues.isEmpty() && form.secureControls.get("secret").clears == 1, "submitted secret was not cleared");
        JSONObject cmd = deliver(destination());
        checkReceipt("completed");
        boolean replace = kind.equals("replace");
        check("/items/1".equals(cmd.optString("route")), "destination route");
        check(replace ? "form".equals(cmd.optString("instance")) : !cmd.has("instance"), "wrong replacement owner");
        check(replace || !retainingOpen ? !cmd.has("retaining") : "form".equals(cmd.optString("retaining")), "wrong retained owner");
        check(!navigationPending && current.instance.equals("next") && current.modal == kind.equals("sheet"), "destination not mounted");
        check(form.disposed == replace && closed("form") == replace && !closed("next"), "closed wrong frame");
        check(!replace || commands.get(3).optString("kind").equals("ack"), "source retired before receipt");
        back();
        check(current == (replace ? parent : form) && form.savedActions.isEmpty(), "Back returned to the wrong state");
    }
    private void legacy(String kind, Object flag) {
        JSONObject operations = JSON.object("navigation/v1", new JSONArray(List.of("deferred-open", "replace")));
        JSONObject reply = JSON.object("connection", "conn", "contract", JSON.object("operations", operations));
        if (flag != null) reply.put("retainingOpen", flag);
        hello(reply);
        check(!retainingOpen, "legacy operations enabled a new open field");
        success(kind);
    }
    private void edited(String kind, boolean secure) {
        start(kind, "save");
        duringRead = () -> {
            if (secure) form.secureChanged("secret", "private");
            else {
                form.changed("title", "Latest", false);
                form.checkpointTask.run();
                JSONObject cp = commands.get(commands.size() - 1);
                check("checkpoint".equals(cp.optString("kind")) && cp.optLong("revision") == 6
                        && "Latest".equals(cp.getJSONObject("values").optString("title")), "read blocked newer checkpoint");
            }
        };
        boolean conflict = !secure && !kind.equals("replace");
        deliver(conflict ? JSON.object("error", JSON.object("code", "conflict")) : destination());
        checkReceipt("cancelled");
        check(current == form && !form.disposed && !navigationPending && closed("next") != conflict && !closed("form") && builds == 0, "lost editor");
        JSONObject cp = commands.stream().filter(c -> c.optString("kind").equals("checkpoint")).findFirst().orElseThrow();
        check("checkpoint".equals(cp.optString("kind")) && "form".equals(cp.optString("instance")) && !cp.toString().contains("private"), "missing checkpoint");
        check(secure ? "private".equals(form.secureValues.get("secret")) : "Latest".equals(cp.getJSONObject("values").optString("title")), "lost typing");
        if (!secure) checkpointTraces.put(kind, new JSONArray(commands));
    }
    private void stale(String kind, String reason) {
        start(kind, "save");
        switch (reason) {
            case "pause": foreground = false; foregroundGeneration++; break;
            case "resume": foregroundGeneration++; break;
            case "frame": current = parent; break;
            case "instance": form.instance = "renewed"; break;
            case "tab": switchTab(JSON.object("id", activeTab)); break;
            case "privacy": privacyGeneration++; cancelOpen(); break;
        }
        JSONObject result = destination();
        result.getJSONObject("screen").put("protection", JSON.object("lockRoute", "/locked"));
        deliver(result);
        checkReceipt("cancelled");
        check(!navigationPending && builds == 0 && !form.disposed && closed("next") && !closed("form"), reason);
        if (!reason.equals("instance")) {
            current = form;
            foreground = true;
            action(form, "save", null);
            check(writes == 1, "interrupted " + kind + " repeated the save after " + reason);
        }
    }
    private void leaving(boolean tab) {
        start("replace", "save");
        if (tab) switchTab(JSON.object("id", "notes", "route", "/notes"));
        else back();
        checkReceipt("cancelled");
        deliver(destination());
        checkReceipt("cancelled");
        check(closed("next") && builds == 0, "stale action took over after departure");
        if (!tab) {
            check(current == parent && closed("form"), "Back failed");
            return;
        }
        check(navigationPending && current == form && !closed("form"), "lost pending tab");
        JSONObject cmd = deliver(JSON.object("instance", "notes", "screen", JSON.object("route", "/notes")));
        check(!cmd.has("instance") && !cmd.has("retaining") && "/notes".equals(cmd.optString("route")), "tab inherited action owner");
        check(!navigationPending && activeTab.equals("notes") && current.instance.equals("notes"), "tab failed");
        switchTab(JSON.object("id", "items"));
        check(current == form && !form.disposed, "tab did not retain form");
    }
    private void interruptedBuild(String kind) {
        start(kind, "save");
        duringBuild = () -> foregroundGeneration++;
        deliver(destination());
        checkReceipt("cancelled");
        check(current == form && stack().size() == 2 && !closed("form") && closed("next"), "mounted after losing foreground");
    }
    private void uncertain(boolean recover) {
        loseReply = recover;
        loseComplete = true;
        begin("push", "save");
        form.secureChanged("secret", "private");
        action(form, "save", null);
        check(form.uncertain && !navigationPending && screenReads.isEmpty() && writes == 1 && commands.size() == 2,
                "replayed an unconfirmed write");
    }
    private void retired(boolean recover) {
        loseReply = recover;
        duringComplete = () -> form.retired = true;
        begin("sheet", "save");
        check(commands.size() == 2 && form.actionOpen == null && screenReads.isEmpty(), "used a retired editor");
    }
    private void failed(String kind, String reason, boolean commit) {
        String action = commit ? "save" : "preview";
        start(kind, action);
        JSONObject result = destination();
        if (reason.equals("error")) result = JSON.object("error", JSON.object("message", "Could not read."), "instance", "form");
        else if (reason.equals("missing")) result.remove("screen");
        else result.getJSONObject("screen").put(reason, true);
        deliver(result);
        checkReceipt("failed");
        check(current == form && stack().size() == 2 && !form.disposed && !navigationPending && !closed("form"), "failed read retired source");
        check(closed("next") == !reason.equals("error"), "orphaned destination");
        check(commit == form.message.startsWith("Saved.") && !form.message.isEmpty(), "wrong save outcome");
        action(form, action, null);
        check(writes == (commit ? 1 : 2), "repeated a write or blocked a noncommit");
        form.changed("title", "Another change", false);
        action(form, action, null);
        check(writes == (commit ? 2 : 3), "blocked new input");
    }
    private void earlyEdit(String kind, boolean secure, boolean recover, boolean duringSettlement) {
        loseReply = recover;
        form.secureChanged("secret", "private");
        Runnable edit = () -> {
            if (secure) form.secureChanged("secret", "private-new");
            else form.changed("title", "Latest", false);
        };
        if (duringSettlement) duringComplete = edit;
        else duringWrite = edit;
        begin(kind, "save");
        checkReceipt("cancelled");
        check(writes == 1 && screenReads.isEmpty() && !navigationPending && current == form && !form.disposed, "replaced newer input");
        check("private".equals(commands.get(0).getJSONObject("values").optString("secret")), "wrong submitted secret");
        check(secure ? "private-new".equals(form.secureValues.get("secret")) : "Latest".equals(form.values.get("title")), "lost newer edit");
        action(form, "save", null);
        check(writes == 2, "newer input did not release save");
    }
    private void continueTask(String step) {
        if (step.equals("service")) settleService(form, "service-1", JSON.object("status", "completed"));
        else if (step.equals("files")) mutate(form, "file-result", JSON.object("fileId", "file-1", "fileResult", JSON.object("status", "completed")), null, null, null);
        else mutate(form, "respond", JSON.object("presentationId", "dialog-1", "choice", "yes"), null, null, null);
    }
    private void continuation(String kind, String step, boolean recover, String pause) {
        if (pause.equals("origin")) duringComplete = () -> foregroundGeneration++;
        nextResponse = JSON.object(step, step.equals("service") ? JSON.object("deviceInfo", new JSONObject()) : new JSONObject());
        loseReply = recover;
        action(form, "preview", null);
        String origin = lastWrite;
        if (pause.equals("between")) foregroundGeneration++;
        if (pause.equals("result")) duringComplete = () -> foregroundGeneration++;
        nextResponse = navigation(kind);
        committed = true;
        loseReply = recover;
        continueTask(step);
        check(!origin.equals(receiptId) && writes == 2, "wrong continuation identity");
        if (pause.isEmpty()) {
            deliver(JSON.object("error", JSON.object("message", "Could not read.")));
            checkReceipt("failed");
        } else {
            checkReceipt("cancelled");
            check(screenReads.isEmpty() && builds == 0 && !navigationPending, "stale open after " + step + " " + pause);
        }
        action(form, "preview", null);
        check(writes == 2 && form.message.startsWith("Saved."), "replayed committed " + step);
        form.changed("title", "Another change", false);
        action(form, "preview", null);
        check(writes == 3, "new edit blocked after " + step);
    }
    private void refused(String step, String code, boolean recover, boolean edit) {
        nextResponse = JSON.object(step, new JSONObject());
        action(form, "preview", null);
        committed = true;
        completeError = code;
        loseReply = recover;
        if (edit) duringComplete = () -> form.changed("title", "Later", false);
        continueTask(step);
        check(!form.uncertain && !form.busy && !form.settling && current == form && !form.disposed
                && !navigationPending && screenReads.isEmpty() && form.continuation == null, "refused " + step);
        check(commands.stream().noneMatch(c -> "ack".equals(c.optString("kind"))), "acked a withheld navigation");
        check(form.message.startsWith("Saved.") && form.message.contains("draft"), "lost commit or failure: " + form.message);
        if (!edit) {
            check(form.editor != null && form.editor.optBoolean("dirty") && "Submitted".equals(form.values.get("title")), "lost dirty editor");
            action(form, "preview", null);
            check(writes == 2, "replayed a committed " + step + " after " + code);
            form.changed("title", "Later", false);
        }
        action(form, "preview", null);
        check(writes == 3 && "Later".equals(commands.get(commands.size() - 2).getJSONObject("values").optString("title")),
                "blocked newer edits after " + step + " " + code);
    }
    private void refusedAfterCommit(String step, String code, boolean recover) {
        Map<String,String> target = Map.of("target", "first");
        nextResponse = JSON.object("presentation", JSON.object("commit", true));
        action(form, "preview", target);
        committed = true;
        nextResponse = JSON.object(step, JSON.object("commit", false));
        continueTask("presentation");
        check(form.continuation != null && form.continuation.saved, "missing intermediate receipt");
        completeError = code;
        loseReply = recover;
        if (step.equals("presentation")) {
            boolean[] dismissed = {false};
            mutate(form, "respond", JSON.object("presentationId", "dialog-2", "choice", "yes"), null,
                    () -> dismissed[0] = true, null);
            check(dismissed[0], "kept a resolved confirmation open");
        } else continueTask(step);
        action(form, "preview", target);
        check(writes == 3, "repeated an earlier write after a later " + code);
        check(!form.uncertain && !form.busy && !form.settling && form.continuation == null
                && form.message.startsWith("Saved.") && form.message.contains("draft"), "lost earlier receipt: " + form.message);
        check(form.editor.optBoolean("dirty") && "Submitted".equals(form.values.get("title"))
                && (!code.equals("unsaved_changes") || form.editor.optBoolean("draftStored")), "lost the dirty form");
        check(screenReads.isEmpty() && commands.stream().noneMatch(c -> "ack".equals(c.optString("kind"))),
                "read or acknowledged a refused replacement");
        action(form, "preview", Map.of("target", "second"));
        action(form, "preview", target);
        check(writes == 4, "guard covered a different target or was cleared by it");
        form.changed("title", "Latest", false);
        action(form, "preview", target);
        check(writes == 5, "blocked changed input after a refused continuation");
    }
    private void directRespondErrorAfterCommit(String code) {
        Map<String,String> target = Map.of("target", "first");
        nextResponse = JSON.object("presentation", JSON.object("commit", true));
        action(form, "preview", target);
        committed = true;
        nextResponse = JSON.object("presentation", JSON.object("commit", false));
        continueTask("presentation");
        check(form.continuation != null && form.continuation.saved, "missing intermediate receipt");
        directError = code;
        boolean[] dismissed = {false};
        mutate(form, "respond", JSON.object("presentationId", "dialog-2", "choice", "yes"), null,
                () -> dismissed[0] = true, null);
        check(dismissed[0], "left confirmation open after direct " + code + " error");
        check(!form.uncertain && form.continuation == null && form.message.startsWith("Saved."),
                "lost saved receipt after direct " + code + ": " + form.message);
        action(form, "preview", target);
        check(writes == 3, "repeated write after direct " + code);
    }
    private void viewInputBlocksReplace() {
        form.screen = JSON.object("route", "/items", "view", new JSONObject(),
                "actions", new JSONArray().put(JSON.object("id", "pin", "commit", true)));
        form.values.clear();
        form.viewHasUnsentInput = true;
        begin("replace", "pin");
        check(current == form && !form.disposed && screenReads.isEmpty(), "replaced screen with unsent view text");
        checkReceipt("cancelled");
        action(form, "pin", null);
        check(writes == 1 && form.message.startsWith("Saved."), "lost pin receipt with unsent view text");
        form.viewHasUnsentInput = false;
        commands.clear();
        nextResponse = navigation("replace");
        action(form, "submit", null);
        deliver(destination());
        checkReceipt("completed");
        check(current != form && form.disposed, "blocked replace after view input cleared");
    }
    private JSONObject liveListScreen(String rowATitle) {
        return JSON.object("route", "/items", "list", JSON.object("rows", new JSONArray()
                .put(JSON.object("id", "a", "title", rowATitle))
                .put(JSON.object("id", "b", "title", "Second"))));
    }
    private void liveWatchRecovery(String watchCode) {
        form.screen = liveListScreen("First");
        form.values.clear();
        form.dataVersion = "v1";
        nextResponse = navigation("push");
        action(form, "archive", Map.of("row", "a"));
        foregroundGeneration++;
        deliver(destination());
        checkReceipt("cancelled");
        check(writes == 1 && form.alreadySaved("archive", Map.of("row", "a")), "missing guard after interrupted row action");
        watchError = watchCode;
        watch(form);
        deliver(JSON.object("instance", "form-2", "revision", 0, "dataVersion", "v2", "screen", liveListScreen("First")));
        check("form-2".equals(form.instance) && form.recovered, "watch did not reopen the live screen");
        action(form, "archive", Map.of("row", "a"));
        check(writes == 1, "automatic " + watchCode + " recovery unlocked the same unchanged row");
        action(form, "archive", Map.of("row", "b"));
        check(writes == 2, "automatic " + watchCode + " recovery blocked a different row");
        action(form, "archive", Map.of("row", "a"));
        check(writes == 2, "acting on row b cleared row a guard");
        // If automatic recovery sees the row itself changed, acting on the updated row is allowed.
        form.recoveringSavedActions = true;
        refresh(form);
        deliver(JSON.object("instance", "form-3", "revision", 0, "dataVersion", "v3", "screen", liveListScreen("First updated")));
        action(form, "archive", Map.of("row", "a"));
        check(writes == 3, "guard stayed stuck after row a changed on recovery");
        // Manual refresh clears prior saved-action guards.
        form.savedActions.clear();
        nextResponse = navigation("push");
        action(form, "archive", Map.of("row", "b"));
        foregroundGeneration++;
        deliver(destination());
        check(writes == 4 && form.alreadySaved("archive", Map.of("row", "b")), "missing second guard");
        refresh(form);
        deliver(JSON.object("instance", "form-4", "revision", 0, "dataVersion", "v4", "screen", liveListScreen("First updated")));
        action(form, "archive", Map.of("row", "b"));
        check(writes == 5, "manual refresh kept stale saved-action guard");
    }
    private void targeted(String kind, boolean recover) {
        form.screen = JSON.object("list", new JSONObject(), "composer", JSON.object("action", "send"));
        form.values.clear();
        Map<String,String> a = new LinkedHashMap<>(Map.of("row", "Aa", "scope", "one"));
        Map<String,String> b = Map.of("row", "BB", "scope", "one");
        nextResponse = navigation(kind);
        committed = true;
        loseReply = recover;
        action(form, "archive", a);
        a.put("row", "BB");
        deliver(JSON.object("error", new JSONObject()));
        checkReceipt("failed");
        action(form, "archive", Map.of("scope", "one", "row", "Aa"));
        check(writes == 1, "replayed row A");
        action(form, "archive", b);
        check(writes == 2 && "BB".equals(commands.get(commands.size() - 2).getJSONObject("values").optString("row")), "blocked row B");
        form.composerInput.setText("private-draft");
        action(form, "archive", Map.of("scope", "one", "row", "Aa"));
        check(writes == 2, "replayed row A after unrelated typing");
        action(form, "archive", Map.of("row", "Aa", "scope", "two"));
        action(form, "archive", null);
        action(form, "unarchive", Map.of("row", "Aa", "scope", "one"));
        check(writes == 5 && "private-draft".equals(form.composerInput.getText()), "blocked distinct action or lost draft");
        action(form, "archive", Map.of("row", "Aa", "scope", "one"));
        check(writes == 5, "another action released row A");
    }
    private void composerReceipt(boolean recover, boolean saved, boolean newer) {
        form.screen = messages("a");
        form.values.clear();
        form.update();
        form.composerInput.setText("private-A");
        committed = saved;
        completeError = saved ? "draft" : "validation";
        loseReply = recover;
        if (newer) duringComplete = () -> form.composerInput.setText("private-B");
        form.submitComposer();
        check(writes == 1 && !form.uncertain && !form.composerSending && !navigationPending, "unsettled send");
        check(form.message.startsWith("Saved.") == saved, "misreported send");
        String expected = newer ? "private-B" : saved ? "" : "private-A";
        check(expected.equals(form.composerSerializedInput()) && form.sendEnabled == (!saved || newer), "wrong composer after " + form.message);
        if (saved && !newer) {
            form.submitComposer();
            check(writes == 1, "replayed a confirmed send with allowEmpty");
            form.composerInput.setText("private-B");
        }
        form.submitComposer();
        check(writes == 2, "blocked a correctable or newer message");
    }
    private void editWithDraft(String kind, boolean recover) {
        form.screen = JSON.object("composer", JSON.object("action", "send", "allowEmpty", true));
        form.values.clear();
        form.composerInput.setText("private-draft");
        check(form.composerEdits.follow("m1", form.composerField), "edit did not begin");
        form.setComposerText("private-edit");
        nextResponse = navigation(kind);
        loseReply = recover;
        form.submitComposer();
        check("m1".equals(commands.get(0).getJSONObject("values").optString("_gfw_composer_edit")), "wrong edit");
        if (kind.equals("replace")) {
            if (!screenReads.isEmpty()) deliver(destination());
            check(current == form && !form.disposed && !closed("form"), "replaced a restored composer draft");
            checkReceipt("cancelled");
            check(form.alreadySaved("send", Map.of("_gfw_composer_edit", "m1")), "re-enabled the confirmed edit");
        } else {
            deliver(JSON.object("error", new JSONObject()));
            checkReceipt("failed");
        }
        check(form.sendEnabled && "private-draft".equals(form.composerInput.getText()), "blocked restored draft after " + kind);
        form.submitComposer();
        JSONObject values = commands.get(commands.size() - 2).getJSONObject("values");
        check(writes == 2 && "private-draft".equals(values.optString("body")) && values.optString("_gfw_composer_edit").isEmpty(),
                "sent restored draft as an edit");
    }
    private void toolbarWithDraft(boolean editing, boolean recover) {
        form.screen = messages("room").put("actions", new JSONArray().put(JSON.object("id", "archive", "commit", true)));
        form.values.clear();
        form.update();
        form.composerInput.setText("private-draft");
        if (editing) {
            form.composerEdits.follow("m1", form.composerField);
            form.setComposerText("");
        }
        loseReply = recover;
        begin("replace", "archive");
        if (!screenReads.isEmpty()) deliver(destination());
        check(current == form && !form.disposed && !navigationPending, "toolbar replaced a pending message");
        checkReceipt("cancelled");
        action(form, "archive", null);
        check(writes == 1 && form.message.startsWith("Saved."), "lost the toolbar receipt");
        if (editing) form.composerEdits.follow("", form.composerField);
        check("private-draft".equals(form.composerSerializedInput()) && form.sendEnabled, "lost the unsent message");
        form.submitComposer();
        check(writes == 2 && form.composerSerializedInput().isEmpty(), "blocked the remaining send");
        action(form, "archive", null);
        check(writes == 2, "sending a draft released the toolbar receipt");
    }
    private void completedComposer(boolean editing, boolean recover) {
        form.screen = messages("room");
        form.values.clear();
        form.update();
        if (editing) form.composerEdits.follow("m1", form.composerField);
        form.composerInput.setText("private-send");
        loseReply = recover;
        nextResponse = navigation("replace");
        form.submitComposer();
        check(form.composerSerializedInput().isEmpty() && navigationPending, "blocked a completed composer");
        deliver(destination());
        checkReceipt("completed");
        check(current != form && form.disposed && closed("form"), "kept a completed composer");
    }
    private JSONObject messages(String key) {
        JSONObject screen = JSON.object("route", "/messages", "text", "Messages");
        if (key != null) {
            JSONObject composer = JSON.object("action", "send", "allowEmpty", true);
            if (!key.isEmpty()) composer.put("draftKey", key);
            screen.put("composer", composer);
        }
        return screen;
    }
    private void reopen(String from, String to, String state) {
        JSONObject original = messages(from);
        form.screen = original;
        form.values.clear();
        form.update();
        if (state.equals("during")) duringRead = () -> form.composerInput.setText("private-draft");
        else if (state.equals("sending")) form.composerSending = true;
        else if (state.equals("continuation")) form.continuation = new Submission(form, "send", Map.of("_gfw_composer_edit", ""), foregroundGeneration);
        else if (!state.equals("empty")) form.composerInput.setText("private-draft");
        if (state.equals("editing") || state.equals("restored")) {
            check(form.composerEdits.follow("m1", form.composerField), "missing edit");
            form.setComposerText("");
            if (state.equals("restored")) form.composerEdits.sent("m1", form.composerField);
        }
        open("/messages", Map.of(), "refresh", form);
        deliver(JSON.object("instance", "next", "screen", messages(to)));
        boolean refused = !state.equals("empty") && !Objects.equals(from, to);
        check(!navigationPending && current == form && !form.disposed && closed("next") == refused && closed("form") != refused,
                "wrong instance retired for " + from + " -> " + to + " " + state);
        if (refused) {
            check(form.screen == original && "form".equals(form.instance) && form.message.contains("reopen"), "replaced a live draft");
        } else check("next".equals(form.instance), "refused compatible refresh");
        if (state.equals("editing")) form.composerEdits.follow("", form.composerField);
        if (state.equals("sending")) check(form.composerSending, "interrupted send");
        else if (state.equals("continuation")) check(!refused || form.continuation != null, "interrupted pending result");
        else check((state.equals("empty") ? "" : "private-draft").equals(form.composerSerializedInput()), "lost draft during reopen");
    }
    private void insert(String key, boolean replaced) {
        form.screen = messages("a");
        form.update();
        form.composerInput.setText("private-draft");
        if (replaced) duringComplete = () -> form.instance = "next";
        nextResponse = JSON.object("screen", messages(key), "composerInsert", JSON.object("text", "-insert"));
        action(form, "attach", null);
        String expected = !"a".equals(key) ? "" : replaced ? "private-draft" : "private-draft-insert";
        check(expected.equals(form.composerSerializedInput()), "insert targeted the wrong composer");
    }
    private void lateSend(boolean hidden, boolean reject, boolean recover) {
        form.screen = messages("a");
        form.update();
        form.composerInput.setText("private-aside");
        form.composerEdits.follow("m1", form.composerField);
        form.setComposerText("private-edit");
        loseReply = recover;
        if (reject) completeError = "validation";
        duringComplete = () -> {
            if (hidden) {
                form.screen = messages(null);
                form.update();
                check(form.composerInput == null && !form.composerEdits.hasEdit(), "hidden composer kept the edit");
            }
            form.screen = messages(hidden ? "a" : "b");
            form.update();
            check(form.composerSerializedInput().isEmpty() && !form.composerEdits.hasEdit() && !form.composerSending,
                    "changed composer inherited a send or draft");
            form.setComposerText("private-new");
            check(form.composerEdits.follow("m1", form.composerField), "reused an edit from a different draft");
            form.setComposerText("private-new-edit");
            form.composerSending = true;
        };
        form.submitComposer();
        check(writes == 1 && form.composerSending && "private-new-edit".equals(form.composerSerializedInput()),
                "old completion affected a new send");
        form.composerEdits.follow("", form.composerField);
        check("private-new".equals(form.composerSerializedInput()), "restored text from another composer");
    }
    private void service(String kind, boolean recover, boolean edit) {
        nextResponse = JSON.object("service", JSON.object("commit", true));
        action(form, "preview", null);
        String origin = lastWrite;
        if (edit) form.secureChanged("secret", "private-new");
        nextResponse = navigation(kind).put("saved", JSON.object("route", "/items/1"));
        loseReply = recover;
        settleService(form, "service-1", JSON.object("status", "completed"));
        check(!origin.equals(receiptId) && writes == 2, "service result reused action identity");
        if (edit) {
            checkReceipt("cancelled");
            check(screenReads.isEmpty() && "private-new".equals(form.secureValues.get("secret")), "lost edits across service");
        } else {
            deliver(JSON.object("error", JSON.object("message", "Could not read.")));
            checkReceipt("failed");
            action(form, "preview", null);
            check(writes == 2 && form.message.startsWith("Saved."), "service save was repeated");
            form.secureChanged("secret", "private-new");
        }
        action(form, "preview", null);
        check(writes == 3, "secure edit did not release service action");
    }
    private void picker(String kind, String mode) {
        nextResponse = JSON.object("files", JSON.object("pick", new JSONObject()));
        if (mode.equals("stale")) duringComplete = () -> foregroundGeneration++;
        action(form, "preview", null);
        services.waiting = true;
        startActivityForResult(new Intent(), 401);
        foregroundGeneration++;
        onActivityResult(mode.equals("unrelated") ? 302 : 401, -1, new Intent());
        if (mode.equals("again")) {
            foregroundGeneration++;
            onActivityResult(401, -1, new Intent());
        }
        services.waiting = false;
        nextResponse = navigation(kind);
        committed = true;
        if (mode.equals("wrong-task"))
            mutate(form, "file-result", JSON.object("fileId", "other", "fileResult", JSON.object("status", "completed")), null, null, null);
        else continueTask("files");
        if (mode.equals("allowed") || mode.equals("interrupted")) {
            boolean interrupted = mode.equals("interrupted");
            if (interrupted) foregroundGeneration++;
            JSONObject next = destination();
            next.getJSONObject("screen").put("protection", JSON.object("lockRoute", "/locked"));
            deliver(next);
            checkReceipt(interrupted ? "cancelled" : "completed");
            check(closed("next") == interrupted && builds == (interrupted ? 0 : 1), "picker return " + mode);
        } else {
            checkReceipt("cancelled");
            check(screenReads.isEmpty() && builds == 0, "unexpected picker return " + mode);
        }
        check(writes == 2, "replayed picker");
    }
    private void permission(boolean matched) {
        nextResponse = JSON.object("service", JSON.object("extension", new JSONObject()));
        action(form, "preview", null);
        services.waiting = true;
        expectSystemResult(401, true);
        foregroundGeneration++;
        receivedSystemResult(401, matched);
        services.waiting = false;
        nextResponse = navigation("sheet");
        continueTask("service");
        if (matched) deliver(destination());
        checkReceipt(matched ? "completed" : "cancelled");
        check(screenReads.isEmpty() && writes == 2, "permission result replayed the service");
    }
    private void credential(String type, String mode, boolean recover) {
        if (mode.equals("stale")) duringComplete = () -> foregroundGeneration++;
        nextResponse = JSON.object("service", JSON.object(type, new JSONObject()));
        action(form, "preview", null);
        foreground = false;
        foregroundGeneration++;
        JSONObject result = JSON.object("status", mode.equals("cancelled") ? "cancelled" : "completed");
        if (!mode.equals("missing")) result.put(type, new JSONObject());
        if (mode.equals("during")) duringComplete = () -> foregroundGeneration++;
        nextResponse = navigation("replace");
        loseReply = recover;
        settleService(form, mode.equals("unrelated") ? "other" : "service-1", result);
        check(screenReads.isEmpty() && form.deferredResponse != null, "read before resume");
        foreground = true;
        applyDeferred(form);
        if (mode.equals("matched")) {
            deliver(destination());
            checkReceipt("completed");
        } else {
            checkReceipt("cancelled");
            check(screenReads.isEmpty() && builds == 0, "revived navigation after " + type + " " + mode);
        }
        check(writes == 2 && form.deferredResponse == null, "replayed credential result");
    }
    private void chained(boolean intermediateCommit, boolean pause) {
        nextResponse = JSON.object("presentation", new JSONObject());
        if (!intermediateCommit) nextResponse.put("saved", JSON.object("route", "/items/1"));
        action(form, "preview", null);
        if (pause) duringComplete = () -> foregroundGeneration++;
        loseReply = committed = intermediateCommit;
        nextResponse = JSON.object("files", new JSONObject());
        continueTask("presentation");
        nextResponse = navigation("push");
        continueTask("files");
        if (pause) check(screenReads.isEmpty(), "revived a chained action");
        else {
            cancelAskedOpen();
            deliver(destination());
        }
        checkReceipt("cancelled");
        action(form, "preview", null);
        check(writes == 3 && form.message.startsWith("Saved."), "lost earlier save across continuations");
    }
    private void replaceAgain() {
        start("replace", "save");
        cancelAskedOpen();
        checkReceipt("cancelled");
        form.changed("title", "Another save", false);
        begin("replace", "save");
        check(writes == 2 && screenReads.size() == 1, "second read could claim the draft before retirement");
        deliver(destination());
        check(closed("next") && !closed("form") && navigationPending && screenReads.size() == 1, "second read lost its source");
        deliver(destination().put("instance", "latest"));
        check("latest".equals(current.instance) && closed("form") && !closed("latest"), "second replacement failed");
    }
    private void multipleSaves() {
        start("push", "save");
        cancelAskedOpen();
        deliver(destination());
        nextResponse = JSON.object("service", JSON.object("commit", true));
        action(form, "preview", null);
        nextResponse = navigation("sheet").put("saved", JSON.object("route", "/items/1"));
        settleService(form, "service-1", JSON.object("status", "completed"));
        deliver(JSON.object("error", JSON.object("message", "Could not read.")));
        action(form, "save", null);
        action(form, "preview", null);
        check(writes == 3, "the other action released a confirmed save");
        form.changed("title", "Changed", false);
        action(form, "save", null);
        action(form, "preview", null);
        check(writes == 5, "editing did not release both actions");
    }
    private void composer(String kind, String when, boolean recover) {
        form.screen = JSON.object("composer", JSON.object("action", "send", "allowEmpty", true));
        form.values.clear();
        form.composerInput.setText("private-A");
        long initial = form.composerRevision;
        loseReply = recover;
        nextResponse = navigation(kind);
        if (when.equals("complete")) duringComplete = () -> form.composerInput.setText("private-B");
        form.submitComposer();
        check(writes == 1 && "private-A".equals(commands.get(0).getJSONObject("values").optString("body")), "first send");
        if (!when.equals("complete")) {
            check(form.composerRevision == initial && form.composerInput.getText().isEmpty(), "clear counted as typing");
            check(screenReads.size() == 1, "send did not start navigation");
            if (when.equals("read")) {
                form.composerInput.setText("private-B");
                check(form.sendEnabled && !navigationPending, "new send waited on obsolete open");
                checkReceipt("cancelled");
            }
            if (when.equals("failed")) deliver(JSON.object("error", new JSONObject()));
        }
        if (when.equals("failed")) {
            checkReceipt("failed");
            check(!form.sendEnabled, "failed open enabled an unchanged send");
            form.submitComposer();
            check(writes == 1, "replayed send");
            form.composerInput.setText("private-B");
        } else {
            checkReceipt("cancelled");
            check(builds == 0, "mounted over composer");
        }
        check(current == form && form.sendEnabled && "private-B".equals(form.composerInput.getText()), "lost or blocked new message");
        form.submitComposer();
        check(writes == 2 && "private-B".equals(commands.get(commands.size() - 2).getJSONObject("values").optString("body")), "second send");
        if (when.equals("read")) {
            deliver(destination());
            checkReceipt("cancelled");
            check(current == form && closed("next") && builds == 0 && form.savedActions.isEmpty(), "stale read took over the second send");
        }
    }
    private void shutdown() {
        start("replace", "save");
        destroyed = true;
        cancelOpen();
        pendingReads.clear();
        snapshots.execute(this::finishScreenReads);
        deliver(destination());
        check(!closed("next") && unmounted.contains("next"), "missing unmounted read");
        screenReads.remove().run();
        check(screenReads.stopped && screenReads.isEmpty() && unmounted.isEmpty() && closed("next") && !closed("form"), "leaked pending destination");
        checkReceipt("cancelled");
    }
    public static void main(String[] args) {
        for (String target : Arrays.asList("a", "b", "", null)) {
            new ActionOpenChecks().insert(target, false);
            for (String state : List.of("typing", "during", "sending", "continuation", "editing", "restored", "empty")) {
                new ActionOpenChecks().reopen("a", target, state);
            }
        }
        new ActionOpenChecks().insert("a", true);
        new ActionOpenChecks().reopen("", "", "typing");
        new ActionOpenChecks().reopen("", "a", "typing");
        new ActionOpenChecks().composerReceipt(false, false, false);
        for (boolean recover : new boolean[]{false, true}) {
            new ActionOpenChecks().uncertain(recover);
            new ActionOpenChecks().retired(recover);
            for (boolean newer : new boolean[]{false, true}) new ActionOpenChecks().composerReceipt(recover, true, newer);
            for (boolean hidden : new boolean[]{false, true}) {
                for (boolean reject : new boolean[]{false, true}) new ActionOpenChecks().lateSend(hidden, reject, recover);
            }
            for (String step : List.of("presentation", "files", "service")) {
                for (String code : List.of("unsaved_changes", "draft", "validation")) {
                    new ActionOpenChecks().refusedAfterCommit(step, code, recover);
                }
                for (String code : List.of("unsaved_changes", "draft")) {
                    for (boolean edit : new boolean[]{false, true}) new ActionOpenChecks().refused(step, code, recover, edit);
                }
            }
        }
        for (boolean matched : new boolean[]{false, true}) new ActionOpenChecks().permission(matched);
        for (String type : List.of("authentication", "passkey")) {
            for (String mode : List.of("matched", "stale", "unrelated", "cancelled", "missing", "during")) {
                for (boolean recover : new boolean[]{false, true}) new ActionOpenChecks().credential(type, mode, recover);
            }
        }
        for (String kind : List.of("push", "sheet", "replace")) {
            for (String mode : List.of("allowed", "stale", "unrelated", "again", "interrupted", "wrong-task")) new ActionOpenChecks().picker(kind, mode);
            for (boolean recover : new boolean[]{false, true}) {
                new ActionOpenChecks().targeted(kind, recover);
                new ActionOpenChecks().editWithDraft(kind, recover);
                for (String when : List.of("read", "complete", "failed")) new ActionOpenChecks().composer(kind, when, recover);
                for (String step : List.of("service", "files", "presentation")) {
                    for (String pause : List.of("origin", "between", "result", "")) new ActionOpenChecks().continuation(kind, step, recover, pause);
                }
                new ActionOpenChecks().service(kind, recover, true);
                new ActionOpenChecks().service(kind, recover, false);
                for (boolean secure : new boolean[]{false, true}) {
                    for (boolean settling : new boolean[]{false, true}) new ActionOpenChecks().earlyEdit(kind, secure, recover, settling);
                }
            }
            for (boolean secure : new boolean[]{false, true}) new ActionOpenChecks().edited(kind, secure);
            new ActionOpenChecks().success(kind);
            for (Object flag : new Object[]{null, false, "true"}) new ActionOpenChecks().legacy(kind, flag);
            new ActionOpenChecks().interruptedBuild(kind);
            for (String reason : List.of("pause", "resume", "frame", "instance", "tab", "privacy")) new ActionOpenChecks().stale(kind, reason);
            for (String reason : List.of("error", "missing", "badBuild", "badShow")) {
                new ActionOpenChecks().failed(kind, reason, true);
                new ActionOpenChecks().failed(kind, reason, false);
            }
        }
        for (boolean recover : new boolean[]{false, true}) {
            for (boolean editing : new boolean[]{false, true}) {
                new ActionOpenChecks().toolbarWithDraft(editing, recover);
                new ActionOpenChecks().completedComposer(editing, recover);
            }
        }
        for (String kind : List.of("pop", "dismiss")) {
            ActionOpenChecks host = new ActionOpenChecks();
            host.begin(kind, "preview");
            host.checkReceipt("completed");
            check(host.current == host.parent && host.closed("form"), kind);
        }
        for (boolean tab : new boolean[]{false, true}) new ActionOpenChecks().leaving(tab);
        for (boolean commit : new boolean[]{false, true}) {
            for (boolean pause : new boolean[]{false, true}) new ActionOpenChecks().chained(commit, pause);
        }
        for (String code : List.of("expired", "superseded", "conflict")) new ActionOpenChecks().directRespondErrorAfterCommit(code);
        new ActionOpenChecks().viewInputBlocksReplace();
        for (String code : List.of("stale", "expired")) new ActionOpenChecks().liveWatchRecovery(code);
        new ActionOpenChecks().replaceAgain();
        new ActionOpenChecks().multipleSaves();
        new ActionOpenChecks().shutdown();
        ActionOpenChecks resumed = new ActionOpenChecks();
        resumed.duringComplete = () -> resumed.foregroundGeneration++;
        resumed.begin("push", "preview");
        resumed.checkReceipt("cancelled");
        check(resumed.screenReads.isEmpty(), "opened for a previous foreground generation");
        System.out.println(checkpointTraces);
    }
}
