package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.Deque;
import java.util.Iterator;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Objects;
import java.util.Set;
import java.util.function.Consumer;
import java.util.function.LongSupplier;

/**
 * Pure-Java distraction-optimization validator, 5-deep template stack machine,
 * session lifecycle tracker, action-ID allowlist filter, and 32-entry FIFO
 * event inbox for {@code gofastr.car/v1}.
 *
 * <p>Contains zero Android framework or external library dependencies so it can
 * be compiled and verified directly on the host JVM as well as against the
 * Android SDK.
 */
public final class CarTemplatePolicy {
    public static final String CAPABILITY = "gofastr.car/v1";

    public static final int MAX_STACK_DEPTH = 5;
    public static final int MAX_LIST_ITEMS = 12;
    public static final int MAX_GRID_ITEMS = 8;
    public static final int MAX_PANE_ROWS = 4;
    public static final int MAX_ACTIONS = 2;
    public static final int MAX_TITLE_BYTES = 64;
    public static final int MAX_SUBTITLE_BYTES = 96;
    public static final int MAX_GRID_TITLE_BYTES = 48;
    public static final int MAX_ACTION_LABEL_BYTES = 48;
    public static final int MAX_EMPTY_TEXT_BYTES = 128;
    public static final int MAX_MESSAGE_BYTES = 240;
    public static final int MAX_INBOX_EVENTS = 32;

    public static final String KIND_LIST = "list";
    public static final String KIND_GRID = "grid";
    public static final String KIND_MESSAGE = "message";
    public static final String KIND_PANE = "pane";

    public static final String STATE_DISCONNECTED = "disconnected";
    public static final String STATE_CONNECTED = "connected";
    public static final String STATE_FOREGROUND = "foreground";
    public static final String STATE_BACKGROUND = "background";

    public static final String EVENT_CONNECTED = "connected";
    public static final String EVENT_DISCONNECTED = "disconnected";
    public static final String EVENT_FOREGROUND = "foreground";
    public static final String EVENT_BACKGROUND = "background";
    public static final String EVENT_ACTION = "action";
    public static final String EVENT_TEMPLATE_POPPED = "template-popped";

    public static final String OP_STATUS = "status";
    public static final String OP_SET_ROOT = "set-root";
    public static final String OP_PUSH = "push";
    public static final String OP_POP = "pop";
    public static final String OP_POP_TO_ROOT = "pop-to-root";
    public static final String OP_UPDATE = "update";
    public static final String OP_NEXT_EVENT = "next-event";
    public static final String OP_ACKNOWLEDGE = "acknowledge";

    public static final List<String> ALL_OPERATIONS = Collections.unmodifiableList(Arrays.asList(
            OP_STATUS,
            OP_SET_ROOT,
            OP_PUSH,
            OP_POP,
            OP_POP_TO_ROOT,
            OP_UPDATE,
            OP_NEXT_EVENT,
            OP_ACKNOWLEDGE));

    private static final char[] HEX = "0123456789abcdef".toCharArray();

    /** Injectable seam for host Android Auto Car App Library integration. */
    public interface HostBridge {
        /** Read-only availability check; must never start a session or prompt. */
        boolean isProjectionAvailable();

        /**
         * Applies the validated stack to the given host session. Wire each screen's
         * listeners to its RenderedTemplate and return true if the host applied the stack.
         */
        boolean applyStack(Session session, String operation, List<RenderedTemplate> stack);

        /** Releases any host bridge resources during teardown. */
        default void onTeardown() {}
    }

    /** Generates 32-character lowercase hexadecimal tokens for opaque IDs. */
    public interface IdGenerator {
        String nextHex32();
    }

    /** Lifecycle callbacks for one projection session on the installed bridge. */
    public final class Session {
        private Session() {}

        public boolean onConnected() {
            return CarTemplatePolicy.this.onConnected(this);
        }

        public boolean onForeground() {
            return onVisibilityChanged(this, STATE_FOREGROUND, EVENT_FOREGROUND);
        }

        public boolean onBackground() {
            return onVisibilityChanged(this, STATE_BACKGROUND, EVENT_BACKGROUND);
        }

        public boolean onDisconnected() {
            return CarTemplatePolicy.this.onDisconnected(this);
        }
    }

    /** Callback identity for one rendered instance of a validated template. */
    public final class RenderedTemplate {
        public final Template template;

        private RenderedTemplate(Template template) {
            this.template = template;
        }

        public boolean onAction(String actionId) {
            return CarTemplatePolicy.this.onAction(this, actionId);
        }

        public boolean onHeadUnitPop() {
            return CarTemplatePolicy.this.onHeadUnitPop(this);
        }
    }

    public static final class ListItem {
        public final String id;
        public final String title;
        public final String subtitle;
        public final String actionId;

        public ListItem(String id, String title, String subtitle, String actionId) {
            this.id = id != null ? id : "";
            this.title = title != null ? title : "";
            this.subtitle = subtitle != null ? subtitle : "";
            this.actionId = actionId != null ? actionId : "";
        }
    }

    public static final class GridItem {
        public final String id;
        public final String title;
        public final String actionId;

        public GridItem(String id, String title, String actionId) {
            this.id = id != null ? id : "";
            this.title = title != null ? title : "";
            this.actionId = actionId != null ? actionId : "";
        }
    }

    public static final class PaneRow {
        public final String id;
        public final String title;
        public final String subtitle;

        public PaneRow(String id, String title, String subtitle) {
            this.id = id != null ? id : "";
            this.title = title != null ? title : "";
            this.subtitle = subtitle != null ? subtitle : "";
        }
    }

    public static final class Action {
        public final String id;
        public final String label;
        public final boolean primary;

        public Action(String id, String label, boolean primary) {
            this.id = id != null ? id : "";
            this.label = label != null ? label : "";
            this.primary = primary;
        }
    }

    public static final class Template {
        public final String id;
        public final String kind;
        public final String title;
        public final List<ListItem> items;
        public final String emptyText;
        public final List<GridItem> gridItems;
        public final String message;
        public final List<PaneRow> paneRows;
        public final List<Action> actions;
        private final Set<String> allowedActionIds;

        public Template(
                String id,
                String kind,
                String title,
                List<ListItem> items,
                String emptyText,
                List<GridItem> gridItems,
                String message,
                List<PaneRow> paneRows,
                List<Action> actions) {
            this.id = id != null ? id : "";
            this.kind = kind != null ? kind : "";
            this.title = title != null ? title : "";
            this.items = copyList(items);
            this.emptyText = emptyText != null ? emptyText : "";
            this.gridItems = copyList(gridItems);
            this.message = message != null ? message : "";
            this.paneRows = copyList(paneRows);
            this.actions = copyList(actions);

            Set<String> allowed = new LinkedHashSet<>();
            for (Action action : this.actions) {
                if (action != null && !action.id.isEmpty()) {
                    allowed.add(action.id);
                }
            }
            for (ListItem item : this.items) {
                if (item != null && !item.actionId.isEmpty()) {
                    allowed.add(item.actionId);
                }
            }
            for (GridItem item : this.gridItems) {
                if (item != null && !item.actionId.isEmpty()) {
                    allowed.add(item.actionId);
                }
            }
            this.allowedActionIds = Collections.unmodifiableSet(allowed);
        }

        public Set<String> allowedActionIds() {
            return allowedActionIds;
        }
    }

    public static final class Request {
        public final String operation;
        public final Template template;
        public final String eventId;

        public Request(String operation, Template template, String eventId) {
            this.operation = operation != null ? operation : "";
            this.template = template;
            this.eventId = eventId != null ? eventId : "";
        }
    }

    public static final class Event {
        public final String id;
        public final String sessionId;
        public final String kind;
        public final String actionId;
        public final String templateId;
        public final long timestampMillis;

        public Event(
                String id,
                String sessionId,
                String kind,
                String actionId,
                String templateId,
                long timestampMillis) {
            this.id = id;
            this.sessionId = sessionId;
            this.kind = kind;
            this.actionId = actionId != null ? actionId : "";
            this.templateId = templateId != null ? templateId : "";
            this.timestampMillis = timestampMillis;
        }
    }

    public static final class Snapshot {
        public final boolean available;
        public final boolean connected;
        public final String state;
        public final String sessionId;
        public final int stackDepth;
        public final int pendingEvents;
        public final boolean hasAppliedField;
        public final boolean applied;
        public final boolean hasEventFields;
        public final boolean hasEvent;
        public final Event event;
        public final boolean hasAcknowledgedField;
        public final boolean acknowledged;

        private Snapshot(
                boolean available,
                boolean connected,
                String state,
                String sessionId,
                int stackDepth,
                int pendingEvents,
                boolean hasAppliedField,
                boolean applied,
                boolean hasEventFields,
                boolean hasEvent,
                Event event,
                boolean hasAcknowledgedField,
                boolean acknowledged) {
            this.available = available;
            this.connected = connected;
            this.state = state;
            this.sessionId = sessionId;
            this.stackDepth = stackDepth;
            this.pendingEvents = pendingEvents;
            this.hasAppliedField = hasAppliedField;
            this.applied = applied;
            this.hasEventFields = hasEventFields;
            this.hasEvent = hasEvent;
            this.event = event;
            this.hasAcknowledgedField = hasAcknowledgedField;
            this.acknowledged = acknowledged;
        }
    }

    public static final class Outcome {
        public final String status;
        public final String message;
        public final Snapshot result;

        private Outcome(String status, String message, Snapshot result) {
            this.status = status;
            this.message = message != null ? message : "";
            this.result = result;
        }

        public static Outcome completed(Snapshot result) {
            return new Outcome("completed", "", result);
        }

        public static Outcome failed(String message) {
            return new Outcome("failed", message, null);
        }

        public static Outcome unsupported(String message) {
            return new Outcome("unsupported", message, null);
        }
    }

    private final HostBridge bridge;
    private final LongSupplier clock;
    private final IdGenerator ids;
    private final List<RenderedTemplate> stack = new ArrayList<>();
    private final Deque<Event> inbox = new ArrayDeque<>();
    private String state = STATE_DISCONNECTED;
    private String sessionId = "";
    private Session pendingSession;
    private Session activeSession;
    private long stackRevision;
    private boolean applying;
    private boolean disposed = false;

    public CarTemplatePolicy(HostBridge bridge) {
        this(bridge, System::currentTimeMillis, randomIdGenerator());
    }

    public CarTemplatePolicy(HostBridge bridge, LongSupplier clock, IdGenerator ids) {
        this.bridge = bridge;
        this.clock = Objects.requireNonNull(clock, "clock");
        this.ids = Objects.requireNonNull(ids, "ids");
    }

    private static IdGenerator randomIdGenerator() {
        final SecureRandom random = new SecureRandom();
        return () -> {
            byte[] bytes = new byte[16];
            random.nextBytes(bytes);
            char[] out = new char[32];
            for (int i = 0; i < 16; i++) {
                int v = bytes[i] & 0xFF;
                out[i * 2] = HEX[v >>> 4];
                out[i * 2 + 1] = HEX[v & 0x0F];
            }
            return new String(out);
        };
    }

    public HostBridge bridge() {
        return bridge;
    }

    public synchronized boolean isDisposed() {
        return disposed;
    }

    public void teardown() {
        if (dispose()) {
            releaseBridge();
        }
    }

    synchronized boolean dispose() {
        if (disposed) {
            return false;
        }
        disposed = true;
        state = STATE_DISCONNECTED;
        sessionId = "";
        pendingSession = null;
        activeSession = null;
        stack.clear();
        inbox.clear();
        return true;
    }

    void releaseBridge() {
        if (bridge != null) {
            try {
                bridge.onTeardown();
            } catch (RuntimeException ignored) {
                // Teardown must remain exception-safe.
            }
        }
    }

    /** Read-only capability discovery. Never starts a session or prompts. */
    public List<String> operations(boolean inCarUiMode) {
        if (isDisposed()) {
            return Collections.emptyList();
        }
        boolean bridgeReady = bridge != null && bridge.isProjectionAvailable();
        synchronized (this) {
            if (disposed) {
                return Collections.emptyList();
            }
            if (bridgeReady) {
                return ALL_OPERATIONS;
            }
            // Keep status dispatchable until the host retires the active session.
            if (inCarUiMode || activeSession != null) {
                return Collections.singletonList(OP_STATUS);
            }
            return Collections.emptyList();
        }
    }

    public String capabilityState(boolean inCarUiMode) {
        return operations(inCarUiMode).isEmpty() ? "unavailable" : "available";
    }

    public synchronized String state() {
        return state;
    }

    public synchronized String sessionId() {
        return sessionId;
    }

    public synchronized int stackDepth() {
        return stack.size();
    }

    public synchronized List<Template> stackSnapshot() {
        List<Template> templates = new ArrayList<>(stack.size());
        for (RenderedTemplate rendered : stack) {
            templates.add(rendered.template);
        }
        return Collections.unmodifiableList(templates);
    }

    public synchronized int pendingEventCount() {
        return inbox.size();
    }

    /** Creates the callbacks for a new host session before it connects. */
    public synchronized Session newSession() {
        Session session = new Session();
        if (!disposed && bridge != null) {
            pendingSession = session;
        }
        return session;
    }

    private synchronized boolean onConnected(Session session) {
        if (session != pendingSession || activeSession != null) {
            return false;
        }
        String nextSession = "car-" + ids.nextHex32();
        if (!isValidSessionId(nextSession)) {
            throw new IllegalStateException("Generated invalid session ID");
        }
        pendingSession = null;
        activeSession = session;
        sessionId = nextSession;
        state = STATE_CONNECTED;
        enqueue(new Event(nextEventId(), sessionId, EVENT_CONNECTED, "", "", positiveTimestamp()));
        return true;
    }

    private synchronized boolean onVisibilityChanged(Session session, String nextState, String eventKind) {
        if (session != activeSession || nextState.equals(state)) {
            return false;
        }
        state = nextState;
        enqueue(new Event(nextEventId(), sessionId, eventKind, "", "", positiveTimestamp()));
        return true;
    }

    private synchronized boolean onDisconnected(Session session) {
        if (session == pendingSession) {
            pendingSession = null;
        }
        if (session != activeSession) {
            return false;
        }
        String endedSessionId = sessionId;
        activeSession = null;
        state = STATE_DISCONNECTED;
        sessionId = "";
        stack.clear();
        enqueue(new Event(nextEventId(), endedSessionId, EVENT_DISCONNECTED, "", "", positiveTimestamp()));
        return true;
    }

    /**
     * Records a driver action only when connected, a template is active, and
     * {@code actionId} is present on the current top template's allowlist.
     */
    private synchronized boolean onAction(RenderedTemplate rendered, String actionId) {
        if (stack.isEmpty() || stack.get(stack.size() - 1) != rendered || !isSafeToken(actionId)) {
            return false;
        }
        Template top = rendered.template;
        if (!top.allowedActionIds().contains(actionId)) {
            return false;
        }
        enqueue(new Event(nextEventId(), sessionId, EVENT_ACTION, actionId, top.id, positiveTimestamp()));
        return true;
    }

    /**
     * Handles head-unit back navigation. Refuses to pop below root depth 1 and
     * records a {@code template-popped} event for the popped top template.
     */
    private synchronized boolean onHeadUnitPop(RenderedTemplate rendered) {
        if (stack.size() <= 1 || stack.get(stack.size() - 1) != rendered) {
            return false;
        }
        stack.remove(stack.size() - 1);
        stackRevision++;
        enqueue(new Event(nextEventId(), sessionId, EVENT_TEMPLATE_POPPED, "", rendered.template.id, positiveTimestamp()));
        return true;
    }

    public Outcome execute(Request request, boolean inCarUiMode) {
        Session session;
        synchronized (this) {
            if (disposed) {
                return Outcome.failed("Car adapter has been torn down.");
            }
            session = activeSession;
        }
        String validationError = validateRequest(request);
        if (validationError != null) {
            return Outcome.failed(validationError);
        }
        boolean bridgeReady;
        try {
            bridgeReady = bridge != null && bridge.isProjectionAvailable();
        } catch (RuntimeException error) {
            return Outcome.failed("Car host bridge could not report projection availability.");
        }
        boolean available = bridgeReady || inCarUiMode;

        List<RenderedTemplate> candidate;
        long revision;
        synchronized (this) {
            if (disposed) {
                return Outcome.failed("Car adapter has been torn down.");
            }
            if (OP_STATUS.equals(request.operation)) {
                return Outcome.completed(statusSnapshot(available, bridgeReady));
            }
            if (!bridgeReady) {
                return Outcome.unsupported("Car projection host bridge is unavailable.");
            }
            if (OP_NEXT_EVENT.equals(request.operation)) {
                return Outcome.completed(nextEventSnapshot(available, inbox.peekFirst()));
            }
            if (OP_ACKNOWLEDGE.equals(request.operation)) {
                return Outcome.completed(acknowledgeSnapshot(available, removeEvent(request.eventId)));
            }
            if (session != activeSession) {
                return Outcome.failed("Car session changed before the template operation.");
            }
            if (session == null) {
                return Outcome.completed(appliedSnapshot(available, false));
            }
            if (applying) {
                return Outcome.failed("A car template operation is still in progress.");
            }

            candidate = new ArrayList<>(stack);
            switch (request.operation) {
                case OP_SET_ROOT:
                    candidate.clear();
                    candidate.add(new RenderedTemplate(request.template));
                    break;
                case OP_PUSH:
                    if (stack.isEmpty()) {
                        return Outcome.failed("Set a root template before pushing.");
                    }
                    if (stack.size() >= MAX_STACK_DEPTH) {
                        return Outcome.failed("Car template stack limit reached.");
                    }
                    candidate.add(new RenderedTemplate(request.template));
                    break;
                case OP_POP:
                case OP_POP_TO_ROOT:
                    if (stack.isEmpty()) {
                        return Outcome.failed("No root template is active.");
                    }
                    if (stack.size() == 1) {
                        return Outcome.completed(appliedSnapshot(available, false));
                    }
                    int keep = OP_POP.equals(request.operation) ? stack.size() - 1 : 1;
                    candidate.subList(keep, candidate.size()).clear();
                    break;
                case OP_UPDATE:
                    if (stack.isEmpty()) {
                        return Outcome.failed("No active template to update.");
                    }
                    candidate.set(candidate.size() - 1, new RenderedTemplate(request.template));
                    break;
                default:
                    return Outcome.failed("Unsupported car operation.");
            }
            applying = true;
            revision = stackRevision;
        }

        try {
            // Host code can report lifecycle and navigation changes before it returns.
            boolean applied = bridge.applyStack(session, request.operation, Collections.unmodifiableList(candidate));
            synchronized (this) {
                if (disposed) {
                    return Outcome.failed("Car adapter has been torn down.");
                }
                if (session != activeSession || revision != stackRevision) {
                    return Outcome.failed("Car session or template stack changed during the operation.");
                }
                if (applied) {
                    stack.clear();
                    stack.addAll(candidate);
                    stackRevision++;
                }
                return Outcome.completed(appliedSnapshot(available, applied));
            }
        } catch (RuntimeException error) {
            return Outcome.failed("Car host bridge failed to apply the template stack.");
        } finally {
            synchronized (this) {
                applying = false;
            }
        }
    }

    public void execute(Request request, boolean inCarUiMode, Consumer<Outcome> callback) {
        callback.accept(execute(request, inCarUiMode));
    }

    private Snapshot statusSnapshot(boolean available, boolean bridgeReady) {
        boolean connected = bridgeReady && activeSession != null;
        return new Snapshot(
                available,
                connected,
                connected ? state : STATE_DISCONNECTED,
                connected ? sessionId : "",
                connected ? stack.size() : 0,
                inbox.size(),
                false,
                false,
                false,
                false,
                null,
                false,
                false);
    }

    private Snapshot appliedSnapshot(boolean available, boolean applied) {
        boolean connected = !STATE_DISCONNECTED.equals(state);
        return new Snapshot(
                available,
                connected,
                state,
                connected ? sessionId : "",
                connected ? stack.size() : 0,
                inbox.size(),
                true,
                applied,
                false,
                false,
                null,
                false,
                false);
    }

    private Snapshot nextEventSnapshot(boolean available, Event head) {
        boolean connected = !STATE_DISCONNECTED.equals(state);
        return new Snapshot(
                available,
                connected,
                state,
                connected ? sessionId : "",
                connected ? stack.size() : 0,
                inbox.size(),
                false,
                false,
                true,
                head != null,
                head,
                false,
                false);
    }

    private Snapshot acknowledgeSnapshot(boolean available, boolean acknowledged) {
        boolean connected = !STATE_DISCONNECTED.equals(state);
        return new Snapshot(
                available,
                connected,
                state,
                connected ? sessionId : "",
                connected ? stack.size() : 0,
                inbox.size(),
                false,
                false,
                false,
                false,
                null,
                true,
                acknowledged);
    }

    private void enqueue(Event event) {
        while (inbox.size() >= MAX_INBOX_EVENTS) {
            inbox.removeFirst();
        }
        inbox.addLast(event);
    }

    private boolean removeEvent(String eventId) {
        for (Iterator<Event> it = inbox.iterator(); it.hasNext(); ) {
            if (it.next().id.equals(eventId)) {
                it.remove();
                return true;
            }
        }
        return false;
    }

    private String nextEventId() {
        String id = "carevt-" + ids.nextHex32();
        if (!isValidEventId(id)) {
            throw new IllegalStateException("Generated invalid event ID");
        }
        return id;
    }

    private long positiveTimestamp() {
        long now = clock.getAsLong();
        return now > 0 ? now : 1L;
    }

    public static String validateRequest(Request request) {
        if (request == null) {
            return "Car request is required.";
        }
        switch (request.operation) {
            case OP_STATUS:
            case OP_POP:
            case OP_POP_TO_ROOT:
            case OP_NEXT_EVENT:
                if (request.template != null || !request.eventId.isEmpty()) {
                    return "Operation forbids template and eventId.";
                }
                return null;
            case OP_SET_ROOT:
            case OP_PUSH:
            case OP_UPDATE:
                if (request.template == null) {
                    return "Operation requires a template.";
                }
                if (!request.eventId.isEmpty()) {
                    return "Operation forbids eventId.";
                }
                return validateTemplate(request.template);
            case OP_ACKNOWLEDGE:
                if (request.template != null) {
                    return "Acknowledge forbids template.";
                }
                if (!isValidEventId(request.eventId)) {
                    return "Acknowledge requires a valid eventId.";
                }
                return null;
            default:
                return "Unsupported car operation.";
        }
    }

    public static String validateTemplate(Template template) {
        if (template == null) {
            return "Template is required.";
        }
        if (!isSafeToken(template.id)) {
            return "Invalid template id.";
        }
        if (!isValidText(template.title, MAX_TITLE_BYTES, true)) {
            return "Invalid template title.";
        }
        if (template.actions.size() > MAX_ACTIONS) {
            return "Template actions exceed limit.";
        }
        String actionError = validateActions(template.actions);
        if (actionError != null) {
            return actionError;
        }

        switch (template.kind) {
            case KIND_LIST: {
                if (!template.gridItems.isEmpty() || !template.message.isEmpty() || !template.paneRows.isEmpty()) {
                    return "List template forbids gridItems, message, and paneRows.";
                }
                if (template.items.size() > MAX_LIST_ITEMS) {
                    return "List items exceed limit.";
                }
                if (!isValidText(template.emptyText, MAX_EMPTY_TEXT_BYTES, false)) {
                    return "Invalid list emptyText.";
                }
                Set<String> seen = new LinkedHashSet<>();
                for (ListItem item : template.items) {
                    if (item == null || !isSafeToken(item.id) || !seen.add(item.id)) {
                        return "Invalid or duplicate list item id.";
                    }
                    if (!isValidText(item.title, MAX_TITLE_BYTES, true)) {
                        return "Invalid list item title.";
                    }
                    if (!isValidText(item.subtitle, MAX_SUBTITLE_BYTES, false)) {
                        return "Invalid list item subtitle.";
                    }
                    if (!item.actionId.isEmpty() && !isSafeToken(item.actionId)) {
                        return "Invalid list item actionId.";
                    }
                }
                return null;
            }
            case KIND_GRID: {
                if (!template.items.isEmpty() || !template.emptyText.isEmpty()
                        || !template.message.isEmpty() || !template.paneRows.isEmpty()) {
                    return "Grid template forbids items, emptyText, message, and paneRows.";
                }
                if (template.gridItems.isEmpty() || template.gridItems.size() > MAX_GRID_ITEMS) {
                    return "Grid template requires 1 to 8 gridItems.";
                }
                Set<String> seen = new LinkedHashSet<>();
                for (GridItem item : template.gridItems) {
                    if (item == null || !isSafeToken(item.id) || !seen.add(item.id)) {
                        return "Invalid or duplicate grid item id.";
                    }
                    if (!isValidText(item.title, MAX_GRID_TITLE_BYTES, true)) {
                        return "Invalid grid item title.";
                    }
                    if (!isSafeToken(item.actionId)) {
                        return "Grid item requires a valid actionId.";
                    }
                }
                return null;
            }
            case KIND_MESSAGE: {
                if (!template.items.isEmpty() || !template.emptyText.isEmpty()
                        || !template.gridItems.isEmpty() || !template.paneRows.isEmpty()) {
                    return "Message template forbids items, emptyText, gridItems, and paneRows.";
                }
                if (!isValidText(template.message, MAX_MESSAGE_BYTES, true)) {
                    return "Message template requires valid message text.";
                }
                if (template.actions.isEmpty()) {
                    return "Message template requires 1 to 2 actions.";
                }
                return null;
            }
            case KIND_PANE: {
                if (!template.items.isEmpty() || !template.emptyText.isEmpty()
                        || !template.gridItems.isEmpty() || !template.message.isEmpty()) {
                    return "Pane template forbids items, emptyText, gridItems, and message.";
                }
                if (template.paneRows.isEmpty() || template.paneRows.size() > MAX_PANE_ROWS) {
                    return "Pane template requires 1 to 4 paneRows.";
                }
                if (template.actions.isEmpty()) {
                    return "Pane template requires 1 to 2 actions.";
                }
                Set<String> seen = new LinkedHashSet<>();
                for (PaneRow row : template.paneRows) {
                    if (row == null || !isSafeToken(row.id) || !seen.add(row.id)) {
                        return "Invalid or duplicate pane row id.";
                    }
                    if (!isValidText(row.title, MAX_TITLE_BYTES, true)) {
                        return "Invalid pane row title.";
                    }
                    if (!isValidText(row.subtitle, MAX_SUBTITLE_BYTES, false)) {
                        return "Invalid pane row subtitle.";
                    }
                }
                return null;
            }
            default:
                return "Unsupported template kind.";
        }
    }

    private static String validateActions(List<Action> actions) {
        Set<String> seen = new LinkedHashSet<>();
        int primaries = 0;
        for (Action action : actions) {
            if (action == null || !isSafeToken(action.id) || !seen.add(action.id)) {
                return "Invalid or duplicate action id.";
            }
            if (!isValidText(action.label, MAX_ACTION_LABEL_BYTES, true)) {
                return "Invalid action label.";
            }
            if (action.primary) {
                primaries++;
                if (primaries > 1) {
                    return "At most one primary action is allowed per template.";
                }
            }
        }
        return null;
    }

    public static boolean isSafeToken(String token) {
        if (token == null || token.isEmpty() || token.length() > 128 || ".".equals(token) || "..".equals(token)) {
            return false;
        }
        for (int i = 0; i < token.length(); i++) {
            char c = token.charAt(i);
            boolean ok = (c >= 'a' && c <= 'z')
                    || (c >= 'A' && c <= 'Z')
                    || (c >= '0' && c <= '9')
                    || c == '-' || c == '_' || c == '.' || c == ':';
            if (!ok) {
                return false;
            }
        }
        return true;
    }

    public static boolean isValidText(String value, int maxBytes, boolean required) {
        if (value == null) {
            return !required;
        }
        if (value.isEmpty()) {
            return !required;
        }
        if (required && value.trim().isEmpty()) {
            return false;
        }
        if (value.getBytes(StandardCharsets.UTF_8).length > maxBytes) {
            return false;
        }
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            if (Character.isISOControl(cp) || Character.getType(cp) == Character.CONTROL) {
                return false;
            }
            i += Character.charCount(cp);
        }
        return true;
    }

    public static boolean isValidSessionId(String id) {
        return isValidPrefixedHexId(id, "car-");
    }

    public static boolean isValidEventId(String id) {
        return isValidPrefixedHexId(id, "carevt-");
    }

    private static boolean isValidPrefixedHexId(String id, String prefix) {
        if (id == null || !id.startsWith(prefix) || id.length() != prefix.length() + 32) {
            return false;
        }
        for (int i = prefix.length(); i < id.length(); i++) {
            char c = id.charAt(i);
            if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) {
                return false;
            }
        }
        return true;
    }

    private static <T> List<T> copyList(List<T> input) {
        if (input == null || input.isEmpty()) {
            return Collections.emptyList();
        }
        return Collections.unmodifiableList(new ArrayList<>(input));
    }
}
