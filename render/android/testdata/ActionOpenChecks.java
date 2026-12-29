package dev.gofastr.nativeui;

import java.util.*;
import java.util.function.Consumer;
import org.json.*;

public final class ActionOpenChecks {
    private final OpenGate opens = new OpenGate();
    private final Map<String,ArrayList<Frame>> stacks = new LinkedHashMap<>();
    private final List<JSONObject> commands = new ArrayList<>();
    private final Deque<Consumer<JSONObject>> reads = new ArrayDeque<>();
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
    private Object presentation;

    private ActionOpenChecks() {
        parent.instance = "parent";
        form.instance = "form";
        form.revision = 5;
        form.screen = JSON.object("route", "/new", "form", JSON.object("draft", JSON.object("changed", "Editing")),
                "actions", new JSONArray().put(JSON.object("id", "save", "commit", true)).put(JSON.object("id", "preview")));
        form.values.put("title", "Submitted");
        stack().add(parent);
        stack().add(form);
    }

    private static final class ScreenViewport { JSONObject wire() { return new JSONObject(); } }
    private static final class Backend { String root() { return "/"; } }
    private static final class Services { boolean busy() { return false; } }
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
    private static final class Handler { void removeCallbacks(Runnable r) {} void postDelayed(Runnable r, long ms) {} }
    private static final class ListRenderer { void setInteractive(boolean yes) {} }
    private static final class Errors { void clear(String key) {} }
    private final class Frame {
        String instance = "", dataVersion = "", savedAction = "", message = "";
        boolean retired, modal, disposed, recovered, checkpointDeferred, updating, uncertain, busy;
        long revision, viewRevision, secureRevision;
        JSONObject screen = new JSONObject(), editor;
        ActionOpen actionOpen;
        Map<String,String> values = new HashMap<>(), secureValues = new HashMap<>();
        Map<String,Long> secureRevisions = new HashMap<>();
        final ListRenderer listRenderer = new ListRenderer();
        final Errors fieldErrors = new Errors();
        final Runnable checkpointTask = () -> checkpoint(this, null);
        void build() { builds++; if (screen.has("badBuild")) throw new IllegalArgumentException(); }
        void dispose() { disposed = true; }
        void status(String text) { message = text; }
        void update() {}
        void scheduleRefresh() {}
        // Frame methods
    }

    private void shortCall(JSONObject command, Consumer<JSONObject> callback) {
        commands.add(command);
        if ("open".equals(command.optString("kind"))) reads.add(callback);
    }
    private void show(Frame frame) {
        current = frame;
        foregroundGeneration++;
        if (frame.screen.has("badShow")) throw new IllegalArgumentException();
    }
    private void checkpoint(Frame frame, Consumer<JSONObject> done) {
        commands.add(JSON.object("kind", "checkpoint", "instance", frame.instance, "revision", frame.revision, "values", new JSONObject(frame.values)));
        if (done != null) done.accept(JSON.object("editor", JSON.object("canLeave", true)));
    }
    private void mutate(Frame f, String kind, JSONObject extras, Map<String,String> values, Runnable accepted, Runnable rejected) {
        // Mutation guard
        writes++;
    }
    private boolean canAct(Frame frame) { return frame == current && !navigationPending; }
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
    private void begin(String kind, String action, long revision, long generation) {
        JSONObject sent = JSON.object("kind", "action", "instance", "form", "requestId", "save-1", "action", action);
        JSONObject response = JSON.object("navigation", JSON.object("kind", kind, "route", "/items/1"));
        JSONObject reply = JSON.object("response", response, "effectIds", JSON.object("navigation", "nav-1"), "instance", "form", "requestId", "save-1");
        fenceNavigation(form, response, reply, revision, sent, generation);
        applyNavigation(form, response, reply);
    }
    private void applyNavigation(Frame f, JSONObject response, JSONObject reply) {
        Map<String,String> effects = JSON.values(reply.optJSONObject("effectIds"));
        // Navigation effects
    }
    private void start(String kind, String action) {
        begin(kind, action, form.revision, foregroundGeneration);
        check(commands.size() == 1 && reads.size() == 1 && navigationPending, "acknowledged before the read");
        JSONObject cmd = commands.get(0);
        check("/items/1".equals(cmd.optString("route")), "destination route");
        check("replace".equals(kind) ? "form".equals(cmd.optString("instance")) : !cmd.has("instance"), "wrong replacement owner");
    }
    private JSONObject destination() { return JSON.object("instance", "next", "screen", JSON.object("route", "/items/1")); }
    private void checkReceipt(String outcome) {
        int count = 0;
        for (JSONObject cmd : commands) {
            if (!"ack".equals(cmd.optString("kind"))) continue;
            JSONObject receipt = cmd.getJSONObject("receipt");
            check("conn".equals(cmd.optString("connection")) && "form".equals(cmd.optString("instance"))
                    && "save-1".equals(cmd.optString("requestId")) && !cmd.has("values"), "receipt source");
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
        start(kind, "save");
        reads.remove().accept(destination());
        checkReceipt("completed");
        boolean replace = kind.equals("replace");
        check(!navigationPending && current.instance.equals("next") && current.modal == kind.equals("sheet"), "destination not mounted");
        check(form.disposed == replace && closed("form") == replace && !closed("next"), "closed wrong frame");
        check(!replace || commands.get(1).optString("kind").equals("ack"), "source retired before receipt");
        back();
        check(current == (replace ? parent : form), "Back returned to the wrong screen");
    }
    private void edited(boolean secure) {
        start("replace", "save");
        if (secure) form.secureChanged("secret", "private"); else form.changed("title", "Latest", false);
        reads.remove().accept(destination());
        checkReceipt("cancelled");
        check(current == form && !form.disposed && !navigationPending && closed("next") && !closed("form") && builds == 0, "lost editor");
        JSONObject cp = commands.get(commands.size() - 1);
        check("checkpoint".equals(cp.optString("kind")) && "form".equals(cp.optString("instance")) && !cp.toString().contains("private"), "missing checkpoint");
        check(secure ? "private".equals(form.secureValues.get("secret")) : "Latest".equals(cp.getJSONObject("values").optString("title")), "lost typing");
    }
    private void stale(String reason) {
        start("replace", "save");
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
        reads.remove().accept(result);
        checkReceipt("cancelled");
        check(!navigationPending && builds == 0 && !form.disposed && closed("next") && !closed("form"), reason);
    }
    private void leaving(boolean tab) {
        start("replace", "save");
        if (tab) switchTab(JSON.object("id", "notes", "route", "/notes"));
        else back();
        checkReceipt("cancelled");
        reads.remove().accept(destination());
        checkReceipt("cancelled");
        check(closed("next") && builds == 0, "stale action took over after departure");
        if (!tab) {
            check(current == parent && closed("form"), "Back failed");
            return;
        }
        check(navigationPending && current == form && !closed("form"), "lost pending tab");
        check(!commands.get(commands.size() - 2).has("instance"), "tab inherited replacement owner");
        reads.remove().accept(JSON.object("instance", "notes", "screen", JSON.object("route", "/notes")));
        check(!navigationPending && activeTab.equals("notes") && current.instance.equals("notes"), "tab failed");
        switchTab(JSON.object("id", "items"));
        check(current == form && !form.disposed, "tab did not retain form");
    }
    private void failed(String reason, boolean commit) {
        String action = commit ? "save" : "preview";
        start("replace", action);
        JSONObject result = destination();
        if (reason.equals("error")) result = JSON.object("error", JSON.object("message", "Could not read."), "instance", "form");
        else if (reason.equals("missing")) result.remove("screen");
        else result.getJSONObject("screen").put(reason, true);
        reads.remove().accept(result);
        checkReceipt("failed");
        check(current == form && stack().size() == 2 && !form.disposed && !navigationPending && !closed("form"), "failed read retired source");
        check(closed("next") == !reason.equals("error"), "orphaned destination");
        check(commit == form.message.startsWith("Saved.") && !form.message.isEmpty(), "wrong save outcome");
        action(form, action, null);
        check(writes == (commit ? 0 : 1), "repeated a write or blocked a noncommit");
        form.changed("title", "Another change", false);
        action(form, action, null);
        check(writes == (commit ? 1 : 2), "blocked new input");
    }
    public static void main(String[] args) {
        for (String kind : List.of("push", "sheet", "replace")) new ActionOpenChecks().success(kind);
        for (String kind : List.of("pop", "dismiss")) {
            ActionOpenChecks host = new ActionOpenChecks();
            host.begin(kind, "preview", 5, 3);
            host.checkReceipt("completed");
            check(host.current == host.parent && host.closed("form"), kind);
        }
        for (boolean secure : new boolean[]{false, true}) new ActionOpenChecks().edited(secure);
        for (String reason : List.of("pause", "resume", "frame", "instance", "tab", "privacy")) new ActionOpenChecks().stale(reason);
        for (boolean tab : new boolean[]{false, true}) new ActionOpenChecks().leaving(tab);
        for (String reason : List.of("error", "missing", "badBuild", "badShow")) {
            new ActionOpenChecks().failed(reason, true);
            new ActionOpenChecks().failed(reason, false);
        }
        ActionOpenChecks early = new ActionOpenChecks();
        early.begin("replace", "save", 4, 3);
        early.checkReceipt("cancelled");
        check(early.reads.isEmpty(), "opened after typing during complete");
        ActionOpenChecks resumed = new ActionOpenChecks();
        resumed.begin("push", "preview", 5, 2);
        resumed.checkReceipt("cancelled");
        check(resumed.reads.isEmpty(), "opened for a previous foreground generation");
    }
}
