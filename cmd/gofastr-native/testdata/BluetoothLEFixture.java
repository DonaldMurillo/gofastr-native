public class BluetoothLEFixture {
    private static final String SERVICE = "0000180d-0000-1000-8000-00805f9b34fb";
    private static final String SECOND = "0000180f-0000-1000-8000-00805f9b34fb";
    private static final String OTHER = "00001812-0000-1000-8000-00805f9b34fb";
    private static final String CHAR_NOTIFY = "00002a37-0000-1000-8000-00805f9b34fb";
    private static final String CHAR_INDICATE = "00002a38-0000-1000-8000-00805f9b34fb";
    private static final String CHAR_RW = "00002a19-0000-1000-8000-00805f9b34fb";
    private static final String CCCD = "00002902-0000-1000-8000-00805f9b34fb";
    private static final String ADDRESS = "A1:B2:C3:D4:E5:F6";
    private static final int GRANTED = PackageManager.PERMISSION_GRANTED;
    private final GofastrActivity host = new GofastrActivity();
    private final BluetoothLE ble = new BluetoothLE(host, () -> host.foreground);
    private final List<JSONObject> outcomes = new ArrayList<>();
    private final Object owner = new Object();

    public static void main(String[] args) {
        if (args.length != 0) {
            switch (args[0]) {
                case "read-retry": new BluetoothLEFixture().gattLateCallback("read", false); return;
                case "write-retry": new BluetoothLEFixture().gattLateCallback("write", true); return;
                case "notification-cleanup": new BluetoothLEFixture().gattNotificationCleanup(); return;
                case "stale-action": new BluetoothLEFixture().staleAction(); return;
                default: throw new AssertionError("unexpected test case " + args[0]);
            }
        }
        new BluetoothLEFixture().capabilityAndBounds();
        new BluetoothLEFixture().discovery();
        new BluetoothLEFixture().permission();
        new BluetoothLEFixture().cancellation();
        new BluetoothLEFixture().gattHappyPath(34);
        new BluetoothLEFixture().gattHappyPath(31);
        new BluetoothLEFixture().gattPermissions();
        new BluetoothLEFixture().gattDisconnectTimeoutAndLifecycle();
        new BluetoothLEFixture().gattBoundsAndSessionLimit();
    }

    private void capabilityAndBounds() {
        require(BluetoothLE.operations().equals(List.of("scan", "connect", "disconnect", "read", "write", "read-notifications")),
                "unexpected BLE operation list");
        host.enabled = false;
        require(!BluetoothLE.available(host), "disabled build advertised discovery");
        ble.perform(request(2), owner, outcomes::add);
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
        ble.perform(request(2), owner, outcomes::add);
        require(expect("failed").opt("message").toString().contains("radio"), "radio unavailability lost");
        host.adapter().enabled = true;
        for (JSONObject invalid : List.of(
                JSON.object("operation", "scan", "serviceUUIDs", new JSONArray(), "durationMillis", 20, "maxResults", 1),
                request(2).put("serviceUUIDs", new JSONArray(List.of(SERVICE, SERVICE))),
                request(2).put("serviceUUIDs", new JSONArray(List.of("180d"))),
                request(2).put("durationMillis", 15001), request(33),
                JSON.object("operation", "unknown"))) {
            ble.perform(invalid, owner, outcomes::add);
            expect("failed");
        }
        host.foreground = false;
        ble.perform(request(2), owner, outcomes::add);
        expect("cancelled");
        host.foreground = true;
        ble.perform(request(2), null, outcomes::add);
        expect("cancelled");
        require(host.permissionRequests == 0 && host.scanner().starts == 0, "scan without an eligible owner had a side effect");
        Build.VERSION.SDK_INT = 34;
    }

    private void discovery() {
        host.scanGranted = true;
        ble.perform(request(2), owner, outcomes::add);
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
        host.expectedPermission = Manifest.permission.BLUETOOTH_SCAN;
        ble.perform(request(1), owner, outcomes::add);
        require(host.permissionRequests == 1 && host.scanner().starts == 0, "scan started before the Nearby devices grant");
        int first = host.permissionCode;
        ble.permissionsResult(first, new int[]{-1});
        expect("denied");
        ble.perform(request(1), owner, outcomes::add);
        ble.permissionsResult(host.permissionCode, new int[0]);
        expect("cancelled");
        ble.perform(request(1), owner, outcomes::add);
        ble.permissionsResult(first, new int[]{-1});
        require(outcomes.isEmpty(), "stale denial settled current task");
        host.foreground = false;
        ble.pause();
        host.scanGranted = true;
        ble.permissionsResult(host.permissionCode, new int[]{GRANTED});
        require(host.scanner().starts == 0, "grant started scan while the permission dialog paused the activity");
        host.foreground = true;
        ble.resume();
        require(host.scanner().starts == 1, "foreground grant did not start scan");
        host.scanGranted = false;
        host.scanner().stopError = new SecurityException();
        host.main.deadline.run();
        expect("denied");
        require(host.scanner().stops == 1 && host.main.deadline == null, "permission loss did not release scan");

        host.scanGranted = true;
        host.scanner().startError = new SecurityException("PRIVATE " + ADDRESS);
        ble.perform(request(1), owner, outcomes::add);
        require(!expect("denied").toString().contains(ADDRESS), "platform exception exposed address");
        host.scanner().startError = null;
        ble.perform(request(1), owner, outcomes::add);
        host.adapter().enabled = false;
        host.scanner().callback.onScanFailed(1);
        require(expect("failed").opt("message").toString().contains("radio"), "radio loss was not reported");
    }

    private void cancellation() {
        host.scanGranted = true;
        for (String reason : List.of("dialog", "back", "pause", "owner")) {
            ble.perform(request(1), owner, outcomes::add);
            BluetoothLeScanner provider = host.scanner();
            int stops = provider.stops;
            ScanCallback old = provider.callback;
            switch (reason) {
                case "dialog": host.dialog.negative.run(); break;
                case "back": require(ble.cancel(), "Back did not cancel"); break;
                case "pause": ble.pause(); break;
                case "owner":
                    ble.ownerLost(new Object());
                    require(outcomes.isEmpty(), "unrelated owner retired active scan");
                    ble.ownerLost(owner);
                    break;
            }
            expect("cancelled");
            require(provider.stops == stops + 1 && host.main.deadline == null && !host.dialog.showing, reason + " left scanner resources");
            send(old, ADDRESS, -44, SERVICE);
            require(outcomes.isEmpty(), reason + " allowed a late advertisement");
        }
        ble.perform(request(1), owner, outcomes::add);
        ScanCallback old = host.scanner().callback;
        ble.dispose();
        send(old, ADDRESS, -45, SERVICE);
        require(host.scanner().stops == 5 && outcomes.isEmpty(), "destroyed activity retained scan or received a result");
    }

    private void gattHappyPath(int sdkInt) {
        Build.VERSION.SDK_INT = sdkInt;
        host.scanGranted = true;
        host.connectGranted = true;
        BluetoothDevice peripheral = makePeripheral(ADDRESS);
        String deviceID = scanSingleDevice(peripheral);

        // Connect with service filter (omits OTHER)
        ble.perform(JSON.object("operation", "connect", "deviceID", deviceID,
                "serviceUUIDs", new JSONArray(List.of(SERVICE, SECOND)), "timeoutMillis", 4000), owner, outcomes::add);
        require(host.main.delay == 4000, "connect timeout was not honored");
        BluetoothGatt gatt = peripheral.lastGatt;
        require(gatt != null && gatt.transport == BluetoothDevice.TRANSPORT_LE && !gatt.autoConnect, "connectGatt arguments invalid");
        gatt.callback.onConnectionStateChange(gatt, BluetoothGatt.GATT_SUCCESS, BluetoothProfile.STATE_CONNECTED);
        require(gatt.discoveries == 1, "service discovery not started");
        gatt.callback.onServicesDiscovered(gatt, BluetoothGatt.GATT_SUCCESS);

        JSONObject connectedOutcome = expect("completed");
        require(!connectedOutcome.toString().contains(ADDRESS), "connect outcome leaked MAC address");
        JSONObject connectedPayload = (JSONObject) connectedOutcome.opt("bluetoothLE");
        String sessionID = (String) connectedPayload.opt("sessionID");
        require(sessionID != null && sessionID.matches("bles-[0-9a-f]{32}"), "invalid opaque sessionID: " + sessionID);
        JSONArray services = connectedPayload.optJSONArray("services");
        require(services != null && services.length() == 2 && !services.toString().contains(OTHER), "service filter not applied");
        // Late duplicate service discovery does not re-settle.
        gatt.callback.onServicesDiscovered(gatt, BluetoothGatt.GATT_SUCCESS);
        require(outcomes.isEmpty(), "duplicate onServicesDiscovered settled twice");

        // Read characteristic (non-empty and empty 0-byte value)
        ble.perform(JSON.object("operation", "read", "sessionID", sessionID,
                "serviceUUID", SECOND, "characteristicUUID", CHAR_RW, "timeoutMillis", 2000), owner, outcomes::add);
        BluetoothGattCharacteristic rw = gatt.getService(UUID.fromString(SECOND)).getCharacteristic(UUID.fromString(CHAR_RW));
        require(gatt.reads == 1, "readCharacteristic was not invoked");
        deliverRead(gatt, rw, new byte[]{0x42, 0x7f}, BluetoothGatt.GATT_SUCCESS);
        // Late duplicate read callback is ignored.
        deliverRead(gatt, rw, new byte[]{0x01}, BluetoothGatt.GATT_SUCCESS);
        JSONObject readOutcome = expect("completed");
        require("Qn8=".equals(((JSONObject) readOutcome.opt("bluetoothLE")).opt("data")), "unexpected read base64 payload: " + readOutcome);

        ble.perform(JSON.object("operation", "read", "sessionID", sessionID,
                "serviceUUID", SECOND, "characteristicUUID", CHAR_RW), owner, outcomes::add);
        deliverRead(gatt, rw, new byte[0], BluetoothGatt.GATT_SUCCESS);
        require("".equals(((JSONObject) expect("completed").opt("bluetoothLE")).opt("data")), "zero-byte read lost empty base64");

        // Write characteristic with response and without response
        ble.perform(JSON.object("operation", "write", "sessionID", sessionID,
                "serviceUUID", SECOND, "characteristicUUID", CHAR_RW,
                "data", "AQI=", "withoutResponse", false, "timeoutMillis", 2000), owner, outcomes::add);
        require(gatt.lastWriteType == BluetoothGattCharacteristic.WRITE_TYPE_DEFAULT
                && Arrays.equals(gatt.lastWriteData, new byte[]{1, 2}), "write with response payload mismatch");
        gatt.callback.onCharacteristicWrite(gatt, rw, BluetoothGatt.GATT_SUCCESS);
        expect("completed");

        ble.perform(JSON.object("operation", "write", "sessionID", sessionID,
                "serviceUUID", SECOND, "characteristicUUID", CHAR_RW,
                "data", "AwQ=", "withoutResponse", true), owner, outcomes::add);
        require(gatt.lastWriteType == BluetoothGattCharacteristic.WRITE_TYPE_NO_RESPONSE
                && Arrays.equals(gatt.lastWriteData, new byte[]{3, 4}), "write without response payload mismatch");
        gatt.callback.onCharacteristicWrite(gatt, rw, BluetoothGatt.GATT_SUCCESS);
        expect("completed");

        // Read notifications (PROPERTY_NOTIFY -> ENABLE_NOTIFICATION_VALUE, cap at maxNotifications, disable CCCD)
        BluetoothGattCharacteristic notifyCh = gatt.getService(UUID.fromString(SERVICE)).getCharacteristic(UUID.fromString(CHAR_NOTIFY));
        BluetoothGattDescriptor cccd = notifyCh.getDescriptor(UUID.fromString(CCCD));
        ble.perform(JSON.object("operation", "read-notifications", "sessionID", sessionID,
                "serviceUUID", SERVICE, "characteristicUUID", CHAR_NOTIFY,
                "durationMillis", 3000, "maxNotifications", 2), owner, outcomes::add);
        require(gatt.notifyEnabled && Arrays.equals(gatt.lastDescriptorData, BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE),
                "CCCD notify enable was not written");
        gatt.completeDescriptor(cccd, BluetoothGatt.GATT_SUCCESS);
        SystemClock.now = 1000L;
        deliverChanged(gatt, notifyCh, new byte[]{0x10, 0x48});
        require(outcomes.isEmpty(), "settled before reaching maxNotifications");
        SystemClock.now = 2000L;
        deliverChanged(gatt, notifyCh, new byte[]{0x10, 0x49});
        // Late notification after cap must be ignored.
        deliverChanged(gatt, notifyCh, new byte[]{0x10, 0x4a});
        gatt.completeDescriptor(cccd, BluetoothGatt.GATT_SUCCESS);
        JSONObject notifOutcome = expect("completed");
        JSONArray items = ((JSONObject) notifOutcome.opt("bluetoothLE")).optJSONArray("notifications");
        require(items != null && items.length() == 2, "expected 2 notifications, got " + notifOutcome);
        require("EEg=".equals(((JSONObject) items.opt(0)).opt("data")) && Long.valueOf(1000L).equals(((JSONObject) items.opt(0)).opt("timestampNanos")),
                "first notification mismatch: " + items.opt(0));
        require("EEk=".equals(((JSONObject) items.opt(1)).opt("data")) && Long.valueOf(2000L).equals(((JSONObject) items.opt(1)).opt("timestampNanos")),
                "second notification mismatch: " + items.opt(1));
        require(!gatt.notifyEnabled && Arrays.equals(gatt.lastDescriptorData, BluetoothGattDescriptor.DISABLE_NOTIFICATION_VALUE),
                "CCCD notify disable was not written on completion");

        // Read notifications with PROPERTY_INDICATE and empty duration completion
        BluetoothGattCharacteristic indicateCh = gatt.getService(UUID.fromString(SERVICE)).getCharacteristic(UUID.fromString(CHAR_INDICATE));
        BluetoothGattDescriptor indicateCccd = indicateCh.getDescriptor(UUID.fromString(CCCD));
        ble.perform(JSON.object("operation", "read-notifications", "sessionID", sessionID,
                "serviceUUID", SERVICE, "characteristicUUID", CHAR_INDICATE,
                "durationMillis", 1000, "maxNotifications", 4), owner, outcomes::add);
        require(Arrays.equals(gatt.lastDescriptorData, BluetoothGattDescriptor.ENABLE_INDICATION_VALUE),
                "CCCD indication enable was not written");
        gatt.completeDescriptor(indicateCccd, BluetoothGatt.GATT_SUCCESS);
        host.main.deadline.run();
        gatt.completeDescriptor(indicateCccd, BluetoothGatt.GATT_SUCCESS);
        JSONArray emptyItems = ((JSONObject) expect("completed").opt("bluetoothLE")).optJSONArray("notifications");
        require(emptyItems != null && emptyItems.length() == 0 && !gatt.notifyEnabled
                && Arrays.equals(gatt.lastDescriptorData, BluetoothGattDescriptor.DISABLE_NOTIFICATION_VALUE),
                "empty notification window did not complete cleanly or disable CCCD");

        // Explicit disconnect closes GATT resources and invalidates session
        ble.perform(JSON.object("operation", "disconnect", "sessionID", sessionID), owner, outcomes::add);
        expect("completed");
        require(gatt.disconnects == 1 && gatt.closes == 1, "disconnect did not close BluetoothGatt");
        ble.perform(JSON.object("operation", "read", "sessionID", sessionID,
                "serviceUUID", SECOND, "characteristicUUID", CHAR_RW), owner, outcomes::add);
        expect("failed");
        Build.VERSION.SDK_INT = 34;
    }

    private void gattPermissions() {
        host.scanGranted = true;
        host.connectGranted = false;
        BluetoothDevice peripheral = makePeripheral(ADDRESS);
        String deviceID = scanSingleDevice(peripheral);

        // Request BLUETOOTH_CONNECT, deny it
        host.expectedPermission = Manifest.permission.BLUETOOTH_CONNECT;
        ble.perform(JSON.object("operation", "connect", "deviceID", deviceID, "timeoutMillis", 1000), owner, outcomes::add);
        require(host.permissionRequests == 1 && peripheral.lastGatt == null, "connectGatt called before BLUETOOTH_CONNECT grant");
        int first = host.permissionCode;
        ble.permissionsResult(first, new int[]{-1});
        expect("denied");

        // Empty grant array cancels
        ble.perform(JSON.object("operation", "connect", "deviceID", deviceID, "timeoutMillis", 1000), owner, outcomes::add);
        ble.permissionsResult(host.permissionCode, new int[0]);
        expect("cancelled");

        // Pause while permission dialog is showing does NOT cancel; resume starts connect
        ble.perform(JSON.object("operation", "connect", "deviceID", deviceID, "timeoutMillis", 1000), owner, outcomes::add);
        host.foreground = false;
        ble.pause();
        host.connectGranted = true;
        ble.permissionsResult(host.permissionCode, new int[]{GRANTED});
        require(peripheral.lastGatt == null, "connect started while paused for permission dialog");
        host.foreground = true;
        ble.resume();
        require(peripheral.lastGatt != null, "connect did not start on resume after grant");

        // Revocation before completion settles as denied and closes the session handle
        BluetoothGatt gatt = peripheral.lastGatt;
        gatt.callback.onConnectionStateChange(gatt, BluetoothGatt.GATT_SUCCESS, BluetoothProfile.STATE_CONNECTED);
        host.connectGranted = false;
        gatt.callback.onServicesDiscovered(gatt, BluetoothGatt.GATT_SUCCESS);
        expect("denied");
        require(gatt.closes == 1, "revoked connect leaked BluetoothGatt");

        // SecurityException from platform does not leak address
        host.connectGranted = true;
        peripheral.connectError = new SecurityException("SECRET " + ADDRESS);
        ble.perform(JSON.object("operation", "connect", "deviceID", deviceID, "timeoutMillis", 1000), owner, outcomes::add);
        require(!expect("denied").toString().contains(ADDRESS), "SecurityException leaked MAC address");
        peripheral.connectError = null;
    }

    private void gattDisconnectTimeoutAndLifecycle() {
        host.scanGranted = true;
        host.connectGranted = true;
        BluetoothDevice peripheral = makePeripheral(ADDRESS);
        String deviceID = scanSingleDevice(peripheral);

        // 1. Unexpected peripheral disconnect mid-read settles ONCE and releases GATT
        String sid1 = connectDevice(peripheral, deviceID);
        BluetoothGatt g1 = peripheral.lastGatt;
        ble.perform(JSON.object("operation", "read", "sessionID", sid1,
                "serviceUUID", SECOND, "characteristicUUID", CHAR_RW, "timeoutMillis", 2000), owner, outcomes::add);
        Runnable readDeadline = host.main.deadline;
        g1.callback.onConnectionStateChange(g1, 8, BluetoothProfile.STATE_DISCONNECTED);
        expect("failed");
        require(g1.disconnects == 1 && g1.closes == 1 && host.main.deadline == null, "unexpected disconnect did not release GATT");
        // Late read callback and timer after disconnect must do nothing
        readDeadline.run();
        deliverRead(g1, g1.getService(UUID.fromString(SECOND)).getCharacteristic(UUID.fromString(CHAR_RW)), new byte[]{1}, BluetoothGatt.GATT_SUCCESS);
        require(outcomes.isEmpty(), "late callback settled after disconnect");

        // 2. Connect timeout closes half-open GATT
        ble.perform(JSON.object("operation", "connect", "deviceID", deviceID, "timeoutMillis", 1500), owner, outcomes::add);
        BluetoothGatt gTimeout = peripheral.lastGatt;
        host.main.deadline.run();
        expect("failed");
        require(gTimeout.disconnects == 1 && gTimeout.closes == 1, "connect timeout leaked BluetoothGatt");
        gTimeout.callback.onConnectionStateChange(gTimeout, BluetoothGatt.GATT_SUCCESS, BluetoothProfile.STATE_CONNECTED);
        require(outcomes.isEmpty(), "late connect callback fired after timeout");

        // 3. Cancel (Back) during read-notifications closes the session and settles cancelled
        String sid2 = connectDevice(peripheral, deviceID);
        BluetoothGatt g2 = peripheral.lastGatt;
        BluetoothGattCharacteristic notifyCh = g2.getService(UUID.fromString(SERVICE)).getCharacteristic(UUID.fromString(CHAR_NOTIFY));
        ble.perform(JSON.object("operation", "read-notifications", "sessionID", sid2,
                "serviceUUID", SERVICE, "characteristicUUID", CHAR_NOTIFY,
                "durationMillis", 3000, "maxNotifications", 5), owner, outcomes::add);
        g2.completeDescriptor(notifyCh.getDescriptor(UUID.fromString(CCCD)), BluetoothGatt.GATT_SUCCESS);
        require(ble.cancel(), "cancel did not return true for active read-notifications");
        expect("cancelled");
        require(!g2.notifyEnabled && g2.closes == 1, "cancel left an open notification session");
        deliverChanged(g2, notifyCh, new byte[]{9});
        require(outcomes.isEmpty(), "late notification settled after cancel");

        // 4. Pause cancels active GATT op AND closes all open sessions
        String pausedID = connectDevice(peripheral, deviceID);
        BluetoothGatt pausedGatt = peripheral.lastGatt;
        ble.perform(JSON.object("operation", "read", "sessionID", pausedID,
                "serviceUUID", SECOND, "characteristicUUID", CHAR_RW, "timeoutMillis", 2000), owner, outcomes::add);
        ble.pause();
        expect("cancelled");
        require(pausedGatt.disconnects == 1 && pausedGatt.closes == 1, "pause did not close open GATT session");

        // 5. ownerLost only closes sessions belonging to that owner
        String sid3 = connectDevice(peripheral, deviceID);
        BluetoothGatt g3 = peripheral.lastGatt;
        ble.ownerLost(new Object());
        require(g3.closes == 0, "unrelated owner closed active GATT session");
        ble.ownerLost(owner);
        require(g3.disconnects == 1 && g3.closes == 1, "ownerLost did not close owned GATT session");

        // 6. dispose closes sessions and suppresses callback for in-flight op
        String sid4 = connectDevice(peripheral, deviceID);
        BluetoothGatt g4 = peripheral.lastGatt;
        ble.perform(JSON.object("operation", "read", "sessionID", sid4,
                "serviceUUID", SECOND, "characteristicUUID", CHAR_RW, "timeoutMillis", 2000), owner, outcomes::add);
        ble.dispose();
        require(g4.disconnects == 1 && g4.closes == 1 && outcomes.isEmpty(), "dispose leaked GATT or fired callback");
        deliverRead(g4, g4.getService(UUID.fromString(SECOND)).getCharacteristic(UUID.fromString(CHAR_RW)), new byte[]{7}, BluetoothGatt.GATT_SUCCESS);
        require(outcomes.isEmpty(), "late callback fired after dispose");
    }

    private void staleAction() {
        Services services = new Services(ble);
        host.services = services;
        host.onResume();
        GofastrActivity.Frame frame = host.current;
        long generation = host.actionGeneration("action");
        host.onPause();
        host.onResume();
        require(host.current == frame && host.foreground && services.foreground, "lifecycle did not resume the same frame");
        JSONObject request = JSON.object("bluetoothLE", request(1));
        services.run(request, host.admitted(frame, generation), frame, outcomes::add);
        expect("cancelled");
        require(host.permissionChecks == 0 && host.permissionRequests == 0 && host.scanner().starts == 0,
                "stale BLE action reached the provider");
        services.run(request, host.admitted(frame, host.actionGeneration("action")), frame, outcomes::add);
        require(host.permissionRequests == 1 && outcomes.isEmpty(), "fresh BLE action did not reach the permission prompt");
        ble.permissionsResult(host.permissionCode, new int[0]);
        expect("cancelled");
    }

    private void gattLateCallback(String operation, boolean cancel) {
        host.scanGranted = host.connectGranted = true;
        BluetoothDevice peripheral = makePeripheral(ADDRESS);
        String deviceID = scanSingleDevice(peripheral);
        String oldID = connectDevice(peripheral, deviceID);
        BluetoothGatt oldGatt = peripheral.lastGatt;
        JSONObject request = JSON.object("operation", operation, "sessionID", oldID,
                "serviceUUID", SECOND, "characteristicUUID", CHAR_RW);
        if (cancel) request.put("data", "AQ==");
        ble.perform(request, owner, outcomes::add);
        if (cancel) require(ble.cancel(), "Back did not cancel the write");
        else host.main.deadline.run();
        expect(cancel ? "cancelled" : "failed");

        // A retired session requires reconnecting. If it survived, retry using its handle.
        String retryID = oldGatt.closes == 0 ? oldID : connectDevice(peripheral, deviceID);
        BluetoothGatt retryGatt = peripheral.lastGatt;
        request.put("sessionID", retryID);
        if (cancel) request.put("data", "Ag==");
        ble.perform(request, owner, outcomes::add);
        BluetoothGattCharacteristic rw = oldGatt.getService(UUID.fromString(SECOND)).getCharacteristic(UUID.fromString(CHAR_RW));
        if (cancel) oldGatt.callback.onCharacteristicWrite(oldGatt, rw, BluetoothGatt.GATT_SUCCESS);
        else deliverRead(oldGatt, rw, new byte[]{1}, BluetoothGatt.GATT_SUCCESS);
        require(outcomes.isEmpty(), "late " + operation + " callback settled the retry");
        require(oldGatt.closes == 1, "abandoned " + operation + " leaked its GATT handle");
        if (cancel) {
            require(Arrays.equals(retryGatt.lastWriteData, new byte[]{2}), "retry wrote the wrong value");
            retryGatt.callback.onCharacteristicWrite(retryGatt, rw, BluetoothGatt.GATT_SUCCESS);
        } else {
            deliverRead(retryGatt, rw, new byte[]{2}, BluetoothGatt.GATT_SUCCESS);
        }
        JSONObject payload = (JSONObject) expect("completed").opt("bluetoothLE");
        if (!cancel) require("Ag==".equals(payload.opt("data")), "retry returned the stale read value");
    }

    private void gattNotificationCleanup() {
        host.scanGranted = host.connectGranted = true;
        BluetoothDevice peripheral = makePeripheral(ADDRESS);
        String deviceID = scanSingleDevice(peripheral);
        for (String cleanup : List.of("confirmed", "timeout", "rejected", "failed", "enable-timeout")) {
            String sessionID = connectDevice(peripheral, deviceID);
            BluetoothGatt gatt = peripheral.lastGatt;
            BluetoothGattService service = gatt.getService(UUID.fromString(SERVICE));
            BluetoothGattCharacteristic ch = service.getCharacteristic(UUID.fromString(CHAR_NOTIFY));
            BluetoothGattDescriptor cccd = ch.getDescriptor(UUID.fromString(CCCD));
            BluetoothGattDescriptor other = service.getCharacteristic(UUID.fromString(CHAR_INDICATE)).getDescriptor(UUID.fromString(CCCD));
            ble.perform(JSON.object("operation", "read-notifications", "sessionID", sessionID,
                    "serviceUUID", SERVICE, "characteristicUUID", CHAR_NOTIFY,
                    "durationMillis", 1000, "maxNotifications", 1), owner, outcomes::add);
            deliverChanged(gatt, ch, new byte[]{1});
            gatt.completeDescriptor(other, BluetoothGatt.GATT_SUCCESS);
            require(outcomes.isEmpty() && gatt.pendingDescriptor == cccd && gatt.notifyEnabled,
                    "another characteristic's CCCD completed enable");

            if ("enable-timeout".equals(cleanup)) {
                host.main.deadline.run();
            } else {
                gatt.rejectDescriptor = "rejected".equals(cleanup);
                gatt.completeDescriptor(cccd, BluetoothGatt.GATT_SUCCESS);
                if (!gatt.rejectDescriptor) {
                    require(outcomes.isEmpty() && gatt.pendingDescriptor == cccd && !gatt.notifyEnabled,
                            "notification task settled before CCCD disable completed");
                    JSONObject read = JSON.object("operation", "read", "sessionID", sessionID,
                            "serviceUUID", SECOND, "characteristicUUID", CHAR_RW);
                    List<JSONObject> competing = new ArrayList<>();
                    ble.perform(read, owner, competing::add);
                    require(competing.size() == 1 && "failed".equals(competing.get(0).opt("status")) && gatt.reads == 0,
                            "a competing read reached the busy provider");
                    gatt.completeDescriptor(other, BluetoothGatt.GATT_SUCCESS);
                    require(outcomes.isEmpty(), "another characteristic's CCCD completed disable");
                    if ("timeout".equals(cleanup)) host.main.deadline.run();
                    else gatt.completeDescriptor(cccd, "confirmed".equals(cleanup) ? BluetoothGatt.GATT_SUCCESS : 1);
                    if ("confirmed".equals(cleanup)) {
                        expect("completed");
                        ble.perform(read, owner, outcomes::add);
                        require(outcomes.isEmpty() && gatt.reads == 1, "read could not start after confirmed CCCD disable");
                        deliverRead(gatt, gatt.getService(UUID.fromString(SECOND)).getCharacteristic(UUID.fromString(CHAR_RW)),
                                new byte[]{2}, BluetoothGatt.GATT_SUCCESS);
                        expect("completed");
                        ble.perform(JSON.object("operation", "disconnect", "sessionID", sessionID), owner, outcomes::add);
                        expect("completed");
                        continue;
                    }
                }
            }
            expect("failed");
            require(gatt.closes == 1, cleanup + " left the GATT session open");
            gatt.completeDescriptor(cccd, BluetoothGatt.GATT_SUCCESS);
            require(outcomes.isEmpty(), cleanup + " settled twice");
        }
    }

    private void gattBoundsAndSessionLimit() {
        host.scanGranted = true;
        host.connectGranted = true;
        BluetoothDevice peripheral = makePeripheral(ADDRESS);
        String deviceID = scanSingleDevice(peripheral);

        // Invalid GATT requests fail cleanly
        for (JSONObject bad : List.of(
                JSON.object("operation", "connect", "deviceID", ADDRESS),
                JSON.object("operation", "connect", "deviceID", "ble-ffffffffffffffffffffffffffffffff"),
                JSON.object("operation", "connect", "deviceID", deviceID, "timeoutMillis", 15001),
                JSON.object("operation", "disconnect", "sessionID", ADDRESS),
                JSON.object("operation", "read", "sessionID", "bles-0123456789abcdef0123456789abcdef",
                        "serviceUUID", "180f", "characteristicUUID", CHAR_RW),
                JSON.object("operation", "write", "sessionID", "bles-0123456789abcdef0123456789abcdef",
                        "serviceUUID", SECOND, "characteristicUUID", CHAR_RW,
                        "data", Base64.encodeToString(new byte[513], Base64.NO_WRAP)),
                JSON.object("operation", "read-notifications", "sessionID", "bles-0123456789abcdef0123456789abcdef",
                        "serviceUUID", SERVICE, "characteristicUUID", CHAR_NOTIFY,
                        "durationMillis", 15001, "maxNotifications", 1))) {
            ble.perform(bad, owner, outcomes::add);
            expect("failed");
        }

        // Max 4 concurrent sessions
        List<String> openSessions = new ArrayList<>();
        for (int i = 0; i < 4; i++) {
            openSessions.add(connectDevice(peripheral, deviceID));
        }
        ble.perform(JSON.object("operation", "connect", "deviceID", deviceID, "timeoutMillis", 1000), owner, outcomes::add);
        expect("failed");

        // Oversized read (>512 bytes) fails cleanly
        String sid = openSessions.get(0);
        BluetoothGatt firstGatt = peripheral.gatts.get(0);
        ble.perform(JSON.object("operation", "read", "sessionID", sid,
                "serviceUUID", SECOND, "characteristicUUID", CHAR_RW), owner, outcomes::add);
        deliverRead(firstGatt, firstGatt.getService(UUID.fromString(SECOND)).getCharacteristic(UUID.fromString(CHAR_RW)),
                new byte[513], BluetoothGatt.GATT_SUCCESS);
        expect("failed");

        // Disconnecting one frees a slot
        ble.perform(JSON.object("operation", "disconnect", "sessionID", sid), owner, outcomes::add);
        expect("completed");
        openSessions.set(0, connectDevice(peripheral, deviceID));
        ble.closeSessions();
        for (BluetoothGatt g : peripheral.gatts) {
            require(g.closes == 1, "closeSessions left an open BluetoothGatt");
        }
    }

    private String scanSingleDevice(BluetoothDevice device) {
        ble.perform(request(1), owner, outcomes::add);
        List<ParcelUuid> uuids = List.of(new ParcelUuid(UUID.fromString(SERVICE)), new ParcelUuid(UUID.fromString(SECOND)));
        host.scanner().callback.onScanResult(1, new ScanResult(device, new ScanRecord(uuids), -55));
        JSONArray devices = devices(expect("completed"));
        return (String) ((JSONObject) devices.opt(0)).opt("id");
    }

    private String connectDevice(BluetoothDevice peripheral, String deviceID) {
        ble.perform(JSON.object("operation", "connect", "deviceID", deviceID, "timeoutMillis", 2000), owner, outcomes::add);
        BluetoothGatt gatt = peripheral.lastGatt;
        gatt.callback.onConnectionStateChange(gatt, BluetoothGatt.GATT_SUCCESS, BluetoothProfile.STATE_CONNECTED);
        gatt.callback.onServicesDiscovered(gatt, BluetoothGatt.GATT_SUCCESS);
        return (String) ((JSONObject) expect("completed").opt("bluetoothLE")).opt("sessionID");
    }

    private static BluetoothDevice makePeripheral(String address) {
        BluetoothDevice device = new BluetoothDevice(address);
        BluetoothGattService hr = new BluetoothGattService(UUID.fromString(SERVICE));
        BluetoothGattCharacteristic notify = new BluetoothGattCharacteristic(UUID.fromString(CHAR_NOTIFY), BluetoothGattCharacteristic.PROPERTY_NOTIFY);
        notify.addDescriptor(new BluetoothGattDescriptor(UUID.fromString(CCCD)));
        hr.addCharacteristic(notify);
        BluetoothGattCharacteristic indicate = new BluetoothGattCharacteristic(UUID.fromString(CHAR_INDICATE), BluetoothGattCharacteristic.PROPERTY_INDICATE);
        indicate.addDescriptor(new BluetoothGattDescriptor(UUID.fromString(CCCD)));
        hr.addCharacteristic(indicate);

        BluetoothGattService bat = new BluetoothGattService(UUID.fromString(SECOND));
        bat.addCharacteristic(new BluetoothGattCharacteristic(UUID.fromString(CHAR_RW), 0));

        BluetoothGattService hid = new BluetoothGattService(UUID.fromString(OTHER));
        device.services.addAll(List.of(hr, bat, hid));
        return device;
    }

    @SuppressWarnings("deprecation")
    private static void deliverRead(BluetoothGatt gatt, BluetoothGattCharacteristic ch, byte[] value, int status) {
        if (Build.VERSION.SDK_INT >= 33) {
            gatt.callback.onCharacteristicRead(gatt, ch, value, status);
        } else {
            ch.setValue(value);
            gatt.callback.onCharacteristicRead(gatt, ch, status);
        }
    }

    @SuppressWarnings("deprecation")
    private static void deliverChanged(BluetoothGatt gatt, BluetoothGattCharacteristic ch, byte[] value) {
        if (Build.VERSION.SDK_INT >= 33) {
            gatt.callback.onCharacteristicChanged(gatt, ch, value);
        } else {
            ch.setValue(value);
            gatt.callback.onCharacteristicChanged(gatt, ch);
        }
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
        if (!status.equals("completed")) require(outcome.opt("bluetoothLE") == null, "unsuccessful BLE op leaked payload");
        return outcome;
    }
    static void require(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}

class Activity {
    protected void onPause() {}
    protected void onResume() {}
}
final class GofastrActivity extends Activity {
    final PackageManager packages = new PackageManager();
    final Handler main = new Handler();
    BluetoothManager manager = new BluetoothManager();
    boolean enabled = true, foreground = true, leftSinceAction, topResumed = true, scanGranted, connectGranted;
    String expectedPermission = Manifest.permission.BLUETOOTH_SCAN;
    int permissionRequests, permissionCode, permissionChecks;
    AlertDialog dialog;
    boolean bluetoothLEEnabled() { return enabled; }
    PackageManager getPackageManager() { return packages; }
    <T> T getSystemService(Class<T> type) { return type.cast(manager); }
    int checkSelfPermission(String permission) {
        permissionChecks++;
        if (Manifest.permission.BLUETOOTH_SCAN.equals(permission)) return scanGranted ? PackageManager.PERMISSION_GRANTED : -1;
        if (Manifest.permission.BLUETOOTH_CONNECT.equals(permission)) return connectGranted ? PackageManager.PERMISSION_GRANTED : -1;
        return -1;
    }
    void requestPermissions(String[] names, int code) {
        BluetoothLEFixture.require(List.of(names).equals(List.of(expectedPermission)), "unexpected permission request: " + Arrays.toString(names));
        permissionRequests++;
        permissionCode = code;
    }
    BluetoothAdapter adapter() { return manager.adapter; }
    BluetoothLeScanner scanner() { return adapter().scanner; }
    final class Frame {
        boolean recovered, busy;
        JSONObject deferredResponse;
        void suspend() {}
        void resumeComponents() {}
    }
    Frame current = new Frame();
    Services services;
    long foregroundGeneration, clipboardGeneration;
    final class KeepAwake {
        void pause() {}
        void resume() {}
    }
    final KeepAwake keepAwake = new KeepAwake();
    final class Events {
        void motionVisibility(boolean visible) { motion = visible; }
        void audioVisibility(boolean visible) { audio = visible; }
        boolean motion, audio;
    }
    final Runnable geofenceMaintenance = this::maintainGeofences;
    void maintainGeofences() { main.removeCallbacks(geofenceMaintenance); }
    void resumePermissionScreen() {}
    Events events;
    final class StatusBar { void clearOverride() {} }
    final StatusBar statusBar = new StatusBar();
    final class PdfPreviewCoordinator { void closeActive() {} }
    final PdfPreviewCoordinator pdfPreviews = new PdfPreviewCoordinator();
    void endExtensionScope() {}
    void releaseOrientation() {}
    void stopWatch() {}
    void checkpoint(Frame frame, Object done) {}
    void lockProtectedFrames() {}
    void reopenLocked() {}
    boolean hasWindowFocus() { return true; }
    void applyDeferred(Frame frame) {}
    void watch(Frame frame) {}
    // Production activity lifecycle and action lease
}
final class Handler {
    Runnable deadline;
    long delay;
    boolean post(Runnable task) { task.run(); return true; }
    boolean postDelayed(Runnable task, long delay) { this.deadline = task; this.delay = delay; return true; }
    void removeCallbacks(Runnable task) { if (deadline == task) deadline = null; }
}
final class Manifest {
    static final class permission {
        static final String BLUETOOTH_SCAN = "android.permission.BLUETOOTH_SCAN";
        static final String BLUETOOTH_CONNECT = "android.permission.BLUETOOTH_CONNECT";
    }
}
final class Build { static final class VERSION { static int SDK_INT = 34; } }
final class SystemClock {
    static long now = 100L;
    static long elapsedRealtimeNanos() { return now; }
}
final class Base64 {
    static final int DEFAULT = 0;
    static final int NO_WRAP = 2;
    static String encodeToString(byte[] data, int flags) {
        return java.util.Base64.getEncoder().encodeToString(data);
    }
    static byte[] decode(String text, int flags) {
        return java.util.Base64.getDecoder().decode(text);
    }
}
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
final class BluetoothStatusCodes {
    static final int SUCCESS = 0;
}
final class BluetoothProfile {
    static final int STATE_DISCONNECTED = 0;
    static final int STATE_CONNECTED = 2;
}
final class BluetoothDevice {
    static final int TRANSPORT_LE = 2;
    final String address;
    final List<BluetoothGattService> services = new ArrayList<>();
    final List<BluetoothGatt> gatts = new ArrayList<>();
    BluetoothGatt lastGatt;
    RuntimeException connectError;
    BluetoothDevice(String address) { this.address = address; }
    String getAddress() { return address; }
    BluetoothGatt connectGatt(GofastrActivity host, boolean autoConnect, BluetoothGattCallback callback, int transport) {
        if (connectError != null) throw connectError;
        BluetoothGatt gatt = new BluetoothGatt(autoConnect, callback, transport, services);
        lastGatt = gatt;
        gatts.add(gatt);
        return gatt;
    }
}
final class BluetoothGatt {
    static final int GATT_SUCCESS = 0;
    final boolean autoConnect;
    final BluetoothGattCallback callback;
    final int transport;
    final List<BluetoothGattService> services;
    int discoveries, reads, disconnects, closes, lastWriteType;
    byte[] lastWriteData, lastDescriptorData;
    boolean notifyEnabled;
    BluetoothGattDescriptor pendingDescriptor;
    boolean rejectDescriptor;
    BluetoothGatt(boolean autoConnect, BluetoothGattCallback callback, int transport, List<BluetoothGattService> services) {
        this.autoConnect = autoConnect;
        this.callback = callback;
        this.transport = transport;
        this.services = services;
    }
    boolean discoverServices() { discoveries++; return true; }
    List<BluetoothGattService> getServices() { return services; }
    BluetoothGattService getService(UUID uuid) {
        for (BluetoothGattService s : services) if (uuid.equals(s.getUuid())) return s;
        return null;
    }
    boolean readCharacteristic(BluetoothGattCharacteristic ch) { reads++; return pendingDescriptor == null; }
    int writeCharacteristic(BluetoothGattCharacteristic ch, byte[] value, int writeType) {
        lastWriteType = writeType;
        lastWriteData = Arrays.copyOf(value, value.length);
        return BluetoothStatusCodes.SUCCESS;
    }
    boolean writeCharacteristic(BluetoothGattCharacteristic ch) {
        lastWriteType = ch.writeType;
        lastWriteData = ch.value == null ? null : Arrays.copyOf(ch.value, ch.value.length);
        return true;
    }
    boolean setCharacteristicNotification(BluetoothGattCharacteristic ch, boolean enable) {
        notifyEnabled = enable;
        return true;
    }
    int writeDescriptor(BluetoothGattDescriptor d, byte[] value) {
        return startDescriptor(d, value) ? BluetoothStatusCodes.SUCCESS : 1;
    }
    boolean writeDescriptor(BluetoothGattDescriptor d) {
        return startDescriptor(d, d.value);
    }
    private boolean startDescriptor(BluetoothGattDescriptor descriptor, byte[] value) {
        if (rejectDescriptor || pendingDescriptor != null) return false;
        pendingDescriptor = descriptor;
        lastDescriptorData = Arrays.copyOf(value, value.length);
        return true;
    }
    void completeDescriptor(BluetoothGattDescriptor descriptor, int status) {
        if (pendingDescriptor == descriptor) pendingDescriptor = null;
        callback.onDescriptorWrite(this, descriptor, status);
    }
    void disconnect() { disconnects++; }
    void close() { closes++; notifyEnabled = false; pendingDescriptor = null; }
}
abstract class BluetoothGattCallback {
    public void onConnectionStateChange(BluetoothGatt gatt, int status, int newState) {}
    public void onServicesDiscovered(BluetoothGatt gatt, int status) {}
    public void onCharacteristicRead(BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, byte[] value, int status) {}
    public void onCharacteristicRead(BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, int status) {}
    public void onCharacteristicWrite(BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, int status) {}
    public void onDescriptorWrite(BluetoothGatt gatt, BluetoothGattDescriptor descriptor, int status) {}
    public void onCharacteristicChanged(BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, byte[] value) {}
    public void onCharacteristicChanged(BluetoothGatt gatt, BluetoothGattCharacteristic characteristic) {}
}
final class BluetoothGattService {
    final UUID uuid;
    final List<BluetoothGattCharacteristic> characteristics = new ArrayList<>();
    BluetoothGattService(UUID uuid) { this.uuid = uuid; }
    UUID getUuid() { return uuid; }
    List<BluetoothGattCharacteristic> getCharacteristics() { return characteristics; }
    void addCharacteristic(BluetoothGattCharacteristic ch) { ch.service = this; characteristics.add(ch); }
    BluetoothGattCharacteristic getCharacteristic(UUID target) {
        for (BluetoothGattCharacteristic ch : characteristics) if (target.equals(ch.getUuid())) return ch;
        return null;
    }
}
final class BluetoothGattCharacteristic {
    static final int WRITE_TYPE_DEFAULT = 2;
    static final int WRITE_TYPE_NO_RESPONSE = 1;
    static final int PROPERTY_NOTIFY = 0x10;
    static final int PROPERTY_INDICATE = 0x20;
    final UUID uuid;
    final int properties;
    final List<BluetoothGattDescriptor> descriptors = new ArrayList<>();
    BluetoothGattService service;
    int writeType;
    byte[] value;
    BluetoothGattCharacteristic(UUID uuid, int properties) { this.uuid = uuid; this.properties = properties; }
    UUID getUuid() { return uuid; }
    BluetoothGattService getService() { return service; }
    int getProperties() { return properties; }
    void addDescriptor(BluetoothGattDescriptor d) { descriptors.add(d); }
    BluetoothGattDescriptor getDescriptor(UUID target) {
        for (BluetoothGattDescriptor d : descriptors) if (target.equals(d.getUuid())) return d;
        return null;
    }
    void setWriteType(int writeType) { this.writeType = writeType; }
    boolean setValue(byte[] value) { this.value = value; return true; }
    byte[] getValue() { return value; }
}
final class BluetoothGattDescriptor {
    static final byte[] ENABLE_NOTIFICATION_VALUE = new byte[]{0x01, 0x00};
    static final byte[] ENABLE_INDICATION_VALUE = new byte[]{0x02, 0x00};
    static final byte[] DISABLE_NOTIFICATION_VALUE = new byte[]{0x00, 0x00};
    final UUID uuid;
    byte[] value;
    BluetoothGattDescriptor(UUID uuid) { this.uuid = uuid; }
    UUID getUuid() { return uuid; }
    boolean setValue(byte[] value) { this.value = value; return true; }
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
    final BluetoothLE bluetoothLE;
    boolean foreground;
    Consumer<JSONObject> result;
    final class Brightness { void invalidate() {} }
    final Brightness brightness = new Brightness();
    Services(BluetoothLE bluetoothLE) { this.bluetoothLE = bluetoothLE; }
    void foregroundScreenLost() {}
    void pause() { foreground = false; bluetoothLE.pause(); }
    void resume() { foreground = true; bluetoothLE.resume(); }
    boolean begin(Consumer<JSONObject> callback) { result = callback; return true; }
    void finish(JSONObject outcome) { Consumer<JSONObject> callback = result; result = null; callback.accept(outcome); }
    Consumer<JSONObject> taskCallback(Consumer<JSONObject> callback) { return callback; }
    void run(JSONObject request, boolean admittedAction, Object owner, Consumer<JSONObject> callback) {
        // Production service admission
        if (false) {}
        // Production BLE dispatch
        else throw new AssertionError("missing BLE dispatch");
    }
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
    boolean has(String key) { return data.containsKey(key); }
    JSONObject getJSONObject(String key) { return (JSONObject) opt(key); }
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
