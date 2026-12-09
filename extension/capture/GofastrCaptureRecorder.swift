import AVFoundation
import CoreLocation
import UIKit

struct IOSCaptureOrientation {
    let angle: CGFloat
    let videoOrientation: AVCaptureVideoOrientation

    init(_ interface: UIInterfaceOrientation) {
        switch interface {
        case .landscapeLeft: angle = 180; videoOrientation = .landscapeLeft
        case .landscapeRight: angle = 0; videoOrientation = .landscapeRight
        case .portraitUpsideDown: angle = 270; videoOrientation = .portraitUpsideDown
        default: angle = 90; videoOrientation = .portrait
        }
    }

    @discardableResult
    func apply(to connection: AVCaptureConnection, mirrored: Bool) -> Bool {
        if connection.isVideoMirroringSupported {
            connection.automaticallyAdjustsVideoMirroring = false
            connection.isVideoMirrored = mirrored
        }
        if #available(iOS 17.0, *) {
            guard connection.isVideoRotationAngleSupported(angle) else { return false }
            connection.videoRotationAngle = angle
        } else {
            guard connection.isVideoOrientationSupported else { return false }
            connection.videoOrientation = videoOrientation
        }
        return true
    }
}

// Core Location can deliver bursts and cached fixes. Keep just the latest
// fix, and read it at most once per worker heartbeat.
final class IOSCaptureLocation {
    private let lock = NSLock()
    private var latest: CLLocation?

    func offer(_ fix: CLLocation) {
        lock.lock()
        latest = fix
        lock.unlock()
    }

    func take() -> CLLocation? {
        lock.lock()
        defer { lock.unlock() }
        let fix = latest
        latest = nil
        return fix
    }
}

final class IOSCaptureRecorder: NSObject, AVCaptureVideoDataOutputSampleBufferDelegate, AVCaptureAudioDataOutputSampleBufferDelegate {
    static let queue = DispatchQueue(label: "gofastr.capture.ios", qos: .userInitiated)
    let captureSession = AVCaptureSession()
    let orientation: IOSCaptureOrientation
    let front: Bool

    private let request: IOSCaptureRequest.Run
    private let device: AVCaptureDevice
    private let wantsAudio, location: Bool
    private let locationSlot: IOSCaptureLocation
    private let bridge: IOSCaptureBridge
    private let videoOutput = AVCaptureVideoDataOutput()
    private let audioOutput = AVCaptureAudioDataOutput()
    private let hostClock = CMClockGetHostTimeClock()
    private let dates = ISO8601DateFormatter()

    // These properties belong to the serial recorder queue.
    private var notices: [NSObjectProtocol] = []
    private var timer: DispatchSourceTimer?
    private var writer: AVAssetWriter?
    private var video, audio: AVAssetWriterInput?
    private var file: URL?
    private var end: ((IOSCaptureEnd) -> Void)?
    private var complete: (() -> Void)?
    private var stopOutcome: IOSCaptureEnd?
    private var terminalRequested = false
    private var finalized = false
    private var reportedStart = false
    private var firstPTS: CMTime?
    private var startClock: Int64 = 0
    private var endClock: Int64 = 0
    private var frames: Int64 = 0
    private var readyAt: TimeInterval = 0
    private var lastFrameAt: TimeInterval = 0

    init(request: IOSCaptureRequest.Run, device: AVCaptureDevice, orientation: IOSCaptureOrientation, audio: Bool, location: Bool,
         locationSlot: IOSCaptureLocation, bridge: IOSCaptureBridge) {
        self.request = request
        self.device = device
        self.orientation = orientation
        front = request.config.camera == .front
        wantsAudio = audio
        self.location = location
        self.locationSlot = locationSlot
        self.bridge = bridge
        super.init()
        dates.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    }

    func begin(ready: @escaping () -> Void, end: @escaping (IOSCaptureEnd) -> Void, complete: @escaping () -> Void) {
        Self.queue.async { [self] in
            self.end = end
            self.complete = complete
            guard self.bridge.pending(self.request.id) else { self.requestEnd(.requested); return }
            do {
                try self.configure()
            } catch {
                self.requestEnd(.failure("unsupported", "The selected camera cannot record at this size and frame rate."))
                return
            }
            self.observeCapture()
            self.captureSession.startRunning()
            guard self.captureSession.isRunning else { self.requestEnd(.camera); return }
            self.readyAt = ProcessInfo.processInfo.systemUptime
            self.lastFrameAt = self.readyAt
            let timer = DispatchSource.makeTimerSource(queue: Self.queue)
            timer.schedule(deadline: .now() + IOSCaptureLimits.locationInterval, repeating: IOSCaptureLimits.locationInterval)
            timer.setEventHandler { [weak self] in self?.heartbeat() }
            self.timer = timer
            timer.resume()
            DispatchQueue.main.async(execute: ready)
        }
    }

    private func configure() throws {
        let config = request.config
        let targetRate = min(config.frameRate, 30)
        let format = device.formats.filter { format in
            let size = CMVideoFormatDescriptionGetDimensions(format.formatDescription)
            return size.width >= 160 && size.height >= 120 && size.width <= min(config.width, 1920) &&
                size.height <= min(config.height, 1080) && size.width.isMultiple(of: 2) && size.height.isMultiple(of: 2) &&
                format.videoSupportedFrameRateRanges.contains {
                    $0.minFrameRate <= Double(targetRate) && Double(targetRate) <= $0.maxFrameRate
                }
        }.max { lhs, rhs in
            let a = CMVideoFormatDescriptionGetDimensions(lhs.formatDescription)
            let b = CMVideoFormatDescriptionGetDimensions(rhs.formatDescription)
            return a.width * a.height < b.width * b.height
        }
        guard let format else { throw Failure.configuration }

        captureSession.beginConfiguration()
        defer { captureSession.commitConfiguration() }
        captureSession.automaticallyConfiguresApplicationAudioSession = wantsAudio
        let input = try AVCaptureDeviceInput(device: device)
        guard captureSession.canAddInput(input) else { throw Failure.configuration }
        captureSession.addInput(input)
        try device.lockForConfiguration()
        device.activeFormat = format
        let interval = CMTime(value: 1, timescale: Int32(targetRate))
        device.activeVideoMinFrameDuration = interval
        device.activeVideoMaxFrameDuration = interval
        device.unlockForConfiguration()

        videoOutput.alwaysDiscardsLateVideoFrames = true
        guard captureSession.canAddOutput(videoOutput) else { throw Failure.configuration }
        captureSession.addOutput(videoOutput)
        let formats = videoOutput.availableVideoPixelFormatTypes
        let yuv = kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange
        if formats.contains(yuv) { videoOutput.videoSettings = [kCVPixelBufferPixelFormatTypeKey as String: yuv] }
        guard let connection = videoOutput.connection(with: .video),
              orientation.apply(to: connection, mirrored: false) else { throw Failure.configuration }
        videoOutput.setSampleBufferDelegate(self, queue: Self.queue)

        if wantsAudio, let microphone = AVCaptureDevice.default(for: .audio),
           let input = try? AVCaptureDeviceInput(device: microphone), captureSession.canAddInput(input) {
            captureSession.addInput(input)
            if captureSession.canAddOutput(audioOutput) {
                captureSession.addOutput(audioOutput)
                audioOutput.setSampleBufferDelegate(self, queue: Self.queue)
            } else {
                captureSession.removeInput(input)
            }
        }
    }

    private func observeCapture() {
        for name in [AVCaptureSession.wasInterruptedNotification, AVCaptureSession.runtimeErrorNotification] {
            notices.append(NotificationCenter.default.addObserver(forName: name, object: captureSession, queue: nil) { [weak self] note in
                let outcome = note.name == AVCaptureSession.wasInterruptedNotification ? IOSCaptureEnd.interrupted : .camera
                Self.queue.async { self?.requestEnd(outcome) }
            })
        }
    }

    func captureOutput(_ output: AVCaptureOutput, didOutput sample: CMSampleBuffer, from connection: AVCaptureConnection) {
        guard !terminalRequested, stopOutcome == nil, CMSampleBufferDataIsReady(sample) else { return }
        let pts = CMSampleBufferGetPresentationTimeStamp(sample)
        guard pts.isNumeric else { return }
        if output === audioOutput {
            if let audio, let firstPTS, pts >= firstPTS, audio.isReadyForMoreMediaData, !audio.append(sample) {
                requestEnd(.storage)
            }
            return
        }
        if firstPTS == nil {
            guard bridge.pending(request.id) else { requestEnd(.requested); return }
            do {
                try startWriter(sample, at: pts)
            } catch {
                requestEnd((error as? Failure) == .stopped ? .requested : .storage)
                return
            }
        }
        guard let video, let writer else { return }
        guard writer.status == .writing else { requestEnd(.storage); return }
        guard video.isReadyForMoreMediaData else { return }
        guard video.append(sample) else { requestEnd(.storage); return }
        frames += 1
        lastFrameAt = ProcessInfo.processInfo.systemUptime
        endClock = max(endClock, nanoseconds(hostTime(for: pts)))
    }

    private func startWriter(_ sample: CMSampleBuffer, at pts: CMTime) throws {
        guard let format = CMSampleBufferGetFormatDescription(sample) else { throw Failure.configuration }
        let size = CMVideoFormatDescriptionGetDimensions(format)
        let canWriteAudio = audioOutput.connection(with: .audio)?.isActive == true
        let settings = canWriteAudio ? audioOutput.recommendedAudioSettingsForAssetWriter(writingTo: .mp4) : nil
        let host = CMClockGetTime(hostClock)
        startClock = nanoseconds(hostTime(for: pts))
        endClock = startClock
        let stop = bridge.send(request.id, "started", [
            "width": size.width, "height": size.height, "rotation": 0,
            "audio": settings != nil, "location": location, "motion": false, "acceleration": false,
            "clock": nanoseconds(host), "wall": dates.string(from: Date())
        ])
        reportedStart = true
        guard !stop else { throw Failure.stopped }
        guard let path = bridge.path(request.id), !path.isEmpty else {
            throw bridge.send(request.id, "heartbeat") ? Failure.stopped : Failure.storage
        }
        let url = URL(fileURLWithPath: path)
        let writer = try AVAssetWriter(outputURL: url, fileType: .mp4)
        file = url
        self.writer = writer
        let video = AVAssetWriterInput(mediaType: .video, outputSettings: [
            AVVideoCodecKey: AVVideoCodecType.h264, AVVideoWidthKey: Int(size.width), AVVideoHeightKey: Int(size.height),
            AVVideoCompressionPropertiesKey: [AVVideoAverageBitRateKey: min(request.config.bitrate, 8_000_000)]
        ], sourceFormatHint: format)
        video.expectsMediaDataInRealTime = true
        guard writer.canAdd(video) else { throw Failure.storage }
        writer.add(video)
        self.video = video
        if let settings {
            let audio = AVAssetWriterInput(mediaType: .audio, outputSettings: settings)
            audio.expectsMediaDataInRealTime = true
            guard writer.canAdd(audio) else { throw Failure.storage }
            writer.add(audio)
            self.audio = audio
        }
        guard writer.startWriting() else { throw Failure.storage }
        writer.startSession(atSourceTime: pts)
        firstPTS = pts
    }

    private func hostTime(for pts: CMTime) -> CMTime {
        // Sample timestamps share the session's clock. Synchronize it with
        // the host clock used for the wall-time anchor and Core Location.
        if #available(iOS 15.4, *), let clock = captureSession.synchronizationClock {
            let converted = CMSyncConvertTime(pts, from: clock, to: hostClock)
            if converted.isNumeric { return converted }
        }
        return CMClockGetTime(hostClock)
    }

    private func nanoseconds(_ time: CMTime) -> Int64 {
        CMTimeConvertScale(time, timescale: 1_000_000_000, method: .roundTowardZero).value
    }

    private func heartbeat() {
        guard !terminalRequested, stopOutcome == nil else { return }
        let now = ProcessInfo.processInfo.systemUptime
        if now - lastFrameAt >= IOSCaptureLimits.startupTimeout {
            requestEnd(.camera)
            return
        }
        if !reportedStart {
            if !bridge.pending(request.id) { requestEnd(.requested) }
            return
        }
        let bytes = fileSize()
        if bridge.send(request.id, "heartbeat", ["frames": frames, "bytes": bytes]) {
            requestEnd(.requested)
        } else if IOSCaptureLimits.reached(elapsed: now - readyAt, written: bytes) {
            requestEnd(.limit)
        } else if location, let fix = locationSlot.take() {
            reportLocation(fix)
        }
    }

    private func reportLocation(_ fix: CLLocation) {
        let age = Date().timeIntervalSince(fix.timestamp)
        guard (0...5).contains(age), fix.horizontalAccuracy >= 0,
              CLLocationCoordinate2DIsValid(fix.coordinate) else { return }
        let clock = nanoseconds(CMClockGetTime(hostClock)) - Int64(age * 1_000_000_000)
        guard clock >= startClock else { return }
        var report: [String: Any] = [
            "clock": clock, "time": dates.string(from: fix.timestamp), "provider": "corelocation",
            "latitude": fix.coordinate.latitude, "longitude": fix.coordinate.longitude, "accuracy": fix.horizontalAccuracy
        ]
        if #available(iOS 15.0, *), fix.verticalAccuracy >= 0 {
            report["altitude"] = fix.ellipsoidalAltitude
            report["verticalAccuracy"] = fix.verticalAccuracy
        }
        if fix.speed >= 0 { report["speed"] = fix.speed }
        if fix.course >= 0 { report["bearing"] = fix.course }
        if bridge.send(request.id, "location", report) { requestEnd(.requested) }
    }

    private func fileSize() -> Int64 {
        guard let file, let attributes = try? FileManager.default.attributesOfItem(atPath: file.path),
              let bytes = attributes[.size] as? NSNumber else { return 0 }
        return bytes.int64Value
    }

    private func requestEnd(_ outcome: IOSCaptureEnd) {
        guard !terminalRequested, stopOutcome == nil else { return }
        terminalRequested = true
        if let end { DispatchQueue.main.async { end(outcome) } }
    }

    func stop(_ outcome: IOSCaptureEnd) {
        Self.queue.async { [self] in
            guard self.stopOutcome == nil else { return }
            self.stopOutcome = outcome
            self.timer?.cancel()
            self.timer = nil
            self.notices.forEach(NotificationCenter.default.removeObserver)
            self.notices.removeAll()
            self.videoOutput.setSampleBufferDelegate(nil, queue: nil)
            self.audioOutput.setSampleBufferDelegate(nil, queue: nil)
            if self.captureSession.isRunning { self.captureSession.stopRunning() }
            guard let writer = self.writer, writer.status == .writing, self.frames > 0 else {
                self.finalize(keep: false, outcome: outcome)
                return
            }
            self.video?.markAsFinished()
            self.audio?.markAsFinished()
            writer.finishWriting { [weak self] in
                Self.queue.async {
                    guard let self else { return }
                    let bytes = self.fileSize()
                    let keep = self.writer?.status == .completed && bytes > 0 && bytes <= IOSCaptureLimits.bytes
                    self.finalize(keep: keep, outcome: keep ? outcome : .storage)
                }
            }
            Self.queue.asyncAfter(deadline: .now() + IOSCaptureLimits.finishTimeout) { [weak self] in
                self?.finalize(keep: false, outcome: .storage)
            }
        }
    }

    func expire() {
        Self.queue.async { self.finalize(keep: false, outcome: .storage) }
    }

    private func finalize(keep: Bool, outcome: IOSCaptureEnd) {
        guard !finalized, stopOutcome != nil else { return }
        finalized = true
        if !keep {
            if writer?.status == .writing { writer?.cancelWriting() }
            if let file { try? FileManager.default.removeItem(at: file) }
        }
        if reportedStart {
            bridge.send(request.id, "heartbeat", ["frames": frames, "bytes": keep ? fileSize() : 0])
            bridge.send(request.id, "segment", ["index": 1, "start": startClock, "end": endClock, "failed": !keep, "final": true])
        }
        writer = nil
        video = nil
        audio = nil
        bridge.send(request.id, outcome.event, outcome.fields)
        if let complete { DispatchQueue.main.async(execute: complete) }
        complete = nil
        end = nil
    }

    private enum Failure: Error { case configuration, stopped, storage }
}
