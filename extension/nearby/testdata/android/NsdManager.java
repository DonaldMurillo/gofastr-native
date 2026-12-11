package android.net.nsd;

import java.util.concurrent.Executor;

public class NsdManager {
    public static final int PROTOCOL_DNS_SD = 1;
    public int discoveryStarts;
    public int discoveryStops;
    public int registrationStarts;
    public int unregistrations;
    public int infoUnregistrations;
    public boolean throwUnregistration;
    public boolean throwInfoUnregistration;
    public DiscoveryListener discovery;
    public RegistrationListener registration;
    public ServiceInfoCallback infoCallback;

    public interface DiscoveryListener {
        void onDiscoveryStarted(String type);
        void onServiceFound(NsdServiceInfo info);
        void onServiceLost(NsdServiceInfo info);
        void onDiscoveryStopped(String type);
        void onStartDiscoveryFailed(String type, int errorCode);
        void onStopDiscoveryFailed(String type, int errorCode);
    }

    public interface ResolveListener {
        void onServiceResolved(NsdServiceInfo info);
        void onResolveFailed(NsdServiceInfo info, int errorCode);
    }

    public interface RegistrationListener {
        void onServiceRegistered(NsdServiceInfo info);
        void onRegistrationFailed(NsdServiceInfo info, int errorCode);
        void onServiceUnregistered(NsdServiceInfo info);
        void onUnregistrationFailed(NsdServiceInfo info, int errorCode);
    }

    public interface ServiceInfoCallback {
        void onServiceUpdated(NsdServiceInfo info);
        void onServiceLost();
        void onServiceInfoCallbackRegistrationFailed(int errorCode);
        void onServiceInfoCallbackUnregistered();
    }

    public void discoverServices(String type, int protocol, DiscoveryListener listener) {
        discoveryStarts++;
        discovery = listener;
    }
    public void stopServiceDiscovery(DiscoveryListener listener) {
        discoveryStops++;
        if (listener != discovery) throw new IllegalArgumentException("listener not registered");
    }
    public void failStopDiscovery(String type) {
        DiscoveryListener listener = discovery;
        discovery = null;
        listener.onStopDiscoveryFailed(type, 0);
    }
    public void resolveService(NsdServiceInfo info, ResolveListener listener) {
        throw new AssertionError("Unexpected legacy resolution on API 34");
    }
    public void registerService(NsdServiceInfo info, int protocol, RegistrationListener listener) {
        registrationStarts++;
        registration = listener;
    }
    public void unregisterService(RegistrationListener listener) {
        unregistrations++;
        if (listener != registration) throw new IllegalArgumentException("listener not registered");
        if (throwUnregistration) throw new IllegalStateException("Unregister failed");
    }
    public void failUnregistration() {
        RegistrationListener listener = registration;
        registration = null;
        listener.onUnregistrationFailed(null, 0);
    }
    public void completeUnregistration() {
        RegistrationListener listener = registration;
        registration = null;
        listener.onServiceUnregistered(null);
    }
    public void registerServiceInfoCallback(NsdServiceInfo info, Executor executor, ServiceInfoCallback callback) {
        infoCallback = callback;
    }
    public void unregisterServiceInfoCallback(ServiceInfoCallback callback) {
        if (callback != infoCallback) throw new AssertionError("Wrong service info callback");
        infoUnregistrations++;
        if (throwInfoUnregistration) throw new IllegalStateException("Unregister failed");
    }
}
