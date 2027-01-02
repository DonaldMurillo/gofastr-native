import Foundation

public struct GofastrBackgroundJobWork {
    let executeHandler: () throws -> Void
    let cancelHandler: () -> Void
    let setProgressHandler: (((Int64, Int64, String) -> Bool)?) -> Void
    let lastErrorCodeHandler: () -> String

    public init(
        execute: @escaping () throws -> Void,
        cancel: @escaping () -> Void,
        setProgressListener: @escaping (((Int64, Int64, String) -> Bool)?) -> Void = { _ in },
        lastErrorCode: @escaping () -> String = { "" }
    ) {
        self.executeHandler = execute
        self.cancelHandler = cancel
        self.setProgressHandler = setProgressListener
        self.lastErrorCodeHandler = lastErrorCode
    }

    func execute() throws { try executeHandler() }
    func cancel() { cancelHandler() }
    func setProgressListener(_ listener: ((Int64, Int64, String) -> Bool)?) { setProgressHandler(listener) }
    func lastErrorCode() -> String { lastErrorCodeHandler() }
}

enum MobileBackgroundJobValidation {
    static let maxJobs = 32
    static let minIntervalMinutes = 15
    static let maxMinutes = 7 * 24 * 60
    static let maxProgressLabelBytes = 128
    static let maxErrorCodeBytes = 64
    static let maxRecordBytes = 4096
    static let runMillis: Int64 = 25_000

    static let phaseIdle = "idle"
    static let phaseScheduled = "scheduled"
    static let phaseRunning = "running"
    static let phaseSucceeded = "succeeded"
    static let phaseFailed = "failed"
    static let phaseCancelled = "cancelled"

    static let errorFailed = "failed"
    static let errorTimeout = "timeout"
    static let errorCancelled = "cancelled"
    static let errorInterrupted = "interrupted"

    static func validName(_ value: String) -> Bool {
        validToken(value, maxBytes: 64)
    }

    static func validErrorCode(_ value: String) -> Bool {
        validToken(value, maxBytes: maxErrorCodeBytes)
    }

    static func safeErrorCode(_ value: String?) -> String {
        guard let value, validErrorCode(value) else { return errorFailed }
        return value
    }

    static func validPhase(_ value: String) -> Bool {
        [phaseIdle, phaseScheduled, phaseRunning, phaseSucceeded, phaseFailed, phaseCancelled].contains(value)
    }

    static func validProgressLabel(_ value: String) -> Bool {
        value.utf8.count <= maxProgressLabelBytes &&
            !value.unicodeScalars.contains { $0.properties.generalCategory == .control }
    }

    static func validTaskIdentifier(_ value: String) -> Bool {
        !value.isEmpty && value.utf8.count <= 200 &&
            !value.hasPrefix(".") && !value.hasSuffix(".") && !value.contains("..") &&
            value.utf8.allSatisfy {
                (48...57).contains($0) || (65...90).contains($0) || (97...122).contains($0) || $0 == 45 || $0 == 46 || $0 == 95
            }
    }

    private static func validToken(_ value: String, maxBytes: Int) -> Bool {
        let bytes = Array(value.utf8)
        guard !bytes.isEmpty, bytes.count <= maxBytes, (97...122).contains(bytes[0]) else { return false }
        return bytes.allSatisfy { (97...122).contains($0) || (48...57).contains($0) || $0 == 95 || $0 == 45 }
    }
}

struct MobileBackgroundJobSpec: Codable, Equatable {
    let kind: String
    var delayMinutes: Int? = nil
    var intervalMinutes: Int? = nil
    var network: String? = nil
    var requiresCharging: Bool? = nil

    func validate() throws {
        let delay = delayMinutes ?? 0
        let interval = intervalMinutes ?? 0
        switch kind {
        case "one-shot":
            guard (0...MobileBackgroundJobValidation.maxMinutes).contains(delay), interval == 0 else {
                throw MobileServiceFailure.invalid
            }
        case "periodic":
            guard (MobileBackgroundJobValidation.minIntervalMinutes...MobileBackgroundJobValidation.maxMinutes).contains(interval), delay == 0 else {
                throw MobileServiceFailure.invalid
            }
        default:
            throw MobileServiceFailure.invalid
        }
        guard ["", "connected", "unmetered"].contains(network ?? "") else {
            throw MobileServiceFailure.invalid
        }
    }
}

struct MobileBackgroundJobRequest: Codable, Equatable {
    let operation: String
    let name: String
    var spec: MobileBackgroundJobSpec? = nil

    func validate() throws {
        guard MobileBackgroundJobValidation.validName(name) else {
            throw MobileServiceFailure.invalid
        }
        switch operation {
        case "schedule":
            guard let spec else { throw MobileServiceFailure.invalid }
            try spec.validate()
        case "cancel", "status":
            guard spec == nil else { throw MobileServiceFailure.invalid }
        default:
            throw MobileServiceFailure.invalid
        }
    }
}

struct MobileBackgroundJobProgress: Codable, Equatable {
    let completed: Int64
    let total: Int64
    var label: String? = nil

    func isValid() -> Bool {
        completed >= 0 && total >= 0 && (total == 0 || completed <= total) &&
            MobileBackgroundJobValidation.validProgressLabel(label ?? "")
    }
}

struct MobileBackgroundJobState: Codable, Equatable {
    let name: String
    let scheduled: Bool
    var phase: String? = nil
    var progress: MobileBackgroundJobProgress? = nil
    var lastRunAtMillis: Int64? = nil
    var attemptCount: Int? = nil
    var lastErrorCode: String? = nil
    var persisted: Bool? = nil
}

struct MobileBackgroundJobConfiguration: Equatable {
    let jobsByName: [String: String]
    let allowsFetch: Bool
    let allowsProcessing: Bool

    var isEnabled: Bool { !jobsByName.isEmpty && (allowsFetch || allowsProcessing) }

    var orderedJobs: [(name: String, identifier: String)] {
        jobsByName.keys.sorted().compactMap { name in
            jobsByName[name].map { (name: name, identifier: $0) }
        }
    }

    static func parse(
        jobsDict: [String: Any]?,
        permittedIdentifiers: [String]?,
        refreshIdentifier: String?,
        backgroundModes: [String]?
    ) -> MobileBackgroundJobConfiguration {
        let modes = Set(backgroundModes ?? [])
        let allowsFetch = modes.contains("fetch")
        let allowsProcessing = modes.contains("processing")
        guard let jobsDict, !jobsDict.isEmpty, let permittedIdentifiers, !permittedIdentifiers.isEmpty else {
            return MobileBackgroundJobConfiguration(jobsByName: [:], allowsFetch: allowsFetch, allowsProcessing: allowsProcessing)
        }
        let permitted = Set(permittedIdentifiers)
        var identifierCounts: [String: Int] = [:]
        for (name, raw) in jobsDict {
            guard MobileBackgroundJobValidation.validName(name),
                  let identifier = raw as? String,
                  MobileBackgroundJobValidation.validTaskIdentifier(identifier) else {
                continue
            }
            identifierCounts[identifier, default: 0] += 1
        }
        var resolved: [String: String] = [:]
        for name in jobsDict.keys.sorted() {
            guard resolved.count < MobileBackgroundJobValidation.maxJobs,
                  MobileBackgroundJobValidation.validName(name),
                  let identifier = jobsDict[name] as? String,
                  MobileBackgroundJobValidation.validTaskIdentifier(identifier),
                  permitted.contains(identifier),
                  identifier != refreshIdentifier,
                  identifierCounts[identifier] == 1 else {
                continue
            }
            resolved[name] = identifier
        }
        return MobileBackgroundJobConfiguration(jobsByName: resolved, allowsFetch: allowsFetch, allowsProcessing: allowsProcessing)
    }
}

enum MobileBackgroundJobPlan: Equatable {
    case appRefresh(identifier: String, earliestBeginDate: Date?)
    case processing(identifier: String, earliestBeginDate: Date?, requiresNetworkConnectivity: Bool, requiresExternalPower: Bool)
    case unsupported(String)

    static func resolve(
        identifier: String,
        spec: MobileBackgroundJobSpec,
        configuration: MobileBackgroundJobConfiguration,
        now: Date
    ) -> MobileBackgroundJobPlan {
        if spec.kind == "periodic" {
            return .unsupported("iOS BackgroundTasks supports one-shot named jobs only; use background-refresh/v1 for periodic app refresh.")
        }
        let network = spec.network ?? ""
        if network == "unmetered" {
            return .unsupported("iOS BackgroundTasks cannot enforce an unmetered-network scheduling constraint.")
        }
        let delayMinutes = spec.delayMinutes ?? 0
        let earliestBeginDate = delayMinutes > 0 ? now.addingTimeInterval(TimeInterval(delayMinutes * 60)) : nil
        let requiresNetwork = network == "connected"
        let requiresPower = spec.requiresCharging == true
        if requiresNetwork || requiresPower {
            guard configuration.allowsProcessing else {
                return .unsupported("This iOS build is not configured for background processing tasks.")
            }
            return .processing(
                identifier: identifier,
                earliestBeginDate: earliestBeginDate,
                requiresNetworkConnectivity: requiresNetwork,
                requiresExternalPower: requiresPower
            )
        }
        if configuration.allowsFetch {
            return .appRefresh(identifier: identifier, earliestBeginDate: earliestBeginDate)
        }
        if configuration.allowsProcessing {
            return .processing(
                identifier: identifier,
                earliestBeginDate: earliestBeginDate,
                requiresNetworkConnectivity: false,
                requiresExternalPower: false
            )
        }
        return .unsupported("This iOS build is not configured for background tasks.")
    }
}

enum MobileBackgroundJobPermission: Equatable {
    case available
    case denied
    case restricted
}

enum MobileBackgroundJobSubmitError: Equatable {
    case unavailable
    case notPermitted
    case tooManyPendingTaskRequests
    case failed
}

protocol MobileBackgroundJobScheduler {
    var isSupportedPlatform: Bool { get }
    func submit(_ plan: MobileBackgroundJobPlan) -> MobileBackgroundJobSubmitError?
    func cancel(identifier: String)
    func getPendingIdentifiers(completion: @escaping (Set<String>) -> Void)
}

struct MobileBackgroundJobRecord: Codable, Equatable {
    let name: String
    var phase: String = MobileBackgroundJobValidation.phaseIdle
    var progress: MobileBackgroundJobProgress? = nil
    var lastRunAtMillis: Int64 = 0
    var attemptCount: Int = 0
    var lastErrorCode: String = ""
    var generation: String = ""
    var cancelPending: Bool = false

    mutating func clearProgress() {
        progress = nil
    }

    mutating func markScheduled(generation newGeneration: String) {
        phase = MobileBackgroundJobValidation.phaseScheduled
        generation = newGeneration
        cancelPending = false
        lastErrorCode = ""
        clearProgress()
    }

    mutating func markCancelled() {
        phase = MobileBackgroundJobValidation.phaseCancelled
        generation = ""
        cancelPending = false
        clearProgress()
    }

    func state(scheduled: Bool) -> MobileBackgroundJobState {
        // iOS BGTaskScheduler does not guarantee schedule survival across device reboot,
        // so `persisted` is intentionally omitted (false) even though local status metadata survives app restarts.
        MobileBackgroundJobState(
            name: name,
            scheduled: scheduled,
            phase: phase,
            progress: progress,
            lastRunAtMillis: lastRunAtMillis > 0 ? lastRunAtMillis : nil,
            attemptCount: attemptCount > 0 ? attemptCount : nil,
            lastErrorCode: lastErrorCode.isEmpty ? nil : lastErrorCode,
            persisted: nil
        )
    }
}

final class MobileBackgroundJobStore {
    let directory: URL
    private let fileManager: FileManager
    /// Records of events that happened but could not be written yet. They
    /// replace the file until a later save succeeds or the process ends.
    private var unsaved: [String: MobileBackgroundJobRecord] = [:]

    init(directory: URL, fileManager: FileManager = .default) {
        self.directory = directory
        self.fileManager = fileManager
    }

    static func defaultDirectory(fileManager: FileManager = .default) -> URL {
        let base = fileManager.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? fileManager.temporaryDirectory
        return base.appendingPathComponent("gofastr-jobs", isDirectory: true)
    }

    func fileURL(for name: String) -> URL? {
        guard MobileBackgroundJobValidation.validName(name) else { return nil }
        return directory.appendingPathComponent("\(name).json", isDirectory: false)
    }

    func loadOrNew(name: String) -> MobileBackgroundJobRecord {
        load(name: name) ?? MobileBackgroundJobRecord(name: name)
    }

    func load(name: String) -> MobileBackgroundJobRecord? {
        unsaved[name] ?? read(name: name)
    }

    /// Saves an event that already happened, and keeps it in memory if the
    /// write fails. Use save for a change that must not happen without a write.
    @discardableResult
    func record(_ record: MobileBackgroundJobRecord) -> Bool {
        if save(record) { return true }
        unsaved[record.name] = record
        return false
    }

    func retryUnsaved(name: String) {
        if let record = unsaved[name] { _ = save(record) }
    }

    private func read(name: String) -> MobileBackgroundJobRecord? {
        guard let url = fileURL(for: name), fileManager.fileExists(atPath: url.path) else { return nil }
        guard let attrs = try? fileManager.attributesOfItem(atPath: url.path),
              let size = attrs[.size] as? NSNumber,
              size.intValue >= 0, size.intValue <= MobileBackgroundJobValidation.maxRecordBytes,
              let data = try? Data(contentsOf: url),
              data.count <= MobileBackgroundJobValidation.maxRecordBytes,
              let decoded = try? JSONDecoder().decode(MobileBackgroundJobRecord.self, from: data) else {
            return nil
        }
        var record = MobileBackgroundJobRecord(name: name)
        record.phase = MobileBackgroundJobValidation.validPhase(decoded.phase) ? decoded.phase : MobileBackgroundJobValidation.phaseIdle
        record.lastRunAtMillis = max(0, decoded.lastRunAtMillis)
        record.attemptCount = max(0, decoded.attemptCount)
        record.lastErrorCode = MobileBackgroundJobValidation.validErrorCode(decoded.lastErrorCode) ? decoded.lastErrorCode : ""
        record.generation = decoded.generation.utf8.count <= 64 ? decoded.generation : ""
        record.cancelPending = decoded.cancelPending
        if let progress = decoded.progress, progress.isValid() {
            let trimmedLabel = (progress.label ?? "").isEmpty ? nil : progress.label
            record.progress = MobileBackgroundJobProgress(completed: progress.completed, total: progress.total, label: trimmedLabel)
        }
        return record
    }

    func save(_ record: MobileBackgroundJobRecord) -> Bool {
        guard let url = fileURL(for: record.name) else { return false }
        do {
            try fileManager.createDirectory(at: directory, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
            var dirValues = URLResourceValues()
            dirValues.isExcludedFromBackup = true
            var mutableDir = directory
            try? mutableDir.setResourceValues(dirValues)
            let data = try JSONEncoder().encode(record)
            guard data.count <= MobileBackgroundJobValidation.maxRecordBytes else { return false }
            #if os(iOS)
            try data.write(to: url, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
            #else
            try data.write(to: url, options: [.atomic])
            #endif
            unsaved[record.name] = nil
            return true
        } catch {
            return false
        }
    }
}

final class MobileBackgroundJobCoordinator {
    private final class ActiveRun {
        let name: String
        let generation: String
        var work: GofastrBackgroundJobWork?
        var retired = false
        var expired = false
        var succeeded = false

        init(name: String, generation: String) {
            self.name = name
            self.generation = generation
        }
    }

    private let configurationProvider: () -> MobileBackgroundJobConfiguration
    private let scheduler: MobileBackgroundJobScheduler
    private let store: MobileBackgroundJobStore
    private let nowProvider: () -> Date
    private let stateQueue = DispatchQueue(label: "gofastr.native.background-jobs.state")
    private let workQueue = DispatchQueue(label: "gofastr.native.background-jobs.work", qos: .utility, attributes: .concurrent)
    private let completionQueue: DispatchQueue
    private var activeRuns: [String: ActiveRun] = [:]
    private var mutationRevisions: [String: UInt64] = [:]

    init(
        configuration: @escaping () -> MobileBackgroundJobConfiguration,
        scheduler: MobileBackgroundJobScheduler,
        store: MobileBackgroundJobStore,
        now: @escaping () -> Date = Date.init,
        completionQueue: DispatchQueue = .main
    ) {
        self.configurationProvider = configuration
        self.scheduler = scheduler
        self.store = store
        self.nowProvider = now
        self.completionQueue = completionQueue
    }

    func perform(
        _ request: MobileBackgroundJobRequest,
        permission: MobileBackgroundJobPermission = .available,
        completion: @escaping (MobileServiceResult) -> Void
    ) {
        let deliver: (MobileServiceResult) -> Void = { [completionQueue] result in
            completionQueue.async { completion(result) }
        }
        stateQueue.async {
            do {
                try request.validate()
            } catch {
                deliver(MobileServiceResult(status: "failed", message: "The background job request could not be processed."))
                return
            }
            guard self.scheduler.isSupportedPlatform else {
                deliver(MobileServiceResult(status: "unsupported", message: "Background jobs are unavailable on this platform."))
                return
            }
            let config = self.configurationProvider()
            guard config.isEnabled else {
                deliver(MobileServiceResult(status: "unsupported", message: "Named background jobs are not configured for this build."))
                return
            }
            guard let identifier = config.jobsByName[request.name] else {
                deliver(MobileServiceResult(status: "failed", message: "This background job was not declared in the app build."))
                return
            }
            switch request.operation {
            case "schedule":
                guard let spec = request.spec else {
                    deliver(MobileServiceResult(status: "failed", message: "The background job request could not be processed."))
                    return
                }
                let plan = MobileBackgroundJobPlan.resolve(
                    identifier: identifier,
                    spec: spec,
                    configuration: config,
                    now: self.nowProvider()
                )
                if case .unsupported(let message) = plan {
                    deliver(MobileServiceResult(status: "unsupported", message: message))
                    return
                }
                switch permission {
                case .denied:
                    deliver(MobileServiceResult(status: "denied", message: "Background App Refresh is off for this app in Settings.", permission: "denied"))
                    return
                case .restricted:
                    deliver(MobileServiceResult(status: "denied", message: "Background App Refresh is restricted on this device.", permission: "restricted"))
                    return
                case .available:
                    break
                }
                if let submitError = self.scheduler.submit(plan) {
                    deliver(Self.mapSubmitError(submitError))
                    return
                }
                self.bumpRevisionLocked(name: request.name)
                let retiredWork = self.retireLocked(name: request.name)
                if let retiredWork {
                    self.workQueue.async { retiredWork.cancel() }
                }
                var record = self.store.loadOrNew(name: request.name)
                record.markScheduled(generation: UUID().uuidString.lowercased())
                guard self.store.record(record) else {
                    deliver(MobileServiceResult(status: "failed", message: "iOS scheduled the job. The new job status could not be saved."))
                    return
                }
                deliver(Self.completed(record.state(scheduled: true)))
            case "cancel":
                self.bumpRevisionLocked(name: request.name)
                var record = self.store.loadOrNew(name: request.name)
                record.cancelPending = true
                guard self.store.save(record) else {
                    deliver(MobileServiceResult(status: "failed", message: "The background job status could not be saved."))
                    return
                }
                guard self.finishCancelLocked(&record, identifier: identifier) else {
                    deliver(MobileServiceResult(status: "failed", message: "The job has no schedule. The cancellation status could not be saved."))
                    return
                }
                deliver(Self.completed(record.state(scheduled: false)))
            case "status":
                self.resolveStatusLocked(name: request.name, identifier: identifier, remainingRetries: 3, deliver: deliver)
            default:
                deliver(MobileServiceResult(status: "failed", message: "The background job request could not be processed."))
            }
        }
    }

    func handleLaunch(
        name: String,
        ready: @escaping (@escaping () -> Void) -> Void,
        prepare: @escaping (String, Int64) throws -> GofastrBackgroundJobWork,
        installExpirationHandler: (@escaping () -> Void) -> Void,
        completeTask: @escaping (Bool) -> Void
    ) {
        let completion = MobileBackgroundJobTaskCompletion(completeTask)
        let admitted: ActiveRun? = stateQueue.sync {
            self.bumpRevisionLocked(name: name)
            let retiredPrevious = self.retireLocked(name: name)
            if let retiredPrevious {
                self.workQueue.async { retiredPrevious.cancel() }
            }
            self.store.retryUnsaved(name: name)
            var existing = self.store.loadOrNew(name: name)
            if existing.cancelPending || existing.phase == MobileBackgroundJobValidation.phaseCancelled {
                // iOS had already delivered this launch when the cancel arrived,
                // or the process ended before the cancel finished.
                existing.markCancelled()
                self.store.record(existing)
                return nil
            }
            let generation = existing.generation.isEmpty ? UUID().uuidString.lowercased() : existing.generation
            let run = ActiveRun(name: name, generation: generation)
            self.activeRuns[name] = run
            return run
        }
        guard let activeRun = admitted else {
            completion.finish(false)
            return
        }

        installExpirationHandler { [weak self] in
            guard let self else {
                completion.finish(false)
                return
            }
            let (workToCancel, succeeded): (GofastrBackgroundJobWork?, Bool) = self.stateQueue.sync {
                guard self.activeRuns[name] === activeRun, !activeRun.retired else { return (nil, activeRun.succeeded) }
                self.bumpRevisionLocked(name: name)
                activeRun.expired = true
                var record = self.store.loadOrNew(name: name)
                // The generation is empty when there was no record, or when a
                // status call reset it between delivery and admission.
                if record.generation == activeRun.generation || record.generation.isEmpty {
                    if record.phase == MobileBackgroundJobValidation.phaseRunning {
                        record.lastRunAtMillis = max(record.lastRunAtMillis, self.nowMillis())
                    } else {
                        // iOS used up the request before the work started.
                        record.clearProgress()
                        record.generation = activeRun.generation
                    }
                    record.phase = MobileBackgroundJobValidation.phaseFailed
                    record.lastErrorCode = MobileBackgroundJobValidation.errorInterrupted
                    self.store.record(record)
                }
                self.activeRuns.removeValue(forKey: name)
                return (activeRun.work, false)
            }
            if let workToCancel {
                self.workQueue.async { workToCancel.cancel() }
            }
            // A run already saved as succeeded must not be reported as failed.
            completion.finish(succeeded)
        }

        ready { [weak self] in
            guard let self else {
                completion.finish(false)
                return
            }
            self.workQueue.async {
                guard completion.canBegin() else { return }
                let stillActive: Bool = self.stateQueue.sync {
                    self.activeRuns[name] === activeRun && !activeRun.retired && !activeRun.expired
                }
                guard stillActive else {
                    completion.finish(false)
                    return
                }
                let prepared: GofastrBackgroundJobWork
                do {
                    prepared = try prepare(name, MobileBackgroundJobValidation.runMillis)
                } catch {
                    self.stateQueue.sync {
                        guard self.activeRuns[name] === activeRun, !activeRun.retired, !activeRun.expired else { return }
                        self.bumpRevisionLocked(name: name)
                        var record = self.store.loadOrNew(name: name)
                        record.phase = MobileBackgroundJobValidation.phaseFailed
                        record.attemptCount = record.attemptCount < Int.max ? record.attemptCount + 1 : Int.max
                        record.lastRunAtMillis = max(record.lastRunAtMillis, self.nowMillis())
                        record.lastErrorCode = MobileBackgroundJobValidation.errorFailed
                        record.clearProgress()
                        record.cancelPending = false
                        record.generation = activeRun.generation
                        self.store.record(record)
                        self.activeRuns.removeValue(forKey: name)
                    }
                    completion.finish(false)
                    return
                }

                let started: Bool = self.stateQueue.sync {
                    guard self.activeRuns[name] === activeRun, !activeRun.retired, !activeRun.expired else { return false }
                    self.bumpRevisionLocked(name: name)
                    var record = self.store.loadOrNew(name: name)
                    var notStarted = record
                    record.phase = MobileBackgroundJobValidation.phaseRunning
                    record.attemptCount = record.attemptCount < Int.max ? record.attemptCount + 1 : Int.max
                    record.lastRunAtMillis = max(record.lastRunAtMillis, self.nowMillis())
                    record.lastErrorCode = ""
                    record.clearProgress()
                    record.cancelPending = false
                    record.generation = activeRun.generation
                    guard self.store.save(record) else {
                        // The run must not start unrecorded, and iOS has used
                        // up the request.
                        notStarted.phase = MobileBackgroundJobValidation.phaseFailed
                        notStarted.lastErrorCode = MobileBackgroundJobValidation.errorFailed
                        notStarted.clearProgress()
                        notStarted.generation = activeRun.generation
                        self.store.record(notStarted)
                        self.activeRuns.removeValue(forKey: name)
                        return false
                    }
                    activeRun.work = prepared
                    return true
                }
                guard started else {
                    prepared.cancel()
                    completion.finish(false)
                    return
                }

                prepared.setProgressListener { [weak self] completed, total, label in
                    guard let self else { return false }
                    let progress = MobileBackgroundJobProgress(completed: completed, total: total, label: label.isEmpty ? nil : label)
                    guard progress.isValid() else { return false }
                    return self.stateQueue.sync {
                        guard self.activeRuns[name] === activeRun, !activeRun.retired, !activeRun.expired else { return false }
                        guard var record = self.store.load(name: name),
                              record.phase == MobileBackgroundJobValidation.phaseRunning,
                              record.generation == activeRun.generation else { return false }
                        record.progress = progress
                        return self.store.save(record)
                    }
                }

                do {
                    try prepared.execute()
                    let succeeded: Bool = self.stateQueue.sync {
                        guard self.activeRuns[name] === activeRun, !activeRun.retired, !activeRun.expired else { return false }
                        self.bumpRevisionLocked(name: name)
                        if var record = self.store.load(name: name),
                           record.phase == MobileBackgroundJobValidation.phaseRunning,
                           record.generation == activeRun.generation {
                            record.phase = MobileBackgroundJobValidation.phaseSucceeded
                            record.lastErrorCode = ""
                            record.lastRunAtMillis = max(record.lastRunAtMillis, self.nowMillis())
                            self.store.record(record)
                        }
                        self.activeRuns.removeValue(forKey: name)
                        activeRun.succeeded = true
                        return true
                    }
                    completion.finish(succeeded)
                } catch {
                    self.stateQueue.sync {
                        guard self.activeRuns[name] === activeRun, !activeRun.retired, !activeRun.expired else { return }
                        self.bumpRevisionLocked(name: name)
                        if var record = self.store.load(name: name),
                           record.phase == MobileBackgroundJobValidation.phaseRunning,
                           record.generation == activeRun.generation {
                            record.phase = MobileBackgroundJobValidation.phaseFailed
                            record.lastErrorCode = MobileBackgroundJobValidation.safeErrorCode(prepared.lastErrorCode())
                            record.lastRunAtMillis = max(record.lastRunAtMillis, self.nowMillis())
                            self.store.record(record)
                        }
                        self.activeRuns.removeValue(forKey: name)
                    }
                    completion.finish(false)
                }
            }
        }
    }

    private func bumpRevisionLocked(name: String) {
        mutationRevisions[name, default: 0] &+= 1
    }

    /// Expects the cancel intent to be saved already, so a process that ends
    /// here leaves the rest of the cancel to the next status or launch.
    private func finishCancelLocked(_ record: inout MobileBackgroundJobRecord, identifier: String) -> Bool {
        scheduler.cancel(identifier: identifier)
        if let retiredWork = retireLocked(name: record.name) {
            workQueue.async { retiredWork.cancel() }
        }
        record.markCancelled()
        return store.record(record)
    }

    /// Finishes a cancel that an earlier process left behind.
    private func resumeCancelLocked(name: String, identifier: String) -> MobileServiceResult? {
        guard var record = store.load(name: name), record.cancelPending else { return nil }
        bumpRevisionLocked(name: name)
        guard finishCancelLocked(&record, identifier: identifier) else {
            return MobileServiceResult(status: "failed", message: "The background job status could not be saved.")
        }
        return Self.completed(record.state(scheduled: false))
    }

    private func resolveStatusLocked(
        name: String,
        identifier: String,
        remainingRetries: Int,
        deliver: @escaping (MobileServiceResult) -> Void
    ) {
        store.retryUnsaved(name: name)
        if let cancelled = resumeCancelLocked(name: name, identifier: identifier) {
            deliver(cancelled)
            return
        }
        let snapshotRevision = mutationRevisions[name, default: 0]
        scheduler.getPendingIdentifiers { pendingIdentifiers in
            self.stateQueue.async {
                if self.mutationRevisions[name, default: 0] != snapshotRevision {
                    if remainingRetries > 0 {
                        self.resolveStatusLocked(name: name, identifier: identifier, remainingRetries: remainingRetries - 1, deliver: deliver)
                        return
                    }
                    if let cancelled = self.resumeCancelLocked(name: name, identifier: identifier) {
                        deliver(cancelled)
                        return
                    }
                    let latest = self.store.loadOrNew(name: name)
                    let scheduled = latest.phase == MobileBackgroundJobValidation.phaseScheduled
                    deliver(Self.completed(latest.state(scheduled: scheduled)))
                    return
                }
                let isPending = pendingIdentifiers.contains(identifier)
                guard let reconciled = self.reconcileLocked(name: name, isPending: isPending) else {
                    deliver(MobileServiceResult(status: "failed", message: "The background job status could not be saved."))
                    return
                }
                deliver(Self.completed(reconciled.state(scheduled: isPending)))
            }
        }
    }

    private func retireLocked(name: String) -> GofastrBackgroundJobWork? {
        guard let existing = activeRuns.removeValue(forKey: name) else { return nil }
        existing.retired = true
        return existing.work
    }

    private func isActiveInProcessLocked(name: String) -> Bool {
        guard let active = activeRuns[name] else { return false }
        return !active.retired && !active.expired
    }

    private func reconcileLocked(name: String, isPending: Bool) -> MobileBackgroundJobRecord? {
        var stored = store.loadOrNew(name: name)
        var changed = false
        let activeInProcess = isActiveInProcessLocked(name: name)
        let interrupted = stored.phase == MobileBackgroundJobValidation.phaseRunning && !activeInProcess

        if isPending {
            if stored.phase == MobileBackgroundJobValidation.phaseIdle || stored.phase == MobileBackgroundJobValidation.phaseCancelled {
                let gen = stored.generation.isEmpty ? UUID().uuidString.lowercased() : stored.generation
                stored.markScheduled(generation: gen)
                changed = true
            } else if interrupted {
                stored.phase = MobileBackgroundJobValidation.phaseScheduled
                changed = true
            }
        } else if activeInProcess {
            if stored.phase == MobileBackgroundJobValidation.phaseScheduled {
                stored.phase = MobileBackgroundJobValidation.phaseRunning
            }
            return stored
        } else if interrupted {
            stored.phase = MobileBackgroundJobValidation.phaseFailed
            if stored.lastErrorCode.isEmpty {
                stored.lastErrorCode = MobileBackgroundJobValidation.errorInterrupted
            }
            changed = true
        } else if stored.phase == MobileBackgroundJobValidation.phaseScheduled {
            stored.phase = MobileBackgroundJobValidation.phaseIdle
            stored.generation = ""
            changed = true
        }

        if changed && !store.save(stored) {
            return nil
        }
        return stored
    }

    private func nowMillis() -> Int64 {
        max(0, Int64((nowProvider().timeIntervalSince1970 * 1000.0).rounded()))
    }

    private static func completed(_ state: MobileBackgroundJobState) -> MobileServiceResult {
        var result = MobileServiceResult(status: "completed")
        result.backgroundJob = state
        return result
    }

    private static func mapSubmitError(_ error: MobileBackgroundJobSubmitError) -> MobileServiceResult {
        switch error {
        case .unavailable:
            return MobileServiceResult(status: "unsupported", message: "Background jobs are unavailable on this device.")
        case .notPermitted:
            return MobileServiceResult(status: "unsupported", message: "This background job is not permitted in the app configuration.")
        case .tooManyPendingTaskRequests:
            return MobileServiceResult(status: "failed", message: "Too many background jobs are already scheduled.")
        case .failed:
            return MobileServiceResult(status: "failed", message: "iOS could not schedule the background job.")
        }
    }
}

final class MobileBackgroundJobTaskCompletion {
    private let lock = NSLock()
    private var finished = false
    private var handler: ((Bool) -> Void)?

    init(_ handler: @escaping (Bool) -> Void) {
        self.handler = handler
    }

    func canBegin() -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return !finished
    }

    func finish(_ success: Bool) {
        lock.lock()
        if finished {
            lock.unlock()
            return
        }
        finished = true
        let callback = handler
        handler = nil
        lock.unlock()
        callback?(success)
    }
}
