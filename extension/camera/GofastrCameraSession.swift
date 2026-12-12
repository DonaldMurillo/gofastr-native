import AVFoundation
import ImageIO
import UIKit
import UniformTypeIdentifiers

struct IOSCameraReading {
    let limits: IOSCameraLimits
    let zoom, bias: Double
    let torch, focus, exposure: String

    var summary: String {
        String(format: "%.1f×", zoom) + " · Torch " + torch + " · " + focus + " · " + exposure
    }
}

// A run owns one lens. Serialize replacement opens behind the previous stop,
// including cleanup when the renderer has already released the old view.
final class IOSCameraSession {
    private static let queue = DispatchQueue(label: "gofastr.camera.session", qos: .userInitiated)
    private lazy var session = AVCaptureSession()
    private lazy var output = AVCapturePhotoOutput()
    private var device: AVCaptureDevice?
    private var shot: IOSCameraShot?
    private let lock = NSLock()
    private var cancelled = false
    private var active: Bool {
        guard AVCaptureDevice.authorizationStatus(for: .video) == .authorized else { return false }
        lock.lock()
        defer { lock.unlock() }
        return !cancelled
    }

    func prepare(_ camera: AVCaptureDevice, ready: @escaping (AVCaptureSession?) -> Void) {
        Self.queue.async { [self] in
            guard active, let input = try? AVCaptureDeviceInput(device: camera),
                  session.canAddInput(input) else {
                DispatchQueue.main.async { ready(nil) }
                return
            }
            device = camera
            session.addInput(input)
            if session.canSetSessionPreset(.photo) { session.sessionPreset = .photo }
            if session.canAddOutput(output) { session.addOutput(output) }
            let prepared = session
            DispatchQueue.main.async { ready(prepared) }
        }
    }

    func apply(_ config: IOSCameraConfig, point: CGPoint?, start: Bool, refocus: Bool,
               completion: @escaping (IOSCameraReading?, Bool) -> Void) {
        Self.queue.async { [self] in
            guard active, let device else {
                DispatchQueue.main.async { completion(nil, false) }
                return
            }
            if start { session.startRunning() }
            guard active, session.isRunning,
                  let reading = try? configure(device, config, point: point, refocus: refocus) else {
                DispatchQueue.main.async { completion(nil, false) }
                return
            }
            let photos = output.connection(with: .video)?.isActive == true && output.availablePhotoCodecTypes.contains(.jpeg)
            DispatchQueue.main.async { completion(reading, photos) }
        }
    }

    private func configure(_ camera: AVCaptureDevice, _ config: IOSCameraConfig,
                           point: CGPoint?, refocus: Bool) throws -> IOSCameraReading {
        try camera.lockForConfiguration()
        defer { camera.unlockForConfiguration() }
        let torch = camera.hasTorch && camera.isTorchAvailable
        let supportsPoint = camera.isFocusPointOfInterestSupported && camera.isFocusModeSupported(.autoFocus)
        let limits = IOSCameraLimits(
            minZoom: Double(camera.minAvailableVideoZoomFactor), maxZoom: Double(camera.maxAvailableVideoZoomFactor),
            minEV: Double(camera.minExposureTargetBias), maxEV: Double(camera.maxExposureTargetBias),
            torch: torch && camera.isTorchModeSupported(.on) && camera.isTorchModeSupported(.off), point: supportsPoint)
        if let zoom = limits.zoomFactor(config.zoom) { camera.videoZoomFactor = CGFloat(zoom) }
        let mode: AVCaptureDevice.TorchMode = config.torch == .auto ? .auto : (config.torch == .on ? .on : .off)
        if torch {
            if camera.isTorchModeSupported(mode) { camera.torchMode = mode }
            else if camera.isTorchModeSupported(.off) { camera.torchMode = .off }
        }
        let torchText = torch && camera.isTorchModeSupported(mode) ? config.torch.rawValue : "unavailable"

        var focus = "Fixed focus"
        if config.focus.mode == .locked && camera.isFocusModeSupported(.locked) {
            if refocus { camera.focusMode = .locked }
            focus = "Focus locked"
        } else if config.focus.mode == .point, let point, supportsPoint {
            if refocus {
                camera.focusPointOfInterest = point
                camera.focusMode = .autoFocus
            }
            focus = "Focus point"
        } else if camera.isFocusModeSupported(.continuousAutoFocus) || camera.isFocusModeSupported(.autoFocus) {
            if refocus {
                if camera.isFocusPointOfInterestSupported { camera.focusPointOfInterest = CGPoint(x: 0.5, y: 0.5) }
                camera.focusMode = camera.isFocusModeSupported(.continuousAutoFocus) ? .continuousAutoFocus : .autoFocus
            }
            focus = "Focus auto"
        }

        let locked = config.exposure.mode == .locked && camera.isExposureModeSupported(.locked)
        if locked { camera.exposureMode = .locked }
        else if camera.isExposureModeSupported(.continuousAutoExposure) { camera.exposureMode = .continuousAutoExposure }
        else if camera.isExposureModeSupported(.autoExpose) { camera.exposureMode = .autoExpose }
        var exposure = "EV unavailable"
        let bias = limits.bias(config.exposure.compensationEV) ?? 0
        if let range = limits.exposure, range.lowerBound < range.upperBound {
            camera.setExposureTargetBias(Float(bias), completionHandler: nil)
            exposure = String(format: "EV %+.1f", bias)
        }
        return IOSCameraReading(limits: limits, zoom: Double(camera.videoZoomFactor), bias: bias,
                                torch: torchText, focus: focus, exposure: exposure + (locked ? " locked" : ""))
    }

    func capture(orientation: AVCaptureVideoOrientation, completion: @escaping (IOSCameraStill?) -> Void) {
        Self.queue.async { [self] in
            guard active, session.isRunning, shot == nil, let device, let connection = output.connection(with: .video),
                  connection.isActive, output.availablePhotoCodecTypes.contains(.jpeg) else {
                DispatchQueue.main.async { completion(nil) }
                return
            }
            if connection.isVideoOrientationSupported { connection.videoOrientation = orientation }
            let delegate = IOSCameraShot { [weak self] bytes in
                Self.queue.async { [weak self] in
                    guard let self, self.shot != nil else { return }
                    self.shot = nil
                    let still = self.active ? bytes.flatMap(IOSCameraStill.encode) : nil
                    DispatchQueue.main.async { completion(still) }
                }
            }
            shot = delegate
            let settings = AVCapturePhotoSettings(format: [AVVideoCodecKey: AVVideoCodecType.jpeg])
            // Balanced capture can override locked ISO and exposure duration in low light.
            if IOSCameraPhotoPriority(exposureLocked: device.exposureMode == .locked) == .speed {
                settings.photoQualityPrioritization = .speed
            }
            output.capturePhoto(with: settings, delegate: delegate)
        }
    }

    func stop() {
        lock.lock()
        cancelled = true
        lock.unlock()
        Self.queue.async { [self] in
            if let device, device.hasTorch, device.isTorchAvailable, device.isTorchModeSupported(.off),
               (try? device.lockForConfiguration()) != nil {
                device.torchMode = .off
                device.unlockForConfiguration()
            }
            session.stopRunning()
            for input in session.inputs { session.removeInput(input) }
            for output in session.outputs { session.removeOutput(output) }
            shot = nil
            device = nil
        }
    }
}

// Wait for final capture settlement. Processing can succeed before a later error.
private final class IOSCameraShot: NSObject, AVCapturePhotoCaptureDelegate {
    let finish: (Data?) -> Void
    private var data: Data?

    init(finish: @escaping (Data?) -> Void) { self.finish = finish }

    func photoOutput(_ output: AVCapturePhotoOutput, didFinishProcessingPhoto photo: AVCapturePhoto, error: Error?) {
        if error == nil { data = photo.fileDataRepresentation() }
    }

    func photoOutput(_ output: AVCapturePhotoOutput, didFinishCaptureFor resolvedSettings: AVCaptureResolvedPhotoSettings,
                     error: Error?) {
        finish(error == nil ? data : nil)
    }
}

fileprivate extension IOSCameraStill {
    // Re-encode only the oriented raster so the review omits source metadata.
    static func encode(_ bytes: Data) -> IOSCameraStill? {
        guard !bytes.isEmpty, bytes.count <= 20 * 1024 * 1024,
              let source = CGImageSourceCreateWithData(bytes as CFData, nil),
              CGImageSourceGetStatusAtIndex(source, 0) == .statusComplete,
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceThumbnailMaxPixelSize: 2048,
                kCGImageSourceShouldCacheImmediately: true
              ] as CFDictionary) else { return nil }
        for quality in [0.85, 0.6, 0.35] {
            let buffer = NSMutableData()
            guard let destination = CGImageDestinationCreateWithData(buffer, UTType.jpeg.identifier as CFString, 1, nil) else { return nil }
            CGImageDestinationAddImage(destination, image, [kCGImageDestinationLossyCompressionQuality: quality] as CFDictionary)
            guard CGImageDestinationFinalize(destination) else { return nil }
            if let still = IOSCameraStill(jpeg: buffer as Data) { return still }
        }
        return nil
    }
}
