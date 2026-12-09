package dev.gofastr.nativeui;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Handler;
import android.util.Log;
import java.util.function.Consumer;
import org.json.JSONObject;

public final class NetworkStatus {
    public static JSONObject perform(Context context, JSONObject request) throws Exception {
        if (request.length()!=1 || !"status".equals(request.optString("operation"))) throw new IllegalArgumentException("Invalid network request");
        ConnectivityManager manager=(ConnectivityManager)context.getSystemService(Context.CONNECTIVITY_SERVICE);
        return JSON.object("status", "completed", "network", snapshot(manager));
    }

    /** Registers one observer. Registration, reads, and cancellation run on the main thread. */
    static Runnable observe(Context context, Handler main, Consumer<JSONObject> changed) {
        ConnectivityManager manager=(ConnectivityManager)context.getSystemService(Context.CONNECTIVITY_SERVICE);
        if (manager == null) throw new IllegalStateException("Connectivity service unavailable");
        class Observer extends ConnectivityManager.NetworkCallback {
            private boolean stopped;
            private boolean posted;
            private void refresh() {
                // The default-network callback may arrive on a binder or
                // connectivity thread. Read the current default on main,
                // outside the platform callback.
                main.post(() -> {
                    if (stopped || posted) return;
                    posted = true;
                    main.post(update);
                });
            }
            private final Runnable update = () -> {
                posted = false;
                if (stopped) return;
                JSONObject current;
                try { current = snapshot(manager); }
                catch (RuntimeException failure) {
                    Log.w("gofastr-native", "Could not read network status", failure);
                    return;
                }
                changed.accept(current);
            };
            @Override public void onAvailable(Network network) { refresh(); }
            @Override public void onCapabilitiesChanged(Network network, NetworkCapabilities caps) { refresh(); }
            @Override public void onLost(Network network) { refresh(); }
            void close() {
                stopped = true;
                main.removeCallbacks(update);
                manager.unregisterNetworkCallback(this);
            }
        }
        Observer observer = new Observer();
        manager.registerDefaultNetworkCallback(observer);
        observer.update.run();
        return observer::close;
    }

    private static JSONObject snapshot(ConnectivityManager manager) {
        Network active=manager==null?null:manager.getActiveNetwork();
        NetworkCapabilities capabilities=active==null?null:manager.getNetworkCapabilities(active);
        boolean connected=capabilities!=null;
        String transport="none";
        if(connected) {
            if(capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN))transport="vpn";
            else if(capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI))transport="wifi";
            else if(capabilities.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR))transport="cellular";
            else if(capabilities.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET))transport="ethernet";
            else transport="other";
        }
        return JSON.object("connected",connected,"transport",transport,
            "metered",connected&&!capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED),
            "validated",connected&&capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED));
    }
}
