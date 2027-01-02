import Foundation

enum MobileMotionConstants {
    static let capability = "motion/v1"
    static let accelerometer = "accelerometer"
    static let gyroscope = "gyroscope"
    static let compass = "compass"
    static let barometer = "barometer"
    static let steps = "steps"
    static let usageDescriptionKey = "NSMotionUsageDescription"
    static let standardGravity: Double = 9.80665
    static let kilopascalsToHectopascals: Double = 10.0
    static let maxSteps: Int64 = 1_000_000_000
    static let sampleIntervalSeconds: TimeInterval = 0.05
    static let samplePeriodNanos: Int64 = 50_000_000
}

struct MobileMotionWatch: Decodable, Equatable {
    let generation: UInt64
    let accelerometer: UInt64
    let gyroscope: UInt64
    let compass: UInt64
    let barometer: UInt64
    let steps: UInt64
}

struct MobileMotionAvailability: Equatable {
    let accelerometer: Bool
    let gyroscope: Bool
    let compass: Bool
    let barometer: Bool
    let steps: Bool

    static let none = MobileMotionAvailability(
        accelerometer: false,
        gyroscope: false,
        compass: false,
        barometer: false,
        steps: false
    )

    func operations(hasMotionUsageDescription: Bool) -> [String] {
        var ops: [String] = []
        if accelerometer { ops.append(MobileMotionConstants.accelerometer) }
        if gyroscope { ops.append(MobileMotionConstants.gyroscope) }
        if compass { ops.append(MobileMotionConstants.compass) }
        if hasMotionUsageDescription && barometer { ops.append(MobileMotionConstants.barometer) }
        if hasMotionUsageDescription && steps { ops.append(MobileMotionConstants.steps) }
        return ops
    }
}

enum MobileMotionMath {
    static func hasMotionUsageDescription(_ raw: Any?) -> Bool {
        guard let text = raw as? String else { return false }
        return !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    static func timestampNanos(fromSeconds seconds: TimeInterval) -> Int64? {
        guard seconds.isFinite && seconds > 0.0 else { return nil }
        let scaled = (seconds * 1_000_000_000.0).rounded()
        guard scaled.isFinite && scaled >= 1.0 && scaled < Double(Int64.max) else { return nil }
        return Int64(scaled)
    }

    static func normalizeZero(_ value: Double) -> Double {
        value == 0.0 ? 0.0 : value
    }

    static func normalizeDegrees(_ raw: Double) -> Double? {
        guard raw.isFinite && raw >= 0.0 else { return nil }
        var degrees = raw.truncatingRemainder(dividingBy: 360.0)
        if degrees < 0.0 { degrees += 360.0 }
        if degrees >= 360.0 || degrees == 0.0 { degrees = 0.0 }
        guard degrees.isFinite && degrees >= 0.0 && degrees < 360.0 else { return nil }
        return degrees
    }

    /// Converts CoreMotion acceleration in g's (negative along +axis under
    /// gravity) to proper acceleration in m/s² matching device/motion.
    static func accelerationPayload(gX: Double, gY: Double, gZ: Double, timestampNanos: Int64) -> [String: Any]? {
        guard timestampNanos > 0, gX.isFinite, gY.isFinite, gZ.isFinite else { return nil }
        let x = normalizeZero(-gX * MobileMotionConstants.standardGravity)
        let y = normalizeZero(-gY * MobileMotionConstants.standardGravity)
        let z = normalizeZero(-gZ * MobileMotionConstants.standardGravity)
        guard x.isFinite, y.isFinite, z.isFinite else { return nil }
        return ["x": x, "y": y, "z": z, "timestampNanos": timestampNanos]
    }

    /// Encodes CoreMotion rotation rate in rad/s matching device/motion.
    static func angularVelocityPayload(x: Double, y: Double, z: Double, timestampNanos: Int64) -> [String: Any]? {
        guard timestampNanos > 0, x.isFinite, y.isFinite, z.isFinite else { return nil }
        return [
            "x": normalizeZero(x),
            "y": normalizeZero(y),
            "z": normalizeZero(z),
            "timestampNanos": timestampNanos
        ]
    }

    /// Encodes a calibrated magnetic heading in degrees [0, 360). Negative
    /// CoreMotion heading values (e.g. -1 when uncalibrated) are rejected.
    static func headingPayload(degrees raw: Double, timestampNanos: Int64) -> [String: Any]? {
        guard timestampNanos > 0, let degrees = normalizeDegrees(raw) else { return nil }
        return ["degrees": degrees, "timestampNanos": timestampNanos]
    }

    /// Converts CoreMotion barometric pressure in kilopascals to hectopascals.
    static func pressurePayload(kilopascals kPa: Double, timestampNanos: Int64) -> [String: Any]? {
        guard timestampNanos > 0, kPa.isFinite, kPa > 0.0 else { return nil }
        let hPa = kPa * MobileMotionConstants.kilopascalsToHectopascals
        guard hPa.isFinite, hPa > 0.0 else { return nil }
        return ["hectopascals": hPa, "timestampNanos": timestampNanos]
    }

    static func stepCountPayload(steps: Int64, timestampNanos: Int64) -> [String: Any]? {
        guard timestampNanos > 0, steps >= 0, steps <= MobileMotionConstants.maxSteps else { return nil }
        return ["steps": steps, "timestampNanos": timestampNanos]
    }
}

struct MobileMotionSampleGate {
    private var lastTimestampNanos: Int64 = 0
    private let minIntervalNanos: Int64

    init(minIntervalNanos: Int64 = MobileMotionConstants.samplePeriodNanos) {
        self.minIntervalNanos = max(0, minIntervalNanos)
    }

    mutating func accept(timestampNanos: Int64) -> Bool {
        guard timestampNanos > 0, timestampNanos > lastTimestampNanos else { return false }
        if lastTimestampNanos != 0 && timestampNanos - lastTimestampNanos < minIntervalNanos {
            return false
        }
        lastTimestampNanos = timestampNanos
        return true
    }
}

struct MobileMotionStepAccumulator {
    private var lastRaw: Int64 = 0
    private var deltaSteps: Int64 = 0
    private var gate: MobileMotionSampleGate

    init(minIntervalNanos: Int64 = MobileMotionConstants.samplePeriodNanos) {
        gate = MobileMotionSampleGate(minIntervalNanos: minIntervalNanos)
    }

    mutating func record(rawSteps: Int64, timestampNanos: Int64) -> [String: Any]? {
        guard rawSteps >= 0 else { return nil }
        guard gate.accept(timestampNanos: timestampNanos) else { return nil }
        if rawSteps < lastRaw {
            // Re-anchor on counter reset without emitting a negative jump.
            lastRaw = rawSteps
        } else {
            let increment = rawSteps - lastRaw
            if increment > MobileMotionConstants.maxSteps - deltaSteps {
                deltaSteps = MobileMotionConstants.maxSteps
            } else {
                deltaSteps += increment
            }
            lastRaw = rawSteps
        }
        return MobileMotionMath.stepCountPayload(steps: deltaSteps, timestampNanos: timestampNanos)
    }
}

typealias MobileMotionCancel = () -> Void
typealias MobileMotionSampleSink = ([String: Any]) -> Void
typealias MobileMotionObserverFactory = (@escaping MobileMotionSampleSink) -> MobileMotionCancel?

protocol MobileMotionProvider: AnyObject {
    func availableOperations() -> [String]
    func observeAccelerometer(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel?
    func observeGyroscope(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel?
    func observeCompass(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel?
    func observeBarometer(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel?
    func observeSteps(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel?
    func isAwaitingPermission(operation: String) -> Bool
}

extension MobileMotionProvider {
    func isAwaitingPermission(operation: String) -> Bool { false }
}

/// Manages one motion-interest long-poll loop and one bounded latest-wins
/// sample delivery slot per enabled motion sensor.
final class MobileMotionEventRelay {
    typealias CommandSender = ([String: Any]) -> MobileMotionWatch?
    typealias SampleSender = ([String: Any]) -> Void

    private let connection: String
    private let sendInterest: CommandSender
    private let sendSample: SampleSender
    private let callbackQueue: DispatchQueue
    private let waitQueue: DispatchQueue
    private let controlQueue: DispatchQueue
    private let isAwaitingPermission: (String) -> Bool

    private let stateLock = NSLock()
    private var closed = false
    private var ready = false
    private var waiting = false
    private var preservePromptOnSuspend = false
    private var epoch: UInt64 = 0
    private var resetEpoch: UInt64 = 0
    private var generation: UInt64 = 0
    private var lastWatch: MobileMotionWatch?

    private let accelerometer: Stream
    private let gyroscope: Stream
    private let compass: Stream
    private let barometer: Stream
    private let steps: Stream
    private var allStreams: [Stream] { [accelerometer, gyroscope, compass, barometer, steps] }

    init(
        connection: String,
        enabledOperations: Set<String>,
        provider: MobileMotionProvider,
        sendInterest: @escaping CommandSender,
        sendSample: @escaping SampleSender,
        callbackQueue: DispatchQueue = .main,
        waitQueue: DispatchQueue = DispatchQueue(label: "gofastr.native.motion.interest", qos: .utility),
        controlQueue: DispatchQueue = DispatchQueue(label: "gofastr.native.motion.samples", qos: .userInitiated)
    ) {
        self.connection = connection
        self.sendInterest = sendInterest
        self.sendSample = sendSample
        self.callbackQueue = callbackQueue
        self.waitQueue = waitQueue
        self.controlQueue = controlQueue
        self.isAwaitingPermission = { [weak provider] op in
            provider?.isAwaitingPermission(operation: op) ?? false
        }

        let deliver: (UInt64, String, [String: Any]) -> Void = { lease, field, sample in
            sendSample([
                "version": 1,
                "kind": "motion-sample",
                "connection": connection,
                "eventGeneration": lease,
                field: sample
            ])
        }

        accelerometer = Stream(
            operation: MobileMotionConstants.accelerometer,
            field: "acceleration",
            monotonicSteps: false,
            controlQueue: controlQueue,
            observe: enabledOperations.contains(MobileMotionConstants.accelerometer) ? { [weak provider] sink in provider?.observeAccelerometer(sink) } : nil,
            deliver: deliver
        )
        gyroscope = Stream(
            operation: MobileMotionConstants.gyroscope,
            field: "angularVelocity",
            monotonicSteps: false,
            controlQueue: controlQueue,
            observe: enabledOperations.contains(MobileMotionConstants.gyroscope) ? { [weak provider] sink in provider?.observeGyroscope(sink) } : nil,
            deliver: deliver
        )
        compass = Stream(
            operation: MobileMotionConstants.compass,
            field: "heading",
            monotonicSteps: false,
            controlQueue: controlQueue,
            observe: enabledOperations.contains(MobileMotionConstants.compass) ? { [weak provider] sink in provider?.observeCompass(sink) } : nil,
            deliver: deliver
        )
        barometer = Stream(
            operation: MobileMotionConstants.barometer,
            field: "pressure",
            monotonicSteps: false,
            controlQueue: controlQueue,
            observe: enabledOperations.contains(MobileMotionConstants.barometer) ? { [weak provider] sink in provider?.observeBarometer(sink) } : nil,
            deliver: deliver
        )
        steps = Stream(
            operation: MobileMotionConstants.steps,
            field: "stepCount",
            monotonicSteps: true,
            controlQueue: controlQueue,
            observe: enabledOperations.contains(MobileMotionConstants.steps) ? { [weak provider] sink in provider?.observeSteps(sink) } : nil,
            deliver: deliver
        )
    }

    deinit {
        close()
    }

    func foreground() {
        stateLock.lock()
        guard !closed else {
            stateLock.unlock()
            return
        }
        ready = true
        preservePromptOnSuspend = false
        epoch &+= 1
        let current = epoch
        let resumeWatch = lastWatch
        let shouldPoll = !waiting
        stateLock.unlock()

        if let resumeWatch {
            applyWatch(resumeWatch, expectedEpoch: current)
        }
        if shouldPoll {
            poll()
        }
    }

    func suspend(preservePermissionPrompt: Bool, invalidateLeases: Bool = false) {
        let keepPrompt = !invalidateLeases && preservePermissionPrompt
        stateLock.lock()
        ready = false
        preservePromptOnSuspend = keepPrompt
        epoch &+= 1
        if invalidateLeases {
            resetEpoch = epoch
            generation = 0
            lastWatch = nil
        }
        stateLock.unlock()
        stopAllStreams(preservePermissionPrompt: keepPrompt)
    }

    func stop() {
        suspend(preservePermissionPrompt: false, invalidateLeases: true)
    }

    func close() {
        stateLock.lock()
        closed = true
        ready = false
        preservePromptOnSuspend = false
        epoch &+= 1
        resetEpoch = epoch
        generation = 0
        lastWatch = nil
        stateLock.unlock()
        stopAllStreams(preservePermissionPrompt: false)
    }

    private func stopAllStreams(preservePermissionPrompt: Bool) {
        for stream in allStreams {
            if preservePermissionPrompt && stream.isActive && isAwaitingPermission(stream.operation) {
                continue
            }
            stream.update(lease: 0)
        }
    }

    private func applyWatch(_ watch: MobileMotionWatch, expectedEpoch: UInt64) {
        accelerometer.update(lease: watch.accelerometer)
        gyroscope.update(lease: watch.gyroscope)
        compass.update(lease: watch.compass)
        barometer.update(lease: watch.barometer)
        steps.update(lease: watch.steps)

        stateLock.lock()
        let stillValid = !closed && ready && epoch == expectedEpoch
        let preserve = preservePromptOnSuspend
        stateLock.unlock()
        if !stillValid {
            stopAllStreams(preservePermissionPrompt: preserve)
        }
    }

    private func shouldSendInterest(for pollEpoch: UInt64) -> Bool {
        stateLock.lock()
        defer { stateLock.unlock() }
        return !closed && ready && pollEpoch >= resetEpoch
    }

    private func poll() {
        stateLock.lock()
        guard !closed && ready && !waiting else {
            stateLock.unlock()
            return
        }
        waiting = true
        let current = epoch
        let cursor = generation
        stateLock.unlock()

        waitQueue.async { [weak self] in
            guard let self else { return }
            let sent: Bool
            let watch: MobileMotionWatch?
            if self.shouldSendInterest(for: current) {
                sent = true
                watch = self.sendInterest([
                    "version": 1,
                    "kind": "motion-interest",
                    "connection": self.connection,
                    "eventGeneration": cursor
                ])
            } else {
                sent = false
                watch = nil
            }
            self.callbackQueue.async { [weak self] in
                self?.handleInterest(epoch: current, sent: sent, watch: watch)
            }
        }
    }

    private func handleInterest(epoch current: UInt64, sent: Bool, watch: MobileMotionWatch?) {
        stateLock.lock()
        waiting = false
        guard !closed else {
            stateLock.unlock()
            return
        }
        if !sent || current < resetEpoch {
            let shouldRepoll = ready
            stateLock.unlock()
            if shouldRepoll { poll() }
            return
        }
        if let watch {
            generation = watch.generation
            lastWatch = watch
        } else {
            generation = 0
            lastWatch = nil
        }
        guard ready else {
            stateLock.unlock()
            return
        }
        guard let watch else {
            stateLock.unlock()
            stop()
            return
        }
        let activeEpoch = epoch
        stateLock.unlock()

        applyWatch(watch, expectedEpoch: activeEpoch)
        poll()
    }

    private final class Stream {
        let operation: String
        private let field: String
        private let monotonicSteps: Bool
        private let controlQueue: DispatchQueue
        private let observe: MobileMotionObserverFactory?
        private let deliverSample: (UInt64, String, [String: Any]) -> Void

        private let lock = NSLock()
        private var lease: UInt64 = 0
        private var carriedLease: UInt64 = 0
        private var carriedSteps: Int64 = 0
        private var leaseBaseSteps: Int64 = 0
        private var observerToken: UUID?
        private var pending: [String: Any]?
        private var queued = false
        private var cancel: MobileMotionCancel?

        init(
            operation: String,
            field: String,
            monotonicSteps: Bool,
            controlQueue: DispatchQueue,
            observe: MobileMotionObserverFactory?,
            deliver: @escaping (UInt64, String, [String: Any]) -> Void
        ) {
            self.operation = operation
            self.field = field
            self.monotonicSteps = monotonicSteps
            self.controlQueue = controlQueue
            self.observe = observe
            self.deliverSample = deliver
        }

        var isActive: Bool {
            lock.lock()
            defer { lock.unlock() }
            return lease != 0 && observerToken != nil
        }

        func update(lease next: UInt64) {
            lock.lock()
            guard lease != next, let observe else {
                lock.unlock()
                return
            }
            let previousCancel = cancel
            cancel = nil
            let token: UUID? = (next == 0) ? nil : UUID()
            lease = next
            observerToken = token
            pending = nil
            if monotonicSteps && next != 0 {
                if next == carriedLease {
                    leaseBaseSteps = carriedSteps
                } else {
                    carriedLease = next
                    carriedSteps = 0
                    leaseBaseSteps = 0
                }
            }
            lock.unlock()

            previousCancel?()

            guard let token else { return }
            let startedCancel = observe { [weak self] sample in
                self?.offer(token: token, sample: sample)
            }

            lock.lock()
            if observerToken == token {
                if let startedCancel {
                    cancel = startedCancel
                } else {
                    observerToken = nil
                    pending = nil
                }
                lock.unlock()
            } else {
                lock.unlock()
                startedCancel?()
            }
        }

        private func offer(token: UUID, sample: [String: Any]) {
            lock.lock()
            guard observerToken == token else {
                lock.unlock()
                return
            }
            var outgoing = sample
            if monotonicSteps {
                guard let rawDelta = (sample["steps"] as? Int64) ?? (sample["steps"] as? NSNumber)?.int64Value,
                      rawDelta >= 0,
                      let ts = (sample["timestampNanos"] as? Int64) ?? (sample["timestampNanos"] as? NSNumber)?.int64Value,
                      ts > 0 else {
                    lock.unlock()
                    return
                }
                let total: Int64
                if rawDelta > MobileMotionConstants.maxSteps - leaseBaseSteps {
                    total = MobileMotionConstants.maxSteps
                } else {
                    total = leaseBaseSteps + rawDelta
                }
                if total > carriedSteps { carriedSteps = total }
                outgoing = ["steps": carriedSteps, "timestampNanos": ts]
            }
            pending = outgoing
            if queued {
                lock.unlock()
                return
            }
            queued = true
            lock.unlock()

            controlQueue.async { [weak self] in
                self?.deliver()
            }
        }

        private func deliver() {
            lock.lock()
            let observedLease = lease
            let sample = pending
            pending = nil
            queued = false
            lock.unlock()
            guard observedLease != 0, let sample else { return }
            deliverSample(observedLease, field, sample)
        }
    }
}

#if canImport(CoreMotion) && os(iOS) && !targetEnvironment(macCatalyst)
import CoreMotion

final class CoreMotionSensorProvider: MobileMotionProvider {
    private let manager: CMMotionManager
    private let lock = NSLock()
    private var altimeter: CMAltimeter?
    private var pedometer: CMPedometer?

    private let accelQueue = CoreMotionSensorProvider.makeQueue("gofastr.native.motion.accel")
    private let gyroQueue = CoreMotionSensorProvider.makeQueue("gofastr.native.motion.gyro")
    private let compassQueue = CoreMotionSensorProvider.makeQueue("gofastr.native.motion.compass")
    private let barometerQueue = CoreMotionSensorProvider.makeQueue("gofastr.native.motion.barometer")

    private var accelToken: UUID?
    private var gyroToken: UUID?
    private var compassToken: UUID?
    private var barometerToken: UUID?
    private var stepsToken: UUID?

    private let usageDescriptionReader: () -> Any?

    init(usageDescriptionReader: @escaping () -> Any? = {
        Bundle.main.object(forInfoDictionaryKey: MobileMotionConstants.usageDescriptionKey)
    }) {
        let manager = CMMotionManager()
        manager.showsDeviceMovementDisplay = false
        self.manager = manager
        self.usageDescriptionReader = usageDescriptionReader
    }

    deinit {
        stopAll()
    }

    private static func makeQueue(_ name: String) -> OperationQueue {
        let queue = OperationQueue()
        queue.name = name
        queue.maxConcurrentOperationCount = 1
        queue.qualityOfService = .userInitiated
        return queue
    }

    private var hasMotionUsageDescription: Bool {
        MobileMotionMath.hasMotionUsageDescription(usageDescriptionReader())
    }

    func availableOperations() -> [String] {
        let compassAvailable = manager.isDeviceMotionAvailable &&
            CMMotionManager.availableAttitudeReferenceFrames().contains(.xMagneticNorthZVertical)
        let availability = MobileMotionAvailability(
            accelerometer: manager.isAccelerometerAvailable,
            gyroscope: manager.isGyroAvailable,
            compass: compassAvailable,
            barometer: CMAltimeter.isRelativeAltitudeAvailable(),
            steps: CMPedometer.isStepCountingAvailable()
        )
        return availability.operations(hasMotionUsageDescription: hasMotionUsageDescription)
    }

    func isAwaitingPermission(operation: String) -> Bool {
        lock.lock()
        let active: Bool
        switch operation {
        case MobileMotionConstants.barometer:
            active = barometerToken != nil
        case MobileMotionConstants.steps:
            active = stepsToken != nil
        default:
            active = false
        }
        lock.unlock()
        guard active else { return false }
        switch operation {
        case MobileMotionConstants.barometer:
            return CMAltimeter.authorizationStatus() == .notDetermined
        case MobileMotionConstants.steps:
            return CMPedometer.authorizationStatus() == .notDetermined
        default:
            return false
        }
    }

    func observeAccelerometer(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? {
        guard manager.isAccelerometerAvailable else { return nil }
        let token = UUID()
        lock.lock()
        accelToken = token
        lock.unlock()

        var gate = MobileMotionSampleGate()
        manager.accelerometerUpdateInterval = MobileMotionConstants.sampleIntervalSeconds
        manager.startAccelerometerUpdates(to: accelQueue) { [weak self] data, error in
            guard let self else { return }
            if error != nil {
                self.stopAccelerometer(token: token)
                return
            }
            guard let data else { return }
            self.lock.lock()
            let active = self.accelToken == token
            self.lock.unlock()
            guard active,
                  let ts = MobileMotionMath.timestampNanos(fromSeconds: data.timestamp),
                  let payload = MobileMotionMath.accelerationPayload(
                    gX: data.acceleration.x,
                    gY: data.acceleration.y,
                    gZ: data.acceleration.z,
                    timestampNanos: ts
                  ),
                  gate.accept(timestampNanos: ts) else { return }
            sink(payload)
        }
        return { [weak self] in self?.stopAccelerometer(token: token) }
    }

    func observeGyroscope(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? {
        guard manager.isGyroAvailable else { return nil }
        let token = UUID()
        lock.lock()
        gyroToken = token
        lock.unlock()

        var gate = MobileMotionSampleGate()
        manager.gyroUpdateInterval = MobileMotionConstants.sampleIntervalSeconds
        manager.startGyroUpdates(to: gyroQueue) { [weak self] data, error in
            guard let self else { return }
            if error != nil {
                self.stopGyroscope(token: token)
                return
            }
            guard let data else { return }
            self.lock.lock()
            let active = self.gyroToken == token
            self.lock.unlock()
            guard active,
                  let ts = MobileMotionMath.timestampNanos(fromSeconds: data.timestamp),
                  let payload = MobileMotionMath.angularVelocityPayload(
                    x: data.rotationRate.x,
                    y: data.rotationRate.y,
                    z: data.rotationRate.z,
                    timestampNanos: ts
                  ),
                  gate.accept(timestampNanos: ts) else { return }
            sink(payload)
        }
        return { [weak self] in self?.stopGyroscope(token: token) }
    }

    func observeCompass(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? {
        guard manager.isDeviceMotionAvailable,
              CMMotionManager.availableAttitudeReferenceFrames().contains(.xMagneticNorthZVertical) else { return nil }
        let token = UUID()
        lock.lock()
        compassToken = token
        lock.unlock()

        var gate = MobileMotionSampleGate()
        manager.showsDeviceMovementDisplay = false
        manager.deviceMotionUpdateInterval = MobileMotionConstants.sampleIntervalSeconds
        manager.startDeviceMotionUpdates(using: .xMagneticNorthZVertical, to: compassQueue) { [weak self] data, error in
            guard let self else { return }
            if error != nil {
                self.stopCompass(token: token)
                return
            }
            guard let data else { return }
            self.lock.lock()
            let active = self.compassToken == token
            self.lock.unlock()
            guard active,
                  let ts = MobileMotionMath.timestampNanos(fromSeconds: data.timestamp),
                  let payload = MobileMotionMath.headingPayload(degrees: data.heading, timestampNanos: ts),
                  gate.accept(timestampNanos: ts) else { return }
            sink(payload)
        }
        return { [weak self] in self?.stopCompass(token: token) }
    }

    func observeBarometer(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? {
        guard hasMotionUsageDescription,
              CMAltimeter.isRelativeAltitudeAvailable() else { return nil }
        let auth = CMAltimeter.authorizationStatus()
        guard auth != .denied && auth != .restricted else { return nil }

        let token = UUID()
        lock.lock()
        barometerToken = token
        let alt = altimeter ?? CMAltimeter()
        altimeter = alt
        lock.unlock()

        var gate = MobileMotionSampleGate()
        alt.startRelativeAltitudeUpdates(to: barometerQueue) { [weak self] data, error in
            guard let self else { return }
            if error != nil {
                self.stopBarometer(token: token)
                return
            }
            guard let data else { return }
            self.lock.lock()
            let active = self.barometerToken == token
            self.lock.unlock()
            guard active,
                  let ts = MobileMotionMath.timestampNanos(fromSeconds: data.timestamp),
                  let payload = MobileMotionMath.pressurePayload(
                    kilopascals: data.pressure.doubleValue,
                    timestampNanos: ts
                  ),
                  gate.accept(timestampNanos: ts) else { return }
            sink(payload)
        }
        return { [weak self] in self?.stopBarometer(token: token) }
    }

    func observeSteps(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? {
        guard hasMotionUsageDescription,
              CMPedometer.isStepCountingAvailable() else { return nil }
        let auth = CMPedometer.authorizationStatus()
        guard auth != .denied && auth != .restricted else { return nil }

        let token = UUID()
        lock.lock()
        stepsToken = token
        let ped = pedometer ?? CMPedometer()
        pedometer = ped
        lock.unlock()

        var accumulator = MobileMotionStepAccumulator()
        ped.startUpdates(from: Date()) { [weak self] data, error in
            guard let self else { return }
            if error != nil {
                self.stopSteps(token: token)
                return
            }
            guard let data else { return }
            self.lock.lock()
            let active = self.stepsToken == token
            let payload: [String: Any]?
            if active,
               let ts = MobileMotionMath.timestampNanos(fromSeconds: ProcessInfo.processInfo.systemUptime) {
                payload = accumulator.record(rawSteps: data.numberOfSteps.int64Value, timestampNanos: ts)
            } else {
                payload = nil
            }
            self.lock.unlock()
            if let payload { sink(payload) }
        }
        return { [weak self] in self?.stopSteps(token: token) }
    }

    private func stopAccelerometer(token: UUID) {
        lock.lock()
        guard accelToken == token else { lock.unlock(); return }
        accelToken = nil
        lock.unlock()
        manager.stopAccelerometerUpdates()
        accelQueue.cancelAllOperations()
    }

    private func stopGyroscope(token: UUID) {
        lock.lock()
        guard gyroToken == token else { lock.unlock(); return }
        gyroToken = nil
        lock.unlock()
        manager.stopGyroUpdates()
        gyroQueue.cancelAllOperations()
    }

    private func stopCompass(token: UUID) {
        lock.lock()
        guard compassToken == token else { lock.unlock(); return }
        compassToken = nil
        lock.unlock()
        manager.stopDeviceMotionUpdates()
        compassQueue.cancelAllOperations()
    }

    private func stopBarometer(token: UUID) {
        lock.lock()
        guard barometerToken == token else { lock.unlock(); return }
        barometerToken = nil
        let alt = altimeter
        lock.unlock()
        alt?.stopRelativeAltitudeUpdates()
        barometerQueue.cancelAllOperations()
    }

    private func stopSteps(token: UUID) {
        lock.lock()
        guard stepsToken == token else { lock.unlock(); return }
        stepsToken = nil
        let ped = pedometer
        lock.unlock()
        ped?.stopUpdates()
    }

    private func stopAll() {
        lock.lock()
        accelToken = nil
        gyroToken = nil
        compassToken = nil
        barometerToken = nil
        stepsToken = nil
        let alt = altimeter
        let ped = pedometer
        lock.unlock()
        manager.stopAccelerometerUpdates()
        manager.stopGyroUpdates()
        manager.stopDeviceMotionUpdates()
        alt?.stopRelativeAltitudeUpdates()
        ped?.stopUpdates()
        accelQueue.cancelAllOperations()
        gyroQueue.cancelAllOperations()
        compassQueue.cancelAllOperations()
        barometerQueue.cancelAllOperations()
    }
}

enum MobileMotionEnvironment {
    static func makeDefaultProvider() -> MobileMotionProvider {
        CoreMotionSensorProvider()
    }
}
#else
final class UnavailableMotionSensorProvider: MobileMotionProvider {
    func availableOperations() -> [String] { [] }
    func observeAccelerometer(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? { nil }
    func observeGyroscope(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? { nil }
    func observeCompass(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? { nil }
    func observeBarometer(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? { nil }
    func observeSteps(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? { nil }
}

enum MobileMotionEnvironment {
    static func makeDefaultProvider() -> MobileMotionProvider {
        UnavailableMotionSensorProvider()
    }
}
#endif
