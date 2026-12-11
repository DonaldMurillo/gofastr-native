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
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.function.LongSupplier;

/**
 * Pure-Java distraction-optimization validator, 5-deep template stack machine,
 * session lifecycle tracker, action-ID allowlist filter, 32-entry FIFO event
 * inbox, and single-settlement guard for {@code gofastr.car/v1}.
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

        /** Applies the validated template stack to the car host; returns true if applied. */
        boolean applyStack(String operation, List<Template> stack);

        /** Releases any host bridge resources during teardown. */
        default void onTeardown() {}
    }

    /** Generates 32-character lowercase hexadecimal tokens for opaque IDs. */
    public interface IdGenerator {
        String nextHex32();
    }

    /** Ensures an operation callback settles at most once and never after teardown. */
    public static final class SingleSettlement<T> {
        private final Consumer<T> delegate;
        private final BooleanSupplier disposed;
        private final AtomicBoolean settled = new AtomicBoolean(false);

        public SingleSettlement(Consumer<T> delegate, BooleanSupplier disposed) {
            this.delegate = Objects.requireNonNull(delegate, "delegate");
            this.disposed = disposed != null ? disposed : () -> false;
        }

        public boolean settle(T value) {
            if (disposed.getAsBoolean()) {
                settled.set(true);
                return false;
            }
            if (!settled.compareAndSet(false, true)) {
                return false;
            }
            if (disposed.getAsBoolean()) {
                return false;
            }
            delegate.accept(value);
            return true;
        }

        public boolean isSettled() {
            return settled.get();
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

    private HostBridge bridge;
    private final LongSupplier clock;
    private final IdGenerator ids;
    private final List<Template> stack = new ArrayList<>();
    private final Deque<Event> inbox = new ArrayDeque<>();
    private String state = STATE_DISCONNECTED;
    private String sessionId = "";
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

    public synchronized void setBridge(HostBridge bridge) {
        if (disposed) {
            return;
        }
        this.bridge = bridge;
    }

    public synchronized HostBridge bridge() {
        return bridge;
    }

    public synchronized boolean isDisposed() {
        return disposed;
    }

    public synchronized void teardown() {
        if (disposed) {
            return;
        }
        disposed = true;
        state = STATE_DISCONNECTED;
        sessionId = "";
        stack.clear();
        inbox.clear();
        HostBridge current = bridge;
        bridge = null;
        if (current != null) {
            try {
                current.onTeardown();
            } catch (RuntimeException ignored) {
                // Teardown must remain exception-safe.
            }
        }
    }

    /** Read-only capability discovery. Never starts a session or prompts. */
    public synchronized List<String> operations(boolean inCarUiMode) {
        if (disposed) {
            return Collections.emptyList();
        }
        if (bridge != null && bridge.isProjectionAvailable()) {
            return ALL_OPERATIONS;
        }
        if (inCarUiMode) {
            return Collections.singletonList(OP_STATUS);
        }
        return Collections.emptyList();
    }

    public synchronized String capabilityState(boolean inCarUiMode) {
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
        return Collections.unmodifiableList(new ArrayList<>(stack));
    }

    public synchronized int pendingEventCount() {
        return inbox.size();
    }

    public synchronized boolean onConnected() {
        if (disposed || !STATE_DISCONNECTED.equals(state)) {
            return false;
        }
        String nextSession = "car-" + ids.nextHex32();
        if (!isValidSessionId(nextSession)) {
            throw new IllegalStateException("Generated invalid session ID");
        }
        sessionId = nextSession;
        state = STATE_CONNECTED;
        stack.clear();
        enqueue(new Event(nextEventId(), sessionId, EVENT_CONNECTED, "", "", positiveTimestamp()));
        return true;
    }

    public synchronized boolean onForeground() {
        if (disposed || STATE_DISCONNECTED.equals(state) || STATE_FOREGROUND.equals(state)) {
            return false;
        }
        state = STATE_FOREGROUND;
        enqueue(new Event(nextEventId(), sessionId, EVENT_FOREGROUND, "", "", positiveTimestamp()));
        return true;
    }

    public synchronized boolean onBackground() {
        if (disposed || STATE_DISCONNECTED.equals(state) || STATE_BACKGROUND.equals(state)) {
            return false;
        }
        state = STATE_BACKGROUND;
        enqueue(new Event(nextEventId(), sessionId, EVENT_BACKGROUND, "", "", positiveTimestamp()));
        return true;
    }

    public synchronized boolean onDisconnected() {
        if (disposed || STATE_DISCONNECTED.equals(state)) {
            return false;
        }
        String endedSessionId = sessionId;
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
    public synchronized boolean onAction(String actionId) {
        if (disposed || STATE_DISCONNECTED.equals(state) || stack.isEmpty() || !isSafeToken(actionId)) {
            return false;
        }
        Template top = stack.get(stack.size() - 1);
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
    public synchronized boolean onHeadUnitPop() {
        if (disposed || STATE_DISCONNECTED.equals(state) || stack.size() <= 1) {
            return false;
        }
        Template popped = stack.remove(stack.size() - 1);
        enqueue(new Event(nextEventId(), sessionId, EVENT_TEMPLATE_POPPED, "", popped.id, positiveTimestamp()));
        return true;
    }

    public synchronized Outcome execute(Request request, boolean inCarUiMode) {
        if (disposed) {
            return Outcome.failed("Car adapter has been torn down.");
        }
        String validationError = validateRequest(request);
        if (validationError != null) {
            return Outcome.failed(validationError);
        }
        boolean bridgeReady = bridge != null && bridge.isProjectionAvailable();
        boolean available = bridgeReady || inCarUiMode;

        if (OP_STATUS.equals(request.operation)) {
            return Outcome.completed(baseSnapshot(available));
        }
        if (!bridgeReady) {
            return Outcome.unsupported("Car projection host bridge is unavailable.");
        }

        switch (request.operation) {
            case OP_NEXT_EVENT: {
                Event head = inbox.peekFirst();
                return Outcome.completed(nextEventSnapshot(available, head));
            }
            case OP_ACKNOWLEDGE: {
                boolean removed = removeEvent(request.eventId);
                return Outcome.completed(acknowledgeSnapshot(available, removed));
            }
            case OP_SET_ROOT: {
                if (STATE_DISCONNECTED.equals(state)) {
                    return Outcome.completed(appliedSnapshot(available, false));
                }
                List<Template> candidate = Collections.singletonList(request.template);
                Boolean applied = applyToBridge(OP_SET_ROOT, candidate);
                if (applied == null) {
                    return Outcome.failed("Car host bridge failed while setting root template.");
                }
                if (applied) {
                    stack.clear();
                    stack.add(request.template);
                }
                return Outcome.completed(appliedSnapshot(available, applied));
            }
            case OP_PUSH: {
                if (STATE_DISCONNECTED.equals(state)) {
                    return Outcome.completed(appliedSnapshot(available, false));
                }
                if (stack.isEmpty()) {
                    return Outcome.failed("Set a root template before pushing.");
                }
                if (stack.size() >= MAX_STACK_DEPTH) {
                    return Outcome.failed("Car template stack limit reached.");
                }
                List<Template> candidate = new ArrayList<>(stack);
                candidate.add(request.template);
                Boolean applied = applyToBridge(OP_PUSH, Collections.unmodifiableList(candidate));
                if (applied == null) {
                    return Outcome.failed("Car host bridge failed while pushing template.");
                }
                if (applied) {
                    stack.add(request.template);
                }
                return Outcome.completed(appliedSnapshot(available, applied));
            }
            case OP_POP: {
                if (STATE_DISCONNECTED.equals(state)) {
                    return Outcome.completed(appliedSnapshot(available, false));
                }
                if (stack.isEmpty()) {
                    return Outcome.failed("No root template is active.");
                }
                if (stack.size() <= 1) {
                    return Outcome.completed(appliedSnapshot(available, false));
                }
                List<Template> candidate = new ArrayList<>(stack.subList(0, stack.size() - 1));
                Boolean applied = applyToBridge(OP_POP, Collections.unmodifiableList(candidate));
                if (applied == null) {
                    return Outcome.failed("Car host bridge failed while popping template.");
                }
                if (applied) {
                    stack.remove(stack.size() - 1);
                }
                return Outcome.completed(appliedSnapshot(available, applied));
            }
            case OP_POP_TO_ROOT: {
                if (STATE_DISCONNECTED.equals(state)) {
                    return Outcome.completed(appliedSnapshot(available, false));
                }
                if (stack.isEmpty()) {
                    return Outcome.failed("No root template is active.");
                }
                if (stack.size() <= 1) {
                    return Outcome.completed(appliedSnapshot(available, false));
                }
                List<Template> candidate = Collections.singletonList(stack.get(0));
                Boolean applied = applyToBridge(OP_POP_TO_ROOT, candidate);
                if (applied == null) {
                    return Outcome.failed("Car host bridge failed while popping to root.");
                }
                if (applied) {
                    Template root = stack.get(0);
                    stack.clear();
                    stack.add(root);
                }
                return Outcome.completed(appliedSnapshot(available, applied));
            }
            case OP_UPDATE: {
                if (STATE_DISCONNECTED.equals(state)) {
                    return Outcome.completed(appliedSnapshot(available, false));
                }
                if (stack.isEmpty()) {
                    return Outcome.failed("No active template to update.");
                }
                List<Template> candidate = new ArrayList<>(stack);
                candidate.set(candidate.size() - 1, request.template);
                Boolean applied = applyToBridge(OP_UPDATE, Collections.unmodifiableList(candidate));
                if (applied == null) {
                    return Outcome.failed("Car host bridge failed while updating template.");
                }
                if (applied) {
                    stack.set(stack.size() - 1, request.template);
                }
                return Outcome.completed(appliedSnapshot(available, applied));
            }
            default:
                return Outcome.failed("Unsupported car operation.");
        }
    }

    public void execute(Request request, boolean inCarUiMode, Consumer<Outcome> callback) {
        if (isDisposed()) {
            new SingleSettlement<>(callback, () -> false).settle(Outcome.failed("Car adapter has been torn down."));
            return;
        }
        SingleSettlement<Outcome> settlement = new SingleSettlement<>(callback, this::isDisposed);
        Outcome outcome = execute(request, inCarUiMode);
        settlement.settle(outcome);
    }

    private Boolean applyToBridge(String operation, List<Template> candidate) {
        if (bridge == null) {
            return Boolean.FALSE;
        }
        try {
            return bridge.applyStack(operation, candidate);
        } catch (RuntimeException error) {
            return null;
        }
    }

    private Snapshot baseSnapshot(boolean available) {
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
