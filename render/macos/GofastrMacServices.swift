import AppKit
import ImageIO
import UniformTypeIdentifiers

// The supported subset of nativeui.ServiceRequest. Go validates the full
// request and admits exactly one operation before it reaches this adapter.
struct MacServiceRequest: Decodable {
    struct ClipboardImage: Decodable {
        let mediaType: String
        let data: String
    }

    struct Clipboard: Decodable {
        let operation: String?
        let text: String?
        let image: ClipboardImage?

        var isImage: Bool {
            operation == "read-image" || operation == "write-image"
        }
    }

    struct OpenURL: Decodable {
        let url: String
    }

    let clipboard: Clipboard?
    let openURL: OpenURL?
    let share: MacShareRequest?
    let print: MacPrintRequest?

    init(clipboard: Clipboard? = nil, openURL: OpenURL? = nil, share: MacShareRequest? = nil, print: MacPrintRequest? = nil) {
        self.clipboard = clipboard
        self.openURL = openURL
        self.share = share
        self.print = print
    }
}

struct MacServiceOutcome {
    enum Status: String { case completed, cancelled, denied, failed, unsupported }

    struct ClipboardImage: Equatable {
        let mediaType: String
        let data: Data
    }

    let status: Status
    let message: String
    var clipboardText: String? = nil
    var clipboardImage: ClipboardImage? = nil

    static let ownerLost = Self(status: .cancelled, message: "The window that requested the service closed or became unavailable.")
    static let clipboardBackground = Self(status: .denied, message: "Activate the app window to access clipboard images.")

    var wire: [String: Any] {
        var result: [String: Any] = ["status": status.rawValue, "message": message]
        if let clipboardText {
            result["clipboard"] = ["text": clipboardText]
        } else if let clipboardImage {
            result["clipboard"] = [
                "image": [
                    "mediaType": clipboardImage.mediaType,
                    "data": clipboardImage.data.base64EncodedString(),
                ]
            ]
        }
        return result
    }
}

struct MacDesktopServices {
    private static let clipboardTextLimit = 64 << 10
    private static let clipboardImageLimit = 1 << 20
    private static let clipboardImageMaxDimension = 2048
    private static let clipboardPNGMediaType = "image/png"
    private static let pngSignature: [UInt8] = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]
    private static let crc32Table: [UInt32] = (0..<256).map { index in
        var value = UInt32(index)
        for _ in 0..<8 {
            value = (value & 1) != 0 ? (0xEDB88320 ^ (value >> 1)) : (value >> 1)
        }
        return value
    }

    // Resolve the general pasteboard only when an admitted operation needs it.
    var pasteboard: () -> NSPasteboard = { .general }
    var openURL: (URL) -> Bool = { NSWorkspace.shared.open($0) }

    func perform(_ request: MacServiceRequest) -> MacServiceOutcome {
        switch (request.clipboard, request.openURL, request.share, request.print) {
        case (let clipboard?, nil, nil, nil):
            return clipboardOutcome(clipboard)
        case (nil, let request?, nil, nil):
            guard let target = webURL(request.url) else {
                return MacServiceOutcome(status: .failed, message: "The web URL is invalid.")
            }
            return openURL(target)
                ? MacServiceOutcome(status: .completed, message: "Link handed to macOS.")
                : MacServiceOutcome(status: .failed, message: "macOS could not hand off this link.")
        case (nil, nil, _, nil), (nil, nil, nil, _):
            return MacServiceOutcome(status: .unsupported, message: "This service is unavailable on AppKit.")
        default:
            return MacServiceOutcome(status: .failed, message: "The device service request is invalid.")
        }
    }

    private func clipboardOutcome(_ request: MacServiceRequest.Clipboard) -> MacServiceOutcome {
        let text = request.text ?? ""
        switch request.operation ?? "" {
        case "read" where text.isEmpty && request.image == nil:
            guard let data = pasteboard().data(forType: .string), data.count <= Self.clipboardTextLimit,
                  !data.contains(0) else {
                return MacServiceOutcome(status: .failed, message: "Could not read supported text from the clipboard.")
            }
            let text = String(decoding: data, as: UTF8.self)
            // Reject bytes the decoder would have repaired with replacement characters.
            guard text.utf8.elementsEqual(data) else {
                return MacServiceOutcome(status: .failed, message: "The clipboard text is not valid UTF-8.")
            }
            return MacServiceOutcome(status: .completed, message: "Read text from the clipboard.", clipboardText: text)
        case "", "write":
            guard request.image == nil, text.utf8.count <= Self.clipboardTextLimit, !text.utf8.contains(0) else { break }
            let board = pasteboard()
            let before = board.changeCount
            guard board.clearContents() != before, text.isEmpty || board.setString(text, forType: .string) else {
                return MacServiceOutcome(status: .failed, message: "Could not write to the clipboard.")
            }
            return MacServiceOutcome(status: .completed, message: text.isEmpty ? "Clipboard cleared." : "Copied to the clipboard.")
        case "read-image" where text.isEmpty && request.image == nil:
            return readClipboardImage()
        case "write-image" where text.isEmpty:
            guard let image = request.image else { break }
            return writeClipboardImage(image)
        default:
            break
        }
        return MacServiceOutcome(status: .failed, message: "The clipboard request is invalid.")
    }

    private func readClipboardImage() -> MacServiceOutcome {
        let board = pasteboard()
        let types = board.types ?? []
        guard types.contains(.png) else {
            return MacServiceOutcome(status: .unsupported, message: "The clipboard contains no supported image.")
        }
        guard let data = board.data(forType: .png) else {
            return MacServiceOutcome(status: .failed, message: "Could not read the clipboard image.")
        }
        guard let png = Self.parsePNG(data, allowTrailing: true) else {
            return MacServiceOutcome(status: .failed, message: "The clipboard image is invalid or exceeds the PNG limits.")
        }
        return MacServiceOutcome(
            status: .completed,
            message: "Read a PNG image from the clipboard.",
            clipboardImage: .init(mediaType: Self.clipboardPNGMediaType, data: png)
        )
    }

    private func writeClipboardImage(_ image: MacServiceRequest.ClipboardImage) -> MacServiceOutcome {
        guard image.mediaType == Self.clipboardPNGMediaType,
              let decoded = Self.decodeStrictBase64(image.data, maxDecodedBytes: Self.clipboardImageLimit),
              let png = Self.parsePNG(decoded, allowTrailing: false) else {
            return MacServiceOutcome(status: .failed, message: "The clipboard image is invalid or exceeds the PNG limits.")
        }
        let board = pasteboard()
        let before = board.changeCount
        guard board.clearContents() != before, board.setData(png, forType: .png) else {
            return MacServiceOutcome(status: .failed, message: "Could not copy the image to the clipboard.")
        }
        return MacServiceOutcome(status: .completed, message: "Copied the PNG image to the clipboard.")
    }

    private static func decodeStrictBase64(_ value: String, maxDecodedBytes: Int) -> Data? {
        let maxEncoded = ((maxDecodedBytes + 2) / 3) * 4
        guard !value.isEmpty, value.utf8.count <= maxEncoded, value.utf8.count % 4 == 0,
              let decoded = Data(base64Encoded: value),
              !decoded.isEmpty, decoded.count <= maxDecodedBytes,
              decoded.base64EncodedString() == value else { return nil }
        return decoded
    }

    private static func crc32(_ slice: ArraySlice<UInt8>) -> UInt32 {
        var crc: UInt32 = 0xFFFF_FFFF
        for byte in slice {
            crc = crc32Table[Int((crc ^ UInt32(byte)) & 0xFF)] ^ (crc >> 8)
        }
        return crc ^ 0xFFFF_FFFF
    }

    private static func parsePNG(_ data: Data, allowTrailing: Bool) -> Data? {
        guard data.count >= 8, data.count <= clipboardImageLimit else { return nil }
        let bytes = [UInt8](data)
        guard bytes.starts(with: pngSignature) else { return nil }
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
                guard type == 0x49484452, lengthInt == 13 else { return nil }
                let w = uint32BE(dataStart)
                let h = uint32BE(dataStart + 4)
                guard w >= 1, h >= 1,
                      w <= UInt32(clipboardImageMaxDimension),
                      h <= UInt32(clipboardImageMaxDimension) else { return nil }
                width = Int(w)
                height = Int(h)
                seenIHDR = true
            } else if type == 0x49484452 {
                return nil
            } else if type == 0x49444154 {
                seenIDAT = true
            } else if type == 0x49454E44 {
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
        guard let source = CGImageSourceCreateWithData(exact as CFData, nil),
              CGImageSourceGetType(source) == UTType.png.identifier as CFString,
              CGImageSourceGetCount(source) >= 1,
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              properties[kCGImagePropertyPixelWidth] as? Int == width,
              properties[kCGImagePropertyPixelHeight] as? Int == height,
              let decoded = CGImageSourceCreateImageAtIndex(source, 0, [
                  kCGImageSourceShouldCacheImmediately: true,
              ] as CFDictionary),
              decoded.width == width, decoded.height == height,
              let provider = decoded.dataProvider,
              let pixels = provider.data, CFDataGetLength(pixels) > 0 else { return nil }
        return exact
    }

    // device/links validates the admitted URL. Check the Foundation target
    // as well, since URLComponents can repair invalid input and rewrite hosts.
    private func webURL(_ value: String) -> URL? {
        guard value.utf8.count <= 2048, !value.contains("\\"),
              !value.unicodeScalars.contains(where: { $0.properties.isWhitespace || CharacterSet.controlCharacters.contains($0) }),
              value.range(of: "%(?![a-fA-F0-9]{2})", options: .regularExpression) == nil,
              let parts = URLComponents(string: value), let scheme = parts.scheme?.lowercased(),
              scheme == "http" || scheme == "https", parts.user == nil, parts.password == nil,
              let host = parts.encodedHost, !host.isEmpty, let separator = value.range(of: "://") else { return nil }
        let authority = value[separator.upperBound...].prefix { !"/?#".contains($0) }
        guard authority.hasPrefix(host) else { return nil }
        let suffix = authority.dropFirst(host.count)
        if !suffix.isEmpty {
            guard suffix.first == ":", suffix.dropFirst().utf8.allSatisfy({ (48...57).contains($0) }),
                  let port = parts.port, (1...65535).contains(port) else { return nil }
        }
        return parts.url
    }
}
