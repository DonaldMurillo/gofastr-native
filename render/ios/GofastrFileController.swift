import UIKit
import UniformTypeIdentifiers

final class MobileFileTask: NSObject, MobileForegroundTask, UIDocumentPickerDelegate, UIAdaptivePresentationControllerDelegate {
    let identifier: String
    private let model: MobileFiles
    private weak var source: UIViewController?
    private let focus: MobileForegroundFocus
    private let queue: DispatchQueue
    private let fileStreams: GofastrIOSFileStreams?
    private let scratchDirectory: String
    private let submission: (MobileFileResult) -> Void
    private var controller: UIDocumentPickerViewController?
    private var exportDirectory: URL?
    private var stream: MobileFileStream?
    private var state = MobileFileTaskState()

    init(_ model: MobileFiles, identifier: String, source: UIViewController, focus: MobileForegroundFocus,
         queue: DispatchQueue = DispatchQueue(label: "gofastr.native.files", qos: .userInitiated),
         fileStreams: GofastrIOSFileStreams? = nil,
         scratchDirectory: String = FileManager.default.temporaryDirectory.path,
         respond: @escaping (MobileFileResult) -> Void) {
        self.model = model
        self.identifier = identifier
        self.source = source
        self.focus = focus
        self.queue = queue
        self.fileStreams = fileStreams
        self.scratchDirectory = scratchDirectory
        submission = respond
        super.init()
    }

    deinit {
        stream?.cancel()
        stream?.discard()
    }

    func isStreamOwned(by controller: UIViewController) -> Bool {
        model.isStream && source === controller
    }

    func suspendForBackground() {
        // Once submitted, completion needs the live transfer until Go admits it.
        guard state.phase != .reported else { return }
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
        guard let stream, state.phase != .finished, stream.cancel() else { return }
        stream.discard()
        report(MobileFileResult(status: .cancelled))
    }

    func show() {
        if model.isStream {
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
        } else { report(MobileFileResult(status: .completed)) }
    }

    func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
        guard self.controller === controller, state.receive() else { return }
        stream?.cancel()
        stream?.discard()
        report(MobileFileResult(status: .cancelled))
    }

    func presentationControllerShouldDismiss(_ presentationController: UIPresentationController) -> Bool {
        state.phase == .presented
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        guard state.receive() else { return }
        stream?.cancel()
        stream?.discard()
        report(MobileFileResult(status: .cancelled))
    }

    private func report(_ result: MobileFileResult) {
        guard state.report() else { return }
        controller?.isModalInPresentation = true
        submission(result)
    }

    func finish(restoreFocus: Bool, completion: @escaping () -> Void) {
        state.finish()
        stream?.cancel()
        stream?.discard()
        MobileForegroundDismissal.dismiss(controller) { [self] in
            cleanExport()
            if restoreFocus { focus.restore(source) }
            completion()
        }
    }

    private func cleanExport() {
        guard let directory = exportDirectory else { return }
        exportDirectory = nil
        queue.async { try? FileManager.default.removeItem(at: directory) }
    }
}
