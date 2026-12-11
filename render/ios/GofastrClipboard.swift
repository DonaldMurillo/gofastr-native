import Foundation
import ImageIO
import UniformTypeIdentifiers

struct MobileClipboardImage: Codable, Equatable {
    let mediaType: String
    let data: String
}

struct MobileClipboardRequest: Codable {
    let operation: String?
    let text: String?
    let image: MobileClipboardImage?

    var isImageOperation: Bool { operation == "read-image" || operation == "write-image" }

    init(operation: String? = nil, text: String? = nil, image: MobileClipboardImage? = nil) {
        self.operation = operation
        self.text = text
        self.image = image
    }

    func validate() throws {
        switch operation ?? "" {
        case "", "write":
            guard image == nil else { throw MobileServiceFailure.invalid }
            let value = text ?? ""
            guard value.utf8.count <= MobileServiceBounds.maximumText, !value.contains("\0") else {
                throw MobileServiceFailure.tooLarge
            }
        case "read", "read-image":
            guard (text ?? "").isEmpty, image == nil else { throw MobileServiceFailure.invalid }
        case "write-image":
            guard (text ?? "").isEmpty, image != nil else { throw MobileServiceFailure.invalid }
        default:
            throw MobileServiceFailure.invalid
        }
    }
}

struct MobileClipboardAdmission {
    private(set) var generation = 0

    mutating func invalidate() { generation += 1 }

    func dispatch(_ request: MobileClipboardRequest?, generation: Int?, foreground: Bool, sourceAvailable: Bool,
                  cancel: (MobileServiceResult) -> Void, start: () -> Void) {
        if request?.isImageOperation == true,
           (!foreground || !sourceAvailable || self.generation != generation) {
            cancel(MobileServiceResult(status: "cancelled"))
        } else {
            start()
        }
    }
}

struct MobileClipboardResult: Codable, Equatable {
    var text: String?
    var image: MobileClipboardImage?

    init(text: String? = nil, image: MobileClipboardImage? = nil) {
        self.text = text
        self.image = image
    }

    var wire: [String: Any]? {
        if let image {
            return ["image": ["mediaType": image.mediaType, "data": image.data]]
        }
        if let text {
            return ["text": text]
        }
        return nil
    }
}

protocol MobilePasteboard: AnyObject {
    func hasType(_ type: String) -> Bool
    func data(forPasteboardType type: String) -> Data?
    func setData(_ data: Data, forPasteboardType type: String)
    func setString(_ text: String)
}

enum MobileClipboardPNG {
    static let mediaType = "image/png"
    static let pngTypeIdentifier = UTType.png.identifier
    static let maxBytes = 1 << 20
    static let maxDimension = 2048
    static let signature: [UInt8] = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]

    private static let crc32Table: [UInt32] = (0..<256).map { index in
        var crc = UInt32(index)
        for _ in 0..<8 {
            crc = (crc & 1) != 0 ? (0xEDB8_8320 ^ (crc >> 1)) : (crc >> 1)
        }
        return crc
    }

    private static func crc32(_ slice: ArraySlice<UInt8>) -> UInt32 {
        var crc: UInt32 = 0xFFFF_FFFF
        for byte in slice {
            crc = crc32Table[Int((crc ^ UInt32(byte)) & 0xFF)] ^ (crc >> 8)
        }
        return crc ^ 0xFFFF_FFFF
    }

    static func decodeStrictBase64(_ value: String, maxDecodedBytes: Int = maxBytes) -> Data? {
        let maxEncoded = ((maxDecodedBytes + 2) / 3) * 4
        guard !value.isEmpty, value.utf8.count <= maxEncoded, value.utf8.count % 4 == 0,
              let decoded = Data(base64Encoded: value),
              !decoded.isEmpty, decoded.count <= maxDecodedBytes,
              decoded.base64EncodedString() == value else { return nil }
        return decoded
    }

    static func defaultDecode(_ data: Data, width: Int, height: Int) -> Bool {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              CGImageSourceGetType(source) == pngTypeIdentifier as CFString,
              CGImageSourceGetCount(source) >= 1,
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              properties[kCGImagePropertyPixelWidth] as? Int == width,
              properties[kCGImagePropertyPixelHeight] as? Int == height,
              let decoded = CGImageSourceCreateImageAtIndex(source, 0, [
                  kCGImageSourceShouldCacheImmediately: true,
              ] as CFDictionary),
              decoded.width == width, decoded.height == height,
              let provider = decoded.dataProvider,
              let pixels = provider.data, CFDataGetLength(pixels) > 0 else { return false }
        return true
    }

    /// Validates PNG byte bounds, signature, chunk CRCs, and IHDR 1..2048 px
    /// dimensions before calling ImageIO decode.
    static func parse(_ data: Data, allowTrailing: Bool, decode: ((Data, Int, Int) -> Bool)? = nil) -> Data? {
        guard data.count >= 8, data.count <= maxBytes else { return nil }
        let bytes = [UInt8](data)
        guard bytes.starts(with: signature) else { return nil }
        func uint32BE(_ index: Int) -> UInt32 {
            (UInt32(bytes[index]) << 24) | (UInt32(bytes[index + 1]) << 16) |
            (UInt32(bytes[index + 2]) << 8) | UInt32(bytes[index + 3])
        }
        var offset = 8
        var width = 0
        var height = 0
        var seenIHDR = false
        var seenIDAT = false
        var seenIEND = false
        while offset < bytes.count {
            guard offset + 12 <= bytes.count else { return nil }
            let length = uint32BE(offset)
            guard length <= 0x7FFF_FFFF else { return nil }
            let lengthInt = Int(length)
            let typeStart = offset + 4
            let dataStart = offset + 8
            let crcStart = dataStart + lengthInt
            guard crcStart + 4 <= bytes.count else { return nil }
            guard crc32(bytes[typeStart..<crcStart]) == uint32BE(crcStart) else { return nil }
            let type = uint32BE(typeStart)
            if !seenIHDR {
                guard type == 0x4948_4452, lengthInt == 13 else { return nil }
                let w = uint32BE(dataStart)
                let h = uint32BE(dataStart + 4)
                guard w >= 1, h >= 1, w <= UInt32(maxDimension), h <= UInt32(maxDimension) else { return nil }
                width = Int(w)
                height = Int(h)
                seenIHDR = true
            } else if type == 0x4948_4452 {
                return nil
            } else if type == 0x4944_4154 {
                seenIDAT = true
            } else if type == 0x4945_4E44 {
                guard lengthInt == 0 else { return nil }
                seenIEND = true
                offset = crcStart + 4
                break
            }
            offset = crcStart + 4
        }
        guard seenIHDR, seenIDAT, seenIEND else { return nil }
        if !allowTrailing && offset != bytes.count { return nil }
        let exact = offset == bytes.count ? data : Data(bytes[0..<offset])
        let verify = decode ?? defaultDecode
        guard verify(exact, width, height) else { return nil }
        return exact
    }
}

final class MobileClipboardAdapter {
    private let pasteboard: MobilePasteboard
    private let isForeground: () -> Bool
    private let decode: ((Data, Int, Int) -> Bool)?

    init(pasteboard: MobilePasteboard, isForeground: @escaping () -> Bool, decode: ((Data, Int, Int) -> Bool)? = nil) {
        self.pasteboard = pasteboard
        self.isForeground = isForeground
        self.decode = decode
    }

    func perform(_ request: MobileClipboardRequest, admittedAction: Bool, allowImage: Bool) -> MobileServiceResult {
        var settled: MobileServiceResult?
        perform(
            request,
            admittedAction: admittedAction,
            allowImage: allowImage,
            isActive: { true },
            offMain: { $0() },
            onMain: { $0() },
            completion: { settled = $0 }
        )
        return settled ?? MobileServiceResult(status: "failed", message: "The clipboard operation did not complete.")
    }

    func perform(
        _ request: MobileClipboardRequest,
        admittedAction: Bool,
        allowImage: Bool,
        isActive: @escaping () -> Bool,
        offMain: @escaping (@escaping () -> Void) -> Void,
        onMain: @escaping (@escaping () -> Void) -> Void,
        completion: @escaping (MobileServiceResult) -> Void
    ) {
        switch request.operation ?? "" {
        case "", "write":
            guard request.image == nil else {
                completion(MobileServiceResult(status: "failed", message: "The clipboard text request is invalid."))
                return
            }
            let text = request.text ?? ""
            guard text.utf8.count <= MobileServiceBounds.maximumText, !text.contains("\0") else {
                completion(MobileServiceResult(status: "failed", message: "The clipboard text exceeds its limit or contains invalid characters."))
                return
            }
            pasteboard.setString(text)
            completion(MobileServiceResult(status: "completed"))
        case "read-image":
            guard allowImage else {
                completion(MobileServiceResult(status: "unsupported", message: "Clipboard images require the native iOS renderer."))
                return
            }
            guard admittedAction, isForeground(), isActive() else {
                completion(MobileServiceResult(status: "cancelled", message: "Clipboard image reads require an active foreground screen action."))
                return
            }
            guard (request.text ?? "").isEmpty, request.image == nil else {
                completion(MobileServiceResult(status: "failed", message: "The clipboard image request is invalid."))
                return
            }
            guard pasteboard.hasType(MobileClipboardPNG.pngTypeIdentifier) else {
                completion(MobileServiceResult(status: "unsupported", message: "The clipboard does not contain a PNG image."))
                return
            }
            guard let raw = pasteboard.data(forPasteboardType: MobileClipboardPNG.pngTypeIdentifier) else {
                completion(MobileServiceResult(status: "denied", message: "Clipboard image access was denied or unavailable."))
                return
            }
            guard !raw.isEmpty, raw.count <= MobileClipboardPNG.maxBytes else {
                completion(MobileServiceResult(status: "failed", message: "The clipboard image is invalid or exceeds the PNG limits."))
                return
            }
            let decode = self.decode
            offMain {
                let encoded = MobileClipboardPNG.parse(raw, allowTrailing: true, decode: decode)?.base64EncodedString()
                onMain {
                    guard admittedAction, self.isForeground(), isActive() else {
                        completion(MobileServiceResult(status: "cancelled", message: "Clipboard image reads require an active foreground screen action."))
                        return
                    }
                    guard let encoded else {
                        completion(MobileServiceResult(status: "failed", message: "The clipboard image is invalid or exceeds the PNG limits."))
                        return
                    }
                    completion(MobileServiceResult(
                        status: "completed",
                        clipboard: MobileClipboardResult(image: MobileClipboardImage(
                            mediaType: MobileClipboardPNG.mediaType,
                            data: encoded
                        ))
                    ))
                }
            }
        case "write-image":
            guard allowImage else {
                completion(MobileServiceResult(status: "unsupported", message: "Clipboard images require the native iOS renderer."))
                return
            }
            guard admittedAction, isForeground(), isActive() else {
                completion(MobileServiceResult(status: "cancelled", message: "Clipboard image writes require an active foreground screen action."))
                return
            }
            guard (request.text ?? "").isEmpty, let image = request.image,
                  image.mediaType == MobileClipboardPNG.mediaType else {
                completion(MobileServiceResult(status: "failed", message: "The clipboard image is invalid or exceeds the PNG limits."))
                return
            }
            let decode = self.decode
            offMain {
                let validated = MobileClipboardPNG.decodeStrictBase64(image.data, maxDecodedBytes: MobileClipboardPNG.maxBytes)
                    .flatMap { MobileClipboardPNG.parse($0, allowTrailing: false, decode: decode) }
                onMain {
                    guard admittedAction, self.isForeground(), isActive() else {
                        completion(MobileServiceResult(status: "cancelled", message: "Clipboard image writes require an active foreground screen action."))
                        return
                    }
                    guard let png = validated else {
                        completion(MobileServiceResult(status: "failed", message: "The clipboard image is invalid or exceeds the PNG limits."))
                        return
                    }
                    self.pasteboard.setData(png, forPasteboardType: MobileClipboardPNG.pngTypeIdentifier)
                    completion(MobileServiceResult(status: "completed"))
                }
            }
        default:
            completion(MobileServiceResult(status: "unsupported", message: "This clipboard operation is unavailable."))
        }
    }
}

enum MobileHelloDowngrade {
    static let clipboardImageOperations: Set<String> = ["read-image", "write-image"]

    struct Attempt: Equatable {
        var capabilities: [String: String]
        var operations: [String: [String]]?

        var hello: [String: Any] {
            var value: [String: Any] = [
                "minimum": 1,
                "maximum": 1,
                "renderer": "uikit",
                "capabilities": capabilities,
            ]
            if let operations {
                value["operations"] = operations
            }
            return value
        }
    }

    static func next(_ attempt: Attempt, transportError: String? = nil, protocolError: String? = nil) -> Attempt? {
        if transportError == "nativeui: invalid command", attempt.operations != nil {
            var capabilities = attempt.capabilities
            capabilities.removeValue(forKey: "lifecycle/v1")
            return Attempt(capabilities: capabilities, operations: nil)
        }
        guard let message = protocolError else { return nil }
        if message == #"nativeui: invalid capability "lifecycle/v1""#, attempt.capabilities["lifecycle/v1"] != nil {
            var capabilities = attempt.capabilities
            capabilities.removeValue(forKey: "lifecycle/v1")
            return Attempt(capabilities: capabilities, operations: attempt.operations)
        }
        if var operations = attempt.operations,
           let clipboard = operations["clipboard/v1"],
           clipboard.contains(where: clipboardImageOperations.contains),
           rejectsClipboardImageOperations(message) {
            let downgraded = clipboard.filter { !clipboardImageOperations.contains($0) }
            if downgraded.isEmpty {
                operations.removeValue(forKey: "clipboard/v1")
            } else {
                operations["clipboard/v1"] = downgraded
            }
            return Attempt(capabilities: attempt.capabilities, operations: operations)
        }
        return nil
    }

    private static func rejectsClipboardImageOperations(_ message: String) -> Bool {
        message == #"nativeui: invalid operation for capability "clipboard/v1""# ||
        message == #"nativeui: invalid operations for capability "clipboard/v1""# ||
        message.contains("read-image") ||
        message.contains("write-image")
    }
}
