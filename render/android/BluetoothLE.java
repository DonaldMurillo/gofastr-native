package dev.gofastr.nativeui;

import android.Manifest;
import android.app.AlertDialog;
import android.bluetooth.BluetoothAdapter;
import android.bluetooth.BluetoothDevice;
import android.bluetooth.BluetoothManager;
import android.bluetooth.le.BluetoothLeScanner;
import android.bluetooth.le.ScanCallback;
import android.bluetooth.le.ScanFilter;
import android.bluetooth.le.ScanRecord;
import android.bluetooth.le.ScanResult;
import android.bluetooth.le.ScanSettings;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.ParcelUuid;
import org.json.JSONArray;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.UUID;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.regex.Pattern;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/** One foreground BLE operation (scan or GATT). Lifecycle, permission, and platform callbacks run on main. */
final class BluetoothLE {
    static final String CAPABILITY = "bluetooth-le/v1";
    static final String GATT_CAPABILITY = "bluetooth-le-gatt/v1";
    static final String SCAN = "scan";
    static final String CONNECT = "connect";
    static final String DISCONNECT = "disconnect";
    static final String READ = "read";
    static final String WRITE = "write";
    static final String READ_NOTIFICATIONS = "read-notifications";
    static final Pattern UUID_TEXT = Pattern.compile("[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}");
    static final Pattern DEVICE_ID_TEXT = Pattern.compile("ble-[0-9a-f]{32}");
    static final Pattern SESSION_ID_TEXT = Pattern.compile("bles-[0-9a-f]{32}");
    private static final String PERMISSION = Manifest.permission.BLUETOOTH_SCAN;
    private static final int MAX_KNOWN_DEVICES = 64;
    // Do not reuse a permission code after cancellation or activity recreation.
    private static int nextPermissionCode = 0x4800;

    private final GofastrActivity host;
    private final BooleanSupplier foreground;
    private final Map<String, BluetoothDevice> knownDevices = new LinkedHashMap<String, BluetoothDevice>(16, 0.75f, true) {
        @Override protected boolean removeEldestEntry(Map.Entry<String, BluetoothDevice> eldest) {
            return size() > MAX_KNOWN_DEVICES;
        }
    };
    private final BluetoothLEGatt gatt;
    private ScanTask active;

    BluetoothLE(GofastrActivity host, BooleanSupplier foreground) {
        this.host = host;
        this.foreground = foreground;
        this.gatt = new BluetoothLEGatt(host, foreground, knownDevices::get);
    }

    static boolean available(GofastrActivity host) {
        return adapter(host) != null;
    }

    static List<String> operations() {
        return Arrays.asList(SCAN, CONNECT, DISCONNECT, READ, WRITE, READ_NOTIFICATIONS);
    }

    static int allocatePermissionCode() {
        if (nextPermissionCode > 0xffff) return 0;
        return nextPermissionCode++;
    }

    private static BluetoothAdapter adapter(GofastrActivity host) {
        if (!host.bluetoothLEEnabled() || Build.VERSION.SDK_INT < 31
                || !host.getPackageManager().hasSystemFeature(PackageManager.FEATURE_BLUETOOTH_LE)) return null;
        BluetoothManager manager = host.getSystemService(BluetoothManager.class);
        return manager == null ? null : manager.getAdapter();
    }

    void perform(JSONObject request, Object owner, Consumer<JSONObject> callback) {
        BluetoothAdapter adapter = adapter(host);
        if (adapter == null) {
            callback.accept(Services.outcome("unsupported", "Bluetooth LE is unavailable on this build or device."));
            return;
        }
        if (owner == null || !foreground.getAsBoolean()) {
            callback.accept(cancelled());
            return;
        }
        if (active != null || gatt.busy()) {
            callback.accept(Services.outcome("failed", "A Bluetooth operation is already running."));
            return;
        }
        Object operation = request == null ? null : request.opt("operation");
        if (SCAN.equals(operation)) {
            try {
                active = new ScanTask(request, adapter, owner, callback);
            } catch (IllegalArgumentException error) {
                callback.accept(Services.outcome("failed", "The Bluetooth scan filters or limits are invalid."));
                return;
            }
            advance(active, true);
            return;
        }
        if (BluetoothLEGatt.handles(operation)) {
            gatt.perform(request, adapter, owner, callback);
            return;
        }
        callback.accept(Services.outcome("failed", "The Bluetooth operation or parameters are invalid."));
    }

    private boolean authorized() {
        return host.checkSelfPermission(PERMISSION) == PackageManager.PERMISSION_GRANTED;
    }

    private void advance(ScanTask task, boolean mayPrompt) {
        try {
            if (!task.adapter.isEnabled()) {
                finish(task, unavailable());
            } else if (authorized()) {
                start(task);
            } else if (!mayPrompt) {
                finish(task, denied());
            } else {
                int code = allocatePermissionCode();
                if (code == 0) {
                    finish(task, Services.outcome("failed", "Android cannot open another Bluetooth permission request."));
                    return;
                }
                task.permissionCode = code;
                host.requestPermissions(new String[]{PERMISSION}, task.permissionCode);
            }
        } catch (SecurityException error) {
            finish(task, denied());
        } catch (RuntimeException | GeneralSecurityException error) {
            providerFailed(task);
        }
    }

    void permissionsResult(int code, int[] grants) {
        ScanTask task = active;
        if (task != null && code != 0 && task.permissionCode == code) {
            task.permissionCode = 0;
            if (grants.length == 0) finish(task, cancelled());
            else if (grants.length != 1 || grants[0] != PackageManager.PERMISSION_GRANTED) finish(task, denied());
            else if (foreground.getAsBoolean()) advance(task, false);
            return;
        }
        gatt.permissionsResult(code, grants);
    }

    void resume() {
        ScanTask task = active;
        if (task != null && task.permissionCode == 0 && task.listener == null) advance(task, false);
        gatt.resume();
    }

    void pause() {
        // Android's permission dialog can pause the activity. Scanning and GATT
        // operations can only begin after the decision and return to the foreground.
        if (active != null && active.permissionCode == 0) cancel();
        gatt.pause();
    }

    void closeSessions() {
        gatt.closeAllSessions();
    }

    void ownerLost(Object owner) {
        if (active != null && active.owner == owner) finish(active, cancelled());
        gatt.ownerLost(owner);
    }

    boolean cancel() {
        boolean cancelledScan = false;
        if (active != null) {
            finish(active, cancelled());
            cancelledScan = true;
        }
        return gatt.cancel() || cancelledScan;
    }

    void dispose() {
        if (active != null) release(active);
        gatt.dispose();
        knownDevices.clear();
    }

    private void start(ScanTask task) throws GeneralSecurityException {
        BluetoothLeScanner scanner = task.adapter.getBluetoothLeScanner();
        if (scanner == null) {
            finish(task, unavailable());
            return;
        }
        task.idMac = Mac.getInstance("HmacSHA256");
        task.idMac.init(SessionKey.KEY);
        List<ScanFilter> filters = new ArrayList<>();
        for (ParcelUuid uuid : task.uuids) filters.add(new ScanFilter.Builder().setServiceUuid(uuid).build());
        ScanSettings settings = new ScanSettings.Builder().setScanMode(ScanSettings.SCAN_MODE_LOW_LATENCY).build();
        task.scanner = scanner;
        task.listener = new ScanCallback() {
            @Override public void onScanResult(int callbackType, ScanResult result) { observe(task, result); }
            @Override public void onScanFailed(int errorCode) { providerFailed(task); }
        };
        task.deadline = () -> complete(task);
        host.main.postDelayed(task.deadline, task.durationMillis);
        scanner.startScan(filters, settings, task.listener);
        if (active != task) return;
        task.dialog = new AlertDialog.Builder(host)
                .setMessage("Scanning for Bluetooth accessories…")
                .setNegativeButton("Cancel scan", (dialog, which) -> finish(task, cancelled()))
                .create();
        task.dialog.setOnCancelListener(dialog -> finish(task, cancelled()));
        task.dialog.show();
    }

    private void observe(ScanTask task, ScanResult result) {
        if (active != task || result == null) return;
        ScanRecord record = result.getScanRecord();
        List<ParcelUuid> advertised = record == null ? null : record.getServiceUuids();
        if (advertised == null) return;
        JSONArray matched = new JSONArray();
        for (ParcelUuid uuid : task.uuids) if (advertised.contains(uuid)) matched.put(uuid.toString());
        int rssi = result.getRssi();
        if (matched.length() == 0 || rssi < -127 || rssi > 126) return;
        BluetoothDevice device = result.getDevice();
        String address = device == null ? null : device.getAddress();
        if (address == null || address.isEmpty()) return;
        String id = opaqueID(task.idMac, address);
        knownDevices.put(id, device);
        task.devices.put(id, JSON.object("id", id, "serviceUUIDs", matched, "rssi", rssi));
        if (task.devices.size() == task.maxResults) complete(task);
    }

    private void complete(ScanTask task) {
        if (active != task) return;
        JSONArray devices = new JSONArray(task.devices.values());
        finish(task, checkedOutcome(task, JSON.object("status", "completed", "bluetoothLE", JSON.object("devices", devices))));
    }

    private void providerFailed(ScanTask task) {
        if (active != task) return;
        finish(task, checkedOutcome(task, Services.outcome("failed", "The Bluetooth scan failed.")));
    }

    private JSONObject checkedOutcome(ScanTask task, JSONObject outcome) {
        try {
            if (!authorized()) return denied();
            if (!task.adapter.isEnabled() || task.adapter.getBluetoothLeScanner() == null) return unavailable();
            return outcome;
        } catch (SecurityException error) {
            return denied();
        } catch (RuntimeException error) {
            return unavailable();
        }
    }

    private void finish(ScanTask task, JSONObject outcome) {
        if (active != task) return;
        release(task);
        task.callback.accept(outcome);
    }

    private void release(ScanTask task) {
        active = null;
        if (task.deadline != null) host.main.removeCallbacks(task.deadline);
        if (task.scanner != null) {
            try { task.scanner.stopScan(task.listener); }
            catch (RuntimeException ignored) { /* The radio or permission may have gone away. */ }
        }
        task.devices.clear();
        if (task.dialog != null) task.dialog.dismiss();
    }

    static JSONObject cancelled() { return Services.outcome("cancelled", "Bluetooth operation cancelled."); }
    static JSONObject denied() { return Services.outcome("denied", "Nearby devices permission was denied."); }
    static JSONObject unavailable() { return Services.outcome("failed", "Bluetooth is off or its radio is unavailable."); }

    private static String opaqueID(Mac mac, String address) {
        byte[] digest = mac.doFinal(address.getBytes(StandardCharsets.US_ASCII));
        StringBuilder id = new StringBuilder("ble-");
        for (int i = 0; i < 16; i++) {
            id.append(Character.forDigit((digest[i] >> 4) & 15, 16));
            id.append(Character.forDigit(digest[i] & 15, 16));
        }
        return id.toString();
    }

    private static final class SessionKey {
        static final SecretKeySpec KEY = create();

        private static SecretKeySpec create() {
            byte[] bytes = new byte[32];
            new SecureRandom().nextBytes(bytes);
            return new SecretKeySpec(bytes, "HmacSHA256");
        }
    }

    private static final class ScanTask {
        final BluetoothAdapter adapter;
        final Object owner;
        final Consumer<JSONObject> callback;
        final List<ParcelUuid> uuids = new ArrayList<>();
        final Map<String, JSONObject> devices = new LinkedHashMap<>();
        final int durationMillis, maxResults;
        int permissionCode;
        Mac idMac;
        BluetoothLeScanner scanner;
        ScanCallback listener;
        AlertDialog dialog;
        Runnable deadline;

        ScanTask(JSONObject request, BluetoothAdapter adapter, Object owner, Consumer<JSONObject> callback) {
            this.adapter = adapter;
            this.owner = owner;
            this.callback = callback;
            durationMillis = boundedInt(request, "durationMillis", 15000);
            maxResults = boundedInt(request, "maxResults", 32);
            JSONArray services = request.optJSONArray("serviceUUIDs");
            if (!SCAN.equals(request.opt("operation")) || services == null || services.length() < 1 || services.length() > 8)
                throw new IllegalArgumentException("Invalid Bluetooth scan operation or filters");
            for (int i = 0; i < services.length(); i++) {
                Object value = services.opt(i);
                if (!(value instanceof String) || !UUID_TEXT.matcher((String) value).matches())
                    throw new IllegalArgumentException("Invalid Bluetooth service UUID");
                ParcelUuid uuid = new ParcelUuid(UUID.fromString((String) value));
                if (uuids.contains(uuid)) throw new IllegalArgumentException("Duplicate Bluetooth service UUID");
                uuids.add(uuid);
            }
        }

        private static int boundedInt(JSONObject request, String key, int max) {
            Object value = request.opt(key);
            if (!(value instanceof Integer) || (int) value < 1 || (int) value > max)
                throw new IllegalArgumentException("Invalid Bluetooth scan limit");
            return (int) value;
        }
    }
}
