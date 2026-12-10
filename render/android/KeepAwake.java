package dev.gofastr.nativeui;

import android.view.Window;
import org.json.JSONObject;

import static android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON;

/** Main-thread ownership of a keep-awake request for the displayed screen. */
final class KeepAwake {
    // A reply must belong to the same stretch of foreground use as its action.
    static final class Scope {
        private Scope() {}
    }

    private Object screen;
    private Window window;
    private Scope scope;
    private boolean foreground, ownsFlag;

    void show(Object screen, Window window) {
        if (this.screen == screen && this.window == window) return;
        invalidate();
        this.screen = screen;
        this.window = window;
    }

    void release(Object screen) {
        if (this.screen == screen) show(null, null);
    }

    void resume() {
        foreground = true;
    }

    void pause() {
        foreground = false;
        invalidate();
    }

    void dispose() {
        pause();
        show(null, null);
    }

    Scope capture(Object screen) {
        if (!foreground || this.screen != screen || window == null) return null;
        if (scope == null) scope = new Scope();
        return scope;
    }

    JSONObject perform(Scope source, JSONObject request) {
        Object enabled = request.opt("enabled");
        if (!(enabled instanceof Boolean)) return JSON.object("status", "failed");
        if (source == null || source != scope) {
            return JSON.object("status", "cancelled", "message", "The screen left the foreground.");
        }
        if ((Boolean) enabled) {
            if ((window.getAttributes().flags & FLAG_KEEP_SCREEN_ON) == 0) {
                window.addFlags(FLAG_KEEP_SCREEN_ON);
                ownsFlag = true;
            }
        } else clearFlag();
        return JSON.object("status", "completed");
    }

    private void invalidate() {
        scope = null;
        clearFlag();
    }

    private void clearFlag() {
        if (!ownsFlag) return;
        window.clearFlags(FLAG_KEEP_SCREEN_ON);
        ownsFlag = false;
    }
}
