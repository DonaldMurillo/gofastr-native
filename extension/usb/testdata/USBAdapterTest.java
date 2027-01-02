package dev.gofastr.nativeui;

import java.io.InputStream;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.function.Consumer;

/** Runs the Android adapter and extension dispatch with controlled platform callbacks. */
public final class USBAdapterTest {
    public static void main(String[] args) throws Exception {
        for (String scenario : args) {
            switch (scenario) {
                case "stalePermission": stalePermission(); break;
                case "deviceExtra": deviceExtra(); break;
                case "verifiedGrant": verifiedGrant(); break;
                case "receiverProtection": receiverProtection(); break;
                case "pendingIntentCleanup": pendingIntentCleanup(); break;
                case "detachRebind": detachRebind(); break;
                case "pauseDuringOpen": pauseDuringOpen(); break;
                case "grantWaitsForOwner": grantWaitsForOwner(); break;
                case "staleAdmission": staleAdmission(false); break;
                case "staleAdmissionWithGrant": staleAdmission(true); break;
                default: throw new AssertionError(scenario);
            }
        }
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static void stalePermission() throws Exception {
        Host host = new Host();
        JSONObject open = discoverOpen(host);
        List<JSONObject> first = new ArrayList<>();
        host.run(open, true, first::add);
        PendingIntent old = host.usb.pending;
        host.timeout();
        status(first, "failed");

        List<JSONObject> second = new ArrayList<>();
        host.run(open, true, second::add);
        host.receive(old.intent, host.usb.device, false);
        host.drain();
        check(second.isEmpty(), "reply from the timed-out request settled the new open");
        host.usb.permitted = true;
        host.receive(host.usb.pending.intent, host.usb.device, true);
        host.drain();
        status(second, "completed");
    }

    private static void deviceExtra() throws Exception {
        Host host = new Host();
        List<JSONObject> results = new ArrayList<>();
        host.run(discoverOpen(host), true, results::add);
        Intent request = host.usb.pending.intent;
        host.usb.permitted = true;
        host.receive(request, new UsbDevice("other"), true);
        host.receive(request, null, true);
        host.drain();
        check(results.isEmpty() && host.usb.opens == 0, "accepted a reply without the requested device");
        host.receive(request, host.usb.device, true);
        host.drain();
        status(results, "completed");
    }

    private static void verifiedGrant() throws Exception {
        Host host = new Host();
        List<JSONObject> results = new ArrayList<>();
        host.run(discoverOpen(host), true, results::add);
        Intent request = host.usb.pending.intent;
        host.receive(request, host.usb.device, true);
        host.drain();
        status(results, "denied");
        check(host.usb.opens == 0, "opened without an Android grant");
    }

    private static void receiverProtection() throws Exception {
        for (int api : new int[]{24, 31, 32, 33, 34}) {
            Build.VERSION.SDK_INT = api;
            Host host = new Host();
            host.run(discoverOpen(host), true, ignored -> {});
            PendingIntent pending = host.usb.pending;
            Context.Registration receiver = host.receivers.get(pending.intent.action);
            check(api >= 33 ? receiver.flags == Context.RECEIVER_NOT_EXPORTED
                    : (host.getPackageName() + ".GOFASTR_USB_PERMISSION").equals(receiver.permission),
                "permission receiver lacks sender protection on API " + api);
            check(host.getPackageName().equals(pending.intent.pkg), "permission callback is not package scoped");
            check((pending.flags & PendingIntent.FLAG_ONE_SHOT) != 0, "permission callback is reusable");
            if (api >= 31) {
                check((pending.flags & PendingIntent.FLAG_MUTABLE) != 0, "Android cannot attach the permission result");
            }
        }
        Build.VERSION.SDK_INT = 32;
        Host host = new Host();
        JSONObject open = discoverOpen(host);
        host.selfPermission = PackageManager.PERMISSION_DENIED;
        List<JSONObject> results = new ArrayList<>();
        host.run(open, true, results::add);
        status(results, "denied");
        check(host.usb.pending == null && host.receivers.isEmpty(), "registered a receiver without the signature permission");
    }

    private static void pendingIntentCleanup() throws Exception {
        for (String event : new String[]{"timeout", "decision", "stop", "detach", "destroy", "requestError"}) {
            Host host = new Host();
            List<JSONObject> results = new ArrayList<>();
            JSONObject open = discoverOpen(host);
            host.usb.requestError = event.equals("requestError");
            host.run(open, true, results::add);
            PendingIntent pending = host.usb.pending;
            switch (event) {
                case "timeout": host.timeout(); break;
                case "decision": host.receive(pending.intent, host.usb.device, false); break;
                case "stop": host.app.callbacks.onActivityStopped(host); break;
                case "detach": host.receive(new Intent(UsbManager.ACTION_USB_DEVICE_DETACHED), host.usb.device, false); break;
                case "destroy": host.app.callbacks.onActivityDestroyed(host); break;
                case "requestError": break;
                default: throw new AssertionError(event);
            }
            host.drain();
            check(results.size() == 1, event + " did not settle once");
            check(pending.cancelled && !host.receivers.containsKey(pending.intent.action),
                event + " left the permission callback active");
        }
    }

    private static void detachRebind() throws Exception {
        Host old = new Host();
        old.run(discoverOpen(old), true, ignored -> {});
        Intent detach = new Intent(UsbManager.ACTION_USB_DEVICE_DETACHED);
        old.receive(detach, old.usb.device, false);
        check(!old.posted.isEmpty(), "expected queued detach delivery");

        Host current = new Host();
        List<JSONObject> results = new ArrayList<>();
        current.run(discoverOpen(current), true, results::add);
        old.drain();
        check(results.isEmpty(), "detach from the old Activity cancelled the replacement open");
        current.usb.permitted = true;
        current.receive(current.usb.pending.intent, current.usb.device, true);
        current.drain();
        status(results, "completed");
    }

    private static void staleAdmission(boolean permitted) throws Exception {
        Host host = new Host();
        host.usb.permitted = permitted;
        JSONObject open = discoverOpen(host);
        host.current.deferredResponse = open;
        host.current.deferredReply = new JSONObject();
        host.applyDeferred(host.current);
        host.drain();
        check(host.usb.pending == null && host.usb.opens == 0, "deferred action prompted for permission or opened a device");
        status(host.deferredResults, "cancelled");

        List<JSONObject> fresh = new ArrayList<>();
        host.run(open, true, fresh::add);
        if (!permitted) {
            host.usb.permitted = true;
            host.receive(host.usb.pending.intent, host.usb.device, true);
        }
        host.drain();
        status(fresh, "completed");
    }

    private static void pauseDuringOpen() throws Exception {
        Host host = new Host();
        host.usb.permitted = true;
        CountDownLatch entering = new CountDownLatch(1);
        CountDownLatch release = new CountDownLatch(1);
        host.usb.beforeOpenReturns = () -> {
            entering.countDown();
            try {
                check(release.await(3, TimeUnit.SECONDS), "open was never released");
            } catch (InterruptedException error) {
                throw new AssertionError(error);
            }
        };
        List<JSONObject> results = new ArrayList<>();
        JSONObject open = discoverOpen(host);
        host.background = work -> {
            host.worker = new Thread(work);
            host.worker.start();
        };
        host.run(open, true, results::add);
        try {
            check(entering.await(3, TimeUnit.SECONDS), "worker did not reach openDevice");
            host.app.callbacks.onActivityPaused(host);
            status(results, "cancelled");
        } finally {
            release.countDown();
            host.worker.join(3000);
        }
        check(!host.worker.isAlive(), "open worker did not finish");
        host.drain();
        status(results, "cancelled");
        check(host.usb.connection.claims == 0, "worker claimed the interface after pause");
        check(host.usb.connection.closes == 1, "the late device handle was not closed");
    }

    private static void grantWaitsForOwner() throws Exception {
        Host owner = new Host();
        List<JSONObject> results = new ArrayList<>();
        owner.run(discoverOpen(owner), true, results::add);
        Application.ActivityLifecycleCallbacks callbacks = owner.app.callbacks;
        callbacks.onActivityPaused(owner);
        owner.usb.permitted = true;
        owner.receive(owner.usb.pending.intent, owner.usb.device, true);
        owner.drain();
        callbacks.onActivityResumed(new Activity());
        check(results.isEmpty() && owner.usb.opens == 0, "grant opened before the owner resumed");
        callbacks.onActivityResumed(owner);
        owner.drain();
        status(results, "completed");
    }

    private static JSONObject discoverOpen(Host host) throws Exception {
        List<JSONObject> results = new ArrayList<>();
        host.run(request(JSON.object("operation", "discover", "filters",
            new JSONArray().put(JSON.object("vendorID", 1)))), false, results::add);
        status(results, "completed");
        JSONObject payload = new JSONObject(results.get(0).optString("extension"));
        String id = payload.optJSONArray("devices").optJSONObject(0).optString("id");
        return request(JSON.object("operation", "open", "deviceID", id));
    }

    private static JSONObject request(JSONObject payload) {
        return JSON.object("extension", JSON.object("name", USBPolicy.CAPABILITY, "payload", payload.toString()));
    }

    private static void status(List<JSONObject> results, String expected) {
        List<String> statuses = new ArrayList<>();
        for (JSONObject result : results) statuses.add(result.optString("status"));
        check(statuses.equals(Collections.singletonList(expected)),
            "expected one " + expected + " result, got " + statuses);
    }

    private static final class Host extends Activity implements ExtensionHost {
        final Host host = this;
        final Frame current = new Frame();
        final ArrayDeque<Runnable> posted = new ArrayDeque<>();
        final List<JSONObject> deferredResults = new ArrayList<>();
        final long foregroundGeneration = 2;
        boolean foreground = true;
        boolean disposed;
        final Frame owner = current;
        Extensions.ForegroundAction extensionAction;
        Extensions.ServiceFactory activeExtension;
        boolean isFinishing() { throw new AssertionError("USB must not request watch authority"); }
        Extensions.ForegroundScope foregroundExtensionScope(Object owner) {
            throw new AssertionError("USB must use foreground admission, not a screen scope");
        }
        Consumer<JSONObject> result;
        Runnable delayed;
        Consumer<Runnable> background = Runnable::run;
        Thread worker;

        static { Extensions.install(USBPolicy.CAPABILITY, new GofastrUSB()); }

        static final class Frame { JSONObject deferredResponse, deferredReply; }

        // Deferred activity dispatch
        void apply(Frame f, JSONObject request, JSONObject reply, long actionGeneration,
                   long generation, boolean brightnessResult, Object scope, Object clipboardOwner,
                   long orientationLease, boolean orientationReceipt) {
            // Activity action admission
            run(request, admittedAction, deferredResults::add);
        }

        void run(JSONObject request, boolean admittedAction, Consumer<JSONObject> callback) {
            result = callback;
            try {
                // Extension service dispatch
            } catch (Exception error) {
                failed(error);
            }
        }

        static JSONObject outcome(String status, String message) {
            return JSON.object("status", status, "message", message);
        }
        static String plainMessage(String message) { return message; }
        Consumer<JSONObject> taskCallback(Consumer<JSONObject> callback) { return callback; }
        void finish(JSONObject outcome) { activeExtension = null; result.accept(outcome); }
        void failed(Exception error) { throw new AssertionError(error); }
        void drain() { while (!posted.isEmpty()) posted.remove().run(); }
        void timeout() { delayed.run(); drain(); }

        @Override public Activity activity() { return this; }
        @Override public void execute(Runnable work) { background.accept(work); }
        @Override public void post(Runnable work) { posted.add(work); }
        @Override public void postDelayed(Runnable work, long delay) { delayed = work; }
        @Override public void removeCallbacks(Runnable work) { if (delayed == work) delayed = null; }
        @Override public void choose(Intent intent, Consumer<Uri> picked) { throw new AssertionError(); }
        @Override public void capturePhoto(Consumer<Uri> captured) { throw new AssertionError(); }
        @Override public void releaseCapture() { throw new AssertionError(); }
        @Override public boolean canUseCamera() { return false; }
        @Override public boolean canUseMicrophone() { return false; }
        @Override public void requestExtensionPermissions(String[] names, Consumer<Map<String, Boolean>> done) { throw new AssertionError(); }
        @Override public byte[] readBounded(InputStream input, int maxBytes) { throw new AssertionError(); }
        @Override public JSONObject document(String name, String type, byte[] bytes) { throw new AssertionError(); }
        @Override public int dp(int value) { return value; }
        @Override public boolean dark() { return false; }
        @Override public int ink() { return 0; }
        @Override public int muted() { return 0; }
        @Override public int background() { return 0; }
        @Override public int accent() { return 0; }
        @Override public TextView text(String text, int sizeSp) { throw new AssertionError(); }
        @Override public void identifyView(View view, String id) { throw new AssertionError(); }
    }
}

class Context {
    static final String USB_SERVICE = "usb";
    static final int RECEIVER_NOT_EXPORTED = 4;
    static final class Registration {
        final BroadcastReceiver receiver;
        final String permission;
        final int flags;
        Registration(BroadcastReceiver receiver, String permission, int flags) {
            this.receiver = receiver;
            this.permission = permission;
            this.flags = flags;
        }
    }
    final Map<String, Registration> receivers = new HashMap<>();
    int selfPermission = PackageManager.PERMISSION_GRANTED;
    String getPackageName() { return "dev.gofastr.usbtest"; }
    int checkSelfPermission(String permission) { return selfPermission; }
    void registerReceiver(BroadcastReceiver receiver, IntentFilter filter) {
        receivers.put(filter.action, new Registration(receiver, null, 0));
    }
    void registerReceiver(BroadcastReceiver receiver, IntentFilter filter, int flags) {
        receivers.put(filter.action, new Registration(receiver, null, flags));
    }
    void registerReceiver(BroadcastReceiver receiver, IntentFilter filter, String permission, Object handler) {
        receivers.put(filter.action, new Registration(receiver, permission, 0));
    }
    void unregisterReceiver(BroadcastReceiver receiver) {
        receivers.values().removeIf(registration -> registration.receiver == receiver);
    }
    void receive(Intent base, UsbDevice device, boolean granted) {
        Registration registration = receivers.get(base.action);
        if (registration != null) {
            Intent reply = new Intent(base.action).setPackage(base.pkg);
            reply.device = device;
            reply.granted = granted;
            registration.receiver.onReceive(this, reply);
        }
    }
}

class Activity extends Context {
    final UsbManager usb = new UsbManager();
    final Application app = new Application();
    PackageManager getPackageManager() { return new PackageManager(); }
    Object getSystemService(String name) { return usb; }
    Application getApplication() { return app; }
}
class Application {
    interface ActivityLifecycleCallbacks {
        void onActivityCreated(Activity activity, Bundle state);
        void onActivityStarted(Activity activity);
        void onActivityResumed(Activity activity);
        void onActivityPaused(Activity activity);
        void onActivityStopped(Activity activity);
        void onActivitySaveInstanceState(Activity activity, Bundle state);
        void onActivityDestroyed(Activity activity);
    }
    ActivityLifecycleCallbacks callbacks;
    void registerActivityLifecycleCallbacks(ActivityLifecycleCallbacks callbacks) { this.callbacks = callbacks; }
    void unregisterActivityLifecycleCallbacks(ActivityLifecycleCallbacks callbacks) { this.callbacks = null; }
}
class PackageManager {
    static final String FEATURE_USB_HOST = "android.hardware.usb.host";
    static final int PERMISSION_GRANTED = 0, PERMISSION_DENIED = -1;
    boolean hasSystemFeature(String name) { return FEATURE_USB_HOST.equals(name); }
}
class Build { static class VERSION { static int SDK_INT = 34; } }
class Bundle {}
class View {}
class TextView extends View {}
class Uri {}
class WindowBrightness { static final long INELIGIBLE = -1; }
class ScreenOrientation { static final long INELIGIBLE = -1; }

abstract class BroadcastReceiver { public abstract void onReceive(Context context, Intent intent); }
class IntentFilter {
    final String action;
    IntentFilter(String action) { this.action = action; }
}
class Intent {
    final String action;
    String pkg;
    UsbDevice device;
    boolean granted;
    Intent(String action) { this.action = action; }
    Intent setPackage(String pkg) { this.pkg = pkg; return this; }
    String getAction() { return action; }
    UsbDevice getParcelableExtra(String key) { return UsbManager.EXTRA_DEVICE.equals(key) ? device : null; }
    <T> T getParcelableExtra(String key, Class<T> type) { return type.cast(getParcelableExtra(key)); }
    boolean getBooleanExtra(String key, boolean fallback) {
        return UsbManager.EXTRA_PERMISSION_GRANTED.equals(key) ? granted : fallback;
    }
}
class PendingIntent {
    static final int FLAG_UPDATE_CURRENT = 1, FLAG_MUTABLE = 2, FLAG_ONE_SHOT = 4;
    final Intent intent;
    final int flags;
    boolean cancelled;
    PendingIntent(Intent intent, int flags) { this.intent = intent; this.flags = flags; }
    static PendingIntent getBroadcast(Context context, int requestCode, Intent intent, int flags) {
        return new PendingIntent(intent, flags);
    }
    void cancel() { cancelled = true; }
}

class UsbManager {
    static final String ACTION_USB_DEVICE_DETACHED = "android.hardware.usb.action.USB_DEVICE_DETACHED";
    static final String EXTRA_DEVICE = "device", EXTRA_PERMISSION_GRANTED = "granted";
    final UsbDevice device = new UsbDevice("accessory");
    PendingIntent pending;
    boolean permitted, requestError;
    int opens;
    Runnable beforeOpenReturns = () -> {};
    UsbDeviceConnection connection;
    HashMap<String, UsbDevice> getDeviceList() {
        return new HashMap<>(Collections.singletonMap(device.getDeviceName(), device));
    }
    boolean hasPermission(UsbDevice device) { return permitted; }
    void requestPermission(UsbDevice device, PendingIntent request) {
        pending = request;
        if (requestError) throw new IllegalStateException("request failed");
    }
    UsbDeviceConnection openDevice(UsbDevice device) {
        opens++;
        connection = new UsbDeviceConnection();
        beforeOpenReturns.run();
        return connection;
    }
}
class UsbDevice {
    final String name;
    UsbDevice(String name) { this.name = name; }
    String getDeviceName() { return name; }
    int getVendorId() { return 1; }
    int getProductId() { return 2; }
    int getDeviceClass() { return 0; }
    int getInterfaceCount() { return 1; }
    String getProductName() { return "Accessory"; }
    UsbInterface getInterface(int index) { return new UsbInterface(); }
    @Override public boolean equals(Object other) { return other instanceof UsbDevice && name.equals(((UsbDevice) other).name); }
    @Override public int hashCode() { return name.hashCode(); }
}
class UsbConstants {
    static final int USB_ENDPOINT_XFER_BULK = 2, USB_DIR_OUT = 0, USB_DIR_IN = 0x80;
}
class UsbInterface {
    int getEndpointCount() { return 2; }
    UsbEndpoint getEndpoint(int index) {
        return new UsbEndpoint(index == 0 ? UsbConstants.USB_DIR_IN : UsbConstants.USB_DIR_OUT);
    }
}
class UsbEndpoint {
    final int direction;
    UsbEndpoint(int direction) { this.direction = direction; }
    int getType() { return UsbConstants.USB_ENDPOINT_XFER_BULK; }
    int getDirection() { return direction; }
    int getMaxPacketSize() { return 64; }
}
class UsbDeviceConnection {
    int claims, closes;
    boolean claimInterface(UsbInterface usbInterface, boolean force) { claims++; return true; }
    void releaseInterface(UsbInterface usbInterface) {}
    void close() { closes++; }
    int bulkTransfer(UsbEndpoint endpoint, byte[] data, int length, int timeout) { return length; }
}

class JSONException extends RuntimeException {}
class JSONObject {
    // Dispatch round-trips payloads through strings. Keep object contents for the fixture.
    static final Map<String, JSONObject> encoded = new HashMap<>();
    final Map<String, Object> values = new HashMap<>();
    JSONObject() {}
    JSONObject(String key) { values.putAll(encoded.get(key).values); }
    boolean has(String key) { return values.containsKey(key); }
    boolean isNull(String key) { return opt(key) == null; }
    Object opt(String key) { return values.get(key); }
    Iterator<String> keys() { return values.keySet().iterator(); }
    String optString(String key) { return optString(key, ""); }
    String optString(String key, String fallback) { return has(key) ? opt(key).toString() : fallback; }
    JSONArray optJSONArray(String key) { return (JSONArray) opt(key); }
    JSONObject optJSONObject(String key) { return (JSONObject) opt(key); }
    JSONObject getJSONObject(String key) { return optJSONObject(key); }
    JSONObject put(String key, Object value) { values.put(key, value); return this; }
    @Override public String toString() {
        String key = Integer.toString(encoded.size());
        encoded.put(key, this);
        return key;
    }
}
class JSONArray extends ArrayList<Object> {
    int length() { return size(); }
    JSONObject optJSONObject(int index) { return (JSONObject) get(index); }
    JSONArray put(Object value) { add(value); return this; }
}
class JSON {
    static JSONObject object(Object... pairs) {
        JSONObject result = new JSONObject();
        for (int i = 0; i < pairs.length; i += 2) result.put((String) pairs[i], pairs[i + 1]);
        return result;
    }
}
class GofastrActivity {
    static void put(JSONObject object, String key, Object value) { object.put(key, value); }
}
