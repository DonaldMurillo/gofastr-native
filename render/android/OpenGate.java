package dev.gofastr.nativeui;

/**
 * Decides which open may still change the screen. A live refresh can open its
 * screen again, so its answer must not beat a tap or Back made meanwhile, and
 * must not make the app ignore that tap.
 */
final class OpenGate {
    private int last;
    private boolean pending, refreshing;

    /** Starts an open and returns its id, or 0 when an open the reader asked for is on its way. */
    int begin(boolean refresh) {
        if (pending && (refresh || !refreshing)) return 0;
        pending = true;
        refreshing = refresh;
        return ++last;
    }

    /** Settles an open. Returns false when it was replaced or cancelled. */
    boolean end(int id) {
        if (!pending || id != last) return false;
        pending = false;
        return true;
    }

    void cancel() { pending = false; }

    /** Drops an open the reader asked for. Returns false when none was on its way. */
    boolean cancelAsked() {
        if (!pending || refreshing) return false;
        pending = false;
        return true;
    }

    void cancelRefresh() { if (refreshing) pending = false; }

    boolean pending() { return pending; }
}
