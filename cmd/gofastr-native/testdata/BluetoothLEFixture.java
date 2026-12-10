public class BluetoothLEFixture {
    private static final String SERVICE = "0000180d-0000-1000-8000-00805f9b34fb";
    private static final String SECOND = "0000180f-0000-1000-8000-00805f9b34fb";
    private static final String OTHER = "00001812-0000-1000-8000-00805f9b34fb";
    private static final String ADDRESS = "A1:B2:C3:D4:E5:F6";
    private static final int GRANTED = PackageManager.PERMISSION_GRANTED;
    private final GofastrActivity host = new GofastrActivity();
    private final BluetoothLE scan = new BluetoothLE(host, () -> host.foreground);
    private final List<JSONObject> outcomes = new ArrayList<>();
    private final Object owner = new Object();

    public static void main(String[] args) {
        new BluetoothLEFixture().capabilityAndBounds();
        new BluetoothLEFixture().discovery();
        new BluetoothLEFixture().permission();
        new BluetoothLEFixture().cancellation();
    }

    private void capabilityAndBounds() {
        host.enabled = false;
        require(!BluetoothLE.available(host), "disabled build advertised discovery");
        scan.perform(request(2), owner, outcomes::add);
        expect("unsupported");
        host.enabled = true;
        Build.VERSION.SDK_INT = 30;
        require(!BluetoothLE.available(host), "API 30 advertised discovery");
        Build.VERSION.SDK_INT = 31;
        host.manager = null;
        require(!BluetoothLE.available(host), "missing adapter advertised discovery");
        host.manager = new BluetoothManager();
        host.packages.ble = false;
        require(!BluetoothLE.available(host), "missing LE feature advertised discovery");
        host.packages.ble = true;
        host.adapter().enabled = false;
        require(BluetoothLE.available(host) && host.permissionChecks == 0, "discovery checked permission or required the radio");
        scan.perform(request(2), owner, outcomes::add);
        require(expect("failed").opt("message").toString().contains("radio"), "radio unavailability lost");
        host.adapter().enabled = true;
        for (JSONObject invalid : List.of(
                JSON.object("operation", "scan", "serviceUUIDs", new JSONArray(), "durationMillis", 20, "maxResults", 1),
                request(2).put("serviceUUIDs", new JSONArray(List.of(SERVICE, SERVICE))),
                request(2).put("serviceUUIDs", new JSONArray(List.of("180d"))),
                request(2).put("durationMillis", 15001), request(33))) {
            scan.perform(invalid, owner, outcomes::add);
            expect("failed");
        }
        host.foreground = false;
        scan.perform(request(2), owner, outcomes::add);
        expect("cancelled");
        host.foreground = true;
        scan.perform(request(2), null, outcomes::add);
        expect("cancelled");
        require(host.permissionRequests == 0 && host.scanner().starts == 0, "scan without an eligible owner had a side effect");
    }

    private void discovery() {
        host.granted = true;
        scan.perform(request(2), owner, outcomes::add);
        BluetoothLeScanner provider = host.scanner();
        ScanCallback old = provider.callback;
        Runnable oldDeadline = host.main.deadline;
        require(provider.filters.size() == 2 && provider.filters.get(0).uuid.toString().equals(SERVICE)
                && provider.filters.get(1).uuid.toString().equals(SECOND), "platform did not receive both UUID filters");
        require(host.main.delay == 500 && host.dialog.showing, "scan deadline or cancel dialog missing");
        send(old, "11:22:33:44:55:66", -64, OTHER);
        send(old, ADDRESS, -63, SERVICE, OTHER);
        send(old, ADDRESS, -61, SERVICE, SECOND);
        require(outcomes.isEmpty(), "nonmatching or duplicate observation counted toward result cap");
        send(old, "22:33:44:55:66:77", -54, SECOND);
        JSONArray devices = devices(expect("completed"));
        require(devices.length() == 2 && provider.stops == 1 && host.main.deadline == null && !host.dialog.showing, "result cap did not stop scan");
        JSONObject first = (JSONObject) devices.opt(0);
        String id = (String) first.opt("id");
        require(id.matches("ble-[0-9a-f]{32}") && !devices.toString().contains(ADDRESS), "address escaped as a device identifier");
        // The fixture address has this identifier when the process key is all zeros.
        require(!id.equals("ble-2cc9846d399ce6ee4e2dffdb98a5d05b"), "scan used an uninitialized process key");
        require(first.opt("rssi").equals(-61) && first.optJSONArray("serviceUUIDs").toString().equals(List.of(SERVICE, SECOND).toString()), "advertised metadata was not bounded to the filter");

        BluetoothLE replacement = new BluetoothLE(host, () -> true);
        replacement.perform(request(2), owner, outcomes::add);
        oldDeadline.run();
        old.onScanFailed(1);
        send(old, ADDRESS, -31, SERVICE);
        require(outcomes.isEmpty(), "stale provider callback or timer settled a new scan");
        send(provider.callback, ADDRESS, -59, SERVICE);
        host.main.deadline.run();
        devices = devices(expect("completed"));
        require(devices.length() == 1 && ((JSONObject) devices.opt(0)).opt("id").equals(id), "process ID did not survive a scan owner replacement");
        replacement.perform(request(1), owner, outcomes::add);
        host.main.deadline.run();
        require(devices(expect("completed")).length() == 0 && provider.stops == 3, "an empty deadline did not complete or release scan");
    }

    private void permission() {
        scan.perform(request(1), owner, outcomes::add);
        require(host.permissionRequests == 1 && host.scanner().starts == 0, "scan started before the Nearby devices grant");
        int first = host.permissionCode;
        scan.permissionsResult(first, new int[]{-1});
        expect("denied");
        scan.perform(request(1), owner, outcomes::add);
        scan.permissionsResult(host.permissionCode, new int[0]);
        expect("cancelled");
        scan.perform(request(1), owner, outcomes::add);
        scan.permissionsResult(first, new int[]{-1});
        require(outcomes.isEmpty(), "stale denial settled current task");
        host.foreground = false;
        scan.pause();
        host.granted = true;
        scan.permissionsResult(host.permissionCode, new int[]{GRANTED});
        require(host.scanner().starts == 0, "grant started scan while the permission dialog paused the activity");
        host.foreground = true;
        scan.resume();
        require(host.scanner().starts == 1, "foreground grant did not start scan");
        host.granted = false;
        host.scanner().stopError = new SecurityException();
        host.main.deadline.run();
        expect("denied");
        require(host.scanner().stops == 1 && host.main.deadline == null, "permission loss did not release scan");

        host.granted = true;
        host.scanner().startError = new SecurityException("PRIVATE " + ADDRESS);
        scan.perform(request(1), owner, outcomes::add);
        require(!expect("denied").toString().contains(ADDRESS), "platform exception exposed address");
        host.scanner().startError = null;
        scan.perform(request(1), owner, outcomes::add);
        host.adapter().enabled = false;
        host.scanner().callback.onScanFailed(1);
        require(expect("failed").opt("message").toString().contains("radio"), "radio loss was not reported");
    }

    private void cancellation() {
        host.granted = true;
        for (String reason : List.of("dialog", "back", "pause", "owner")) {
            scan.perform(request(1), owner, outcomes::add);
            BluetoothLeScanner provider = host.scanner();
            int stops = provider.stops;
            ScanCallback old = provider.callback;
            switch (reason) {
                case "dialog": host.dialog.negative.run(); break;
                case "back": require(scan.cancel(), "Back did not cancel"); break;
                case "pause": scan.pause(); break;
                case "owner":
                    scan.ownerLost(new Object());
                    require(outcomes.isEmpty(), "unrelated owner retired active scan");
                    scan.ownerLost(owner);
                    break;
            }
            expect("cancelled");
            require(provider.stops == stops + 1 && host.main.deadline == null && !host.dialog.showing, reason + " left scanner resources");
            send(old, ADDRESS, -44, SERVICE);
            require(outcomes.isEmpty(), reason + " allowed a late advertisement");
        }
        scan.perform(request(1), owner, outcomes::add);
        ScanCallback old = host.scanner().callback;
        scan.dispose();
        send(old, ADDRESS, -45, SERVICE);
        require(host.scanner().stops == 5 && outcomes.isEmpty(), "destroyed activity retained scan or received a result");
    }

    private static JSONObject request(int maxResults) {
        return JSON.object("operation", "scan", "serviceUUIDs", new JSONArray(List.of(SERVICE, SECOND)),
                "durationMillis", 500, "maxResults", maxResults);
    }
    private static void send(ScanCallback target, String address, int rssi, String... services) {
        List<ParcelUuid> uuids = new ArrayList<>();
        for (String service : services) uuids.add(new ParcelUuid(UUID.fromString(service)));
        target.onScanResult(1, new ScanResult(new BluetoothDevice(address), new ScanRecord(uuids), rssi));
    }
    private static JSONArray devices(JSONObject outcome) {
        return ((JSONObject) outcome.opt("bluetoothLE")).optJSONArray("devices");
    }
    private JSONObject expect(String status) {
        require(outcomes.size() == 1 && status.equals(outcomes.get(0).opt("status")), "expected " + status + ", got " + outcomes);
        JSONObject outcome = outcomes.remove(0);
        if (!status.equals("completed")) require(outcome.opt("bluetoothLE") == null, "unsuccessful scan leaked observations");
        return outcome;
    }
    static void require(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}

final class GofastrActivity {
    final PackageManager packages = new PackageManager();
    final Handler main = new Handler();
    BluetoothManager manager = new BluetoothManager();
    boolean enabled = true, foreground = true, granted;
    int permissionRequests, permissionCode, permissionChecks;
    AlertDialog dialog;
    boolean bluetoothLEEnabled() { return enabled; }
    PackageManager getPackageManager() { return packages; }
    <T> T getSystemService(Class<T> type) { return type.cast(manager); }
    int checkSelfPermission(String permission) {
        permissionChecks++;
        return granted ? PackageManager.PERMISSION_GRANTED : -1;
    }
    void requestPermissions(String[] names, int code) {
        BluetoothLEFixture.require(List.of(names).equals(List.of(Manifest.permission.BLUETOOTH_SCAN)), "unexpected permission request");
        permissionRequests++;
        permissionCode = code;
    }
    BluetoothAdapter adapter() { return manager.adapter; }
    BluetoothLeScanner scanner() { return adapter().scanner; }
}
final class Handler {
    Runnable deadline;
    long delay;
    boolean postDelayed(Runnable task, long delay) { this.deadline = task; this.delay = delay; return true; }
    void removeCallbacks(Runnable task) { if (deadline == task) deadline = null; }
}
final class Manifest { static final class permission { static final String BLUETOOTH_SCAN = "android.permission.BLUETOOTH_SCAN"; } }
final class Build { static final class VERSION { static int SDK_INT = 34; } }
final class PackageManager {
    static final String FEATURE_BLUETOOTH_LE = "android.hardware.bluetooth_le";
    static final int PERMISSION_GRANTED = 0;
    boolean ble = true;
    boolean hasSystemFeature(String feature) { return FEATURE_BLUETOOTH_LE.equals(feature) && ble; }
}
final class BluetoothManager {
    final BluetoothAdapter adapter = new BluetoothAdapter();
    BluetoothAdapter getAdapter() { return adapter; }
}
final class BluetoothAdapter {
    final BluetoothLeScanner scanner = new BluetoothLeScanner();
    boolean enabled = true;
    boolean isEnabled() { return enabled; }
    BluetoothLeScanner getBluetoothLeScanner() { return scanner; }
}
final class BluetoothLeScanner {
    int starts, stops;
    List<ScanFilter> filters;
    ScanCallback callback;
    RuntimeException startError, stopError;
    void startScan(List<ScanFilter> filters, ScanSettings settings, ScanCallback callback) {
        starts++;
        this.filters = filters;
        this.callback = callback;
        if (startError != null) throw startError;
    }
    void stopScan(ScanCallback callback) {
        BluetoothLEFixture.require(callback == this.callback, "wrong callback stopped");
        stops++;
        if (stopError != null) throw stopError;
    }
}
final class BluetoothDevice {
    final String address;
    BluetoothDevice(String address) { this.address = address; }
    String getAddress() { return address; }
}
final class ParcelUuid {
    final UUID value;
    ParcelUuid(UUID value) { this.value = value; }
    @Override public String toString() { return value.toString(); }
    @Override public boolean equals(Object other) { return other instanceof ParcelUuid && value.equals(((ParcelUuid) other).value); }
    @Override public int hashCode() { return value.hashCode(); }
}
final class ScanFilter {
    ParcelUuid uuid;
    static final class Builder {
        final ScanFilter filter = new ScanFilter();
        Builder setServiceUuid(ParcelUuid uuid) { filter.uuid = uuid; return this; }
        ScanFilter build() { return filter; }
    }
}
final class ScanSettings {
    static final int SCAN_MODE_LOW_LATENCY = 2;
    static final class Builder {
        Builder setScanMode(int mode) { return this; }
        ScanSettings build() { return new ScanSettings(); }
    }
}
abstract class ScanCallback {
    public abstract void onScanResult(int type, ScanResult result);
    public abstract void onScanFailed(int code);
}
final class ScanResult {
    final BluetoothDevice device;
    final ScanRecord record;
    final int rssi;
    ScanResult(BluetoothDevice device, ScanRecord record, int rssi) { this.device = device; this.record = record; this.rssi = rssi; }
    BluetoothDevice getDevice() { return device; }
    ScanRecord getScanRecord() { return record; }
    int getRssi() { return rssi; }
}
final class ScanRecord {
    final List<ParcelUuid> uuids;
    ScanRecord(List<ParcelUuid> uuids) { this.uuids = uuids; }
    List<ParcelUuid> getServiceUuids() { return uuids; }
}
final class AlertDialog {
    boolean showing;
    Runnable negative;
    void show() { showing = true; }
    void dismiss() { showing = false; }
    void setOnCancelListener(Consumer<AlertDialog> cancel) {}
    interface ButtonClick { void click(AlertDialog dialog, int which); }
    static final class Builder {
        final AlertDialog dialog;
        Builder(GofastrActivity host) { host.dialog = dialog = new AlertDialog(); }
        Builder setMessage(String text) { return this; }
        Builder setNegativeButton(String text, ButtonClick click) { dialog.negative = () -> click.click(dialog, -1); return this; }
        AlertDialog create() { return dialog; }
    }
}
final class Services {
    static JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); }
}
final class JSON {
    static JSONObject object(Object... pairs) {
        JSONObject out = new JSONObject();
        for (int i = 0; i < pairs.length; i += 2) out.put((String) pairs[i], pairs[i + 1]);
        return out;
    }
}
final class JSONObject {
    final Map<String, Object> data = new LinkedHashMap<>();
    JSONObject put(String key, Object value) { data.put(key, value); return this; }
    Object opt(String key) { return data.get(key); }
    JSONArray optJSONArray(String key) { return data.get(key) instanceof JSONArray ? (JSONArray) data.get(key) : null; }
    @Override public String toString() { return data.toString(); }
}
final class JSONArray {
    final List<Object> data = new ArrayList<>();
    JSONArray() {}
    JSONArray(java.util.Collection<?> values) { data.addAll(values); }
    void put(Object value) { data.add(value); }
    Object opt(int index) { return data.get(index); }
    int length() { return data.size(); }
    @Override public String toString() { return data.toString(); }
}
