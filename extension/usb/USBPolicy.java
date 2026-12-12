package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Set;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.regex.Pattern;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/**
 * Pure-Java policy, filter matching, opaque ID/session management, and
 * single-settlement lifecycle controller for gofastr.usb/v1.
 *
 * <p>All public entry points run on the main thread; blocking USB open and bulk
 * I/O run through {@link Transport#runBackground(Runnable)} and settle back on
 * main through {@link Transport#runMain(Runnable)}.
 */
final class USBPolicy {
    static final String CAPABILITY = "gofastr.usb/v1";

    static final String OP_DISCOVER = "discover";
    static final String OP_OPEN = "open";
    static final String OP_WRITE = "write";
    static final String OP_READ = "read";
    static final String OP_CLOSE = "close";

    static final List<String> OPERATIONS = Collections.unmodifiableList(
        Arrays.asList(OP_DISCOVER, OP_OPEN, OP_WRITE, OP_READ, OP_CLOSE)
    );

    static final int MAX_FILTERS = 8;
    static final int MAX_DEVICES = 16;
    static final int MAX_TRANSFER_BYTES = 4096;
    static final int MAX_TIMEOUT_MILLIS = 5000;
    static final int DEFAULT_TIMEOUT_MILLIS = 2000;
    static final int MAX_SESSIONS = 4;
    static final int MAX_PRODUCT_NAME_BYTES = 128;
    static final int MAX_INTERFACE_INDEX = 255;
    static final int MAX_PACKET_SIZE = 65535;

    static final Pattern DEVICE_ID_PATTERN = Pattern.compile("^usb-[0-9a-f]{32}$");
    static final Pattern SESSION_ID_PATTERN = Pattern.compile("^usbs-[0-9a-f]{32}$");

    private static final char[] BASE64_ENCODE =
        "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray();
    private static final int[] BASE64_DECODE = buildBase64DecodeTable();

    private static int[] buildBase64DecodeTable() {
        int[] table = new int[128];
        Arrays.fill(table, -1);
        for (int i = 0; i < BASE64_ENCODE.length; i++) {
            table[BASE64_ENCODE[i]] = i;
        }
        return table;
    }

    static final class Filter {
        final int vendorID;
        final int productID;
        final int deviceClass;

        Filter(int vendorID, int productID, int deviceClass) {
            if (vendorID < 0 || vendorID > 0xFFFF || productID < 0 || productID > 0xFFFF || deviceClass < 0 || deviceClass > 0xFF) {
                throw new IllegalArgumentException("Filter selector out of range");
            }
            if (vendorID == 0 && productID == 0 && deviceClass == 0) {
                throw new IllegalArgumentException("Filter requires at least one non-zero selector");
            }
            this.vendorID = vendorID;
            this.productID = productID;
            this.deviceClass = deviceClass;
        }

        boolean matches(DeviceInfo device) {
            if (device == null) return false;
            if (vendorID != 0 && vendorID != device.vendorID) return false;
            if (productID != 0 && productID != device.productID) return false;
            if (deviceClass != 0 && deviceClass != device.deviceClass) return false;
            return true;
        }

        @Override public boolean equals(Object other) {
            if (this == other) return true;
            if (!(other instanceof Filter)) return false;
            Filter that = (Filter) other;
            return vendorID == that.vendorID && productID == that.productID && deviceClass == that.deviceClass;
        }

        @Override public int hashCode() {
            return Objects.hash(vendorID, productID, deviceClass);
        }
    }

    /** Raw platform snapshot. systemKey never crosses back to Go. */
    static final class DeviceInfo {
        final String systemKey;
        final int vendorID;
        final int productID;
        final int deviceClass;
        final int interfaceCount;
        final boolean hasPermission;
        final String productName;

        DeviceInfo(String systemKey, int vendorID, int productID, int deviceClass, int interfaceCount, boolean hasPermission, String productName) {
            this.systemKey = systemKey;
            this.vendorID = vendorID;
            this.productID = productID;
            this.deviceClass = deviceClass;
            this.interfaceCount = interfaceCount;
            this.hasPermission = hasPermission;
            this.productName = productName;
        }
    }

    /** Sanitized Go-facing device entry with opaque process-scoped ID. */
    static final class DeviceSummary {
        final String id;
        final int vendorID;
        final int productID;
        final int deviceClass;
        final int interfaceCount;
        final boolean hasPermission;
        final String productName;

        DeviceSummary(String id, int vendorID, int productID, int deviceClass, int interfaceCount, boolean hasPermission, String productName) {
            this.id = id;
            this.vendorID = vendorID;
            this.productID = productID;
            this.deviceClass = deviceClass;
            this.interfaceCount = interfaceCount;
            this.hasPermission = hasPermission;
            this.productName = productName;
        }
    }

    static final class EndpointInfo {
        final int maxPacketSizeIn;
        final int maxPacketSizeOut;

        EndpointInfo(int maxPacketSizeIn, int maxPacketSizeOut) {
            if (maxPacketSizeIn < 1 || maxPacketSizeIn > MAX_PACKET_SIZE || maxPacketSizeOut < 1 || maxPacketSizeOut > MAX_PACKET_SIZE) {
                throw new IllegalArgumentException("Invalid USB endpoint packet sizes");
            }
            this.maxPacketSizeIn = maxPacketSizeIn;
            this.maxPacketSizeOut = maxPacketSizeOut;
        }
    }

    interface ConnectionHandle {
        EndpointInfo endpoints();
        int bulkWrite(byte[] data, int timeoutMillis) throws Exception;
        byte[] bulkRead(int maxBytes, int timeoutMillis) throws Exception;
        void close();
    }

    interface Transport {
        boolean isAvailable();
        List<DeviceInfo> listDevices();
        boolean hasPermission(String systemKey);
        void requestPermission(String systemKey, Consumer<Boolean> callback);
        void cancelPermissionRequest();
        void setDetachMonitoring(boolean active);
        ConnectionHandle openConnection(String systemKey, int interfaceIndex, OpenCancellation cancellation) throws Exception;
        void runBackground(Runnable work);
        void runMain(Runnable work);
        void scheduleTimeout(Runnable work, long delayMillis);
        void cancelTimeout(Runnable work);
    }

    static final class Request {
        final String operation;
        final List<Filter> filters;
        final String deviceID;
        final String sessionID;
        final int interfaceIndex;
        final byte[] data;
        final int maxBytes;
        final int timeoutMillis;

        private Request(String operation, List<Filter> filters, String deviceID, String sessionID,
                        int interfaceIndex, byte[] data, int maxBytes, int timeoutMillis) {
            this.operation = operation;
            this.filters = filters;
            this.deviceID = deviceID;
            this.sessionID = sessionID;
            this.interfaceIndex = interfaceIndex;
            this.data = data;
            this.maxBytes = maxBytes;
            this.timeoutMillis = timeoutMillis;
        }

        static Request discover(List<Filter> filters) {
            if (filters == null || filters.isEmpty() || filters.size() > MAX_FILTERS) {
                throw new IllegalArgumentException("Discover requires 1 to 8 filters");
            }
            Set<Filter> unique = new LinkedHashSet<>();
            for (Filter f : filters) {
                if (f == null || !unique.add(f)) {
                    throw new IllegalArgumentException("Discover filters must be non-null and unique");
                }
            }
            return new Request(OP_DISCOVER, Collections.unmodifiableList(new ArrayList<>(unique)), "", "", 0, null, 0, 0);
        }

        static Request open(String deviceID, int interfaceIndex, int timeoutMillis) {
            if (deviceID == null || !DEVICE_ID_PATTERN.matcher(deviceID).matches()) {
                throw new IllegalArgumentException("Invalid USB device identifier");
            }
            if (interfaceIndex < 0 || interfaceIndex > MAX_INTERFACE_INDEX) {
                throw new IllegalArgumentException("Invalid USB interface index");
            }
            if (timeoutMillis < 0 || timeoutMillis > MAX_TIMEOUT_MILLIS) {
                throw new IllegalArgumentException("Invalid USB open timeout");
            }
            int effectiveTimeout = timeoutMillis == 0 ? DEFAULT_TIMEOUT_MILLIS : timeoutMillis;
            return new Request(OP_OPEN, null, deviceID, "", interfaceIndex, null, 0, effectiveTimeout);
        }

        static Request write(String sessionID, byte[] data, int timeoutMillis) {
            if (sessionID == null || !SESSION_ID_PATTERN.matcher(sessionID).matches()) {
                throw new IllegalArgumentException("Invalid USB session identifier");
            }
            if (data == null || data.length < 1 || data.length > MAX_TRANSFER_BYTES) {
                throw new IllegalArgumentException("Write data must be 1 to 4096 bytes");
            }
            if (timeoutMillis < 1 || timeoutMillis > MAX_TIMEOUT_MILLIS) {
                throw new IllegalArgumentException("Write timeout must be 1 to 5000 ms");
            }
            return new Request(OP_WRITE, null, "", sessionID, 0, Arrays.copyOf(data, data.length), 0, timeoutMillis);
        }

        static Request read(String sessionID, int maxBytes, int timeoutMillis) {
            if (sessionID == null || !SESSION_ID_PATTERN.matcher(sessionID).matches()) {
                throw new IllegalArgumentException("Invalid USB session identifier");
            }
            if (maxBytes < 1 || maxBytes > MAX_TRANSFER_BYTES) {
                throw new IllegalArgumentException("Read maxBytes must be 1 to 4096");
            }
            if (timeoutMillis < 1 || timeoutMillis > MAX_TIMEOUT_MILLIS) {
                throw new IllegalArgumentException("Read timeout must be 1 to 5000 ms");
            }
            return new Request(OP_READ, null, "", sessionID, 0, null, maxBytes, timeoutMillis);
        }

        static Request close(String sessionID) {
            if (sessionID == null || !SESSION_ID_PATTERN.matcher(sessionID).matches()) {
                throw new IllegalArgumentException("Invalid USB session identifier");
            }
            return new Request(OP_CLOSE, null, "", sessionID, 0, null, 0, 0);
        }
    }

    static final class Outcome {
        final String status;
        final String message;
        final String operation;
        final List<DeviceSummary> devices;
        final String sessionID;
        final int maxPacketSizeIn;
        final int maxPacketSizeOut;
        final int bytesTransferred;
        final byte[] data;
        final boolean closed;

        private Outcome(String status, String message, String operation, List<DeviceSummary> devices,
                        String sessionID, int maxPacketSizeIn, int maxPacketSizeOut,
                        int bytesTransferred, byte[] data, boolean closed) {
            this.status = status;
            this.message = message;
            this.operation = operation;
            this.devices = devices;
            this.sessionID = sessionID;
            this.maxPacketSizeIn = maxPacketSizeIn;
            this.maxPacketSizeOut = maxPacketSizeOut;
            this.bytesTransferred = bytesTransferred;
            this.data = data;
            this.closed = closed;
        }

        static Outcome completedDiscover(List<DeviceSummary> devices) {
            return new Outcome("completed", "", OP_DISCOVER, Collections.unmodifiableList(new ArrayList<>(devices)), "", 0, 0, 0, null, false);
        }

        static Outcome completedOpen(String sessionID, int maxPacketSizeIn, int maxPacketSizeOut) {
            return new Outcome("completed", "", OP_OPEN, null, sessionID, maxPacketSizeIn, maxPacketSizeOut, 0, null, false);
        }

        static Outcome completedWrite(int bytesTransferred) {
            return new Outcome("completed", "", OP_WRITE, null, "", 0, 0, bytesTransferred, null, false);
        }

        static Outcome completedRead(byte[] data) {
            return new Outcome("completed", "", OP_READ, null, "", 0, 0, 0, Arrays.copyOf(data, data.length), false);
        }

        static Outcome completedClose() {
            return new Outcome("completed", "", OP_CLOSE, null, "", 0, 0, 0, null, true);
        }

        static Outcome status(String status, String message) {
            return new Outcome(status, message == null ? "" : message, "", null, "", 0, 0, 0, null, false);
        }

        static Outcome denied(String message) { return status("denied", message); }
        static Outcome cancelled(String message) { return status("cancelled", message); }
        static Outcome unsupported(String message) { return status("unsupported", message); }
        static Outcome failed(String message) { return status("failed", message); }
    }

    private final class OneShot {
        private final Consumer<Outcome> callback;
        private final AtomicBoolean done = new AtomicBoolean(false);

        OneShot(Consumer<Outcome> callback) {
            this.callback = callback;
        }

        boolean isDone() {
            return done.get();
        }

        void settle(Outcome outcome) {
            if (!done.compareAndSet(false, true)) return;
            callback.accept(outcome);
        }

        void settleOnMain(Outcome outcome) {
            if (!done.compareAndSet(false, true)) return;
            transport.runMain(() -> callback.accept(outcome));
        }
    }

    private enum OpenPhase { CHECKING_PERMISSION, WAITING_FOR_PERMISSION, WAITING_FOR_RESUME, OPENING }

    static final class OpenCancellation {
        private volatile boolean cancelled;

        boolean isCancelled() {
            return cancelled;
        }

        synchronized void cancel() {
            cancelled = true;
        }

        // Serialize cancellation with the interface claim. Keep device lookup and open outside the lock.
        synchronized boolean claimIfActive(BooleanSupplier claim) {
            return !cancelled && claim.getAsBoolean();
        }
    }

    private static final class OpenTask {
        final String deviceID;
        final String systemKey;
        final int interfaceIndex;
        final int timeoutMillis;
        final OneShot sink;
        final OpenCancellation cancellation = new OpenCancellation();
        OpenPhase phase = OpenPhase.CHECKING_PERMISSION;
        Runnable timeout;

        OpenTask(String deviceID, String systemKey, int interfaceIndex, int timeoutMillis, OneShot sink) {
            this.deviceID = deviceID;
            this.systemKey = systemKey;
            this.interfaceIndex = interfaceIndex;
            this.timeoutMillis = timeoutMillis;
            this.sink = sink;
        }
    }

    private static final class Session {
        final String sessionID;
        final String deviceID;
        final String systemKey;
        final ConnectionHandle connection;
        final EndpointInfo endpoints;
        volatile boolean closed;
        OneShot inFlight;

        Session(String sessionID, String deviceID, String systemKey, ConnectionHandle connection, EndpointInfo endpoints) {
            this.sessionID = sessionID;
            this.deviceID = deviceID;
            this.systemKey = systemKey;
            this.connection = connection;
            this.endpoints = endpoints;
        }
    }

    private static final class ProcessKeys {
        static final SecureRandom RANDOM = new SecureRandom();
        static final SecretKeySpec DEVICE_KEY = createKey();

        private static SecretKeySpec createKey() {
            byte[] bytes = new byte[32];
            RANDOM.nextBytes(bytes);
            return new SecretKeySpec(bytes, "HmacSHA256");
        }
    }

    private final Transport transport;
    private final SecretKeySpec deviceKey;
    private final SecureRandom random;
    private final Map<String, String> deviceIDToSystemKey = new LinkedHashMap<>();
    private final Map<String, Session> sessions = new LinkedHashMap<>();
    private OpenTask activeOpen;
    private boolean detachMonitoringActive;
    private boolean foreground = true;
    private boolean disposed;

    USBPolicy(Transport transport) {
        this(transport, ProcessKeys.DEVICE_KEY, ProcessKeys.RANDOM);
    }

    USBPolicy(Transport transport, SecretKeySpec deviceKey, SecureRandom random) {
        this.transport = Objects.requireNonNull(transport, "transport");
        this.deviceKey = Objects.requireNonNull(deviceKey, "deviceKey");
        this.random = Objects.requireNonNull(random, "random");
    }

    int openSessionCount() {
        return sessions.size();
    }

    boolean isDetachMonitoringActive() {
        return detachMonitoringActive;
    }

    void perform(Request request, Consumer<Outcome> callback) {
        OneShot sink = new OneShot(Objects.requireNonNull(callback, "callback"));
        if (disposed) {
            sink.settle(Outcome.cancelled("USB accessory service was closed."));
            return;
        }
        if (!transport.isAvailable()) {
            sink.settle(Outcome.unsupported("USB host mode is unavailable on this device."));
            return;
        }
        if (request == null) {
            sink.settle(Outcome.failed("The USB request is invalid."));
            return;
        }
        switch (request.operation) {
            case OP_DISCOVER:
                performDiscover(request, sink);
                break;
            case OP_OPEN:
                performOpen(request, sink);
                break;
            case OP_WRITE:
                performWrite(request, sink);
                break;
            case OP_READ:
                performRead(request, sink);
                break;
            case OP_CLOSE:
                performClose(request, sink);
                break;
            default:
                sink.settle(Outcome.failed("Unsupported USB operation."));
        }
    }

    private void performDiscover(Request request, OneShot sink) {
        List<DeviceInfo> attached;
        try {
            attached = transport.listDevices();
        } catch (RuntimeException error) {
            sink.settle(Outcome.failed("Unable to enumerate attached USB devices."));
            return;
        }
        Map<String, String> nextMap = new LinkedHashMap<>();
        List<DeviceSummary> matched = new ArrayList<>();
        Set<String> seenIDs = new LinkedHashSet<>();
        if (attached != null) {
            for (DeviceInfo dev : attached) {
                if (dev == null || dev.systemKey == null || dev.systemKey.isEmpty()) continue;
                if (dev.vendorID < 0 || dev.vendorID > 0xFFFF || dev.productID < 0 || dev.productID > 0xFFFF
                    || dev.deviceClass < 0 || dev.deviceClass > 0xFF
                    || dev.interfaceCount < 0 || dev.interfaceCount > MAX_INTERFACE_INDEX) {
                    continue;
                }
                if (!matchesAny(request.filters, dev)) continue;
                String id = opaqueDeviceID(dev.systemKey);
                if (!seenIDs.add(id)) continue;
                nextMap.put(id, dev.systemKey);
                matched.add(new DeviceSummary(
                    id,
                    dev.vendorID,
                    dev.productID,
                    dev.deviceClass,
                    dev.interfaceCount,
                    dev.hasPermission,
                    sanitizeProductName(dev.productName)
                ));
                if (matched.size() >= MAX_DEVICES) break;
            }
        }
        // Keep mappings for open sessions and refresh discovered devices.
        for (Session session : sessions.values()) {
            nextMap.putIfAbsent(session.deviceID, session.systemKey);
        }
        deviceIDToSystemKey.clear();
        deviceIDToSystemKey.putAll(nextMap);
        sink.settle(Outcome.completedDiscover(matched));
    }

    private void performOpen(Request request, OneShot sink) {
        if (!foreground) {
            sink.settle(Outcome.cancelled("Return to the app to open the USB device."));
            return;
        }
        if (activeOpen != null) {
            sink.settle(Outcome.failed("Another USB device open request is already in progress."));
            return;
        }
        if (sessions.size() >= MAX_SESSIONS) {
            sink.settle(Outcome.failed("Maximum number of concurrent USB sessions reached."));
            return;
        }
        String systemKey = deviceIDToSystemKey.get(request.deviceID);
        if (systemKey == null || !isAttached(systemKey)) {
            if (systemKey != null) deviceIDToSystemKey.remove(request.deviceID);
            sink.settle(Outcome.failed("USB device is no longer attached."));
            return;
        }
        OpenTask task = new OpenTask(request.deviceID, systemKey, request.interfaceIndex, request.timeoutMillis, sink);
        activeOpen = task;
        updateDetachMonitoring();

        boolean permitted;
        try {
            permitted = transport.hasPermission(systemKey);
        } catch (RuntimeException error) {
            clearOpenTask(task);
            sink.settle(Outcome.failed("Unable to check USB device permission."));
            return;
        }

        if (permitted) {
            beginOpenConnection(task);
            return;
        }

        task.phase = OpenPhase.WAITING_FOR_PERMISSION;
        task.timeout = () -> {
            if (activeOpen != task || task.phase != OpenPhase.WAITING_FOR_PERMISSION) return;
            cancelOpenTask(task, Outcome.failed("USB permission request timed out."));
        };
        transport.scheduleTimeout(task.timeout, task.timeoutMillis);

        try {
            transport.requestPermission(systemKey, granted -> transport.runMain(() -> onPermissionDecision(task, Boolean.TRUE.equals(granted))));
        } catch (SecurityException error) {
            cancelOpenTask(task, Outcome.denied("USB device permission was denied."));
        } catch (RuntimeException error) {
            cancelOpenTask(task, Outcome.failed("Unable to request USB device permission."));
        }
    }

    private void onPermissionDecision(OpenTask task, boolean granted) {
        if (activeOpen != task || task.phase != OpenPhase.WAITING_FOR_PERMISSION) return;
        cancelPermissionTimeout(task);
        if (!granted) {
            clearOpenTask(task);
            task.sink.settle(Outcome.denied("USB device permission was denied."));
            return;
        }
        if (!isAttached(task.systemKey)) {
            clearOpenTask(task);
            task.sink.settle(Outcome.failed("USB device was detached."));
            return;
        }
        if (sessions.size() >= MAX_SESSIONS) {
            clearOpenTask(task);
            task.sink.settle(Outcome.failed("Maximum number of concurrent USB sessions reached."));
            return;
        }
        if (foreground) {
            beginOpenConnection(task);
        } else {
            task.phase = OpenPhase.WAITING_FOR_RESUME;
        }
    }

    private void beginOpenConnection(OpenTask task) {
        task.phase = OpenPhase.OPENING;
        transport.runBackground(() -> {
            if (task.cancellation.isCancelled()) return;
            ConnectionHandle handle = null;
            EndpointInfo endpoints = null;
            String errorStatus = null;
            String errorMessage = null;
            try {
                handle = transport.openConnection(task.systemKey, task.interfaceIndex, task.cancellation);
                if (handle == null) {
                    errorStatus = "failed";
                    errorMessage = "Unable to open USB device connection.";
                } else {
                    endpoints = handle.endpoints();
                    if (endpoints == null) {
                        handle.close();
                        handle = null;
                        errorStatus = "failed";
                        errorMessage = "USB interface does not expose bulk IN and OUT endpoints.";
                    }
                }
            } catch (SecurityException error) {
                closeQuietly(handle);
                handle = null;
                errorStatus = "denied";
                errorMessage = "USB device permission was denied.";
            } catch (IllegalArgumentException error) {
                closeQuietly(handle);
                handle = null;
                errorStatus = "failed";
                errorMessage = "Requested USB interface is unavailable.";
            } catch (Exception error) {
                closeQuietly(handle);
                handle = null;
                errorStatus = "failed";
                errorMessage = "Unable to open USB device or claim bulk interface.";
            }

            ConnectionHandle opened = handle;
            EndpointInfo info = endpoints;
            String status = errorStatus;
            String message = errorMessage;
            transport.runMain(() -> completeOpenConnection(task, opened, info, status, message));
        });
    }

    private void completeOpenConnection(OpenTask task, ConnectionHandle handle, EndpointInfo endpoints,
                                        String errorStatus, String errorMessage) {
        if (activeOpen != task || task.cancellation.isCancelled() || disposed || task.sink.isDone()) {
            closeQuietly(handle);
            return;
        }
        clearOpenTask(task);
        if (errorStatus != null) {
            closeQuietly(handle);
            task.sink.settle(Outcome.status(errorStatus, errorMessage));
            return;
        }
        if (!isAttached(task.systemKey)) {
            closeQuietly(handle);
            task.sink.settle(Outcome.failed("USB device was detached."));
            return;
        }
        if (sessions.size() >= MAX_SESSIONS) {
            closeQuietly(handle);
            task.sink.settle(Outcome.failed("Maximum number of concurrent USB sessions reached."));
            return;
        }
        String sessionID = newSessionID();
        Session session = new Session(sessionID, task.deviceID, task.systemKey, handle, endpoints);
        sessions.put(sessionID, session);
        updateDetachMonitoring();
        task.sink.settle(Outcome.completedOpen(sessionID, endpoints.maxPacketSizeIn, endpoints.maxPacketSizeOut));
    }

    private void performWrite(Request request, OneShot sink) {
        Session session = sessions.get(request.sessionID);
        if (session == null || session.closed) {
            sink.settle(Outcome.failed("USB session is not open."));
            return;
        }
        if (session.inFlight != null) {
            sink.settle(Outcome.failed("A USB transfer is already in progress on this session."));
            return;
        }
        session.inFlight = sink;
        byte[] payload = Arrays.copyOf(request.data, request.data.length);
        int timeout = request.timeoutMillis;
        transport.runBackground(() -> {
            Outcome outcome;
            try {
                if (session.closed) {
                    outcome = Outcome.failed("USB session was closed.");
                } else {
                    int transferred = session.connection.bulkWrite(payload, timeout);
                    if (session.closed) {
                        outcome = Outcome.failed("USB device was detached.");
                    } else if (transferred < 1) {
                        outcome = Outcome.failed("USB bulk write timed out or failed.");
                    } else if (transferred > payload.length) {
                        outcome = Outcome.failed("USB bulk write returned an invalid byte count.");
                    } else {
                        outcome = Outcome.completedWrite(transferred);
                    }
                }
            } catch (SecurityException error) {
                outcome = Outcome.denied("USB device permission was revoked.");
            } catch (Exception error) {
                outcome = Outcome.failed("USB bulk write failed.");
            }
            Outcome settled = outcome;
            transport.runMain(() -> {
                if (session.inFlight == sink) session.inFlight = null;
                sink.settle(settled);
            });
        });
    }

    private void performRead(Request request, OneShot sink) {
        Session session = sessions.get(request.sessionID);
        if (session == null || session.closed) {
            sink.settle(Outcome.failed("USB session is not open."));
            return;
        }
        if (session.inFlight != null) {
            sink.settle(Outcome.failed("A USB transfer is already in progress on this session."));
            return;
        }
        session.inFlight = sink;
        int maxBytes = request.maxBytes;
        int timeout = request.timeoutMillis;
        transport.runBackground(() -> {
            Outcome outcome;
            try {
                if (session.closed) {
                    outcome = Outcome.failed("USB session was closed.");
                } else {
                    byte[] received = session.connection.bulkRead(maxBytes, timeout);
                    if (session.closed) {
                        outcome = Outcome.failed("USB device was detached.");
                    } else if (received == null) {
                        outcome = Outcome.failed("USB bulk read timed out or failed.");
                    } else if (received.length > maxBytes) {
                        outcome = Outcome.failed("USB bulk read exceeded the requested byte limit.");
                    } else {
                        outcome = Outcome.completedRead(received);
                    }
                }
            } catch (SecurityException error) {
                outcome = Outcome.denied("USB device permission was revoked.");
            } catch (Exception error) {
                outcome = Outcome.failed("USB bulk read failed.");
            }
            Outcome settled = outcome;
            transport.runMain(() -> {
                if (session.inFlight == sink) session.inFlight = null;
                sink.settle(settled);
            });
        });
    }

    private void performClose(Request request, OneShot sink) {
        Session session = sessions.remove(request.sessionID);
        if (session == null) {
            sink.settle(Outcome.failed("USB session is not open."));
            return;
        }
        closeSession(session, Outcome.cancelled("USB session was closed."));
        updateDetachMonitoring();
        sink.settle(Outcome.completedClose());
    }

    /** Called on main when Android broadcasts ACTION_USB_DEVICE_DETACHED. */
    void onDeviceDetached(String systemKey) {
        if (disposed || systemKey == null || systemKey.isEmpty()) return;

        Iterator<Map.Entry<String, String>> deviceIt = deviceIDToSystemKey.entrySet().iterator();
        while (deviceIt.hasNext()) {
            if (systemKey.equals(deviceIt.next().getValue())) {
                deviceIt.remove();
            }
        }

        if (activeOpen != null && systemKey.equals(activeOpen.systemKey)) {
            cancelOpenTask(activeOpen, Outcome.failed("USB device was detached."));
        }

        List<Session> detached = new ArrayList<>();
        Iterator<Map.Entry<String, Session>> sessionIt = sessions.entrySet().iterator();
        while (sessionIt.hasNext()) {
            Session session = sessionIt.next().getValue();
            if (systemKey.equals(session.systemKey)) {
                sessionIt.remove();
                detached.add(session);
            }
        }
        for (Session session : detached) {
            closeSession(session, Outcome.failed("USB device was detached."));
        }
        updateDetachMonitoring();
    }

    /**
     * Called on main when the hosting activity pauses.
     *
     * <p>Android's USB permission dialog can pause the activity. End established
     * sessions and retain the permission request so it can finish after resume.
     */
    void onPause() {
        if (disposed) return;
        foreground = false;
        Outcome reason = Outcome.cancelled("USB accessory session ended because the app left the foreground.");
        if (activeOpen != null && activeOpen.phase != OpenPhase.WAITING_FOR_PERMISSION
                && activeOpen.phase != OpenPhase.WAITING_FOR_RESUME) {
            cancelOpenTask(activeOpen, reason);
        }
        closeSessions(reason);
        updateDetachMonitoring();
    }

    /** Called on main when the activity that requested permission resumes. */
    void onResume() {
        if (disposed) return;
        foreground = true;
        if (activeOpen != null && activeOpen.phase == OpenPhase.WAITING_FOR_RESUME) {
            beginOpenConnection(activeOpen);
        }
    }

    /** Called on main when the hosting activity stops or loses foreground ownership. */
    void onStop() {
        if (disposed) return;
        foreground = false;
        cancelAll(Outcome.cancelled("USB accessory session ended because the app left the foreground."));
    }

    /** Called on main when the hosting activity is destroyed or re-bound. */
    void dispose() {
        if (disposed) return;
        disposed = true;
        cancelAll(Outcome.cancelled("USB accessory service was disposed."));
        deviceIDToSystemKey.clear();
    }

    private void cancelAll(Outcome reason) {
        if (activeOpen != null) {
            cancelOpenTask(activeOpen, reason);
        }
        closeSessions(reason);
        updateDetachMonitoring();
    }

    private void cancelOpenTask(OpenTask task, Outcome reason) {
        task.cancellation.cancel();
        if (task.phase == OpenPhase.WAITING_FOR_PERMISSION) {
            transport.cancelPermissionRequest();
        }
        clearOpenTask(task);
        task.sink.settle(reason);
    }

    private void closeSessions(Outcome reason) {
        if (!sessions.isEmpty()) {
            List<Session> open = new ArrayList<>(sessions.values());
            sessions.clear();
            for (Session session : open) {
                closeSession(session, reason);
            }
        }
    }

    private void clearOpenTask(OpenTask task) {
        cancelPermissionTimeout(task);
        if (activeOpen == task) {
            activeOpen = null;
        }
        updateDetachMonitoring();
    }

    private void cancelPermissionTimeout(OpenTask task) {
        if (task.timeout != null) {
            transport.cancelTimeout(task.timeout);
            task.timeout = null;
        }
    }

    private void updateDetachMonitoring() {
        boolean needed = !disposed && (!sessions.isEmpty() || activeOpen != null);
        if (needed != detachMonitoringActive) {
            detachMonitoringActive = needed;
            transport.setDetachMonitoring(needed);
        }
    }

    private void closeSession(Session session, Outcome inFlightOutcome) {
        session.closed = true;
        OneShot pending = session.inFlight;
        session.inFlight = null;
        closeQuietly(session.connection);
        if (pending != null && inFlightOutcome != null) {
            pending.settle(inFlightOutcome);
        }
    }

    private static void closeQuietly(ConnectionHandle handle) {
        if (handle == null) return;
        try {
            handle.close();
        } catch (RuntimeException ignored) {
            // Best-effort close during teardown.
        }
    }

    private boolean isAttached(String systemKey) {
        try {
            List<DeviceInfo> attached = transport.listDevices();
            if (attached == null) return false;
            for (DeviceInfo dev : attached) {
                if (dev != null && systemKey.equals(dev.systemKey)) return true;
            }
            return false;
        } catch (RuntimeException error) {
            return false;
        }
    }

    private static boolean matchesAny(List<Filter> filters, DeviceInfo device) {
        for (Filter filter : filters) {
            if (filter.matches(device)) return true;
        }
        return false;
    }

    String opaqueDeviceID(String systemKey) {
        try {
            Mac mac = Mac.getInstance("HmacSHA256");
            mac.init(deviceKey);
            byte[] digest = mac.doFinal(("device:" + systemKey).getBytes(StandardCharsets.UTF_8));
            return formatHex("usb-", digest, 16);
        } catch (GeneralSecurityException error) {
            throw new IllegalStateException("HmacSHA256 unavailable", error);
        }
    }

    private String newSessionID() {
        byte[] bytes = new byte[16];
        random.nextBytes(bytes);
        return formatHex("usbs-", bytes, 16);
    }

    private static String formatHex(String prefix, byte[] bytes, int length) {
        StringBuilder out = new StringBuilder(prefix.length() + length * 2);
        out.append(prefix);
        for (int i = 0; i < length; i++) {
            out.append(Character.forDigit((bytes[i] >> 4) & 0xF, 16));
            out.append(Character.forDigit(bytes[i] & 0xF, 16));
        }
        return out.toString();
    }

    /** Strips control characters, trims, and caps at 128 UTF-8 bytes without splitting code points. */
    static String sanitizeProductName(String raw) {
        if (raw == null || raw.isEmpty()) return "";
        StringBuilder cleaned = new StringBuilder(Math.min(raw.length(), MAX_PRODUCT_NAME_BYTES));
        for (int i = 0; i < raw.length(); ) {
            int cp = raw.codePointAt(i);
            i += Character.charCount(cp);
            if (Character.isISOControl(cp) || cp == 0x7F) continue;
            cleaned.appendCodePoint(cp);
        }
        String trimmed = cleaned.toString().trim();
        if (trimmed.isEmpty()) return "";
        StringBuilder bounded = new StringBuilder(Math.min(trimmed.length(), MAX_PRODUCT_NAME_BYTES));
        int bytes = 0;
        for (int i = 0; i < trimmed.length(); ) {
            int cp = trimmed.codePointAt(i);
            int cpBytes = utf8Length(cp);
            if (bytes + cpBytes > MAX_PRODUCT_NAME_BYTES) break;
            bounded.appendCodePoint(cp);
            bytes += cpBytes;
            i += Character.charCount(cp);
        }
        return bounded.toString().trim();
    }

    private static int utf8Length(int codePoint) {
        if (codePoint <= 0x7F) return 1;
        if (codePoint <= 0x7FF) return 2;
        if (codePoint <= 0xFFFF) return 3;
        return 4;
    }

    /** Strict RFC 4648 base64 encoder compatible with Android API 24+ and JDK 11+. */
    static String encodeBase64(byte[] data) {
        if (data == null || data.length == 0) return "";
        int outLen = ((data.length + 2) / 3) * 4;
        char[] out = new char[outLen];
        int i = 0, o = 0;
        while (i + 3 <= data.length) {
            int n = ((data[i] & 0xFF) << 16) | ((data[i + 1] & 0xFF) << 8) | (data[i + 2] & 0xFF);
            out[o++] = BASE64_ENCODE[(n >>> 18) & 0x3F];
            out[o++] = BASE64_ENCODE[(n >>> 12) & 0x3F];
            out[o++] = BASE64_ENCODE[(n >>> 6) & 0x3F];
            out[o++] = BASE64_ENCODE[n & 0x3F];
            i += 3;
        }
        int rem = data.length - i;
        if (rem == 1) {
            int n = (data[i] & 0xFF) << 16;
            out[o++] = BASE64_ENCODE[(n >>> 18) & 0x3F];
            out[o++] = BASE64_ENCODE[(n >>> 12) & 0x3F];
            out[o++] = '=';
            out[o++] = '=';
        } else if (rem == 2) {
            int n = ((data[i] & 0xFF) << 16) | ((data[i + 1] & 0xFF) << 8);
            out[o++] = BASE64_ENCODE[(n >>> 18) & 0x3F];
            out[o++] = BASE64_ENCODE[(n >>> 12) & 0x3F];
            out[o++] = BASE64_ENCODE[(n >>> 6) & 0x3F];
            out[o++] = '=';
        }
        return new String(out);
    }

    /** Strict RFC 4648 base64 decoder bounded to maxDecodedBytes. */
    static byte[] decodeBase64(String text, int maxDecodedBytes) {
        if (text == null) throw new IllegalArgumentException("Missing base64 payload");
        int len = text.length();
        if (len == 0) return new byte[0];
        if ((len & 3) != 0) throw new IllegalArgumentException("Invalid base64 length");
        int maxEncoded = ((maxDecodedBytes + 2) / 3) * 4;
        if (len > maxEncoded) throw new IllegalArgumentException("Base64 payload exceeds byte limit");
        int pad = 0;
        if (text.charAt(len - 1) == '=') pad++;
        if (text.charAt(len - 2) == '=') pad++;
        int outLen = (len / 4) * 3 - pad;
        if (outLen > maxDecodedBytes) throw new IllegalArgumentException("Decoded payload exceeds byte limit");
        byte[] out = new byte[outLen];
        int o = 0;
        for (int i = 0; i < len; i += 4) {
            int c0 = base64Value(text.charAt(i));
            int c1 = base64Value(text.charAt(i + 1));
            boolean last = (i + 4 == len);
            char ch2 = text.charAt(i + 2);
            char ch3 = text.charAt(i + 3);
            if (last && ch2 == '=' && ch3 == '=') {
                if ((c1 & 0x0F) != 0) throw new IllegalArgumentException("Non-canonical base64 padding");
                out[o++] = (byte) ((c0 << 2) | (c1 >>> 4));
            } else if (last && ch3 == '=') {
                int c2 = base64Value(ch2);
                if ((c2 & 0x03) != 0) throw new IllegalArgumentException("Non-canonical base64 padding");
                out[o++] = (byte) ((c0 << 2) | (c1 >>> 4));
                out[o++] = (byte) (((c1 & 0x0F) << 4) | (c2 >>> 2));
            } else {
                int c2 = base64Value(ch2);
                int c3 = base64Value(ch3);
                int n = (c0 << 18) | (c1 << 12) | (c2 << 6) | c3;
                out[o++] = (byte) (n >>> 16);
                out[o++] = (byte) (n >>> 8);
                out[o++] = (byte) n;
            }
        }
        return out;
    }

    private static int base64Value(char c) {
        if (c >= 128 || BASE64_DECODE[c] < 0) {
            throw new IllegalArgumentException("Invalid base64 character");
        }
        return BASE64_DECODE[c];
    }
}
