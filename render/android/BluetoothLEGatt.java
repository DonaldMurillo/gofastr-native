package dev.gofastr.nativeui;

import android.Manifest;
import android.bluetooth.BluetoothAdapter;
import android.bluetooth.BluetoothDevice;
import android.bluetooth.BluetoothGatt;
import android.bluetooth.BluetoothGattCallback;
import android.bluetooth.BluetoothGattCharacteristic;
import android.bluetooth.BluetoothGattDescriptor;
import android.bluetooth.BluetoothGattService;
import android.bluetooth.BluetoothProfile;
import android.bluetooth.BluetoothStatusCodes;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.SystemClock;
import android.util.Base64;
import org.json.JSONArray;
import org.json.JSONObject;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.UUID;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.function.Function;

/** Bounded foreground GATT sessions and one-shot characteristic operations. All state stays on main. */
final class BluetoothLEGatt {
    private static final String PERMISSION = Manifest.permission.BLUETOOTH_CONNECT;
    private static final UUID CCCD_UUID = UUID.fromString("00002902-0000-1000-8000-00805f9b34fb");
    private static final int MAX_SESSIONS = 4;
    private static final int DEFAULT_TIMEOUT_MILLIS = 15000;
    private static final int MAX_TIMEOUT_MILLIS = 15000;
    private static final int MAX_SERVICE_FILTERS = 8;
    private static final int MAX_SERVICES = 16;
    private static final int MAX_CHARACTERISTICS = 32;
    private static final int MAX_VALUE_BYTES = 512;
    private static final int MAX_NOTIFICATION_MILLIS = 15000;
    private static final int MAX_NOTIFICATIONS = 32;
    private static final int NOTIFICATION_CLEANUP_TIMEOUT_MILLIS = 5000;
    private static final SecureRandom RANDOM = new SecureRandom();

    private final GofastrActivity host;
    private final BooleanSupplier foreground;
    private final Function<String, BluetoothDevice> devices;
    private final Map<String, GattSession> sessions = new LinkedHashMap<>();
    private GattTask active;

    BluetoothLEGatt(GofastrActivity host, BooleanSupplier foreground, Function<String, BluetoothDevice> devices) {
        this.host = host;
        this.foreground = foreground;
        this.devices = devices;
    }

    static boolean handles(Object operation) {
        return BluetoothLE.CONNECT.equals(operation)
                || BluetoothLE.DISCONNECT.equals(operation)
                || BluetoothLE.READ.equals(operation)
                || BluetoothLE.WRITE.equals(operation)
                || BluetoothLE.READ_NOTIFICATIONS.equals(operation);
    }

    boolean busy() {
        return active != null;
    }

    void perform(JSONObject request, BluetoothAdapter adapter, Object owner, Consumer<JSONObject> callback) {
        try {
            active = new GattTask(request, adapter, owner, callback);
        } catch (IllegalArgumentException error) {
            callback.accept(Services.outcome("failed", "The Bluetooth GATT request parameters are invalid."));
            return;
        }
        advance(active, true);
    }

    private boolean authorized() {
        return host.checkSelfPermission(PERMISSION) == PackageManager.PERMISSION_GRANTED;
    }

    private void advance(GattTask task, boolean mayPrompt) {
        if (active != task || task.settled) return;
        try {
            if (!task.adapter.isEnabled()) {
                closeAllSessions();
                finish(task, BluetoothLE.unavailable());
            } else if (authorized()) {
                start(task);
            } else if (!mayPrompt) {
                finish(task, BluetoothLE.denied());
            } else {
                int code = BluetoothLE.allocatePermissionCode();
                if (code == 0) {
                    finish(task, Services.outcome("failed", "Android cannot open another Bluetooth permission request."));
                    return;
                }
                task.permissionCode = code;
                host.requestPermissions(new String[]{PERMISSION}, task.permissionCode);
            }
        } catch (SecurityException error) {
            closeSession(task.session);
            finish(task, BluetoothLE.denied());
        } catch (RuntimeException error) {
            closeSession(task.session);
            finish(task, Services.outcome("failed", "The Bluetooth GATT operation failed."));
        }
    }

    void permissionsResult(int code, int[] grants) {
        GattTask task = active;
        if (task == null || code == 0 || task.permissionCode != code) return;
        task.permissionCode = 0;
        if (grants.length == 0) finish(task, BluetoothLE.cancelled());
        else if (grants.length != 1 || grants[0] != PackageManager.PERMISSION_GRANTED) finish(task, BluetoothLE.denied());
        else if (foreground.getAsBoolean()) advance(task, false);
    }

    void resume() {
        GattTask task = active;
        if (task != null && task.permissionCode == 0 && !task.started) advance(task, false);
    }

    void pause() {
        if (active != null && active.permissionCode != 0) return;
        cancel();
        closeAllSessions();
    }

    void ownerLost(Object owner) {
        if (active != null && active.owner == owner) cancel();
        List<GattSession> owned = new ArrayList<>();
        for (GattSession session : sessions.values()) {
            if (session.owner == owner) owned.add(session);
        }
        for (GattSession session : owned) closeSession(session);
    }

    boolean cancel() {
        GattTask task = active;
        if (task == null) return false;
        // Android callbacks identify the GATT handle and attribute, so an
        // abandoned operation's callback could otherwise settle a retry.
        closeSession(task.session);
        finish(task, BluetoothLE.cancelled());
        return true;
    }

    void closeAllSessions() {
        List<GattSession> open = new ArrayList<>(sessions.values());
        for (GattSession session : open) closeSession(session);
    }

    void dispose() {
        GattTask task = active;
        if (task != null) {
            task.settled = true;
            active = null;
            if (task.deadline != null) host.main.removeCallbacks(task.deadline);
            if (task.session != null) closeSession(task.session);
        }
        closeAllSessions();
    }

    private void start(GattTask task) {
        task.started = true;
        if (BluetoothLE.CONNECT.equals(task.operation)) {
            startConnect(task);
        } else if (BluetoothLE.DISCONNECT.equals(task.operation)) {
            startDisconnect(task);
        } else if (BluetoothLE.READ.equals(task.operation)) {
            startRead(task);
        } else if (BluetoothLE.WRITE.equals(task.operation)) {
            startWrite(task);
        } else if (BluetoothLE.READ_NOTIFICATIONS.equals(task.operation)) {
            startReadNotifications(task);
        }
    }

    private void startConnect(GattTask task) {
        if (sessions.size() >= MAX_SESSIONS) {
            finish(task, Services.outcome("failed", "Too many active Bluetooth sessions. Disconnect an existing session first."));
            return;
        }
        BluetoothDevice device = devices.apply(task.deviceID);
        if (device == null) {
            finish(task, Services.outcome("failed", "Unknown Bluetooth device. Scan again before connecting."));
            return;
        }
        GattSession session = new GattSession(task.owner);
        task.session = session;
        task.deadline = () -> {
            if (active != task || task.settled) return;
            closeSession(session);
            finish(task, Services.outcome("failed", "The Bluetooth connection timed out."));
        };
        host.main.postDelayed(task.deadline, task.timeoutMillis);
        BluetoothGatt gatt = device.connectGatt(host, false, createCallback(session), BluetoothDevice.TRANSPORT_LE);
        if (gatt == null) {
            closeSession(session);
            finish(task, Services.outcome("failed", "The Bluetooth connection could not be started."));
            return;
        }
        if (session.closed) {
            try { gatt.disconnect(); } catch (RuntimeException ignored) {}
            try { gatt.close(); } catch (RuntimeException ignored) {}
            return;
        }
        session.gatt = gatt;
    }

    private void startDisconnect(GattTask task) {
        GattSession session = sessions.remove(task.sessionID);
        if (session == null) {
            finish(task, Services.outcome("failed", "The Bluetooth session is not connected."));
            return;
        }
        closeSession(session);
        finish(task, checkedOutcome(task, JSON.object("status", "completed", "bluetoothLE", JSON.object())));
    }

    private void startRead(GattTask task) {
        GattSession session = activeSession(task);
        if (session == null) return;
        BluetoothGattCharacteristic ch = findCharacteristic(session.gatt, task.serviceUUID, task.characteristicUUID);
        if (ch == null) {
            finish(task, Services.outcome("failed", "The requested Bluetooth service or characteristic was not found."));
            return;
        }
        task.session = session;
        task.deadline = () -> {
            if (active != task || task.settled) return;
            closeSession(session);
            finish(task, Services.outcome("failed", "The Bluetooth read timed out."));
        };
        host.main.postDelayed(task.deadline, task.timeoutMillis);
        if (!session.gatt.readCharacteristic(ch)) {
            finish(task, Services.outcome("failed", "The Bluetooth read could not be started."));
        }
    }

    private void startWrite(GattTask task) {
        GattSession session = activeSession(task);
        if (session == null) return;
        BluetoothGattCharacteristic ch = findCharacteristic(session.gatt, task.serviceUUID, task.characteristicUUID);
        if (ch == null) {
            finish(task, Services.outcome("failed", "The requested Bluetooth service or characteristic was not found."));
            return;
        }
        int writeType = task.withoutResponse
                ? BluetoothGattCharacteristic.WRITE_TYPE_NO_RESPONSE
                : BluetoothGattCharacteristic.WRITE_TYPE_DEFAULT;
        task.session = session;
        task.deadline = () -> {
            if (active != task || task.settled) return;
            closeSession(session);
            finish(task, Services.outcome("failed", "The Bluetooth write timed out."));
        };
        host.main.postDelayed(task.deadline, task.timeoutMillis);
        if (!writeCharacteristicValue(session.gatt, ch, task.data, writeType)) {
            finish(task, Services.outcome("failed", "The Bluetooth write could not be started."));
        }
    }

    private void startReadNotifications(GattTask task) {
        GattSession session = activeSession(task);
        if (session == null) return;
        BluetoothGattCharacteristic ch = findCharacteristic(session.gatt, task.serviceUUID, task.characteristicUUID);
        if (ch == null) {
            finish(task, Services.outcome("failed", "The requested Bluetooth service or characteristic was not found."));
            return;
        }
        int props = ch.getProperties();
        byte[] enableValue;
        if ((props & BluetoothGattCharacteristic.PROPERTY_NOTIFY) != 0) {
            enableValue = BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE;
        } else if ((props & BluetoothGattCharacteristic.PROPERTY_INDICATE) != 0) {
            enableValue = BluetoothGattDescriptor.ENABLE_INDICATION_VALUE;
        } else {
            finish(task, Services.outcome("failed", "The Bluetooth characteristic does not support notifications."));
            return;
        }
        BluetoothGattDescriptor cccd = ch.getDescriptor(CCCD_UUID);
        if (cccd == null) {
            finish(task, Services.outcome("failed", "The Bluetooth characteristic has no notification descriptor."));
            return;
        }
        task.session = session;
        if (!session.gatt.setCharacteristicNotification(ch, true)) {
            finish(task, Services.outcome("failed", "Bluetooth notifications could not be enabled."));
            return;
        }
        task.notifyingCharacteristic = ch;
        task.notifyingDescriptor = cccd;
        task.deadline = () -> {
            if (active != task || task.settled || task.notificationOutcome != null) return;
            if (!task.cccdEnabled) {
                closeSession(session);
                finish(task, Services.outcome("failed", "Enabling Bluetooth notifications timed out."));
                return;
            }
            completeNotifications(task);
        };
        host.main.postDelayed(task.deadline, task.durationMillis);
        if (!writeDescriptorValue(session.gatt, cccd, enableValue)) {
            closeSession(session);
            finish(task, Services.outcome("failed", "Bluetooth notification descriptor write failed."));
        }
    }

    private GattSession activeSession(GattTask task) {
        GattSession session = sessions.get(task.sessionID);
        if (session == null || session.closed || !session.connected || session.gatt == null) {
            finish(task, Services.outcome("failed", "The Bluetooth session is not connected."));
            return null;
        }
        return session;
    }

    private BluetoothGattCallback createCallback(GattSession session) {
        return new BluetoothGattCallback() {
            @Override
            public void onConnectionStateChange(BluetoothGatt gatt, int status, int newState) {
                host.main.post(() -> handleConnectionStateChange(session, gatt, status, newState));
            }

            @Override
            public void onServicesDiscovered(BluetoothGatt gatt, int status) {
                host.main.post(() -> handleServicesDiscovered(session, gatt, status));
            }

            @Override
            public void onCharacteristicRead(BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, byte[] value, int status) {
                byte[] copy = copyBytes(value);
                host.main.post(() -> handleCharacteristicRead(session, gatt, characteristic, copy, status));
            }

            @SuppressWarnings("deprecation")
            @Override
            public void onCharacteristicRead(BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, int status) {
                if (Build.VERSION.SDK_INT < 33) {
                    byte[] copy = copyBytes(characteristic == null ? null : characteristic.getValue());
                    host.main.post(() -> handleCharacteristicRead(session, gatt, characteristic, copy, status));
                }
            }

            @Override
            public void onCharacteristicWrite(BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, int status) {
                host.main.post(() -> handleCharacteristicWrite(session, gatt, characteristic, status));
            }

            @Override
            public void onDescriptorWrite(BluetoothGatt gatt, BluetoothGattDescriptor descriptor, int status) {
                host.main.post(() -> handleDescriptorWrite(session, gatt, descriptor, status));
            }

            @Override
            public void onCharacteristicChanged(BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, byte[] value) {
                byte[] copy = copyBytes(value);
                long timestampNanos = SystemClock.elapsedRealtimeNanos();
                host.main.post(() -> handleCharacteristicChanged(session, gatt, characteristic, copy, timestampNanos));
            }

            @SuppressWarnings("deprecation")
            @Override
            public void onCharacteristicChanged(BluetoothGatt gatt, BluetoothGattCharacteristic characteristic) {
                if (Build.VERSION.SDK_INT < 33) {
                    byte[] copy = copyBytes(characteristic == null ? null : characteristic.getValue());
                    long timestampNanos = SystemClock.elapsedRealtimeNanos();
                    host.main.post(() -> handleCharacteristicChanged(session, gatt, characteristic, copy, timestampNanos));
                }
            }
        };
    }

    private void handleConnectionStateChange(GattSession session, BluetoothGatt gatt, int status, int newState) {
        if (session.closed || (session.gatt != null && session.gatt != gatt)) return;
        if (session.gatt == null) session.gatt = gatt;
        if (status == BluetoothGatt.GATT_SUCCESS && newState == BluetoothProfile.STATE_CONNECTED) {
            session.connected = true;
            GattTask task = active;
            if (task != null && task.session == session && BluetoothLE.CONNECT.equals(task.operation)) {
                try {
                    if (!gatt.discoverServices()) {
                        closeSession(session);
                        finish(task, Services.outcome("failed", "Bluetooth service discovery could not start."));
                    }
                } catch (SecurityException error) {
                    closeSession(session);
                    finish(task, BluetoothLE.denied());
                } catch (RuntimeException error) {
                    closeSession(session);
                    finish(task, Services.outcome("failed", "Bluetooth service discovery failed."));
                }
            }
            return;
        }
        if (newState == BluetoothProfile.STATE_DISCONNECTED || status != BluetoothGatt.GATT_SUCCESS) {
            boolean wasConnected = session.connected;
            session.connected = false;
            GattTask affected = active != null && active.session == session ? active : null;
            closeSession(session);
            if (affected != null) {
                String message = BluetoothLE.CONNECT.equals(affected.operation) && !wasConnected
                        ? "The Bluetooth connection failed."
                        : "The Bluetooth device disconnected.";
                finish(affected, checkedOutcome(affected, Services.outcome("failed", message)));
            }
        }
    }

    private void handleServicesDiscovered(GattSession session, BluetoothGatt gatt, int status) {
        if (session.closed || session.gatt != gatt) return;
        GattTask task = active;
        if (task == null || task.session != session || !BluetoothLE.CONNECT.equals(task.operation)) return;
        if (status != BluetoothGatt.GATT_SUCCESS) {
            closeSession(session);
            finish(task, checkedOutcome(task, Services.outcome("failed", "Bluetooth service discovery failed.")));
            return;
        }
        JSONArray servicesJson = collectServices(gatt, task.serviceFilter);
        String sid = newSessionID();
        JSONObject completed = JSON.object("status", "completed", "bluetoothLE",
                JSON.object("sessionID", sid, "services", servicesJson));
        JSONObject checked = checkedOutcome(task, completed);
        if (!"completed".equals(checked.opt("status"))) {
            closeSession(session);
            finish(task, checked);
            return;
        }
        session.id = sid;
        sessions.put(sid, session);
        finish(task, checked);
    }

    private void handleCharacteristicRead(GattSession session, BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, byte[] value, int status) {
        if (session.closed || session.gatt != gatt) return;
        GattTask task = active;
        if (task == null || task.session != session || !BluetoothLE.READ.equals(task.operation)) return;
        if (!matchesCharacteristic(characteristic, task.serviceUUID, task.characteristicUUID)) return;
        if (status != BluetoothGatt.GATT_SUCCESS) {
            finish(task, checkedOutcome(task, Services.outcome("failed", "The Bluetooth read failed.")));
            return;
        }
        if (value.length > MAX_VALUE_BYTES) {
            finish(task, checkedOutcome(task, Services.outcome("failed", "The Bluetooth characteristic value exceeds the size limit.")));
            return;
        }
        String encoded = Base64.encodeToString(value, Base64.NO_WRAP);
        finish(task, checkedOutcome(task, JSON.object("status", "completed", "bluetoothLE", JSON.object("data", encoded))));
    }

    private void handleCharacteristicWrite(GattSession session, BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, int status) {
        if (session.closed || session.gatt != gatt) return;
        GattTask task = active;
        if (task == null || task.session != session || !BluetoothLE.WRITE.equals(task.operation)) return;
        if (!matchesCharacteristic(characteristic, task.serviceUUID, task.characteristicUUID)) return;
        if (status != BluetoothGatt.GATT_SUCCESS) {
            finish(task, checkedOutcome(task, Services.outcome("failed", "The Bluetooth write failed.")));
            return;
        }
        finish(task, checkedOutcome(task, JSON.object("status", "completed", "bluetoothLE", JSON.object())));
    }

    private void handleDescriptorWrite(GattSession session, BluetoothGatt gatt, BluetoothGattDescriptor descriptor, int status) {
        if (session.closed || session.gatt != gatt) return;
        GattTask task = active;
        if (task == null || task.session != session || !BluetoothLE.READ_NOTIFICATIONS.equals(task.operation)) return;
        if (descriptor == null || descriptor != task.notifyingDescriptor) return;
        if (task.notificationOutcome != null) {
            if (status == BluetoothGatt.GATT_SUCCESS) finish(task, checkedOutcome(task, task.notificationOutcome));
            else notificationCleanupFailed(task);
            return;
        }
        if (task.cccdEnabled) return;
        if (status != BluetoothGatt.GATT_SUCCESS) {
            closeSession(session);
            finish(task, checkedOutcome(task, Services.outcome("failed", "Bluetooth notifications could not be enabled.")));
            return;
        }
        task.cccdEnabled = true;
        if (task.notifications.size() >= task.maxNotifications) {
            completeNotifications(task);
        }
    }

    private void handleCharacteristicChanged(GattSession session, BluetoothGatt gatt, BluetoothGattCharacteristic characteristic, byte[] value, long timestampNanos) {
        if (session.closed || session.gatt != gatt) return;
        GattTask task = active;
        if (task == null || task.session != session || !BluetoothLE.READ_NOTIFICATIONS.equals(task.operation)) return;
        if (characteristic != task.notifyingCharacteristic || task.notificationOutcome != null) return;
        if (value.length > MAX_VALUE_BYTES) {
            JSONObject failure = Services.outcome("failed", "A Bluetooth notification exceeded the size limit.");
            if (task.cccdEnabled) {
                disableNotifications(task, failure);
            } else {
                closeSession(session);
                finish(task, checkedOutcome(task, failure));
            }
            return;
        }
        if (task.notifications.size() < task.maxNotifications) {
            long safeTimestamp = Math.max(0L, timestampNanos);
            task.notifications.add(JSON.object(
                    "data", Base64.encodeToString(value, Base64.NO_WRAP),
                    "timestampNanos", safeTimestamp));
        }
        if (task.cccdEnabled && task.notifications.size() >= task.maxNotifications) {
            completeNotifications(task);
        }
    }

    private void completeNotifications(GattTask task) {
        JSONArray items = new JSONArray(task.notifications);
        disableNotifications(task, JSON.object("status", "completed", "bluetoothLE", JSON.object("notifications", items)));
    }

    private void disableNotifications(GattTask task, JSONObject outcome) {
        // The provider keeps the GATT connection busy until the CCCD write completes.
        task.notificationOutcome = outcome;
        host.main.removeCallbacks(task.deadline);
        task.deadline = () -> {
            if (active == task && !task.settled) notificationCleanupFailed(task);
        };
        BluetoothGatt gatt = task.session.gatt;
        try {
            if (gatt.setCharacteristicNotification(task.notifyingCharacteristic, false)
                    && writeDescriptorValue(gatt, task.notifyingDescriptor, BluetoothGattDescriptor.DISABLE_NOTIFICATION_VALUE)) {
                host.main.postDelayed(task.deadline, NOTIFICATION_CLEANUP_TIMEOUT_MILLIS);
                return;
            }
        } catch (RuntimeException ignored) {
            // The radio, connection, or permission may already have gone away.
        }
        notificationCleanupFailed(task);
    }

    private void notificationCleanupFailed(GattTask task) {
        closeSession(task.session);
        finish(task, checkedOutcome(task, Services.outcome("failed", "Bluetooth notifications could not be disabled.")));
    }

    private void closeSession(GattSession session) {
        if (session == null || session.closed) return;
        session.closed = true;
        session.connected = false;
        if (session.id != null) sessions.remove(session.id, session);
        BluetoothGatt gatt = session.gatt;
        session.gatt = null;
        if (gatt != null) {
            try { gatt.disconnect(); } catch (RuntimeException ignored) {}
            try { gatt.close(); } catch (RuntimeException ignored) {}
        }
    }

    private JSONObject checkedOutcome(GattTask task, JSONObject outcome) {
        try {
            if (!authorized()) return BluetoothLE.denied();
            if (!task.adapter.isEnabled()) return BluetoothLE.unavailable();
            return outcome;
        } catch (SecurityException error) {
            return BluetoothLE.denied();
        } catch (RuntimeException error) {
            return BluetoothLE.unavailable();
        }
    }

    private void finish(GattTask task, JSONObject outcome) {
        if (active != task || task.settled) return;
        task.settled = true;
        active = null;
        if (task.deadline != null) host.main.removeCallbacks(task.deadline);
        task.callback.accept(outcome);
    }

    @SuppressWarnings("deprecation")
    private static boolean writeCharacteristicValue(BluetoothGatt gatt, BluetoothGattCharacteristic ch, byte[] data, int writeType) {
        if (Build.VERSION.SDK_INT >= 33) {
            return gatt.writeCharacteristic(ch, data, writeType) == BluetoothStatusCodes.SUCCESS;
        }
        ch.setWriteType(writeType);
        ch.setValue(data);
        return gatt.writeCharacteristic(ch);
    }

    @SuppressWarnings("deprecation")
    private static boolean writeDescriptorValue(BluetoothGatt gatt, BluetoothGattDescriptor descriptor, byte[] value) {
        if (Build.VERSION.SDK_INT >= 33) {
            return gatt.writeDescriptor(descriptor, value) == BluetoothStatusCodes.SUCCESS;
        }
        descriptor.setValue(value);
        return gatt.writeDescriptor(descriptor);
    }

    private static BluetoothGattCharacteristic findCharacteristic(BluetoothGatt gatt, UUID serviceUuid, UUID charUuid) {
        BluetoothGattService service = gatt.getService(serviceUuid);
        return service == null ? null : service.getCharacteristic(charUuid);
    }

    private static boolean matchesCharacteristic(BluetoothGattCharacteristic ch, UUID serviceUuid, UUID charUuid) {
        if (ch == null || !charUuid.equals(ch.getUuid())) return false;
        BluetoothGattService svc = ch.getService();
        return svc == null || serviceUuid.equals(svc.getUuid());
    }

    private static JSONArray collectServices(BluetoothGatt gatt, Set<String> filter) {
        JSONArray out = new JSONArray();
        List<BluetoothGattService> discovered = gatt.getServices();
        if (discovered == null) return out;
        Set<String> seenServices = new LinkedHashSet<>();
        for (BluetoothGattService service : discovered) {
            if (seenServices.size() >= MAX_SERVICES) break;
            if (service == null || service.getUuid() == null) continue;
            String svcUuid = service.getUuid().toString().toLowerCase(Locale.ROOT);
            if (!BluetoothLE.UUID_TEXT.matcher(svcUuid).matches()) continue;
            if (!filter.isEmpty() && !filter.contains(svcUuid)) continue;
            if (!seenServices.add(svcUuid)) continue;
            JSONArray charsOut = new JSONArray();
            Set<String> seenChars = new LinkedHashSet<>();
            List<BluetoothGattCharacteristic> chars = service.getCharacteristics();
            if (chars != null) {
                for (BluetoothGattCharacteristic ch : chars) {
                    if (seenChars.size() >= MAX_CHARACTERISTICS) break;
                    if (ch == null || ch.getUuid() == null) continue;
                    String charUuid = ch.getUuid().toString().toLowerCase(Locale.ROOT);
                    if (!BluetoothLE.UUID_TEXT.matcher(charUuid).matches()) continue;
                    if (seenChars.add(charUuid)) charsOut.put(charUuid);
                }
            }
            out.put(JSON.object("uuid", svcUuid, "characteristicUUIDs", charsOut));
        }
        return out;
    }

    private static byte[] copyBytes(byte[] value) {
        return value == null ? new byte[0] : Arrays.copyOf(value, value.length);
    }

    private static String newSessionID() {
        byte[] bytes = new byte[16];
        RANDOM.nextBytes(bytes);
        StringBuilder id = new StringBuilder("bles-");
        for (byte b : bytes) {
            id.append(Character.forDigit((b >> 4) & 15, 16));
            id.append(Character.forDigit(b & 15, 16));
        }
        return id.toString();
    }

    private static final class GattSession {
        final Object owner;
        String id;
        BluetoothGatt gatt;
        boolean connected;
        boolean closed;

        GattSession(Object owner) {
            this.owner = owner;
        }
    }

    private static final class GattTask {
        final String operation;
        final BluetoothAdapter adapter;
        final Object owner;
        final Consumer<JSONObject> callback;
        final String deviceID;
        final String sessionID;
        final Set<String> serviceFilter = new LinkedHashSet<>();
        final UUID serviceUUID;
        final UUID characteristicUUID;
        final byte[] data;
        final boolean withoutResponse;
        final int timeoutMillis;
        final int durationMillis;
        final int maxNotifications;
        int permissionCode;
        boolean started;
        boolean settled;
        Runnable deadline;
        GattSession session;
        BluetoothGattCharacteristic notifyingCharacteristic;
        BluetoothGattDescriptor notifyingDescriptor;
        boolean cccdEnabled;
        JSONObject notificationOutcome;
        final List<JSONObject> notifications = new ArrayList<>();

        GattTask(JSONObject request, BluetoothAdapter adapter, Object owner, Consumer<JSONObject> callback) {
            this.adapter = adapter;
            this.owner = owner;
            this.callback = callback;
            Object op = request == null ? null : request.opt("operation");
            if (!(op instanceof String) || !handles(op)) {
                throw new IllegalArgumentException("Unsupported GATT operation");
            }
            this.operation = (String) op;
            if (BluetoothLE.CONNECT.equals(operation)) {
                deviceID = requiredMatch(request, "deviceID", BluetoothLE.DEVICE_ID_TEXT);
                sessionID = null;
                serviceUUID = null;
                characteristicUUID = null;
                data = null;
                withoutResponse = false;
                timeoutMillis = optionalBoundedInt(request, "timeoutMillis", DEFAULT_TIMEOUT_MILLIS, MAX_TIMEOUT_MILLIS);
                durationMillis = 0;
                maxNotifications = 0;
                JSONArray services = request.optJSONArray("serviceUUIDs");
                if (services != null) {
                    if (services.length() > MAX_SERVICE_FILTERS) {
                        throw new IllegalArgumentException("Too many service UUID filters");
                    }
                    for (int i = 0; i < services.length(); i++) {
                        Object value = services.opt(i);
                        if (!(value instanceof String) || !BluetoothLE.UUID_TEXT.matcher((String) value).matches()
                                || !serviceFilter.add((String) value)) {
                            throw new IllegalArgumentException("Invalid or duplicate service UUID filter");
                        }
                    }
                }
            } else if (BluetoothLE.DISCONNECT.equals(operation)) {
                deviceID = null;
                sessionID = requiredMatch(request, "sessionID", BluetoothLE.SESSION_ID_TEXT);
                serviceUUID = null;
                characteristicUUID = null;
                data = null;
                withoutResponse = false;
                timeoutMillis = 0;
                durationMillis = 0;
                maxNotifications = 0;
            } else if (BluetoothLE.READ.equals(operation)) {
                deviceID = null;
                sessionID = requiredMatch(request, "sessionID", BluetoothLE.SESSION_ID_TEXT);
                serviceUUID = UUID.fromString(requiredMatch(request, "serviceUUID", BluetoothLE.UUID_TEXT));
                characteristicUUID = UUID.fromString(requiredMatch(request, "characteristicUUID", BluetoothLE.UUID_TEXT));
                data = null;
                withoutResponse = false;
                timeoutMillis = optionalBoundedInt(request, "timeoutMillis", DEFAULT_TIMEOUT_MILLIS, MAX_TIMEOUT_MILLIS);
                durationMillis = 0;
                maxNotifications = 0;
            } else if (BluetoothLE.WRITE.equals(operation)) {
                deviceID = null;
                sessionID = requiredMatch(request, "sessionID", BluetoothLE.SESSION_ID_TEXT);
                serviceUUID = UUID.fromString(requiredMatch(request, "serviceUUID", BluetoothLE.UUID_TEXT));
                characteristicUUID = UUID.fromString(requiredMatch(request, "characteristicUUID", BluetoothLE.UUID_TEXT));
                Object rawData = request.opt("data");
                if (!(rawData instanceof String) || ((String) rawData).isEmpty()) {
                    throw new IllegalArgumentException("Missing write data");
                }
                byte[] decoded;
                try {
                    decoded = Base64.decode((String) rawData, Base64.DEFAULT);
                } catch (IllegalArgumentException error) {
                    throw new IllegalArgumentException("Invalid base64 write data");
                }
                if (decoded.length < 1 || decoded.length > MAX_VALUE_BYTES) {
                    throw new IllegalArgumentException("Invalid write payload size");
                }
                data = decoded;
                Object rawWithoutResponse = request.opt("withoutResponse");
                if (rawWithoutResponse != null && !(rawWithoutResponse instanceof Boolean)) {
                    throw new IllegalArgumentException("Invalid withoutResponse flag");
                }
                withoutResponse = Boolean.TRUE.equals(rawWithoutResponse);
                timeoutMillis = optionalBoundedInt(request, "timeoutMillis", DEFAULT_TIMEOUT_MILLIS, MAX_TIMEOUT_MILLIS);
                durationMillis = 0;
                maxNotifications = 0;
            } else {
                deviceID = null;
                sessionID = requiredMatch(request, "sessionID", BluetoothLE.SESSION_ID_TEXT);
                serviceUUID = UUID.fromString(requiredMatch(request, "serviceUUID", BluetoothLE.UUID_TEXT));
                characteristicUUID = UUID.fromString(requiredMatch(request, "characteristicUUID", BluetoothLE.UUID_TEXT));
                data = null;
                withoutResponse = false;
                timeoutMillis = 0;
                durationMillis = requiredBoundedInt(request, "durationMillis", MAX_NOTIFICATION_MILLIS);
                maxNotifications = requiredBoundedInt(request, "maxNotifications", MAX_NOTIFICATIONS);
            }
        }

        private static String requiredMatch(JSONObject request, String key, java.util.regex.Pattern pattern) {
            Object value = request.opt(key);
            if (!(value instanceof String) || !pattern.matcher((String) value).matches()) {
                throw new IllegalArgumentException("Invalid " + key);
            }
            return (String) value;
        }

        private static int requiredBoundedInt(JSONObject request, String key, int max) {
            Object value = request.opt(key);
            if (!(value instanceof Integer) || (int) value < 1 || (int) value > max) {
                throw new IllegalArgumentException("Invalid " + key);
            }
            return (int) value;
        }

        private static int optionalBoundedInt(JSONObject request, String key, int fallback, int max) {
            Object value = request.opt(key);
            if (value == null) return fallback;
            if (!(value instanceof Integer)) throw new IllegalArgumentException("Invalid " + key);
            int parsed = (int) value;
            if (parsed == 0) return fallback;
            if (parsed < 1 || parsed > max) throw new IllegalArgumentException("Out-of-range " + key);
            return parsed;
        }
    }
}
