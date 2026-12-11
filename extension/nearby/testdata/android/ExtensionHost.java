package dev.gofastr.nativeui;

import android.app.Activity;

public interface ExtensionHost {
    Activity activity();
    void post(Runnable task);
    void postDelayed(Runnable task, long delayMillis);
    void removeCallbacks(Runnable task);
}
