package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ActivityInfo;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.net.Uri;
import java.util.Collections;
import java.util.List;
import org.json.JSONObject;

/** Explicit foreground handoff to an installed app store for the running app's own listing. */
final class StoreReview {
    static final String CAPABILITY = "store-review/v1";
    static final String OPERATION = "request";
    static final String PLAY_STORE_PACKAGE = "com.android.vending";

    private StoreReview() {}

    static List<String> operations() {
        return Collections.singletonList(OPERATION);
    }

    static boolean available(Context context) {
        try {
            return resolveHandler(context) != null;
        } catch (RuntimeException e) {
            return false;
        }
    }

    static JSONObject request(Activity host, JSONObject request, boolean admitted) {
        if (request == null) {
            return Services.outcome("failed", "The store review request is invalid.");
        }
        if (!OPERATION.equals(request.optString("operation"))) {
            return Services.outcome("unsupported", "This store review operation is unavailable.");
        }
        if (!admitted || host == null) {
            return Services.outcome("cancelled", "Store review request cancelled.");
        }
        Intent intent;
        try {
            intent = resolveHandler(host);
        } catch (SecurityException e) {
            return Services.outcome("failed", "Android blocked store discovery.");
        } catch (RuntimeException e) {
            return Services.outcome("failed", "The store review request could not be resolved.");
        }
        if (intent == null) {
            return Services.outcome("unsupported", "No app store is available to handle this review request.");
        }
        try {
            host.startActivity(intent);
        } catch (ActivityNotFoundException e) {
            return Services.outcome("failed", "The app store could not be opened.");
        } catch (SecurityException e) {
            return Services.outcome("failed", "Android blocked opening the app store.");
        } catch (RuntimeException e) {
            return Services.outcome("failed", "The store review request could not be opened.");
        }
        return JSON.object("status", "completed",
                "storeReview", JSON.object("handedOff", true),
                "message", "Store review request handed off to the app store.");
    }

    static Intent resolveHandler(Context context) {
        if (context == null) return null;
        String packageName = context.getPackageName();
        if (!validPackageName(packageName)) return null;
        PackageManager packages = context.getPackageManager();
        if (packages == null) return null;

        // Prefer Google Play when it resolves the running app's own market:// listing directly.
        Intent playProbe = marketIntent(packageName).setPackage(PLAY_STORE_PACKAGE);
        ActivityInfo playActivity = validActivity(
                packages.resolveActivity(playProbe, PackageManager.MATCH_DEFAULT_ONLY),
                packageName, PLAY_STORE_PACKAGE);
        if (playActivity != null) {
            return marketIntent(packageName).setClassName(playActivity.packageName, playActivity.name);
        }

        // Otherwise resolve an installed store handler for the running app's own market:// listing.
        Intent market = marketIntent(packageName);
        ActivityInfo storeActivity = validActivity(
                packages.resolveActivity(market, PackageManager.MATCH_DEFAULT_ONLY),
                packageName, null);
        if (storeActivity == null) return null;
        if ("android".equals(storeActivity.packageName)) {
            return market;
        }
        return market.setClassName(storeActivity.packageName, storeActivity.name);
    }

    private static Intent marketIntent(String packageName) {
        return new Intent(Intent.ACTION_VIEW, Uri.parse("market://details?id=" + packageName));
    }

    private static ActivityInfo validActivity(ResolveInfo resolved, String ownPackage, String expectedPackage) {
        if (resolved == null || resolved.activityInfo == null) return null;
        ActivityInfo info = resolved.activityInfo;
        if (info.packageName == null || info.packageName.isEmpty()
                || info.name == null || info.name.isEmpty()) return null;
        if (ownPackage.equals(info.packageName)) return null;
        if (expectedPackage != null && !expectedPackage.equals(info.packageName)) return null;
        if (!info.exported || !info.enabled) return null;
        if (info.applicationInfo != null && !info.applicationInfo.enabled) return null;
        return info;
    }

    private static boolean validPackageName(String packageName) {
        if (packageName == null || packageName.isEmpty() || packageName.length() > 255) return false;
        if (packageName.startsWith(".") || packageName.endsWith(".") || packageName.contains("..") || !packageName.contains(".")) {
            return false;
        }
        for (int i = 0; i < packageName.length(); i++) {
            char c = packageName.charAt(i);
            boolean ok = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
                    || (c >= '0' && c <= '9') || c == '.' || c == '_';
            if (!ok) return false;
        }
        return true;
    }
}
