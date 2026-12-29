package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.Intent;
import android.net.Uri;
import android.view.View;
import android.widget.TextView;
import org.json.JSONObject;
import java.io.IOException;
import java.io.InputStream;
import java.util.Map;
import java.util.function.BiConsumer;
import java.util.function.Consumer;

/**
 * The renderer services a compiled extension may use: adapter API 2.
 *
 * <p>Extension factories receive this host. It is the whole supported
 * surface: other classes and members in this package are renderer internals
 * and change without notice. A library may put its Java in its own package
 * and name its factory with a fully qualified class in its manifest.
 *
 * <p>Threading: factory methods and every callback below run on the main
 * thread unless stated otherwise. Deliver file and service results on the
 * main thread, exactly once.
 */
public interface ExtensionHost {
    /** The adapter API this renderer implements. Matches extension.APIVersion in Go. */
    int API_VERSION = 2;

    /** The hosting activity: a Context for views, resources, the content resolver and system services. */
    Activity activity();

    /** Runs work on the renderer's shared background pool. Keep it bounded. */
    void execute(Runnable work);

    /** Posts work to the main thread. It may run after the activity is gone; check your own disposed state. */
    void post(Runnable work);

    /** Posts work to the main thread after a delay. */
    void postDelayed(Runnable work, long delayMillis);

    /** Removes work posted with post or postDelayed. */
    void removeCallbacks(Runnable work);

    /**
     * Starts an activity for a result inside the current file or service task.
     * Call only from FileFactory.acquire or ServiceFactory.perform, once per
     * task; anywhere else it throws IllegalStateException. The
     * callback runs on main with the returned Uri; if the user cancels or the
     * activity fails, the renderer settles the task as cancelled or failed and
     * the callback does not run.
     */
    void choose(Intent intent, Consumer<Uri> picked);

    /**
     * Takes one photo with the system camera into a private file, with the same
     * task rules as choose. Settles as unsupported when the app was built
     * without camera access. Call releaseCapture once the file has been read.
     */
    void capturePhoto(Consumer<Uri> captured);

    /** Deletes the private file from capturePhoto and revokes its grants. */
    void releaseCapture();

    /** Whether the app was built with camera access (build --camera-usage). */
    boolean canUseCamera();

    /** Whether the app was built with microphone access (build --microphone-usage). */
    boolean canUseMicrophone();

    /** Whether the app opted into foreground location at build time. */
    default boolean canUseLocation() { return false; }

    /**
     * Asks for Android runtime permissions after an explicit user action. The
     * answer arrives on main, including when Android recreates the activity
     * while the dialog is open. Declare permissions in the manifest's
     * android.permissions or enable the corresponding host build feature.
     */
    void requestExtensionPermissions(String[] names, Consumer<Map<String, Boolean>> done);

    /** Reads at most maxBytes from input, failing if there is more. */
    byte[] readBounded(InputStream input, int maxBytes) throws IOException;

    /**
     * Builds the "file" object of a completed file result: a plain file name,
     * a media type and at most 1 MiB of bytes. Throws IllegalArgumentException
     * for anything else.
     */
    JSONObject document(String name, String mediaType, byte[] bytes);

    /** Converts density-independent pixels to pixels. */
    int dp(int value);

    /** Whether the app is showing its dark appearance. */
    boolean dark();

    /** Body text colour of the current appearance. */
    int ink();

    /** Secondary text colour of the current appearance. */
    int muted();

    /** Screen background colour of the current appearance. */
    int background();

    /** Accent colour of the current appearance, used for actions. */
    int accent();

    /** A body-text label styled like the renderer's own text. */
    TextView text(String text, int sizeSp);

    /** Gives a view a stable identifier for UI automation and accessibility tools. */
    void identifyView(View view, String id);

    /**
     * Whether the app holds an Android runtime permission now. Never prompts.
     * The renderer's host checks the activity; the default reports false.
     */
    default boolean isPermissionGranted(String permission) {
        return false;
    }

    /**
     * Starts an activity for a result inside the current file or service task,
     * with the same rules as choose: call it once per task from
     * FileFactory.acquire or ServiceFactory.perform. Unlike choose, the
     * callback receives every outcome on main, including cancellation: the
     * activity's result code (such as Activity.RESULT_OK or RESULT_CANCELED)
     * and its data Intent, which may be null. The callback must deliver the
     * task's result. The default throws UnsupportedOperationException;
     * the renderer's host implements it.
     */
    default void launchForResult(Intent intent, BiConsumer<Integer, Intent> callback) {
        throw new UnsupportedOperationException("launchForResult needs the gofastr-native renderer host");
    }

    /**
     * Whether the app was paused after the person's last action. The answer to
     * that action must then not open the microphone or camera. The default
     * reports false.
     */
    default boolean leftSinceAction() { return false; }

    /** Request ID of the latest action in this activity, if known. */
    default String lastActionID() { return ""; }

    /**
     * Sends one event from a compiled extension to Go, where
     * AppEvents.SubscribeExtension(extensionName) receives it. extensionName is
     * the library's manifest name and payload a JSON object of at most 64 KiB.
     * Callable from any thread. Delivery is best effort: the renderer drops the
     * event when the app's Go side has no app event connection, and Go drops
     * events for unregistered names and the oldest pending events of a
     * subscriber that falls behind. The default does nothing.
     */
    default void emitExtensionEvent(String extensionName, JSONObject payload) {}
}
