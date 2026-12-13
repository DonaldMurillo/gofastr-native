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

        static boolean channelEnabled(NotificationManager manager) {
            NotificationChannel channel = manager.getNotificationChannel(CHANNEL_ID);
            return channel == null || channel.getImportance() != NotificationManager.IMPORTANCE_NONE;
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

    // Shared across Android foreground services to enforce one active/pending
    // foreground service per activity. Activity callbacks and Service lifecycle
    // run on the main thread; all static state reads/writes synchronize on this lock.
    static final Object FOREGROUND_LOCK = new Object();
    private static final int NOTIFICATION_ID = 0x474C;
    private static Start pending;
    private static BackgroundLocationService running;
    private static Runnable destroyHook;
    private String reason = "";
    private boolean foregrounded;

    static boolean canShowNotification(Context context) {
        try {
            NotificationManager manager = (NotificationManager) context.getSystemService(NOTIFICATION_SERVICE);
            return manager != null && manager.areNotificationsEnabled()
                    && (Build.VERSION.SDK_INT < 26 || Api26.channelEnabled(manager));
        } catch (RuntimeException unavailable) {
            return false;
        }
    }

    static void setDestroyHook(Runnable hook) {
        synchronized (FOREGROUND_LOCK) {
            destroyHook = hook;
        }
    }

    static boolean isActiveOrPending() {
        synchronized (FOREGROUND_LOCK) {
            return isActiveOrPendingLocked();
        }
    }

    static boolean isActiveOrPendingLocked() {
        return pending != null || (running != null && running.foregrounded);
    }

    static void startOrUpdate(Context context, String reason, Consumer<Boolean> settled) {
        String text = reason == null ? "" : reason;
        BackgroundLocationService activeRunning = null;
        Start attempt = null;
        synchronized (FOREGROUND_LOCK) {
            if (pending != null || MediaPlaybackService.isActiveOrPendingLocked()) {
                // Reject without starting a second foreground service.
            } else if (running != null && running.foregrounded) {
                activeRunning = running;
            } else {
                attempt = new Start(text, settled);
                pending = attempt;
            }
        }
        if (activeRunning != null) {
            settled.accept(activeRunning.promote(text));
            return;
        }
        if (attempt == null) {
            settled.accept(false);
            return;
        }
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
        boolean cleared;
        synchronized (FOREGROUND_LOCK) {
            cleared = pending == attempt;
            if (cleared) pending = null;
        }
        if (cleared) {
            settled.accept(false);
        }
    }

    static void cancelPendingStart() {
        Start cancelled;
        synchronized (FOREGROUND_LOCK) {
            cancelled = pending;
            pending = null;
        }
        if (cancelled != null) {
            cancelled.settled.accept(false);
        }
    }

    static void stop() {
        Start cancelled;
        BackgroundLocationService service;
        synchronized (FOREGROUND_LOCK) {
            cancelled = pending;
            pending = null;
            service = running;
            running = null;
        }
        if (cancelled != null) {
            cancelled.settled.accept(false);
        }
        if (service != null) {
            service.removeNotification();
            service.stopSelf();
        }
    }

    static boolean isRunning() {
        synchronized (FOREGROUND_LOCK) {
            return running != null && running.foregrounded;
        }
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent == null ? null : intent.getAction();
        if (ACTION_START.equals(action)) {
            Start attempt = null;
            synchronized (FOREGROUND_LOCK) {
                if (pending != null && pending.id.equals(intent.getStringExtra(EXTRA_START))) {
                    attempt = pending;
                }
            }
            if (attempt != null) {
                boolean promoted = promoteStart(attempt);
                attempt.settled.accept(promoted);
            } else if (!isForegrounded()) {
                // Stop can arrive before Android delivers the foreground start.
                try {
                    enterForeground(buildNotification(DEFAULT_NOTIFICATION_TEXT, false));
                } catch (RuntimeException failure) {
                    Log.w("gofastr-native", "Could not finish cancelled background location start", failure);
                }
            }
        }
        boolean shouldStop;
        synchronized (FOREGROUND_LOCK) {
            shouldStop = running != this && pending == null;
        }
        if (shouldStop) {
            removeNotification();
            stopSelf(startId);
        }
        return START_NOT_STICKY;
    }

    @Override
    public void onDestroy() {
        boolean wasRunning;
        Runnable hook;
        synchronized (FOREGROUND_LOCK) {
            wasRunning = running == this;
            if (wasRunning) {
                running = null;
            }
            hook = destroyHook;
        }
        removeNotification();
        if (wasRunning && hook != null) {
            hook.run();
        }
        super.onDestroy();
    }

    private boolean promoteStart(Start attempt) {
        try {
            enterForeground(buildNotification(attempt.reason.isEmpty() ? DEFAULT_NOTIFICATION_TEXT : attempt.reason, true));
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Foreground location service start refused", failure);
            synchronized (FOREGROUND_LOCK) {
                if (pending == attempt) pending = null;
            }
            return false;
        }
        synchronized (FOREGROUND_LOCK) {
            if (pending == attempt && !MediaPlaybackService.isActiveOrPendingLocked()) {
                pending = null;
                reason = attempt.reason;
                running = this;
                return true;
            }
            if (pending == attempt) pending = null;
        }
        removeNotification();
        return false;
    }

    private boolean promote(String text) {
        synchronized (FOREGROUND_LOCK) {
            if (MediaPlaybackService.isActiveOrPendingLocked()) {
                return false;
            }
        }
        try {
            enterForeground(buildNotification(text.isEmpty() ? DEFAULT_NOTIFICATION_TEXT : text, true));
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Foreground location service start refused", failure);
            return false;
        }
        synchronized (FOREGROUND_LOCK) {
            if (MediaPlaybackService.isActiveOrPendingLocked()) {
                return false;
            }
            reason = text;
            running = this;
        }
        return true;
    }

    private boolean isForegrounded() {
        synchronized (FOREGROUND_LOCK) {
            return foregrounded;
        }
    }

    private void enterForeground(Notification notification) {
        if (Build.VERSION.SDK_INT >= 29) {
            Api29.startForeground(this, NOTIFICATION_ID, notification);
        } else {
            startForeground(NOTIFICATION_ID, notification);
        }
        synchronized (FOREGROUND_LOCK) {
            foregrounded = true;
        }
    }

    private void removeNotification() {
        boolean wasForeground;
        synchronized (FOREGROUND_LOCK) {
            wasForeground = foregrounded;
            foregrounded = false;
        }
        if (wasForeground) {
            stopForeground(STOP_FOREGROUND_REMOVE);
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
