package dev.gofastr.nativeui;

import android.content.res.Configuration;
import android.util.DisplayMetrics;
import android.view.View;
import org.json.JSONObject;
import java.util.Objects;

/**
 * viewport/v1: the window's logical size in dp and its layout class. The
 * activity sends it with hello and open, and sends a viewport command once
 * a rotation, resize or fold change settles, so Go screens can choose a
 * phone, tablet, foldable or landscape layout. Sizes are whole dp so layout
 * passes that move by a fraction of a dp are not reported.
 */
final class ScreenViewport {
    static final String CAPABILITY = "viewport/v1";
    /** How long the size must hold still before Go hears it. */
    static final long SETTLE_MILLIS = 150;
    static final String HINGE_FEATURE = "android.hardware.sensor.hinge_angle";

    final int width, height;
    final double scale;
    final String deviceClass;

    private ScreenViewport(int width, int height, double scale, String deviceClass) {
        this.width = width;
        this.height = height;
        this.scale = scale;
        this.deviceClass = deviceClass;
    }

    /** Returns null when the size is not a usable window size. */
    static ScreenViewport of(float widthDp, float heightDp, float density, int smallestWidthDp, boolean foldable) {
        if (!finite(widthDp) || !finite(heightDp) || !finite(density)) return null;
        int width = Math.round(widthDp), height = Math.round(heightDp);
        if (width <= 0 || height <= 0 || width > 16384 || height > 16384) return null;
        double scale = Math.round(Math.min(Math.max(density, 1f), 6f) * 100) / 100.0;
        String deviceClass = foldable ? "foldable" : smallestWidthDp >= 600 ? "tablet" : "phone";
        return new ScreenViewport(width, height, scale, deviceClass);
    }

    /** The size of window, falling back to the configuration before layout. */
    static ScreenViewport of(View window, Configuration configuration, DisplayMetrics metrics, boolean foldable) {
        float density = metrics.density > 0 ? metrics.density : 1f;
        boolean laidOut = window != null && window.getWidth() > 0 && window.getHeight() > 0;
        float width = laidOut ? window.getWidth() / density : configuration.screenWidthDp;
        float height = laidOut ? window.getHeight() / density : configuration.screenHeightDp;
        return of(width, height, density, configuration.smallestScreenWidthDp, foldable);
    }

    private static boolean finite(float value) { return !Float.isNaN(value) && !Float.isInfinite(value); }

    String orientation() { return width > height ? "landscape" : "portrait"; }

    String sizeClass() { return width >= 840 ? "expanded" : width >= 600 ? "medium" : "compact"; }

    JSONObject wire() {
        return JSON.object("width", width, "height", height, "orientation", orientation(), "sizeClass", sizeClass(),
                "deviceClass", deviceClass, "scale", scale);
    }

    @Override public boolean equals(Object other) {
        if (!(other instanceof ScreenViewport)) return false;
        ScreenViewport viewport = (ScreenViewport) other;
        return width == viewport.width && height == viewport.height && scale == viewport.scale && deviceClass.equals(viewport.deviceClass);
    }

    @Override public int hashCode() { return Objects.hash(width, height, scale, deviceClass); }
}
