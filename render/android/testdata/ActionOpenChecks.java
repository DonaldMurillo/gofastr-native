package dev.gofastr.nativeui;

import java.util.*;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import org.json.*;

public final class ActionOpenChecks {
    private final OpenGate opens = new OpenGate();
    private final Map<String,ArrayList<Frame>> stacks = new LinkedHashMap<>();
    private final List<JSONObject> commands = new ArrayList<>();
    private final Set<String> unmounted = new HashSet<>();
    private final Executor snapshots = Runnable::run, workers = Runnable::run;
    private final ReadQueue screenReads = new ReadQueue();
    private final ArrayDeque<Runnable> pendingReads = new ArrayDeque<>();
    private JSONObject nextResponse = new JSONObject(), nextRead;
    private String receiptId = "", lastWrite = "", lastActionID = "";
    private Runnable duringWrite, duringComplete, duringRead;
    private boolean loseReply, leftSinceAction, topResumed = true;
    private final Frame parent = new Frame(), form = new Frame();
    private Frame current = form;
    private String connection = "conn", activeTab = "items", pendingRoute = "";
    private boolean foreground = true, navigationPending, destroyed, viewportEnabled;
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

    private static final class ScreenViewport { JSONObject wire() { return new JSONObject(); } }
    private static final class Backend { String root() { return "/"; } }
    private static final class Services { boolean busy() { return false; } }
    private static final class KeepAwake {
        static final class Scope {}
        Scope capture(Frame f) { return null; }
    }
    private static final class ClipboardAccess { static final class Owner {} }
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
        final Set<String> savedActions = new HashSet<>();
        boolean retired, modal, disposed, recovered, checkpointDeferred, updating, uncertain, busy, settling;
        long revision, viewRevision, secureRevision;
        JSONObject screen = new JSONObject(), editor;
        ActionOpen actionOpen;
        Submission continuation;
        Map<String,String> values = new HashMap<>(), secureValues = new HashMap<>();
        Map<String,Long> secureRevisions = new HashMap<>();
        Map<String,FormControls.SecureTextControl> secureControls = new HashMap<>();
        final ListRenderer listRenderer = new ListRenderer();
        final Errors fieldErrors = new Errors();
        final Runnable checkpointTask = () -> checkpoint(this, null);
        void build() { builds++; if (screen.has("badBuild")) throw new IllegalArgumentException(); }
        void dispose() { disposed = true; }
        void status(String text) { message = text; }
        void update() {}
        void scheduleRefresh() {}
        void adoptEditor(JSONObject reply, long revision) {}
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
            case "ack": case "close": return new JSONObject();
            case "action": case "respond": case "file-result": case "service-result":
                writes++;
                lastWrite = cmd.optString("requestId");
                if (duringWrite != null) { duringWrite.run(); duringWrite = null; }
                if (loseReply) { loseReply = false; return JSON.object("error", JSON.object("code", "unknown")); }
                return JSON.object("response", nextResponse);
            case "complete":
                check(!lastWrite.isEmpty() && lastWrite.equals(cmd.optString("requestId")), "wrong completion");
                if (duringComplete != null) { duringComplete.run(); duringComplete = null; }
                JSONObject response = nextResponse;
                nextResponse = new JSONObject();
                if (response.has("navigation")) receiptId = lastWrite;
                return JSON.object("response", response, "effectIds", JSON.object("navigation", "nav-1"),
                        "instance", "form", "requestId", lastWrite);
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
    private boolean composerSettledAccepted(JSONObject reply) { return false; }
    private void discardQueuedViewActions(Frame f) {}
    private boolean isFinishing() { return false; }
    private void leave(Frame f, String choice, Runnable r) { throw new AssertionError(choice); }
    private ArrayList<Frame> stack() { return stacks.computeIfAbsent(activeTab, key -> new ArrayList<>()); }
    private void stopWatch() {}
    private void watch(Frame f) {}
    private void toolbar() {}
    private void refresh(Frame f) {}
    private void navigate(String route) { throw new AssertionError(route); }
    private void finish() { throw new AssertionError("unexpected finish"); }
    private static void put(JSONObject o, String key, Object value) { o.put(key, value); }
    private void failure(String text, Exception e) { current.status(text); }
    private boolean error(JSONObject reply, Frame frame) {
        if (!reply.has("error")) return false;
        frame.status(reply.getJSONObject("error").optString("message"));
        return true;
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
        check(!navigationPending && current.instance.equals("next") && current.modal == kind.equals("sheet"), "destination not mounted");
        check(form.disposed == replace && closed("form") == replace && !closed("next"), "closed wrong frame");
        check(!replace || commands.get(3).optString("kind").equals("ack"), "source retired before receipt");
        back();
        check(current == (replace ? parent : form) && form.savedActions.isEmpty(), "Back returned to the wrong state");
    }
    private void edited(boolean secure) {
        start("replace", "save");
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
        deliver(destination());
        checkReceipt("cancelled");
        check(current == form && !form.disposed && !navigationPending && closed("next") && !closed("form") && builds == 0, "lost editor");
        JSONObject cp = commands.get(commands.size() - 1);
        check("checkpoint".equals(cp.optString("kind")) && "form".equals(cp.optString("instance")) && !cp.toString().contains("private"), "missing checkpoint");
        check(secure ? "private".equals(form.secureValues.get("secret")) : "Latest".equals(cp.getJSONObject("values").optString("title")), "lost typing");
        if (!secure) System.out.println(new JSONArray(commands));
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
        check(!cmd.has("instance") && "/notes".equals(cmd.optString("route")), "tab inherited replacement owner");
        check(!navigationPending && activeTab.equals("notes") && current.instance.equals("notes"), "tab failed");
        switchTab(JSON.object("id", "items"));
        check(current == form && !form.disposed, "tab did not retain form");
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
    private void earlyEdit(boolean secure, boolean recover, boolean duringSettlement) {
        loseReply = recover;
        form.secureChanged("secret", "private");
        Runnable edit = () -> {
            if (secure) form.secureChanged("secret", "private-new");
            else form.changed("title", "Latest", false);
        };
        if (duringSettlement) duringComplete = edit;
        else duringWrite = edit;
        begin("replace", "save");
        checkReceipt("cancelled");
        check(writes == 1 && screenReads.isEmpty() && !navigationPending && current == form && !form.disposed, "replaced newer input");
        check("private".equals(commands.get(0).getJSONObject("values").optString("secret")), "wrong submitted secret");
        check(secure ? "private-new".equals(form.secureValues.get("secret")) : "Latest".equals(form.values.get("title")), "lost newer edit");
        action(form, "save", null);
        check(writes == 2, "newer input did not release save");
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
    private void chained() {
        nextResponse = JSON.object("presentation", new JSONObject(), "saved", JSON.object("route", "/items/1"));
        action(form, "preview", null);
        nextResponse = JSON.object("files", new JSONObject());
        mutate(form, "respond", JSON.object("presentationId", "dialog", "choice", "yes"), null, null, null);
        nextResponse = navigation("push");
        mutate(form, "file-result", JSON.object("fileId", "file", "fileResult", JSON.object("status", "completed")), null, null, null);
        cancelAskedOpen();
        deliver(destination());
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
        for (String kind : List.of("push", "sheet", "replace")) {
            new ActionOpenChecks().success(kind);
            for (String reason : List.of("pause", "resume", "frame", "instance", "tab", "privacy")) new ActionOpenChecks().stale(kind, reason);
            for (String reason : List.of("error", "missing", "badBuild", "badShow")) {
                new ActionOpenChecks().failed(kind, reason, true);
                new ActionOpenChecks().failed(kind, reason, false);
            }
            for (boolean recover : new boolean[]{false, true}) new ActionOpenChecks().service(kind, recover, false);
        }
        for (String kind : List.of("pop", "dismiss")) {
            ActionOpenChecks host = new ActionOpenChecks();
            host.begin(kind, "preview");
            host.checkReceipt("completed");
            check(host.current == host.parent && host.closed("form"), kind);
        }
        for (boolean secure : new boolean[]{false, true}) new ActionOpenChecks().edited(secure);
        for (boolean tab : new boolean[]{false, true}) new ActionOpenChecks().leaving(tab);
        for (boolean recover : new boolean[]{false, true}) {
            new ActionOpenChecks().service("replace", recover, true);
            for (boolean secure : new boolean[]{false, true}) {
                for (boolean settling : new boolean[]{false, true}) new ActionOpenChecks().earlyEdit(secure, recover, settling);
            }
        }
        new ActionOpenChecks().chained();
        new ActionOpenChecks().replaceAgain();
        new ActionOpenChecks().multipleSaves();
        new ActionOpenChecks().shutdown();
        ActionOpenChecks resumed = new ActionOpenChecks();
        resumed.duringComplete = () -> resumed.foregroundGeneration++;
        resumed.begin("push", "preview");
        resumed.checkReceipt("cancelled");
        check(resumed.screenReads.isEmpty(), "opened for a previous foreground generation");
    }
}
