package dev.gofastr.nativeui;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicLong;

/**
 * JVM verification suite for unmodified {@link CarTemplatePolicy}.
 */
public final class CarTemplatePolicyTest {
    private static final class RecordingBridge implements CarTemplatePolicy.HostBridge {
        boolean available = true;
        boolean acceptApply = true;
        boolean throwOnApply = false;
        int teardownCount = 0;
        Runnable duringApply = () -> {};
        final List<String> operations = new ArrayList<>();
        List<CarTemplatePolicy.RenderedTemplate> lastStack = Collections.emptyList();

        @Override
        public boolean isProjectionAvailable() {
            return available;
        }

        @Override
        public boolean applyStack(CarTemplatePolicy.Session session, String operation,
                                  List<CarTemplatePolicy.RenderedTemplate> stack) {
            operations.add(operation);
            if (throwOnApply) {
                throw new IllegalStateException("injected bridge failure");
            }
            if (!acceptApply) {
                return false;
            }
            lastStack = new ArrayList<>(stack);
            duringApply.run();
            return true;
        }

        @Override
        public void onTeardown() {
            teardownCount++;
        }
    }

    private static CarTemplatePolicy.IdGenerator sequentialIds(AtomicInteger counter) {
        return () -> String.format("%032x", counter.incrementAndGet());
    }

    private static CarTemplatePolicy.Template listTemplate(String id, String title, String rowAction, String barAction) {
        List<CarTemplatePolicy.ListItem> items = Collections.singletonList(
                new CarTemplatePolicy.ListItem("row-1", "Home", "12 min", rowAction));
        List<CarTemplatePolicy.Action> actions = barAction.isEmpty()
                ? Collections.emptyList()
                : Collections.singletonList(new CarTemplatePolicy.Action(barAction, "Refresh", true));
        return new CarTemplatePolicy.Template(id, CarTemplatePolicy.KIND_LIST, title, items, "", null, "", null, actions);
    }

    private static CarTemplatePolicy.Template gridTemplate(String id, String actionId) {
        List<CarTemplatePolicy.GridItem> grid = Arrays.asList(
                new CarTemplatePolicy.GridItem("tile-1", "Fuel", actionId),
                new CarTemplatePolicy.GridItem("tile-2", "Charge", "find-charge"));
        return new CarTemplatePolicy.Template(id, CarTemplatePolicy.KIND_GRID, "Quick", null, "", grid, "", null, null);
    }

    private static CarTemplatePolicy.Template messageTemplate(String id, String actionId) {
        List<CarTemplatePolicy.Action> actions = Collections.singletonList(
                new CarTemplatePolicy.Action(actionId, "Dismiss", true));
        return new CarTemplatePolicy.Template(id, CarTemplatePolicy.KIND_MESSAGE, "Notice", null, "", null, "Battery at 80%.", null, actions);
    }

    private static CarTemplatePolicy.Template paneTemplate(String id, String primaryAction, String secondaryAction) {
        List<CarTemplatePolicy.PaneRow> rows = Arrays.asList(
                new CarTemplatePolicy.PaneRow("eta", "ETA", "14:20"),
                new CarTemplatePolicy.PaneRow("dist", "Distance", "18 km"));
        List<CarTemplatePolicy.Action> actions = Arrays.asList(
                new CarTemplatePolicy.Action(primaryAction, "Start", true),
                new CarTemplatePolicy.Action(secondaryAction, "Cancel", false));
        return new CarTemplatePolicy.Template(id, CarTemplatePolicy.KIND_PANE, "Trip", null, "", null, "", rows, actions);
    }

    private static void check(boolean condition, String message) {
        if (!condition) {
            throw new AssertionError(message);
        }
    }

    private static void testCapabilityDiscovery() {
        CarTemplatePolicy noBridge = new CarTemplatePolicy(null);
        check("unavailable".equals(noBridge.capabilityState(false)), "no bridge & no car UI must be unavailable");
        check(noBridge.operations(false).isEmpty(), "no bridge & no car UI must expose no operations");
        check("available".equals(noBridge.capabilityState(true)), "car UI mode without bridge exposes status");
        check(Collections.singletonList("status").equals(noBridge.operations(true)), "car UI mode exposes only status");
        check("disconnected".equals(noBridge.state()), "discovery must not start session");

        CarTemplatePolicy.Outcome statusOnly = noBridge.execute(new CarTemplatePolicy.Request("status", null, ""), true);
        check("completed".equals(statusOnly.status) && statusOnly.result.available && !statusOnly.result.connected,
                "status in car UI mode without bridge must succeed");
        CarTemplatePolicy.Outcome unsupportedRoot = noBridge.execute(
                new CarTemplatePolicy.Request("set-root", listTemplate("root", "Root", "a1", ""), ""), true);
        check("unsupported".equals(unsupportedRoot.status), "set-root without bridge must be unsupported");

        RecordingBridge bridge = new RecordingBridge();
        bridge.available = false;
        CarTemplatePolicy unavailableBridge = new CarTemplatePolicy(bridge);
        check("unavailable".equals(unavailableBridge.capabilityState(false)), "inactive bridge must be unavailable");
        check(unavailableBridge.operations(false).isEmpty(), "inactive bridge exposes no operations");

        bridge.available = true;
        check("available".equals(unavailableBridge.capabilityState(false)), "active bridge must be available");
        check(CarTemplatePolicy.ALL_OPERATIONS.equals(unavailableBridge.operations(false)), "active bridge exposes all 8 operations");
        check("disconnected".equals(unavailableBridge.state()), "active bridge discovery must not start session");
    }

    private static void testProjectionLossInCarUiMode() {
        RecordingBridge bridge = new RecordingBridge();
        CarTemplatePolicy policy = new CarTemplatePolicy(bridge);
        check(policy.newSession().onConnected(), "connect");
        CarTemplatePolicy.Template root = messageTemplate("root", "open");
        check(policy.execute(new CarTemplatePolicy.Request("set-root", root, ""), true).result.applied, "set root");

        bridge.available = false;
        CarTemplatePolicy.Outcome status = policy.execute(new CarTemplatePolicy.Request("status", null, ""), true);
        check("completed".equals(status.status) && status.result.available && !status.result.connected
                        && "disconnected".equals(status.result.state) && status.result.sessionId.isEmpty()
                        && status.result.stackDepth == 0 && status.result.pendingEvents == 1,
                "car UI mode keeps status available without exposing the inactive projection");
    }

    private static void testTemplateValidationAndDistractionLimits() {
        check(CarTemplatePolicy.validateTemplate(listTemplate("l1", "List", "act1", "bar1")) == null, "valid list");
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "empty-l", CarTemplatePolicy.KIND_LIST, "Empty", Collections.emptyList(), "Nothing yet", null, "", null, null)) == null,
                "valid empty list");
        check(CarTemplatePolicy.validateTemplate(gridTemplate("g1", "find-fuel")) == null, "valid grid");
        check(CarTemplatePolicy.validateTemplate(messageTemplate("m1", "dismiss")) == null, "valid message");
        check(CarTemplatePolicy.validateTemplate(paneTemplate("p1", "start", "cancel")) == null, "valid pane");

        // > 12 list items
        List<CarTemplatePolicy.ListItem> thirteenItems = new ArrayList<>();
        for (int i = 0; i < 13; i++) {
            thirteenItems.add(new CarTemplatePolicy.ListItem("r" + i, "Item " + i, "", ""));
        }
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "over-l", CarTemplatePolicy.KIND_LIST, "List", thirteenItems, "", null, "", null, null)) != null,
                ">12 list items must fail");

        // > 8 grid items and 0 grid items
        List<CarTemplatePolicy.GridItem> nineGrid = new ArrayList<>();
        for (int i = 0; i < 9; i++) {
            nineGrid.add(new CarTemplatePolicy.GridItem("g" + i, "Tile " + i, "act-" + i));
        }
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "over-g", CarTemplatePolicy.KIND_GRID, "Grid", null, "", nineGrid, "", null, null)) != null,
                ">8 grid items must fail");
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "empty-g", CarTemplatePolicy.KIND_GRID, "Grid", null, "", Collections.emptyList(), "", null, null)) != null,
                "0 grid items must fail");

        // > 4 pane rows and 0 actions on pane/message
        List<CarTemplatePolicy.PaneRow> fiveRows = new ArrayList<>();
        for (int i = 0; i < 5; i++) {
            fiveRows.add(new CarTemplatePolicy.PaneRow("p" + i, "Row " + i, ""));
        }
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "over-p", CarTemplatePolicy.KIND_PANE, "Pane", null, "", null, "", fiveRows,
                Collections.singletonList(new CarTemplatePolicy.Action("ok", "OK", true)))) != null,
                ">4 pane rows must fail");
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "noact-m", CarTemplatePolicy.KIND_MESSAGE, "Msg", null, "", null, "Hello", null, Collections.emptyList())) != null,
                "message without actions must fail");

        // > 2 actions and duplicate primary
        List<CarTemplatePolicy.Action> threeActions = Arrays.asList(
                new CarTemplatePolicy.Action("a1", "One", false),
                new CarTemplatePolicy.Action("a2", "Two", false),
                new CarTemplatePolicy.Action("a3", "Three", false));
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "over-a", CarTemplatePolicy.KIND_LIST, "List", null, "", null, "", null, threeActions)) != null,
                ">2 actions must fail");
        List<CarTemplatePolicy.Action> twoPrimaries = Arrays.asList(
                new CarTemplatePolicy.Action("a1", "One", true),
                new CarTemplatePolicy.Action("a2", "Two", true));
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "two-p", CarTemplatePolicy.KIND_LIST, "List", null, "", null, "", null, twoPrimaries)) != null,
                "2 primary actions must fail");

        // Control chars, duplicate IDs, cross-kind fields
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "ctrl", CarTemplatePolicy.KIND_LIST, "Bad\nTitle", null, "", null, "", null, null)) != null,
                "control char must fail");
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "dup", CarTemplatePolicy.KIND_LIST, "Dup",
                Arrays.asList(
                        new CarTemplatePolicy.ListItem("same", "A", "", ""),
                        new CarTemplatePolicy.ListItem("same", "B", "", "")),
                "", null, "", null, null)) != null,
                "duplicate item id must fail");
        check(CarTemplatePolicy.validateTemplate(new CarTemplatePolicy.Template(
                "cross", CarTemplatePolicy.KIND_LIST, "Cross", null, "", null, "forbidden", null, null)) != null,
                "cross-kind field must fail");
    }

    private static void testStackDepthAndMutations() {
        RecordingBridge bridge = new RecordingBridge();
        AtomicLong clock = new AtomicLong(1_700_000_000_000L);
        AtomicInteger counter = new AtomicInteger(0);
        CarTemplatePolicy policy = new CarTemplatePolicy(bridge, clock::incrementAndGet, sequentialIds(counter));

        // Disconnected set-root returns applied=false cleanly.
        CarTemplatePolicy.Outcome disconnectedRoot = policy.execute(
                new CarTemplatePolicy.Request("set-root", listTemplate("root", "Root", "act-root", ""), ""), false);
        check("completed".equals(disconnectedRoot.status) && !disconnectedRoot.result.applied && disconnectedRoot.result.stackDepth == 0,
                "set-root while disconnected should return applied=false");

        check(policy.newSession().onConnected(), "connect should succeed");
        check(CarTemplatePolicy.isValidSessionId(policy.sessionId()), "valid session id");

        // Push / pop / update before root must fail cleanly.
        check("failed".equals(policy.execute(new CarTemplatePolicy.Request("push", gridTemplate("g1", "fuel"), ""), false).status),
                "push before root must fail");
        check("failed".equals(policy.execute(new CarTemplatePolicy.Request("pop", null, ""), false).status),
                "pop before root must fail");
        check("failed".equals(policy.execute(new CarTemplatePolicy.Request("pop-to-root", null, ""), false).status),
                "pop-to-root before root must fail");
        check("failed".equals(policy.execute(new CarTemplatePolicy.Request("update", messageTemplate("m1", "ok"), ""), false).status),
                "update before root must fail");

        // Set root -> depth 1
        CarTemplatePolicy.Outcome root = policy.execute(
                new CarTemplatePolicy.Request("set-root", listTemplate("tpl-1", "Root", "row-act", "bar-act"), ""), false);
        check("completed".equals(root.status) && root.result.applied && root.result.stackDepth == 1, "root depth 1");

        // Pop & pop-to-root at root refuse cleanly without going below 1.
        CarTemplatePolicy.Outcome popRoot = policy.execute(new CarTemplatePolicy.Request("pop", null, ""), false);
        check("completed".equals(popRoot.status) && !popRoot.result.applied && popRoot.result.stackDepth == 1,
                "pop at root must refuse cleanly");
        CarTemplatePolicy.Outcome popToRootAtRoot = policy.execute(new CarTemplatePolicy.Request("pop-to-root", null, ""), false);
        check("completed".equals(popToRootAtRoot.status) && !popToRootAtRoot.result.applied && popToRootAtRoot.result.stackDepth == 1,
                "pop-to-root at root must be no-op");

        // Push up to max depth 5 across all 4 kinds.
        check(policy.execute(new CarTemplatePolicy.Request("push", gridTemplate("tpl-2", "fuel"), ""), false).result.stackDepth == 2, "depth 2");
        check(policy.execute(new CarTemplatePolicy.Request("push", paneTemplate("tpl-3", "start", "cancel"), ""), false).result.stackDepth == 3, "depth 3");
        check(policy.execute(new CarTemplatePolicy.Request("push", messageTemplate("tpl-4", "dismiss"), ""), false).result.stackDepth == 4, "depth 4");
        check(policy.execute(new CarTemplatePolicy.Request("push", listTemplate("tpl-5", "Leaf", "leaf-act", ""), ""), false).result.stackDepth == 5, "depth 5");

        // 6th push refused!
        CarTemplatePolicy.Outcome sixth = policy.execute(
                new CarTemplatePolicy.Request("push", messageTemplate("tpl-6", "ok"), ""), false);
        check("failed".equals(sixth.status) && policy.stackDepth() == 5, "6th push must be refused and keep depth 5");

        // Update replaces top in place at depth 5.
        CarTemplatePolicy.Outcome updated = policy.execute(
                new CarTemplatePolicy.Request("update", messageTemplate("tpl-5-updated", "confirm"), ""), false);
        check("completed".equals(updated.status) && updated.result.applied && updated.result.stackDepth == 5,
                "update must keep depth 5");
        check("tpl-5-updated".equals(policy.stackSnapshot().get(4).id), "top template replaced");

        // Bridge rejection preserves stack.
        bridge.acceptApply = false;
        CarTemplatePolicy.Outcome declined = policy.execute(new CarTemplatePolicy.Request("pop", null, ""), false);
        check("completed".equals(declined.status) && !declined.result.applied && policy.stackDepth() == 5,
                "declined pop preserves depth");
        bridge.acceptApply = true;

        // Bridge exception fails cleanly and preserves stack.
        bridge.throwOnApply = true;
        CarTemplatePolicy.Outcome bridgeErr = policy.execute(new CarTemplatePolicy.Request("pop", null, ""), false);
        check("failed".equals(bridgeErr.status) && policy.stackDepth() == 5, "bridge throw preserves depth");
        bridge.throwOnApply = false;

        // Pop 5 -> 4, then pop-to-root 4 -> 1.
        CarTemplatePolicy.Outcome popped = policy.execute(new CarTemplatePolicy.Request("pop", null, ""), false);
        check("completed".equals(popped.status) && popped.result.applied && popped.result.stackDepth == 4, "popped to 4");
        CarTemplatePolicy.Outcome toRoot = policy.execute(new CarTemplatePolicy.Request("pop-to-root", null, ""), false);
        check("completed".equals(toRoot.status) && toRoot.result.applied && toRoot.result.stackDepth == 1, "pop-to-root to 1");
        check("tpl-1".equals(policy.stackSnapshot().get(0).id), "root preserved");
    }

    private static void testLifecycleAllowlistAndFifoInbox() {
        RecordingBridge bridge = new RecordingBridge();
        AtomicLong clock = new AtomicLong(1_700_000_000_000L);
        AtomicInteger counter = new AtomicInteger(0);
        CarTemplatePolicy policy = new CarTemplatePolicy(bridge, clock::incrementAndGet, sequentialIds(counter));

        CarTemplatePolicy.Session session = policy.newSession();

        // Invalid transitions while disconnected are ignored.
        check(!session.onForeground(), "foreground while disconnected ignored");
        check(!session.onBackground(), "background while disconnected ignored");
        check(!session.onDisconnected(), "disconnect before connect emits no event");
        check(!session.onConnected(), "a session closed before connecting cannot be revived");
        session = policy.newSession();

        // Connect -> foreground -> background -> foreground
        check(session.onConnected(), "connect");
        String firstSessionId = policy.sessionId();
        check(!session.onConnected(), "duplicate connect ignored");
        check(session.onForeground(), "foreground");
        check(!session.onForeground(), "duplicate foreground ignored");
        check(session.onBackground(), "background");
        check(session.onForeground(), "foreground again");

        // Set root and push grid
        policy.execute(new CarTemplatePolicy.Request("set-root", listTemplate("root", "Root", "root-row", "root-bar"), ""), false);
        CarTemplatePolicy.RenderedTemplate root = bridge.lastStack.get(0);
        check(root.onAction("root-row"), "root row action allowed");
        check(root.onAction("root-bar"), "root bar action allowed");
        check(!root.onAction("unknown-action"), "unknown action refused");

        policy.execute(new CarTemplatePolicy.Request("push", gridTemplate("grid", "grid-fuel"), ""), false);
        CarTemplatePolicy.RenderedTemplate grid = bridge.lastStack.get(1);
        check(!root.onAction("root-row"), "root action must be refused when grid is on top");
        check(!root.onAction("root-bar"), "stale root bar action must be refused when grid is on top");
        check(grid.onAction("grid-fuel"), "top grid action allowed");

        // Head-unit pop removes grid and re-enables root actions; refuses below root.
        check(grid.onHeadUnitPop(), "head-unit pop grid");
        check(!root.onHeadUnitPop(), "head-unit pop below root refused");
        check(!grid.onAction("grid-fuel"), "popped grid action is now stale and refused");
        check(root.onAction("root-row"), "revealed root action allowed again");

        // Disconnect resets state & stack, enqueues disconnected with ended sessionId.
        check(session.onDisconnected(), "disconnect");
        check("disconnected".equals(policy.state()) && policy.sessionId().isEmpty() && policy.stackDepth() == 0,
                "disconnect resets state and stack");

        // Verify exact FIFO order of all recorded events via next-event + acknowledge.
        String[] expectedKinds = {
                "connected", "foreground", "background", "foreground",
                "action", "action", "action", "template-popped", "action", "disconnected"
        };
        for (int i = 0; i < expectedKinds.length; i++) {
            CarTemplatePolicy.Outcome peek1 = policy.execute(new CarTemplatePolicy.Request("next-event", null, ""), false);
            CarTemplatePolicy.Outcome peek2 = policy.execute(new CarTemplatePolicy.Request("next-event", null, ""), false);
            check("completed".equals(peek1.status) && peek1.result.hasEvent && peek1.result.event != null,
                    "expected event at index " + i);
            check(peek1.result.event.id.equals(peek2.result.event.id), "next-event must be non-destructive peek");
            check(expectedKinds[i].equals(peek1.result.event.kind),
                    "expected kind " + expectedKinds[i] + " got " + peek1.result.event.kind);
            check(firstSessionId.equals(peek1.result.event.sessionId), "event must retain originating sessionId");
            check(CarTemplatePolicy.isValidEventId(peek1.result.event.id), "valid event id");

            CarTemplatePolicy.Outcome ack = policy.execute(
                    new CarTemplatePolicy.Request("acknowledge", null, peek1.result.event.id), false);
            check("completed".equals(ack.status) && ack.result.acknowledged, "acknowledge must remove event");
            CarTemplatePolicy.Outcome dupAck = policy.execute(
                    new CarTemplatePolicy.Request("acknowledge", null, peek1.result.event.id), false);
            check("completed".equals(dupAck.status) && !dupAck.result.acknowledged, "duplicate ack returns false");
        }

        CarTemplatePolicy.Outcome empty = policy.execute(new CarTemplatePolicy.Request("next-event", null, ""), false);
        check("completed".equals(empty.status) && !empty.result.hasEvent && empty.result.event == null && empty.result.pendingEvents == 0,
                "drained inbox must be empty");

        // Verify 32-entry FIFO cap evicts oldest entries.
        check(policy.newSession().onConnected(), "reconnect");
        policy.execute(new CarTemplatePolicy.Request("set-root", listTemplate("root2", "Root2", "act", ""), ""), false);
        CarTemplatePolicy.RenderedTemplate secondRoot = bridge.lastStack.get(0);
        for (int i = 0; i < 40; i++) {
            check(secondRoot.onAction("act"), "enqueue action " + i);
        }
        check(policy.pendingEventCount() == CarTemplatePolicy.MAX_INBOX_EVENTS, "inbox capped at 32");
        CarTemplatePolicy.Outcome oldest = policy.execute(new CarTemplatePolicy.Request("next-event", null, ""), false);
        check("action".equals(oldest.result.event.kind), "oldest connected event was evicted by 32-entry cap");
    }

    private static void testDisconnectDuringStackMutation() {
        CarTemplatePolicy.Template template = messageTemplate("details", "open");
        for (String operation : Arrays.asList("set-root", "push", "update", "pop", "pop-to-root")) {
            RecordingBridge bridge = new RecordingBridge();
            CarTemplatePolicy policy = new CarTemplatePolicy(bridge);
            CarTemplatePolicy.Session session = policy.newSession();
            check(session.onConnected(), "connect before " + operation);
            check(policy.execute(new CarTemplatePolicy.Request("set-root", template, ""), false).result.applied, "set root");
            check(policy.execute(new CarTemplatePolicy.Request("push", template, ""), false).result.applied, "push");

            bridge.duringApply = () -> check(session.onDisconnected(), "disconnect during " + operation);
            CarTemplatePolicy.Template payload = operation.startsWith("pop") ? null : template;
            List<CarTemplatePolicy.Outcome> results = new ArrayList<>();
            policy.execute(new CarTemplatePolicy.Request(operation, payload, ""), false, results::add);
            check(results.size() == 1 && "failed".equals(results.get(0).status), operation + " must fail once");
            check(policy.stackDepth() == 0 && "disconnected".equals(policy.state()),
                    operation + " must leave the disconnected stack empty");
        }
    }

    private static void testHostPopDuringUpdate() {
        RecordingBridge bridge = new RecordingBridge();
        CarTemplatePolicy policy = new CarTemplatePolicy(bridge);
        check(policy.newSession().onConnected(), "connect before update");
        CarTemplatePolicy.Template root = messageTemplate("root", "open");
        CarTemplatePolicy.Template details = messageTemplate("details", "open");
        check(policy.execute(new CarTemplatePolicy.Request("set-root", root, ""), false).result.applied, "set root");
        check(policy.execute(new CarTemplatePolicy.Request("push", details, ""), false).result.applied, "push");
        CarTemplatePolicy.RenderedTemplate top = bridge.lastStack.get(1);

        bridge.duringApply = () -> check(top.onHeadUnitPop(), "host pop during update");
        CarTemplatePolicy.Outcome outcome = policy.execute(new CarTemplatePolicy.Request("update", details, ""), false);
        check("failed".equals(outcome.status), "host pop supersedes update");
        check(policy.stackSnapshot().equals(Collections.singletonList(root)), "host pop preserves original root");
        check(policy.pendingEventCount() == 2, "connect and host pop are recorded once");
    }

    private static void testTeardownAndRandomIds() {
        RecordingBridge bridge = new RecordingBridge();
        CarTemplatePolicy policy = new CarTemplatePolicy(bridge);

        // Verify default SecureRandom ID generator produces valid opaque IDs.
        CarTemplatePolicy.Session session = policy.newSession();
        check(session.onConnected(), "connect with random id");
        check(CarTemplatePolicy.isValidSessionId(policy.sessionId()), "random sessionId must match pattern");
        CarTemplatePolicy.Outcome ev = policy.execute(new CarTemplatePolicy.Request("next-event", null, ""), false);
        check(ev.result.hasEvent && CarTemplatePolicy.isValidEventId(ev.result.event.id), "random eventId must match pattern");

        // Policy teardown resets state, invokes bridge.onTeardown once, and fences further calls.
        policy.teardown();
        policy.teardown();
        check(policy.isDisposed(), "policy disposed");
        check(bridge.teardownCount == 1, "bridge.onTeardown called once");
        check(policy.stackDepth() == 0 && policy.pendingEventCount() == 0 && policy.sessionId().isEmpty(),
                "teardown clears all state");
        check(!session.onConnected(), "onConnected ignored after teardown");
        check("failed".equals(policy.execute(new CarTemplatePolicy.Request("status", null, ""), false).status),
                "execute after teardown fails cleanly");
        AtomicInteger callbackAfterTeardown = new AtomicInteger(0);
        policy.execute(new CarTemplatePolicy.Request("status", null, ""), false, outcome -> {
            check("failed".equals(outcome.status), "callback after teardown settles as failed");
            callbackAfterTeardown.incrementAndGet();
        });
        check(callbackAfterTeardown.get() == 1, "callback execute after teardown must settle once instead of hanging");
        check(policy.operations(true).isEmpty(), "operations empty after teardown");
    }

    public static void main(String[] args) {
        testCapabilityDiscovery();
        testProjectionLossInCarUiMode();
        testTemplateValidationAndDistractionLimits();
        testStackDepthAndMutations();
        testLifecycleAllowlistAndFifoInbox();
        testDisconnectDuringStackMutation();
        testHostPopDuringUpdate();
        testTeardownAndRandomIds();
        System.out.println("CarTemplatePolicyTest: PASS");
    }
}
