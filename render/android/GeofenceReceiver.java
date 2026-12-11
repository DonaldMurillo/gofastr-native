package dev.gofastr.nativeui;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.location.LocationManager;

/**
 * Receives explicit LocationManager proximity alert broadcasts and package/boot
 * restoration broadcasts for opt-in Android geofences.
 */
public final class GeofenceReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context context, Intent intent) {
        receive(context, intent, System.currentTimeMillis());
    }

    static void receive(Context context, Intent intent, long now) {
        if (context == null || intent == null) return;
        String action = intent.getAction();
        if (Intent.ACTION_BOOT_COMPLETED.equals(action) || Intent.ACTION_MY_PACKAGE_REPLACED.equals(action)) {
            Geofences.restoreAll(context, now);
            return;
        }
        if (!Geofences.ACTION_TRANSITION.equals(action)) return;
        if (!intent.hasExtra(LocationManager.KEY_PROXIMITY_ENTERING)) return;
        String id = Geofences.extractIdFromIntent(context, intent);
        if (id == null) return;
        boolean entering = intent.getBooleanExtra(LocationManager.KEY_PROXIMITY_ENTERING, false);
        Geofences.recordTransition(context, id, entering, now);
    }
}
