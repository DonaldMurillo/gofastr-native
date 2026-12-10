package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.pm.ActivityInfo;
import java.util.Arrays;
import java.util.List;

/** Owns an orientation override for one foreground screen, on the main thread. */
final class ScreenOrientation {
    static final String CAPABILITY = "screen-orientation/v1";
    static final long INELIGIBLE = -1;
    private static final String PORTRAIT = "portrait", LANDSCAPE = "landscape", RESET = "reset";

    private final Activity activity;
    private long generation;
    private Integer previous;

    ScreenOrientation(Activity activity) {
        this.activity = activity;
    }

    static List<String> operations() {
        return Arrays.asList(PORTRAIT, LANDSCAPE, RESET);
    }

    long actionLease(boolean eligible) {
        return eligible ? generation : INELIGIBLE;
    }

    boolean owns(long lease) {
        return lease != INELIGIBLE && lease == generation;
    }

    String run(String operation, long lease) {
        if (!owns(lease)) return "cancelled";
        switch (operation) {
            case PORTRAIT: request(ActivityInfo.SCREEN_ORIENTATION_PORTRAIT); break;
            case LANDSCAPE: request(ActivityInfo.SCREEN_ORIENTATION_LANDSCAPE); break;
            case RESET: restore(); break;
            default: return "unsupported";
        }
        return "completed";
    }

    void release() {
        generation++;
        restore();
    }

    private void request(int orientation) {
        int baseline = previous == null ? activity.getRequestedOrientation() : previous;
        activity.setRequestedOrientation(orientation);
        previous = baseline;
    }

    private void restore() {
        if (previous == null) return;
        activity.setRequestedOrientation(previous);
        previous = null;
    }
}
