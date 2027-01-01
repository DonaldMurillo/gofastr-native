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

    static func advertisedOperations(supportsKeepAwake: Bool) -> [String] {
        supportsKeepAwake ? ["set"] : []
    }

    var hasActiveOwners: Bool { !activeOwners.isEmpty }
    var activeOwnerCount: Int { activeOwners.count }

    func isActive(for owner: AnyHashable) -> Bool {
        activeOwners.contains(owner)
    }

    func perform(_ request: MobileKeepAwakeRequest,
                 owner: AnyHashable,
                 canApply: Bool,
                 supportsKeepAwake: Bool = true) -> MobileServiceResult {
        guard canApply else {
            return MobileServiceResult(status: "cancelled", message: "The screen left the foreground.")
        }
        guard supportsKeepAwake else {
            return MobileServiceResult(status: "unsupported", message: "Keep-awake is unavailable on this platform.")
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
            baselineIdleTimerDisabled = false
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

#if canImport(UIKit)
import UIKit

enum MobileKeepAwakeEnvironment {
    static var supportsKeepAwake: Bool {
        #if targetEnvironment(macCatalyst)
        return false
        #else
        return true
        #endif
    }

    static var advertisedOperations: [String] {
        MobileKeepAwakeController.advertisedOperations(supportsKeepAwake: supportsKeepAwake)
    }
}
#endif
