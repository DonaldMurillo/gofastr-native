package dev.gofastr.nativeui;

import android.app.Activity;

public interface ExtensionHost {
    Activity activity();
    void requestExtensionPermissions(String[] names, java.util.function.Consumer<java.util.Map<String, Boolean>> done);
    void post(Runnable task);
    void postDelayed(Runnable task, long delayMillis);
    void removeCallbacks(Runnable task);
}
