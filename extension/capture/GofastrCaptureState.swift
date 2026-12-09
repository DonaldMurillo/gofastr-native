import Foundation

struct IOSCaptureRequest: Decodable {
    enum Camera: String, Decodable { case back, front }

    struct Run: Decodable {
        struct Config: Decodable {
            let camera: Camera
            let width, height, frameRate, bitrate: Int
            let record, stream, audio, location: Bool?
            let segment: Int64?
            let impact: Double?

            var canRecord: Bool {
                record == true && stream != true && (segment ?? 0) == 0 && (impact ?? 0) == 0 &&
                    (160...3840).contains(width) && (120...2160).contains(height) &&
                    (1...60).contains(frameRate) && (100_000...50_000_000).contains(bitrate)
            }
        }

        let id: String
        let config: Config

        var validID: Bool {
            id.utf8.count == 32 && id.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
        }
    }

    let preview: Bool?
    let session: Run?
}

struct IOSCaptureCapabilities {
    let back, front, audio, location: Bool

    func hasCamera(_ camera: IOSCaptureRequest.Camera) -> Bool {
        camera == .back ? back : front
    }

    var operations: [String] {
        guard back || front else { return [] }
        var modes = ["record"]
        if back { modes.append("back-camera") }
        if front { modes.append("front-camera") }
        if audio { modes.append("audio") }
        if location { modes.append("location") }
        return modes
    }
}

struct IOSCaptureLifetime {
    private(set) var phase = Phase.authorizing

    enum Phase {
        case authorizing, recording, finishing, finished
    }

    mutating func begin(sceneActive: Bool, pending: Bool) -> Bool {
        guard phase == .authorizing, sceneActive, pending else { return false }
        phase = .recording
        return true
    }

    mutating func stop() -> Bool {
        guard phase == .authorizing || phase == .recording else { return false }
        phase = .finishing
        return true
    }

    mutating func settle() -> Bool {
        guard phase == .finishing else { return false }
        phase = .finished
        return true
    }
}

enum IOSCaptureLimits {
    static let duration: TimeInterval = 10 * 60
    static let bytes: Int64 = 256 * 1024 * 1024
    static let finishTimeout: TimeInterval = 5
    static let startupTimeout: TimeInterval = 10
    static let locationInterval: TimeInterval = 1

    static func reached(elapsed: TimeInterval, written: Int64) -> Bool {
        // Leave room for encoder buffering and the MP4 index. Recheck the
        // final size before telling Go that there is a completed segment.
        elapsed >= duration || written >= bytes - 8 * 1024 * 1024
    }
}

struct IOSCaptureBridge {
    let pending: (String) -> Bool
    let path: (String) -> String?
    let event: (String, String, String) -> String

    @discardableResult
    func send(_ id: String, _ eventName: String, _ fields: [String: Any] = [:]) -> Bool {
        guard let encoded = try? JSONSerialization.data(withJSONObject: fields) else { return false }
        return event(id, eventName, String(decoding: encoded, as: UTF8.self)).split(separator: ",").contains("stop")
    }
}

struct IOSCaptureEnd {
    let event: String
    let reason: String
    let message: String

    var fields: [String: String] { ["reason": reason, "message": message] }
    static let requested = Self(event: "stopped", reason: "requested", message: "")
    static let interrupted = Self(event: "stopped", reason: "interrupted", message: "The camera recording was interrupted.")
    static let limit = Self(event: "stopped", reason: "limit", message: "The recording reached the iOS size or duration limit.")
    static let storage = failure("storage", "The recording file could not be completed.")
    static let camera = failure("camera", "The camera could not deliver video.")

    static func failure(_ reason: String, _ message: String) -> Self {
        Self(event: "failed", reason: reason, message: message)
    }
}
