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
            var seen = Set<String>()
            for uuid in serviceUUIDs {
                guard MobileBluetoothLEUUID.isValid128Bit(uuid), seen.insert(uuid).inserted else {
                    throw MobileServiceFailure.invalid
                }
            }
        case "connect", "disconnect", "read", "write", "read-notifications":
            throw MobileServiceFailure.unsupported
        default:
            throw MobileServiceFailure.invalid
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

struct MobileBluetoothLEResult: Codable, Equatable {
    var devices: [MobileBluetoothLEDevice]? = nil

    var wire: [String: Any] {
        var value: [String: Any] = [:]
        if let devices {
            value["devices"] = devices.map(\.wire)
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

struct MobileBluetoothAdvertisement {
    let peripheralID: UUID
    let serviceUUIDs: [String]
    let rssi: Int
    let peripheral: AnyObject?

    init(peripheralID: UUID, serviceUUIDs: [String], rssi: Int, peripheral: AnyObject? = nil) {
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
    func startScan(serviceUUIDs: [String])
    func stopScan()
    func dispose()
}

enum MobileBluetoothLEEnvironment {
    static let usageDescriptionKey = "NSBluetoothAlwaysUsageDescription"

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
        enabled ? ["scan"] : []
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

/// Manages foreground Bluetooth LE discovery on the main thread.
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
    private let idKey = SymmetricKey(size: .bits256)

    private var provider: MobileBluetoothCentralProvider?
    private var activeScan: ScanTask?
    private var knownDeviceOrder: [String] = []
    private var knownDevicesByID: [String: UUID] = [:]

    init(
        hasUsageDescription: @escaping () -> Bool = { MobileBluetoothLEEnvironment.bundleHasUsageDescription },
        authorizationCheck: @escaping () -> MobileBluetoothAuthorization = { MobileBluetoothLEEnvironment.currentAuthorization() },
        providerFactory: @escaping () -> MobileBluetoothCentralProvider? = { MobileBluetoothLEEnvironment.makeDefaultProvider() },
        scheduleTimer: @escaping MobileBluetoothTimerScheduler = { interval, fire in
            MobileBluetoothRunLoopTimer(interval: interval, fire: fire)
        }
    ) {
        self.hasUsageDescription = hasUsageDescription
        self.authorizationCheck = authorizationCheck
        self.providerFactory = providerFactory
        self.scheduleTimer = scheduleTimer
    }

    deinit {
        dispose()
    }

    var isScanning: Bool { activeScan?.scanning == true }
    var hasActiveOperation: Bool { activeScan != nil }
    var knownDeviceCount: Int { knownDevicesByID.count }

    func knownPeripheralID(for opaqueID: String) -> UUID? {
        knownDevicesByID[opaqueID]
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
            completion(MobileServiceResult(status: "failed", message: "The Bluetooth scan filters or limits are invalid."))
            return nil
        }
        guard canApply, isForeground() else {
            completion(Self.cancelled())
            return nil
        }
        guard activeScan == nil else {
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
        guard let serviceUUIDs = request.serviceUUIDs,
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
        guard let task = activeScan, !task.settled, !task.scanning, let provider else { return }
        if provider.state == .poweredOn {
            advance(task, with: provider)
        }
    }

    func suspend(preservePermissionPrompt: Bool) {
        guard let task = activeScan, !task.settled else { return }
        if preservePermissionPrompt && task.awaitingPermission && !task.scanning {
            return
        }
        finish(task, outcome: Self.cancelled())
    }

    @discardableResult
    func cancel(token: UUID? = nil) -> Bool {
        guard let task = activeScan, !task.settled else { return false }
        if let token, task.token != token { return false }
        finish(task, outcome: Self.cancelled())
        return true
    }

    func ownerLost(_ owner: AnyHashable) {
        guard let task = activeScan, !task.settled, task.owner == owner else { return }
        finish(task, outcome: Self.cancelled())
    }

    func dispose() {
        if let task = activeScan {
            release(task)
            if !task.settled {
                task.settled = true
                task.completion(Self.cancelled())
            }
        }
        knownDeviceOrder.removeAll()
        knownDevicesByID.removeAll()
        provider?.onStateChange = nil
        provider?.onDiscover = nil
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
        guard let task = activeScan, !task.settled, let provider else { return }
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
        rememberKnownDevice(id: id, peripheralID: ad.peripheralID)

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

    private func rememberKnownDevice(id: String, peripheralID: UUID) {
        if let existingIdx = knownDeviceOrder.firstIndex(of: id) {
            knownDeviceOrder.remove(at: existingIdx)
        }
        knownDeviceOrder.append(id)
        knownDevicesByID[id] = peripheralID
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

final class CoreBluetoothCentralProvider: NSObject, MobileBluetoothCentralProvider, CBCentralManagerDelegate {
    private var central: CBCentralManager!
    var onStateChange: ((MobileBluetoothCentralState) -> Void)?
    var onDiscover: ((MobileBluetoothAdvertisement) -> Void)?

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

    func dispose() {
        stopScan()
        central.delegate = nil
        onStateChange = nil
        onDiscover = nil
    }

    func centralManagerDidUpdateState(_ central: CBCentralManager) {
        onStateChange?(mapCentralState(central.state))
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
            peripheral: peripheral
        ))
    }
}
#endif
