package ios

import (
	"os/exec"
	"strings"
	"testing"
)

func TestStreamedFilePickerLifecycle(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	controller := readSource(t, Sources, "GofastrFileController.swift")
	controller = strings.Replace(controller, "import UIKit", "import Foundation\nimport UniformTypeIdentifiers", 1)
	const exportMove = "stream.writeExport(streamExport, to: url)"
	if strings.Count(controller, exportMove) != 1 {
		t.Fatal("missing document picker export move")
	}
	controller = strings.Replace(controller, exportMove,
		"stream.writeExport(streamExport, to: url, move: ExportMoveGate.move)", 1)
	foreground := readSource(t, Sources, "GofastrForeground.swift")
	before, _, found := strings.Cut(foreground, "final class MobileServiceTask")
	if !found {
		t.Fatal("missing foreground coordinator boundary")
	}
	coordinator := strings.TrimPrefix(before, "import UIKit\n")
	directory := t.TempDir()
	sources := swiftSources(t, directory, Sources, "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrBookmarks.swift")
	checks := controller + "\n" + coordinator + "\n" + filePickerLifecycleChecks
	executable := compileRunChecks(t, directory, "file-lifecycle-checks", checks,
		"file lifecycle checks do not compile", "", sources, nil)
	for _, scenario := range []string{"suspend", "owner", "export", "published-export", "locked-export", "blocked-export"} {
		t.Run(scenario, func(t *testing.T) {
			if output, err := exec.CommandContext(t.Context(), executable, scenario).CombinedOutput(); err != nil {
				t.Fatalf("file picker command lifetime regression: %v\n%s", err, output)
			}
		})
	}
}

const filePickerLifecycleChecks = `
// The picker stand-in delivers delegates without a simulator or file provider.
class UIView {
    var window: NSObject? = NSObject()
    var accessibilityIdentifier: String?
    var accessibilityViewIsModal = false
}
class UIViewController: NSObject {
    let view = UIView()
    var viewIfLoaded: UIView? { view }
    var presentedViewController: UIViewController?
    var isModalInPresentation = false
    var title: String?
    func present(_ controller: UIViewController, animated: Bool, completion: () -> Void) {
        presentedViewController = controller
        completion()
    }
}
protocol UIDocumentPickerDelegate: AnyObject {}
protocol UIAdaptivePresentationControllerDelegate: AnyObject {}
class UIPresentationController {
    weak var delegate: UIAdaptivePresentationControllerDelegate?
}
final class UIDocumentPickerViewController: UIViewController {
    let contentTypes: [UTType]
    let presentationController: UIPresentationController? = UIPresentationController()
    weak var delegate: UIDocumentPickerDelegate?
    var allowsMultipleSelection = false
    init(forOpeningContentTypes types: [UTType], asCopy: Bool) { contentTypes = types }
    init(forExporting: [URL], asCopy: Bool) { contentTypes = [] }
}
struct MobileForegroundFocus {
    init(_ controller: UIViewController) {}
    func restore(_ controller: UIViewController?) {}
}
enum MobileForegroundDismissal {
    static func dismiss(_ controller: UIViewController?, completion: () -> Void) { completion() }
}

struct MobilePresentation { var kind: String }
class MobilePresentationTask: MobileForegroundTask {
    let identifier: String
    init(_ model: MobilePresentation, identifier: String, source: UIViewController, focus: MobileForegroundFocus,
         respond: @escaping (String, [String]) -> Void) { self.identifier = identifier }
    func show() {}
    func reject(_ message: String) {}
    func finish(restoreFocus: Bool, completion: () -> Void) { completion() }
}
struct MobileServiceRequest {}
struct MobileServiceResult {}
struct MobileClipboardAdapter {}
struct MobilePasskeysConfiguration {
    static let disabled = MobilePasskeysConfiguration()
}
struct UIApplication {
    enum State { case active }
    static let shared = UIApplication()
    let applicationState = State.active
}
struct GofastrServiceRunner {
    init(presenter: UIViewController, openRoute: @escaping (String) -> Bool, nativeServices: Bool,
         admittedAction: Bool, isForegroundActive: @escaping () -> Bool,
         allowAudioRouteSelection: Bool?,
         passkeysConfiguration: MobilePasskeysConfiguration, queue: DispatchQueue?,
         clipboardAdapter: MobileClipboardAdapter?) { preconditionFailure("Unexpected service during picker check") }
}
class MobileServiceTask: MobileForegroundTask {
    let identifier: String
    init(_ model: MobileServiceRequest, identifier: String, source: UIViewController, focus: MobileForegroundFocus,
         queue: DispatchQueue, runner: GofastrServiceRunner, respond: @escaping (MobileServiceResult) -> Void) { self.identifier = identifier }
    func show() {}
    func suspendAR(preservePermissionPrompt: Bool) {}
    func suspendPrint() {}
    func cancelPrint(for source: UIViewController) {}
    func suspendPasskeys() {}
    func cancelPasskeys(for source: UIViewController) {}
    func suspendAudioRoute() {}
    func cancelAudioRoute(for source: UIViewController) {}
    func cancelClipboardImage(from source: UIViewController?) -> Bool { false }
    func finish(restoreFocus: Bool, completion: () -> Void) { completion() }
}
enum MobileFileExtensions {
    static func make(_ operation: MobileFileExtension, identifier: String, source: UIViewController,
                     focus: MobileForegroundFocus, queue: DispatchQueue,
                     respond: @escaping (MobileFileResult) -> Void) -> MobileForegroundTask? { nil }
}

final class FileTicket {
    private let lock = NSLock()
    private var reads = 0
    private var events: [String] = []
    var readCount: Int { lock.withLock { reads } }
    var lifecycle: [String] { lock.withLock { events } }

    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(chunkSize: 16, beginImport: { _, _, _, _ in }, writeImport: { _, _ in },
            finishImport: { _ in }, finishMultiImport: { _ in },
            readExport: { _ in
                self.lock.withLock {
                    self.reads += 1
                    return self.reads == 1 ? Data("exported".utf8) : Data()
                }
            },
            check: { _ in },
            cancel: { _ in self.lock.withLock { self.events.append("cancel") } },
            release: { _ in self.lock.withLock { self.events.append("release") } })
    }
}

enum ExportMoveGate {
    static let entered = DispatchSemaphore(value: 0)
    static let resume = DispatchSemaphore(value: 0)

    static func move(_ from: URL, _ to: URL) throws {
        if to.lastPathComponent == "blocked-export.txt" {
            entered.signal()
            precondition(resume.wait(timeout: .now() + 10) == .success, "export provider remained blocked")
        }
        try FileManager.default.moveItem(at: from, to: to)
    }
}

@main
enum FilePickerLifecycleChecks {
    static func waitFor(_ condition: () -> Bool) {
        let deadline = Date().addingTimeInterval(5)
        while !condition() && Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        precondition(condition(), "missing picker callback")
    }

    static func export(to folder: URL, cancelled: Bool) throws {
        let ticket = FileTicket()
        let source = UIViewController()
        let queue = DispatchQueue(label: "files.export.check")
        let export = MobileStreamExport(name: "saved.txt", mediaType: "text/plain")
        var statuses: [MobileFileStatus] = []
        let task = MobileFileTask(MobileFiles(id: "export", streamExport: export), identifier: "export-ticket",
                                  source: source, focus: MobileForegroundFocus(source), queue: queue,
                                  fileStreams: ticket.bridge) { statuses.append($0.status) }
        task.show()
        queue.sync {}
        precondition(ticket.readCount == 0, "the source opened before a destination was chosen")
        guard let picker = source.presentedViewController as? UIDocumentPickerViewController else {
            preconditionFailure("missing export folder picker")
        }
        precondition(picker.contentTypes == [.folder])
        if cancelled { task.documentPickerWasCancelled(picker) }
        else { task.documentPicker(picker, didPickDocumentsAt: [folder]) }
        waitFor { !statuses.isEmpty }
        let saved = folder.appendingPathComponent(export.name)
        if cancelled {
            precondition(statuses == [.cancelled] && ticket.readCount == 0)
            precondition(!FileManager.default.fileExists(atPath: saved.path))
        } else {
            precondition(statuses == [.completed] && ticket.readCount == 2)
            let content = try Data(contentsOf: saved)
            precondition(content == Data("exported".utf8))
        }
        task.finish(restoreFocus: false) {}
    }

    enum OwnerChange: String { case remove, lockOther, lockOwner }

    static func publishedExport(to folder: URL, change: OwnerChange) {
        let ticket = FileTicket()
        let foreground = MobileForegroundCoordinator()
        var source: UIViewController? = UIViewController()
        let export = MobileStreamExport(name: change.rawValue + ".txt", mediaType: "text/plain")
        let saved = folder.appendingPathComponent(export.name)
        var statuses: [MobileFileStatus] = []
        let identifier = "publish-ticket"
        precondition(foreground.show(MobileFiles(id: "export", streamExport: export),
            identifier: identifier, from: source!, fileStreams: ticket.bridge) { [weak owner = source] result in
            precondition(owner != nil, "Removed owner died before it could settle the published export")
            statuses.append(result.status)
            foreground.finish(identifier, restoreFocus: false) {}
        })
        let picker = source!.presentedViewController as! UIDocumentPickerViewController
        let task = picker.delegate as! MobileFileTask
        task.documentPicker(picker, didPickDocumentsAt: [folder])
        let deadline = Date().addingTimeInterval(5)
        // Hold main-queue delivery while waiting for the worker to publish.
        while !FileManager.default.fileExists(atPath: saved.path) && Date() < deadline {
            Thread.sleep(forTimeInterval: 0.01)
        }
        precondition(FileManager.default.fileExists(atPath: saved.path) && statuses.isEmpty)
        switch change {
        case .remove:
            foreground.cancelFileStream(ownedBy: source!)
            source = nil
        case .lockOther:
            foreground.suspendFileStreams()
            foreground.cancel(ownedBy: UIViewController())
        case .lockOwner:
            foreground.suspendFileStreams()
            foreground.cancel(ownedBy: source!)
            source = nil
        }
        precondition(statuses.isEmpty && ticket.lifecycle.isEmpty,
                     "Retirement suppressed the worker outcome or released its ticket")
        let nextSource = UIViewController()
        let nextIdentifier = "next-task"
        if change == .lockOwner {
            precondition(!foreground.isActive, "A retired exporter still owns the foreground slot")
            precondition(foreground.show(MobilePresentation(kind: "alert"), identifier: nextIdentifier,
                                         from: nextSource) { _, _ in })
        } else {
            precondition(foreground.isActive)
        }
        waitFor { statuses == [.completed] }
        if change == .lockOwner {
            precondition(foreground.isActive, "The old result closed the new owner's task")
            foreground.finish(nextIdentifier, restoreFocus: false) {}
        }
        precondition(!foreground.isActive && statuses.count == 1)
    }

    static func importBatch(_ file: URL, loseOwner: Bool) {
        let source = UIViewController()
        let foreground = MobileForegroundCoordinator()
        let ticket = FileTicket()
        let request = MobileFiles(id: "import", multiPick: MobileMultiPick(title: "Pick", extensions: [".txt"],
            maxFiles: 2, maxBytes: 16, maxTotalBytes: 32))
        var statuses: [MobileFileStatus] = []
        precondition(foreground.show(request, identifier: "import-ticket", from: source, fileStreams: ticket.bridge) {
            statuses.append($0.status)
        })
        let picker = source.presentedViewController as! UIDocumentPickerViewController
        let task = picker.delegate as! MobileFileTask
        if loseOwner {
            precondition(foreground.isActive)
            foreground.cancelFileStream(ownedBy: source)
            task.documentPicker(picker, didPickDocumentsAt: [file])
            precondition(statuses == [.cancelled], "owner loss suppressed the terminal result")
            precondition(ticket.lifecycle == ["cancel", "release"])
        } else {
            task.documentPicker(picker, didPickDocumentsAt: [file])
            waitFor { statuses == [.completed] }
            // Submission has happened. Go has yet to read the ticket.
            foreground.suspendFileStreams()
            precondition(ticket.lifecycle.isEmpty, "suspension revoked a submitted successful import")
            precondition(statuses == [.completed])
        }
        foreground.finish("import-ticket") {}
        precondition(!foreground.isActive)
        precondition(ticket.lifecycle == ["cancel", "release"])
    }

    static func importWhileRetiredExportIsBlocked(_ file: URL, folder: URL) throws {
        let destination = folder.appendingPathComponent("destination", isDirectory: true)
        try FileManager.default.createDirectory(at: destination, withIntermediateDirectories: false)
        let foreground = MobileForegroundCoordinator()
        let exporter = UIViewController()
        let exportTicket = FileTicket()
        var exportStatuses: [MobileFileStatus] = []
        let export = MobileStreamExport(name: "blocked-export.txt", mediaType: "text/plain")
        precondition(foreground.show(MobileFiles(id: "export", streamExport: export),
            identifier: "old", from: exporter, fileStreams: exportTicket.bridge) {
            exportStatuses.append($0.status)
            foreground.finish("old", restoreFocus: false) {}
        })
        let exportPicker = exporter.presentedViewController as! UIDocumentPickerViewController
        (exportPicker.delegate as! MobileFileTask).documentPicker(exportPicker, didPickDocumentsAt: [destination])
        precondition(ExportMoveGate.entered.wait(timeout: .now() + 5) == .success, "export never reached the provider move")
        foreground.suspendFileStreams()
        foreground.cancel(ownedBy: exporter)
        precondition(!foreground.isActive)

        let importer = UIViewController()
        let importTicket = FileTicket()
        let request = MobileFiles(id: "import", multiPick: MobileMultiPick(title: "Pick", extensions: [".txt"],
            maxFiles: 2, maxBytes: 16, maxTotalBytes: 32))
        var importStatuses: [MobileFileStatus] = []
        precondition(foreground.show(request, identifier: "new", from: importer, fileStreams: importTicket.bridge) {
            importStatuses.append($0.status)
        })
        let importPicker = importer.presentedViewController as! UIDocumentPickerViewController
        (importPicker.delegate as! MobileFileTask).documentPicker(importPicker, didPickDocumentsAt: [file])
        waitFor { importStatuses == [.completed] }
        precondition(exportStatuses.isEmpty, "the new import waited for the retired provider")

        ExportMoveGate.resume.signal()
        waitFor { exportStatuses == [.completed] }
        precondition(foreground.isActive, "the retired export finished the new Files task")
        foreground.finish("new", restoreFocus: false) {}
        precondition(!foreground.isActive)
    }

    static func main() throws {
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: directory) }
        let input = directory.appendingPathComponent("import.txt")
        try Data("imported".utf8).write(to: input)
        switch CommandLine.arguments[1] {
        case "suspend": importBatch(input, loseOwner: false)
        case "owner": importBatch(input, loseOwner: true)
        case "export":
            try export(to: directory, cancelled: true)
            try export(to: directory, cancelled: false)
        case "published-export":
            publishedExport(to: directory, change: .lockOther)
            publishedExport(to: directory, change: .remove)
        case "locked-export":
            publishedExport(to: directory, change: .lockOwner)
        case "blocked-export":
            try importWhileRetiredExportIsBlocked(input, folder: directory)
        default: preconditionFailure("unknown file lifecycle case")
        }
    }
}
`
