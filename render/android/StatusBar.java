package dev.gofastr.nativeui;

import android.os.Build;
import android.view.View;
import android.view.Window;
import android.view.WindowInsetsController;
import java.util.Arrays;
import java.util.List;
import java.util.function.BooleanSupplier;

/** Status-bar icon appearance for the current screen in one Activity window. */
final class StatusBar {
    static final String CAPABILITY = "status-bar/v1";
    private static final String LIGHT_ICONS = "light-icons", DARK_ICONS = "dark-icons", RESET = "reset";

    private final Window window;
    private final BooleanSupplier darkTheme;
    private Boolean lightIcons;

    StatusBar(Window window, BooleanSupplier darkTheme) {
        this.window = window;
        this.darkTheme = darkTheme;
    }

    static List<String> operations() {
        return Arrays.asList(LIGHT_ICONS, DARK_ICONS, RESET);
    }

    String run(String operation, boolean admittedAction) {
        if (!admittedAction) return "cancelled";
        Boolean next;
        switch (operation) {
            case LIGHT_ICONS: next = true; break;
            case DARK_ICONS: next = false; break;
            case RESET: next = null; break;
            default: return "unsupported";
        }
        apply(next, false);
        lightIcons = next;
        return "completed";
    }

    void clearOverride() {
        if (lightIcons == null) return;
        lightIcons = null;
        apply(null, false);
    }

    void themeChanged() {
        apply(lightIcons, true);
    }

    private void apply(Boolean useLightIcons, boolean updateNavigationTheme) {
        boolean dark = darkTheme.getAsBoolean();
        // Android's LIGHT_STATUS_BAR flag denotes a light background with dark icons.
        boolean lightStatusBackground = useLightIcons == null ? !dark : !useLightIcons;
        if (Build.VERSION.SDK_INT >= 30) {
            WindowInsetsController controller = window.getInsetsController();
            if (controller != null) {
                int status = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS;
                int navigation = updateNavigationTheme ? WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS : 0;
                controller.setSystemBarsAppearance((lightStatusBackground ? status : 0) | (dark ? 0 : navigation), status | navigation);
                return;
            }
        }
        View decor = window.getDecorView();
        int status = View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR;
        int navigation = updateNavigationTheme && Build.VERSION.SDK_INT >= 26 ? View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR : 0;
        int flags = decor.getSystemUiVisibility() & ~(status | navigation);
        decor.setSystemUiVisibility(flags | (lightStatusBackground ? status : 0) | (dark ? 0 : navigation));
    }
}
