package dev.gofastr.nativeui;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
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
import java.util.function.Consumer;

/**
 * Foreground mediaPlayback service that backs active background audio sessions
 * with a standard Android Notification.MediaStyle control notification.
 */
public final class MediaPlaybackService extends Service {
    static final String ACTION_START = "dev.gofastr.nativeui.media.START";
    static final String ACTION_UPDATE = "dev.gofastr.nativeui.media.UPDATE";
    static final String ACTION_STOP = "dev.gofastr.nativeui.media.STOP";
    static final String ACTION_CONTROL = "dev.gofastr.nativeui.media.CONTROL";
    static final String EXTRA_COMMAND = "command";

    private static final String CHANNEL_ID = "gofastr-media-playback";
    private static final int NOTIFICATION_ID = 0x474D;

    static final class Snapshot {
        final String title;
        final String artist;
        final String album;
        final String state;
        final Set<String> allowedActions;
        final MediaSession.Token token;
        final Consumer<String> onCommand;

        Snapshot(String title, String artist, String album, String state,
                 Set<String> allowedActions, MediaSession.Token token, Consumer<String> onCommand) {
            this.title = title;
            this.artist = artist;
            this.album = album;
            this.state = state;
            this.allowedActions = Collections.unmodifiableSet(new LinkedHashSet<>(allowedActions));
            this.token = token;
            this.onCommand = onCommand;
        }
    }

    private static final Object LOCK = new Object();
    private static Snapshot activeSnapshot;
    private static boolean started;

    private boolean foregrounded;

    static void startOrUpdate(Context context, Snapshot snapshot) {
        boolean needsStart;
        synchronized (LOCK) {
            activeSnapshot = snapshot;
            needsStart = !started;
            started = true;
        }
        Intent intent = new Intent(context, MediaPlaybackService.class)
                .setAction(needsStart ? ACTION_START : ACTION_UPDATE);
        try {
            if (needsStart && Build.VERSION.SDK_INT >= 26) {
                context.startForegroundService(intent);
            } else {
                context.startService(intent);
            }
        } catch (RuntimeException failure) {
            synchronized (LOCK) {
                if (activeSnapshot == snapshot) started = false;
            }
            Log.w("gofastr-native", "Could not start media playback service", failure);
        }
    }

    static void updateIfRunning(Context context, Snapshot snapshot) {
        synchronized (LOCK) {
            if (!started) return;
            activeSnapshot = snapshot;
        }
        try {
            context.startService(new Intent(context, MediaPlaybackService.class).setAction(ACTION_UPDATE));
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Could not update media playback service", failure);
        }
    }

    static void stop(Context context) {
        boolean wasStarted;
        synchronized (LOCK) {
            activeSnapshot = null;
            wasStarted = started;
            started = false;
        }
        if (!wasStarted) return;
        try {
            context.stopService(new Intent(context, MediaPlaybackService.class));
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Could not stop media playback service", failure);
        }
    }

    static Snapshot currentSnapshot() {
        synchronized (LOCK) {
            return activeSnapshot;
        }
    }

    static boolean isStarted() {
        synchronized (LOCK) {
            return started;
        }
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent == null ? null : intent.getAction();
        if (ACTION_STOP.equals(action)) {
            stopForegroundNow();
            stopSelf();
            return START_NOT_STICKY;
        }
        if (ACTION_CONTROL.equals(action)) {
            Snapshot snapshot = currentSnapshot();
            String command = intent.getStringExtra(EXTRA_COMMAND);
            if (snapshot != null && snapshot.onCommand != null && command != null) {
                snapshot.onCommand.accept(command);
            }
            return START_NOT_STICKY;
        }
        if (!ACTION_START.equals(action) && !ACTION_UPDATE.equals(action)) {
            stopSelf();
            return START_NOT_STICKY;
        }
        Snapshot snapshot = currentSnapshot();
        if (snapshot == null || MediaControls.STATE_STOPPED.equals(snapshot.state)) {
            if (ACTION_START.equals(action)) {
                // Satisfy startForegroundService contract before stopping.
                try {
                    enterForeground(buildFallbackNotification());
                } catch (RuntimeException ignored) {}
            }
            stopForegroundNow();
            stopSelf();
            return START_NOT_STICKY;
        }
        boolean ongoing = MediaControls.STATE_PLAYING.equals(snapshot.state)
                || MediaControls.STATE_BUFFERING.equals(snapshot.state);
        Notification notification = buildNotification(snapshot, ongoing);
        if (ACTION_START.equals(action) || ongoing) {
            try {
                enterForeground(notification);
            } catch (RuntimeException failure) {
                Log.w("gofastr-native", "Foreground media playback start refused", failure);
                synchronized (LOCK) {
                    started = false;
                }
                stopSelf();
                return START_NOT_STICKY;
            }
        } else {
            if (foregrounded) {
                stopForeground(STOP_FOREGROUND_DETACH);
                foregrounded = false;
            }
            NotificationManager manager = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
            if (manager != null) {
                manager.notify(NOTIFICATION_ID, notification);
            }
        }
        return START_NOT_STICKY;
    }

    @Override
    public void onTaskRemoved(Intent rootIntent) {
        Snapshot snapshot = currentSnapshot();
        if (snapshot == null || MediaControls.STATE_STOPPED.equals(snapshot.state)) {
            stopForegroundNow();
            stopSelf();
        }
        super.onTaskRemoved(rootIntent);
    }

    @Override
    public void onDestroy() {
        stopForegroundNow();
        synchronized (LOCK) {
            started = false;
        }
        super.onDestroy();
    }

    private void enterForeground(Notification notification) {
        if (Build.VERSION.SDK_INT >= 29) {
            startForeground(NOTIFICATION_ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);
        } else {
            startForeground(NOTIFICATION_ID, notification);
        }
        foregrounded = true;
    }

    private void stopForegroundNow() {
        if (foregrounded) {
            stopForeground(STOP_FOREGROUND_REMOVE);
            foregrounded = false;
        }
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

        int requestCode = 10;
        for (String command : buttonOrder) {
            Intent controlIntent = new Intent(this, MediaPlaybackService.class)
                    .setAction(ACTION_CONTROL)
                    .putExtra(EXTRA_COMMAND, command);
            PendingIntent pending = PendingIntent.getService(this, requestCode++, controlIntent, immutable);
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
