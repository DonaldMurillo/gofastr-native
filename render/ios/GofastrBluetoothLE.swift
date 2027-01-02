import CryptoKit
import Foundation
#if canImport(CoreBluetooth)
import CoreBluetooth
#endif

enum MobileBluetoothLEBounds {
    static let maxServiceUUIDs = 8
    static let maxScanMillis = 15_000
    static let maxDevices = 32
    static let maxKnownDevices = 64
    static let minRSSI = -127
    static let maxRSSI = 126
    static let defaultTimeoutMillis = 15_000
    static let maxTimeoutMillis = 15_000
    static let maxSessions = 4
    static let maxServices = 16
    static let maxCharacteristics = 32
    static let maxValueBytes = 512
    static let maxNotificationMillis = 15_000
    static let maxNotifications = 32
    static let notificationCleanupTimeoutMillis = 5_000
}

enum MobileBluetoothLEUUID {
    private static let baseSuffix = "-0000-1000-8000-00805f9b34fb"

    static func isValid128Bit(_ raw: String) -> Bool {
        let bytes = Array(raw.utf8)
        guard bytes.count == 36 else { return false }
        for (idx, b) in bytes.enumerated() {
            if idx == 8 || idx == 13 || idx == 18 || idx == 23 {
                guard b == 45 else { return false } // '-'
            } else {
                guard (48...57).contains(b) || (97...102).contains(b) else { return false }
            }
        }
        return true
    }

    /// Expands CoreBluetooth 16-bit ("180D"), 32-bit ("0000180D"), or uppercase
    /// 128-bit UUID strings to full lowercase 128-bit Bluetooth UUID syntax.
    static func canonical128Bit(_ raw: String) -> String? {
        let lower = raw.lowercased()
        let bytes = Array(lower.utf8)
        let isHex: ([UInt8]) -> Bool = { seq in
            seq.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
        }
        switch bytes.count {
        case 4:
            guard isHex(bytes) else { return nil }
            return "0000\(lower)\(baseSuffix)"
        case 8:
            guard isHex(bytes) else { return nil }
            return "\(lower)\(baseSuffix)"
        case 36:
            return isValid128Bit(lower) ? lower : nil
        default:
            return nil
        }
    }

    static func isValidDeviceID(_ raw: String) -> Bool {
        hasHexPrefix(raw, prefix: "ble-", hexLength: 32)
    }

    static func isValidSessionID(_ raw: String) -> Bool {
        hasHexPrefix(raw, prefix: "bles-", hexLength: 32)
    }

    private static func hasHexPrefix(_ raw: String, prefix: String, hexLength: Int) -> Bool {
        guard raw.hasPrefix(prefix) else { return false }
        let suffix = Array(raw.dropFirst(prefix.count).utf8)
        guard suffix.count == hexLength else { return false }
        return suffix.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }
}

struct MobileBluetoothLERequest: Codable, Equatable {
    let operation: String
    var serviceUUIDs: [String]? = nil
    var durationMillis: Int? = nil
    var maxResults: Int? = nil
    var deviceID: String? = nil
    var sessionID: String? = nil
    var serviceUUID: String? = nil
    var characteristicUUID: String? = nil
    var data: String? = nil
    var withoutResponse: Bool? = nil
    var timeoutMillis: Int? = nil
    var maxNotifications: Int? = nil

    func validate() throws {
        switch operation {
        case "scan":
            guard (deviceID ?? "").isEmpty,
                  (sessionID ?? "").isEmpty,
                  (serviceUUID ?? "").isEmpty,
                  (characteristicUUID ?? "").isEmpty,
                  (data ?? "").isEmpty,
                  withoutResponse != true,
                  (timeoutMillis ?? 0) == 0,
                  (maxNotifications ?? 0) == 0 else {
                throw MobileServiceFailure.invalid
            }
            guard let durationMillis, (1...MobileBluetoothLEBounds.maxScanMillis).contains(durationMillis),
                  let maxResults, (1...MobileBluetoothLEBounds.maxDevices).contains(maxResults),
                  let serviceUUIDs, (1...MobileBluetoothLEBounds.maxServiceUUIDs).contains(serviceUUIDs.count) else {
                throw MobileServiceFailure.invalid
            }
            try Self.validateUniqueUUIDs(serviceUUIDs)

        case "connect":
            guard (durationMillis ?? 0) == 0,
                  (maxResults ?? 0) == 0,
                  (sessionID ?? "").isEmpty,
                  (serviceUUID ?? "").isEmpty,
                  (characteristicUUID ?? "").isEmpty,
                  (data ?? "").isEmpty,
                  withoutResponse != true,
                  (maxNotifications ?? 0) == 0 else {
                throw MobileServiceFailure.invalid
            }
            guard let deviceID, MobileBluetoothLEUUID.isValidDeviceID(deviceID),
                  (0...MobileBluetoothLEBounds.maxTimeoutMillis).contains(timeoutMillis ?? 0) else {
                throw MobileServiceFailure.invalid
            }
            if let serviceUUIDs {
                guard serviceUUIDs.count <= MobileBluetoothLEBounds.maxServiceUUIDs else {
                    throw MobileServiceFailure.invalid
                }
                try Self.validateUniqueUUIDs(serviceUUIDs)
            }

        case "disconnect":
            guard (serviceUUIDs ?? []).isEmpty,
                  (durationMillis ?? 0) == 0,
                  (maxResults ?? 0) == 0,
                  (deviceID ?? "").isEmpty,
                  (serviceUUID ?? "").isEmpty,
                  (characteristicUUID ?? "").isEmpty,
                  (data ?? "").isEmpty,
                  withoutResponse != true,
                  (timeoutMillis ?? 0) == 0,
                  (maxNotifications ?? 0) == 0 else {
                throw MobileServiceFailure.invalid
            }
            guard let sessionID, MobileBluetoothLEUUID.isValidSessionID(sessionID) else {
                throw MobileServiceFailure.invalid
            }

        case "read":
            guard (serviceUUIDs ?? []).isEmpty,
                  (durationMillis ?? 0) == 0,
                  (maxResults ?? 0) == 0,
                  (deviceID ?? "").isEmpty,
                  (data ?? "").isEmpty,
                  withoutResponse != true,
                  (maxNotifications ?? 0) == 0 else {
                throw MobileServiceFailure.invalid
            }
            guard let sessionID, MobileBluetoothLEUUID.isValidSessionID(sessionID),
                  let serviceUUID, MobileBluetoothLEUUID.isValid128Bit(serviceUUID),
                  let characteristicUUID, MobileBluetoothLEUUID.isValid128Bit(characteristicUUID),
                  (0...MobileBluetoothLEBounds.maxTimeoutMillis).contains(timeoutMillis ?? 0) else {
                throw MobileServiceFailure.invalid
            }

        case "write":
            guard (serviceUUIDs ?? []).isEmpty,
                  (durationMillis ?? 0) == 0,
                  (maxResults ?? 0) == 0,
                  (deviceID ?? "").isEmpty,
                  (maxNotifications ?? 0) == 0 else {
                throw MobileServiceFailure.invalid
            }
            guard let sessionID, MobileBluetoothLEUUID.isValidSessionID(sessionID),
                  let serviceUUID, MobileBluetoothLEUUID.isValid128Bit(serviceUUID),
                  let characteristicUUID, MobileBluetoothLEUUID.isValid128Bit(characteristicUUID),
                  let data, !data.isEmpty,
                  let decoded = Data(base64Encoded: data),
                  (1...MobileBluetoothLEBounds.maxValueBytes).contains(decoded.count),
                  (0...MobileBluetoothLEBounds.maxTimeoutMillis).contains(timeoutMillis ?? 0) else {
                throw MobileServiceFailure.invalid
            }

        case "read-notifications":
            guard (serviceUUIDs ?? []).isEmpty,
                  (maxResults ?? 0) == 0,
                  (deviceID ?? "").isEmpty,
                  (data ?? "").isEmpty,
                  withoutResponse != true,
                  (timeoutMillis ?? 0) == 0 else {
                throw MobileServiceFailure.invalid
            }
            guard let sessionID, MobileBluetoothLEUUID.isValidSessionID(sessionID),
                  let serviceUUID, MobileBluetoothLEUUID.isValid128Bit(serviceUUID),
                  let characteristicUUID, MobileBluetoothLEUUID.isValid128Bit(characteristicUUID),
                  let durationMillis, (1...MobileBluetoothLEBounds.maxNotificationMillis).contains(durationMillis),
                  let maxNotifications, (1...MobileBluetoothLEBounds.maxNotifications).contains(maxNotifications) else {
                throw MobileServiceFailure.invalid
            }

        default:
            throw MobileServiceFailure.invalid
        }
    }

    private static func validateUniqueUUIDs(_ uuids: [String]) throws {
        var seen = Set<String>()
        for uuid in uuids {
            guard MobileBluetoothLEUUID.isValid128Bit(uuid), seen.insert(uuid).inserted else {
                throw MobileServiceFailure.invalid
            }
        }
    }
}

struct MobileBluetoothLEDevice: Codable, Equatable {
    let id: String
    let serviceUUIDs: [String]
    let rssi: Int

    var wire: [String: Any] {
        [
            "id": id,
            "serviceUUIDs": serviceUUIDs,
            "rssi": rssi
        ]
    }
}

struct MobileBluetoothLEService: Codable, Equatable {
    let uuid: String
    let characteristicUUIDs: [String]

    var wire: [String: Any] {
        [
            "uuid": uuid,
            "characteristicUUIDs": characteristicUUIDs
        ]
    }
}

struct MobileBluetoothLENotification: Codable, Equatable {
    let data: String
    let timestampNanos: Int64

    var wire: [String: Any] {
        [
            "data": data,
            "timestampNanos": timestampNanos
        ]
    }
}

struct MobileBluetoothLEResult: Codable, Equatable {
    var devices: [MobileBluetoothLEDevice]? = nil
    var sessionID: String? = nil
    var services: [MobileBluetoothLEService]? = nil
    var data: String? = nil
    var notifications: [MobileBluetoothLENotification]? = nil

    var wire: [String: Any] {
        var value: [String: Any] = [:]
        if let devices {
            value["devices"] = devices.map(\.wire)
        }
        if let sessionID {
            value["sessionID"] = sessionID
        }
        if let services {
            value["services"] = services.map(\.wire)
        }
        if let data {
            value["data"] = data
        }
        if let notifications {
            value["notifications"] = notifications.map(\.wire)
        }
        return value
    }
}

enum MobileBluetoothCentralState: Equatable {
    case unknown
    case resetting
    case unsupported
    case unauthorized
    case poweredOff
    case poweredOn
}

enum MobileBluetoothAuthorization: Equatable {
    case notDetermined
    case restricted
    case denied
    case allowedAlways
}

struct MobileBluetoothCharacteristicProperties: OptionSet {
    let rawValue: UInt
    static let read = MobileBluetoothCharacteristicProperties(rawValue: 1 << 0)
    static let write = MobileBluetoothCharacteristicProperties(rawValue: 1 << 1)
    static let writeWithoutResponse = MobileBluetoothCharacteristicProperties(rawValue: 1 << 2)
    static let notify = MobileBluetoothCharacteristicProperties(rawValue: 1 << 3)
    static let indicate = MobileBluetoothCharacteristicProperties(rawValue: 1 << 4)
}

protocol MobileBluetoothCharacteristic: AnyObject {
    var uuidString: String { get }
    var serviceUUIDString: String { get }
    var properties: MobileBluetoothCharacteristicProperties { get }
    var value: Data? { get }
    var isNotifying: Bool { get }
}

protocol MobileBluetoothService: AnyObject {
    var uuidString: String { get }
    var characteristics: [MobileBluetoothCharacteristic] { get }
}

protocol MobileBluetoothPeripheral: AnyObject {
    var identifier: UUID { get }
    var isDisconnected: Bool { get }
    var services: [MobileBluetoothService] { get }
    var canSendWriteWithoutResponse: Bool { get }
    var onDiscoverServices: ((Error?) -> Void)? { get set }
    var onDiscoverCharacteristics: ((MobileBluetoothService, Error?) -> Void)? { get set }
    var onUpdateValue: ((MobileBluetoothCharacteristic, Data?, Error?) -> Void)? { get set }
    var onWriteValue: ((MobileBluetoothCharacteristic, Error?) -> Void)? { get set }
    var onUpdateNotificationState: ((MobileBluetoothCharacteristic, Bool, Error?) -> Void)? { get set }
    var onReadyToSendWriteWithoutResponse: (() -> Void)? { get set }
    func maximumWriteValueLength(withoutResponse: Bool) -> Int
    func discoverServices(_ serviceUUIDs: [String]?)
    func discoverCharacteristics(for service: MobileBluetoothService)
    func readValue(for characteristic: MobileBluetoothCharacteristic)
    func writeValue(_ data: Data, for characteristic: MobileBluetoothCharacteristic, withoutResponse: Bool)
    func setNotifyValue(_ enabled: Bool, for characteristic: MobileBluetoothCharacteristic)
    func detachDelegate()
}

struct MobileBluetoothAdvertisement {
    let peripheralID: UUID
    let serviceUUIDs: [String]
    let rssi: Int
    let peripheral: MobileBluetoothPeripheral?

    init(peripheralID: UUID, serviceUUIDs: [String], rssi: Int, peripheral: MobileBluetoothPeripheral? = nil) {
        self.peripheralID = peripheralID
        self.serviceUUIDs = serviceUUIDs
        self.rssi = rssi
        self.peripheral = peripheral
    }
}

protocol MobileBluetoothTimer: AnyObject {
    func invalidate()
}

final class MobileBluetoothRunLoopTimer: MobileBluetoothTimer {
    private var timer: Timer?

    init(interval: TimeInterval, fire: @escaping () -> Void) {
        let timer = Timer(timeInterval: interval, repeats: false) { _ in
            fire()
        }
        self.timer = timer
        RunLoop.main.add(timer, forMode: .common)
    }

    func invalidate() {
        timer?.invalidate()
        timer = nil
    }

    deinit {
        timer?.invalidate()
    }
}

typealias MobileBluetoothTimerScheduler = (TimeInterval, @escaping () -> Void) -> MobileBluetoothTimer

protocol MobileBluetoothCentralProvider: AnyObject {
    var state: MobileBluetoothCentralState { get }
    var authorization: MobileBluetoothAuthorization { get }
    var onStateChange: ((MobileBluetoothCentralState) -> Void)? { get set }
    var onDiscover: ((MobileBluetoothAdvertisement) -> Void)? { get set }
    var onConnect: ((MobileBluetoothPeripheral) -> Void)? { get set }
    var onFailToConnect: ((MobileBluetoothPeripheral, Error?) -> Void)? { get set }
    var onDisconnect: ((MobileBluetoothPeripheral, Error?) -> Void)? { get set }
    func startScan(serviceUUIDs: [String])
    func stopScan()
    func retrievePeripheral(identifier: UUID) -> MobileBluetoothPeripheral?
    func connect(_ peripheral: MobileBluetoothPeripheral)
    @discardableResult
    func cancelConnection(_ peripheral: MobileBluetoothPeripheral) -> Bool
    func releaseStaleConnection(identifier: UUID)
    func dispose()
}

enum MobileBluetoothLEEnvironment {
    static let usageDescriptionKey = "NSBluetoothAlwaysUsageDescription"
    static let allOperations = ["scan", "connect", "disconnect", "read", "write", "read-notifications"]

    static func hasUsageDescription(_ value: String?) -> Bool {
        value?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false
    }

    static var bundleHasUsageDescription: Bool {
        hasUsageDescription(Bundle.main.object(forInfoDictionaryKey: usageDescriptionKey) as? String)
    }

    static var isPlatformSupported: Bool {
        #if canImport(CoreBluetooth)
        return true
        #else
        return false
        #endif
    }

    static var enabled: Bool {
        isPlatformSupported && bundleHasUsageDescription
    }

    static func advertisedOperations(enabled: Bool) -> [String] {
        enabled ? allOperations : []
    }

    static var advertisedOperations: [String] {
        advertisedOperations(enabled: enabled)
    }

    static func currentAuthorization() -> MobileBluetoothAuthorization {
        #if canImport(CoreBluetooth)
        return mapAuthorization(CBManager.authorization)
        #else
        return .restricted
        #endif
    }

    static func makeDefaultProvider() -> MobileBluetoothCentralProvider? {
        #if canImport(CoreBluetooth)
        return CoreBluetoothCentralProvider()
        #else
        return nil
        #endif
    }
}

/// Manages foreground Bluetooth LE discovery and bounded GATT sessions on the
/// main thread.
///
/// Capability discovery never instantiates `CBCentralManager` or prompts for
/// permission; `NSBluetoothAlwaysUsageDescription` is verified before any
/// CoreBluetooth object is created. Device identifiers are process-scoped opaque
/// HMAC-SHA256 tokens (`ble-...`) derived from `peripheral.identifier`.
final class MobileBluetoothLEController {
    private final class ScanTask {
        let token = UUID()
        let owner: AnyHashable
        let serviceUUIDs: [String]
        let durationMillis: Int
        let maxResults: Int
        let isForeground: () -> Bool
        let completion: (MobileServiceResult) -> Void
        var awaitingPermission: Bool
        var scanning = false
        var settled = false
        var devicesOrder: [String] = []
        var devicesByID: [String: MobileBluetoothLEDevice] = [:]
        var scanTimer: MobileBluetoothTimer?
        var readinessTimer: MobileBluetoothTimer?

        init(owner: AnyHashable, serviceUUIDs: [String], durationMillis: Int, maxResults: Int,
             awaitingPermission: Bool, isForeground: @escaping () -> Bool,
             completion: @escaping (MobileServiceResult) -> Void) {
            self.owner = owner
            self.serviceUUIDs = serviceUUIDs
            self.durationMillis = durationMillis
            self.maxResults = maxResults
            self.awaitingPermission = awaitingPermission
            self.isForeground = isForeground
            self.completion = completion
        }
    }

    private let hasUsageDescription: () -> Bool
    private let authorizationCheck: () -> MobileBluetoothAuthorization
    private let providerFactory: () -> MobileBluetoothCentralProvider?
    private let scheduleTimer: MobileBluetoothTimerScheduler
    private let nowNanos: () -> Int64
    private let idKey = SymmetricKey(size: .bits256)

    private var provider: MobileBluetoothCentralProvider?
    private var activeScan: ScanTask?
    private var knownDeviceOrder: [String] = []
    private var knownDevicesByID: [String: (UUID, MobileBluetoothPeripheral?)] = [:]
    private var gatt: MobileBluetoothLEGattCoordinator!

    init(
        hasUsageDescription: @escaping () -> Bool = { MobileBluetoothLEEnvironment.bundleHasUsageDescription },
        authorizationCheck: @escaping () -> MobileBluetoothAuthorization = { MobileBluetoothLEEnvironment.currentAuthorization() },
        providerFactory: @escaping () -> MobileBluetoothCentralProvider? = { MobileBluetoothLEEnvironment.makeDefaultProvider() },
        scheduleTimer: @escaping MobileBluetoothTimerScheduler = { interval, fire in
            MobileBluetoothRunLoopTimer(interval: interval, fire: fire)
        },
        nowNanos: @escaping () -> Int64 = {
            Int64(min(DispatchTime.now().uptimeNanoseconds, UInt64(Int64.max)))
        }
    ) {
        self.hasUsageDescription = hasUsageDescription
        self.authorizationCheck = authorizationCheck
        self.providerFactory = providerFactory
        self.scheduleTimer = scheduleTimer
        self.nowNanos = nowNanos
        self.gatt = MobileBluetoothLEGattCoordinator(
            authorizationCheck: authorizationCheck,
            lookupPeripheral: { [weak self] id in self?.knownDevicesByID[id] },
            scheduleTimer: scheduleTimer,
            nowNanos: nowNanos,
            connectPeripheral: { [weak self] peripheral in self?.provider?.connect(peripheral) },
            cancelPeripheralConnection: { [weak self] peripheral in self?.provider?.cancelConnection(peripheral) ?? false },
            releaseStaleConnection: { [weak self] id in self?.provider?.releaseStaleConnection(identifier: id) },
            retrievePeripheral: { [weak self] uuid in self?.provider?.retrievePeripheral(identifier: uuid) },
            currentCentralState: { [weak self] in self?.provider?.state ?? .unknown },
            currentCentralAuth: { [weak self] in self?.provider?.authorization ?? .restricted }
        )
    }

    deinit {
        dispose()
    }

    var isScanning: Bool { activeScan?.scanning == true }
    var hasActiveOperation: Bool { activeScan != nil || gatt.isBusy }
    var knownDeviceCount: Int { knownDevicesByID.count }
    var activeSessionCount: Int { gatt.activeSessionCount }

    func knownPeripheralID(for opaqueID: String) -> UUID? {
        knownDevicesByID[opaqueID]?.0
    }

    func hasSession(_ sessionID: String) -> Bool {
        gatt.hasSession(sessionID)
    }

    func opaqueDeviceID(for peripheralID: UUID) -> String {
        let mac = HMAC<SHA256>.authenticationCode(for: Data(peripheralID.uuidString.utf8), using: idKey)
        var out = "ble-"
        out.reserveCapacity(36)
        for byte in mac.prefix(16) {
            out.append(Self.hexDigits[Int(byte >> 4)])
            out.append(Self.hexDigits[Int(byte & 0x0f)])
        }
        return out
    }

    private static let hexDigits: [Character] = Array("0123456789abcdef")

    @discardableResult
    func perform(_ request: MobileBluetoothLERequest,
                 owner: AnyHashable,
                 canApply: Bool,
                 isForeground: @escaping () -> Bool,
                 completion: @escaping (MobileServiceResult) -> Void) -> UUID? {
        guard hasUsageDescription() else {
            completion(Self.missingUsageDescription())
            return nil
        }
        do {
            try request.validate()
        } catch let error as MobileServiceFailure {
            let status = error == .unsupported ? "unsupported" : "failed"
            completion(MobileServiceResult(status: status, message: error.localizedDescription))
            return nil
        } catch {
            completion(MobileServiceResult(status: "failed", message: "The Bluetooth operation or parameters are invalid."))
            return nil
        }
        guard canApply, isForeground() else {
            completion(Self.cancelled())
            return nil
        }
        guard activeScan == nil && !gatt.isBusy else {
            completion(MobileServiceResult(status: "failed", message: "A Bluetooth operation is already running."))
            return nil
        }
        let auth = authorizationCheck()
        if auth == .denied || auth == .restricted {
            completion(Self.denied())
            return nil
        }
        guard let provider = ensureProvider() else {
            completion(Self.unsupported())
            return nil
        }
        if MobileBluetoothLEGattCoordinator.handles(request.operation) {
            return gatt.perform(
                request,
                owner: owner,
                awaitingPermission: auth == .notDetermined,
                isForeground: isForeground,
                completion: completion
            )
        }
        guard request.operation == "scan",
              let serviceUUIDs = request.serviceUUIDs,
              let durationMillis = request.durationMillis,
              let maxResults = request.maxResults else {
            completion(MobileServiceResult(status: "failed", message: "The Bluetooth scan filters or limits are invalid."))
            return nil
        }
        let task = ScanTask(
            owner: owner,
            serviceUUIDs: serviceUUIDs,
            durationMillis: durationMillis,
            maxResults: maxResults,
            awaitingPermission: auth == .notDetermined,
            isForeground: isForeground,
            completion: completion
        )
        activeScan = task
        advance(task, with: provider)
        return activeScan === task ? task.token : nil
    }

    func resume() {
        if let task = activeScan, !task.settled, !task.scanning, let provider, provider.state == .poweredOn {
            advance(task, with: provider)
        }
        gatt.resume()
    }

    func suspend(preservePermissionPrompt: Bool) {
        if let task = activeScan, !task.settled {
            if !(preservePermissionPrompt && task.awaitingPermission && !task.scanning) {
                finish(task, outcome: Self.cancelled())
            }
        }
        gatt.suspend(preservePermissionPrompt: preservePermissionPrompt)
    }

    @discardableResult
    func cancel(token: UUID? = nil) -> Bool {
        var cancelledScan = false
        if let task = activeScan, !task.settled, token == nil || task.token == token {
            finish(task, outcome: Self.cancelled())
            cancelledScan = true
        }
        let cancelledGatt = gatt.cancel(token: token)
        return cancelledScan || cancelledGatt
    }

    func ownerLost(_ owner: AnyHashable) {
        if let task = activeScan, !task.settled, task.owner == owner {
            finish(task, outcome: Self.cancelled())
        }
        gatt.ownerLost(owner)
    }

    func dispose() {
        if let task = activeScan {
            release(task)
            if !task.settled {
                task.settled = true
                task.completion(Self.cancelled())
            }
        }
        gatt.dispose()
        knownDeviceOrder.removeAll()
        knownDevicesByID.removeAll()
        provider?.onStateChange = nil
        provider?.onDiscover = nil
        provider?.onConnect = nil
        provider?.onFailToConnect = nil
        provider?.onDisconnect = nil
        provider?.dispose()
        provider = nil
    }

    private func ensureProvider() -> MobileBluetoothCentralProvider? {
        if let provider { return provider }
        guard let created = providerFactory() else { return nil }
        created.onStateChange = { [weak self] state in
            self?.handleStateChange(state)
        }
        created.onDiscover = { [weak self] ad in
            self?.handleDiscovery(ad)
        }
        created.onConnect = { [weak self] peripheral in
            self?.gatt.handleConnect(peripheral)
        }
        created.onFailToConnect = { [weak self] peripheral, error in
            self?.gatt.handleFailToConnect(peripheral, error: error)
        }
        created.onDisconnect = { [weak self] peripheral, error in
            self?.gatt.handleDisconnect(peripheral, error: error)
        }
        provider = created
        return created
    }

    private func advance(_ task: ScanTask, with provider: MobileBluetoothCentralProvider) {
        guard activeScan === task, !task.settled else { return }
        switch provider.state {
        case .unsupported:
            finish(task, outcome: Self.unsupported())
        case .unauthorized:
            finish(task, outcome: Self.denied())
        case .poweredOff:
            finish(task, outcome: Self.unavailable())
        case .unknown, .resetting:
            if !task.awaitingPermission && task.readinessTimer == nil {
                let interval = TimeInterval(task.durationMillis) / 1000.0
                task.readinessTimer = scheduleTimer(interval) { [weak self, weak task] in
                    guard let self, let task, self.activeScan === task, !task.settled, !task.scanning else { return }
                    self.finish(task, outcome: self.checkedOutcome(Self.unavailable()))
                }
            }
        case .poweredOn:
            task.awaitingPermission = false
            task.readinessTimer?.invalidate()
            task.readinessTimer = nil
            let auth = effectiveAuthorization(provider: provider)
            if auth == .denied || auth == .restricted {
                finish(task, outcome: Self.denied())
                return
            }
            guard task.isForeground() else {
                // Permission prompt may still be dismissing; wait for resume().
                return
            }
            guard !task.scanning else { return }
            task.scanning = true
            let interval = TimeInterval(task.durationMillis) / 1000.0
            task.scanTimer = scheduleTimer(interval) { [weak self, weak task] in
                guard let self, let task else { return }
                self.complete(task)
            }
            provider.startScan(serviceUUIDs: task.serviceUUIDs)
        }
    }

    private func handleStateChange(_ state: MobileBluetoothCentralState) {
        if let task = activeScan, !task.settled, let provider {
            if state != .unknown {
                task.awaitingPermission = false
            }
            switch state {
            case .unsupported:
                finish(task, outcome: Self.unsupported())
            case .unauthorized:
                finish(task, outcome: Self.denied())
            case .poweredOff:
                finish(task, outcome: Self.unavailable())
            case .resetting:
                if task.scanning {
                    finish(task, outcome: Self.unavailable())
                } else {
                    advance(task, with: provider)
                }
            case .unknown:
                break
            case .poweredOn:
                if !task.scanning {
                    advance(task, with: provider)
                }
            }
        }
        gatt.handleStateChange(state)
    }

    private func handleDiscovery(_ ad: MobileBluetoothAdvertisement) {
        guard let task = activeScan, !task.settled, task.scanning else { return }
        guard task.isForeground() else {
            finish(task, outcome: Self.cancelled())
            return
        }
        guard (MobileBluetoothLEBounds.minRSSI...MobileBluetoothLEBounds.maxRSSI).contains(ad.rssi) else {
            return
        }
        let advertised = Set(ad.serviceUUIDs.compactMap(MobileBluetoothLEUUID.canonical128Bit))
        guard !advertised.isEmpty else { return }
        let matched = task.serviceUUIDs.filter { advertised.contains($0) }
        guard !matched.isEmpty else { return }

        let id = opaqueDeviceID(for: ad.peripheralID)
        rememberKnownDevice(id: id, peripheralID: ad.peripheralID, peripheral: ad.peripheral)

        if let existing = task.devicesByID[id] {
            let union = Set(existing.serviceUUIDs).union(matched)
            let ordered = task.serviceUUIDs.filter { union.contains($0) }
            task.devicesByID[id] = MobileBluetoothLEDevice(id: id, serviceUUIDs: ordered, rssi: ad.rssi)
        } else {
            task.devicesOrder.append(id)
            task.devicesByID[id] = MobileBluetoothLEDevice(id: id, serviceUUIDs: matched, rssi: ad.rssi)
        }
        if task.devicesOrder.count >= task.maxResults {
            complete(task)
        }
    }

    private func rememberKnownDevice(id: String, peripheralID: UUID, peripheral: MobileBluetoothPeripheral?) {
        let existingPeripheral = knownDevicesByID[id]?.1
        if let existingIdx = knownDeviceOrder.firstIndex(of: id) {
            knownDeviceOrder.remove(at: existingIdx)
        }
        knownDeviceOrder.append(id)
        knownDevicesByID[id] = (peripheralID, peripheral ?? existingPeripheral)
        while knownDeviceOrder.count > MobileBluetoothLEBounds.maxKnownDevices {
            let evicted = knownDeviceOrder.removeFirst()
            knownDevicesByID.removeValue(forKey: evicted)
        }
    }

    private func complete(_ task: ScanTask) {
        guard activeScan === task, !task.settled else { return }
        guard task.isForeground() else {
            finish(task, outcome: Self.cancelled())
            return
        }
        let devices = task.devicesOrder.compactMap { task.devicesByID[$0] }
        let outcome = MobileServiceResult(status: "completed", bluetoothLE: MobileBluetoothLEResult(devices: devices))
        finish(task, outcome: checkedOutcome(outcome))
    }

    private func effectiveAuthorization(provider: MobileBluetoothCentralProvider) -> MobileBluetoothAuthorization {
        let envAuth = authorizationCheck()
        if envAuth == .denied || envAuth == .restricted {
            return envAuth
        }
        return provider.authorization
    }

    private func checkedOutcome(_ outcome: MobileServiceResult) -> MobileServiceResult {
        guard let provider else { return Self.unavailable() }
        let auth = effectiveAuthorization(provider: provider)
        if auth == .denied || auth == .restricted || provider.state == .unauthorized {
            return Self.denied()
        }
        if provider.state == .unsupported {
            return Self.unsupported()
        }
        if provider.state != .poweredOn {
            return Self.unavailable()
        }
        return outcome
    }

    private func finish(_ task: ScanTask, outcome: MobileServiceResult) {
        guard activeScan === task, !task.settled else { return }
        task.settled = true
        release(task)
        task.completion(outcome)
    }

    private func release(_ task: ScanTask) {
        if activeScan === task {
            activeScan = nil
        }
        task.scanTimer?.invalidate()
        task.scanTimer = nil
        task.readinessTimer?.invalidate()
        task.readinessTimer = nil
        if task.scanning {
            task.scanning = false
            provider?.stopScan()
        }
        task.devicesOrder.removeAll()
        task.devicesByID.removeAll()
    }

    static func cancelled() -> MobileServiceResult {
        MobileServiceResult(status: "cancelled", message: "Bluetooth operation cancelled.")
    }

    static func denied() -> MobileServiceResult {
        MobileServiceResult(status: "denied", message: "Bluetooth permission was denied.")
    }

    static func unavailable() -> MobileServiceResult {
        MobileServiceResult(status: "failed", message: "Bluetooth is off or its radio is unavailable.")
    }

    static func unsupported() -> MobileServiceResult {
        MobileServiceResult(status: "unsupported", message: "Bluetooth LE is unavailable on this device.")
    }

    static func missingUsageDescription() -> MobileServiceResult {
        MobileServiceResult(status: "unsupported", message: "Bluetooth LE requires NSBluetoothAlwaysUsageDescription in Info.plist.")
    }
}

#if canImport(CoreBluetooth)
private func mapCentralState(_ state: CBManagerState) -> MobileBluetoothCentralState {
    switch state {
    case .unknown: return .unknown
    case .resetting: return .resetting
    case .unsupported: return .unsupported
    case .unauthorized: return .unauthorized
    case .poweredOff: return .poweredOff
    case .poweredOn: return .poweredOn
    @unknown default: return .unsupported
    }
}

private func mapAuthorization(_ auth: CBManagerAuthorization) -> MobileBluetoothAuthorization {
    switch auth {
    case .notDetermined: return .notDetermined
    case .restricted: return .restricted
    case .denied: return .denied
    case .allowedAlways: return .allowedAlways
    @unknown default: return .restricted
    }
}

private func mapCharacteristicProperties(_ props: CBCharacteristicProperties) -> MobileBluetoothCharacteristicProperties {
    var out: MobileBluetoothCharacteristicProperties = []
    if props.contains(.read) { out.insert(.read) }
    if props.contains(.write) { out.insert(.write) }
    if props.contains(.writeWithoutResponse) { out.insert(.writeWithoutResponse) }
    if props.contains(.notify) { out.insert(.notify) }
    if props.contains(.indicate) { out.insert(.indicate) }
    return out
}

final class CoreBluetoothCharacteristicAdapter: MobileBluetoothCharacteristic {
    let raw: CBCharacteristic

    init(_ raw: CBCharacteristic) {
        self.raw = raw
    }

    var uuidString: String { raw.uuid.uuidString }
    var serviceUUIDString: String { raw.service?.uuid.uuidString ?? "" }
    var properties: MobileBluetoothCharacteristicProperties { mapCharacteristicProperties(raw.properties) }
    var value: Data? { raw.value }
    var isNotifying: Bool { raw.isNotifying }
}

final class CoreBluetoothServiceAdapter: MobileBluetoothService {
    let raw: CBService

    init(_ raw: CBService) {
        self.raw = raw
    }

    var uuidString: String { raw.uuid.uuidString }
    var characteristics: [MobileBluetoothCharacteristic] {
        (raw.characteristics ?? []).map(CoreBluetoothCharacteristicAdapter.init)
    }
}

final class CoreBluetoothPeripheralAdapter: NSObject, MobileBluetoothPeripheral, CBPeripheralDelegate {
    let raw: CBPeripheral
    var onDiscoverServices: ((Error?) -> Void)?
    var onDiscoverCharacteristics: ((MobileBluetoothService, Error?) -> Void)?
    var onUpdateValue: ((MobileBluetoothCharacteristic, Data?, Error?) -> Void)?
    var onWriteValue: ((MobileBluetoothCharacteristic, Error?) -> Void)?
    var onUpdateNotificationState: ((MobileBluetoothCharacteristic, Bool, Error?) -> Void)?
    var onReadyToSendWriteWithoutResponse: (() -> Void)?

    init(_ raw: CBPeripheral) {
        self.raw = raw
        super.init()
    }

    var identifier: UUID { raw.identifier }
    var isDisconnected: Bool { raw.state == .disconnected }
    var services: [MobileBluetoothService] {
        (raw.services ?? []).map(CoreBluetoothServiceAdapter.init)
    }
    var canSendWriteWithoutResponse: Bool { raw.canSendWriteWithoutResponse }

    func maximumWriteValueLength(withoutResponse: Bool) -> Int {
        raw.maximumWriteValueLength(for: withoutResponse ? .withoutResponse : .withResponse)
    }

    func discoverServices(_ serviceUUIDs: [String]?) {
        raw.delegate = self
        let cbuuids = serviceUUIDs?.map { CBUUID(string: $0) }
        raw.discoverServices(cbuuids)
    }

    func discoverCharacteristics(for service: MobileBluetoothService) {
        guard let adapted = service as? CoreBluetoothServiceAdapter else { return }
        raw.delegate = self
        raw.discoverCharacteristics(nil, for: adapted.raw)
    }

    func readValue(for characteristic: MobileBluetoothCharacteristic) {
        guard let adapted = characteristic as? CoreBluetoothCharacteristicAdapter else { return }
        raw.delegate = self
        raw.readValue(for: adapted.raw)
    }

    func writeValue(_ data: Data, for characteristic: MobileBluetoothCharacteristic, withoutResponse: Bool) {
        guard let adapted = characteristic as? CoreBluetoothCharacteristicAdapter else { return }
        raw.delegate = self
        raw.writeValue(data, for: adapted.raw, type: withoutResponse ? .withoutResponse : .withResponse)
    }

    func setNotifyValue(_ enabled: Bool, for characteristic: MobileBluetoothCharacteristic) {
        guard let adapted = characteristic as? CoreBluetoothCharacteristicAdapter else { return }
        raw.delegate = self
        raw.setNotifyValue(enabled, for: adapted.raw)
    }

    func detachDelegate() {
        raw.delegate = nil
        onDiscoverServices = nil
        onDiscoverCharacteristics = nil
        onUpdateValue = nil
        onWriteValue = nil
        onUpdateNotificationState = nil
        onReadyToSendWriteWithoutResponse = nil
    }

    func peripheral(_ peripheral: CBPeripheral, didDiscoverServices error: Error?) {
        onDiscoverServices?(error)
    }

    func peripheral(_ peripheral: CBPeripheral, didDiscoverCharacteristicsFor service: CBService, error: Error?) {
        onDiscoverCharacteristics?(CoreBluetoothServiceAdapter(service), error)
    }

    func peripheral(_ peripheral: CBPeripheral, didUpdateValueFor characteristic: CBCharacteristic, error: Error?) {
        onUpdateValue?(CoreBluetoothCharacteristicAdapter(characteristic), characteristic.value, error)
    }

    func peripheral(_ peripheral: CBPeripheral, didWriteValueFor characteristic: CBCharacteristic, error: Error?) {
        onWriteValue?(CoreBluetoothCharacteristicAdapter(characteristic), error)
    }

    func peripheral(_ peripheral: CBPeripheral, didUpdateNotificationStateFor characteristic: CBCharacteristic, error: Error?) {
        onUpdateNotificationState?(CoreBluetoothCharacteristicAdapter(characteristic), characteristic.isNotifying, error)
    }

    func peripheralIsReady(toSendWriteWithoutResponse peripheral: CBPeripheral) {
        onReadyToSendWriteWithoutResponse?()
    }
}

final class CoreBluetoothCentralProvider: NSObject, MobileBluetoothCentralProvider, CBCentralManagerDelegate {
    private final class WeakPeripheralAdapter {
        weak var value: CoreBluetoothPeripheralAdapter?
        init(_ value: CoreBluetoothPeripheralAdapter) { self.value = value }
    }

    private var central: CBCentralManager!
    private var adapters: [UUID: WeakPeripheralAdapter] = [:]
    private var activeConnections: [UUID: CoreBluetoothPeripheralAdapter] = [:]
    var onStateChange: ((MobileBluetoothCentralState) -> Void)?
    var onDiscover: ((MobileBluetoothAdvertisement) -> Void)?
    var onConnect: ((MobileBluetoothPeripheral) -> Void)?
    var onFailToConnect: ((MobileBluetoothPeripheral, Error?) -> Void)?
    var onDisconnect: ((MobileBluetoothPeripheral, Error?) -> Void)?

    override init() {
        super.init()
        self.central = CBCentralManager(
            delegate: self,
            queue: .main,
            options: [CBCentralManagerOptionShowPowerAlertKey: false]
        )
    }

    var state: MobileBluetoothCentralState {
        mapCentralState(central.state)
    }

    var authorization: MobileBluetoothAuthorization {
        mapAuthorization(CBManager.authorization)
    }

    private func wrap(_ peripheral: CBPeripheral) -> CoreBluetoothPeripheralAdapter {
        if let active = activeConnections[peripheral.identifier], active.raw === peripheral {
            return active
        }
        if let existing = adapters[peripheral.identifier]?.value, existing.raw === peripheral {
            return existing
        }
        if adapters.count >= MobileBluetoothLEBounds.maxKnownDevices {
            adapters = adapters.filter { $0.value.value != nil }
        }
        let adapter = CoreBluetoothPeripheralAdapter(peripheral)
        adapters[peripheral.identifier] = WeakPeripheralAdapter(adapter)
        return adapter
    }

    func startScan(serviceUUIDs: [String]) {
        let services = serviceUUIDs.map { CBUUID(string: $0) }
        central.scanForPeripherals(
            withServices: services,
            options: [CBCentralManagerScanOptionAllowDuplicatesKey: false]
        )
    }

    func stopScan() {
        if central.isScanning {
            central.stopScan()
        }
    }

    func retrievePeripheral(identifier: UUID) -> MobileBluetoothPeripheral? {
        guard let peripheral = central.retrievePeripherals(withIdentifiers: [identifier]).first else {
            return nil
        }
        return wrap(peripheral)
    }

    func connect(_ peripheral: MobileBluetoothPeripheral) {
        guard let adapted = peripheral as? CoreBluetoothPeripheralAdapter else { return }
        activeConnections[adapted.identifier] = adapted
        adapters[adapted.identifier] = WeakPeripheralAdapter(adapted)
        central.connect(adapted.raw, options: nil)
    }

    @discardableResult
    func cancelConnection(_ peripheral: MobileBluetoothPeripheral) -> Bool {
        guard let adapted = peripheral as? CoreBluetoothPeripheralAdapter else { return false }
        let wasConnected = adapted.raw.state == .connected
        if central.state == .poweredOn && adapted.raw.state != .disconnected {
            central.cancelPeripheralConnection(adapted.raw)
            if adapted.raw.state == .disconnecting || (wasConnected && adapted.raw.state != .disconnected) {
                activeConnections[adapted.identifier] = adapted
                return true
            }
        }
        activeConnections.removeValue(forKey: adapted.identifier)
        return false
    }

    func releaseStaleConnection(identifier: UUID) {
        activeConnections.removeValue(forKey: identifier)
    }

    func dispose() {
        stopScan()
        for adapter in activeConnections.values {
            adapter.detachDelegate()
            if central.state == .poweredOn && adapter.raw.state != .disconnected {
                central.cancelPeripheralConnection(adapter.raw)
            }
        }
        activeConnections.removeAll()
        adapters.removeAll()
        central.delegate = nil
        onStateChange = nil
        onDiscover = nil
        onConnect = nil
        onFailToConnect = nil
        onDisconnect = nil
    }

    func centralManagerDidUpdateState(_ central: CBCentralManager) {
        let mapped = mapCentralState(central.state)
        if mapped != .poweredOn && mapped != .unknown {
            activeConnections.removeAll()
        }
        onStateChange?(mapped)
    }

    func centralManager(_ central: CBCentralManager,
                        didDiscover peripheral: CBPeripheral,
                        advertisementData: [String: Any],
                        rssi RSSI: NSNumber) {
        var advertised: [String] = []
        if let primary = advertisementData[CBAdvertisementDataServiceUUIDsKey] as? [CBUUID] {
            advertised.append(contentsOf: primary.map(\.uuidString))
        }
        if let overflow = advertisementData[CBAdvertisementDataOverflowServiceUUIDsKey] as? [CBUUID] {
            advertised.append(contentsOf: overflow.map(\.uuidString))
        }
        onDiscover?(MobileBluetoothAdvertisement(
            peripheralID: peripheral.identifier,
            serviceUUIDs: advertised,
            rssi: RSSI.intValue,
            peripheral: wrap(peripheral)
        ))
    }

    func centralManager(_ central: CBCentralManager, didConnect peripheral: CBPeripheral) {
        let adapter = wrap(peripheral)
        activeConnections[peripheral.identifier] = adapter
        onConnect?(adapter)
    }

    func centralManager(_ central: CBCentralManager, didFailToConnect peripheral: CBPeripheral, error: Error?) {
        let adapter = activeConnections.removeValue(forKey: peripheral.identifier) ?? wrap(peripheral)
        onFailToConnect?(adapter, error)
    }

    func centralManager(_ central: CBCentralManager, didDisconnectPeripheral peripheral: CBPeripheral, error: Error?) {
        let adapter = activeConnections.removeValue(forKey: peripheral.identifier) ?? wrap(peripheral)
        onDisconnect?(adapter, error)
    }
}
#endif
