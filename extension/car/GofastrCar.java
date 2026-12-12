package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.UiModeManager;
import android.content.Context;
import android.content.res.Configuration;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Set;
import java.util.function.Consumer;
import java.util.function.Supplier;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Native Android service extension adapter for {@code gofastr.car/v1} (adapter
 * API 2).
 *
 * <p>Compiles against standard Android SDK API 24+ with zero external
 * dependencies. Applications integrating Android Auto's Car App Library wire
 * their {@code ScreenManager}/{@code Session} callbacks through
 * {@link CarHostBridge} and session-scoped callbacks without
 * adding Play or Jetpack dependencies to GoFastr core.
 */
public final class GofastrCar implements Extensions.ServiceFactory {
    /** Host integration seam for Android Auto Car App Library binding. */
    public interface CarHostBridge extends CarTemplatePolicy.HostBridge {}

    private static final Set<String> REQUEST_KEYS = new HashSet<>(Arrays.asList(
            "operation", "template", "eventId"));
    private static final Set<String> TEMPLATE_KEYS = new HashSet<>(Arrays.asList(
            "id", "kind", "title", "items", "emptyText", "gridItems", "message", "paneRows", "actions"));
    private static final Set<String> LIST_ITEM_KEYS = new HashSet<>(Arrays.asList(
            "id", "title", "subtitle", "actionId"));
    private static final Set<String> GRID_ITEM_KEYS = new HashSet<>(Arrays.asList(
            "id", "title", "actionId"));
    private static final Set<String> PANE_ROW_KEYS = new HashSet<>(Arrays.asList(
            "id", "title", "subtitle"));
    private static final Set<String> ACTION_KEYS = new HashSet<>(Arrays.asList(
            "id", "label", "primary"));

    private static final Object SHARED_LOCK = new Object();
    private static final Set<CarTemplatePolicy.HostBridge> RELEASING_BRIDGES =
            Collections.newSetFromMap(new IdentityHashMap<>());
    private static CarTemplatePolicy sharedPolicy = new CarTemplatePolicy(null);

    private final Supplier<CarTemplatePolicy> policy;

    /** Public no-argument constructor required by the generated extension catalog. */
    public GofastrCar() {
        this.policy = GofastrCar::sharedPolicy;
    }

    /** Constructs an isolated adapter instance backed by a dedicated policy. */
    public GofastrCar(CarTemplatePolicy policy) {
        Objects.requireNonNull(policy, "policy");
        this.policy = () -> policy;
    }

    /** Returns the process-shared policy used by the default catalog instance. */
    private static CarTemplatePolicy sharedPolicy() {
        synchronized (SHARED_LOCK) {
            return sharedPolicy;
        }
    }

    /**
     * Installs the bridge and returns a session factory bound to this installation.
     * Call it once per host session, when wiring that session's callbacks.
     * A bridge can be reused after its previous teardown returns.
     */
    public static Supplier<CarTemplatePolicy.Session> installHostBridge(CarHostBridge bridge) {
        CarTemplatePolicy previous;
        CarTemplatePolicy installed;
        boolean releasePrevious;
        synchronized (SHARED_LOCK) {
            if (RELEASING_BRIDGES.contains(bridge)) {
                throw new IllegalStateException("The host bridge is still being released.");
            }
            previous = sharedPolicy;
            if (!previous.isDisposed() && previous.bridge() == bridge) {
                return previous::newSession;
            }
            installed = new CarTemplatePolicy(bridge);
            releasePrevious = beginSharedRelease(previous);
            sharedPolicy = installed;
        }
        if (releasePrevious) {
            finishSharedRelease(previous);
        }
        return installed::newSession;
    }

    /** Clears the installed host bridge from the process-shared adapter. */
    public static void clearHostBridge() {
        installHostBridge(null);
    }

    /** Tears down the shared policy and resets session, stack, and inbox state. */
    public static void teardown() {
        CarTemplatePolicy previous;
        synchronized (SHARED_LOCK) {
            previous = sharedPolicy;
            if (!beginSharedRelease(previous)) {
                return;
            }
        }
        finishSharedRelease(previous);
    }

    private static boolean beginSharedRelease(CarTemplatePolicy previous) {
        if (!previous.dispose()) {
            return false;
        }
        if (previous.bridge() != null) {
            RELEASING_BRIDGES.add(previous.bridge());
        }
        return true;
    }

    private static void finishSharedRelease(CarTemplatePolicy previous) {
        try {
            previous.releaseBridge();
        } finally {
            synchronized (SHARED_LOCK) {
                RELEASING_BRIDGES.remove(previous.bridge());
            }
        }
    }

    @Override
    public Map<String, String> capabilities(ExtensionHost host) {
        return Collections.singletonMap(
                CarTemplatePolicy.CAPABILITY,
                policy.get().capabilityState(isInCarUiMode(host)));
    }

    /** Returns honestly supported operations without prompting or starting sessions. */
    public List<String> operations(ExtensionHost host) {
        return policy.get().operations(isInCarUiMode(host));
    }

    @Override
    public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        return operationGroup(operations(host));
    }

    @Override
    public Extensions.Discovery discover(ExtensionHost host) {
        List<String> ops = operations(host);
        return new Extensions.Discovery(
                Collections.singletonMap(CarTemplatePolicy.CAPABILITY, ops.isEmpty() ? "unavailable" : "available"),
                operationGroup(ops));
    }

    private static Map<String, List<String>> operationGroup(List<String> operations) {
        return operations.isEmpty() ? Collections.emptyMap()
                : Collections.singletonMap(CarTemplatePolicy.CAPABILITY, operations);
    }

    @Override
    public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception {
        CarTemplatePolicy current = policy.get();
        CarTemplatePolicy.Request parsed;
        try {
            parsed = parseRequest(request);
        } catch (IllegalArgumentException | JSONException error) {
            result.accept(errorOutcome("failed", error.getMessage()));
            return;
        }
        CarTemplatePolicy.Outcome outcome = current.execute(parsed, isInCarUiMode(host));
        result.accept(encodeOutcome(outcome));
    }

    private static boolean isInCarUiMode(ExtensionHost host) {
        if (host == null) {
            return false;
        }
        Activity activity = host.activity();
        if (activity == null) {
            return false;
        }
        Object service = activity.getSystemService(Context.UI_MODE_SERVICE);
        if (!(service instanceof UiModeManager)) {
            return false;
        }
        return ((UiModeManager) service).getCurrentModeType() == Configuration.UI_MODE_TYPE_CAR;
    }

    private static CarTemplatePolicy.Request parseRequest(JSONObject json) throws JSONException {
        if (json == null) {
            throw new IllegalArgumentException("Car request payload is required.");
        }
        requireAllowedKeys(json, REQUEST_KEYS, "request");
        String operation = optionalString(json, "operation");
        String eventId = optionalString(json, "eventId");
        CarTemplatePolicy.Template template = null;
        if (json.has("template") && !json.isNull("template")) {
            Object raw = json.get("template");
            if (!(raw instanceof JSONObject)) {
                throw new IllegalArgumentException("Template must be a JSON object.");
            }
            template = parseTemplate((JSONObject) raw);
        }
        return new CarTemplatePolicy.Request(operation, template, eventId);
    }

    private static CarTemplatePolicy.Template parseTemplate(JSONObject json) throws JSONException {
        requireAllowedKeys(json, TEMPLATE_KEYS, "template");
        String id = optionalString(json, "id");
        String kind = optionalString(json, "kind");
        String title = optionalString(json, "title");
        String emptyText = optionalString(json, "emptyText");
        String message = optionalString(json, "message");

        List<CarTemplatePolicy.ListItem> items = parseListItems(optionalArray(json, "items"));
        List<CarTemplatePolicy.GridItem> gridItems = parseGridItems(optionalArray(json, "gridItems"));
        List<CarTemplatePolicy.PaneRow> paneRows = parsePaneRows(optionalArray(json, "paneRows"));
        List<CarTemplatePolicy.Action> actions = parseActions(optionalArray(json, "actions"));

        return new CarTemplatePolicy.Template(
                id, kind, title, items, emptyText, gridItems, message, paneRows, actions);
    }

    private static List<CarTemplatePolicy.ListItem> parseListItems(JSONArray array) throws JSONException {
        if (array == null) {
            return Collections.emptyList();
        }
        List<CarTemplatePolicy.ListItem> items = new ArrayList<>(array.length());
        for (int i = 0; i < array.length(); i++) {
            JSONObject obj = requireObjectElement(array, i, "items");
            requireAllowedKeys(obj, LIST_ITEM_KEYS, "list item");
            items.add(new CarTemplatePolicy.ListItem(
                    optionalString(obj, "id"),
                    optionalString(obj, "title"),
                    optionalString(obj, "subtitle"),
                    optionalString(obj, "actionId")));
        }
        return items;
    }

    private static List<CarTemplatePolicy.GridItem> parseGridItems(JSONArray array) throws JSONException {
        if (array == null) {
            return Collections.emptyList();
        }
        List<CarTemplatePolicy.GridItem> items = new ArrayList<>(array.length());
        for (int i = 0; i < array.length(); i++) {
            JSONObject obj = requireObjectElement(array, i, "gridItems");
            requireAllowedKeys(obj, GRID_ITEM_KEYS, "grid item");
            items.add(new CarTemplatePolicy.GridItem(
                    optionalString(obj, "id"),
                    optionalString(obj, "title"),
                    optionalString(obj, "actionId")));
        }
        return items;
    }

    private static List<CarTemplatePolicy.PaneRow> parsePaneRows(JSONArray array) throws JSONException {
        if (array == null) {
            return Collections.emptyList();
        }
        List<CarTemplatePolicy.PaneRow> rows = new ArrayList<>(array.length());
        for (int i = 0; i < array.length(); i++) {
            JSONObject obj = requireObjectElement(array, i, "paneRows");
            requireAllowedKeys(obj, PANE_ROW_KEYS, "pane row");
            rows.add(new CarTemplatePolicy.PaneRow(
                    optionalString(obj, "id"),
                    optionalString(obj, "title"),
                    optionalString(obj, "subtitle")));
        }
        return rows;
    }

    private static List<CarTemplatePolicy.Action> parseActions(JSONArray array) throws JSONException {
        if (array == null) {
            return Collections.emptyList();
        }
        List<CarTemplatePolicy.Action> actions = new ArrayList<>(array.length());
        for (int i = 0; i < array.length(); i++) {
            JSONObject obj = requireObjectElement(array, i, "actions");
            requireAllowedKeys(obj, ACTION_KEYS, "action");
            actions.add(new CarTemplatePolicy.Action(
                    optionalString(obj, "id"),
                    optionalString(obj, "label"),
                    optionalBoolean(obj, "primary")));
        }
        return actions;
    }

    private static void requireAllowedKeys(JSONObject json, Set<String> allowed, String scope) {
        Iterator<String> keys = json.keys();
        while (keys.hasNext()) {
            String key = keys.next();
            if (!allowed.contains(key)) {
                throw new IllegalArgumentException("Unknown field in car " + scope + ".");
            }
        }
    }

    private static String optionalString(JSONObject json, String key) throws JSONException {
        if (!json.has(key) || json.isNull(key)) {
            return "";
        }
        Object raw = json.get(key);
        if (!(raw instanceof String)) {
            throw new IllegalArgumentException("Field " + key + " must be a string.");
        }
        return (String) raw;
    }

    private static boolean optionalBoolean(JSONObject json, String key) throws JSONException {
        if (!json.has(key) || json.isNull(key)) {
            return false;
        }
        Object raw = json.get(key);
        if (!(raw instanceof Boolean)) {
            throw new IllegalArgumentException("Field " + key + " must be a boolean.");
        }
        return (Boolean) raw;
    }

    private static JSONArray optionalArray(JSONObject json, String key) throws JSONException {
        if (!json.has(key) || json.isNull(key)) {
            return null;
        }
        Object raw = json.get(key);
        if (!(raw instanceof JSONArray)) {
            throw new IllegalArgumentException("Field " + key + " must be a JSON array.");
        }
        return (JSONArray) raw;
    }

    private static JSONObject requireObjectElement(JSONArray array, int index, String field) throws JSONException {
        Object raw = array.get(index);
        if (!(raw instanceof JSONObject)) {
            throw new IllegalArgumentException("Elements of " + field + " must be JSON objects.");
        }
        return (JSONObject) raw;
    }

    private static JSONObject encodeOutcome(CarTemplatePolicy.Outcome outcome) throws JSONException {
        if (!"completed".equals(outcome.status) || outcome.result == null) {
            return errorOutcome(outcome.status, outcome.message);
        }
        CarTemplatePolicy.Snapshot snap = outcome.result;
        JSONObject body = new JSONObject()
                .put("available", snap.available)
                .put("connected", snap.connected)
                .put("state", snap.state)
                .put("stackDepth", snap.stackDepth)
                .put("pendingEvents", snap.pendingEvents);
        if (!snap.sessionId.isEmpty()) {
            body.put("sessionId", snap.sessionId);
        }
        if (snap.hasAppliedField) {
            body.put("applied", snap.applied);
        }
        if (snap.hasEventFields) {
            body.put("hasEvent", snap.hasEvent);
            if (snap.hasEvent && snap.event != null) {
                body.put("event", encodeEvent(snap.event));
            }
        }
        if (snap.hasAcknowledgedField) {
            body.put("acknowledged", snap.acknowledged);
        }
        return new JSONObject()
                .put("status", "completed")
                .put("result", body);
    }

    private static JSONObject encodeEvent(CarTemplatePolicy.Event event) throws JSONException {
        JSONObject obj = new JSONObject()
                .put("id", event.id)
                .put("sessionId", event.sessionId)
                .put("kind", event.kind)
                .put("timestampMillis", event.timestampMillis);
        if (!event.actionId.isEmpty()) {
            obj.put("actionId", event.actionId);
        }
        if (!event.templateId.isEmpty()) {
            obj.put("templateId", event.templateId);
        }
        return obj;
    }

    private static JSONObject errorOutcome(String status, String message) throws JSONException {
        JSONObject obj = new JSONObject().put("status", status != null ? status : "failed");
        if (message != null && !message.isEmpty()) {
            obj.put("message", message);
        }
        return obj;
    }
}
