package dev.gofastr.rtc;

import android.Manifest;
import android.app.Activity;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.content.res.Configuration;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.PixelFormat;
import android.graphics.Rect;
import android.hardware.display.DisplayManager;
import android.hardware.display.VirtualDisplay;
import android.media.Image;
import android.media.ImageReader;
import android.media.projection.MediaProjection;
import android.media.projection.MediaProjectionConfig;
import android.media.projection.MediaProjectionManager;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.IBinder;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Base64;
import android.util.DisplayMetrics;
import android.view.WindowManager;
import java.io.ByteArrayOutputStream;
import java.nio.ByteBuffer;
import java.util.concurrent.atomic.AtomicReference;

/**
 * Whole-screen capture for a call that shares the screen.
 *
 * <p>The system asks for consent each time, through {@link ConsentActivity}.
 * {@link CaptureService} then runs in the foreground with its notification for
 * as long as the screen is shared. Both are declared only in apps built with
 * {@code --android-screen-share}; without them {@link #declared} is false and
 * the stage offers no control.
 *
 * <p>Frames reach the call's media engine as JPEG, at most
 * {@link RTCCore#MAX_SCREEN_EDGE} pixels on the longest side,
 * {@link RTCCore#MAX_SCREEN_FPS} a second and
 * {@link RTCCore#MAX_SCREEN_FRAME_BYTES} each. One frame waits for the engine
 * at a time; a newer one replaces it, and frames that come too early are
 * dropped by {@link RTCCore.FrameGate}.
 */
public final class GofastrRTCScreen {
    /** Hears about one share. Every method runs on the main thread. */
    interface Sink {
        /** Consent was given and the capture runs. */
        void onStarted();

        /** A new frame waits in {@link #takeFrame}. */
        void onFrame();

        /** The share is over. reason is "user", "system", "denied", "failed" or "ended". */
        void onStopped(String reason);
    }

    private static final String ACTION_START = "dev.gofastr.rtc.screen.START";
    private static final String ACTION_STOP = "dev.gofastr.rtc.screen.STOP";
    private static final String EXTRA_RESULT_CODE = "resultCode";
    private static final String EXTRA_RESULT_DATA = "resultData";
    private static final String CHANNEL = "gofastr_rtc_screen";
    private static final int NOTIFICATION_ID = 0x52544353;
    private static final Handler MAIN = new Handler(Looper.getMainLooper());
    private static final AtomicReference<String> LATEST = new AtomicReference<>();

    // Main thread only.
    private static Sink sink;
    private static CaptureService running;
    private static volatile RTCCore.FrameGate gate = new RTCCore.FrameGate();

    private GofastrRTCScreen() {}

    /** Whether this app was built to share its screen. */
    static boolean declared(Context context) {
        try {
            PackageManager pm = context.getPackageManager();
            pm.getServiceInfo(new ComponentName(context, CaptureService.class), 0);
            pm.getActivityInfo(new ComponentName(context, ConsentActivity.class), 0);
            return true;
        } catch (PackageManager.NameNotFoundException | RuntimeException e) {
            return false;
        }
    }

    /** Asks the system for consent. The sink hears what follows. False if a share already runs. */
    static boolean request(Activity activity, Sink next) {
        if (sink != null || running != null || next == null) {
            return false;
        }
        sink = next;
        try {
            activity.startActivity(new Intent(activity, ConsentActivity.class));
            return true;
        } catch (RuntimeException e) {
            sink = null;
            return false;
        }
    }

    /** Stops the share of this sink, if it is the one that runs or waits. */
    static void stop(Sink owner, String reason) {
        if (owner == null || sink != owner) {
            return;
        }
        CaptureService service = running;
        if (service != null) {
            service.finish(reason);
        } else {
            settle(reason);
        }
    }

    /** The newest frame as base64 JPEG, or "" when the engine already has it. Any thread. */
    static String takeFrame() {
        String frame = LATEST.getAndSet(null);
        return frame == null ? "" : frame;
    }

    /** The engine has drawn the frame it took. Any thread. */
    static void frameDone() {
        gate.done();
    }

    private static void settle(String reason) {
        Sink last = sink;
        sink = null;
        running = null;
        LATEST.set(null);
        if (last != null) {
            last.onStopped(reason);
        }
    }

    /** Shows the system's consent dialog and hands its answer to the service. */
    public static final class ConsentActivity extends Activity {
        private static final int REQUEST = 1;

        @Override
        protected void onCreate(Bundle savedInstanceState) {
            super.onCreate(savedInstanceState);
            if (savedInstanceState != null) {
                return;
            }
            if (sink == null) {
                finish();
                return;
            }
            try {
                MediaProjectionManager manager = (MediaProjectionManager) getSystemService(Context.MEDIA_PROJECTION_SERVICE);
                Intent ask = Build.VERSION.SDK_INT >= 34
                        ? manager.createScreenCaptureIntent(MediaProjectionConfig.createConfigForDefaultDisplay())
                        : manager.createScreenCaptureIntent();
                startActivityForResult(ask, REQUEST);
            } catch (RuntimeException e) {
                settle("failed");
                finish();
            }
        }

        @Override
        protected void onActivityResult(int requestCode, int resultCode, Intent data) {
            super.onActivityResult(requestCode, resultCode, data);
            if (requestCode != REQUEST) {
                return;
            }
            if (sink == null) {
                finish();
                return;
            }
            if (resultCode != RESULT_OK || data == null) {
                settle("denied");
                finish();
                return;
            }
            Intent start = new Intent(this, CaptureService.class)
                    .setAction(ACTION_START)
                    .putExtra(EXTRA_RESULT_CODE, resultCode)
                    .putExtra(EXTRA_RESULT_DATA, data);
            try {
                if (Build.VERSION.SDK_INT >= 26) {
                    startForegroundService(start);
                } else {
                    startService(start);
                }
            } catch (RuntimeException e) {
                settle("failed");
            }
            finish();
        }
    }

    /** Captures the screen while its notification shows. */
    public static final class CaptureService extends Service {
        private HandlerThread thread;
        private Handler worker;
        private MediaProjection projection;
        private VirtualDisplay display;
        private ImageReader reader;
        private Bitmap padded;
        private Bitmap frame;
        private Canvas frameCanvas;
        private final ReusableBytes encoded = new ReusableBytes(96 * 1024);
        private int lastQuality = 60;
        private int lowQualityFrames;
        private int width;
        private int height;
        private boolean finished;
        // Capture thread. The newest frame the gate refused waits here.
        private RTCCore.LatestFrame<Image> latest;
        private final Runnable retry = this::sendWaiting;

        private static final class ReusableBytes extends ByteArrayOutputStream {
            ReusableBytes(int initialCapacity) {
                super(initialCapacity);
            }

            byte[] buffer() {
                return buf;
            }
        }

        private final MediaProjection.Callback callback = new MediaProjection.Callback() {
            @Override
            public void onStop() {
                MAIN.post(() -> finish("system"));
            }

            @Override
            public void onCapturedContentResize(int w, int h) {
                Handler target = worker;
                if (target != null) {
                    target.post(() -> resize(w, h));
                }
            }
        };

        @Override
        public IBinder onBind(Intent intent) {
            return null;
        }

        @Override
        public int onStartCommand(Intent intent, int flags, int startId) {
            String action = intent == null ? "" : String.valueOf(intent.getAction());
            if (ACTION_STOP.equals(action)) {
                finish("user");
                return START_NOT_STICKY;
            }
            if (!ACTION_START.equals(action)) {
                // Android restarted the service.
                if (running == null) {
                    stopSelf();
                }
                return START_NOT_STICKY;
            }
            if (running == this) {
                return START_NOT_STICKY;
            }
            // A service started with startForegroundService must go to the
            // foreground before anything else, or the system ends the app.
            // Android 14 also wants it there before the projection.
            try {
                enterForeground();
            } catch (RuntimeException e) {
                if (running == null) {
                    settle("failed");
                }
                finish("failed");
                return START_NOT_STICKY;
            }
            if (running != null || sink == null) {
                // The call ended between the consent and this start.
                try {
                    stopForeground(STOP_FOREGROUND_REMOVE);
                } catch (RuntimeException ignored) {
                }
                stopSelf();
                return START_NOT_STICKY;
            }
            running = this;
            try {
                start(intent.getIntExtra(EXTRA_RESULT_CODE, Activity.RESULT_CANCELED), projectionData(intent));
            } catch (RuntimeException e) {
                finish("failed");
                return START_NOT_STICKY;
            }
            Sink current = sink;
            if (current != null) {
                current.onStarted();
            }
            return START_NOT_STICKY;
        }

        @SuppressWarnings("deprecation")
        private static Intent projectionData(Intent intent) {
            if (Build.VERSION.SDK_INT >= 33) {
                return intent.getParcelableExtra(EXTRA_RESULT_DATA, Intent.class);
            }
            return intent.getParcelableExtra(EXTRA_RESULT_DATA);
        }

        private void enterForeground() {
            Notification notification = buildNotification();
            if (Build.VERSION.SDK_INT >= 29) {
                int types = ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION;
                // The call goes on behind other apps, so the microphone must too.
                if (Build.VERSION.SDK_INT >= 30
                        && checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
                    types |= ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE;
                }
                startForeground(NOTIFICATION_ID, notification, types);
            } else {
                startForeground(NOTIFICATION_ID, notification);
            }
        }

        @SuppressWarnings("deprecation")
        private Notification buildNotification() {
            Notification.Builder builder;
            if (Build.VERSION.SDK_INT >= 26) {
                NotificationManager manager = (NotificationManager) getSystemService(Context.NOTIFICATION_SERVICE);
                NotificationChannel channel = new NotificationChannel(CHANNEL, "Screen sharing", NotificationManager.IMPORTANCE_LOW);
                channel.setDescription("Shows while you share your screen in a call.");
                manager.createNotificationChannel(channel);
                builder = new Notification.Builder(this, CHANNEL);
            } else {
                builder = new Notification.Builder(this);
            }
            int icon = getApplicationInfo().icon;
            builder.setSmallIcon(icon != 0 ? icon : android.R.drawable.ic_dialog_info)
                    .setContentTitle("Sharing your screen")
                    .setContentText("Others in the call can see your screen.")
                    .setOngoing(true);
            int immutable = PendingIntent.FLAG_IMMUTABLE;
            Intent stop = new Intent(this, CaptureService.class).setAction(ACTION_STOP);
            builder.addAction(new Notification.Action.Builder(
                    null, "Stop sharing",
                    PendingIntent.getService(this, 0, stop, PendingIntent.FLAG_UPDATE_CURRENT | immutable)).build());
            Intent open = getPackageManager().getLaunchIntentForPackage(getPackageName());
            if (open != null) {
                builder.setContentIntent(PendingIntent.getActivity(this, 0, open, PendingIntent.FLAG_UPDATE_CURRENT | immutable));
            }
            return builder.build();
        }

        private void start(int resultCode, Intent data) {
            if (data == null) {
                throw new IllegalStateException("no consent");
            }
            gate = new RTCCore.FrameGate();
            latest = new RTCCore.LatestFrame<>(gate, Image::close);
            LATEST.set(null);
            MediaProjectionManager manager = (MediaProjectionManager) getSystemService(Context.MEDIA_PROJECTION_SERVICE);
            projection = manager.getMediaProjection(resultCode, data);
            if (projection == null) {
                throw new IllegalStateException("no projection");
            }
            thread = new HandlerThread("gofastr-rtc-screen");
            thread.start();
            worker = new Handler(thread.getLooper());
            // Android 14 wants the callback before the display.
            projection.registerCallback(callback, MAIN);
            int[] screen = screenSize();
            int[] size = RTCCore.screenFrameSize(screen[0], screen[1]);
            width = size[0];
            height = size[1];
            reader = newReader(width, height);
            display = projection.createVirtualDisplay(
                    "gofastr-rtc-screen", width, height, getResources().getDisplayMetrics().densityDpi,
                    DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR, reader.getSurface(), null, worker);
            if (display == null) {
                throw new IllegalStateException("no display");
            }
        }

        private ImageReader newReader(int w, int h) {
            // One image may wait for the gate while the next is read.
            ImageReader next = ImageReader.newInstance(w, h, PixelFormat.RGBA_8888, 3);
            next.setOnImageAvailableListener(this::onImage, worker);
            return next;
        }

        @SuppressWarnings("deprecation")
        private int[] screenSize() {
            WindowManager windows = (WindowManager) getSystemService(Context.WINDOW_SERVICE);
            if (Build.VERSION.SDK_INT >= 30) {
                Rect bounds = windows.getMaximumWindowMetrics().getBounds();
                return new int[] {bounds.width(), bounds.height()};
            }
            DisplayMetrics metrics = new DisplayMetrics();
            windows.getDefaultDisplay().getRealMetrics(metrics);
            return new int[] {metrics.widthPixels, metrics.heightPixels};
        }

        @Override
        public void onConfigurationChanged(Configuration newConfig) {
            super.onConfigurationChanged(newConfig);
            Handler target = worker;
            if (target != null) {
                int[] screen = screenSize();
                target.post(() -> resize(screen[0], screen[1]));
            }
        }

        // Capture thread. The phone was turned, or the captured content changed size.
        private void resize(int screenWidth, int screenHeight) {
            VirtualDisplay current = display;
            if (current == null || screenWidth <= 0 || screenHeight <= 0) {
                return;
            }
            int[] size = RTCCore.screenFrameSize(screenWidth, screenHeight);
            if (size[0] == width && size[1] == height) {
                return;
            }
            ImageReader old = reader;
            // A waiting frame has the old size and belongs to the old reader.
            latest.clear();
            try {
                width = size[0];
                height = size[1];
                reader = newReader(width, height);
                current.resize(width, height, getResources().getDisplayMetrics().densityDpi);
                current.setSurface(reader.getSurface());
            } catch (RuntimeException e) {
                MAIN.post(() -> finish("failed"));
                return;
            }
            if (old != null) {
                old.close();
            }
        }

        // Capture thread.
        private void onImage(ImageReader source) {
            Image image;
            try {
                image = source.acquireLatestImage();
            } catch (RuntimeException e) {
                return;
            }
            if (image == null) {
                return;
            }
            if (source != reader || image.getWidth() != width || image.getHeight() != height) {
                image.close();
                return;
            }
            Image now = latest.offer(image, SystemClock.elapsedRealtime());
            if (now != null) {
                send(now);
                return;
            }
            // A screen sends frames only while it changes, so the last one may
            // be this one. It goes out as soon as the gate opens.
            scheduleRetry();
        }

        // Capture thread.
        private void scheduleRetry() {
            Handler target = worker;
            if (target != null) {
                target.removeCallbacks(retry);
                target.postDelayed(retry, 1000L / RTCCore.MAX_SCREEN_FPS);
            }
        }

        // Capture thread.
        private void sendWaiting() {
            RTCCore.LatestFrame<Image> frames = latest;
            if (frames == null || !frames.hasWaiting()) {
                return;
            }
            Image image = frames.retry(SystemClock.elapsedRealtime());
            if (image != null) {
                send(image);
            } else {
                scheduleRetry();
            }
        }

        // Capture thread. The gate has taken this frame. Closes it.
        private void send(Image image) {
            boolean sent = false;
            try {
                String jpeg = image.getWidth() == width && image.getHeight() == height ? encode(image) : null;
                if (jpeg != null) {
                    LATEST.set(jpeg);
                    sent = true;
                    MAIN.post(() -> {
                        Sink current = sink;
                        if (current != null && running == this) {
                            current.onFrame();
                        }
                    });
                }
            } catch (RuntimeException | OutOfMemoryError e) {
                // This frame is dropped. The next one is tried again.
            } finally {
                image.close();
                if (!sent) {
                    gate.done();
                }
            }
        }

        // Capture thread. Returns null for a frame that does not fit the limits.
        private String encode(Image image) {
            Image.Plane plane = image.getPlanes()[0];
            ByteBuffer pixels = plane.getBuffer();
            int stride = plane.getRowStride() / Math.max(1, plane.getPixelStride());
            if (stride < width || stride > RTCCore.MAX_SCREEN_EDGE * 2) {
                return null;
            }
            if (padded == null || padded.getWidth() != stride || padded.getHeight() != height) {
                recycle(padded);
                padded = Bitmap.createBitmap(stride, height, Bitmap.Config.ARGB_8888);
            }
            padded.copyPixelsFromBuffer(pixels);
            Bitmap source = padded;
            if (stride != width) {
                if (frame == null || frame.getWidth() != width || frame.getHeight() != height) {
                    recycle(frame);
                    frame = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888);
                    frameCanvas = new Canvas(frame);
                } else if (frameCanvas == null) {
                    frameCanvas = new Canvas(frame);
                }
                frameCanvas.drawBitmap(padded, 0f, 0f, null);
                source = frame;
            }
            boolean tryHighFirst = lastQuality >= 60 || lowQualityFrames >= 30;
            if (tryHighFirst) {
                encoded.reset();
                if (source.compress(Bitmap.CompressFormat.JPEG, 60, encoded)
                        && encoded.size() <= RTCCore.MAX_SCREEN_FRAME_BYTES) {
                    lastQuality = 60;
                    lowQualityFrames = 0;
                    return Base64.encodeToString(encoded.buffer(), 0, encoded.size(), Base64.NO_WRAP);
                }
            }
            encoded.reset();
            if (source.compress(Bitmap.CompressFormat.JPEG, 35, encoded)
                    && encoded.size() <= RTCCore.MAX_SCREEN_FRAME_BYTES) {
                lastQuality = 35;
                lowQualityFrames = tryHighFirst ? 1 : (lowQualityFrames + 1);
                return Base64.encodeToString(encoded.buffer(), 0, encoded.size(), Base64.NO_WRAP);
            }
            return null;
        }

        private static void recycle(Bitmap bitmap) {
            if (bitmap != null) {
                bitmap.recycle();
            }
        }

        /** Main thread. Ends the capture once and tells the stage why. */
        void finish(String reason) {
            if (finished) {
                return;
            }
            finished = true;
            MediaProjection ending = projection;
            projection = null;
            VirtualDisplay endingDisplay = display;
            display = null;
            ImageReader endingReader = reader;
            reader = null;
            HandlerThread endingThread = thread;
            Handler endingWorker = worker;
            worker = null;
            thread = null;
            try {
                if (endingDisplay != null) {
                    endingDisplay.release();
                }
                if (ending != null) {
                    ending.unregisterCallback(callback);
                    ending.stop();
                }
            } catch (RuntimeException ignored) {
            }
            // The reader and its bitmaps belong to the capture thread.
            Runnable release = () -> {
                if (latest != null) {
                    latest.clear();
                }
                if (endingReader != null) {
                    endingReader.close();
                }
                recycle(padded);
                recycle(frame);
                padded = null;
                frame = null;
                frameCanvas = null;
            };
            if (endingWorker != null && endingThread != null) {
                endingWorker.removeCallbacks(retry);
                endingWorker.post(release);
                endingThread.quitSafely();
            } else {
                release.run();
            }
            try {
                stopForeground(STOP_FOREGROUND_REMOVE);
            } catch (RuntimeException ignored) {
            }
            stopSelf();
            if (running == this) {
                settle(reason);
            }
        }

        @Override
        public void onTaskRemoved(Intent rootIntent) {
            finish("ended");
            super.onTaskRemoved(rootIntent);
        }

        @Override
        public void onDestroy() {
            finish("ended");
            super.onDestroy();
        }
    }
}
