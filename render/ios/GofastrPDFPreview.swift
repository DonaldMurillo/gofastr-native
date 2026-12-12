import Foundation
import CoreGraphics

enum MobilePDFBounds {
    static let maximumBytes = MobileFileAccess.maximumBytes
    static let maximumPages = 1_000
    static let maximumPagePoints: CGFloat = 16_384
    static let maximumRasterPixels = 2_048
    static let defaultTimeoutSeconds: TimeInterval = 10.0
    static let headerSignature = Data("%PDF-".utf8)
}

enum MobilePDFValidationError: Error, Equatable {
    case invalidMetadata
    case invalidEncoding
    case tooLarge
    case notPDF
    case corrupt
    case encrypted
    case emptyDocument
    case tooManyPages
    case pageOutOfBounds
    case pageTooLarge
    case renderFailed
    case timedOut
    case cancelled

    var unavailableMessage: String {
        switch self {
        case .encrypted:
            return "PDF preview is unavailable for encrypted or password-protected documents."
        case .tooLarge:
            return "PDF preview is unavailable because this document exceeds the 1 MiB limit."
        case .tooManyPages:
            return "PDF preview is unavailable because this document exceeds the 1,000-page limit."
        case .pageTooLarge:
            return "PDF preview is unavailable because this page exceeds the maximum supported dimensions."
        case .timedOut:
            return "PDF preview timed out while rendering this page."
        case .corrupt, .notPDF, .emptyDocument, .invalidMetadata, .invalidEncoding, .pageOutOfBounds, .renderFailed, .cancelled:
            return "PDF preview is unavailable because this document is corrupt or unsupported."
        }
    }

    var printStatus: String {
        switch self {
        case .encrypted, .tooManyPages, .pageTooLarge:
            return "unsupported"
        case .cancelled:
            return "cancelled"
        case .invalidMetadata, .invalidEncoding, .tooLarge, .notPDF, .corrupt, .emptyDocument, .pageOutOfBounds, .renderFailed, .timedOut:
            return "failed"
        }
    }

    var printMessage: String {
        switch self {
        case .encrypted:
            return "Encrypted or password-protected PDFs cannot be printed."
        case .tooLarge:
            return "PDF documents larger than 1 MiB cannot be printed."
        case .tooManyPages:
            return "PDF documents with more than 1,000 pages cannot be printed."
        case .pageTooLarge:
            return "PDF pages exceeding 16,384 points cannot be printed."
        case .cancelled:
            return "Printing cancelled."
        case .invalidMetadata, .invalidEncoding, .notPDF, .corrupt, .emptyDocument, .pageOutOfBounds, .renderFailed, .timedOut:
            return "The PDF could not be validated for printing."
        }
    }
}

struct MobileValidatedPDF {
    let name: String
    let data: Data
    let pageCount: Int
}

struct MobilePDFRenderedPage {
    let pageNumber: Int
    let pageCount: Int
    let image: CGImage
    let pixelWidth: Int
    let pixelHeight: Int
}

struct MobilePDFPageNavigation: Equatable {
    private(set) var currentPage: Int
    let pageCount: Int

    init(pageCount: Int, currentPage: Int = 1) {
        let clampedCount = max(1, pageCount)
        self.pageCount = clampedCount
        self.currentPage = min(max(1, currentPage), clampedCount)
    }

    var canGoPrevious: Bool { currentPage > 1 }
    var canGoNext: Bool { currentPage < pageCount }
    var statusText: String { "Page \(currentPage) of \(pageCount)" }

    @discardableResult
    mutating func previous() -> Bool {
        guard canGoPrevious else { return false }
        currentPage -= 1
        return true
    }

    @discardableResult
    mutating func next() -> Bool {
        guard canGoNext else { return false }
        currentPage += 1
        return true
    }
}

enum MobilePDFValidation {
    static func isSafeLeafFilename(_ name: String) -> Bool {
        !name.isEmpty &&
            name.utf8.count <= 200 &&
            name != "." &&
            name != ".." &&
            !name.contains("/") &&
            !name.contains("\\") &&
            !name.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains)
    }

    static func decodePDFBytes(_ document: MobileFileExport) throws -> Data {
        guard isSafeLeafFilename(document.name), document.mediaType == "application/pdf" else {
            throw MobilePDFValidationError.invalidMetadata
        }
        let maxEncodedLength = ((MobilePDFBounds.maximumBytes + 2) / 3) * 4
        guard !document.data.isEmpty, document.data.utf8.count <= maxEncodedLength else {
            throw document.data.isEmpty ? MobilePDFValidationError.notPDF : MobilePDFValidationError.tooLarge
        }
        guard let bytes = Data(base64Encoded: document.data) else {
            throw MobilePDFValidationError.invalidEncoding
        }
        guard !bytes.isEmpty else { throw MobilePDFValidationError.notPDF }
        guard bytes.count <= MobilePDFBounds.maximumBytes else { throw MobilePDFValidationError.tooLarge }
        guard bytes.starts(with: MobilePDFBounds.headerSignature) else { throw MobilePDFValidationError.notPDF }
        return bytes
    }

    static func validatePreviewBytes(_ preview: MobileFilePreview) throws -> Data {
        guard let pdf = preview.pdf else { throw MobilePDFValidationError.invalidMetadata }
        guard preview.file.mediaType == "application/pdf",
              isSafeLeafFilename(preview.file.name),
              pdf.name == preview.file.name,
              pdf.mediaType == preview.file.mediaType,
              (1...MobilePDFBounds.maximumBytes).contains(preview.file.size) else {
            throw MobilePDFValidationError.invalidMetadata
        }
        let bytes = try decodePDFBytes(pdf)
        guard bytes.count == preview.file.size else {
            throw MobilePDFValidationError.invalidMetadata
        }
        return bytes
    }

    static func openDocument(_ data: Data) throws -> CGPDFDocument {
        guard !data.isEmpty, data.count <= MobilePDFBounds.maximumBytes else {
            throw data.isEmpty ? MobilePDFValidationError.notPDF : MobilePDFValidationError.tooLarge
        }
        guard data.starts(with: MobilePDFBounds.headerSignature) else {
            throw MobilePDFValidationError.notPDF
        }
        guard let provider = CGDataProvider(data: data as CFData),
              let document = CGPDFDocument(provider) else {
            throw MobilePDFValidationError.corrupt
        }
        guard !document.isEncrypted else {
            throw MobilePDFValidationError.encrypted
        }
        let count = document.numberOfPages
        guard count >= 1 else { throw MobilePDFValidationError.emptyDocument }
        guard count <= MobilePDFBounds.maximumPages else { throw MobilePDFValidationError.tooManyPages }
        return document
    }

    static func effectivePageBox(for page: CGPDFPage) throws -> (box: CGRect, rotation: Int, displaySize: CGSize) {
        let mediaBox = page.getBoxRect(.mediaBox)
        guard mediaBox.origin.x.isFinite, mediaBox.origin.y.isFinite,
              mediaBox.width.isFinite, mediaBox.height.isFinite,
              mediaBox.width > 0, mediaBox.height > 0 else {
            throw MobilePDFValidationError.corrupt
        }
        guard mediaBox.width <= MobilePDFBounds.maximumPagePoints,
              mediaBox.height <= MobilePDFBounds.maximumPagePoints else {
            throw MobilePDFValidationError.pageTooLarge
        }
        let cropBox = page.getBoxRect(.cropBox)
        let box: CGRect
        if !cropBox.isNull, !cropBox.isEmpty,
           cropBox.origin.x.isFinite, cropBox.origin.y.isFinite,
           cropBox.width.isFinite, cropBox.height.isFinite {
            guard cropBox.width <= MobilePDFBounds.maximumPagePoints,
                  cropBox.height <= MobilePDFBounds.maximumPagePoints else {
                throw MobilePDFValidationError.pageTooLarge
            }
            let intersected = cropBox.intersection(mediaBox)
            box = intersected.isNull || intersected.isEmpty ? mediaBox : intersected
        } else {
            box = mediaBox
        }
        guard box.width > 0, box.height > 0,
              box.width <= MobilePDFBounds.maximumPagePoints,
              box.height <= MobilePDFBounds.maximumPagePoints else {
            throw MobilePDFValidationError.pageTooLarge
        }
        let rotation = ((Int(page.rotationAngle) % 360) + 360) % 360
        let displaySize = (rotation == 90 || rotation == 270)
            ? CGSize(width: box.height, height: box.width)
            : CGSize(width: box.width, height: box.height)
        return (box, rotation, displaySize)
    }

    static func validateAllPages(in document: CGPDFDocument) throws -> Int {
        let count = document.numberOfPages
        guard count >= 1 else { throw MobilePDFValidationError.emptyDocument }
        guard count <= MobilePDFBounds.maximumPages else { throw MobilePDFValidationError.tooManyPages }
        for index in 1...count {
            guard let page = document.page(at: index) else {
                throw MobilePDFValidationError.corrupt
            }
            _ = try effectivePageBox(for: page)
        }
        return count
    }

    static func rasterize(document: CGPDFDocument, pageNumber: Int, maxPixelEdge: Int = MobilePDFBounds.maximumRasterPixels, scale: CGFloat = 2.0) throws -> MobilePDFRenderedPage {
        let count = document.numberOfPages
        guard (1...count).contains(pageNumber), let page = document.page(at: pageNumber) else {
            throw MobilePDFValidationError.pageOutOfBounds
        }
        let geometry = try effectivePageBox(for: page)
        let clampedMaxEdge = min(max(maxPixelEdge, 1), MobilePDFBounds.maximumRasterPixels)
        let clampedScale = max(1.0, min(scale.isFinite ? scale : 2.0, 4.0))
        let longest = max(geometry.displaySize.width, geometry.displaySize.height)
        let factor = min(clampedScale, CGFloat(clampedMaxEdge) / longest)
        let pixelWidth = max(1, min(clampedMaxEdge, Int((geometry.displaySize.width * factor).rounded())))
        let pixelHeight = max(1, min(clampedMaxEdge, Int((geometry.displaySize.height * factor).rounded())))
        let colorSpace = CGColorSpaceCreateDeviceRGB()
        guard let context = CGContext(
            data: nil,
            width: pixelWidth,
            height: pixelHeight,
            bitsPerComponent: 8,
            bytesPerRow: 0,
            space: colorSpace,
            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
        ) else {
            throw MobilePDFValidationError.renderFailed
        }
        let white = CGColor(colorSpace: colorSpace, components: [1, 1, 1, 1])!
        context.setFillColor(white)
        context.fill(CGRect(x: 0, y: 0, width: pixelWidth, height: pixelHeight))
        context.saveGState()
        context.interpolationQuality = .high
        context.setAllowsAntialiasing(true)
        context.setShouldAntialias(true)
        context.scaleBy(
            x: CGFloat(pixelWidth) / geometry.displaySize.width,
            y: CGFloat(pixelHeight) / geometry.displaySize.height
        )
        switch geometry.rotation {
        case 90:
            context.translateBy(x: 0, y: geometry.displaySize.height)
            context.rotate(by: -.pi / 2)
        case 180:
            context.translateBy(x: geometry.displaySize.width, y: geometry.displaySize.height)
            context.rotate(by: .pi)
        case 270:
            context.translateBy(x: geometry.displaySize.width, y: 0)
            context.rotate(by: .pi / 2)
        default:
            break
        }
        context.translateBy(x: -geometry.box.minX, y: -geometry.box.minY)
        context.clip(to: geometry.box)
        context.drawPDFPage(page)
        context.restoreGState()
        guard let image = context.makeImage() else {
            throw MobilePDFValidationError.renderFailed
        }
        return MobilePDFRenderedPage(pageNumber: pageNumber, pageCount: count, image: image, pixelWidth: pixelWidth, pixelHeight: pixelHeight)
    }
}

final class MobilePDFPreviewWorker {
    private let workerQueue = DispatchQueue(label: "gofastr.native.pdf-preview", qos: .userInitiated)
    private let callbackQueue: DispatchQueue
    private let timeoutSeconds: TimeInterval
    private let lock = NSLock()
    private var generation = 0
    private var timeoutItem: DispatchWorkItem?
    // Accessed strictly on workerQueue.
    private var cachedData: Data?
    private var cachedDocument: CGPDFDocument?
    // Runs within the serial worker slot immediately before the draw.
    var beforeRenderHook: (() -> Void)?

    init(callbackQueue: DispatchQueue = .main, timeoutSeconds: TimeInterval = MobilePDFBounds.defaultTimeoutSeconds) {
        self.callbackQueue = callbackQueue
        self.timeoutSeconds = max(0.01, timeoutSeconds)
    }

    private func isCurrent(_ token: Int) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return generation == token
    }

    private func advanceGeneration() -> Int {
        lock.lock()
        generation += 1
        let next = generation
        let previousTimeout = timeoutItem
        timeoutItem = nil
        lock.unlock()
        previousTimeout?.cancel()
        return next
    }

    func render(
        data: Data,
        pageNumber: Int,
        maxPixelEdge: Int = MobilePDFBounds.maximumRasterPixels,
        scale: CGFloat = 2.0,
        completion: @escaping (Result<MobilePDFRenderedPage, MobilePDFValidationError>) -> Void
    ) {
        let token = advanceGeneration()
        let timeout = DispatchWorkItem { [weak self] in
            guard let self else { return }
            self.lock.lock()
            guard self.generation == token else {
                self.lock.unlock()
                return
            }
            self.generation += 1
            self.timeoutItem = nil
            self.lock.unlock()
            completion(.failure(.timedOut))
        }
        lock.lock()
        timeoutItem = timeout
        lock.unlock()
        callbackQueue.asyncAfter(deadline: .now() + timeoutSeconds, execute: timeout)

        workerQueue.async { [weak self] in
            guard let self, self.isCurrent(token) else { return }
            let outcome: Result<MobilePDFRenderedPage, MobilePDFValidationError>
            do {
                let document: CGPDFDocument
                if self.cachedData == data, let existing = self.cachedDocument {
                    document = existing
                } else {
                    let opened = try MobilePDFValidation.openDocument(data)
                    self.cachedData = data
                    self.cachedDocument = opened
                    document = opened
                }
                guard self.isCurrent(token) else { return }
                self.beforeRenderHook?()
                let page = try MobilePDFValidation.rasterize(
                    document: document,
                    pageNumber: pageNumber,
                    maxPixelEdge: maxPixelEdge,
                    scale: scale
                )
                outcome = .success(page)
            } catch let error as MobilePDFValidationError {
                outcome = .failure(error)
            } catch {
                outcome = .failure(.corrupt)
            }
            guard self.isCurrent(token) else { return }
            self.callbackQueue.async { [weak self] in
                guard let self else { return }
                self.lock.lock()
                guard self.generation == token else {
                    self.lock.unlock()
                    return
                }
                let scheduled = self.timeoutItem
                self.timeoutItem = nil
                self.lock.unlock()
                scheduled?.cancel()
                completion(outcome)
            }
        }
    }

    func cancel() {
        _ = advanceGeneration()
        workerQueue.async { [weak self] in
            self?.cachedData = nil
            self?.cachedDocument = nil
        }
    }

    deinit {
        _ = advanceGeneration()
    }
}

#if canImport(UIKit)
import UIKit

final class MobileNativeWindow: UIWindow {
    let pdfPreviewWorker = MobilePDFPreviewWorker()
    private(set) lazy var pdfPreview = MobilePDFPreviewView(worker: pdfPreviewWorker)
}

/// Attachment controls carry snapshots. Only the window's viewer can render one.
final class MobilePDFPreviewControl: UIStackView {
    private let button = UIButton(type: .system)
    private var preview: MobileFilePreview?
    private weak var viewer: MobilePDFPreviewView?
    private var suspended = false

    init() {
        super.init(frame: .zero)
        axis = .vertical
        spacing = 12
        button.titleLabel?.font = .preferredFont(forTextStyle: .body)
        button.titleLabel?.adjustsFontForContentSizeCategory = true
        button.contentHorizontalAlignment = .leading
        button.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        button.accessibilityIdentifier = "native.pdf.open"
        button.addAction(UIAction { [weak self] _ in self?.toggle() }, for: .touchUpInside)
        addArrangedSubview(button)
        setOpen(false)
        isHidden = true
    }

    required init(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func update(_ snapshot: MobileFilePreview?) {
        let next = snapshot.flatMap { $0.pdf == nil ? nil : $0 }
        let sameAttachment = preview?.file.id == next?.file.id
        preview = next
        isHidden = next == nil
        if let next, sameAttachment {
            viewer?.update(next, from: self)
        } else {
            close()
        }
    }

    func suspend() {
        suspended = true
        button.isEnabled = false
        viewer?.suspend(from: self)
    }

    func resume() {
        suspended = false
        button.isEnabled = true
        if window != nil { viewer?.resume(from: self) }
    }

    func close() {
        viewer?.close(from: self)
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        guard let window else { viewer?.suspend(from: self); return }
        if let viewer, viewer !== (window as? MobileNativeWindow)?.pdfPreview { close() }
        if !suspended { viewer?.resume(from: self) }
    }

    fileprivate func setOpen(_ open: Bool) {
        button.setTitle(open ? "Close PDF preview" : "Preview PDF", for: .normal)
        if !open { viewer = nil }
    }

    private func toggle() {
        guard !suspended, let preview, let window = window as? MobileNativeWindow else { return }
        if viewer != nil { close(); return }
        viewer = window.pdfPreview
        window.pdfPreview.open(preview, from: self)
    }
}

final class MobilePDFPreviewView: UIStackView {
    private let worker: MobilePDFPreviewWorker
    private let headingLabel = MobileAppearance.label("PDF preview", style: .footnote, color: .secondaryLabel)
    private let pageContainer = UIView()
    private let pageImageView = UIImageView()
    private let spinner = UIActivityIndicatorView(style: .medium)
    private let controlsStack = UIStackView()
    private let previousButton = UIButton(type: .system)
    private let statusLabel = MobileAppearance.label("", style: .footnote, color: .secondaryLabel)
    private let nextButton = UIButton(type: .system)
    private let unavailableLabel = MobileAppearance.label("", style: .footnote, color: .secondaryLabel)
    private var pageAspectConstraint: NSLayoutConstraint?
    private var currentPreview: MobileFilePreview?
    private var validatedBytes: Data?
    private var navigation: MobilePDFPageNavigation?
    private var rendering = false
    private var stoppedOffscreen = true
    private weak var source: MobilePDFPreviewControl?

    init(worker: MobilePDFPreviewWorker) {
        self.worker = worker
        super.init(frame: .zero)
        axis = .vertical
        spacing = 12
        setupViews()
        isHidden = true
    }

    required init(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    private func setupViews() {
        let divider = UIView()
        divider.backgroundColor = .separator
        divider.heightAnchor.constraint(equalToConstant: 0.5).isActive = true
        addArrangedSubview(divider)

        headingLabel.accessibilityTraits.insert(.header)
        addArrangedSubview(headingLabel)

        pageContainer.backgroundColor = .secondarySystemBackground
        pageContainer.layer.cornerRadius = 12
        pageContainer.layer.borderWidth = 0.5
        pageContainer.layer.borderColor = UIColor.separator.cgColor
        pageContainer.clipsToBounds = true
        pageContainer.translatesAutoresizingMaskIntoConstraints = false

        pageImageView.contentMode = .scaleAspectFit
        pageImageView.backgroundColor = .white
        pageImageView.isUserInteractionEnabled = false
        pageImageView.isAccessibilityElement = true
        pageImageView.accessibilityTraits = .image
        pageImageView.accessibilityIdentifier = "native.pdf.page"
        pageImageView.translatesAutoresizingMaskIntoConstraints = false
        pageContainer.addSubview(pageImageView)

        spinner.hidesWhenStopped = true
        spinner.translatesAutoresizingMaskIntoConstraints = false
        pageContainer.addSubview(spinner)

        let aspect = pageContainer.heightAnchor.constraint(equalTo: pageContainer.widthAnchor, multiplier: 1.294)
        aspect.priority = .defaultHigh
        pageAspectConstraint = aspect
        NSLayoutConstraint.activate([
            pageContainer.heightAnchor.constraint(greaterThanOrEqualToConstant: 220),
            pageContainer.heightAnchor.constraint(lessThanOrEqualToConstant: 640),
            aspect,
            pageImageView.topAnchor.constraint(equalTo: pageContainer.topAnchor),
            pageImageView.bottomAnchor.constraint(equalTo: pageContainer.bottomAnchor),
            pageImageView.leadingAnchor.constraint(equalTo: pageContainer.leadingAnchor),
            pageImageView.trailingAnchor.constraint(equalTo: pageContainer.trailingAnchor),
            spinner.centerXAnchor.constraint(equalTo: pageContainer.centerXAnchor),
            spinner.centerYAnchor.constraint(equalTo: pageContainer.centerYAnchor)
        ])
        addArrangedSubview(pageContainer)

        previousButton.setTitle("Previous page", for: .normal)
        previousButton.titleLabel?.font = .preferredFont(forTextStyle: .subheadline)
        previousButton.titleLabel?.adjustsFontForContentSizeCategory = true
        previousButton.accessibilityLabel = "Previous page"
        previousButton.accessibilityIdentifier = "native.pdf.previous"
        previousButton.addAction(UIAction { [weak self] _ in self?.goPrevious() }, for: .touchUpInside)

        statusLabel.textAlignment = .center
        statusLabel.accessibilityIdentifier = "native.pdf.status"

        nextButton.setTitle("Next page", for: .normal)
        nextButton.titleLabel?.font = .preferredFont(forTextStyle: .subheadline)
        nextButton.titleLabel?.adjustsFontForContentSizeCategory = true
        nextButton.accessibilityLabel = "Next page"
        nextButton.accessibilityIdentifier = "native.pdf.next"
        nextButton.addAction(UIAction { [weak self] _ in self?.goNext() }, for: .touchUpInside)

        controlsStack.axis = traitCollection.preferredContentSizeCategory.isAccessibilityCategory ? .vertical : .horizontal
        controlsStack.alignment = .center
        controlsStack.distribution = .equalSpacing
        controlsStack.spacing = 12
        controlsStack.addArrangedSubview(previousButton)
        controlsStack.addArrangedSubview(statusLabel)
        controlsStack.addArrangedSubview(nextButton)
        addArrangedSubview(controlsStack)

        unavailableLabel.accessibilityIdentifier = "native.pdf.unavailable"
        unavailableLabel.isHidden = true
        addArrangedSubview(unavailableLabel)
    }

    fileprivate func open(_ preview: MobileFilePreview, from control: MobilePDFPreviewControl) {
        reset()
        source = control
        currentPreview = preview
        control.setOpen(true)
        control.addArrangedSubview(self)
        resume(from: control)
    }

    fileprivate func update(_ preview: MobileFilePreview, from control: MobilePDFPreviewControl) {
        guard source === control, let currentPreview else { return }
        self.currentPreview = preview
        updateTitle(preview)
        guard !currentPreview.hasSamePDF(as: preview) else { return }
        let wasVisible = !stoppedOffscreen
        stop()
        navigation = nil
        if wasVisible { resume(from: control) }
    }

    fileprivate func suspend(from control: MobilePDFPreviewControl) {
        guard source === control else { return }
        stop()
    }

    fileprivate func close(from control: MobilePDFPreviewControl) {
        guard source === control else { return }
        reset()
    }

    private func reset() {
        stop()
        source?.setOpen(false)
        source = nil
        currentPreview = nil
        navigation = nil
        removeFromSuperview()
    }

    private func stop() {
        guard !stoppedOffscreen else { return }
        stoppedOffscreen = true
        worker.cancel()
        rendering = false
        spinner.stopAnimating()
        pageImageView.image = nil
        validatedBytes = nil
        isHidden = true
    }

    fileprivate func resume(from control: MobilePDFPreviewControl) {
        guard source === control, stoppedOffscreen, let preview = currentPreview else { return }
        stoppedOffscreen = false
        updateTitle(preview)
        isHidden = false
        do {
            validatedBytes = try MobilePDFValidation.validatePreviewBytes(preview)
            unavailableLabel.isHidden = true
            pageContainer.isHidden = false
            controlsStack.isHidden = false
            loadPage(navigation?.currentPage ?? 1, announce: false)
        } catch let error as MobilePDFValidationError {
            showUnavailable(error.unavailableMessage)
        } catch {
            showUnavailable(MobilePDFValidationError.corrupt.unavailableMessage)
        }
    }

    private func updateTitle(_ preview: MobileFilePreview) {
        headingLabel.text = preview.previewTitle?.isEmpty == false ? preview.previewTitle : "PDF preview"
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        controlsStack.axis = traitCollection.preferredContentSizeCategory.isAccessibilityCategory ? .vertical : .horizontal
    }

    private func goPrevious() {
        guard !rendering, var nav = navigation, nav.previous() else { return }
        navigation = nav
        loadPage(nav.currentPage, announce: true)
    }

    private func goNext() {
        guard !rendering, var nav = navigation, nav.next() else { return }
        navigation = nav
        loadPage(nav.currentPage, announce: true)
    }

    private func loadPage(_ pageNumber: Int, announce: Bool) {
        guard let bytes = validatedBytes else { return }
        rendering = true
        spinner.startAnimating()
        updateControls()
        let scale = window?.screen.scale ?? traitCollection.displayScale
        let effectiveScale = scale > 0 ? scale : 2.0
        worker.render(data: bytes, pageNumber: pageNumber, maxPixelEdge: MobilePDFBounds.maximumRasterPixels, scale: effectiveScale) { [weak self] result in
            guard let self else { return }
            self.rendering = false
            self.spinner.stopAnimating()
            switch result {
            case .success(let rendered):
                let nav = MobilePDFPageNavigation(pageCount: rendered.pageCount, currentPage: rendered.pageNumber)
                self.navigation = nav
                self.unavailableLabel.isHidden = true
                self.pageContainer.isHidden = false
                self.controlsStack.isHidden = false
                let image = UIImage(cgImage: rendered.image, scale: effectiveScale, orientation: .up)
                self.pageImageView.image = image
                self.pageImageView.accessibilityLabel = "PDF preview, \(nav.statusText)"
                if rendered.pixelWidth > 0 {
                    let ratio = min(max(CGFloat(rendered.pixelHeight) / CGFloat(rendered.pixelWidth), 0.35), 2.2)
                    self.pageAspectConstraint?.isActive = false
                    let updated = self.pageContainer.heightAnchor.constraint(equalTo: self.pageContainer.widthAnchor, multiplier: ratio)
                    updated.priority = .defaultHigh
                    updated.isActive = true
                    self.pageAspectConstraint = updated
                }
                self.updateControls()
                if announce {
                    UIAccessibility.post(notification: .announcement, argument: nav.statusText)
                }
            case .failure(let error):
                self.showUnavailable(error.unavailableMessage)
            }
        }
    }

    private func showUnavailable(_ message: String) {
        rendering = false
        spinner.stopAnimating()
        pageImageView.image = nil
        pageContainer.isHidden = true
        controlsStack.isHidden = true
        unavailableLabel.text = message
        unavailableLabel.isHidden = false
        UIAccessibility.post(notification: .announcement, argument: message)
    }

    private func updateControls() {
        if let nav = navigation {
            statusLabel.text = nav.statusText
            previousButton.isEnabled = !rendering && nav.canGoPrevious
            nextButton.isEnabled = !rendering && nav.canGoNext
        } else {
            statusLabel.text = rendering ? "Loading PDF…" : ""
            previousButton.isEnabled = false
            nextButton.isEnabled = false
        }
    }
}
#endif
