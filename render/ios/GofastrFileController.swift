import UIKit
import UniformTypeIdentifiers

final class MobileFileTask: NSObject, MobileStreamForegroundTask, UIDocumentPickerDelegate, UIAdaptivePresentationControllerDelegate {
    let identifier: String
    private let model: MobileFiles
    private weak var source: UIViewController?
    private let focus: MobileForegroundFocus
    private let queue: DispatchQueue
    private let fileStreams: GofastrIOSFileStreams?
    private let bookmarkStore: MobileBookmarkStore?
    private let bookmarksSupported: Bool
    private let scratchDirectory: String
    private let bookmarkPersistGroup: DispatchGroup
    private let bookmarkLock = NSLock()
    private var bookmarkCancelled = false
    private var bookmarkPersistInFlight = 0
    private var pendingBookmarkRollback: MobileBookmarkRollbackGuard?
    private let submission: (MobileFileResult, MobileBookmarkRollbackGuard?) -> Void
    private var controller: UIDocumentPickerViewController?
    private var exportDirectory: URL?
    private var stream: MobileFileStream?
    private var state = MobileFileTaskState()

    init(_ model: MobileFiles, identifier: String, source: UIViewController, focus: MobileForegroundFocus,
         queue: DispatchQueue = DispatchQueue(label: "gofastr.native.files", qos: .userInitiated),
         fileStreams: GofastrIOSFileStreams? = nil,
         bookmarkStore: MobileBookmarkStore? = nil,
         bookmarksSupported: Bool = false,
         scratchDirectory: String = FileManager.default.temporaryDirectory.path,
         bookmarkPersistGroup: DispatchGroup = DispatchGroup(),
         respondWithRollback: @escaping (MobileFileResult, MobileBookmarkRollbackGuard?) -> Void) {
        self.model = model
        self.identifier = identifier
        self.source = source
        self.focus = focus
        self.queue = queue
        self.fileStreams = fileStreams
        self.bookmarkStore = bookmarkStore
        self.bookmarksSupported = bookmarksSupported
        self.scratchDirectory = scratchDirectory
        self.bookmarkPersistGroup = bookmarkPersistGroup
        submission = respondWithRollback
        super.init()
    }

    convenience init(_ model: MobileFiles, identifier: String, source: UIViewController, focus: MobileForegroundFocus,
                     queue: DispatchQueue = DispatchQueue(label: "gofastr.native.files", qos: .userInitiated),
                     fileStreams: GofastrIOSFileStreams? = nil,
                     scratchDirectory: String = FileManager.default.temporaryDirectory.path,
                     respond: @escaping (MobileFileResult) -> Void) {
        self.init(model, identifier: identifier, source: source, focus: focus, queue: queue,
                  fileStreams: fileStreams, bookmarkStore: nil, bookmarksSupported: false,
                  scratchDirectory: scratchDirectory) { result, rollback in
            rollback?.cancelBeforeSend()
            respond(result)
        }
    }

    deinit {
        let pending = bookmarkLock.withLock { () -> MobileBookmarkRollbackGuard? in
            bookmarkCancelled = true
            let rollback = pendingBookmarkRollback
            pendingBookmarkRollback = nil
            return rollback
        }
        pending?.cancelBeforeSend()
        stream?.cancel()
        stream?.discard()
    }

    var isBookmarkCancelled: Bool { bookmarkLock.withLock { bookmarkCancelled } }

    func isStreamOwned(by controller: UIViewController) -> Bool {
        (model.isStream || model.isBookmark) && source === controller
    }

    func suspendForBackground() {
        // Once submitted, completion needs the live transfer until Go admits it.
        guard state.phase != .reported else { return }
        if model.isBookmark {
            cancelBookmark()
            return
        }
        cancelStream()
    }

    func retireOwnerDuringPublication() -> Bool {
        // Race retirement against the same boundary as the worker's move.
        guard model.streamExport != nil, let stream, !stream.cancel(), stream.isPublishing else { return false }
        let picker = controller
        controller = nil
        MobileForegroundDismissal.dismiss(picker) {}
        return true
    }

    func cancelStream() {
        if model.isBookmark {
            cancelBookmark()
            return
        }
        guard let stream, state.phase != .finished, stream.cancel() else { return }
        stream.discard()
        report(MobileFileResult(status: .cancelled))
    }

    func cancelBookmark() {
        let pending = bookmarkLock.withLock { () -> MobileBookmarkRollbackGuard? in
            bookmarkCancelled = true
            let rollback = pendingBookmarkRollback
            pendingBookmarkRollback = nil
            return rollback
        }
        pending?.cancelBeforeSend()
        stream?.cancel()
        stream?.discard()
        guard state.phase != .finished else { return }
        report(MobileFileResult(status: .cancelled))
    }

    func show() {
        if model.isBookmark {
            guard bookmarksSupported, let bookmarkStore else {
                report(MobileFileResult(status: .unsupported))
                return
            }
            if model.reopenBookmark != nil {
                guard let fileStreams else {
                    report(MobileFileResult(status: .unsupported))
                    return
                }
                stream = MobileFileStream(fileStreams, id: identifier, directory: scratchDirectory,
                                          scopeAccess: bookmarkStore.scopeAccess)
            }
        } else if model.isStream {
            guard let fileStreams else { report(MobileFileResult(status: .unsupported)); return }
            stream = MobileFileStream(fileStreams, id: identifier, directory: scratchDirectory)
        }
        guard model.isValid else {
            stream?.discard()
            report(MobileFileResult(status: .failed))
            return
        }
        if let pick = model.pick {
            do {
                let picker = UIDocumentPickerViewController(forOpeningContentTypes: try MobileFileAccess.contentTypes(pick), asCopy: true)
                picker.title = pick.title
                picker.allowsMultipleSelection = false
                present(picker)
            } catch { report(MobileFileResult(status: MobileFileAccess.status(for: error))) }
        } else if let streamPick = model.streamPick {
            do {
                let picker = UIDocumentPickerViewController(forOpeningContentTypes: try MobileFileAccess.contentTypes(forExtensions: streamPick.extensions), asCopy: false)
                picker.title = streamPick.title
                picker.allowsMultipleSelection = false
                present(picker)
            } catch {
                stream?.discard()
                report(MobileFileResult(status: MobileFileAccess.status(for: error)))
            }
        } else if let multiPick = model.multiPick {
            do {
                let picker = UIDocumentPickerViewController(forOpeningContentTypes: try MobileFileAccess.contentTypes(forExtensions: multiPick.extensions), asCopy: false)
                picker.title = multiPick.title
                picker.allowsMultipleSelection = true
                present(picker)
            } catch {
                stream?.discard()
                report(MobileFileResult(status: MobileFileAccess.status(for: error)))
            }
        } else if let export = model.export {
            queue.async { [self] in
                let result = Result { try MobileFileAccess.prepareExport(export) }
                DispatchQueue.main.async {
                    switch result {
                    case .success(let url):
                        self.exportDirectory = url.deletingLastPathComponent()
                        guard self.state.phase != .finished else { self.cleanExport(); return }
                        self.present(UIDocumentPickerViewController(forExporting: [url], asCopy: true))
                    case .failure(let error): self.report(MobileFileResult(status: MobileFileAccess.status(for: error)))
                    }
                }
            }
        } else if model.streamExport != nil {
            let picker = UIDocumentPickerViewController(forOpeningContentTypes: [.folder], asCopy: false)
            present(picker)
        } else if let pickBookmark = model.pickBookmark, let bookmarkStore {
            guard bookmarkStore.canAddBookmark() else {
                report(MobileFileResult(status: .failed))
                return
            }
            do {
                let picker = UIDocumentPickerViewController(forOpeningContentTypes: try MobileFileAccess.contentTypes(forExtensions: pickBookmark.extensions), asCopy: false)
                picker.title = pickBookmark.title
                picker.allowsMultipleSelection = false
                present(picker)
            } catch {
                report(MobileFileResult(status: MobileFileAccess.status(for: error)))
            }
        } else if let reopenBookmark = model.reopenBookmark, let bookmarkStore, let stream {
            guard let source, source.viewIfLoaded?.window != nil, state.beginReading() else {
                stream.discard()
                report(MobileFileResult(status: .failed))
                return
            }
            queue.async { [self] in
                let result = bookmarkStore.reopenBookmark(reopenBookmark, stream: stream)
                DispatchQueue.main.async {
                    guard self.source?.viewIfLoaded?.window != nil, !self.isBookmarkCancelled else {
                        stream.discard()
                        self.report(MobileFileResult(status: .cancelled))
                        return
                    }
                    if result.status != .completed { stream.discard() }
                    self.report(result)
                }
            }
        } else if model.listBookmarks != nil, let bookmarkStore {
            guard let source, source.viewIfLoaded?.window != nil, state.beginReading() else {
                report(MobileFileResult(status: .failed))
                return
            }
            queue.async { [self] in
                let result = bookmarkStore.listBookmarks { self.isBookmarkCancelled }
                DispatchQueue.main.async {
                    guard self.source?.viewIfLoaded?.window != nil, !self.isBookmarkCancelled else {
                        self.report(MobileFileResult(status: .cancelled))
                        return
                    }
                    self.report(result)
                }
            }
        } else if let forgetBookmark = model.forgetBookmark, let bookmarkStore {
            guard let source, source.viewIfLoaded?.window != nil, state.beginReading() else {
                report(MobileFileResult(status: .failed))
                return
            }
            queue.async { [self] in
                let result = bookmarkStore.forgetBookmark(forgetBookmark) { self.isBookmarkCancelled }
                DispatchQueue.main.async {
                    guard self.source?.viewIfLoaded?.window != nil, !self.isBookmarkCancelled else {
                        self.report(MobileFileResult(status: .cancelled))
                        return
                    }
                    self.report(result)
                }
            }
        }
    }

    private func present(_ picker: UIDocumentPickerViewController) {
        guard let source, source.viewIfLoaded?.window != nil, source.presentedViewController == nil else {
            stream?.discard()
            report(MobileFileResult(status: .failed)); return
        }
        guard state.present() else { return }
        controller = picker
        picker.delegate = self
        picker.view.accessibilityIdentifier = "native.files"
        picker.view.accessibilityViewIsModal = true
        source.present(picker, animated: true) { [weak self] in
            picker.presentationController?.delegate = self
        }
    }

    func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
        guard self.controller === controller, state.receive() else { return }
        if let multiPick = model.multiPick {
            guard !urls.isEmpty, urls.count <= multiPick.maxFiles, let stream else {
                stream?.discard()
                report(MobileFileResult(status: .failed))
                return
            }
            queue.async { [self] in
                let status = stream.runMultiImport(urls, pick: multiPick)
                DispatchQueue.main.async {
                    guard self.source?.viewIfLoaded?.window != nil else {
                        stream.discard()
                        self.report(MobileFileResult(status: .cancelled))
                        return
                    }
                    if status != .completed { stream.discard() }
                    self.report(MobileFileResult(status: status))
                }
            }
            return
        }
        guard urls.count == 1, let url = urls.first else {
            stream?.discard()
            report(MobileFileResult(status: .failed))
            return
        }
        if let pick = model.pick {
            queue.async { [self] in
                let result = Result { try MobileFileAccess.read(url, pick: pick) }
                DispatchQueue.main.async {
                    switch result {
                    case .success(let file): self.report(MobileFileResult(status: .completed, file: file))
                    case .failure(let error): self.report(MobileFileResult(status: MobileFileAccess.status(for: error)))
                    }
                }
            }
        } else if let streamPick = model.streamPick, let stream {
            queue.async { [self] in
                let status = stream.runSingleImport(url, pick: streamPick)
                DispatchQueue.main.async {
                    guard self.source?.viewIfLoaded?.window != nil else {
                        stream.discard()
                        self.report(MobileFileResult(status: .cancelled))
                        return
                    }
                    if status != .completed { stream.discard() }
                    self.report(MobileFileResult(status: status))
                }
            }
        } else if let streamExport = model.streamExport, let stream {
            guard let source, source.viewIfLoaded?.window != nil else {
                cancelStream()
                return
            }
            queue.async { [self, source] in
                let result = Result { try stream.writeExport(streamExport, to: url) }
                DispatchQueue.main.async {
                    // Removal must leave the command owner alive until it submits
                    // the worker's result and can retire its Go instance.
                    withExtendedLifetime(source) {
                        switch result {
                        case .success:
                            self.report(MobileFileResult(status: .completed))
                        case .failure(let error):
                            stream.discard()
                            let status: MobileFileStatus = stream.isCancelled ? .cancelled : MobileFileAccess.status(for: error)
                            self.report(MobileFileResult(status: status))
                        }
                    }
                }
            }
        } else if let pickBookmark = model.pickBookmark, let bookmarkStore {
            guard !isBookmarkCancelled, source?.viewIfLoaded?.window != nil else {
                report(MobileFileResult(status: .cancelled))
                return
            }
            bookmarkLock.withLock { bookmarkPersistInFlight += 1 }
            bookmarkPersistGroup.enter()
            queue.async { [self] in
                defer {
                    self.bookmarkLock.withLock { self.bookmarkPersistInFlight -= 1 }
                    self.bookmarkPersistGroup.leave()
                }
                let created = bookmarkStore.createBookmark(for: url, pick: pickBookmark) {
                    self.isBookmarkCancelled
                }
                let immediateRollback: MobileBookmarkRollbackGuard? = self.bookmarkLock.withLock {
                    if self.bookmarkCancelled {
                        return created.rollback
                    }
                    self.pendingBookmarkRollback = created.rollback
                    return nil
                }
                if let immediateRollback {
                    immediateRollback.cancelBeforeSend()
                    DispatchQueue.main.async {
                        self.report(MobileFileResult(status: .cancelled))
                    }
                    return
                }
                DispatchQueue.main.async {
                    let claimed = self.bookmarkLock.withLock { () -> MobileBookmarkRollbackGuard? in
                        let rollback = self.pendingBookmarkRollback
                        self.pendingBookmarkRollback = nil
                        return rollback
                    }
                    let rollback = claimed ?? created.rollback
                    if self.isBookmarkCancelled || self.source?.viewIfLoaded?.window == nil ||
                        self.state.phase == .reported || self.state.phase == .finished {
                        rollback?.cancelBeforeSend()
                        self.report(MobileFileResult(status: .cancelled))
                        return
                    }
                    self.report(created.result, rollback: rollback)
                }
            }
        } else { report(MobileFileResult(status: .completed)) }
    }

    func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
        guard self.controller === controller, state.receive() else { return }
        if model.isBookmark {
            cancelBookmark()
            return
        }
        stream?.cancel()
        stream?.discard()
        report(MobileFileResult(status: .cancelled))
    }

    func presentationControllerShouldDismiss(_ presentationController: UIPresentationController) -> Bool {
        state.phase == .presented
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        guard state.receive() else { return }
        if model.isBookmark {
            cancelBookmark()
            return
        }
        stream?.cancel()
        stream?.discard()
        report(MobileFileResult(status: .cancelled))
    }

    private func report(_ result: MobileFileResult, rollback: MobileBookmarkRollbackGuard? = nil) {
        if state.phase == .reported || state.phase == .finished {
            rollback?.cancelBeforeSend()
        }
        guard state.report() else { return }
        controller?.isModalInPresentation = true
        submission(result, rollback)
    }

    func finish(restoreFocus: Bool, completion: @escaping () -> Void) {
        let (pending, hasInFlightPersist) = bookmarkLock.withLock { () -> (MobileBookmarkRollbackGuard?, Bool) in
            bookmarkCancelled = true
            let rollback = pendingBookmarkRollback
            pendingBookmarkRollback = nil
            return (rollback, bookmarkPersistInFlight > 0)
        }
        pending?.cancelBeforeSend()
        state.finish()
        stream?.cancel()
        stream?.discard()
        let completeFinish: () -> Void = { [self] in
            cleanExport()
            if restoreFocus { focus.restore(source) }
            completion()
        }
        MobileForegroundDismissal.dismiss(controller) { [self] in
            if hasInFlightPersist {
                // Drain in-flight bookmark persistence/rollback asynchronously so slow
                // file providers or disk I/O never block the UIKit main thread.
                bookmarkPersistGroup.notify(queue: .main) {
                    completeFinish()
                }
            } else {
                completeFinish()
            }
        }
    }

    private func cleanExport() {
        guard let directory = exportDirectory else { return }
        exportDirectory = nil
        queue.async { try? FileManager.default.removeItem(at: directory) }
    }
}
