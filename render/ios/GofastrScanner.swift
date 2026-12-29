import Foundation

struct MobileScanRequest: Codable {
    let title: String
    let symbologies: [String]?
    var mode: Mode?

    enum Mode: String, Codable { case live, image, photo }

    static func operations(cameraPurpose: String?, cameraPresent: @autoclosure () -> Bool, liveFixture: Bool = false) -> [Mode] {
        let cameraConfigured = cameraPurpose?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false
        return liveFixture || cameraConfigured && cameraPresent() ? [.live, .image] : [.image]
    }

    func selectedMode(in operations: [Mode]) -> Mode? {
        guard let mode else { return operations.first }
        return operations.contains(mode) ? mode : nil
    }

    func accept(_ value: String?, symbology: String) -> MobileScanResult? {
        guard let value, !value.isEmpty, value.utf8.count <= 4096, selected.contains(symbology) else { return nil }
        return MobileScanResult(value: value, symbology: symbology)
    }

    static let names = ["qr", "ean13", "ean8", "upce", "code39", "code93", "code128", "itf14", "pdf417", "aztec", "datamatrix"]
    var selected: [String] { symbologies?.isEmpty == false ? symbologies! : Self.names }

    func validate() throws {
        guard !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, title.utf8.count <= 200,
              !title.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains),
              Set(selected).count == selected.count, selected.allSatisfy(Self.names.contains) else { throw MobileServiceFailure.invalid }
    }
}

struct MobileScanResult: Codable {
    let value: String
    let symbology: String
    var wire: [String: Any] { ["value": value, "symbology": symbology] }
}

struct MobileImageScanState {
    enum Selection { case ignore, cancelled, invalid, load }
    private var task = MobileFileTaskState()

    init() { _ = task.present() }

    mutating func receive(count: Int) -> Selection {
        if count == 0, task.phase == .presented || task.phase == .reading { return .cancelled }
        guard task.receive() else { return .ignore }
        return count == 1 ? .load : .invalid
    }

    mutating func finish() -> Bool { task.report() }
}

#if canImport(Vision)
import Vision
import ImageIO

enum MobileScanImage {
    private static let maximumBytes = 16 * 1024 * 1024
    private static let maximumPixels = 100_000_000
    private static let maximumDimension = 2048
    private static let types: [String: VNBarcodeSymbology] = [
        "qr": .qr, "ean13": .ean13, "ean8": .ean8, "upce": .upce,
        "code39": .code39, "code93": .code93, "code128": .code128,
        "itf14": .itf14, "pdf417": .pdf417, "aztec": .aztec, "datamatrix": .dataMatrix
    ]

    static func read(_ url: URL) throws -> Data {
        guard url.isFileURL else { throw MobileServiceFailure.invalid }
        let file = try url.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey, .fileSizeKey])
        guard file.isRegularFile == true, file.isSymbolicLink != true, let size = file.fileSize,
              size > 0, size <= maximumBytes else { throw MobileServiceFailure.invalid }
        let handle = try FileHandle(forReadingFrom: url)
        defer { try? handle.close() }
        var bytes = Data()
        while bytes.count <= maximumBytes {
            guard let chunk = try handle.read(upToCount: maximumBytes + 1 - bytes.count), !chunk.isEmpty else { break }
            bytes.append(chunk)
        }
        guard !bytes.isEmpty, bytes.count <= maximumBytes else { throw MobileServiceFailure.invalid }
        return bytes
    }

    static func decode(_ bytes: Data, request: MobileScanRequest) throws -> MobileScanResult? {
        let options = [kCGImageSourceShouldCache: false] as CFDictionary
        guard bytes.count <= maximumBytes, let source = CGImageSourceCreateWithData(bytes as CFData, options),
              let metadata = CGImageSourceCopyPropertiesAtIndex(source, 0, options) as? [CFString: Any],
              let width = metadata[kCGImagePropertyPixelWidth] as? Int, let height = metadata[kCGImagePropertyPixelHeight] as? Int,
              width > 0, height > 0, width <= maximumPixels / height else { throw MobileServiceFailure.invalid }
        let thumbnail = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: maximumDimension
        ] as CFDictionary
        guard let image = CGImageSourceCreateThumbnailAtIndex(source, 0, thumbnail),
              image.width <= maximumDimension, image.height <= maximumDimension else { throw MobileServiceFailure.invalid }
        return try detect(image, request: request)
    }

    static func detect(_ image: CGImage, request: MobileScanRequest) throws -> MobileScanResult? {
        let detection = VNDetectBarcodesRequest()
        let supported = try detection.supportedSymbologies()
        let selected = request.selected.compactMap { types[$0] }.filter(supported.contains)
        guard !selected.isEmpty else { return nil }
        detection.symbologies = selected
        try VNImageRequestHandler(cgImage: image).perform([detection])
        for observation in detection.results ?? [] {
            if let name = types.first(where: { $0.value == observation.symbology })?.key,
               let result = request.accept(observation.payloadStringValue, symbology: name) { return result }
        }
        return nil
    }
}
#endif

#if canImport(UIKit)
import UIKit
import AVFoundation
import CoreImage
import PhotosUI
import UniformTypeIdentifiers

final class MobileImageScanner: NSObject, PHPickerViewControllerDelegate {
    private static let queue = DispatchQueue(label: "gofastr.scanner.image", qos: .userInitiated)
    private let request: MobileScanRequest
    private let completion: (MobileServiceResult) -> Void
    private var state = MobileImageScanState()
    private weak var picker: PHPickerViewController?
    private var provider: NSItemProvider?
    private var progress: Progress?
    private let work = Progress(totalUnitCount: 0)
    private var timeout: DispatchWorkItem?

    init(request: MobileScanRequest, completion: @escaping (MobileServiceResult) -> Void) {
        self.request = request
        self.completion = completion
    }

    func makePicker() -> UIViewController {
        var configuration = PHPickerConfiguration()
        configuration.filter = .images
        configuration.selectionLimit = 1
        configuration.preferredAssetRepresentationMode = .current
        let picker = PHPickerViewController(configuration: configuration)
        picker.delegate = self
        picker.title = request.title
        self.picker = picker
        NotificationCenter.default.addObserver(self, selector: #selector(cancel),
                                               name: UIApplication.didEnterBackgroundNotification, object: nil)
        return picker
    }

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        guard self.picker === picker else { return }
        switch state.receive(count: results.count) {
        case .ignore: return
        case .cancelled: cancel(); return
        case .invalid: finish(MobileServiceResult(status: "failed", message: "Select one image to scan.")); return
        case .load: break
        }
        guard let provider = results.first?.itemProvider,
              let type = provider.registeredTypeIdentifiers.first(where: { UTType($0)?.conforms(to: .image) == true }) else {
            finish(MobileServiceResult(status: "failed", message: "The selected item is not a readable image."))
            return
        }
        let timeout = DispatchWorkItem { [weak self] in
            self?.finish(MobileServiceResult(status: "failed", message: "Loading the selected image timed out."))
        }
        self.timeout = timeout
        DispatchQueue.main.asyncAfter(deadline: .now() + 60, execute: timeout)
        let request = self.request
        let work = self.work
        self.provider = provider
        progress = provider.loadFileRepresentation(forTypeIdentifier: type) { [weak self] url, error in
            guard !work.isCancelled else { return }
            // The provider owns this temporary URL and removes it on return.
            let original = Result { () throws -> Data in
                if let error { throw error }
                guard let url, !Thread.isMainThread else { throw MobileServiceFailure.invalid }
                return try MobileScanImage.read(url)
            }
            Self.queue.async {
                guard !work.isCancelled else { return }
                let result: MobileServiceResult
                do {
                    let scan = try autoreleasepool { try MobileScanImage.decode(original.get(), request: request) }
                    if let scan { result = MobileServiceResult(status: "completed", scan: scan) }
                    else { result = MobileServiceResult(status: "failed", message: "No supported code was found in the image.") }
                } catch {
                    let denied = MobileFileAccess.status(for: error) == .denied
                    result = MobileServiceResult(status: denied ? "denied" : "failed",
                                                 message: denied ? "Access to the selected image was denied." : "The selected image could not be scanned.")
                }
                DispatchQueue.main.async { self?.finish(result) }
            }
        }
    }

    @objc func cancel() {
        finish(MobileServiceResult(status: "cancelled"))
    }

    private func finish(_ result: MobileServiceResult) {
        guard Thread.isMainThread else { DispatchQueue.main.async { self.finish(result) }; return }
        guard state.finish() else { return }
        picker?.delegate = nil
        picker = nil
        timeout?.cancel()
        timeout = nil
        work.cancel()
        progress?.cancel()
        progress = nil
        provider = nil
        NotificationCenter.default.removeObserver(self)
        completion(result)
    }

    deinit {
        NotificationCenter.default.removeObserver(self)
        timeout?.cancel()
        work.cancel()
        progress?.cancel()
    }
}

final class MobileScannerController: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
    private let request: MobileScanRequest
    private let completion: (MobileServiceResult) -> Void
    private let session = AVCaptureSession()
    private let queue = DispatchQueue(label: "gofastr.scanner.capture")
    private var preview: AVCaptureVideoPreviewLayer?
    private var settled = false
    private var started = false
    private static let types: [String: AVMetadataObject.ObjectType] = [
        "qr": .qr, "ean13": .ean13, "ean8": .ean8, "upce": .upce,
        "code39": .code39, "code93": .code93, "code128": .code128,
        "itf14": .itf14, "pdf417": .pdf417, "aztec": .aztec, "datamatrix": .dataMatrix
    ]

    static var operations: [MobileScanRequest.Mode] {
        let fixture: Bool
        #if targetEnvironment(simulator)
        fixture = ProcessInfo.processInfo.environment["GOFASTR_SCANNER_FIXTURE"] != nil
        #else
        fixture = false
        #endif
        return MobileScanRequest.operations(
            cameraPurpose: Bundle.main.object(forInfoDictionaryKey: "NSCameraUsageDescription") as? String,
            cameraPresent: AVCaptureDevice.default(for: .video) != nil, liveFixture: fixture
        )
    }

    init(request: MobileScanRequest, completion: @escaping (MobileServiceResult) -> Void) {
        self.request = request
        self.completion = completion
        super.init(nibName: nil, bundle: nil)
        title = request.title
        isModalInPresentation = true
    }
    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        view.accessibilityIdentifier = "gofastr.scanner.sheet"
        navigationItem.leftBarButtonItem = UIBarButtonItem(title: "Cancel", style: .plain, target: self, action: #selector(cancel))
        navigationItem.leftBarButtonItem?.accessibilityIdentifier = "gofastr.scanner.cancel"
        NotificationCenter.default.addObserver(self, selector: #selector(cancel), name: UIApplication.didEnterBackgroundNotification, object: nil)
        NotificationCenter.default.addObserver(self, selector: #selector(cancel), name: AVCaptureSession.wasInterruptedNotification, object: session)
        NotificationCenter.default.addObserver(self, selector: #selector(captureFailed), name: AVCaptureSession.runtimeErrorNotification, object: session)
        #if targetEnvironment(simulator)
        if ProcessInfo.processInfo.environment["GOFASTR_SCANNER_FIXTURE"] != nil {
            let button = UIButton(type: .system)
            button.setTitle("Scan test code", for: .normal)
            button.accessibilityIdentifier = "gofastr.scanner.test"
            button.addTarget(self, action: #selector(scanFixture), for: .touchUpInside)
            button.translatesAutoresizingMaskIntoConstraints = false
            view.addSubview(button)
            NSLayoutConstraint.activate([button.centerXAnchor.constraint(equalTo: view.centerXAnchor), button.centerYAnchor.constraint(equalTo: view.centerYAnchor)])
            return
        }
        #endif
        let layer = AVCaptureVideoPreviewLayer(session: session)
        layer.videoGravity = .resizeAspectFill
        view.layer.insertSublayer(layer, at: 0)
        preview = layer
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        preview?.frame = view.bounds
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        guard !started else { return }
        started = true
        #if targetEnvironment(simulator)
        if ProcessInfo.processInfo.environment["GOFASTR_SCANNER_FIXTURE"] != nil { return }
        #endif
        guard Self.operations.contains(.live) else { finish(MobileServiceResult(status: "unsupported")); return }
        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized: startCapture()
        case .notDetermined:
            AVCaptureDevice.requestAccess(for: .video) { [weak self] granted in
                DispatchQueue.main.async {
                    guard let self, !self.settled else { return }
                    if granted { self.startCapture() } else { self.finish(MobileServiceResult(status: "denied")) }
                }
            }
        default: finish(MobileServiceResult(status: "denied"))
        }
    }

    private func startCapture() {
        let selected = request.selected.compactMap { Self.types[$0] }
        queue.async { [self] in
            do {
                guard let device = AVCaptureDevice.default(for: .video) else {
                    DispatchQueue.main.async { self.finish(MobileServiceResult(status: "unsupported")) }; return
                }
                let input = try AVCaptureDeviceInput(device: device)
                let output = AVCaptureMetadataOutput()
                session.beginConfiguration()
                guard session.canAddInput(input), session.canAddOutput(output) else {
                    session.commitConfiguration()
                    DispatchQueue.main.async { self.finish(MobileServiceResult(status: "unsupported")) }; return
                }
                session.addInput(input)
                session.addOutput(output)
                output.setMetadataObjectsDelegate(self, queue: .main)
                let supported = selected.filter(output.availableMetadataObjectTypes.contains)
                guard !supported.isEmpty else {
                    session.commitConfiguration()
                    DispatchQueue.main.async { self.finish(MobileServiceResult(status: "unsupported")) }; return
                }
                output.metadataObjectTypes = supported
                session.commitConfiguration()
                session.startRunning()
            } catch {
                DispatchQueue.main.async { self.finish(MobileServiceResult(status: "failed")) }
            }
        }
    }

    func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput metadataObjects: [AVMetadataObject], from connection: AVCaptureConnection) {
        for case let code as AVMetadataMachineReadableCodeObject in metadataObjects {
            if let value = code.stringValue, let name = Self.types.first(where: { $0.value == code.type })?.key {
                accept(value, symbology: name)
                if settled { return }
            }
        }
    }

    private func accept(_ value: String, symbology: String) {
        guard let result = request.accept(value, symbology: symbology) else { return }
        finish(MobileServiceResult(status: "completed", scan: result))
    }

    @objc func cancel() { finish(MobileServiceResult(status: "cancelled")) }
    @objc private func captureFailed() { finish(MobileServiceResult(status: "failed")) }

    private func finish(_ result: MobileServiceResult) {
        guard Thread.isMainThread else { DispatchQueue.main.async { self.finish(result) }; return }
        guard !settled else { return }
        settled = true
        NotificationCenter.default.removeObserver(self)
        queue.async { [self] in
            if session.isRunning { session.stopRunning() }
            DispatchQueue.main.async { self.completion(result) }
        }
    }

    #if targetEnvironment(simulator)
    private func decodeFixture(_ image: CGImage, context: CIContext) -> MobileScanResult? {
        if let result = try? MobileScanImage.detect(image, request: request) {
            NSLog("Scanner fixture decoded with Vision")
            return result
        }
        // Vision can be unavailable in a hosted simulator. Decode the same
        // pixels using Core Image and keep the request's symbology checks.
        guard let detector = CIDetector(ofType: CIDetectorTypeQRCode, context: context,
                                        options: [CIDetectorAccuracy: CIDetectorAccuracyHigh]) else { return nil }
        for case let code as CIQRCodeFeature in detector.features(in: CIImage(cgImage: image)) {
            if let result = request.accept(code.messageString, symbology: "qr") {
                NSLog("Scanner fixture decoded with Core Image")
                return result
            }
        }
        return nil
    }

    @objc private func scanFixture() {
        guard let text = ProcessInfo.processInfo.environment["GOFASTR_SCANNER_FIXTURE"] else { return }
        queue.async { [self] in
            do {
                guard let generator = CIFilter(name: "CIQRCodeGenerator") else { throw MobileServiceFailure.invalid }
                generator.setValue(Data(text.utf8), forKey: "inputMessage")
                guard let code = generator.outputImage else { throw MobileServiceFailure.invalid }
                let background = CIImage(color: .white).cropped(to: code.extent.insetBy(dx: -4, dy: -4))
                let image = code.composited(over: background).transformed(by: CGAffineTransform(scaleX: 10, y: 10))
                let context = CIContext(options: [.useSoftwareRenderer: true])
                guard let rendered = context.createCGImage(image, from: image.extent) else {
                    NSLog("Scanner fixture could not render QR image")
                    throw MobileServiceFailure.invalid
                }
                guard let result = decodeFixture(rendered, context: context) else {
                    NSLog("Scanner fixture produced no acceptable barcode")
                    throw MobileServiceFailure.invalid
                }
                DispatchQueue.main.async { self.finish(MobileServiceResult(status: "completed", scan: result)) }
            } catch {
                NSLog("Scanner fixture failed (%@, %ld)", (error as NSError).domain, (error as NSError).code)
                DispatchQueue.main.async { self.finish(MobileServiceResult(status: "failed")) }
            }
        }
    }
    #endif

    deinit { NotificationCenter.default.removeObserver(self) }
}
#endif
