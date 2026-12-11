import AppKit
import PDFKit

enum MacPDFBounds {
    static let maxBytes = MacFileAccess.maximumBytes
    static let maxPageCount = 1000
    static let maxSourceEdge: Double = 16384
    static let targetEdge: Double = 768
    static let maxPixelEdge = 2048
    static let timeoutSeconds: TimeInterval = 10
    static let signature = Data("%PDF-".utf8)
}

struct MacPDFDocument: Decodable, Equatable {
    let name: String
    let mediaType: String
    let data: String

    func validatedBytes(matching file: MacAttachment) -> Data? {
        guard MacFileAccess.isLeafName(name),
              mediaType == "application/pdf",
              file.mediaType == "application/pdf",
              name == file.name,
              !data.isEmpty,
              data.utf8.count <= ((MacPDFBounds.maxBytes + 2) / 3) * 4,
              let bytes = Data(base64Encoded: data),
              !bytes.isEmpty,
              bytes.count <= MacPDFBounds.maxBytes,
              bytes.count == file.size,
              bytes.starts(with: MacPDFBounds.signature) else {
            return nil
        }
        return bytes
    }
}

struct MacPDFRenderSize: Equatable {
    let logicalWidth: Int
    let logicalHeight: Int
    let pixelWidth: Int
    let pixelHeight: Int
}

func macPDFRenderSize(sourceWidth: Double, sourceHeight: Double, backingScale: Double) -> MacPDFRenderSize? {
    guard sourceWidth.isFinite, sourceHeight.isFinite,
          sourceWidth > 0, sourceHeight > 0,
          sourceWidth <= MacPDFBounds.maxSourceEdge,
          sourceHeight <= MacPDFBounds.maxSourceEdge else {
        return nil
    }
    let logicalScale = min(1.0, MacPDFBounds.targetEdge / max(sourceWidth, sourceHeight))
    let logicalWidth = max(1, Int((sourceWidth * logicalScale).rounded()))
    let logicalHeight = max(1, Int((sourceHeight * logicalScale).rounded()))
    let clampedBacking = backingScale.isFinite ? min(max(backingScale, 1.0), 2.0) : 1.0
    let maxPixelScale = Double(MacPDFBounds.maxPixelEdge) / max(Double(logicalWidth), Double(logicalHeight))
    let effectiveBacking = min(clampedBacking, maxPixelScale)
    let pixelWidth = min(MacPDFBounds.maxPixelEdge, max(1, Int((Double(logicalWidth) * effectiveBacking).rounded())))
    let pixelHeight = min(MacPDFBounds.maxPixelEdge, max(1, Int((Double(logicalHeight) * effectiveBacking).rounded())))
    return MacPDFRenderSize(
        logicalWidth: logicalWidth,
        logicalHeight: logicalHeight,
        pixelWidth: pixelWidth,
        pixelHeight: pixelHeight
    )
}

enum MacPDFError: Error, Equatable {
    case invalid
    case encrypted
    case empty
    case pageOutOfBounds
    case dimensionsOutOfBounds
    case cancelled
    case timedOut
    case unreadable

    var userMessage: String {
        switch self {
        case .encrypted:
            return "PDF preview is unavailable for encrypted or password-protected files."
        case .invalid, .empty, .dimensionsOutOfBounds, .unreadable:
            return "PDF preview is unavailable for this file."
        case .pageOutOfBounds, .timedOut:
            return "Could not preview this PDF page."
        case .cancelled:
            return ""
        }
    }
}

struct MacPDFPageBitmap {
    let cgImage: CGImage
    let logicalSize: NSSize
    let pageIndex: Int
    let pageCount: Int
}

final class MacPDFCancelToken {
    private let lock = NSLock()
    private var cancelled = false

    var isCancelled: Bool {
        lock.lock()
        defer { lock.unlock() }
        return cancelled
    }

    func cancel() {
        lock.lock()
        cancelled = true
        lock.unlock()
    }
}

/// Rasterizes one PDF page into an immutable bitmap so untrusted PDFs never
/// run JavaScript or expose interactive annotations or links.
enum MacPDFRasterizer {
    static func render(data: Data, pageIndex: Int, backingScale: Double,
                       cancel: MacPDFCancelToken) -> Result<MacPDFPageBitmap, MacPDFError> {
        autoreleasepool {
            if cancel.isCancelled { return .failure(.cancelled) }
            guard !data.isEmpty, data.count <= MacPDFBounds.maxBytes,
                  data.starts(with: MacPDFBounds.signature) else {
                return .failure(.invalid)
            }
            guard pageIndex >= 0, pageIndex < MacPDFBounds.maxPageCount else {
                return .failure(.pageOutOfBounds)
            }
            guard let document = PDFDocument(data: data) else {
                return .failure(.unreadable)
            }
            if cancel.isCancelled { return .failure(.cancelled) }
            if document.isEncrypted || document.isLocked {
                return .failure(.encrypted)
            }
            let pageCount = document.pageCount
            guard pageCount > 0 else {
                return .failure(.empty)
            }
            guard pageCount <= MacPDFBounds.maxPageCount else {
                return .failure(.dimensionsOutOfBounds)
            }
            guard pageIndex < pageCount,
                  let page = document.page(at: pageIndex),
                  let cgPage = page.pageRef else {
                return .failure(.pageOutOfBounds)
            }
            let box = page.bounds(for: .cropBox)
            let rotated = (page.rotation % 180) != 0
            let sourceWidth = Double(rotated ? box.height : box.width)
            let sourceHeight = Double(rotated ? box.width : box.height)
            guard let size = macPDFRenderSize(sourceWidth: sourceWidth, sourceHeight: sourceHeight,
                                              backingScale: backingScale) else {
                return .failure(.dimensionsOutOfBounds)
            }
            if cancel.isCancelled { return .failure(.cancelled) }
            guard let colorSpace = CGColorSpace(name: CGColorSpace.sRGB),
                  let white = CGColor(colorSpace: colorSpace, components: [1, 1, 1, 1]),
                  let context = CGContext(
                      data: nil,
                      width: size.pixelWidth,
                      height: size.pixelHeight,
                      bitsPerComponent: 8,
                      bytesPerRow: 0,
                      space: colorSpace,
                      bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
                  ) else {
                return .failure(.unreadable)
            }
            context.interpolationQuality = .high
            context.setFillColor(white)
            context.fill(CGRect(x: 0, y: 0, width: size.pixelWidth, height: size.pixelHeight))
            context.saveGState()
            context.scaleBy(x: CGFloat(size.pixelWidth) / CGFloat(sourceWidth),
                            y: CGFloat(size.pixelHeight) / CGFloat(sourceHeight))
            context.concatenate(page.transform(for: .cropBox))
            context.drawPDFPage(cgPage)
            context.restoreGState()
            if cancel.isCancelled { return .failure(.cancelled) }
            guard let cgImage = context.makeImage(),
                  (1...MacPDFBounds.maxPixelEdge).contains(cgImage.width),
                  (1...MacPDFBounds.maxPixelEdge).contains(cgImage.height) else {
                return .failure(.unreadable)
            }
            return .success(MacPDFPageBitmap(
                cgImage: cgImage,
                logicalSize: NSSize(width: size.logicalWidth, height: size.logicalHeight),
                pageIndex: pageIndex,
                pageCount: pageCount
            ))
        }
    }
}

/// Runs one PDF render at a time and retains only the latest waiting request.
final class MacPDFWorker {
    typealias Decode = (Data, Int, Double, MacPDFCancelToken) -> Result<MacPDFPageBitmap, MacPDFError>
    private struct Request {
        let data: Data
        let pageIndex: Int
        let backingScale: Double
        let token: MacPDFCancelToken
        let done: (Result<MacPDFPageBitmap, MacPDFError>) -> Void
    }

    private let queue = DispatchQueue(label: "dev.gofastr.macos.pdf", qos: .userInitiated)
    private let decode: Decode
    private let lock = NSLock()
    private var pending: Request?
    private var isDraining = false
    let timeout: TimeInterval

    init(timeout: TimeInterval = MacPDFBounds.timeoutSeconds, decode: @escaping Decode = MacPDFRasterizer.render) {
        self.timeout = timeout
        self.decode = decode
    }

    var pendingByteCount: Int {
        lock.lock()
        defer { lock.unlock() }
        return pending?.data.count ?? 0
    }

    func render(data: Data, pageIndex: Int, backingScale: Double, cancel: MacPDFCancelToken,
                done: @escaping (Result<MacPDFPageBitmap, MacPDFError>) -> Void) {
        lock.lock()
        defer { lock.unlock() }
        guard !cancel.isCancelled else { return }
        pending?.token.cancel()
        pending = Request(data: data, pageIndex: pageIndex, backingScale: backingScale, token: cancel, done: done)
        guard !isDraining else { return }
        isDraining = true
        // The queue closure owns no payload. Cancellation can empty the
        // waiting slot even when PDFKit keeps the queue occupied.
        queue.async { self.drain() }
    }

    func cancel(_ token: MacPDFCancelToken) {
        lock.lock()
        defer { lock.unlock() }
        token.cancel()
        if pending?.token === token {
            pending = nil
        }
    }

    private func takePending() -> Request? {
        lock.lock()
        defer { lock.unlock() }
        guard let request = pending else {
            isDraining = false
            return nil
        }
        pending = nil
        return request
    }

    private func drain() {
        while let request = takePending() {
            let token = request.token
            let done = request.done
            let result: Result<MacPDFPageBitmap, MacPDFError> = token.isCancelled
                ? .failure(.cancelled)
                : decode(request.data, request.pageIndex, request.backingScale, token)
            DispatchQueue.main.async {
                done(token.isCancelled ? .failure(.cancelled) : result)
            }
        }
    }
}

/// Keeps decoded bytes and a page bitmap in at most one viewer per window.
final class MacPDFCoordinator {
    private weak var activeViewer: MacPDFPreviewView?

    var active: MacPDFPreviewView? { activeViewer }

    func activate(_ viewer: MacPDFPreviewView) {
        let previous = activeViewer
        activeViewer = viewer
        if let previous, previous !== viewer {
            previous.deactivate()
        }
    }

    func deactivate(_ viewer: MacPDFPreviewView) {
        if activeViewer === viewer {
            activeViewer = nil
        }
    }

    func clear() {
        let previous = activeViewer
        activeViewer = nil
        previous?.deactivate()
    }
}

/// Displays an explicit Preview PDF button and, once activated, renders one
/// rasterized PDF page at a time with Previous/Next controls and viewer-scoped
/// keyboard navigation. Activating another viewer, cancelling, or closing
/// releases retained bytes and bitmaps.
final class MacPDFPreviewView: NSView {
    private let worker: MacPDFWorker
    private weak var coordinator: MacPDFCoordinator?
    private var source: (pdf: MacPDFDocument, file: MacAttachment)?
    private var documentData: Data?
    private var activeToken: MacPDFCancelToken?
    private var activeRequestID: UInt64 = 0
    private var timeoutWork: DispatchWorkItem?
    private weak var pendingFocusButton: NSButton?
    private var focusControlsOnLoad = false
    private(set) var currentPageIndex = 0
    private(set) var pageCount = 0
    private(set) var isLoading = false

    private let stack = NSStackView()
    private let previewButton = NSButton(title: "Preview PDF", target: nil, action: nil)
    private let controls = NSStackView()
    private let previousButton = NSButton(title: "Previous page", target: nil, action: nil)
    private let pageLabel = NSTextField(labelWithString: "")
    private let nextButton = NSButton(title: "Next page", target: nil, action: nil)
    private let statusLabel = NSTextField(wrappingLabelWithString: "")
    private let imageView = NSImageView()
    private var imageHeight: NSLayoutConstraint?

    var hasRetainedState: Bool {
        documentData != nil || imageView.image != nil || activeToken != nil || timeoutWork != nil
    }

    init(pdf: MacPDFDocument, matching file: MacAttachment, worker: MacPDFWorker,
         coordinator: MacPDFCoordinator? = nil) {
        self.worker = worker
        self.coordinator = coordinator
        self.source = (pdf, file)
        super.init(frame: .zero)

        previewButton.bezelStyle = .push
        previewButton.target = self
        previewButton.action = #selector(startPreview(_:))
        previewButton.setAccessibilityLabel("Preview PDF")

        previousButton.bezelStyle = .push
        previousButton.target = self
        previousButton.action = #selector(previousPage(_:))
        previousButton.setAccessibilityLabel("Previous page")
        previousButton.isEnabled = false

        pageLabel.font = .preferredFont(forTextStyle: .callout)
        pageLabel.textColor = .secondaryLabelColor
        pageLabel.alignment = .center
        pageLabel.setContentHuggingPriority(.defaultLow, for: .horizontal)

        nextButton.bezelStyle = .push
        nextButton.target = self
        nextButton.action = #selector(nextPage(_:))
        nextButton.setAccessibilityLabel("Next page")
        nextButton.isEnabled = false

        controls.orientation = .horizontal
        controls.alignment = .centerY
        controls.spacing = 8
        controls.addArrangedSubview(previousButton)
        controls.addArrangedSubview(pageLabel)
        controls.addArrangedSubview(nextButton)
        controls.isHidden = true

        statusLabel.font = .preferredFont(forTextStyle: .callout)
        statusLabel.textColor = .secondaryLabelColor
        statusLabel.isHidden = true

        imageView.imageScaling = .scaleProportionallyDown
        imageView.setAccessibilityElement(true)
        imageView.setAccessibilityRole(.image)
        imageView.isHidden = true

        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        stack.addArrangedSubview(previewButton)
        stack.addArrangedSubview(controls)
        stack.addArrangedSubview(statusLabel)
        stack.addArrangedSubview(imageView)
        addSubview(stack)

        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: topAnchor),
            stack.leadingAnchor.constraint(equalTo: leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: trailingAnchor),
            stack.bottomAnchor.constraint(equalTo: bottomAnchor),
            controls.widthAnchor.constraint(equalTo: stack.widthAnchor),
            statusLabel.widthAnchor.constraint(equalTo: stack.widthAnchor),
            imageView.widthAnchor.constraint(equalTo: stack.widthAnchor),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    deinit {
        timeoutWork?.cancel()
        if let activeToken { worker.cancel(activeToken) }
    }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
        if window != nil && newWindow == nil {
            deactivate()
        }
        super.viewWillMove(toWindow: newWindow)
    }

    /// Cancels any in-flight render and clears decoded PDF bytes and bitmaps,
    /// returning the viewer to its un-rendered Preview PDF state.
    func deactivate() {
        activeRequestID &+= 1
        timeoutWork?.cancel()
        timeoutWork = nil
        if let activeToken { worker.cancel(activeToken) }
        activeToken = nil
        pendingFocusButton = nil
        focusControlsOnLoad = false
        isLoading = false
        documentData = nil
        imageView.image = nil
        imageView.setAccessibilityLabel(nil)
        imageView.isHidden = true
        imageHeight?.isActive = false
        imageHeight = nil
        controls.isHidden = true
        previousButton.isEnabled = false
        nextButton.isEnabled = false
        pageLabel.stringValue = ""
        statusLabel.stringValue = ""
        statusLabel.isHidden = true
        currentPageIndex = 0
        pageCount = 0
        previewButton.isHidden = (source == nil)
        previewButton.isEnabled = (source != nil)
        coordinator?.deactivate(self)
    }

    func cancelAndClear() {
        source = nil
        deactivate()
    }

    @objc private func startPreview(_ sender: Any?) {
        guard !isLoading, let source else { return }
        coordinator?.activate(self)
        guard let bytes = source.pdf.validatedBytes(matching: source.file) else {
            coordinator?.deactivate(self)
            previewButton.isHidden = true
            controls.isHidden = true
            imageView.isHidden = true
            statusLabel.stringValue = MacPDFError.invalid.userMessage
            statusLabel.isHidden = false
            return
        }
        documentData = bytes
        let hadButtonFocus = window?.firstResponder === previewButton
        previewButton.isHidden = true
        loadPage(0, focusControlsAfterLoad: hadButtonFocus)
    }

    @objc private func previousPage(_ sender: Any?) {
        guard !isLoading, currentPageIndex > 0 else { return }
        loadPage(currentPageIndex - 1)
    }

    @objc private func nextPage(_ sender: Any?) {
        guard !isLoading, currentPageIndex + 1 < pageCount else { return }
        loadPage(currentPageIndex + 1)
    }

    private var ownsFirstResponder: Bool {
        guard let responder = window?.firstResponder else { return false }
        if let view = responder as? NSView {
            if view.isDescendant(of: self) { return true }
            if let text = view as? NSTextView, text.isFieldEditor,
               let delegate = text.delegate as? NSView {
                return delegate.isDescendant(of: self)
            }
        }
        return false
    }

    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        guard window != nil, !isHiddenOrHasHiddenAncestor, !controls.isHidden, !isLoading,
              ownsFirstResponder else {
            return super.performKeyEquivalent(with: event)
        }
        let modifiers = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
            .subtracting([.numericPad, .function])
        guard modifiers.isEmpty else {
            return super.performKeyEquivalent(with: event)
        }
        if let text = window?.firstResponder as? NSTextView, text.isEditable {
            return super.performKeyEquivalent(with: event)
        }
        switch event.keyCode {
        case 123, 116: // Left Arrow, Page Up
            guard previousButton.isEnabled else { return super.performKeyEquivalent(with: event) }
            loadPage(currentPageIndex - 1)
            return true
        case 124, 121: // Right Arrow, Page Down
            guard nextButton.isEnabled else { return super.performKeyEquivalent(with: event) }
            loadPage(currentPageIndex + 1)
            return true
        default:
            return super.performKeyEquivalent(with: event)
        }
    }

    private func loadPage(_ index: Int, focusControlsAfterLoad: Bool = false) {
        guard let data = documentData, !isLoading else { return }
        if pageCount > 0, !(0..<pageCount).contains(index) { return }
        coordinator?.activate(self)
        timeoutWork?.cancel()
        if let activeToken { worker.cancel(activeToken) }
        isLoading = true
        focusControlsOnLoad = focusControlsAfterLoad
        activeRequestID &+= 1
        let requestID = activeRequestID
        let token = MacPDFCancelToken()
        activeToken = token
        if window?.firstResponder === nextButton {
            pendingFocusButton = nextButton
        } else if window?.firstResponder === previousButton {
            pendingFocusButton = previousButton
        } else {
            pendingFocusButton = nil
        }
        previousButton.isEnabled = false
        nextButton.isEnabled = false
        statusLabel.stringValue = "Loading PDF page…"
        statusLabel.isHidden = false

        let backingScale = Double(window?.backingScaleFactor ?? NSScreen.main?.backingScaleFactor ?? 2.0)
        let deadline = DispatchWorkItem { [weak self] in
            guard let self, self.activeRequestID == requestID, self.isLoading else { return }
            self.worker.cancel(token)
            self.finish(requestID: requestID, result: .failure(.timedOut))
        }
        timeoutWork = deadline
        DispatchQueue.main.asyncAfter(deadline: .now() + worker.timeout, execute: deadline)

        worker.render(data: data, pageIndex: index, backingScale: backingScale, cancel: token) { [weak self] result in
            self?.finish(requestID: requestID, result: result)
        }
    }

    private func finish(requestID: UInt64, result: Result<MacPDFPageBitmap, MacPDFError>) {
        guard requestID == activeRequestID else { return }
        timeoutWork?.cancel()
        timeoutWork = nil
        activeToken = nil
        isLoading = false
        let shouldFocusControls = focusControlsOnLoad
        focusControlsOnLoad = false

        switch result {
        case .success(let rendered):
            let previousFocus = pendingFocusButton ?? (window?.firstResponder as? NSButton)
            pendingFocusButton = nil
            currentPageIndex = rendered.pageIndex
            pageCount = rendered.pageCount
            imageView.image = NSImage(cgImage: rendered.cgImage, size: rendered.logicalSize)
            let displayHeight = min(max(rendered.logicalSize.height, 48), 360)
            if let imageHeight {
                imageHeight.constant = displayHeight
            } else {
                let constraint = imageView.heightAnchor.constraint(equalToConstant: displayHeight)
                constraint.isActive = true
                imageHeight = constraint
            }
            let title = "Page \(currentPageIndex + 1) of \(pageCount)"
            pageLabel.stringValue = title
            imageView.setAccessibilityLabel(title)
            imageView.isHidden = false
            controls.isHidden = false
            statusLabel.stringValue = ""
            statusLabel.isHidden = true
            previousButton.isEnabled = currentPageIndex > 0
            nextButton.isEnabled = currentPageIndex + 1 < pageCount
            if previousFocus === nextButton {
                if nextButton.isEnabled {
                    window?.makeFirstResponder(nextButton)
                } else if previousButton.isEnabled {
                    window?.makeFirstResponder(previousButton)
                }
            } else if previousFocus === previousButton {
                if previousButton.isEnabled {
                    window?.makeFirstResponder(previousButton)
                } else if nextButton.isEnabled {
                    window?.makeFirstResponder(nextButton)
                }
            } else if shouldFocusControls {
                if nextButton.isEnabled {
                    window?.makeFirstResponder(nextButton)
                } else if previousButton.isEnabled {
                    window?.makeFirstResponder(previousButton)
                }
            }
            if window != nil {
                NSAccessibility.post(
                    element: self,
                    notification: .announcementRequested,
                    userInfo: [.announcement: title, .priority: NSAccessibilityPriorityLevel.medium.rawValue]
                )
            }
        case .failure(.cancelled):
            pendingFocusButton = nil
            return
        case .failure(let error):
            pendingFocusButton = nil
            if imageView.image == nil {
                documentData = nil
                controls.isHidden = true
                imageView.isHidden = true
                coordinator?.deactivate(self)
                let allowRetry = (error == .timedOut && source != nil)
                previewButton.isHidden = !allowRetry
                previewButton.isEnabled = allowRetry
                statusLabel.stringValue = error.userMessage
                statusLabel.isHidden = false
            } else {
                previousButton.isEnabled = currentPageIndex > 0
                nextButton.isEnabled = currentPageIndex + 1 < pageCount
                statusLabel.stringValue = error.userMessage
                statusLabel.isHidden = false
            }
        }
    }
}
