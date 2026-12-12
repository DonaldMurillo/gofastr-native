package dev.gofastr.carfixture;

import dev.gofastr.nativeui.CarTemplatePolicy;
import dev.gofastr.nativeui.Extensions;
import dev.gofastr.nativeui.GofastrCar;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.function.Supplier;
import org.json.JSONArray;
import org.json.JSONObject;

public final class AndroidCarCatalogFixture {
    private static final String CAPABILITY = CarTemplatePolicy.CAPABILITY;

    private static final class Bridge implements GofastrCar.CarHostBridge {
        boolean available = true;
        Runnable duringDiscovery = () -> {};
        Runnable duringApply = () -> {};
        Runnable duringRelease = () -> {};
        List<CarTemplatePolicy.RenderedTemplate> rendered = Collections.emptyList();
        CarTemplatePolicy.Session appliedSession;
        int releases;

        @Override
        public boolean isProjectionAvailable() {
            boolean observed = available;
            duringDiscovery.run();
            return observed;
        }

        @Override
        public boolean applyStack(CarTemplatePolicy.Session session, String operation,
                                  List<CarTemplatePolicy.RenderedTemplate> stack) {
            appliedSession = session;
            rendered = stack;
            duringApply.run();
            return true;
        }

        @Override
        public void onTeardown() {
            releases++;
            duringRelease.run();
        }

        CarTemplatePolicy.RenderedTemplate top() {
            return rendered.get(rendered.size() - 1);
        }
    }

    private static void check(boolean condition, String message) {
        if (!condition) {
            throw new AssertionError(message);
        }
    }

    private static Extensions.ServiceFactory factory() {
        return (Extensions.ServiceFactory) Extensions.get(CAPABILITY);
    }

    private static JSONObject perform(Extensions.ServiceFactory factory, String operation, String template) throws Exception {
        JSONObject request = new JSONObject().put("operation", operation);
        if (template != null) {
            request.put("template", new JSONObject()
                    .put("id", template).put("kind", "list").put("title", template)
                    .put("actions", new JSONArray().put(new JSONObject().put("id", "open").put("label", "Open"))));
        }
        List<JSONObject> results = new ArrayList<>();
        factory.perform(null, request, results::add);
        check(results.size() == 1, operation + " must deliver exactly one result, got " + results.size());
        return results.get(0);
    }

    private static JSONObject completed(JSONObject result) throws Exception {
        check("completed".equals(result.get("status")), "expected a completed result");
        return (JSONObject) result.get("result");
    }

    private static void testStale() throws Exception {
        Bridge bridge = new Bridge();
        Supplier<CarTemplatePolicy.Session> sessions = GofastrCar.installHostBridge(bridge);
        CarTemplatePolicy.Session first = sessions.get();
        check(first.onConnected(), "connect A");
        completed(perform(factory(), "set-root", "root"));
        completed(perform(factory(), "push", "details"));
        CarTemplatePolicy.RenderedTemplate firstTop = bridge.top();
        check(first.onDisconnected(), "disconnect A");

        CarTemplatePolicy.Session superseded = sessions.get();
        CarTemplatePolicy.Session second = sessions.get();
        check(!superseded.onConnected(), "older pending session cannot connect");
        check(second.onConnected(), "connect B");
        completed(perform(factory(), "set-root", "root"));
        completed(perform(factory(), "push", "details"));
        check(bridge.appliedSession == second, "apply must identify session B");
        CarTemplatePolicy.RenderedTemplate beforeUpdate = bridge.top();
        completed(perform(factory(), "update", "details"));

        JSONObject before = completed(perform(factory(), "status", null));
        check(!first.onDisconnected() && !first.onForeground() && !first.onBackground() && !first.onConnected(),
                "delayed lifecycle callbacks from A must leave B alone");
        check(!firstTop.onAction("open") && !firstTop.onHeadUnitPop(), "stale session callbacks must be ignored");
        check(!beforeUpdate.onAction("open") && !beforeUpdate.onHeadUnitPop(),
                "callbacks from the previous render must be ignored even with reused IDs");
        JSONObject after = completed(perform(factory(), "status", null));
        check(after.get("connected").equals(true) && after.get("stackDepth").equals(2)
                        && after.get("sessionId").equals(before.get("sessionId"))
                        && after.get("pendingEvents").equals(before.get("pendingEvents")),
                "stale callbacks must preserve the active session, stack, and inbox");
        check(bridge.top().onAction("open") && bridge.top().onHeadUnitPop(), "current render callbacks work");

        Bridge replacement = new Bridge();
        CarTemplatePolicy.Session third = GofastrCar.installHostBridge(replacement).get();
        check(!sessions.get().onConnected(), "retired bridge registration cannot create a connected session");
        check(third.onConnected(), "replacement connects");
        check(!second.onDisconnected(), "retired bridge cannot disconnect replacement");
        GofastrCar.clearHostBridge();
        check(!third.onForeground() && Extensions.service(null, CAPABILITY) == null, "clear retires the bridge");
    }

    private static void testDisconnectDuringApply() throws Exception {
        Bridge bridge = new Bridge();
        CarTemplatePolicy.Session session = GofastrCar.installHostBridge(bridge).get();
        check(session.onConnected(), "connect");
        completed(perform(factory(), "set-root", "root"));
        bridge.duringApply = session::onDisconnected;
        JSONObject result = perform(factory(), "update", "update");
        check("failed".equals(result.get("status")), "disconnected update must fail");
        check(completed(perform(factory(), "status", null)).get("stackDepth").equals(0), "stack must remain empty");
    }

    private static void testProjectionLossBeforeDisconnect() throws Exception {
        Bridge bridge = new Bridge();
        CarTemplatePolicy.Session session = GofastrCar.installHostBridge(bridge).get();
        check(session.onConnected(), "connect");
        Extensions.ServiceFactory installed = factory();
        check(completed(perform(installed, "set-root", "root")).get("applied").equals(true), "set root");
        JSONObject before = completed(perform(installed, "status", null));

        bridge.available = false;
        Extensions.ServiceFactory dispatchable = Extensions.service(null, CAPABILITY);
        check(dispatchable == installed, "status must pass the capability check before the disconnect callback");
        check(Collections.singletonList("status").equals(Extensions.supportedOperations(null).get(CAPABILITY)),
                "projection loss must advertise only status outside car UI mode");
        JSONObject during = completed(perform(dispatchable, "status", null));
        check(during.get("available").equals(false) && during.get("connected").equals(false)
                        && during.get("state").equals("disconnected") && !during.has("sessionId")
                        && during.get("stackDepth").equals(0) && during.get("pendingEvents").equals(1),
                "status must report disconnection and preserve the pending connect event");
        check("unsupported".equals(perform(dispatchable, "update", "root").get("status")),
                "projection loss blocks stack mutations");

        bridge.available = true;
        JSONObject restored = completed(perform(installed, "status", null));
        check(restored.get("connected").equals(true) && restored.get("stackDepth").equals(1)
                        && restored.get("sessionId").equals(before.get("sessionId"))
                        && restored.get("pendingEvents").equals(before.get("pendingEvents")),
                "status must preserve the session, stack, and inbox until the callback");

        bridge.available = false;
        check(session.onDisconnected() && !session.onDisconnected(), "host disconnect is recorded once");
        check(Extensions.service(null, CAPABILITY) == null && !Extensions.supportedOperations(null).containsKey(CAPABILITY),
                "without projection or car UI mode, the capability is unavailable after the callback");
        JSONObject after = completed(perform(installed, "status", null));
        check(after.get("connected").equals(false) && after.get("stackDepth").equals(0)
                        && after.get("pendingEvents").equals(2),
                "the callback must clear the stack and queue the disconnect event");
        System.out.println(during);
    }

    private static void testProjectionConnectsDuringDiscovery() {
        Bridge bridge = new Bridge();
        bridge.available = false;
        GofastrCar.installHostBridge(bridge);
        // Projection becomes available just after the first read samples it.
        bridge.duringDiscovery = () -> bridge.available = true;
        for (int i = 0; i < 2; i++) {
            Extensions.Discovery discovery = Extensions.discover(null);
            String support = discovery.capabilities.get(CAPABILITY);
            List<String> operations = discovery.operations
                    .getOrDefault(CAPABILITY, Collections.emptyList());
            System.out.println(support + " " + String.join(" ", operations));
        }
    }

    private static void testReplacement() throws Exception {
        Extensions.ServiceFactory installed = factory();
        GofastrCar.installHostBridge(new Bridge());
        GofastrCar.teardown();
        CarTemplatePolicy.Session replacement = GofastrCar.installHostBridge(new Bridge()).get();
        check(replacement.onConnected(), "connect replacement");
        check(Extensions.service(null, CAPABILITY) == installed, "installed factory must discover replacement");
        check(installed.supportedOperations(null).get(CAPABILITY).contains("set-root"), "discover replacement operations");
        check(completed(perform(installed, "set-root", "replacement")).get("applied").equals(true),
                "installed factory must apply to the replacement bridge");
    }

    private static void testReplacementDuringApply() throws Exception {
        Bridge bridge = new Bridge();
        CarTemplatePolicy.Session old = GofastrCar.installHostBridge(bridge).get();
        check(old.onConnected(), "connect original");
        Bridge replacement = new Bridge();
        bridge.duringApply = () -> {
            CarTemplatePolicy.Session next = GofastrCar.installHostBridge(replacement).get();
            check(next.onConnected(), "connect replacement during apply");
        };
        Extensions.ServiceFactory installed = factory();
        check("failed".equals(perform(installed, "set-root", "old").get("status")),
                "replaced request must fail once");
        check(bridge.releases == 1 && !old.onDisconnected(), "replacement releases and retires the old bridge");
        check(completed(perform(installed, "status", null)).get("stackDepth").equals(0),
                "old request cannot populate the replacement session");
        check(completed(perform(installed, "set-root", "new")).get("applied").equals(true),
                "same factory can apply to the new bridge");
        check("new".equals(replacement.top().template.id), "replacement received the new stack");
    }

    private static void testTeardownDuringApply() throws Exception {
        Bridge bridge = new Bridge();
        CarTemplatePolicy.Session session = GofastrCar.installHostBridge(bridge).get();
        check(session.onConnected(), "connect");
        bridge.duringApply = () -> {
            try {
                CompletableFuture.runAsync(GofastrCar::teardown).get(5, TimeUnit.SECONDS);
            } catch (Exception error) {
                throw new AssertionError("teardown could not finish during apply", error);
            }
        };
        JSONObject result = perform(factory(), "set-root", "root");
        check("failed".equals(result.get("status")), "superseded request must fail");
        check(bridge.releases == 1 && Extensions.service(null, CAPABILITY) == null, "teardown releases the bridge");
    }

    private static void testReuseDuringRelease() throws Exception {
        for (boolean explicitTeardown : new boolean[]{true, false}) {
            Bridge bridge = new Bridge();
            check(GofastrCar.installHostBridge(bridge).get().onConnected(), "connect original bridge");
            CountDownLatch releasing = new CountDownLatch(1);
            CountDownLatch finish = new CountDownLatch(1);
            bridge.duringRelease = () -> {
                releasing.countDown();
                try {
                    check(finish.await(5, TimeUnit.SECONDS), "release should be unblocked by the test");
                } catch (InterruptedException error) {
                    Thread.currentThread().interrupt();
                    throw new AssertionError(error);
                }
            };
            CompletableFuture<Void> oldRelease = CompletableFuture.runAsync(
                    explicitTeardown ? GofastrCar::teardown : GofastrCar::clearHostBridge);
            try {
                check(releasing.await(5, TimeUnit.SECONDS), "old bridge teardown started");
                boolean rejected = false;
                try {
                    GofastrCar.installHostBridge(bridge);
                } catch (IllegalStateException expected) {
                    rejected = true;
                }
                check(rejected, "cannot reinstall the same bridge until release finishes");
                Bridge other = new Bridge();
                check(GofastrCar.installHostBridge(other).get().onConnected(), "another bridge can connect during release");
                completed(perform(factory(), "set-root", "other"));
            } finally {
                finish.countDown();
                oldRelease.get(5, TimeUnit.SECONDS);
            }
            check(bridge.releases == 1, "the old installation releases only once");
            bridge.duringRelease = () -> {};
            check(GofastrCar.installHostBridge(bridge).get().onConnected(), "released bridge can connect again");
            completed(perform(factory(), "set-root", "reused"));
            check("reused".equals(bridge.top().template.id), "catalog uses the new installation");
            GofastrCar.clearHostBridge();
        }
    }

    public static void main(String[] args) throws Exception {
        CompiledExtensions.install();
        switch (args[0]) {
            case "stale": testStale(); break;
            case "disconnect": testDisconnectDuringApply(); break;
            case "projection-loss": testProjectionLossBeforeDisconnect(); break;
            case "startup-discovery": testProjectionConnectsDuringDiscovery(); break;
            case "replacement": testReplacement(); break;
            case "in-flight-replacement": testReplacementDuringApply(); break;
            case "teardown": testTeardownDuringApply(); break;
            case "reuse": testReuseDuringRelease(); break;
            default: throw new AssertionError(args[0]);
        }
    }
}
