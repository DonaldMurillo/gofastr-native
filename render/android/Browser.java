package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ActivityInfo;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.net.Uri;
import android.os.Bundle;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.util.function.Consumer;
import org.json.JSONObject;

/** One browser-owned Custom Tab in the host's task. */
final class Browser {
    private static final String SERVICE = "android.support.customtabs.action.CustomTabsService";
    private static final String SESSION = "android.support.customtabs.extra.SESSION";
    private static final String NEXT_CODE = "gofastr.browser.nextCode";
    // Services and extensions use the lower request codes.
    private static final int FIRST_CODE = 0x4000;

    private final Activity host;
    private int nextCode;
    private int activeCode;
    private boolean hostStopped;
    private Consumer<JSONObject> settlement;

    Browser(Activity host, Bundle state) {
        this.host = host;
        nextCode = state == null ? FIRST_CODE : state.getInt(NEXT_CODE, FIRST_CODE);
    }

    void save(Bundle state) { state.putInt(NEXT_CODE, nextCode); }

    static boolean available(Context context) {
        try {
            return provider(context, view(Uri.parse("https://example.com"))) != null
                || provider(context, view(Uri.parse("http://example.com"))) != null;
        } catch (SecurityException e) {
            return false;
        }
    }

    static boolean secureAvailable(Context context) {
        try {
            return provider(context, view(Uri.parse("https://example.com"))) != null;
        } catch (SecurityException e) {
            return false;
        }
    }

    private static Intent view(Uri uri) {
        return new Intent(Intent.ACTION_VIEW, uri).addCategory(Intent.CATEGORY_BROWSABLE);
    }

    private static ActivityInfo provider(Context context, Intent view) {
        PackageManager packages = context.getPackageManager();
        int flags = PackageManager.MATCH_DEFAULT_ONLY;
        Intent probe = view(Uri.parse(view.getData().getScheme() + "://gofastr.invalid"));
        ResolveInfo preferred = packages.resolveActivity(probe, flags);
        ActivityInfo fallback = null;
        for (ResolveInfo match : packages.queryIntentActivities(view, flags | PackageManager.GET_RESOLVED_FILTER)) {
            ActivityInfo activity = match.activityInfo;
            if (activity == null || !activity.exported || activity.launchMode > ActivityInfo.LAUNCH_SINGLE_TOP
                    || match.filter == null || match.filter.countDataAuthorities() != 0) continue;
            ResolveInfo service = packages.resolveService(new Intent(SERVICE).setPackage(activity.packageName), 0);
            if (service == null || service.serviceInfo == null || !service.serviceInfo.exported) continue;
            if (preferred != null && preferred.activityInfo != null
                    && activity.packageName.equals(preferred.activityInfo.packageName)) return activity;
            if (fallback == null) fallback = activity;
        }
        return fallback;
    }

    private static URI parse(String value, String dismissLabel) {
        if (value.length() > 2048 || value.getBytes(StandardCharsets.UTF_8).length > 2048) return null;
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            if (Character.isISOControl(c) || Character.isWhitespace(c) || Character.isSpaceChar(c)) return null;
            if (Character.isHighSurrogate(c) && i + 1 < value.length() && Character.isLowSurrogate(value.charAt(i + 1))) i++;
            else if (Character.isSurrogate(c)) return null;
        }
        switch (dismissLabel) {
            case "": case "done": case "close": case "cancel": return WebLinks.parse(value);
            default: return null;
        }
    }

    void open(JSONObject request, Consumer<JSONObject> callback) {
        URI url = parse(request.optString("url"), request.optString("dismissLabel"));
        if (url == null) {
            callback.accept(JSON.object("status", "failed", "message", "The web URL or browser options are invalid."));
            return;
        }
        openTab(url, callback);
    }

    void openTab(URI url, Consumer<JSONObject> callback) {
        if (settlement != null || nextCode == Integer.MAX_VALUE) {
            callback.accept(JSON.object("status", "failed", "message", "The in-app browser could not open."));
            return;
        }

        Intent intent = view(Uri.parse(url.toASCIIString()).normalizeScheme());
        ActivityInfo activity;
        try { activity = provider(host, intent); }
        catch (SecurityException e) {
            callback.accept(JSON.object("status", "failed", "message", "Android blocked Custom Tabs discovery."));
            return;
        }
        if (activity == null) {
            callback.accept(JSON.object("status", "unsupported", "message", "No browser with Custom Tabs is available."));
            return;
        }
        intent.setClassName(activity.packageName, activity.name);
        // A null session binder still identifies a Custom Tab. No task flags
        // are set, so the provider can forward the result in this task.
        Bundle extras = new Bundle();
        extras.putBinder(SESSION, null);
        intent.putExtras(extras);
        activeCode = nextCode++;
        hostStopped = false;
        settlement = callback;
        try {
            host.startActivityForResult(intent, activeCode);
        } catch (ActivityNotFoundException e) {
            clear();
            callback.accept(JSON.object("status", "unsupported", "message", "The Custom Tabs provider is no longer available."));
        } catch (RuntimeException e) {
            clear();
            callback.accept(JSON.object("status", "failed", "message", "The in-app browser could not open."));
        }
    }

    void stopped() {
        if (settlement != null) hostStopped = true;
    }

    boolean activityResult(int code) {
        if (settlement == null || code != activeCode) return false;
        Consumer<JSONObject> callback = settlement;
        boolean covered = hostStopped;
        clear();
        // A provider can return immediately without showing its tab. Ordinary
        // Custom Tabs do not return a meaningful result code or page payload.
        callback.accept(covered ? JSON.object("status", "completed", "message", "Browser closed.")
            : JSON.object("status", "failed", "message", "Android did not confirm that the browser opened."));
        return true;
    }

    boolean cancel() {
        if (settlement == null) return false;
        Consumer<JSONObject> callback = settlement;
        dispose();
        callback.accept(JSON.object("status", "cancelled", "message", "Browsing cancelled."));
        return true;
    }

    void dispose() {
        if (settlement == null) return;
        int code = activeCode;
        clear();
        // The tab belongs to the provider. It may already have closed or left the task.
        try { host.finishActivity(code); } catch (SecurityException ignored) {}
    }

    private void clear() { settlement = null; activeCode = 0; hostStopped = false; }
}
