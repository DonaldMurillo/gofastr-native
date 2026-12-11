package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ActivityInfo;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.net.Uri;
import android.provider.Settings;
import org.json.JSONObject;

final class AppSettings {
    static final String OPEN_APP = "open-app";

    private AppSettings() {}

    private static Intent target(Context host) {
        Intent intent = new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                Uri.fromParts("package", host.getPackageName(), null));
        int flags = PackageManager.MATCH_DEFAULT_ONLY | PackageManager.MATCH_SYSTEM_ONLY;
        for (ResolveInfo match : host.getPackageManager().queryIntentActivities(intent, flags)) {
            ActivityInfo activity = match.activityInfo;
            if (activity != null && activity.exported) {
                return intent.setClassName(activity.packageName, activity.name);
            }
        }
        return null;
    }

    static boolean available(Context host) {
        try {
            return target(host) != null;
        } catch (SecurityException e) {
            return false;
        }
    }

    static JSONObject perform(Activity host, JSONObject request, boolean foreground) {
        if (!OPEN_APP.equals(request.optString("operation"))) {
            return Services.outcome("unsupported", "This app settings action is unavailable.");
        }
        if (!foreground) {
            return Services.outcome("cancelled", "Open app settings from the foreground app.");
        }

        try {
            Intent intent = target(host);
            if (intent != null) {
                host.startActivity(intent);
                return JSON.object("status", "completed", "appSettings", JSON.object("handedOff", true));
            }
        } catch (ActivityNotFoundException ignored) {
            // Settings may disappear after the package-manager query.
        } catch (SecurityException e) {
            return Services.outcome("failed", "Android blocked access to app settings.");
        }
        return Services.outcome("unsupported", "Android app settings are unavailable.");
    }
}
