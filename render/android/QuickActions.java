package dev.gofastr.nativeui;

import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.net.Uri;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import org.json.JSONArray;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.function.Consumer;

/** Dynamic home-screen launcher quick actions backed by Android ShortcutManager. */
public final class QuickActions {
    public static final String CAPABILITY = "quick-actions/v1";
    static final String OPEN_ACTION = "dev.gofastr.nativeui.OPEN_QUICK_ACTION";
    private static final String STORE = "gofastr.quickactions";
    private static final String ITEMS_KEY = "items";
    private static final String TOKEN_PREFIX = "token.";
    private static final String TOKEN_SCHEME = "gofastr-quickaction";
    private static final String TOKEN_HOST = "open";
    static final int MAX_ITEMS = 4;
    private static final ExecutorService worker = Executors.newSingleThreadExecutor();

    private QuickActions() {}

    public static boolean available(Context context) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N_MR1 || context == null) return false;
        return context.getSystemService(ShortcutManager.class) != null;
    }

    public static void perform(Context context, JSONObject request, Consumer<JSONObject> completion) {
        Context app = context.getApplicationContext();
        JSONObject operation = JSON.copy(request);
        Handler main = new Handler(Looper.getMainLooper());
        worker.execute(() -> {
            JSONObject result;
            try {
                if (!available(app)) {
                    result = JSON.object("status", "unsupported");
                } else {
                    String action = operation.getString("operation");
                    if ("publish".equals(action)) {
                        JSONArray items = validateItems(operation);
                        applyPublish(app, items);
                    } else if ("clear".equals(action)) {
                        if (operation.has("items") && !operation.isNull("items") && operation.getJSONArray("items").length() > 0) {
                            throw new IllegalArgumentException("Only publish accepts quick action items");
                        }
                        applyClear(app);
                    } else if ("status".equals(action)) {
                        if (operation.has("items") && !operation.isNull("items") && operation.getJSONArray("items").length() > 0) {
                            throw new IllegalArgumentException("Only publish accepts quick action items");
                        }
                    } else {
                        throw new IllegalArgumentException("Unsupported quick action operation");
                    }
                    int count = currentCount(app);
                    result = JSON.object("status", "completed", "quickActions", JSON.object("published", count > 0, "count", count));
                }
            } catch (Exception failure) {
                result = JSON.object("status", "failed", "message", "Quick actions could not be updated.");
            }
            JSONObject answer = result;
            main.post(() -> completion.accept(answer));
        });
    }

    public static String actionRoute(Context context, Intent intent) {
        if (context == null || intent == null || !OPEN_ACTION.equals(intent.getAction())) return "";
        Uri data = intent.getData();
        if (data == null || !TOKEN_SCHEME.equals(data.getScheme()) || !TOKEN_HOST.equals(data.getHost())) return "";
        String token = data.getQueryParameter("token");
        if (token == null || token.isEmpty()) return "";
        SharedPreferences prefs = store(context);
        try {
            String raw = prefs.getString(ITEMS_KEY, null);
            if (raw == null || raw.getBytes(StandardCharsets.UTF_8).length > 8192) return "";
            JSONArray items = new JSONArray(raw);
            for (int index = 0; index < items.length() && index < MAX_ITEMS; index++) {
                String expected = prefs.getString(TOKEN_PREFIX + index, "");
                if (!expected.isEmpty() && constantTimeEquals(expected, token)) {
                    String route = items.getJSONObject(index).optString("route", "");
                    return validLocalRoute(route) ? route : "";
                }
            }
        } catch (Exception ignored) {
            return "";
        }
        return "";
    }

    private static SharedPreferences store(Context context) {
        return context.getSharedPreferences(STORE, Context.MODE_PRIVATE);
    }

    private static JSONArray validateItems(JSONObject operation) throws Exception {
        if (operation.toString().getBytes(StandardCharsets.UTF_8).length > 8192) {
            throw new IllegalArgumentException("Quick actions payload too large");
        }
        JSONArray items = operation.optJSONArray("items");
        if (items == null || items.length() == 0 || items.length() > MAX_ITEMS) {
            throw new IllegalArgumentException("Quick actions require 1 to 4 items");
        }
        Set<String> seen = new HashSet<>();
        for (int i = 0; i < items.length(); i++) {
            JSONObject item = items.getJSONObject(i);
            String id = item.optString("id", "");
            String title = item.optString("title", "");
            String subtitle = item.optString("subtitle", "");
            String route = item.optString("route", "");
            if (!validToken(id) || !seen.add(id) || title.trim().isEmpty() || !plain(title, 64)
                    || !plain(subtitle, 128) || !validLocalRoute(route)) {
                throw new IllegalArgumentException("Invalid quick action item");
            }
        }
        return items;
    }

    private static void applyPublish(Context app, JSONArray items) throws Exception {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N_MR1) return;
        ShortcutManager manager = app.getSystemService(ShortcutManager.class);
        if (manager == null) throw new IllegalStateException("ShortcutManager unavailable");
        Intent launch = app.getPackageManager().getLaunchIntentForPackage(app.getPackageName());
        if (launch == null || launch.getComponent() == null) throw new IllegalStateException("Launcher component unavailable");
        SharedPreferences prefs = store(app);
        String previousItems = prefs.getString(ITEMS_KEY, null);
        String[] previousTokens = new String[MAX_ITEMS];
        for (int i = 0; i < MAX_ITEMS; i++) previousTokens[i] = prefs.getString(TOKEN_PREFIX + i, null);
        SharedPreferences.Editor editor = prefs.edit();
        editor.putString(ITEMS_KEY, items.toString());
        List<ShortcutInfo> shortcuts = new ArrayList<>(items.length());
        Set<String> activeIds = new HashSet<>(items.length());
        for (int i = 0; i < MAX_ITEMS; i++) {
            String key = TOKEN_PREFIX + i;
            if (i < items.length()) {
                JSONObject item = items.getJSONObject(i);
                String shortcutId = "gofastr." + item.getString("id");
                activeIds.add(shortcutId);
                String token = UUID.randomUUID().toString();
                editor.putString(key, token);
                Intent target = new Intent(OPEN_ACTION);
                target.setComponent(launch.getComponent());
                target.setData(new Uri.Builder().scheme(TOKEN_SCHEME).authority(TOKEN_HOST).appendQueryParameter("token", token).build());
                ShortcutInfo.Builder builder = new ShortcutInfo.Builder(app, shortcutId)
                        .setShortLabel(item.getString("title"))
                        .setIntent(target);
                String subtitle = item.optString("subtitle", "");
                if (!subtitle.isEmpty()) builder.setLongLabel(item.getString("title") + " - " + subtitle);
                shortcuts.add(builder.build());
            } else {
                editor.remove(key);
            }
        }
        if (!editor.commit()) throw new IllegalStateException("Quick actions could not be stored");
        boolean published;
        try {
            published = manager.setDynamicShortcuts(shortcuts);
        } catch (RuntimeException failure) {
            restorePreferences(prefs, previousItems, previousTokens);
            throw failure;
        }
        if (!published) {
            restorePreferences(prefs, previousItems, previousTokens);
            throw new IllegalStateException("ShortcutManager refused dynamic shortcuts");
        }
        syncPinnedShortcuts(manager, shortcuts, activeIds);
    }

    private static void syncPinnedShortcuts(ShortcutManager manager, List<ShortcutInfo> activeShortcuts, Set<String> activeIds) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N_MR1 || manager == null) return;
        List<ShortcutInfo> pinned = manager.getPinnedShortcuts();
        if (pinned == null || pinned.isEmpty()) return;
        List<String> disable = new ArrayList<>();
        List<String> enable = new ArrayList<>();
        Set<String> activePinnedIds = new HashSet<>();
        for (ShortcutInfo info : pinned) {
            if (info == null) continue;
            String id = info.getId();
            if (id == null || !id.startsWith("gofastr.")) continue;
            if (activeIds.contains(id)) {
                activePinnedIds.add(id);
                if (!info.isEnabled()) enable.add(id);
            } else if (info.isEnabled()) {
                disable.add(id);
            }
        }
        if (!enable.isEmpty()) manager.enableShortcuts(enable);
        if (!activePinnedIds.isEmpty()) {
            List<ShortcutInfo> toUpdate = new ArrayList<>(activePinnedIds.size());
            for (ShortcutInfo info : activeShortcuts) {
                if (activePinnedIds.contains(info.getId())) toUpdate.add(info);
            }
            if (!toUpdate.isEmpty()) manager.updateShortcuts(toUpdate);
        }
        if (!disable.isEmpty()) {
            manager.disableShortcuts(disable, "This shortcut is no longer available.");
        }
    }

    private static void restorePreferences(SharedPreferences prefs, String previousItems, String[] previousTokens) {
        SharedPreferences.Editor restore = prefs.edit();
        if (previousItems == null) {
            restore.remove(ITEMS_KEY);
        } else {
            restore.putString(ITEMS_KEY, previousItems);
        }
        for (int i = 0; i < MAX_ITEMS; i++) {
            String key = TOKEN_PREFIX + i;
            if (previousTokens[i] == null) {
                restore.remove(key);
            } else {
                restore.putString(key, previousTokens[i]);
            }
        }
        restore.commit();
    }

    private static void applyClear(Context app) {
        SharedPreferences.Editor editor = store(app).edit().remove(ITEMS_KEY);
        for (int i = 0; i < MAX_ITEMS; i++) editor.remove(TOKEN_PREFIX + i);
        editor.commit();
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N_MR1) {
            ShortcutManager manager = app.getSystemService(ShortcutManager.class);
            if (manager != null) {
                manager.removeAllDynamicShortcuts();
                syncPinnedShortcuts(manager, Collections.emptyList(), Collections.emptySet());
            }
        }
    }

    private static int currentCount(Context app) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N_MR1) return 0;
        ShortcutManager manager = app.getSystemService(ShortcutManager.class);
        if (manager == null) return 0;
        int count = 0;
        for (ShortcutInfo info : manager.getDynamicShortcuts()) {
            if (info != null && info.getId() != null && info.getId().startsWith("gofastr.")) count++;
        }
        return Math.min(count, MAX_ITEMS);
    }

    private static boolean validToken(String value) {
        if (value == null || value.isEmpty() || value.length() > 64) return false;
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            boolean ok = (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '.' || c == '_' || c == ':' || c == '-';
            if (!ok) return false;
        }
        return !".".equals(value) && !"..".equals(value);
    }

    private static boolean plain(String value, int maxBytes) {
        if (value == null || value.getBytes(StandardCharsets.UTF_8).length > maxBytes) return false;
        for (int i = 0; i < value.length(); i++) {
            int cp = value.codePointAt(i);
            if (Character.isISOControl(cp)) return false;
        }
        return true;
    }

    private static boolean validLocalRoute(String route) {
        return route != null && route.startsWith("/") && !route.startsWith("//")
                && !route.contains("\\") && !route.contains("#")
                && route.getBytes(StandardCharsets.UTF_8).length <= 2048;
    }

    private static boolean constantTimeEquals(String a, String b) {
        if (a.length() != b.length()) return false;
        int diff = 0;
        for (int i = 0; i < a.length(); i++) diff |= a.charAt(i) ^ b.charAt(i);
        return diff == 0;
    }
}
