import AppKit
import PDFKit

private struct MacPrintCodingKey: CodingKey {
    let stringValue: String
    let intValue: Int?

    init?(stringValue: String) {
        self.stringValue = stringValue
        intValue = nil
    }

    init?(intValue: Int) {
        stringValue = "\(intValue)"
        self.intValue = intValue
    }
}

struct MacPrintDocument: Decodable {
    let name: String?
    let mediaType: String?
    let data: String?
    let hasUnknownFields: Bool

    private enum CodingKeys: String, CodingKey { case name, mediaType, data }
    private static let allowedKeys: Set<String> = ["name", "mediaType", "data"]

    init(name: String?, mediaType: String?, data: String?, hasUnknownFields: Bool = false) {
        self.name = name
        self.mediaType = mediaType
        self.data = data
        self.hasUnknownFields = hasUnknownFields
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.container(keyedBy: MacPrintCodingKey.self)
        hasUnknownFields = raw.allKeys.contains { !Self.allowedKeys.contains($0.stringValue) }
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        name = try fields.decodeIfPresent(String.self, forKey: .name)
        mediaType = try fields.decodeIfPresent(String.self, forKey: .mediaType)
        data = try fields.decodeIfPresent(String.self, forKey: .data)
    }
}

struct MacPrintPayload {
    let name: String
    let mediaType: String
    let document: PDFDocument
    let pageCount: Int
}

struct MacPrintRequest: Decodable {
    static let pdfOperation = "pdf"
    static let pdfMediaType = "application/pdf"
    static let maxBytes = 1 << 20
    static let maxBase64Bytes = ((maxBytes + 2) / 3) * 4
    static let maxNameBytes = 200
    static let maxPages = 64
    static let maxPageDimension: CGFloat = 16384

    let operation: String?
    let pdf: MacPrintDocument?
    let hasMalformedPayload: Bool

    private enum CodingKeys: String, CodingKey { case operation, pdf }
    private static let allowedKeys: Set<String> = ["operation", "pdf"]
    private static let pdfSignature: [UInt8] = [0x25, 0x50, 0x44, 0x46, 0x2D] // %PDF-

    init(operation: String? = nil, pdf: MacPrintDocument?, hasMalformedPayload: Bool = false) {
        self.operation = operation
        self.pdf = pdf
        self.hasMalformedPayload = hasMalformedPayload
    }

    init(from decoder: Decoder) throws {
        let raw: KeyedDecodingContainer<MacPrintCodingKey>
        do {
            raw = try decoder.container(keyedBy: MacPrintCodingKey.self)
        } catch {
            operation = nil
            pdf = nil
            hasMalformedPayload = true
            return
        }
        var malformed = raw.allKeys.contains { !Self.allowedKeys.contains($0.stringValue) }
        let fields = try decoder.container(keyedBy: CodingKeys.self)

        if fields.contains(.operation), try !fields.decodeNil(forKey: .operation) {
            do {
                operation = try fields.decode(String.self, forKey: .operation)
            } catch {
                operation = nil
                malformed = true
            }
        } else {
            operation = nil
        }

        if fields.contains(.pdf), try !fields.decodeNil(forKey: .pdf) {
            do {
                pdf = try fields.decode(MacPrintDocument.self, forKey: .pdf)
            } catch {
                pdf = nil
                malformed = true
            }
        } else {
            pdf = nil
            malformed = true
        }
        hasMalformedPayload = malformed
    }

    func validated() -> MacPrintPayload? {
        guard !hasMalformedPayload else { return nil }
        if let operation, operation != Self.pdfOperation { return nil }
        guard let pdf, !pdf.hasUnknownFields,
              let name = pdf.name, Self.validFilename(name),
              let mediaType = pdf.mediaType, mediaType == Self.pdfMediaType,
              let encoded = pdf.data, !encoded.isEmpty,
              encoded.utf8.count <= Self.maxBase64Bytes,
              encoded.utf8.count % 4 == 0,
              let decoded = Data(base64Encoded: encoded),
              decoded.count >= Self.pdfSignature.count,
              decoded.count <= Self.maxBytes,
              decoded.starts(with: Self.pdfSignature),
              let document = PDFDocument(data: decoded),
              let pageCount = Self.validateDocument(document) else { return nil }
        return MacPrintPayload(name: name, mediaType: mediaType, document: document, pageCount: pageCount)
    }

    static func validateDocument(_ document: PDFDocument) -> Int? {
        guard !document.isEncrypted, !document.isLocked else { return nil }
        let pageCount = document.pageCount
        guard pageCount >= 1, pageCount <= Self.maxPages else { return nil }
        for index in 0..<pageCount {
            guard let page = document.page(at: index) else { return nil }
            let mediaBox = page.bounds(for: .mediaBox)
            let cropBox = page.bounds(for: .cropBox)
            guard Self.validPageBounds(mediaBox), Self.validPageBounds(cropBox) else { return nil }
        }
        return pageCount
    }

    private static func validPageBounds(_ rect: CGRect) -> Bool {
        rect.width.isFinite && rect.height.isFinite &&
            rect.width > 0 && rect.height > 0 &&
            rect.width <= maxPageDimension && rect.height <= maxPageDimension
    }

    static func validFilename(_ name: String) -> Bool {
        guard !name.isEmpty, name.utf8.count <= maxNameBytes, name != ".", name != "..",
              name.utf8.first != 0x20, name.utf8.last != 0x20, name.utf8.last != 0x2E else { return false }
        let forbidden: Set<Unicode.Scalar> = ["/", "\\", "<", ">", ":", "\"", "|", "?", "*"]
        if name.unicodeScalars.contains(where: { $0.properties.generalCategory == .control || forbidden.contains($0) }) {
            return false
        }
        let stem = name.split(separator: ".", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? name
        var trimmed = stem
        while trimmed.utf8.last == 0x20 { trimmed.removeLast() }
        let upper = trimmed.uppercased()
        switch upper {
        case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
            return false
        default:
            break
        }
        if upper.hasPrefix("COM") || upper.hasPrefix("LPT") {
            let suffix = String(upper.dropFirst(3))
            if ["1", "2", "3", "4", "5", "6", "7", "8", "9", "\u{00B9}", "\u{00B2}", "\u{00B3}"].contains(suffix) {
                return false
            }
        }
        return true
    }
}

struct MacPrintPresentation {
    let operation: NSPrintOperation
    let document: PDFDocument
    let jobTitle: String
    let pageCount: Int
}

enum MacPrintPresentationResult: Equatable {
    case completed
    case cancelled
    case failed
}

final class MacPrintOperationBridge: NSObject {
    private var finish: ((MacPrintPresentationResult) -> Void)?
    // NSPrintOperation does not retain its runModal delegate.
    private var selfRetain: MacPrintOperationBridge?

    init(finish: @escaping (MacPrintPresentationResult) -> Void) {
        self.finish = finish
        super.init()
        selfRetain = self
    }

    func cancel(on owner: NSWindow?) {
        finish = nil
        if let owner, let sheet = owner.attachedSheet {
            owner.endSheet(sheet, returnCode: .cancel)
        }
    }

    @objc func printOperationDidRun(
        _ operation: NSPrintOperation,
        success: Bool,
        contextInfo: UnsafeMutableRawPointer?
    ) {
        let callback = finish
        finish = nil
        selfRetain = nil
        if success {
            callback?(.completed)
        } else {
            // AppKit also reports false for submission errors. A cancelled
            // job disposition is the separate signal for an aborted job.
            callback?(operation.printInfo.jobDisposition == .cancel ? .cancelled : .failed)
        }
    }
}

/// Presents a bounded in-memory PDF through AppKit's modal print sheet on the
/// foreground owning window or app sheet, settling one-shot on completion,
/// cancellation, failure, denial, or owner loss.
final class MacPrint {
    typealias CancelPrint = () -> Void
    typealias Present = (MacPrintPresentation, NSWindow, @escaping (MacPrintPresentationResult) -> Void) -> CancelPrint

    private let defaultForeground: (NSWindow) -> Bool
    private let present: Present
    private var task: MacPrintTask?

    init(
        isForeground: @escaping (NSWindow) -> Bool = { NSApp.isActive && $0.isKeyWindow },
        present: @escaping Present = MacPrint.presentOperation
    ) {
        self.defaultForeground = isForeground
        self.present = present
    }

    func show(
        _ request: MacPrintRequest,
        on owner: NSWindow,
        isForeground: ((NSWindow) -> Bool)? = nil,
        done: @escaping (MacServiceOutcome) -> Void
    ) {
        guard task == nil else {
            return done(MacServiceOutcome(status: .failed, message: "Another print task is already active."))
        }
        guard owner.isVisible, owner.attachedSheet == nil else {
            return done(.ownerLost)
        }
        let checkForeground = isForeground ?? defaultForeground
        guard checkForeground(owner) else {
            return done(MacServiceOutcome(status: .denied, message: "Printing requires the active foreground window."))
        }
        guard let payload = request.validated(),
              let presentation = Self.makePresentation(for: payload) else {
            return done(MacServiceOutcome(status: .failed, message: "Could not prepare the PDF for printing."))
        }
        let task = MacPrintTask(owner: owner) { [weak self] outcome in
            self?.task = nil
            done(outcome)
        }
        self.task = task
        task.start(presentation, on: owner, present: present)
    }

    func ownerLost(_ owner: NSWindow) {
        guard let task, task.owner === owner else { return }
        task.ownerLost()
    }

    static func makePresentation(for payload: MacPrintPayload) -> MacPrintPresentation? {
        let printInfo = (NSPrintInfo.shared.copy() as? NSPrintInfo) ?? NSPrintInfo()
        printInfo.horizontalPagination = .fit
        printInfo.verticalPagination = .fit
        printInfo.isHorizontallyCentered = true
        printInfo.isVerticallyCentered = true
        guard let operation = payload.document.printOperation(
            for: printInfo,
            scalingMode: .pageScaleDownToFit,
            autoRotate: true
        ) else { return nil }
        operation.jobTitle = payload.name
        operation.showsPrintPanel = true
        operation.showsProgressPanel = true
        return MacPrintPresentation(
            operation: operation,
            document: payload.document,
            jobTitle: payload.name,
            pageCount: payload.pageCount
        )
    }

    static func presentOperation(
        _ presentation: MacPrintPresentation,
        on owner: NSWindow,
        done: @escaping (MacPrintPresentationResult) -> Void
    ) -> CancelPrint {
        let bridge = MacPrintOperationBridge(finish: done)
        presentation.operation.runModal(
            for: owner,
            delegate: bridge,
            didRun: #selector(MacPrintOperationBridge.printOperationDidRun(_:success:contextInfo:)),
            contextInfo: nil
        )
        return { [weak owner] in
            bridge.cancel(on: owner)
        }
    }
}

private final class MacPrintTask {
    weak var owner: NSWindow?
    private var cancelPresentation: MacPrint.CancelPrint?
    private var done: ((MacServiceOutcome) -> Void)?

    init(owner: NSWindow, done: @escaping (MacServiceOutcome) -> Void) {
        self.owner = owner
        self.done = done
    }

    func start(_ presentation: MacPrintPresentation, on owner: NSWindow, present: MacPrint.Present) {
        let cancel = present(presentation, owner) { [weak self] result in
            self?.finish(Self.outcome(for: result))
        }
        guard done != nil else { return }
        cancelPresentation = cancel
    }

    func ownerLost() {
        guard let done else { return }
        self.done = nil
        let cancel = cancelPresentation
        cancelPresentation = nil
        cancel?()
        done(.ownerLost)
    }

    private func finish(_ outcome: MacServiceOutcome) {
        guard let done else { return }
        self.done = nil
        cancelPresentation = nil
        done(outcome)
    }

    private static func outcome(for result: MacPrintPresentationResult) -> MacServiceOutcome {
        switch result {
        case .completed:
            return MacServiceOutcome(status: .completed, message: "Print job submitted.")
        case .cancelled:
            return MacServiceOutcome(status: .cancelled, message: "Printing cancelled.")
        case .failed:
            return MacServiceOutcome(status: .failed, message: "Could not confirm print submission.")
        }
    }
}
