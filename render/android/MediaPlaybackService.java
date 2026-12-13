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
import android.graphics.drawable.Icon;
import android.media.session.MediaSession;
import android.os.Build;
import android.os.IBinder;
import android.util.Log;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import java.util.UUID;
import java.util.function.Consumer;

/**
 * Foreground mediaPlayback service that backs active background audio sessions
 * with a standard Android Notification.MediaStyle control notification.
 */
public final class MediaPlaybackService extends Service {
    static final String ACTION_START = "dev.gofastr.nativeui.media.START";
    private static final String ACTION_CONTROL = "dev.gofastr.nativeui.media.CONTROL:";
    private static final String EXTRA_COMMAND = "command";
    private static final String EXTRA_SESSION = "session";
    private static final String EXTRA_START = "start";

    private static final String CHANNEL_ID = "gofastr-media-playback";

    static final class Snapshot {
        final String title;
        final String artist;
        final String album;
        final Set<String> allowedActions;
        final MediaSession.Token token;
        final String session;
        final Consumer<String> onCommand;
        final Runnable onLost;

        Snapshot(String title, String artist, String album,
                 Set<String> allowedActions, MediaSession.Token token, String session,
                 Consumer<String> onCommand, Runnable onLost) {
            this.title = title;
            this.artist = artist;
            this.album = album;
            this.allowedActions = Collections.unmodifiableSet(new LinkedHashSet<>(allowedActions));
            this.token = token;
            this.session = session;
            this.onCommand = onCommand;
            this.onLost = onLost;
        }
    }

    // The activity, its MediaSession callbacks, and this service run on main.
    private static int nextNotificationId = 0x474D;
    private static Start pending;
    private static MediaPlaybackService running;
    private final int notificationId = nextNotificationId++;
    private Snapshot snapshot;
    private boolean foregrounded;

    private static final class Start {
        final String id = UUID.randomUUID().toString();
        final Snapshot snapshot;
        final Consumer<Boolean> settled;

        Start(Snapshot snapshot, Consumer<Boolean> settled) {
            this.snapshot = snapshot;
            this.settled = settled;
        }
    }

    static boolean isActiveOrPending() {
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            return isActiveOrPendingLocked();
        }
    }

    static boolean isActiveOrPendingLocked() {
        return pending != null || (running != null && running.foregrounded);
    }

    static void startOrUpdate(Context context, Snapshot snapshot, Consumer<Boolean> settled) {
        MediaPlaybackService activeRunning = null;
        Start attempt = null;
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            if (pending != null || BackgroundLocationService.isActiveOrPendingLocked()) {
                // Reject without starting a second foreground service.
            } else if (running != null && running.foregrounded) {
                activeRunning = running;
            } else {
                attempt = new Start(snapshot, settled);
                pending = attempt;
            }
        }
        if (activeRunning != null) {
            settled.accept(activeRunning.promote(snapshot));
            return;
        }
        if (attempt == null) {
            settled.accept(false);
            return;
        }
        Intent intent = new Intent(context, MediaPlaybackService.class).setAction(ACTION_START)
                .putExtra(EXTRA_START, attempt.id);
        try {
            ComponentName service = Build.VERSION.SDK_INT >= 26
                    ? context.startForegroundService(intent) : context.startService(intent);
            if (service != null) return;
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Could not start media playback service", failure);
        }
        boolean cleared;
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            cleared = pending == attempt;
            if (cleared) pending = null;
        }
        if (cleared) {
            settled.accept(false);
        }
    }

    static boolean pauseIfRunning(Snapshot snapshot) {
        MediaPlaybackService service;
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            if (!owns(snapshot.session)) return true;
            service = running;
        }
        try {
            service.showPaused(snapshot);
            return true;
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Could not update media playback service", failure);
            return false;
        }
    }

    static void stop(String session) {
        MediaPlaybackService service = null;
        boolean shouldStopSelf = false;
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            if (pending != null && pending.snapshot.session.equals(session)) {
                pending = null;
            }
            if (owns(session)) {
                service = running;
                running = null;
                service.snapshot = null;
                shouldStopSelf = pending == null;
            }
        }
        if (service != null) {
            service.removeNotification();
            if (shouldStopSelf) service.stopSelf();
        }
    }

    static void cancelOtherStart(String session) {
        Snapshot previous = null;
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            if (pending != null && !pending.snapshot.session.equals(session)) {
                previous = pending.snapshot;
                pending = null;
            }
        }
        if (previous != null) {
            previous.onLost.run();
        }
    }

    private static boolean owns(String session) {
        return running != null && running.snapshot != null && running.snapshot.session.equals(session);
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent == null ? null : intent.getAction();
        if (action != null && action.startsWith(ACTION_CONTROL)) {
            String command = intent.getStringExtra(EXTRA_COMMAND);
            Snapshot current;
            synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
                current = running == this ? snapshot : null;
            }
            if (current != null && current.session.equals(intent.getStringExtra(EXTRA_SESSION))
                    && current.allowedActions.contains(command)) {
                current.onCommand.accept(command);
            }
        } else if (ACTION_START.equals(action)) {
            Start attempt = null;
            synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
                if (pending != null && pending.id.equals(intent.getStringExtra(EXTRA_START))) {
                    attempt = pending;
                }
            }
            if (attempt != null) {
                attempt.settled.accept(promoteStart(attempt));
            } else if (!isForegrounded()) {
                // A clear can arrive before Android delivers the foreground start.
                Snapshot current;
                synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
                    current = snapshot;
                }
                try {
                    enterForeground(current == null ? buildFallbackNotification() : buildNotification(current, false));
                    if (current != null) showPaused(current);
                } catch (RuntimeException failure) {
                    Log.w("gofastr-native", "Could not finish a cancelled media playback start", failure);
                }
            }
        }
        boolean shouldStop;
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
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
        Snapshot lost = null;
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            if (running == this) {
                running = null;
                lost = snapshot;
                snapshot = null;
            }
        }
        if (lost != null) {
            lost.onLost.run();
        }
        removeNotification();
        super.onDestroy();
    }

    private boolean promoteStart(Start attempt) {
        try {
            enterForeground(buildNotification(attempt.snapshot, true));
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Foreground media playback start refused", failure);
            synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
                if (pending == attempt) pending = null;
            }
            return false;
        }
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            if (pending == attempt && !BackgroundLocationService.isActiveOrPendingLocked()) {
                pending = null;
                snapshot = attempt.snapshot;
                running = this;
                return true;
            }
            if (pending == attempt) pending = null;
        }
        removeNotification();
        return false;
    }

    private boolean promote(Snapshot next) {
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            if (BackgroundLocationService.isActiveOrPendingLocked()) {
                return false;
            }
        }
        try {
            enterForeground(buildNotification(next, true));
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Foreground media playback start refused", failure);
            return false;
        }
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            if (BackgroundLocationService.isActiveOrPendingLocked()) {
                return false;
            }
            snapshot = next;
            running = this;
        }
        return true;
    }

    private void showPaused(Snapshot next) {
        Notification notification = buildNotification(next, false);
        boolean wasForeground;
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            wasForeground = foregrounded;
            foregrounded = false;
        }
        if (wasForeground) {
            stopForeground(STOP_FOREGROUND_DETACH);
        }
        NotificationManager manager = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (manager != null) manager.notify(notificationId, notification);
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            snapshot = next;
        }
    }

    private boolean isForegrounded() {
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            return foregrounded;
        }
    }

    private void enterForeground(Notification notification) {
        if (Build.VERSION.SDK_INT >= 29) {
            startForeground(notificationId, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);
        } else {
            startForeground(notificationId, notification);
        }
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            foregrounded = true;
        }
    }

    private void removeNotification() {
        boolean wasForeground;
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            wasForeground = foregrounded;
            foregrounded = false;
        }
        if (wasForeground) {
            stopForeground(STOP_FOREGROUND_REMOVE);
        }
        NotificationManager manager = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (manager != null) manager.cancel(notificationId);
    }

    private Notification.Builder createBuilder() {
        if (Build.VERSION.SDK_INT >= 26) {
            NotificationManager manager = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
            if (manager != null) {
                NotificationChannel channel = new NotificationChannel(
                        CHANNEL_ID, "Media playback", NotificationManager.IMPORTANCE_LOW);
                channel.setShowBadge(false);
                manager.createNotificationChannel(channel);
            }
            return new Notification.Builder(this, CHANNEL_ID);
        }
        return new Notification.Builder(this);
    }

    private Notification buildFallbackNotification() {
        return createBuilder()
                .setSmallIcon(android.R.drawable.ic_media_play)
                .setContentTitle("Media playback")
                .setOngoing(false)
                .build();
    }

    private Notification buildNotification(Snapshot snapshot, boolean ongoing) {
        Notification.Builder builder = createBuilder();
        builder.setSmallIcon(ongoing ? android.R.drawable.ic_media_play : android.R.drawable.ic_media_pause)
                .setContentTitle(snapshot.title)
                .setOngoing(ongoing)
                .setVisibility(Notification.VISIBILITY_PUBLIC);
        String subtitle = snapshot.artist;
        if (!snapshot.album.isEmpty()) {
            subtitle = subtitle.isEmpty() ? snapshot.album : subtitle + " · " + snapshot.album;
        }
        if (!subtitle.isEmpty()) {
            builder.setContentText(subtitle);
        }
        int immutable = PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT;
        Intent launch = getPackageManager().getLaunchIntentForPackage(getPackageName());
        if (launch != null) {
            builder.setContentIntent(PendingIntent.getActivity(this, 1, launch, immutable));
        }
        List<String> buttonOrder = new ArrayList<>();
        if (snapshot.allowedActions.contains(MediaControls.ACTION_PREVIOUS)) buttonOrder.add(MediaControls.ACTION_PREVIOUS);
        if (ongoing && snapshot.allowedActions.contains(MediaControls.ACTION_PAUSE)) {
            buttonOrder.add(MediaControls.ACTION_PAUSE);
        } else if (!ongoing && snapshot.allowedActions.contains(MediaControls.ACTION_PLAY)) {
            buttonOrder.add(MediaControls.ACTION_PLAY);
        }
        if (snapshot.allowedActions.contains(MediaControls.ACTION_NEXT)) buttonOrder.add(MediaControls.ACTION_NEXT);
        if (snapshot.allowedActions.contains(MediaControls.ACTION_STOP)) buttonOrder.add(MediaControls.ACTION_STOP);

        for (String command : buttonOrder) {
            Intent controlIntent = new Intent(this, MediaPlaybackService.class)
                    // Extras do not distinguish PendingIntents.
                    .setAction(ACTION_CONTROL + snapshot.session + ":" + command)
                    .putExtra(EXTRA_SESSION, snapshot.session)
                    .putExtra(EXTRA_COMMAND, command);
            PendingIntent pending = PendingIntent.getService(this, 0, controlIntent, PendingIntent.FLAG_IMMUTABLE);
            builder.addAction(new Notification.Action.Builder(
                    Icon.createWithResource(this, iconFor(command)),
                    labelFor(command),
                    pending).build());
        }

        Notification.MediaStyle style = new Notification.MediaStyle();
        if (snapshot.token != null) {
            style.setMediaSession(snapshot.token);
        }
        int compactCount = Math.min(3, buttonOrder.size());
        if (compactCount == 1) {
            style.setShowActionsInCompactView(0);
        } else if (compactCount == 2) {
            style.setShowActionsInCompactView(0, 1);
        } else if (compactCount >= 3) {
            style.setShowActionsInCompactView(0, 1, 2);
        }
        builder.setStyle(style);
        return builder.build();
    }

    private static int iconFor(String command) {
        switch (command) {
            case MediaControls.ACTION_PLAY:
                return android.R.drawable.ic_media_play;
            case MediaControls.ACTION_PAUSE:
                return android.R.drawable.ic_media_pause;
            case MediaControls.ACTION_NEXT:
                return android.R.drawable.ic_media_next;
            case MediaControls.ACTION_PREVIOUS:
                return android.R.drawable.ic_media_previous;
            default:
                return android.R.drawable.ic_menu_close_clear_cancel;
        }
    }

    private static String labelFor(String command) {
        switch (command) {
            case MediaControls.ACTION_PLAY:
                return "Play";
            case MediaControls.ACTION_PAUSE:
                return "Pause";
            case MediaControls.ACTION_NEXT:
                return "Next";
            case MediaControls.ACTION_PREVIOUS:
                return "Previous";
            default:
                return "Stop";
        }
    }
}
