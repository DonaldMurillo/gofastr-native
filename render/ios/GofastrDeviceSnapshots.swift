import Foundation

struct MobileNetworkRequest: Codable {
    let operation: String

    func validate() throws {
        guard operation == "status" else { throw MobileServiceFailure.invalid }
    }
}

struct MobileNetworkResult: Codable {
    let connected: Bool
    let transport: String
    let metered: Bool
    let validated: Bool
    let validationUnknown: Bool

    init(connected: Bool, transport: String, expensive: Bool) {
        self.connected = connected
        self.transport = connected ? transport : "none"
        metered = connected && expensive
        // NWPath describes usable routes. It has no internet validation bit.
        validated = false
        validationUnknown = connected
    }
}

struct MobileDeviceInfoRequest: Codable {
    let operation: String

    func validate() throws {
        guard operation == "info" || operation == "battery" else { throw MobileServiceFailure.invalid }
    }
}

struct MobileDeviceInfoResult: Codable {
    struct Info: Codable {
        var platform = "ios"
        var manufacturer = "Apple"
        var model: String
        var osVersion: String
        var apiLevel = 0
        var locale: String
        var appVersion: String

        init(model: String, osVersion: String, locale: String, appVersion: String) {
            self.model = Self.bounded(model)
            self.osVersion = Self.bounded(osVersion)
            self.locale = locale.utf8.count <= 128 && locale.range(of: #"^[A-Za-z]{2,8}(?:-[A-Za-z0-9]{1,8})*\z"#, options: .regularExpression) != nil ? locale : "und"
            self.appVersion = Self.bounded(appVersion)
        }

        private static func bounded(_ text: String) -> String {
            var result = ""
            var bytes = 0
            for scalar in text.unicodeScalars where !CharacterSet.controlCharacters.contains(scalar) {
                bytes += scalar.utf8.count
                guard bytes <= 128 else { break }
                result.unicodeScalars.append(scalar)
            }
            return result
        }
    }

    struct Battery: Codable {
        enum State: String, Codable { case charging, discharging, full, unknown }

        let levelKnown: Bool
        let level: Int
        let state: State
        let powerSource: String
        let powerSave: Bool

        init(fraction: Float, state: State, powerSave: Bool) {
            levelKnown = (0...1).contains(fraction)
            level = levelKnown ? Int((fraction * 100).rounded()) : 0
            self.state = state
            powerSource = state == .discharging ? "none" : "unknown"
            self.powerSave = powerSave
        }
    }

    var info: Info?
    var battery: Battery?
}

#if canImport(UIKit)
import UIKit
import Network

enum GofastrDeviceSnapshot {
    static func read(_ request: MobileDeviceInfoRequest) -> MobileDeviceInfoResult {
        let device = UIDevice.current
        if request.operation == "info" {
            return MobileDeviceInfoResult(info: .init(
                model: device.model, osVersion: device.systemVersion,
                locale: Locale.current.identifier(.bcp47),
                appVersion: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""
            ))
        }

        let monitoring = device.isBatteryMonitoringEnabled
        if !monitoring { device.isBatteryMonitoringEnabled = true }
        defer { if !monitoring { device.isBatteryMonitoringEnabled = false } }
        let state: MobileDeviceInfoResult.Battery.State
        switch device.batteryState {
        case .charging: state = .charging
        case .unplugged: state = .discharging
        case .full: state = .full
        default: state = .unknown
        }
        return MobileDeviceInfoResult(battery: .init(
            fraction: device.batteryLevel, state: state,
            powerSave: ProcessInfo.processInfo.isLowPowerModeEnabled
        ))
    }
}

final class GofastrNetworkSnapshot {
    private let monitor = NWPathMonitor()
    private var completion: ((MobileServiceResult) -> Void)?
    private var deadline: DispatchWorkItem?

    func start(_ completion: @escaping (MobileServiceResult) -> Void) {
        self.completion = completion
        monitor.pathUpdateHandler = { [weak self] path in
            let interfaces: [(NWInterface.InterfaceType, String)] = [
                (.wifi, "wifi"), (.cellular, "cellular"), (.wiredEthernet, "ethernet")
            ]
            let transport = interfaces.first { path.usesInterfaceType($0.0) }?.1 ?? "other"
            let snapshot = MobileNetworkResult(connected: path.status == .satisfied, transport: transport, expensive: path.isExpensive)
            self?.finish(MobileServiceResult(status: "completed", network: snapshot))
        }
        let deadline = DispatchWorkItem { [weak self] in
            self?.finish(MobileServiceResult(status: "failed", message: "Network status could not be read."))
        }
        self.deadline = deadline
        DispatchQueue.main.asyncAfter(deadline: .now() + 2, execute: deadline)
        monitor.start(queue: .main)
    }

    func cancel() {
        completion = nil
        deadline?.cancel()
        deadline = nil
        monitor.pathUpdateHandler = nil
        monitor.cancel()
    }

    private func finish(_ result: MobileServiceResult) {
        guard let completion else { return }
        cancel()
        completion(result)
    }
}
#endif
