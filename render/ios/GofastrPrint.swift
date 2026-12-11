import Foundation
import CoreGraphics

struct MobilePrintRequest: Codable, Equatable {
    let pdf: MobileFileExport

    func validate() throws {
        _ = try MobilePDFValidation.decodePDFBytes(pdf)
    }
}

enum MobilePrintOutcome: Equatable {
    case completed
    case cancelled
    case failed(String)
    case unsupported(String)
}

protocol MobilePrintPresenter: AnyObject {
    var isPrintingAvailable: Bool { get }
    func canPrintData(_ data: Data) -> Bool
    func present(pdfData: Data, jobTitle: String, completion: @escaping (MobilePrintOutcome) -> Void) -> Bool
    func dismiss(animated: Bool)
}

enum MobilePrintValidation {
    static let maximumJobTitleBytes = 128

    static func sanitizedJobTitle(_ name: String) -> String {
        let leaf = (name.replacingOccurrences(of: "\\", with: "/") as NSString).lastPathComponent
        var cleaned = ""
        for scalar in leaf.unicodeScalars {
            guard !CharacterSet.controlCharacters.contains(scalar) else { continue }
            let fragment = String(scalar)
            guard cleaned.utf8.count + fragment.utf8.count <= maximumJobTitleBytes else { break }
            cleaned += fragment
        }
        cleaned = cleaned.trimmingCharacters(in: .whitespacesAndNewlines)
        return cleaned.isEmpty || cleaned == "." || cleaned == ".." ? "Document" : cleaned
    }

    static func validateDocument(_ request: MobilePrintRequest) throws -> (data: Data, jobTitle: String, pageCount: Int) {
        let bytes = try MobilePDFValidation.decodePDFBytes(request.pdf)
        let document = try MobilePDFValidation.openDocument(bytes)
        let pageCount = try MobilePDFValidation.validateAllPages(in: document)
        return (bytes, sanitizedJobTitle(request.pdf.name), pageCount)
    }
}

/// Manages legacy `hello` capability downgrade when talking to older Go runtimes
/// that do not recognize `operations`, `lifecycle/v1`, `pdf-preview/v1`, or `print/v1`.
struct MobileHelloNegotiation {
    static let legacyCapabilities: Set<String> = ["lifecycle/v1", "pdf-preview/v1", "print/v1"]

    private(set) var capabilities: [String: String]
    private(set) var operations: [String: [String]]
    private(set) var includeOperations = true

    init(capabilities: [String: String], operations: [String: [String]]) {
        self.capabilities = capabilities
        self.operations = operations
    }

    var payload: [String: Any] {
        var hello: [String: Any] = [
            "minimum": 1,
            "maximum": 1,
            "renderer": "uikit",
            "capabilities": capabilities
        ]
        if includeOperations, !operations.isEmpty {
            hello["operations"] = operations
        }
        return hello
    }

    mutating func downgrade(commandError: String? = nil, replyError: String? = nil) -> Bool {
        if commandError == "nativeui: invalid command", includeOperations {
            includeOperations = false
            operations.removeAll()
            for capability in Self.legacyCapabilities {
                capabilities.removeValue(forKey: capability)
            }
            return true
        }
        guard let replyError else { return false }
        for capability in Self.legacyCapabilities where capabilities[capability] != nil {
            if replyError == "nativeui: invalid capability \"\(capability)\"" {
                capabilities.removeValue(forKey: capability)
                operations.removeValue(forKey: capability)
                return true
            }
        }
        return false
    }
}

final class MobilePrintController {
    private let presenter: MobilePrintPresenter
    private let isForegroundActive: () -> Bool
    private let validationQueue: DispatchQueue
    private let callbackQueue: DispatchQueue
    private var activeToken: UUID?
    private var presented = false
    private var activeCompletion: ((MobileServiceResult) -> Void)?

    init(
        presenter: MobilePrintPresenter,
        isForegroundActive: @escaping () -> Bool,
        validationQueue: DispatchQueue = DispatchQueue(label: "gofastr.native.print", qos: .userInitiated),
        callbackQueue: DispatchQueue = .main
    ) {
        self.presenter = presenter
        self.isForegroundActive = isForegroundActive
        self.validationQueue = validationQueue
        self.callbackQueue = callbackQueue
    }

    var isActive: Bool { activeToken != nil }

    func perform(_ request: MobilePrintRequest, completion: @escaping (MobileServiceResult) -> Void) {
        guard activeToken == nil else {
            completion(MobileServiceResult(status: "failed", message: "Another print task is already active."))
            return
        }
        guard presenter.isPrintingAvailable else {
            completion(MobileServiceResult(status: "unsupported", message: "Printing is unavailable on this device."))
            return
        }
        guard isForegroundActive() else {
            completion(MobileServiceResult(status: "cancelled", message: "Printing requires an active foreground screen."))
            return
        }
        let token = UUID()
        activeToken = token
        presented = false
        activeCompletion = completion

        validationQueue.async { [weak self] in
            let validated: Result<(data: Data, jobTitle: String, pageCount: Int), MobilePDFValidationError>
            do {
                validated = .success(try MobilePrintValidation.validateDocument(request))
            } catch let error as MobilePDFValidationError {
                validated = .failure(error)
            } catch {
                validated = .failure(.corrupt)
            }
            self?.callbackQueue.async { [weak self] in
                guard let self, self.activeToken == token else { return }
                switch validated {
                case .failure(let error):
                    self.settle(token, MobileServiceResult(status: error.printStatus, message: error.printMessage))
                case .success(let prepared):
                    guard self.isForegroundActive() else {
                        self.settle(token, MobileServiceResult(status: "cancelled", message: "Printing requires an active foreground screen."))
                        return
                    }
                    guard self.presenter.isPrintingAvailable, self.presenter.canPrintData(prepared.data) else {
                        self.settle(token, MobileServiceResult(status: "unsupported", message: "This PDF cannot be printed on this device."))
                        return
                    }
                    let didPresent = self.presenter.present(pdfData: prepared.data, jobTitle: prepared.jobTitle) { [weak self] outcome in
                        self?.callbackQueue.async { [weak self] in
                            guard let self else { return }
                            switch outcome {
                            case .completed:
                                self.settle(token, MobileServiceResult(status: "completed", message: "Print job sent to the system printer."))
                            case .cancelled:
                                self.settle(token, MobileServiceResult(status: "cancelled", message: "Printing cancelled."))
                            case .unsupported(let message):
                                self.settle(token, MobileServiceResult(status: "unsupported", message: message))
                            case .failed(let message):
                                self.settle(token, MobileServiceResult(status: "failed", message: message))
                            }
                        }
                    }
                    if didPresent {
                        // Guard against synchronous completion inside present(...).
                        if self.activeToken == token {
                            self.presented = true
                        }
                    } else {
                        self.settle(token, MobileServiceResult(status: "failed", message: "The system print sheet could not be presented."))
                    }
                }
            }
        }
    }

    func cancel(reason: String = "Printing cancelled.") {
        guard activeToken != nil else { return }
        let shouldDismiss = presented
        activeToken = nil
        presented = false
        let completion = activeCompletion
        activeCompletion = nil
        if shouldDismiss {
            presenter.dismiss(animated: false)
        }
        completion?(MobileServiceResult(status: "cancelled", message: reason))
    }

    private func settle(_ token: UUID, _ result: MobileServiceResult) {
        guard activeToken == token else { return }
        activeToken = nil
        presented = false
        let completion = activeCompletion
        activeCompletion = nil
        completion?(result)
    }
}

#if canImport(UIKit)
import UIKit

enum GofastrPrint {
    static var isPrintingAvailable: Bool {
        UIPrintInteractionController.isPrintingAvailable
    }
}

final class UIKitPrintPresenter: MobilePrintPresenter {
    private weak var anchorView: UIView?

    init(anchorView: UIView?) {
        self.anchorView = anchorView
    }

    var isPrintingAvailable: Bool {
        UIPrintInteractionController.isPrintingAvailable
    }

    func canPrintData(_ data: Data) -> Bool {
        UIPrintInteractionController.canPrint(data)
    }

    func present(pdfData: Data, jobTitle: String, completion: @escaping (MobilePrintOutcome) -> Void) -> Bool {
        guard isPrintingAvailable else { return false }
        let controller = UIPrintInteractionController.shared
        let info = UIPrintInfo(dictionary: nil)
        info.outputType = .general
        info.jobName = jobTitle
        controller.printInfo = info
        controller.printingItem = pdfData
        let handler: UIPrintInteractionController.CompletionHandler = { _, completed, error in
            if completed {
                completion(.completed)
            } else if let error = error as NSError? {
                if error.domain == UIPrintErrorDomain && error.code == UIPrintError.Code.notAvailable.rawValue {
                    completion(.unsupported("Printing is unavailable on this device."))
                } else {
                    completion(.failed(error.localizedDescription))
                }
            } else {
                completion(.cancelled)
            }
        }
        if UIDevice.current.userInterfaceIdiom == .pad, let view = anchorView, view.window != nil {
            let rect = CGRect(x: view.bounds.midX, y: view.bounds.midY, width: 1, height: 1)
            return controller.present(from: rect, in: view, animated: true, completionHandler: handler)
        }
        return controller.present(animated: true, completionHandler: handler)
    }

    func dismiss(animated: Bool) {
        UIPrintInteractionController.shared.dismiss(animated: animated)
    }
}
#endif
