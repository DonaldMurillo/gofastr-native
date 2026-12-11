package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.PackageManager;
import android.hardware.usb.UsbConstants;
import android.hardware.usb.UsbDevice;
import android.hardware.usb.UsbDeviceConnection;
import android.hardware.usb.UsbEndpoint;
import android.hardware.usb.UsbInterface;
import android.hardware.usb.UsbManager;
import android.os.Build;
import android.os.Bundle;
import java.io.IOException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.UUID;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Native Android adapter for {@code gofastr.usb/v1} (adapter API 2).
 *
 * <p>Uses only {@link ExtensionHost} and standard Android SDK {@code android.hardware.usb.*}
 * APIs (API 24+). Capability discovery never prompts for USB permission and never reads raw
 * serial numbers or exposes system device paths.
 */
public final class GofastrUSB implements Extensions.ServiceFactory {
    private static final String PERMISSION_ACTION_SUFFIX = ".GOFASTR_USB_PERMISSION";

    private static final Set<String> REQUEST_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "operation", "filters", "deviceID", "sessionID", "interfaceIndex", "data", "maxBytes", "timeoutMillis"
    )));
    private static final Set<String> FILTER_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "vendorID", "productID", "deviceClass"
    )));

    private Activity boundActivity;
    private AndroidTransport transport;
    private USBPolicy policy;
    private Application.ActivityLifecycleCallbacks lifecycle;

    public GofastrUSB() {}

    @Override public Map<String, String> capabilities(ExtensionHost host) {
        return Collections.singletonMap(USBPolicy.CAPABILITY, isHostAvailable(host) ? "available" : "unavailable");
    }

    @Override public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        if (!isHostAvailable(host)) return Collections.emptyMap();
        return Collections.singletonMap(USBPolicy.CAPABILITY, USBPolicy.OPERATIONS);
    }

    @Override public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception {
        perform(host, request, false, result);
    }

    @Override public void perform(ExtensionHost host, JSONObject request, boolean admittedAction,
                                  Consumer<JSONObject> result) throws Exception {
        if (!isHostAvailable(host)) {
            result.accept(statusOutcome("unsupported", "USB host mode is unavailable on this device."));
            return;
        }
        USBPolicy.Request parsed;
        try {
            parsed = parseRequest(request);
        } catch (IllegalArgumentException | JSONException error) {
            result.accept(statusOutcome("failed", "The USB request is invalid."));
            return;
        }
        if (USBPolicy.OP_OPEN.equals(parsed.operation) && !admittedAction) {
            result.accept(statusOutcome("cancelled", "Use the USB open action again."));
            return;
        }
        bindHost(host);
        policy.perform(parsed, outcome -> result.accept(encodeOutcome(outcome)));
    }

    private static boolean isHostAvailable(ExtensionHost host) {
        if (host == null) return false;
        Activity activity = host.activity();
        if (activity == null) return false;
        PackageManager packages = activity.getPackageManager();
        if (packages == null || !packages.hasSystemFeature(PackageManager.FEATURE_USB_HOST)) {
            return false;
        }
        return activity.getSystemService(Context.USB_SERVICE) instanceof UsbManager;
    }

    private void bindHost(ExtensionHost host) {
        Activity activity = host.activity();
        if (boundActivity == activity && policy != null) return;
        disposeBound();
        UsbManager manager = (UsbManager) activity.getSystemService(Context.USB_SERVICE);
        AndroidTransport ownerTransport = new AndroidTransport(activity, host, manager);
        USBPolicy owner = new USBPolicy(ownerTransport);
        boundActivity = activity;
        transport = ownerTransport;
        policy = owner;
        lifecycle = new Application.ActivityLifecycleCallbacks() {
            @Override public void onActivityPaused(Activity current) {
                if (owns(current)) owner.onPause();
            }
            @Override public void onActivityStopped(Activity current) {
                if (owns(current)) owner.onStop();
            }
            @Override public void onActivityDestroyed(Activity current) {
                if (owns(current)) disposeBound();
            }
            @Override public void onActivityResumed(Activity current) {
                if (owns(current)) owner.onResume();
            }
            private boolean owns(Activity current) {
                return current == activity && transport == ownerTransport;
            }
            @Override public void onActivityCreated(Activity current, Bundle state) {}
            @Override public void onActivityStarted(Activity current) {}
            @Override public void onActivitySaveInstanceState(Activity current, Bundle state) {}
        };
        Application app = activity.getApplication();
        if (app != null) {
            app.registerActivityLifecycleCallbacks(lifecycle);
        }
    }

    void disposeBound() {
        Activity activity = boundActivity;
        Application.ActivityLifecycleCallbacks callbacks = lifecycle;
        USBPolicy activePolicy = policy;
        AndroidTransport activeTransport = transport;
        boundActivity = null;
        lifecycle = null;
        policy = null;
        transport = null;
        if (activePolicy != null) {
            activePolicy.dispose();
        }
        if (activeTransport != null) {
            activeTransport.cleanupReceivers();
        }
        if (activity != null && callbacks != null) {
            Application app = activity.getApplication();
            if (app != null) {
                app.unregisterActivityLifecycleCallbacks(callbacks);
            }
        }
    }

    private final class AndroidTransport implements USBPolicy.Transport {
        private final Activity activity;
        private final ExtensionHost host;
        private final UsbManager manager;
        private BroadcastReceiver detachReceiver;
        private BroadcastReceiver permissionReceiver;
        private PendingIntent permissionCallback;

        AndroidTransport(Activity activity, ExtensionHost host, UsbManager manager) {
            this.activity = activity;
            this.host = host;
            this.manager = manager;
        }

        @Override public boolean isAvailable() {
            return manager != null && isHostAvailable(host);
        }

        @Override public List<USBPolicy.DeviceInfo> listDevices() {
            HashMap<String, UsbDevice> devices = manager.getDeviceList();
            if (devices == null || devices.isEmpty()) return Collections.emptyList();
            List<String> keys = new ArrayList<>(devices.keySet());
            Collections.sort(keys);
            List<USBPolicy.DeviceInfo> out = new ArrayList<>(keys.size());
            for (String key : keys) {
                UsbDevice device = devices.get(key);
                if (device == null) continue;
                String productName = null;
                try {
                    productName = device.getProductName();
                } catch (RuntimeException ignored) {
                    // Product name is optional metadata.
                }
                out.add(new USBPolicy.DeviceInfo(
                    device.getDeviceName(),
                    device.getVendorId() & 0xFFFF,
                    device.getProductId() & 0xFFFF,
                    device.getDeviceClass() & 0xFF,
                    device.getInterfaceCount(),
                    manager.hasPermission(device),
                    productName
                ));
            }
            return out;
        }

        @Override public boolean hasPermission(String systemKey) {
            UsbDevice device = findDevice(systemKey);
            return device != null && manager.hasPermission(device);
        }

        @Override public void requestPermission(String systemKey, Consumer<Boolean> callback) {
            UsbDevice device = findDevice(systemKey);
            if (device == null) {
                callback.accept(false);
                return;
            }
            cancelPermissionRequest();
            String pkg = activity.getPackageName();
            String permission = pkg + PERMISSION_ACTION_SUFFIX;
            String action = permission + "." + UUID.randomUUID();
            BroadcastReceiver receiver = new BroadcastReceiver() {
                @Override public void onReceive(Context context, Intent intent) {
                    if (permissionReceiver != this || transport != AndroidTransport.this
                            || intent == null || !action.equals(intent.getAction())) return;
                    UsbDevice target = extractUsbDevice(intent);
                    if (target == null || !target.equals(device)) return;
                    cancelPermissionRequest();
                    boolean granted = false;
                    if (intent.getBooleanExtra(UsbManager.EXTRA_PERMISSION_GRANTED, false)) {
                        try {
                            UsbDevice current = findDevice(systemKey);
                            granted = device.equals(current) && manager.hasPermission(current);
                        } catch (RuntimeException ignored) {
                            // A grant must still be verifiable through the USB manager.
                        }
                    }
                    callback.accept(granted);
                }
            };

            Intent permissionIntent = new Intent(action).setPackage(pkg);
            int flags = PendingIntent.FLAG_ONE_SHOT;
            if (Build.VERSION.SDK_INT >= 31) {
                flags |= PendingIntent.FLAG_MUTABLE;
            }
            permissionCallback = PendingIntent.getBroadcast(activity, 0, permissionIntent, flags);
            permissionReceiver = receiver;
            try {
                IntentFilter filter = new IntentFilter(action);
                if (Build.VERSION.SDK_INT >= 33) {
                    activity.registerReceiver(receiver, filter, Context.RECEIVER_NOT_EXPORTED);
                } else {
                    if (activity.checkSelfPermission(permission) != PackageManager.PERMISSION_GRANTED) {
                        throw new SecurityException("USB permission callback requires a signature permission");
                    }
                    activity.registerReceiver(receiver, filter, permission, null);
                }
                manager.requestPermission(device, permissionCallback);
            } catch (RuntimeException error) {
                cancelPermissionRequest();
                throw error;
            }
        }

        @Override public void cancelPermissionRequest() {
            BroadcastReceiver receiver = permissionReceiver;
            PendingIntent pending = permissionCallback;
            permissionReceiver = null;
            permissionCallback = null;
            if (pending != null) pending.cancel();
            unregisterReceiver(receiver);
        }

        @Override public void setDetachMonitoring(boolean active) {
            if (active) {
                if (detachReceiver != null) return;
                USBPolicy owner = policy;
                BroadcastReceiver receiver = new BroadcastReceiver() {
                    @Override public void onReceive(Context context, Intent intent) {
                        if (detachReceiver != this || intent == null
                                || !UsbManager.ACTION_USB_DEVICE_DETACHED.equals(intent.getAction())) return;
                        UsbDevice detached = extractUsbDevice(intent);
                        if (detached != null) {
                            String key = detached.getDeviceName();
                            host.post(() -> {
                                if (transport == AndroidTransport.this) owner.onDeviceDetached(key);
                            });
                        }
                    }
                };
                IntentFilter filter = new IntentFilter(UsbManager.ACTION_USB_DEVICE_DETACHED);
                if (Build.VERSION.SDK_INT >= 33) {
                    activity.registerReceiver(receiver, filter, Context.RECEIVER_NOT_EXPORTED);
                } else {
                    // Android protects the system detach broadcast from third-party senders.
                    activity.registerReceiver(receiver, filter);
                }
                detachReceiver = receiver;
            } else {
                unregisterDetachReceiver();
            }
        }

        @Override public USBPolicy.ConnectionHandle openConnection(String systemKey, int interfaceIndex,
                                                                  USBPolicy.OpenCancellation cancellation) throws Exception {
            UsbDevice device = findDevice(systemKey);
            if (device == null) {
                throw new IOException("USB device is no longer attached");
            }
            if (!manager.hasPermission(device)) {
                throw new SecurityException("USB permission was denied");
            }
            if (interfaceIndex < 0 || interfaceIndex >= device.getInterfaceCount()) {
                throw new IllegalArgumentException("USB interface index out of range");
            }
            UsbInterface usbInterface = device.getInterface(interfaceIndex);
            UsbEndpoint bulkIn = null;
            UsbEndpoint bulkOut = null;
            for (int i = 0; i < usbInterface.getEndpointCount(); i++) {
                UsbEndpoint endpoint = usbInterface.getEndpoint(i);
                if (endpoint.getType() != UsbConstants.USB_ENDPOINT_XFER_BULK) continue;
                if (endpoint.getDirection() == UsbConstants.USB_DIR_IN && bulkIn == null) {
                    bulkIn = endpoint;
                } else if (endpoint.getDirection() == UsbConstants.USB_DIR_OUT && bulkOut == null) {
                    bulkOut = endpoint;
                }
            }
            if (bulkIn == null || bulkOut == null) {
                throw new IOException("USB interface lacks bulk IN/OUT endpoints");
            }
            USBPolicy.EndpointInfo info = new USBPolicy.EndpointInfo(bulkIn.getMaxPacketSize(), bulkOut.getMaxPacketSize());
            if (cancellation.isCancelled()) return null;
            UsbDeviceConnection connection = manager.openDevice(device);
            if (connection == null) {
                throw new IOException("Unable to open USB device connection");
            }
            boolean claimed = false;
            try {
                claimed = cancellation.claimIfActive(() -> connection.claimInterface(usbInterface, true));
                if (!claimed) {
                    if (cancellation.isCancelled()) return null;
                    throw new IOException("Unable to claim USB interface");
                }
                return new AndroidConnectionHandle(connection, usbInterface, bulkIn, bulkOut, info);
            } finally {
                if (!claimed) connection.close();
            }
        }

        @Override public void runBackground(Runnable work) {
            host.execute(work);
        }

        @Override public void runMain(Runnable work) {
            host.post(work);
        }

        @Override public void scheduleTimeout(Runnable work, long delayMillis) {
            host.postDelayed(work, delayMillis);
        }

        @Override public void cancelTimeout(Runnable work) {
            host.removeCallbacks(work);
        }

        void cleanupReceivers() {
            cancelPermissionRequest();
            unregisterDetachReceiver();
        }

        private UsbDevice findDevice(String systemKey) {
            HashMap<String, UsbDevice> devices = manager.getDeviceList();
            return devices == null ? null : devices.get(systemKey);
        }

        private void unregisterReceiver(BroadcastReceiver receiver) {
            if (receiver == null) return;
            try {
                activity.unregisterReceiver(receiver);
            } catch (IllegalArgumentException ignored) {
                // Already unregistered.
            }
        }

        private void unregisterDetachReceiver() {
            BroadcastReceiver receiver = detachReceiver;
            detachReceiver = null;
            unregisterReceiver(receiver);
        }
    }

    private static final class AndroidConnectionHandle implements USBPolicy.ConnectionHandle {
        private final UsbDeviceConnection connection;
        private final UsbInterface usbInterface;
        private final UsbEndpoint bulkIn;
        private final UsbEndpoint bulkOut;
        private final USBPolicy.EndpointInfo info;
        private volatile boolean closed;

        AndroidConnectionHandle(UsbDeviceConnection connection, UsbInterface usbInterface,
                                UsbEndpoint bulkIn, UsbEndpoint bulkOut, USBPolicy.EndpointInfo info) {
            this.connection = connection;
            this.usbInterface = usbInterface;
            this.bulkIn = bulkIn;
            this.bulkOut = bulkOut;
            this.info = info;
        }

        @Override public USBPolicy.EndpointInfo endpoints() {
            return info;
        }

        @Override public int bulkWrite(byte[] data, int timeoutMillis) {
            if (closed) return -1;
            return connection.bulkTransfer(bulkOut, data, data.length, timeoutMillis);
        }

        @Override public byte[] bulkRead(int maxBytes, int timeoutMillis) {
            if (closed) return null;
            byte[] buffer = new byte[maxBytes];
            int count = connection.bulkTransfer(bulkIn, buffer, maxBytes, timeoutMillis);
            if (count < 0) return null;
            return Arrays.copyOf(buffer, count);
        }

        @Override public synchronized void close() {
            if (closed) return;
            closed = true;
            try {
                connection.releaseInterface(usbInterface);
            } catch (RuntimeException ignored) {
                // Interface may already be released on detach.
            }
            try {
                connection.close();
            } catch (RuntimeException ignored) {
                // Connection may already be closed on detach.
            }
        }
    }

    @SuppressWarnings("deprecation")
    private static UsbDevice extractUsbDevice(Intent intent) {
        if (Build.VERSION.SDK_INT >= 33) {
            return intent.getParcelableExtra(UsbManager.EXTRA_DEVICE, UsbDevice.class);
        }
        Object device = intent.getParcelableExtra(UsbManager.EXTRA_DEVICE);
        return device instanceof UsbDevice ? (UsbDevice) device : null;
    }

    private static USBPolicy.Request parseRequest(JSONObject json) throws JSONException {
        if (json == null) throw new IllegalArgumentException("Missing request");
        Iterator<String> keys = json.keys();
        while (keys.hasNext()) {
            if (!REQUEST_KEYS.contains(keys.next())) {
                throw new IllegalArgumentException("Unknown request field");
            }
        }
        Object opValue = json.opt("operation");
        if (!(opValue instanceof String)) {
            throw new IllegalArgumentException("Missing operation");
        }
        String op = (String) opValue;
        switch (op) {
            case USBPolicy.OP_DISCOVER: {
                rejectPresent(json, "deviceID", "sessionID", "interfaceIndex", "data", "maxBytes", "timeoutMillis");
                JSONArray array = json.optJSONArray("filters");
                if (array == null || array.length() < 1 || array.length() > USBPolicy.MAX_FILTERS) {
                    throw new IllegalArgumentException("Invalid filters");
                }
                List<USBPolicy.Filter> filters = new ArrayList<>(array.length());
                for (int i = 0; i < array.length(); i++) {
                    JSONObject item = array.optJSONObject(i);
                    if (item == null) throw new IllegalArgumentException("Invalid filter item");
                    Iterator<String> fKeys = item.keys();
                    while (fKeys.hasNext()) {
                        if (!FILTER_KEYS.contains(fKeys.next())) {
                            throw new IllegalArgumentException("Unknown filter field");
                        }
                    }
                    int vendorID = optionalInt(item, "vendorID", 0);
                    int productID = optionalInt(item, "productID", 0);
                    int deviceClass = optionalInt(item, "deviceClass", 0);
                    filters.add(new USBPolicy.Filter(vendorID, productID, deviceClass));
                }
                return USBPolicy.Request.discover(filters);
            }
            case USBPolicy.OP_OPEN: {
                rejectPresent(json, "filters", "sessionID", "data", "maxBytes");
                String deviceID = requiredString(json, "deviceID");
                int interfaceIndex = optionalInt(json, "interfaceIndex", 0);
                int timeoutMillis = optionalInt(json, "timeoutMillis", 0);
                return USBPolicy.Request.open(deviceID, interfaceIndex, timeoutMillis);
            }
            case USBPolicy.OP_WRITE: {
                rejectPresent(json, "filters", "deviceID", "interfaceIndex", "maxBytes");
                String sessionID = requiredString(json, "sessionID");
                String encoded = requiredString(json, "data");
                byte[] data = USBPolicy.decodeBase64(encoded, USBPolicy.MAX_TRANSFER_BYTES);
                int timeoutMillis = requiredInt(json, "timeoutMillis");
                return USBPolicy.Request.write(sessionID, data, timeoutMillis);
            }
            case USBPolicy.OP_READ: {
                rejectPresent(json, "filters", "deviceID", "interfaceIndex", "data");
                String sessionID = requiredString(json, "sessionID");
                int maxBytes = requiredInt(json, "maxBytes");
                int timeoutMillis = requiredInt(json, "timeoutMillis");
                return USBPolicy.Request.read(sessionID, maxBytes, timeoutMillis);
            }
            case USBPolicy.OP_CLOSE: {
                rejectPresent(json, "filters", "deviceID", "interfaceIndex", "data", "maxBytes", "timeoutMillis");
                String sessionID = requiredString(json, "sessionID");
                return USBPolicy.Request.close(sessionID);
            }
            default:
                throw new IllegalArgumentException("Unknown operation");
        }
    }

    private static void rejectPresent(JSONObject json, String... keys) {
        for (String key : keys) {
            if (json.has(key) && !json.isNull(key)) {
                throw new IllegalArgumentException("Unexpected field " + key);
            }
        }
    }

    private static String requiredString(JSONObject json, String key) {
        Object value = json.opt(key);
        if (!(value instanceof String)) {
            throw new IllegalArgumentException("Missing string field " + key);
        }
        return (String) value;
    }

    private static int requiredInt(JSONObject json, String key) {
        Object value = json.opt(key);
        if (!(value instanceof Integer)) {
            throw new IllegalArgumentException("Missing integer field " + key);
        }
        return (Integer) value;
    }

    private static int optionalInt(JSONObject json, String key, int fallback) {
        if (!json.has(key) || json.isNull(key)) return fallback;
        Object value = json.opt(key);
        if (!(value instanceof Integer)) {
            throw new IllegalArgumentException("Invalid integer field " + key);
        }
        return (Integer) value;
    }

    private static JSONObject encodeOutcome(USBPolicy.Outcome outcome) {
        try {
            if (!"completed".equals(outcome.status)) {
                return statusOutcome(outcome.status, outcome.message);
            }
            JSONObject payload = new JSONObject();
            payload.put("operation", outcome.operation);
            switch (outcome.operation) {
                case USBPolicy.OP_DISCOVER: {
                    JSONArray devices = new JSONArray();
                    if (outcome.devices != null) {
                        for (USBPolicy.DeviceSummary dev : outcome.devices) {
                            JSONObject entry = new JSONObject()
                                .put("id", dev.id)
                                .put("vendorID", dev.vendorID)
                                .put("productID", dev.productID)
                                .put("deviceClass", dev.deviceClass)
                                .put("interfaceCount", dev.interfaceCount)
                                .put("hasPermission", dev.hasPermission);
                            if (dev.productName != null && !dev.productName.isEmpty()) {
                                entry.put("productName", dev.productName);
                            }
                            devices.put(entry);
                        }
                    }
                    payload.put("devices", devices);
                    break;
                }
                case USBPolicy.OP_OPEN:
                    payload.put("sessionID", outcome.sessionID);
                    payload.put("maxPacketSizeIn", outcome.maxPacketSizeIn);
                    payload.put("maxPacketSizeOut", outcome.maxPacketSizeOut);
                    break;
                case USBPolicy.OP_WRITE:
                    payload.put("bytesTransferred", outcome.bytesTransferred);
                    break;
                case USBPolicy.OP_READ:
                    payload.put("data", USBPolicy.encodeBase64(outcome.data));
                    break;
                case USBPolicy.OP_CLOSE:
                    payload.put("closed", outcome.closed);
                    break;
                default:
                    return statusOutcome("failed", "The USB operation returned an unexpected result.");
            }
            return new JSONObject().put("status", "completed").put("result", payload);
        } catch (JSONException error) {
            return statusOutcome("failed", "Unable to encode the USB operation result.");
        }
    }

    private static JSONObject statusOutcome(String status, String message) {
        JSONObject out = new JSONObject();
        try {
            out.put("status", status);
            if (message != null && !message.isEmpty()) {
                out.put("message", message);
            }
        } catch (JSONException ignored) {
            // Static string keys cannot fail.
        }
        return out;
    }
}
