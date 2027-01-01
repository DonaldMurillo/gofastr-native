import Foundation

final class MobileCommandSequencer {
    private struct Pending {
        weak var operation: Operation?
    }
    private var pending: [String: Pending] = [:]
    private weak var privacyLock: Operation?
    private var draftWrites: [Pending] = []

    func prepare(_ operation: Operation, kind: String, instance: String?, afterPrivacyLock: Bool = false) {
        if kind == "lock" { privacyLock = operation }
        if afterPrivacyLock, let privacyLock, !privacyLock.isFinished {
            operation.addDependency(privacyLock)
        }
        // A quick reopen can use a different instance. Read the store only
        // after outstanding composer checkpoints (including clears) finish.
        if kind == "composer-draft" || kind == "open" {
            draftWrites.removeAll { $0.operation?.isFinished != false }
            if kind == "open" {
                for write in draftWrites { if let previous = write.operation { operation.addDependency(previous) } }
            } else {
                draftWrites.append(Pending(operation: operation))
            }
        }
        guard kind != "watch", let instance, !instance.isEmpty else { return }
        pending = pending.filter { $0.value.operation?.isFinished == false }
        if let previous = pending[instance]?.operation { operation.addDependency(previous) }
        // A replacement open names the source for draft ownership. The source
        // can still checkpoint while the new screen is being read.
        if !["open", "action", "respond", "file-result", "service-result"].contains(kind) {
            pending[instance] = Pending(operation: operation)
        }
    }
}

// Owned by the mounted controller, even when a read replaces its Go instance.
final class MobileComposerDraft {
    typealias Write = (String, Int, @escaping (Bool) -> Void) -> Void
    private let write: Write
    private var debounce: DispatchWorkItem?
    private var pending: String?
    private var revision = 0
    private var inFlight: Int?
    private var waiters: [(Bool) -> Void] = []

    init(write: @escaping Write) { self.write = write }

    func changed(_ text: String) {
        pending = text
        debounce?.cancel()
        let item = DispatchWorkItem { [weak self] in self?.flush() }
        debounce = item
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(300), execute: item)
    }

    func flush(completion: ((Bool) -> Void)? = nil) {
        debounce?.cancel()
        debounce = nil
        if let completion { waiters.append(completion) }
        guard let text = pending else {
            if inFlight == nil { finish(true) }
            return
        }
        pending = nil
        revision += 1
        let current = revision
        inFlight = current
        write(text, current) { stored in
            guard self.inFlight == current else { return }
            self.inFlight = nil
            if !stored && self.pending == nil { self.pending = text }
            self.finish(stored && self.pending == nil)
        }
    }

    private func finish(_ stored: Bool) {
        let completions = waiters
        waiters.removeAll()
        completions.forEach { $0(stored) }
    }
}

struct MobileCheckpointFence {
    struct Ticket {
        let generation: Int
        let sequence: Int
        let revision: Int
    }
    private var generation = 0
    private var sequence = 0

    mutating func begin(revision: Int) -> Ticket {
        sequence += 1
        return Ticket(generation: generation, sequence: sequence, revision: revision)
    }

    mutating func invalidate() { generation += 1 }

    func accepts(_ ticket: Ticket, revision: Int, replyRevision: Int?) -> Bool {
        ticket.generation == generation && ticket.sequence == sequence && ticket.revision == revision && replyRevision == revision
    }
}

struct MobileCheckpointDeferral {
    private var held = false
    private var completions: [(Bool) -> Void] = []

    mutating func begin() { held = true }

    mutating func hold(_ completion: @escaping (Bool) -> Void) -> Bool {
        guard held else { return false }
        completions.append(completion)
        return true
    }

    mutating func finish() -> [(Bool) -> Void] {
        held = false
        let callbacks = completions
        completions.removeAll()
        return callbacks
    }
}

final class MobileCheckpointBatch {
    private var remaining: Int
    private var safe = true
    private var completion: ((Bool) -> Void)?

    init(count: Int, completion: @escaping (Bool) -> Void) {
        precondition(count > 0)
        remaining = count
        self.completion = completion
    }

    func complete(_ stored: Bool) {
        guard completion != nil else { return }
        safe = safe && stored
        remaining -= 1
        if remaining == 0 { finish(safe) }
    }

    func expire() { finish(false) }

    private func finish(_ stored: Bool) {
        guard let callback = completion else { return }
        completion = nil
        callback(stored)
    }
}

struct MobileRetainedRoute {
    let route: String
    let draftKey: String?
    let uncertain: Bool
}

enum MobileRestorationSafety {
    static func canOpen(route: String, draftKey: String?, editor: Bool, retained: [MobileRetainedRoute]) -> Bool {
        !retained.contains { current in
            current.route == route ||
            (draftKey?.isEmpty == false && current.draftKey == draftKey) ||
            (editor && current.uncertain)
        }
    }
}
