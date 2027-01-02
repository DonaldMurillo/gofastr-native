import BackgroundTasks
import UIKit

/// Periodic background refresh through BGAppRefreshTask. The app registers once,
/// before launch finishes; Go code schedules, cancels and inspects it through
/// the `refresh` device service and supplies the work that runs.
public enum GofastrBackgroundRefresh {
    static let infoKey = "GofastrBackgroundRefresh"
    /// Keep the run inside the roughly 30 seconds iOS grants an app refresh task.
    static let runMillis: Int64 = 25_000
    private static let queue = DispatchQueue(label: "gofastr.native.background-refresh", qos: .utility)
    private static var registered = false

    static var identifier: String? {
        guard let value = Bundle.main.object(forInfoDictionaryKey: infoKey) as? String, MobileRefreshIdentifier.valid(value),
              (Bundle.main.object(forInfoDictionaryKey: "BGTaskSchedulerPermittedIdentifiers") as? [String])?.contains(value) == true else { return nil }
        return value
    }

    static var enabled: Bool { identifier != nil }

    /// Call from `application(_:didFinishLaunchingWithOptions:)`. `run` performs
    /// one refresh within the given milliseconds and must return when `cancel`
    /// is called; `ready` delays the run until the app's runtime has started.
    public static func register(ready: @escaping (@escaping () -> Void) -> Void = { $0() },
                                run: @escaping (Int64) throws -> Void, cancel: @escaping () -> Void) {
        guard Thread.isMainThread, !registered, let identifier else { return }
        registered = BGTaskScheduler.shared.register(forTaskWithIdentifier: identifier, using: nil) { task in
            handle(task, ready: ready, run: run, cancel: cancel)
        }
    }

    private static func handle(_ task: BGTask, ready: @escaping (@escaping () -> Void) -> Void,
                               run: @escaping (Int64) throws -> Void, cancel: @escaping () -> Void) {
        let completion = MobileRefreshCompletion(task)
        task.expirationHandler = {
            cancel()
            completion.finish(false)
        }
        // Submit the next run first so a crash or expiry still leaves one pending.
        // `perform` runs on the main thread too, so a cancel is never undone here.
        // The run starts only after that, so the task never completes before its replacement exists.
        DispatchQueue.main.async {
            if let minutes = MobileRefreshPreference(defaults: .standard).intervalMinutes { _ = submit(minutes) }
            ready {
                queue.async {
                    guard completion.begin() else { return }
                    let succeeded = (try? run(runMillis)) != nil
                    completion.finish(succeeded)
                }
            }
        }
    }

    static func perform(_ request: MobileRefreshRequest, completion: @escaping (MobileServiceResult) -> Void) {
        guard identifier != nil else { completion(MobileServiceResult(status: "unsupported")); return }
        switch UIApplication.shared.backgroundRefreshStatus {
        case .denied:
            completion(MobileServiceResult(status: "denied", message: "Background App Refresh is off for this app in Settings.", permission: "denied")); return
        case .restricted:
            completion(MobileServiceResult(status: "denied", message: "Background App Refresh is restricted on this device.", permission: "restricted")); return
        default: break
        }
        let preference = MobileRefreshPreference(defaults: .standard)
        switch request.operation {
        case "schedule":
            guard let minutes = request.intervalMinutes else { completion(MobileServiceResult(status: "failed")); return }
            if let failure = submit(minutes) { completion(failure); return }
            preference.save(minutes)
            completion(result(scheduled: true))
        case "cancel":
            preference.save(nil)
            if let identifier { BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: identifier) }
            completion(result(scheduled: false))
        default:
            BGTaskScheduler.shared.getPendingTaskRequests { requests in
                let pending = requests.contains { $0.identifier == identifier }
                DispatchQueue.main.async { completion(result(scheduled: pending)) }
            }
        }
    }

    private static func result(scheduled: Bool) -> MobileServiceResult {
        var result = MobileServiceResult(status: "completed")
        result.refresh = MobileRefreshState(scheduled: scheduled)
        return result
    }

    private static func submit(_ minutes: Int) -> MobileServiceResult? {
        guard let identifier else { return MobileServiceResult(status: "unsupported") }
        let request = BGAppRefreshTaskRequest(identifier: identifier)
        request.earliestBeginDate = Date(timeIntervalSinceNow: TimeInterval(minutes * 60))
        do {
            try BGTaskScheduler.shared.submit(request)
            return nil
        } catch BGTaskScheduler.Error.unavailable {
            return MobileServiceResult(status: "unsupported", message: "Background refresh is unavailable on this device.")
        } catch BGTaskScheduler.Error.notPermitted {
            return MobileServiceResult(status: "unsupported", message: "The app is not configured for background refresh.")
        } catch {
            return MobileServiceResult(status: "failed", message: "Couldn’t schedule background refresh.")
        }
    }
}

/// Reports a task's completion exactly once, whichever of expiry or the run ends first.
private final class MobileRefreshCompletion {
    private let lock = NSLock()
    private var task: BGTask?

    init(_ task: BGTask) { self.task = task }

    /// False once the task has expired, so expired work never starts.
    func begin() -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return task != nil
    }

    func finish(_ success: Bool) {
        lock.lock()
        let task = self.task
        self.task = nil
        lock.unlock()
        task?.setTaskCompleted(success: success)
    }
}

/// Named one-shot background jobs through BGTaskScheduler (`BGAppRefreshTaskRequest`
/// and `BGProcessingTaskRequest`). Identifiers come from `GofastrBackgroundJobs` in
/// Info.plist and are validated against `BGTaskSchedulerPermittedIdentifiers` while
/// excluding `GofastrBackgroundRefresh.identifier` so the two services never conflict.
public enum GofastrNamedBackgroundJobs {
    static let infoKey = "GofastrBackgroundJobs"
    private static var registeredIdentifiers = Set<String>()
    private static let coordinator = MobileBackgroundJobCoordinator(
        configuration: { configuration },
        scheduler: SystemBackgroundJobScheduler(),
        store: MobileBackgroundJobStore(directory: MobileBackgroundJobStore.defaultDirectory())
    )

    static var configuration: MobileBackgroundJobConfiguration {
        MobileBackgroundJobConfiguration.parse(
            jobsDict: Bundle.main.object(forInfoDictionaryKey: infoKey) as? [String: Any],
            permittedIdentifiers: Bundle.main.object(forInfoDictionaryKey: "BGTaskSchedulerPermittedIdentifiers") as? [String],
            refreshIdentifier: GofastrBackgroundRefresh.identifier,
            backgroundModes: Bundle.main.object(forInfoDictionaryKey: "UIBackgroundModes") as? [String]
        )
    }

    static var enabled: Bool {
        #if targetEnvironment(macCatalyst)
        return false
        #else
        return configuration.isEnabled
        #endif
    }

    /// Call from `application(_:didFinishLaunchingWithOptions:)` before launch finishes.
    /// Registers each permitted named job identifier at most once and skips any identifier
    /// reserved by `background-refresh/v1`.
    public static func register(
        ready: @escaping (@escaping () -> Void) -> Void = { $0() },
        prepare: @escaping (String, Int64) throws -> GofastrBackgroundJobWork
    ) {
        #if targetEnvironment(macCatalyst)
        return
        #else
        guard Thread.isMainThread else { return }
        let refreshID = GofastrBackgroundRefresh.identifier
        for entry in configuration.orderedJobs {
            guard entry.identifier != refreshID, !registeredIdentifiers.contains(entry.identifier) else { continue }
            let registered = BGTaskScheduler.shared.register(forTaskWithIdentifier: entry.identifier, using: nil) { task in
                coordinator.handleLaunch(
                    name: entry.name,
                    ready: { work in DispatchQueue.main.async { ready(work) } },
                    prepare: prepare,
                    installExpirationHandler: { handler in task.expirationHandler = handler },
                    completeTask: { success in task.setTaskCompleted(success: success) }
                )
            }
            if registered {
                registeredIdentifiers.insert(entry.identifier)
            }
        }
        #endif
    }

    static func perform(_ request: MobileBackgroundJobRequest, completion: @escaping (MobileServiceResult) -> Void) {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { self.perform(request, completion: completion) }
            return
        }
        #if targetEnvironment(macCatalyst)
        completion(MobileServiceResult(status: "unsupported", message: "Background jobs are unavailable on Mac Catalyst."))
        return
        #else
        let permission: MobileBackgroundJobPermission
        switch UIApplication.shared.backgroundRefreshStatus {
        case .denied:
            permission = .denied
        case .restricted:
            permission = .restricted
        default:
            permission = .available
        }
        coordinator.perform(request, permission: permission, completion: completion)
        #endif
    }
}

private struct SystemBackgroundJobScheduler: MobileBackgroundJobScheduler {
    var isSupportedPlatform: Bool {
        #if targetEnvironment(macCatalyst)
        return false
        #else
        return true
        #endif
    }

    func submit(_ plan: MobileBackgroundJobPlan) -> MobileBackgroundJobSubmitError? {
        #if targetEnvironment(macCatalyst)
        return .unavailable
        #else
        let taskRequest: BGTaskRequest
        switch plan {
        case .appRefresh(let identifier, let earliestBeginDate):
            let refresh = BGAppRefreshTaskRequest(identifier: identifier)
            refresh.earliestBeginDate = earliestBeginDate
            taskRequest = refresh
        case .processing(let identifier, let earliestBeginDate, let requiresNetwork, let requiresPower):
            let processing = BGProcessingTaskRequest(identifier: identifier)
            processing.earliestBeginDate = earliestBeginDate
            processing.requiresNetworkConnectivity = requiresNetwork
            processing.requiresExternalPower = requiresPower
            taskRequest = processing
        case .unsupported:
            return .unavailable
        }
        do {
            try BGTaskScheduler.shared.submit(taskRequest)
            return nil
        } catch BGTaskScheduler.Error.unavailable {
            return .unavailable
        } catch BGTaskScheduler.Error.notPermitted {
            return .notPermitted
        } catch BGTaskScheduler.Error.tooManyPendingTaskRequests {
            return .tooManyPendingTaskRequests
        } catch {
            return .failed
        }
        #endif
    }

    func cancel(identifier: String) {
        #if !targetEnvironment(macCatalyst)
        BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: identifier)
        #endif
    }

    func getPendingIdentifiers(completion: @escaping (Set<String>) -> Void) {
        #if targetEnvironment(macCatalyst)
        completion([])
        #else
        BGTaskScheduler.shared.getPendingTaskRequests { requests in
            completion(Set(requests.map(\.identifier)))
        }
        #endif
    }
}

