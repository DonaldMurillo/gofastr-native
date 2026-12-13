package dev.gofastr.nativeui;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.IBinder;
import android.util.Log;
import java.util.UUID;
import java.util.function.Consumer;

/**
 * Opt-in foreground location service that backs continuous background location
 * updates with a user-visible ongoing notification and API 29+/34+ location
 * foreground-service type.
 */
public final class BackgroundLocationService extends Service {
    static final String ACTION_START = "dev.gofastr.nativeui.location.START";
    private static final String EXTRA_START = "start";
    private static final String CHANNEL_ID = "gofastr-background-location";
    private static final String DEFAULT_NOTIFICATION_TEXT = "Tracking location in the background.";

    static final class Api26 {
        private Api26() {}

        static ComponentName startForegroundService(Context context, Intent intent) {
            return context.startForegroundService(intent);
        }

        static Notification.Builder createBuilder(Context context, String channelId, String channelName) {
            NotificationManager manager = (NotificationManager) context.getSystemService(NOTIFICATION_SERVICE);
            if (manager != null) {
                NotificationChannel channel = new NotificationChannel(
                        channelId, channelName, NotificationManager.IMPORTANCE_LOW);
                channel.setShowBadge(false);
                manager.createNotificationChannel(channel);
            }
            return new Notification.Builder(context, channelId);
        }
    }

    static final class Api29 {
        private Api29() {}

        static void startForeground(Service service, int id, Notification notification) {
            service.startForeground(id, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_LOCATION);
        }
    }

    private static final class Start {
        final String id = UUID.randomUUID().toString();
        final String reason;
        final Consumer<Boolean> settled;

        Start(String reason, Consumer<Boolean> settled) {
            this.reason = reason;
            this.settled = settled;
        }
    }

    // Activity callbacks and Service lifecycle run on the main thread.
    private static final int NOTIFICATION_ID = 0x474C;
    private static Start pending;
    private static BackgroundLocationService running;
    private static Runnable destroyHook;
    private String reason = "";
    private boolean foregrounded;

    static void setDestroyHook(Runnable hook) {
        destroyHook = hook;
    }

    static void startOrUpdate(Context context, String reason, Consumer<Boolean> settled) {
        String text = reason == null ? "" : reason;
        if (pending != null) {
            settled.accept(false);
            return;
        }
        if (running != null && running.foregrounded) {
            settled.accept(running.promote(text));
            return;
        }
        Start attempt = new Start(text, settled);
        pending = attempt;
        Intent intent = new Intent(context, BackgroundLocationService.class)
                .setAction(ACTION_START)
                .putExtra(EXTRA_START, attempt.id);
        try {
            ComponentName service = Build.VERSION.SDK_INT >= 26
                    ? Api26.startForegroundService(context, intent)
                    : context.startService(intent);
            if (service != null) return;
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Could not start background location service", failure);
        }
        pending = null;
        settled.accept(false);
    }

    static void cancelPendingStart() {
        Start cancelled = pending;
        pending = null;
        if (cancelled != null) {
            cancelled.settled.accept(false);
        }
    }

    static void stop() {
        cancelPendingStart();
        if (running != null) {
            BackgroundLocationService service = running;
            running = null;
            service.removeNotification();
            service.stopSelf();
        }
    }

    static boolean isRunning() {
        return running != null && running.foregrounded;
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent == null ? null : intent.getAction();
        if (ACTION_START.equals(action)) {
            if (pending != null && pending.id.equals(intent.getStringExtra(EXTRA_START))) {
                Start attempt = pending;
                pending = null;
                boolean promoted = promote(attempt.reason);
                attempt.settled.accept(promoted);
            } else if (!foregrounded) {
                // Stop can arrive before Android delivers the foreground start.
                try {
                    enterForeground(buildNotification(DEFAULT_NOTIFICATION_TEXT, false));
                } catch (RuntimeException failure) {
                    Log.w("gofastr-native", "Could not finish cancelled background location start", failure);
                }
            }
        }
        if (running != this && pending == null) {
            removeNotification();
            stopSelf(startId);
        }
        return START_NOT_STICKY;
    }

    @Override
    public void onDestroy() {
        boolean wasRunning = running == this;
        if (wasRunning) {
            running = null;
        }
        removeNotification();
        if (wasRunning && destroyHook != null) {
            destroyHook.run();
        }
        super.onDestroy();
    }

    private boolean promote(String text) {
        try {
            enterForeground(buildNotification(text.isEmpty() ? DEFAULT_NOTIFICATION_TEXT : text, true));
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Foreground location service start refused", failure);
            return false;
        }
        reason = text;
        running = this;
        return true;
    }

    private void enterForeground(Notification notification) {
        if (Build.VERSION.SDK_INT >= 29) {
            Api29.startForeground(this, NOTIFICATION_ID, notification);
        } else {
            startForeground(NOTIFICATION_ID, notification);
        }
        foregrounded = true;
    }

    private void removeNotification() {
        if (foregrounded) {
            stopForeground(STOP_FOREGROUND_REMOVE);
            foregrounded = false;
        }
        NotificationManager manager = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (manager != null) {
            manager.cancel(NOTIFICATION_ID);
        }
    }

    @SuppressWarnings("deprecation")
    private Notification buildNotification(String text, boolean ongoing) {
        Notification.Builder builder = Build.VERSION.SDK_INT >= 26
                ? Api26.createBuilder(this, CHANNEL_ID, "Background location")
                : new Notification.Builder(this);
        builder.setSmallIcon(android.R.drawable.ic_menu_mylocation)
                .setContentTitle("Location active")
                .setContentText(text)
                .setOngoing(ongoing)
                .setVisibility(Notification.VISIBILITY_PRIVATE);
        Intent launch = getPackageManager() == null ? null : getPackageManager().getLaunchIntentForPackage(getPackageName());
        if (launch != null) {
            int flags = PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT;
            builder.setContentIntent(PendingIntent.getActivity(this, 2, launch, flags));
        }
        return builder.build();
    }
}
