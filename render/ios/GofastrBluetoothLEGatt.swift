import Foundation

/// Bounded foreground GATT session table and one-shot characteristic operations
/// on the main thread.
final class MobileBluetoothLEGattCoordinator {
    final class Session {
        let owner: AnyHashable
        let peripheralID: UUID
        let peripheral: MobileBluetoothPeripheral
        var id: String?
        var connected = false
        var connectionInitiated = false
        var closed = false
        var discoveredServices: [MobileBluetoothService] = []
        var serviceIndexByUUID: [String: MobileBluetoothService] = [:]

        init(owner: AnyHashable, peripheralID: UUID, peripheral: MobileBluetoothPeripheral) {
            self.owner = owner
            self.peripheralID = peripheralID
            self.peripheral = peripheral
        }

        func findCharacteristic(serviceUUID: String, characteristicUUID: String) -> MobileBluetoothCharacteristic? {
            guard let service = serviceIndexByUUID[serviceUUID] else { return nil }
            for ch in service.characteristics {
                if MobileBluetoothLEUUID.canonical128Bit(ch.uuidString) == characteristicUUID {
                    return ch
                }
            }
            return nil
        }
    }

    private final class GattTask {
        let token = UUID()
        let operation: String
        let owner: AnyHashable
        let request: MobileBluetoothLERequest
        let isForeground: () -> Bool
        let completion: (MobileServiceResult) -> Void
        var awaitingPermission: Bool
        var started = false
        var settled = false
        var waitingForDisconnect = false
        var session: Session?
        var timer: MobileBluetoothTimer?
        var readinessTimer: MobileBluetoothTimer?
        var pendingCharacteristicServiceUUIDs: Set<String> = []
        var filteredServices: [(uuid: String, service: MobileBluetoothService)] = []
        var waitingForWriteWithoutResponseReady = false
        var pendingWriteData: Data?
        var pendingWriteCharacteristic: MobileBluetoothCharacteristic?
        var notifyingCharacteristic: MobileBluetoothCharacteristic?
        var notificationsEnabled = false
        var notificationOutcome: MobileServiceResult?
        var notifications: [MobileBluetoothLENotification] = []

        init(operation: String, owner: AnyHashable, request: MobileBluetoothLERequest,
             awaitingPermission: Bool, isForeground: @escaping () -> Bool,
             completion: @escaping (MobileServiceResult) -> Void) {
            self.operation = operation
            self.owner = owner
            self.request = request
            self.awaitingPermission = awaitingPermission
            self.isForeground = isForeground
            self.completion = completion
        }
    }

    private let authorizationCheck: () -> MobileBluetoothAuthorization
    private let lookupPeripheral: (String) -> (UUID, MobileBluetoothPeripheral?)?
    private let scheduleTimer: MobileBluetoothTimerScheduler
    private let nowNanos: () -> Int64
    private let cancelPeripheralConnection: (MobileBluetoothPeripheral) -> Bool
    private let releaseStaleConnection: (UUID) -> Void
    private let connectPeripheral: (MobileBluetoothPeripheral) -> Void
    private let retrievePeripheral: (UUID) -> MobileBluetoothPeripheral?
    private let currentCentralState: () -> MobileBluetoothCentralState
    private let currentCentralAuth: () -> MobileBluetoothAuthorization

    private var sessions: [String: Session] = [:]
    private var disconnectingPeripheralIDs: Set<UUID> = []
    private var activeTask: GattTask?

    init(
        authorizationCheck: @escaping () -> MobileBluetoothAuthorization,
        lookupPeripheral: @escaping (String) -> (UUID, MobileBluetoothPeripheral?)?,
        scheduleTimer: @escaping MobileBluetoothTimerScheduler,
        nowNanos: @escaping () -> Int64,
        connectPeripheral: @escaping (MobileBluetoothPeripheral) -> Void,
        cancelPeripheralConnection: @escaping (MobileBluetoothPeripheral) -> Bool,
        releaseStaleConnection: @escaping (UUID) -> Void = { _ in },
        retrievePeripheral: @escaping (UUID) -> MobileBluetoothPeripheral?,
        currentCentralState: @escaping () -> MobileBluetoothCentralState,
        currentCentralAuth: @escaping () -> MobileBluetoothAuthorization
    ) {
        self.authorizationCheck = authorizationCheck
        self.lookupPeripheral = lookupPeripheral
        self.scheduleTimer = scheduleTimer
        self.nowNanos = nowNanos
        self.connectPeripheral = connectPeripheral
        self.cancelPeripheralConnection = cancelPeripheralConnection
        self.releaseStaleConnection = releaseStaleConnection
        self.retrievePeripheral = retrievePeripheral
        self.currentCentralState = currentCentralState
        self.currentCentralAuth = currentCentralAuth
    }

    static func handles(_ operation: String) -> Bool {
        switch operation {
        case "connect", "disconnect", "read", "write", "read-notifications":
            return true
        default:
            return false
        }
    }

    var isBusy: Bool { activeTask != nil }
    var activeSessionCount: Int { sessions.count }
    var isAwaitingPermission: Bool { activeTask?.awaitingPermission == true && activeTask?.started == false }

    func hasSession(_ sessionID: String) -> Bool {
        guard let session = sessions[sessionID] else { return false }
        return !session.closed && session.connected
    }

    @discardableResult
    func perform(_ request: MobileBluetoothLERequest,
                 owner: AnyHashable,
                 awaitingPermission: Bool,
                 isForeground: @escaping () -> Bool,
                 completion: @escaping (MobileServiceResult) -> Void) -> UUID? {
        guard activeTask == nil else {
            completion(MobileServiceResult(status: "failed", message: "A Bluetooth operation is already running."))
            return nil
        }
        let task = GattTask(
            operation: request.operation,
            owner: owner,
            request: request,
            awaitingPermission: awaitingPermission,
            isForeground: isForeground,
            completion: completion
        )
        activeTask = task
        advance(task)
        return activeTask === task ? task.token : nil
    }

    func resume() {
        guard let task = activeTask, !task.settled, !task.started else { return }
        if currentCentralState() == .poweredOn {
            advance(task)
        }
    }

    func suspend(preservePermissionPrompt: Bool) {
        if preservePermissionPrompt && isAwaitingPermission {
            return
        }
        _ = cancel()
        closeAllSessions()
    }

    @discardableResult
    func cancel(token: UUID? = nil) -> Bool {
        guard let task = activeTask, !task.settled else { return false }
        if let token, task.token != token { return false }
        // Closing the task's session prevents a late peripheral callback from
        // settling a subsequent retry on the same characteristic.
        if let session = task.session {
            closeSession(session)
        }
        finish(task, outcome: MobileBluetoothLEController.cancelled())
        return true
    }

    func ownerLost(_ owner: AnyHashable) {
        if let task = activeTask, !task.settled, task.owner == owner {
            _ = cancel(token: task.token)
        }
        let owned = sessions.values.filter { $0.owner == owner }
        for session in owned {
            closeSession(session)
        }
    }

    func closeAllSessions() {
        let open = Array(sessions.values)
        for session in open {
            closeSession(session)
        }
    }

    func dispose() {
        if let task = activeTask {
            task.timer?.invalidate()
            task.timer = nil
            task.readinessTimer?.invalidate()
            task.readinessTimer = nil
            activeTask = nil
            if let session = task.session {
                closeSession(session)
            }
            if !task.settled {
                task.settled = true
                task.completion(MobileBluetoothLEController.cancelled())
            }
        }
        closeAllSessions()
        disconnectingPeripheralIDs.removeAll()
    }

    func handleStateChange(_ state: MobileBluetoothCentralState) {
        if let task = activeTask, !task.settled, state != .unknown {
            task.awaitingPermission = false
        }
        switch state {
        case .unsupported:
            closeAllSessions()
            disconnectingPeripheralIDs.removeAll()
            if let task = activeTask, !task.settled {
                if let session = task.session { closeSession(session) }
                finish(task, outcome: MobileBluetoothLEController.unsupported())
            }
        case .unauthorized:
            closeAllSessions()
            disconnectingPeripheralIDs.removeAll()
            if let task = activeTask, !task.settled {
                if let session = task.session { closeSession(session) }
                finish(task, outcome: MobileBluetoothLEController.denied())
            }
        case .poweredOff:
            closeAllSessions()
            disconnectingPeripheralIDs.removeAll()
            if let task = activeTask, !task.settled {
                if let session = task.session { closeSession(session) }
                finish(task, outcome: MobileBluetoothLEController.unavailable())
            }
        case .resetting:
            closeAllSessions()
            disconnectingPeripheralIDs.removeAll()
            if let task = activeTask, !task.settled {
                if task.started {
                    if let session = task.session { closeSession(session) }
                    finish(task, outcome: MobileBluetoothLEController.unavailable())
                } else {
                    advance(task)
                }
            }
        case .unknown:
            break
        case .poweredOn:
            if let task = activeTask, !task.settled, !task.started {
                advance(task)
            }
        }
    }

    func handleConnect(_ peripheral: MobileBluetoothPeripheral) {
        guard let task = activeTask, !task.settled, task.operation == "connect",
              !task.waitingForDisconnect,
              let session = task.session, !session.closed,
              session.peripheral === peripheral || session.peripheralID == peripheral.identifier else { return }
        session.connected = true
        installPeripheralCallbacks(for: session)
        let filter = (task.request.serviceUUIDs ?? []).isEmpty ? nil : task.request.serviceUUIDs
        session.peripheral.discoverServices(filter)
    }

    func handleFailToConnect(_ peripheral: MobileBluetoothPeripheral, error: Error?) {
        _ = error
        guard let task = activeTask, !task.settled, task.operation == "connect",
              !task.waitingForDisconnect,
              let session = task.session, !session.closed,
              session.peripheral === peripheral || session.peripheralID == peripheral.identifier else { return }
        closeSession(session, initiatedByRemote: true)
        finish(task, outcome: checkedOutcome(MobileServiceResult(status: "failed", message: "The Bluetooth connection failed.")))
    }

    func handleDisconnect(_ peripheral: MobileBluetoothPeripheral, error: Error?) {
        _ = error
        if disconnectingPeripheralIDs.remove(peripheral.identifier) != nil {
            if let task = activeTask, !task.settled, task.operation == "connect",
               task.waitingForDisconnect, let session = task.session, !session.closed,
               session.peripheralID == peripheral.identifier {
                task.waitingForDisconnect = false
                session.connectionInitiated = true
                connectPeripheral(session.peripheral)
            }
            return
        }
        let matchingSessions = sessions.values.filter { $0.peripheral === peripheral || $0.peripheralID == peripheral.identifier }
        var affectedTask: GattTask?
        var wasConnected = false
        if let task = activeTask, !task.settled, let taskSession = task.session,
           !taskSession.closed,
           taskSession.peripheral === peripheral || taskSession.peripheralID == peripheral.identifier {
            affectedTask = task
            wasConnected = taskSession.connected
            closeSession(taskSession, initiatedByRemote: true)
        }
        for session in matchingSessions {
            closeSession(session, initiatedByRemote: true)
        }
        if let task = affectedTask {
            let message = (task.operation == "connect" && !wasConnected)
                ? "The Bluetooth connection failed."
                : "The Bluetooth device disconnected."
            finish(task, outcome: checkedOutcome(MobileServiceResult(status: "failed", message: message)))
        }
    }

    private func advance(_ task: GattTask) {
        guard activeTask === task, !task.settled else { return }
        let state = currentCentralState()
        switch state {
        case .unsupported:
            finish(task, outcome: MobileBluetoothLEController.unsupported())
        case .unauthorized:
            finish(task, outcome: MobileBluetoothLEController.denied())
        case .poweredOff:
            closeAllSessions()
            finish(task, outcome: MobileBluetoothLEController.unavailable())
        case .unknown, .resetting:
            if !task.awaitingPermission && task.readinessTimer == nil {
                let timeoutMillis = effectiveReadinessMillis(for: task)
                task.readinessTimer = scheduleTimer(TimeInterval(timeoutMillis) / 1000.0) { [weak self, weak task] in
                    guard let self, let task, self.activeTask === task, !task.settled, !task.started else { return }
                    self.finish(task, outcome: self.checkedOutcome(MobileBluetoothLEController.unavailable()))
                }
            }
        case .poweredOn:
            task.awaitingPermission = false
            task.readinessTimer?.invalidate()
            task.readinessTimer = nil
            let auth = effectiveAuthorization()
            if auth == .denied || auth == .restricted {
                finish(task, outcome: MobileBluetoothLEController.denied())
                return
            }
            guard task.isForeground() else { return }
            guard !task.started else { return }
            task.started = true
            start(task)
        }
    }

    private func effectiveReadinessMillis(for task: GattTask) -> Int {
        if let duration = task.request.durationMillis, duration > 0 {
            return duration
        }
        if let timeout = task.request.timeoutMillis, timeout > 0 {
            return timeout
        }
        return MobileBluetoothLEBounds.defaultTimeoutMillis
    }

    private func start(_ task: GattTask) {
        switch task.operation {
        case "connect": startConnect(task)
        case "disconnect": startDisconnect(task)
        case "read": startRead(task)
        case "write": startWrite(task)
        case "read-notifications": startReadNotifications(task)
        default:
            finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth GATT operation is invalid."))
        }
    }

    private func startConnect(_ task: GattTask) {
        guard sessions.count < MobileBluetoothLEBounds.maxSessions else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "Too many active Bluetooth sessions. Disconnect an existing session first."))
            return
        }
        guard let deviceID = task.request.deviceID,
              let known = lookupPeripheral(deviceID) else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "Unknown Bluetooth device. Scan again before connecting."))
            return
        }
        if sessions.values.contains(where: { !$0.closed && $0.peripheralID == known.0 }) {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "This Bluetooth device already has an active session. Disconnect it first."))
            return
        }
        let peripheral = known.1 ?? retrievePeripheral(known.0)
        guard let peripheral else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "Unknown Bluetooth device. Scan again before connecting."))
            return
        }
        let session = Session(owner: task.owner, peripheralID: known.0, peripheral: peripheral)
        task.session = session
        let timeoutMillis = effectiveTimeoutMillis(task.request.timeoutMillis)
        task.timer = scheduleTimer(TimeInterval(timeoutMillis) / 1000.0) { [weak self, weak task] in
            guard let self, let task, self.activeTask === task, !task.settled else { return }
            task.waitingForDisconnect = false
            self.closeSession(session)
            self.finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth connection timed out."))
        }
        if disconnectingPeripheralIDs.contains(known.0) {
            if peripheral.isDisconnected {
                disconnectingPeripheralIDs.remove(known.0)
                releaseStaleConnection(known.0)
            } else {
                task.waitingForDisconnect = true
                return
            }
        }
        session.connectionInitiated = true
        connectPeripheral(peripheral)
    }

    private func startDisconnect(_ task: GattTask) {
        guard let sid = task.request.sessionID,
              let session = sessions.removeValue(forKey: sid) else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth session is not connected."))
            return
        }
        closeSession(session)
        finish(task, outcome: checkedOutcome(MobileServiceResult(status: "completed", bluetoothLE: MobileBluetoothLEResult())))
    }

    private func startRead(_ task: GattTask) {
        guard let session = activeSession(for: task) else { return }
        guard let serviceUUID = task.request.serviceUUID,
              let charUUID = task.request.characteristicUUID,
              let ch = session.findCharacteristic(serviceUUID: serviceUUID, characteristicUUID: charUUID) else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "The requested Bluetooth service or characteristic was not found."))
            return
        }
        guard ch.properties.contains(.read) else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth characteristic is not readable."))
            return
        }
        task.session = session
        let timeoutMillis = effectiveTimeoutMillis(task.request.timeoutMillis)
        task.timer = scheduleTimer(TimeInterval(timeoutMillis) / 1000.0) { [weak self, weak task] in
            guard let self, let task, self.activeTask === task, !task.settled else { return }
            self.closeSession(session)
            self.finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth read timed out."))
        }
        session.peripheral.readValue(for: ch)
    }

    private func startWrite(_ task: GattTask) {
        guard let session = activeSession(for: task) else { return }
        guard let serviceUUID = task.request.serviceUUID,
              let charUUID = task.request.characteristicUUID,
              let ch = session.findCharacteristic(serviceUUID: serviceUUID, characteristicUUID: charUUID) else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "The requested Bluetooth service or characteristic was not found."))
            return
        }
        guard let rawData = task.request.data,
              let payload = Data(base64Encoded: rawData),
              (1...MobileBluetoothLEBounds.maxValueBytes).contains(payload.count) else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth write payload is invalid."))
            return
        }
        let withoutResponse = task.request.withoutResponse == true
        if withoutResponse {
            guard ch.properties.contains(.writeWithoutResponse) else {
                finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth characteristic does not support write without response."))
                return
            }
            let maxLen = session.peripheral.maximumWriteValueLength(withoutResponse: true)
            if maxLen > 0 && payload.count > maxLen {
                finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth write exceeds the peripheral's write-without-response limit."))
                return
            }
            task.session = session
            if session.peripheral.canSendWriteWithoutResponse {
                session.peripheral.writeValue(payload, for: ch, withoutResponse: true)
                finish(task, outcome: checkedOutcome(MobileServiceResult(status: "completed", bluetoothLE: MobileBluetoothLEResult())))
                return
            }
            task.waitingForWriteWithoutResponseReady = true
            task.pendingWriteData = payload
            task.pendingWriteCharacteristic = ch
            let timeoutMillis = effectiveTimeoutMillis(task.request.timeoutMillis)
            task.timer = scheduleTimer(TimeInterval(timeoutMillis) / 1000.0) { [weak self, weak task] in
                guard let self, let task, self.activeTask === task, !task.settled else { return }
                self.closeSession(session)
                self.finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth write timed out."))
            }
            return
        }
        guard ch.properties.contains(.write) else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth characteristic does not support write with response."))
            return
        }
        task.session = session
        let timeoutMillis = effectiveTimeoutMillis(task.request.timeoutMillis)
        task.timer = scheduleTimer(TimeInterval(timeoutMillis) / 1000.0) { [weak self, weak task] in
            guard let self, let task, self.activeTask === task, !task.settled else { return }
            self.closeSession(session)
            self.finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth write timed out."))
        }
        session.peripheral.writeValue(payload, for: ch, withoutResponse: false)
    }

    private func startReadNotifications(_ task: GattTask) {
        guard let session = activeSession(for: task) else { return }
        guard let serviceUUID = task.request.serviceUUID,
              let charUUID = task.request.characteristicUUID,
              let ch = session.findCharacteristic(serviceUUID: serviceUUID, characteristicUUID: charUUID) else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "The requested Bluetooth service or characteristic was not found."))
            return
        }
        guard ch.properties.contains(.notify) || ch.properties.contains(.indicate) else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth characteristic does not support notifications."))
            return
        }
        guard let durationMillis = task.request.durationMillis,
              (1...MobileBluetoothLEBounds.maxNotificationMillis).contains(durationMillis) else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "Invalid Bluetooth notification window."))
            return
        }
        task.session = session
        task.notifyingCharacteristic = ch
        task.timer = scheduleTimer(TimeInterval(durationMillis) / 1000.0) { [weak self, weak task] in
            guard let self, let task, self.activeTask === task, !task.settled, task.notificationOutcome == nil else { return }
            if !task.notificationsEnabled {
                self.closeSession(session)
                self.finish(task, outcome: MobileServiceResult(status: "failed", message: "Enabling Bluetooth notifications timed out."))
                return
            }
            self.completeNotifications(task)
        }
        session.peripheral.setNotifyValue(true, for: ch)
    }

    private func activeSession(for task: GattTask) -> Session? {
        guard let sid = task.request.sessionID,
              let session = sessions[sid],
              !session.closed, session.connected else {
            finish(task, outcome: MobileServiceResult(status: "failed", message: "The Bluetooth session is not connected."))
            return nil
        }
        return session
    }

    private func installPeripheralCallbacks(for session: Session) {
        session.peripheral.onDiscoverServices = { [weak self, weak session] error in
            guard let self, let session else { return }
            self.handleDiscoverServices(session: session, error: error)
        }
        session.peripheral.onDiscoverCharacteristics = { [weak self, weak session] service, error in
            guard let self, let session else { return }
            self.handleDiscoverCharacteristics(session: session, service: service, error: error)
        }
        session.peripheral.onUpdateValue = { [weak self, weak session] ch, value, error in
            guard let self, let session else { return }
            self.handleUpdateValue(session: session, characteristic: ch, value: value, error: error)
        }
        session.peripheral.onWriteValue = { [weak self, weak session] ch, error in
            guard let self, let session else { return }
            self.handleWriteValue(session: session, characteristic: ch, error: error)
        }
        session.peripheral.onUpdateNotificationState = { [weak self, weak session] ch, isNotifying, error in
            guard let self, let session else { return }
            self.handleUpdateNotificationState(session: session, characteristic: ch, isNotifying: isNotifying, error: error)
        }
        session.peripheral.onReadyToSendWriteWithoutResponse = { [weak self, weak session] in
            guard let self, let session else { return }
            self.handleReadyToSendWriteWithoutResponse(session: session)
        }
    }

    private func handleDiscoverServices(session: Session, error: Error?) {
        guard !session.closed, let task = activeTask, !task.settled,
              task.session === session, task.operation == "connect" else { return }
        if error != nil {
            closeSession(session)
            finish(task, outcome: checkedOutcome(MobileServiceResult(status: "failed", message: "Bluetooth service discovery failed.")))
            return
        }
        let filter = Set(task.request.serviceUUIDs ?? [])
        var seen = Set<String>()
        var kept: [(uuid: String, service: MobileBluetoothService)] = []
        for service in session.peripheral.services {
            if kept.count >= MobileBluetoothLEBounds.maxServices { break }
            guard let canonical = MobileBluetoothLEUUID.canonical128Bit(service.uuidString) else { continue }
            if !filter.isEmpty && !filter.contains(canonical) { continue }
            guard seen.insert(canonical).inserted else { continue }
            kept.append((uuid: canonical, service: service))
        }
        task.filteredServices = kept
        if kept.isEmpty {
            finalizeConnect(task, session: session)
            return
        }
        task.pendingCharacteristicServiceUUIDs = Set(kept.map(\.uuid))
        for entry in kept {
            session.peripheral.discoverCharacteristics(for: entry.service)
        }
    }

    private func handleDiscoverCharacteristics(session: Session, service: MobileBluetoothService, error: Error?) {
        guard !session.closed, let task = activeTask, !task.settled,
              task.session === session, task.operation == "connect" else { return }
        if error != nil {
            closeSession(session)
            finish(task, outcome: checkedOutcome(MobileServiceResult(status: "failed", message: "Bluetooth service discovery failed.")))
            return
        }
        if let canonical = MobileBluetoothLEUUID.canonical128Bit(service.uuidString) {
            task.pendingCharacteristicServiceUUIDs.remove(canonical)
        }
        if task.pendingCharacteristicServiceUUIDs.isEmpty {
            finalizeConnect(task, session: session)
        }
    }

    private func finalizeConnect(_ task: GattTask, session: Session) {
        var servicesOut: [MobileBluetoothLEService] = []
        session.discoveredServices = []
        session.serviceIndexByUUID = [:]
        for entry in task.filteredServices {
            var charUUIDs: [String] = []
            var seenChars = Set<String>()
            for ch in entry.service.characteristics {
                if charUUIDs.count >= MobileBluetoothLEBounds.maxCharacteristics { break }
                guard let canonical = MobileBluetoothLEUUID.canonical128Bit(ch.uuidString) else { continue }
                if seenChars.insert(canonical).inserted {
                    charUUIDs.append(canonical)
                }
            }
            session.discoveredServices.append(entry.service)
            session.serviceIndexByUUID[entry.uuid] = entry.service
            servicesOut.append(MobileBluetoothLEService(uuid: entry.uuid, characteristicUUIDs: charUUIDs))
        }
        let sid = Self.newSessionID()
        let completed = MobileServiceResult(
            status: "completed",
            bluetoothLE: MobileBluetoothLEResult(sessionID: sid, services: servicesOut)
        )
        let checked = checkedOutcome(completed)
        if checked.status != "completed" {
            closeSession(session)
            finish(task, outcome: checked)
            return
        }
        session.id = sid
        sessions[sid] = session
        finish(task, outcome: checked)
    }

    private func handleUpdateValue(session: Session, characteristic: MobileBluetoothCharacteristic, value: Data?, error: Error?) {
        guard !session.closed, let task = activeTask, !task.settled, task.session === session else { return }
        guard matchesCharacteristic(characteristic, serviceUUID: task.request.serviceUUID, charUUID: task.request.characteristicUUID) else { return }
        if task.operation == "read" {
            if error != nil {
                finish(task, outcome: checkedOutcome(MobileServiceResult(status: "failed", message: "The Bluetooth read failed.")))
                return
            }
            let bytes = value ?? Data()
            guard bytes.count <= MobileBluetoothLEBounds.maxValueBytes else {
                finish(task, outcome: checkedOutcome(MobileServiceResult(status: "failed", message: "The Bluetooth characteristic value exceeds the size limit.")))
                return
            }
            let result = MobileServiceResult(
                status: "completed",
                bluetoothLE: MobileBluetoothLEResult(data: bytes.base64EncodedString())
            )
            finish(task, outcome: checkedOutcome(result))
            return
        }
        if task.operation == "read-notifications" {
            guard task.notificationOutcome == nil else { return }
            if error != nil {
                let failure = MobileServiceResult(status: "failed", message: "A Bluetooth notification failed.")
                if task.notificationsEnabled {
                    disableNotifications(task, outcome: failure)
                } else {
                    closeSession(session)
                    finish(task, outcome: checkedOutcome(failure))
                }
                return
            }
            let bytes = value ?? Data()
            if bytes.count > MobileBluetoothLEBounds.maxValueBytes {
                let failure = MobileServiceResult(status: "failed", message: "A Bluetooth notification exceeded the size limit.")
                if task.notificationsEnabled {
                    disableNotifications(task, outcome: failure)
                } else {
                    closeSession(session)
                    finish(task, outcome: checkedOutcome(failure))
                }
                return
            }
            let maxCount = task.request.maxNotifications ?? MobileBluetoothLEBounds.maxNotifications
            if task.notifications.count < maxCount {
                let ts = max(0, nowNanos())
                task.notifications.append(MobileBluetoothLENotification(
                    data: bytes.base64EncodedString(),
                    timestampNanos: ts
                ))
            }
            if task.notificationsEnabled && task.notifications.count >= maxCount {
                completeNotifications(task)
            }
        }
    }

    private func handleWriteValue(session: Session, characteristic: MobileBluetoothCharacteristic, error: Error?) {
        guard !session.closed, let task = activeTask, !task.settled,
              task.session === session, task.operation == "write",
              task.request.withoutResponse != true else { return }
        guard matchesCharacteristic(characteristic, serviceUUID: task.request.serviceUUID, charUUID: task.request.characteristicUUID) else { return }
        if error != nil {
            finish(task, outcome: checkedOutcome(MobileServiceResult(status: "failed", message: "The Bluetooth write failed.")))
            return
        }
        finish(task, outcome: checkedOutcome(MobileServiceResult(status: "completed", bluetoothLE: MobileBluetoothLEResult())))
    }

    private func handleReadyToSendWriteWithoutResponse(session: Session) {
        guard !session.closed, let task = activeTask, !task.settled,
              task.session === session, task.operation == "write",
              task.waitingForWriteWithoutResponseReady,
              let payload = task.pendingWriteData,
              let ch = task.pendingWriteCharacteristic else { return }
        task.waitingForWriteWithoutResponseReady = false
        task.pendingWriteData = nil
        task.pendingWriteCharacteristic = nil
        session.peripheral.writeValue(payload, for: ch, withoutResponse: true)
        finish(task, outcome: checkedOutcome(MobileServiceResult(status: "completed", bluetoothLE: MobileBluetoothLEResult())))
    }

    private func handleUpdateNotificationState(session: Session, characteristic: MobileBluetoothCharacteristic, isNotifying: Bool, error: Error?) {
        guard !session.closed, let task = activeTask, !task.settled,
              task.session === session, task.operation == "read-notifications" else { return }
        guard matchesCharacteristic(characteristic, serviceUUID: task.request.serviceUUID, charUUID: task.request.characteristicUUID) else { return }
        if let pendingOutcome = task.notificationOutcome {
            if error == nil && !isNotifying {
                finish(task, outcome: checkedOutcome(pendingOutcome))
            } else {
                notificationCleanupFailed(task)
            }
            return
        }
        if task.notificationsEnabled { return }
        if error != nil || !isNotifying {
            closeSession(session)
            finish(task, outcome: checkedOutcome(MobileServiceResult(status: "failed", message: "Bluetooth notifications could not be enabled.")))
            return
        }
        task.notificationsEnabled = true
        let maxCount = task.request.maxNotifications ?? MobileBluetoothLEBounds.maxNotifications
        if task.notifications.count >= maxCount {
            completeNotifications(task)
        }
    }

    private func completeNotifications(_ task: GattTask) {
        let outcome = MobileServiceResult(
            status: "completed",
            bluetoothLE: MobileBluetoothLEResult(notifications: task.notifications)
        )
        disableNotifications(task, outcome: outcome)
    }

    private func disableNotifications(_ task: GattTask, outcome: MobileServiceResult) {
        guard let session = task.session, !session.closed, let ch = task.notifyingCharacteristic else {
            notificationCleanupFailed(task)
            return
        }
        task.notificationOutcome = outcome
        task.timer?.invalidate()
        task.timer = scheduleTimer(TimeInterval(MobileBluetoothLEBounds.notificationCleanupTimeoutMillis) / 1000.0) { [weak self, weak task] in
            guard let self, let task, self.activeTask === task, !task.settled else { return }
            self.notificationCleanupFailed(task)
        }
        session.peripheral.setNotifyValue(false, for: ch)
    }

    private func notificationCleanupFailed(_ task: GattTask) {
        if let session = task.session {
            closeSession(session)
        }
        finish(task, outcome: checkedOutcome(MobileServiceResult(status: "failed", message: "Bluetooth notifications could not be disabled.")))
    }

    private func closeSession(_ session: Session, initiatedByRemote: Bool = false) {
        guard !session.closed else { return }
        session.closed = true
        session.connected = false
        if let sid = session.id, sessions[sid] === session {
            sessions.removeValue(forKey: sid)
        }
        session.peripheral.detachDelegate()
        let hadConnection = session.connectionInitiated
        session.connectionInitiated = false
        if !initiatedByRemote && hadConnection {
            if cancelPeripheralConnection(session.peripheral) {
                disconnectingPeripheralIDs.insert(session.peripheralID)
            }
        }
    }

    private func finish(_ task: GattTask, outcome: MobileServiceResult) {
        guard activeTask === task, !task.settled else { return }
        task.settled = true
        activeTask = nil
        task.timer?.invalidate()
        task.timer = nil
        task.readinessTimer?.invalidate()
        task.readinessTimer = nil
        task.completion(outcome)
    }

    private func effectiveAuthorization() -> MobileBluetoothAuthorization {
        let envAuth = authorizationCheck()
        if envAuth == .denied || envAuth == .restricted {
            return envAuth
        }
        return currentCentralAuth()
    }

    private func checkedOutcome(_ outcome: MobileServiceResult) -> MobileServiceResult {
        let auth = effectiveAuthorization()
        let state = currentCentralState()
        if auth == .denied || auth == .restricted || state == .unauthorized {
            return MobileBluetoothLEController.denied()
        }
        if state == .unsupported {
            return MobileBluetoothLEController.unsupported()
        }
        if state != .poweredOn {
            return MobileBluetoothLEController.unavailable()
        }
        return outcome
    }

    private func effectiveTimeoutMillis(_ raw: Int?) -> Int {
        guard let raw, raw > 0 else { return MobileBluetoothLEBounds.defaultTimeoutMillis }
        return min(raw, MobileBluetoothLEBounds.maxTimeoutMillis)
    }

    private func matchesCharacteristic(_ ch: MobileBluetoothCharacteristic, serviceUUID: String?, charUUID: String?) -> Bool {
        guard let serviceUUID, let charUUID else { return false }
        guard MobileBluetoothLEUUID.canonical128Bit(ch.uuidString) == charUUID else { return false }
        let svc = MobileBluetoothLEUUID.canonical128Bit(ch.serviceUUIDString)
        return svc == nil || svc == serviceUUID
    }

    private static let hexDigits: [Character] = Array("0123456789abcdef")

    private static func newSessionID() -> String {
        var rng = SystemRandomNumberGenerator()
        var out = "bles-"
        out.reserveCapacity(37)
        for _ in 0..<16 {
            let byte = UInt8.random(in: 0...255, using: &rng)
            out.append(hexDigits[Int(byte >> 4)])
            out.append(hexDigits[Int(byte & 0x0f)])
        }
        return out
    }
}
