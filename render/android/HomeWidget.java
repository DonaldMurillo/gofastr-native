package dev.gofastr.nativeui;

import android.app.PendingIntent;
import android.appwidget.AppWidgetManager;
import android.appwidget.AppWidgetProvider;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.content.res.Configuration;
import android.graphics.Color;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.View;
import android.widget.RemoteViews;
import org.json.JSONArray;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.function.Consumer;

/** A public, bounded snapshot rendered without starting the Go runtime. */
public final class HomeWidget extends AppWidgetProvider {
    private static final String STORE = "gofastr.widget";
    private static final String SNAPSHOT = "snapshot";
    private static final String ACTION_TOKEN_PREFIX = "actionToken.";
    public static final String SCHEME_METADATA = "dev.gofastr.nativeui.widgetScheme";
    public static final String ACTIONS_CAPABILITY = "widget-actions/v1";
    static final String ACTION_ID_EXTRA = "gofastr.widget.actionId";
    static final String OPEN_ACTION = "dev.gofastr.nativeui.OPEN_WIDGET_ACTION";
    static final int MAX_ACTIONS = 3;
    private static final int ACTION_REQUEST_CODE_BASE = 1;
    private static final String ACTIONS_CONTAINER_ID = "gofastr_widget_actions";
    private static final String[] ACTION_BUTTON_IDS = new String[]{
        "gofastr_widget_action_1",
        "gofastr_widget_action_2",
        "gofastr_widget_action_3"
    };
    private static final ExecutorService worker = Executors.newSingleThreadExecutor();
    private static SharedPreferences store(Context context) { return context.getSharedPreferences(STORE, Context.MODE_PRIVATE); }

    public static boolean available(Context context) {
        try {
            ApplicationInfo info = context.getPackageManager().getApplicationInfo(context.getPackageName(), PackageManager.GET_META_DATA);
            String scheme = info.metaData == null ? "" : info.metaData.getString(SCHEME_METADATA, "");
            if (!validScheme(scheme)) return false;
            context.getPackageManager().getReceiverInfo(new ComponentName(context, HomeWidget.class), 0);
            return true;
        } catch (Exception failure) { return false; }
    }

    /** Completion is delivered once on main. No request asks the launcher to pin a widget. */
    public static void perform(Context context, JSONObject request, Consumer<JSONObject> completion) {
        Context app = context.getApplicationContext();
        JSONObject operation = JSON.copy(request);
        Handler main = new Handler(Looper.getMainLooper());
        worker.execute(() -> {
            JSONObject result;
            try {
                if (!available(app)) result = JSON.object("status", "unsupported");
                else {
                    String kind = optionalString(operation, "kind");
                    if (!kind.isEmpty()) {
                        if (!validToken(kind)) throw new IllegalArgumentException("Invalid widget kind");
                        result = JSON.object("status", "unsupported");
                    } else {
                        String action = operation.getString("operation");
                        JSONObject snapshot = operation.optJSONObject(SNAPSHOT);
                        if ("publish".equals(action)) {
                            validate(snapshot);
                            write(app, snapshot);
                        } else if ("clear".equals(action) || "status".equals(action)) {
                            if (operation.has(SNAPSHOT) && !operation.isNull(SNAPSHOT)) throw new IllegalArgumentException("Only publishing accepts widget content");
                            if ("clear".equals(action)) write(app, null);
                        } else throw new IllegalArgumentException("Unknown widget operation");
                        boolean published = read(store(app).getString(SNAPSHOT, null)) != null;
                        if (!"status".equals(action)) updateAll(app);
                        result = JSON.object("status", "completed", "widget", JSON.object("published", published));
                    }
                }
            } catch (Exception failure) {
                // Do not echo widget content or storage paths into service errors.
                result = JSON.object("status", "failed", "message", "The widget snapshot could not be updated.");
            }
            JSONObject answer = result;
            main.post(() -> completion.accept(answer));
        });
    }

    private static void write(Context context, JSONObject snapshot) {
        SharedPreferences.Editor editor = store(context).edit();
        if (snapshot == null) editor.remove(SNAPSHOT);
        else editor.putString(SNAPSHOT, snapshot.toString());
        JSONArray actions = JSON.array(snapshot, "actions");
        // Replace the snapshot and its tokens in one preferences transaction.
        for (int index = 0; index < MAX_ACTIONS; index++) {
            String key = ACTION_TOKEN_PREFIX + index;
            if (index < actions.length()) editor.putString(key, UUID.randomUUID().toString());
            else editor.remove(key);
        }
        if (!editor.commit()) throw new IllegalStateException("Widget snapshot could not be stored");
    }

    private static JSONObject read(String saved) throws Exception {
        if (saved == null) return null;
        if (saved.getBytes(StandardCharsets.UTF_8).length > 16384) throw new IllegalArgumentException("Widget snapshot exceeds 16 KiB");
        JSONObject value = new JSONObject(saved);
        validate(value);
        return value;
    }

    static void validate(JSONObject snapshot) throws Exception {
        if (snapshot == null || snapshot.toString().getBytes(StandardCharsets.UTF_8).length > 16384) throw new IllegalArgumentException("Missing or large widget snapshot");
        String title = requireString(snapshot, "title");
        String text = optionalString(snapshot, "text");
        String route = requireString(snapshot, "route");
        if (title.isEmpty() || !text(title, 200, false) || !text(text, 2048, true) || !localRoute(route)) throw new IllegalArgumentException("Invalid widget content");
        JSONArray items = snapshot.optJSONArray("items");
        if (snapshot.has("items") && !snapshot.isNull("items") && items == null) throw new IllegalArgumentException("Invalid widget items");
        if (items != null) {
            if (items.length() > 4) throw new IllegalArgumentException("Too many widget items");
            Set<String> identifiers = new HashSet<>();
            for (int index = 0; index < items.length(); index++) {
                JSONObject item = items.getJSONObject(index);
                String id = requireString(item, "id"), name = requireString(item, "title"), subtitle = optionalString(item, "subtitle");
                if (!validToken(id) || !identifiers.add(id) || name.isEmpty() || !text(name, 200, false) || !text(subtitle, 512, true)) throw new IllegalArgumentException("Invalid widget item");
            }
        }
        JSONArray actions = snapshot.optJSONArray("actions");
        if (snapshot.has("actions") && !snapshot.isNull("actions") && actions == null) throw new IllegalArgumentException("Invalid widget actions");
        if (actions != null) {
            if (actions.length() > MAX_ACTIONS) throw new IllegalArgumentException("Too many widget actions");
            Set<String> actionIds = new HashSet<>();
            for (int index = 0; index < actions.length(); index++) {
                JSONObject action = actions.getJSONObject(index);
                String id = requireString(action, "id");
                String label = requireString(action, "label");
                String actionRoute = requireString(action, "route");
                if (!validToken(id) || !actionIds.add(id) || isBlank(label) || !text(label, 64, false) || !localRoute(actionRoute)) {
                    throw new IllegalArgumentException("Invalid widget action");
                }
            }
        }
    }

    private static String requireString(JSONObject object, String key) {
        Object value = object == null ? null : object.opt(key);
        if (!(value instanceof String)) throw new IllegalArgumentException("Missing widget string " + key);
        return (String) value;
    }

    private static String optionalString(JSONObject object, String key) {
        if (object == null || !object.has(key) || object.isNull(key)) return "";
        Object value = object.opt(key);
        if (!(value instanceof String)) throw new IllegalArgumentException("Invalid widget string " + key);
        return (String) value;
    }

    private static boolean validScheme(String scheme) {
        return scheme != null && scheme.matches("[a-z][a-z0-9+.-]{0,63}");
    }

    private static boolean validToken(String value) {
        return value != null && value.matches("[A-Za-z0-9._:-]{1,64}");
    }

    private static boolean isBlank(String value) {
        if (value == null || value.isEmpty()) return true;
        for (int index = 0; index < value.length(); index++) {
            char character = value.charAt(index);
            if (!Character.isWhitespace(character) && !Character.isSpaceChar(character)) return false;
        }
        return true;
    }

    private static boolean text(String value, int maximum, boolean multiline) {
        if (value.getBytes(StandardCharsets.UTF_8).length > maximum) return false;
        for (int index = 0; index < value.length(); index++) {
            char character = value.charAt(index);
            if (Character.isHighSurrogate(character)) {
                if (++index >= value.length() || !Character.isLowSurrogate(value.charAt(index))) return false;
            } else if (Character.isLowSurrogate(character) || Character.isISOControl(character) && !(multiline && (character == '\n' || character == '\t'))) return false;
        }
        return true;
    }

    private static boolean localRoute(String route) {
        if (!text(route, 2048, false) || !route.startsWith("/") || route.startsWith("//") || route.contains("\\") || route.contains("#")) return false;
        for (int offset = 0; offset < route.length(); offset++) if (Character.isWhitespace(route.charAt(offset)) || Character.isSpaceChar(route.charAt(offset))) return false;
        try {
            java.net.URI parsed = new java.net.URI(route);
            String path = parsed.getPath();
            String decoded = Uri.decode(route);
            if (parsed.isAbsolute() || parsed.getRawAuthority() != null || path == null || path.contains("//") || path.contains("\\") || path.contains("?") || path.contains("#") || parsed.getRawPath().toLowerCase(java.util.Locale.ROOT).contains("%2f") || !text(decoded, 2048, false)) return false;
            for (String segment : path.split("/", -1)) if (segment.equals(".") || segment.equals("..")) return false;
            return true;
        } catch (Exception failure) { return false; }
    }

    private static String actionData(String token) {
        return "gofastr-widget-action:" + token;
    }

    private static Intent actionIntent(Intent baseLaunch, String token) {
        if (baseLaunch == null || token == null) return null;
        ComponentName component = baseLaunch.getComponent();
        if (component == null) return null;
        // The token is part of the PendingIntent identity, so republishing cannot refresh an old handle.
        Intent intent = new Intent(OPEN_ACTION, Uri.parse(actionData(token)));
        intent.setComponent(component);
        intent.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP | Intent.FLAG_ACTIVITY_CLEAR_TOP);
        return intent;
    }

    /** Resolves an issued token against the current validated snapshot. */
    static String actionRoute(Context context, Intent intent) {
        if (!OPEN_ACTION.equals(intent.getAction()) || intent.getData() == null) return "";
        String data = intent.getData().toString();
        try {
            Map<String, ?> saved = store(context).getAll();
            JSONArray actions = JSON.array(read((String) saved.get(SNAPSHOT)), "actions");
            for (int index = 0; index < actions.length(); index++) {
                Object token = saved.get(ACTION_TOKEN_PREFIX + index);
                if (token instanceof String && data.equals(actionData((String) token))) {
                    return actions.getJSONObject(index).getString("route");
                }
            }
        } catch (Exception ignored) {
            // Damaged storage cannot authorize an action.
        }
        return "";
    }

    private static void updateAll(Context context) {
        AppWidgetManager manager = AppWidgetManager.getInstance(context);
        for (int identifier : manager.getAppWidgetIds(new ComponentName(context, HomeWidget.class))) update(context, manager, identifier);
    }

    private static synchronized void update(Context context, AppWidgetManager manager, int identifier) {
        Map<String, ?> saved = store(context).getAll();
        JSONObject snapshot = null;
        try { snapshot = read((String) saved.get(SNAPSHOT)); } catch (Exception ignored) { /* Render a safe empty state if storage is damaged. */ }
        String title = context.getApplicationInfo().loadLabel(context.getPackageManager()).toString();
        String summary = "Open the app to choose widget content.";
        String route = "/";
        if (snapshot != null) {
            title = snapshot.optString("title"); route = snapshot.optString("route");
            StringBuilder body = new StringBuilder(snapshot.optString("text", ""));
            JSONArray items = JSON.array(snapshot, "items");
            for (int index = 0; index < items.length(); index++) {
                JSONObject item = items.optJSONObject(index);
                if (item == null) continue;
                if (body.length() > 0) body.append('\n');
                body.append(item.optString("title"));
                String subtitle = item.optString("subtitle", "");
                if (!subtitle.isEmpty()) body.append(": ").append(subtitle);
            }
            summary = body.toString();
        }
        JSONArray actions = JSON.array(snapshot, "actions");
        int layout=context.getResources().getIdentifier("gofastr_widget", "layout", context.getPackageName());
        if(layout==0)throw new IllegalStateException("Widget layout was not packaged");
        RemoteViews views = new RemoteViews(context.getPackageName(), layout);
        views.setTextViewText(android.R.id.text1, title);
        views.setTextViewText(android.R.id.text2, summary);
        views.setInt(android.R.id.text1, "setMaxLines", 1);
        views.setBoolean(android.R.id.text2, "setSingleLine", false);
        int height = manager.getAppWidgetOptions(identifier).getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_HEIGHT, 110);
        boolean dark = (context.getResources().getConfiguration().uiMode & Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES;
        for (int id : new int[]{android.R.id.text1, android.R.id.text2}) {
            views.setTextColor(id, dark ? Color.WHITE : Color.BLACK);
            views.setInt(id, "setBackgroundColor", dark ? Color.rgb(32, 33, 36) : Color.WHITE);
        }
        views.setInt(android.R.id.content, "setBackgroundColor", dark ? Color.rgb(32, 33, 36) : Color.WHITE);
        String scheme = "";
        Intent baseLaunch = null;
        try {
            ApplicationInfo info = context.getPackageManager().getApplicationInfo(context.getPackageName(), PackageManager.GET_META_DATA);
            scheme = info.metaData == null ? "" : info.metaData.getString(SCHEME_METADATA, "");
            baseLaunch = context.getPackageManager().getLaunchIntentForPackage(context.getPackageName());
            if (baseLaunch != null && validScheme(scheme)) {
                Intent tapIntent = new Intent(baseLaunch);
                tapIntent.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP | Intent.FLAG_ACTIVITY_CLEAR_TOP);
                if (snapshot == null) tapIntent.setAction(Intent.ACTION_MAIN).setData(null);
                else tapIntent.setAction(Intent.ACTION_VIEW).setData(Uri.parse(scheme + ":" + route));
                PendingIntent tap = PendingIntent.getActivity(context, 0, tapIntent, PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
                views.setOnClickPendingIntent(android.R.id.text1, tap);
                views.setOnClickPendingIntent(android.R.id.text2, tap);
                views.setOnClickPendingIntent(android.R.id.content, tap);
            }
        } catch (Exception ignored) { /* The visible snapshot remains useful without an app launch target. */ }
        int actionsContainer = context.getResources().getIdentifier(ACTIONS_CONTAINER_ID, "id", context.getPackageName());
        int visibleActions = 0;
        for (int index = 0; index < MAX_ACTIONS; index++) {
            int buttonId = context.getResources().getIdentifier(ACTION_BUTTON_IDS[index], "id", context.getPackageName());
            if (buttonId == 0) continue;
            Intent actionLaunch = null;
            String label = "";
            if (index < actions.length() && validScheme(scheme)) {
                label = actions.optJSONObject(index).optString("label");
                Object token = saved.get(ACTION_TOKEN_PREFIX + index);
                if (token instanceof String) actionLaunch = actionIntent(baseLaunch, (String) token);
            }
            if (actionLaunch != null) {
                PendingIntent actionTap = PendingIntent.getActivity(
                    context,
                    ACTION_REQUEST_CODE_BASE + index,
                    actionLaunch,
                    PendingIntent.FLAG_IMMUTABLE
                );
                views.setViewVisibility(buttonId, View.VISIBLE);
                views.setTextViewText(buttonId, label);
                views.setTextColor(buttonId, dark ? Color.WHITE : Color.BLACK);
                views.setInt(buttonId, "setBackgroundColor", dark ? Color.rgb(53, 54, 58) : Color.rgb(236, 238, 241));
                views.setContentDescription(buttonId, label);
                views.setOnClickPendingIntent(buttonId, actionTap);
                visibleActions++;
            } else {
                views.setViewVisibility(buttonId, View.GONE);
                views.setTextViewText(buttonId, "");
                views.setContentDescription(buttonId, "");
                views.setOnClickPendingIntent(buttonId, null);
            }
        }
        if (actionsContainer != 0) {
            views.setViewVisibility(actionsContainer, visibleActions > 0 ? View.VISIBLE : View.GONE);
        }
        int reserved = visibleActions == 0 ? 35 : 88;
        views.setInt(android.R.id.text2, "setMaxLines", Math.max(visibleActions == 0 ? 2 : 1, Math.min(12, (height - reserved) / 18)));
        manager.updateAppWidget(identifier, views);
    }

    @Override public void onUpdate(Context context, AppWidgetManager manager, int[] identifiers) {
        for (int identifier : identifiers) update(context, manager, identifier);
    }
    @Override public void onAppWidgetOptionsChanged(Context context, AppWidgetManager manager, int identifier, Bundle options) {
        update(context, manager, identifier);
    }
}
