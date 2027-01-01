import Foundation

struct MobileKeepAwakeRequest: Codable {
    let enabled: Bool

    func validate() throws {
        // Codable enforces an explicit non-optional Boolean.
    }
}

/// Manages foreground screen keep-awake ownership on the main thread.
///
/// Multiple foreground owners may hold keep-awake concurrently. When the first
/// owner enables keep-awake, the controller snapshots the host application's
/// prior idle-timer state so releasing all owners restores previous behavior
/// without clearing an external caller that already disabled the idle timer.
final class MobileKeepAwakeController {
    private let readIdleTimerDisabled: () -> Bool
    private let writeIdleTimerDisabled: (Bool) -> Void
    private var activeOwners = Set<AnyHashable>()
    private var baselineIdleTimerDisabled: Bool?
    private var appliedDisable = false

    init(readIdleTimerDisabled: @escaping () -> Bool,
         writeIdleTimerDisabled: @escaping (Bool) -> Void) {
        self.readIdleTimerDisabled = readIdleTimerDisabled
        self.writeIdleTimerDisabled = writeIdleTimerDisabled
    }

    var hasActiveOwners: Bool { !activeOwners.isEmpty }
    var activeOwnerCount: Int { activeOwners.count }

    func isActive(for owner: AnyHashable) -> Bool {
        activeOwners.contains(owner)
    }

    func perform(_ request: MobileKeepAwakeRequest,
                 owner: AnyHashable,
                 canApply: Bool) -> MobileServiceResult {
        guard canApply else {
            return MobileServiceResult(status: "cancelled", message: "The screen left the foreground.")
        }
        if request.enabled {
            enable(owner: owner)
        } else {
            release(owner: owner)
        }
        return MobileServiceResult(status: "completed")
    }

    func enable(owner: AnyHashable) {
        let wasEmpty = activeOwners.isEmpty
        activeOwners.insert(owner)
        if wasEmpty {
            let current = readIdleTimerDisabled()
            baselineIdleTimerDisabled = current
            if !current {
                writeIdleTimerDisabled(true)
                appliedDisable = true
            } else {
                appliedDisable = false
            }
        } else if !readIdleTimerDisabled() {
            writeIdleTimerDisabled(true)
            appliedDisable = true
        }
    }

    func release(owner: AnyHashable) {
        guard activeOwners.remove(owner) != nil else { return }
        if activeOwners.isEmpty {
            restoreBaseline()
        }
    }

    func releaseAll() {
        guard !activeOwners.isEmpty || appliedDisable else { return }
        activeOwners.removeAll()
        restoreBaseline()
    }

    private func restoreBaseline() {
        defer {
            appliedDisable = false
            baselineIdleTimerDisabled = nil
        }
        guard appliedDisable else { return }
        let target = baselineIdleTimerDisabled ?? false
        if readIdleTimerDisabled() != target {
            writeIdleTimerDisabled(target)
        }
    }

    deinit {
        if appliedDisable {
            let target = baselineIdleTimerDisabled ?? false
            let read = readIdleTimerDisabled
            let write = writeIdleTimerDisabled
            if Thread.isMainThread {
                if read() != target { write(target) }
            } else {
                DispatchQueue.main.async {
                    if read() != target { write(target) }
                }
            }
        }
    }
}
