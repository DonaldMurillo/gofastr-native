package dev.gofastr.nativeui;

import android.app.PendingIntent;
import android.appwidget.AppWidgetManager;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.view.View;
import android.widget.RemoteViews;
import org.json.JSONArray;
import org.json.JSONObject;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;

public class AndroidWidgetActionsFixture {
    private static final String SCHEME = "notes-demo";
    private static final int LAYOUT_ID = 100;
    private static final int ACTIONS_CONTAINER_ID = 200;
    private static final int ACTION_1_ID = 201;
    private static final int ACTION_2_ID = 202;
    private static final int ACTION_3_ID = 203;

    public static void main(String[] args) {
        try {
            run();
            System.exit(0);
        } catch (Throwable failure) {
            failure.printStackTrace(System.err);
            System.exit(1);
        }
    }

    private static void run() throws Exception {
        Context context = new Context("dev.gofastr.notes", SCHEME);
        context.resources.putId("layout", "gofastr_widget", LAYOUT_ID);
        context.resources.putId("id", "gofastr_widget_actions", ACTIONS_CONTAINER_ID);
        context.resources.putId("id", "gofastr_widget_action_1", ACTION_1_ID);
        context.resources.putId("id", "gofastr_widget_action_2", ACTION_2_ID);
        context.resources.putId("id", "gofastr_widget_action_3", ACTION_3_ID);
        AppWidgetManager manager = AppWidgetManager.getInstance(context);
        manager.widgetIds = new int[]{7};

        check(HomeWidget.available(context), "widget provider should be available when configured");
        ActivityRouteHarness activity = new ActivityRouteHarness(context, SCHEME, true);

        // 1. Publish 1, 2, and 3 actions and verify exact button rendering, hidden slots, and explicit PendingIntents.
        JSONObject oneAction = publishRequest("Summary", "Body text", "/notes", List.of(
            action("new-note", "New note", "/notes/new")
        ));
        JSONObject oneResult = performSync(context, oneAction);
        check("completed".equals(oneResult.optString("status")), "publish 1 action failed: " + oneResult);
        check(oneResult.optJSONObject("widget").optBoolean("published"), "publish 1 action should report published");
        RemoteViews views1 = manager.lastViews.get(7);
        check(views1 != null && views1.layoutId == LAYOUT_ID, "widget layout not applied");
        check(views1.visibility(ACTIONS_CONTAINER_ID) == View.VISIBLE, "actions container should be visible for 1 action");
        checkActionSlot(activity, views1, ACTION_1_ID, 1, "New note", "/notes/new");
        checkSlotHidden(views1, ACTION_2_ID);
        checkSlotHidden(views1, ACTION_3_ID);

        JSONObject twoActions = publishRequest("Summary", "Two actions", "/notes", List.of(
            action("new-note", "New note", "/notes/new"),
            action("inbox", "Inbox", "/inbox?filter=unread")
        ));
        check("completed".equals(performSync(context, twoActions).optString("status")), "publish 2 actions failed");
        RemoteViews views2 = manager.lastViews.get(7);
        check(views2.visibility(ACTIONS_CONTAINER_ID) == View.VISIBLE, "actions container should be visible for 2 actions");
        checkActionSlot(activity, views2, ACTION_1_ID, 1, "New note", "/notes/new");
        checkActionSlot(activity, views2, ACTION_2_ID, 2, "Inbox", "/inbox?filter=unread");
        checkRejected(activity, views1.clicks.get(ACTION_1_ID).intent, "replaced publication");
        checkSlotHidden(views2, ACTION_3_ID);

        JSONObject threeActions = publishRequest("Summary", "Three actions", "/notes", List.of(
            action("new-note", "New note", "/notes/new"),
            action("inbox", "Inbox", "/inbox?filter=unread"),
            action("search_1", "Search", "/notes?view=search")
        ));
        check("completed".equals(performSync(context, threeActions).optString("status")), "publish 3 actions failed");
        RemoteViews views3 = manager.lastViews.get(7);
        check(views3.visibility(ACTIONS_CONTAINER_ID) == View.VISIBLE, "actions container should be visible for 3 actions");
        checkActionSlot(activity, views3, ACTION_1_ID, 1, "New note", "/notes/new");
        checkActionSlot(activity, views3, ACTION_2_ID, 2, "Inbox", "/inbox?filter=unread");
        checkActionSlot(activity, views3, ACTION_3_ID, 3, "Search", "/notes?view=search");
        PendingIntent bodyTap = views3.clicks.get(android.R.id.content);
        check(bodyTap != null && bodyTap.requestCode == 0, "body tap request code should remain 0");
        check(bodyTap.intent.getComponent() != null && bodyTap.intent.getComponent().getPackageName().equals("dev.gofastr.notes"),
            "body tap should use explicit component");
        checkRoute(activity, bodyTap.intent, "/notes", "widget body deep link");

        String savedBeforeInvalid = context.prefs.getString("snapshot", null);
        check(savedBeforeInvalid != null, "valid snapshot should be persisted");

        // 2. Reject >3 actions, duplicate IDs, blank labels, and non-local routes without mutating stored state.
        List<JSONObject> invalidRequests = List.of(
            publishRequest("Too many", "Body", "/notes", List.of(
                action("a1", "One", "/one"),
                action("a2", "Two", "/two"),
                action("a3", "Three", "/three"),
                action("a4", "Four", "/four")
            )),
            publishRequest("Duplicate", "Body", "/notes", List.of(
                action("dup", "One", "/one"),
                action("dup", "Two", "/two")
            )),
            publishRequest("Empty label", "Body", "/notes", List.of(
                action("a1", "", "/one")
            )),
            publishRequest("Blank label", "Body", "/notes", List.of(
                action("a1", "   \t ", "/one")
            )),
            publishRequest("Long label", "Body", "/notes", List.of(
                action("a1", "x".repeat(65), "/one")
            )),
            publishRequest("Bad ID", "Body", "/notes", List.of(
                action("bad/id", "One", "/one")
            )),
            publishRequest("HTTPS route", "Body", "/notes", List.of(
                action("a1", "External", "https://example.com/notes")
            )),
            publishRequest("Javascript route", "Body", "/notes", List.of(
                action("a1", "JS", "javascript:alert(1)")
            )),
            publishRequest("Traversal route", "Body", "/notes", List.of(
                action("a1", "Back", "/notes/../secret")
            )),
            publishRequest("Encoded traversal", "Body", "/notes", List.of(
                action("a1", "Back", "/notes/%2e%2e/secret")
            )),
            publishRequest("Authority route", "Body", "/notes", List.of(
                action("a1", "Auth", "//evil.example/notes")
            )),
            publishRequest("Fragment route", "Body", "/notes", List.of(
                action("a1", "Frag", "/notes#frag")
            ))
        );
        for (JSONObject invalid : invalidRequests) {
            JSONObject failure = performSync(context, invalid);
            check("failed".equals(failure.optString("status")), "invalid snapshot was accepted: " + invalid);
            String message = failure.optString("message");
            check(!message.contains("https://") && !message.contains("javascript:") && !message.contains("secret"),
                "failure message leaked widget content: " + message);
            check(savedBeforeInvalid.equals(context.prefs.getString("snapshot", null)),
                "invalid publish mutated stored widget state");
        }

        // 3. Only current issued action tokens authorize widget routing in either lifecycle path.
        PendingIntent secondActionPI = views3.clicks.get(ACTION_2_ID);
        checkRoute(activity, secondActionPI.intent, "/inbox?filter=unread", "action after invalid publishes");
        ActivityRouteHarness disabledActivity = new ActivityRouteHarness(context, SCHEME, false);
        checkRejected(disabledActivity, secondActionPI.intent, "action with widgets disabled");

        ComponentName component = new ComponentName("dev.gofastr.notes", "dev.gofastr.notes.MainActivity");
        Uri ordinaryLink = Uri.parse(SCHEME + ":/inbox?filter=unread");
        checkRoute(activity, new Intent(Intent.ACTION_VIEW, ordinaryLink).setComponent(component),
            "/inbox?filter=unread", "ordinary deep link");
        checkRejected(activity, withActionExtra(new Intent(Intent.ACTION_VIEW, ordinaryLink), component, "inbox"),
            "external marker matching a published action");
        checkRejected(activity, new Intent(HomeWidget.OPEN_ACTION).setComponent(component), "missing token");
        checkRejected(activity, new Intent(HomeWidget.OPEN_ACTION, ordinaryLink).setComponent(component), "route supplied as token");
        checkRejected(activity, new Intent(HomeWidget.OPEN_ACTION, Uri.parse("gofastr-widget-action:00000000-0000-4000-8000-000000000000"))
            .setComponent(component), "unknown token");
        for (Intent untrusted : List.of(
            withActionExtra(new Intent(Intent.ACTION_VIEW, Uri.parse("https://evil.example/notes")), component, "ext"),
            withActionExtra(new Intent(Intent.ACTION_VIEW, Uri.parse("javascript:alert(1)")), component, "js"),
            withActionExtra(new Intent(Intent.ACTION_VIEW, Uri.parse(SCHEME + "://evil.example/notes")), component, "auth"),
            withActionExtra(new Intent(Intent.ACTION_VIEW, Uri.parse(SCHEME + ":/notes/../secret")), component, "trav"),
            withActionExtra(new Intent(Intent.ACTION_VIEW, Uri.parse(SCHEME + ":/notes/%2e%2e/secret")), component, "enc-trav"),
            withActionExtra(new Intent(Intent.ACTION_VIEW, Uri.parse(SCHEME + ":/notes#frag")), component, "frag"),
            withActionExtra(new Intent(Intent.ACTION_VIEW, Uri.parse("other-scheme:/notes")), component, "scheme"),
            withActionExtra(new Intent(Intent.ACTION_MAIN, Uri.parse(SCHEME + ":/notes")), component, "main"),
            withActionExtra(new Intent(Intent.ACTION_VIEW, Uri.parse(SCHEME + ":/notes")), component, "bad/id"),
            withActionExtra(new Intent(Intent.ACTION_VIEW, Uri.parse(SCHEME + ":/notes")), component, "")
        )) {
            checkRejected(activity, untrusted, "malformed legacy marker: " + untrusted);
        }

        // 4. Corrupted storage renders empty state with all action buttons hidden and cleared.
        context.prefs.edit().putString("snapshot", "{\"title\":\"Corrupt\",\"route\":\"/notes\",\"actions\":[{\"id\":\"x\",\"label\":\"Evil\",\"route\":\"https://evil.example\"}]}").commit();
        new HomeWidget().onUpdate(context, manager, new int[]{7});
        RemoteViews corruptViews = manager.lastViews.get(7);
        check(corruptViews.visibility(ACTIONS_CONTAINER_ID) == View.GONE, "corrupted storage left actions visible");
        checkSlotHidden(corruptViews, ACTION_1_ID);
        checkSlotHidden(corruptViews, ACTION_2_ID);
        checkSlotHidden(corruptViews, ACTION_3_ID);
        checkRejected(activity, secondActionPI.intent, "action with damaged snapshot");

        // Re-publish valid actions, then clear and confirm all buttons and stored actions are cleared.
        check("completed".equals(performSync(context, threeActions).optString("status")), "re-publish failed");
        Intent clearedAction = manager.lastViews.get(7).clicks.get(ACTION_2_ID).intent;
        JSONObject clearResult = performSync(context, JSON.object("operation", "clear"));
        check("completed".equals(clearResult.optString("status")), "clear failed: " + clearResult);
        check(!clearResult.optJSONObject("widget").optBoolean("published"), "clear should report published=false");
        check(context.prefs.getString("snapshot", null) == null, "clear did not remove stored snapshot");
        RemoteViews clearedViews = manager.lastViews.get(7);
        check(clearedViews.visibility(ACTIONS_CONTAINER_ID) == View.GONE, "clear left actions container visible");
        checkSlotHidden(clearedViews, ACTION_1_ID);
        checkSlotHidden(clearedViews, ACTION_2_ID);
        checkSlotHidden(clearedViews, ACTION_3_ID);
        checkRejected(activity, clearedAction, "cleared action");

        check("completed".equals(performSync(context, threeActions).optString("status")), "publish after clear failed");
        RemoteViews republished = manager.lastViews.get(7);
        checkActionSlot(activity, republished, ACTION_2_ID, 2, "Inbox", "/inbox?filter=unread");
        checkRejected(activity, clearedAction, "cleared action after identical republish");
        check(!clearedAction.getData().toString().equals(republished.clicks.get(ACTION_2_ID).intent.getData().toString()),
            "identical republish must use a different PendingIntent identity");

        String savedDefault = context.prefs.getString("snapshot", null);
        JSONObject namedPublish = publishRequest("Tasks", "Feed", "/notes", List.of()).put("kind", "tasks");
        check("unsupported".equals(performSync(context, namedPublish).optString("status")), "named kind publish should be unsupported");
        check("unsupported".equals(performSync(context, JSON.object("operation", "clear", "kind", "tasks")).optString("status")), "named kind clear should be unsupported");
        check("unsupported".equals(performSync(context, JSON.object("operation", "status", "kind", "tasks")).optString("status")), "named kind status should be unsupported");
        check("failed".equals(performSync(context, JSON.object("operation", "clear", "kind", "bad/kind")).optString("status")), "invalid kind should fail");
        check(savedDefault != null && savedDefault.equals(context.prefs.getString("snapshot", null)), "named kind requests must not modify default snapshot");

        // 5. GofastrActivity.connect legacy-hello downgrade when older Go runtimes reject widget-actions/v1.
        WidgetConnectHarness.verifyDowngrades();
    }

    private static void checkActionSlot(ActivityRouteHarness activity, RemoteViews views, int buttonId, int expectedRequestCode, String expectedLabel, String expectedRoute) {
        check(views.visibility(buttonId) == View.VISIBLE, "button " + buttonId + " should be visible");
        check(expectedLabel.equals(views.texts.get(buttonId)), "button " + buttonId + " label mismatch: " + views.texts.get(buttonId));
        check(expectedLabel.equals(views.descriptions.get(buttonId)), "button " + buttonId + " contentDescription mismatch");
        PendingIntent pi = views.clicks.get(buttonId);
        check(pi != null, "button " + buttonId + " missing PendingIntent");
        check(pi.requestCode == expectedRequestCode, "button " + buttonId + " requestCode=" + pi.requestCode + " want=" + expectedRequestCode);
        int expectedFlags = PendingIntent.FLAG_IMMUTABLE;
        check(pi.flags == expectedFlags, "button " + buttonId + " flags=" + pi.flags + " want=" + expectedFlags);
        check(pi.intent != null && pi.intent.getComponent() != null, "button " + buttonId + " intent missing explicit component");
        check("dev.gofastr.notes".equals(pi.intent.getComponent().getPackageName()), "button " + buttonId + " wrong package");
        check(HomeWidget.OPEN_ACTION.equals(pi.intent.getAction()), "button " + buttonId + " wrong intent action");
        checkRoute(activity, pi.intent, expectedRoute, "button " + buttonId);
    }

    private static void checkRejected(ActivityRouteHarness activity, Intent intent, String description) {
        checkRoute(activity, intent, "", description);
    }

    private static void checkRoute(ActivityRouteHarness activity, Intent intent, String expected, String description) {
        String cold = activity.coldLaunchRoute(intent);
        String warm = activity.warmLaunchRoute(intent);
        check(expected.equals(cold) && expected.equals(warm),
            description + " resolved to cold='" + cold + "', warm='" + warm + "', expected '" + expected + "'");
    }

    private static void checkSlotHidden(RemoteViews views, int buttonId) {
        check(views.visibility(buttonId) == View.GONE, "unused button " + buttonId + " should be GONE");
        check("".equals(views.texts.get(buttonId)), "unused button " + buttonId + " text should be cleared");
        check(views.clicks.get(buttonId) == null, "unused button " + buttonId + " click PendingIntent should be null");
    }

    private static JSONObject action(String id, String label, String route) {
        return JSON.object("id", id, "label", label, "route", route);
    }

    private static JSONObject publishRequest(String title, String text, String route, List<JSONObject> actions) {
        JSONArray array = new JSONArray();
        for (JSONObject entry : actions) array.put(entry);
        return JSON.object("operation", "publish", "snapshot",
            JSON.object("title", title, "text", text, "route", route, "actions", array));
    }

    private static Intent withActionExtra(Intent intent, ComponentName component, String actionId) {
        intent.setComponent(component);
        intent.putExtra(HomeWidget.ACTION_ID_EXTRA, actionId);
        return intent;
    }

    private static JSONObject performSync(Context context, JSONObject request) throws Exception {
        CountDownLatch done = new CountDownLatch(1);
        AtomicReference<JSONObject> answer = new AtomicReference<>();
        HomeWidget.perform(context, request, result -> {
            answer.set(result);
            done.countDown();
        });
        check(done.await(5, TimeUnit.SECONDS), "HomeWidget.perform timed out");
        return answer.get();
    }

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
