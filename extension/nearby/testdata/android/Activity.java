package android.app;

import android.content.Context;
import android.net.nsd.NsdManager;

public class Activity extends Context {
    public final NsdManager nsd = new NsdManager();
    public AlertDialog dialog;
    public int targetSdkVersion = 37;
    public Activity getApplicationInfo() { return this; }

    public Object getSystemService(String name) { return nsd; }
    public Application getApplication() { return new Application(); }
    public boolean isDestroyed() { return false; }
    public boolean isFinishing() { return false; }
}
