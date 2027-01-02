package dev.gofastr.nativeui;

import android.app.Activity;
import android.os.Build;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import org.json.JSONObject;

public final class WatchAdapterTest {
    private static final class Host implements ExtensionHost {
        final Activity activity = new Activity();

        @Override public Activity activity() { return activity; }
        @Override public void post(Runnable work) { work.run(); }
        @Override public void postDelayed(Runnable work, long delayMillis) {}
        @Override public void removeCallbacks(Runnable work) {}
    }

    private static final class Transport implements WatchCompanionPolicy.Transport {
        int sends;
        int cancellations;
        WatchCompanionPolicy.SendCallback callback;
        Runnable duringStatus = () -> {};

        @Override public boolean isAvailable() { return true; }
        @Override public WatchCompanionPolicy.StatusSnapshot status() {
            duringStatus.run();
            return new WatchCompanionPolicy.StatusSnapshot(true, true, true);
        }
        @Override public boolean publishState(long revision, Map<String, String> entries) { return true; }
        @Override public WatchCompanionPolicy.SendHandle sendMessage(
            String id, String topic, String payload, int timeout, WatchCompanionPolicy.SendCallback callback
        ) {
            sends++;
            this.callback = callback;
            return () -> cancellations++;
        }
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static JSONObject sendRequest() throws Exception {
        return new JSONObject().put("operation", "send-message").put("topic", "ping");
    }

    private static void staleSend() throws Exception {
        Transport transport = new Transport();
        GofastrWatch.installTransport(transport);
        List<JSONObject> results = new ArrayList<>();
        new GofastrWatch().perform(new Host(), sendRequest(), results::add);
        check(transport.sends == 0, "deferred response without foreground authority reached the transport");
        check(results.size() == 1 && "cancelled".equals(results.get(0).opt("status")), "send must settle cancelled");
    }

    private static void nonWatchAssociation() throws Exception {
        for (int api : new int[]{26, 33}) {
            Build.VERSION.SDK_INT = api;
            List<JSONObject> results = new ArrayList<>();
            new GofastrWatch().perform(new Host(), new JSONObject().put("operation", "status"), results::add);
            check(results.size() == 1 && "completed".equals(results.get(0).opt("status")), "status must complete");
            JSONObject status = results.get(0).optJSONObject("result");
            check(Boolean.FALSE.equals(status.opt("paired")), "non-watch association reported as paired on API " + api);
            check(Boolean.FALSE.equals(status.opt("companionInstalled")), "unconfirmed companion install");
            check(Boolean.FALSE.equals(status.opt("reachable")), "unconfirmed reachability");
        }
        GofastrWatch.installTransport(new Transport());
        List<JSONObject> results = new ArrayList<>();
        new GofastrWatch().perform(new Host(), new JSONObject().put("operation", "status"), results::add);
        check(Boolean.TRUE.equals(results.get(0).optJSONObject("result").opt("paired")), "watch identified by app transport");
    }

    private static void ownerLoss() throws Exception {
        Transport transport = new Transport();
        GofastrWatch.installTransport(transport);
        GofastrWatch adapter = new GofastrWatch();
        Host host = new Host();
        List<JSONObject> results = new ArrayList<>();
        Extensions.ForegroundAction action = new Extensions.ForegroundAction(new Object());
        adapter.perform(host, sendRequest(), action, results::add);
        check(transport.sends == 1 && results.isEmpty(), "live foreground send must start");

        // A screen change ends the send while the Activity stays resumed.
        action.lose();
        action.lose();
        transport.callback.onReply("late response");
        check(transport.cancellations == 1, "screen loss must cancel the transport once");
        check(results.size() == 1 && "cancelled".equals(results.get(0).opt("status")), "screen loss must settle once");

        results.clear();
        adapter.perform(host, sendRequest(), action, results::add);
        check(transport.sends == 1 && results.size() == 1, "returning to the Activity must not revive an old action");
        check("cancelled".equals(results.get(0).opt("status")), "old action must settle cancelled");

        results.clear();
        Extensions.ForegroundAction changing = new Extensions.ForegroundAction(new Object());
        transport.duringStatus = changing::lose;
        adapter.perform(host, sendRequest(), changing, results::add);
        check(transport.sends == 1 && results.size() == 1, "check authority again after reading reachability");
        check("cancelled".equals(results.get(0).opt("status")), "action lost before transport must settle cancelled");

        results.clear();
        transport.duringStatus = () -> {};
        Extensions.ForegroundAction next = new Extensions.ForegroundAction(new Object());
        adapter.perform(host, sendRequest(), next, results::add);
        check(transport.sends == 2 && results.isEmpty(), "new screen action must be able to send");
        transport.callback.onReply("ok");
        next.close();
        next.lose();
        check(transport.cancellations == 1, "completed send must not be cancelled");
        check(results.size() == 1 && "completed".equals(results.get(0).opt("status")), "new action must settle completed");
    }

    public static void main(String[] args) throws Exception {
        int defaultSdk = Build.VERSION.SDK_INT;
        for (String scenario : args) {
            GofastrWatch.installTransport(null);
            Build.VERSION.SDK_INT = defaultSdk;
            switch (scenario) {
                case "stale-send": staleSend(); break;
                case "non-watch-association": nonWatchAssociation(); break;
                case "owner-loss": ownerLoss(); break;
                default: throw new AssertionError("Unknown scenario: " + scenario);
            }
        }
    }
}
