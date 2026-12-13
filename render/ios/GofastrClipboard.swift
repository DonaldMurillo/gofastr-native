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
    let files: [MobileFileExport]?

    var isImageOperation: Bool { operation == "read-image" || operation == "write-image" }
    var isFileOperation: Bool { operation == "read-files" || operation == "write-files" }
    var requiresForegroundAdmission: Bool { isImageOperation || isFileOperation }

    init(
        operation: String? = nil,
        text: String? = nil,
        image: MobileClipboardImage? = nil,
        files: [MobileFileExport]? = nil
    ) {
        self.operation = operation
        self.text = text
        self.image = image
        self.files = files
    }

    func validate() throws {
        switch operation ?? "" {
        case "", "write":
            guard image == nil, files == nil else { throw MobileServiceFailure.invalid }
            let value = text ?? ""
            guard value.utf8.count <= MobileServiceBounds.maximumText, !value.contains("\0") else {
                throw MobileServiceFailure.tooLarge
            }
        case "read", "read-image", "read-files":
            guard (text ?? "").isEmpty, image == nil, files == nil else { throw MobileServiceFailure.invalid }
        case "write-image":
            guard (text ?? "").isEmpty, image != nil, files == nil else { throw MobileServiceFailure.invalid }
        case "write-files":
            guard (text ?? "").isEmpty, image == nil, files != nil else { throw MobileServiceFailure.invalid }
        default:
            throw MobileServiceFailure.invalid
        }
    }
}

struct MobileClipboardResult: Codable, Equatable {
    var text: String?
    var image: MobileClipboardImage?
    var files: [MobileFileExport]?

    init(text: String? = nil, image: MobileClipboardImage? = nil, files: [MobileFileExport]? = nil) {
        self.text = text
        self.image = image
        self.files = files
    }

    var wire: [String: Any]? {
        if let files {
            return ["files": files.map { ["name": $0.name, "mediaType": $0.mediaType, "data": $0.data] }]
        }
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
    var itemCount: Int { get }
    func itemTypes(at index: Int) -> [String]
    func itemSuggestedNames() -> [String?]
    func data(forPasteboardType type: String, at index: Int) -> Data?
    func setItems(_ items: [[String: Data]])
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

enum MobileClipboardFiles {
    static let maxFiles = 4
    static let maxTotalBytes = 1 << 20
    static let maxFilenameBytes = 200
    static let maxMediaTypeBytes = 128
    static let maxPasteboardScan = 32
    static let defaultMediaType = "application/octet-stream"
    static let filenameTypeIdentifier = "dev.gofastr.clipboard.filename"
    static let mediaTypeIdentifier = "dev.gofastr.clipboard.media-type"
    static let urlNameTypeIdentifier = "public.url-name"

    private static let metadataTypeIdentifiers: Set<String> = [
        filenameTypeIdentifier,
        mediaTypeIdentifier,
        urlNameTypeIdentifier,
        UTType.url.identifier,
        "public.utf8-url",
        "public.url-bookmark-data",
    ]

    private static let forbiddenTypeIdentifiers: Set<String> = [
        UTType.fileURL.identifier,
        UTType.directory.identifier,
        UTType.folder.identifier,
        UTType.symbolicLink.identifier,
        UTType.aliasFile.identifier,
        UTType.package.identifier,
        UTType.bundle.identifier,
    ]

    private static let bareTextTypeIdentifiers: Set<String> = [
        UTType.utf8PlainText.identifier,
        UTType.plainText.identifier,
        UTType.text.identifier,
        UTType.utf16PlainText.identifier,
        UTType.utf16ExternalPlainText.identifier,
        "com.apple.traditional-mac-plain-text",
        UTType.rtf.identifier,
        UTType.flatRTFD.identifier,
        UTType.html.identifier,
        UTType.webArchive.identifier,
        "public.xhtml",
    ]

    private static let flatRichTextCompanionTypeIdentifiers: Set<String> = [
        UTType.rtf.identifier,
        UTType.flatRTFD.identifier,
        UTType.html.identifier,
        UTType.webArchive.identifier,
        UTType.utf8PlainText.identifier,
    ]

    private static let preferredFileTypeIdentifiers: [String] = [
        UTType.pdf.identifier,
        UTType.png.identifier,
        UTType.jpeg.identifier,
        UTType.json.identifier,
        UTType.commaSeparatedText.identifier,
        UTType.xml.identifier,
        UTType.zip.identifier,
        UTType.gzip.identifier,
    ]

    private static let preferredTextFileTypeIdentifiers: [String] = [
        UTType.utf8PlainText.identifier,
        UTType.plainText.identifier,
        UTType.rtf.identifier,
        UTType.html.identifier,
    ]

    private static let wellKnownTypeForMediaType: [String: String] = [
        "text/plain": UTType.utf8PlainText.identifier,
        "application/pdf": UTType.pdf.identifier,
        "image/png": UTType.png.identifier,
        "image/jpeg": UTType.jpeg.identifier,
        "application/json": UTType.json.identifier,
        "text/csv": UTType.commaSeparatedText.identifier,
        "application/octet-stream": UTType.data.identifier,
    ]

    private static let wellKnownMediaTypeForType: [String: String] = [
        UTType.utf8PlainText.identifier: "text/plain",
        UTType.plainText.identifier: "text/plain",
        UTType.pdf.identifier: "application/pdf",
        UTType.png.identifier: "image/png",
        UTType.jpeg.identifier: "image/jpeg",
        UTType.json.identifier: "application/json",
        UTType.commaSeparatedText.identifier: "text/csv",
        UTType.data.identifier: "application/octet-stream",
    ]

    private static let wellKnownExtensionForMediaType: [String: String] = [
        "text/plain": "txt",
        "application/pdf": "pdf",
        "image/png": "png",
        "image/jpeg": "jpg",
        "application/json": "json",
        "text/csv": "csv",
        "application/octet-stream": "bin",
    ]

    enum ItemClassification: Equatable {
        case file(typeIdentifier: String, hasFilenameType: Bool, hasURLNameType: Bool, hasMediaType: Bool)
        case nonFile
        case forbidden
    }

    static func isUnicodeSpace(_ scalar: Unicode.Scalar) -> Bool {
        switch scalar.value {
        case 0x0009...0x000D, 0x0020, 0x0085, 0x00A0,
             0x1680, 0x2000...0x200A, 0x2028, 0x2029,
             0x202F, 0x205F, 0x3000:
            return true
        default:
            let category = scalar.properties.generalCategory
            return category == .spaceSeparator || category == .lineSeparator || category == .paragraphSeparator
        }
    }

    static func trimUnicodeSpace(_ value: String) -> String {
        let scalars = value.unicodeScalars
        var start = scalars.startIndex
        var end = scalars.endIndex
        while start < end && isUnicodeSpace(scalars[start]) {
            start = scalars.index(after: start)
        }
        while end > start {
            let prev = scalars.index(before: end)
            if !isUnicodeSpace(scalars[prev]) { break }
            end = prev
        }
        return String(scalars[start..<end])
    }

    static func isValidFilename(_ name: String) -> Bool {
        guard !name.isEmpty, name.utf8.count <= maxFilenameBytes,
              name != ".", name != "..",
              !name.unicodeScalars.allSatisfy(isUnicodeSpace) else {
            return false
        }
        for scalar in name.unicodeScalars {
            if scalar.properties.generalCategory == .control || scalar == "/" || scalar == "\\" || scalar == ":" {
                return false
            }
        }
        return true
    }

    static func isValidMediaType(_ value: String) -> Bool {
        guard !value.isEmpty, value.utf8.count <= maxMediaTypeBytes,
              !value.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) else {
            return false
        }
        let scalars = Array(value.unicodeScalars)
        let firstSemi = scalars.firstIndex(of: ";") ?? scalars.count
        let base = trimUnicodeSpace(String(String.UnicodeScalarView(scalars[..<firstSemi])))
        guard isValidBaseMediaType(base) else { return false }
        guard firstSemi < scalars.count else { return true }

        var seenParams: Set<String> = []
        var index = firstSemi
        while index < scalars.count {
            guard scalars[index] == ";" else { return false }
            index += 1
            while index < scalars.count && isUnicodeSpace(scalars[index]) { index += 1 }
            guard index < scalars.count else { return false }
            let nameStart = index
            while index < scalars.count && isMimeTokenScalar(scalars[index]) { index += 1 }
            guard index > nameStart else { return false }
            let paramKey = String(String.UnicodeScalarView(scalars[nameStart..<index])).lowercased()
            guard seenParams.insert(paramKey).inserted else { return false }
            while index < scalars.count && isUnicodeSpace(scalars[index]) { index += 1 }
            guard index < scalars.count, scalars[index] == "=" else { return false }
            index += 1
            while index < scalars.count && isUnicodeSpace(scalars[index]) { index += 1 }
            guard index < scalars.count else { return false }
            if scalars[index] == "\"" {
                index += 1
                var closed = false
                while index < scalars.count {
                    let scalar = scalars[index]
                    index += 1
                    if scalar == "\\" {
                        guard index < scalars.count else { return false }
                        index += 1
                    } else if scalar == "\"" {
                        closed = true
                        break
                    }
                }
                guard closed else { return false }
            } else {
                let valueStart = index
                while index < scalars.count && isMimeTokenScalar(scalars[index]) { index += 1 }
                guard index > valueStart else { return false }
            }
            while index < scalars.count && isUnicodeSpace(scalars[index]) { index += 1 }
        }
        return true
    }

    static func normalizedBaseMediaType(_ value: String) -> String? {
        guard isValidMediaType(value) else { return nil }
        let scalars = Array(value.unicodeScalars)
        let firstSemi = scalars.firstIndex(of: ";") ?? scalars.count
        let base = trimUnicodeSpace(String(String.UnicodeScalarView(scalars[..<firstSemi]))).lowercased()
        return isValidBaseMediaType(base) ? base : nil
    }

    static func normalizedConcreteMediaType(_ value: String) -> String? {
        guard let base = normalizedBaseMediaType(value),
              !base.contains("*"),
              base != "text/uri-list" else {
            return nil
        }
        return base
    }

    private static func isValidBaseMediaType(_ base: String) -> Bool {
        let scalars = Array(base.unicodeScalars)
        guard let slash = scalars.firstIndex(of: "/"),
              slash > 0, slash < scalars.count - 1,
              !scalars[(slash + 1)...].contains("/") else {
            return false
        }
        return scalars[..<slash].allSatisfy(isMimeTokenScalar) &&
               scalars[(slash + 1)...].allSatisfy(isMimeTokenScalar)
    }

    private static func isMimeTokenScalar(_ scalar: Unicode.Scalar) -> Bool {
        guard scalar.value > 0x20 && scalar.value < 0x7F else { return false }
        switch scalar {
        case "(", ")", "<", ">", "@", ",", ";", ":", "\\", "\"", "/", "[", "]", "?", "=":
            return false
        default:
            return true
        }
    }

    static func isForbiddenTypeIdentifier(_ identifier: String) -> Bool {
        if forbiddenTypeIdentifiers.contains(identifier) {
            return true
        }
        guard let ut = UTType(identifier) else { return false }
        return ut.conforms(to: .fileURL) ||
               ut.conforms(to: .directory) ||
               ut.conforms(to: .symbolicLink) ||
               ut.conforms(to: .aliasFile) ||
               ut.conforms(to: .package) ||
               ut.conforms(to: .bundle)
    }

    static func typeIdentifier(forMediaType mediaType: String) -> String {
        guard let base = normalizedConcreteMediaType(mediaType) else {
            return UTType.data.identifier
        }
        if let mapped = wellKnownTypeForMediaType[base] {
            return mapped
        }
        if let ut = UTType(mimeType: base),
           !ut.isDynamic,
           ut != .item,
           ut != .content,
           !isForbiddenTypeIdentifier(ut.identifier),
           !metadataTypeIdentifiers.contains(ut.identifier) {
            return ut.identifier
        }
        return UTType.data.identifier
    }

    static func mediaType(forTypeIdentifier typeIdentifier: String, explicitMediaType: String?) -> String {
        if let explicitMediaType, let concrete = normalizedConcreteMediaType(explicitMediaType) {
            return concrete
        }
        if let mapped = wellKnownMediaTypeForType[typeIdentifier] {
            return mapped
        }
        if let preferred = UTType(typeIdentifier)?.preferredMIMEType,
           let concrete = normalizedConcreteMediaType(preferred) {
            return concrete
        }
        return defaultMediaType
    }

    static func classifyItem(types: [String]) -> ItemClassification {
        guard !types.isEmpty else { return .nonFile }
        let typeSet = Set(types)
        let hasFlatRichTextCompanion = !typeSet.isDisjoint(with: flatRichTextCompanionTypeIdentifiers)
        for type in types {
            if type == UTType.rtfd.identifier && hasFlatRichTextCompanion {
                continue
            }
            if isForbiddenTypeIdentifier(type) {
                return .forbidden
            }
        }
        let hasFilenameType = typeSet.contains(filenameTypeIdentifier)
        let hasURLNameType = typeSet.contains(urlNameTypeIdentifier)
        let hasMediaType = typeSet.contains(mediaTypeIdentifier)
        let hasMetadata = hasFilenameType || hasMediaType

        for preferred in preferredFileTypeIdentifiers where typeSet.contains(preferred) {
            return .file(typeIdentifier: preferred, hasFilenameType: hasFilenameType, hasURLNameType: hasURLNameType, hasMediaType: hasMediaType)
        }
        if hasMetadata {
            for preferredText in preferredTextFileTypeIdentifiers where typeSet.contains(preferredText) {
                return .file(typeIdentifier: preferredText, hasFilenameType: hasFilenameType, hasURLNameType: hasURLNameType, hasMediaType: hasMediaType)
            }
        }
        for type in types {
            guard !metadataTypeIdentifiers.contains(type),
                  !isForbiddenTypeIdentifier(type),
                  type != UTType.data.identifier else { continue }
            if bareTextTypeIdentifiers.contains(type) && !hasMetadata {
                continue
            }
            if let ut = UTType(type) {
                if let preferredMIME = ut.preferredMIMEType, normalizedConcreteMediaType(preferredMIME) != nil {
                    return .file(typeIdentifier: type, hasFilenameType: hasFilenameType, hasURLNameType: hasURLNameType, hasMediaType: hasMediaType)
                }
                if hasMetadata && (ut.conforms(to: .data) || ut.conforms(to: .content)) {
                    return .file(typeIdentifier: type, hasFilenameType: hasFilenameType, hasURLNameType: hasURLNameType, hasMediaType: hasMediaType)
                }
            }
        }
        if typeSet.contains(UTType.data.identifier) {
            return .file(typeIdentifier: UTType.data.identifier, hasFilenameType: hasFilenameType, hasURLNameType: hasURLNameType, hasMediaType: hasMediaType)
        }
        return .nonFile
    }

    static func defaultFilename(index: Int, mediaType: String, typeIdentifier: String) -> String {
        let ext: String
        if let mapped = wellKnownExtensionForMediaType[mediaType] {
            ext = mapped
        } else if let candidate = UTType(typeIdentifier)?.preferredFilenameExtension ?? UTType(mimeType: mediaType)?.preferredFilenameExtension,
                  isSafeExtension(candidate) {
            ext = candidate.lowercased()
        } else {
            ext = "bin"
        }
        return "clipboard-\(index + 1).\(ext)"
    }

    private static func isSafeExtension(_ value: String) -> Bool {
        guard !value.isEmpty, value.utf8.count <= 15 else { return false }
        return value.unicodeScalars.allSatisfy { scalar in
            (scalar.value >= 0x30 && scalar.value <= 0x39) ||
            (scalar.value >= 0x41 && scalar.value <= 0x5A) ||
            (scalar.value >= 0x61 && scalar.value <= 0x7A)
        }
    }

    static func sanitizeFilename(_ raw: String?, index: Int, mediaType: String, typeIdentifier: String) -> String {
        let fallback = defaultFilename(index: index, mediaType: mediaType, typeIdentifier: typeIdentifier)
        guard let raw, !raw.isEmpty else { return fallback }
        let base: Substring
        if let slash = raw.unicodeScalars.lastIndex(where: { $0 == "/" || $0 == "\\" }) {
            base = Substring(raw.unicodeScalars[raw.unicodeScalars.index(after: slash)...])
        } else {
            base = raw[...]
        }
        var clean = String.UnicodeScalarView()
        for scalar in base.unicodeScalars {
            if scalar.properties.generalCategory == .control { continue }
            clean.append(scalar == ":" ? "_" : scalar)
        }
        let trimmed = trimUnicodeSpace(String(clean))
        guard !trimmed.isEmpty, trimmed != ".", trimmed != ".." else { return fallback }
        let bounded = trimUnicodeSpace(boundFilenameUTF8(trimmed, maxBytes: maxFilenameBytes))
        return isValidFilename(bounded) ? bounded : fallback
    }

    private static func boundFilenameUTF8(_ value: String, maxBytes: Int) -> String {
        if value.utf8.count <= maxBytes { return value }
        var ext = ""
        if let dot = value.lastIndex(of: "."), dot > value.startIndex, value.index(after: dot) < value.endIndex {
            let candidate = String(value[dot...])
            if candidate.utf8.count <= 16 && candidate.utf8.count < maxBytes && !candidate.unicodeScalars.contains(where: isUnicodeSpace) {
                ext = candidate
            }
        }
        let stemSource = ext.isEmpty ? value : String(value[..<value.lastIndex(of: ".")!])
        let stemLimit = maxBytes - ext.utf8.count
        var out = String.UnicodeScalarView()
        var used = 0
        for scalar in stemSource.unicodeScalars {
            let size = scalar.utf8.count
            if used + size > stemLimit { break }
            out.append(scalar)
            used += size
        }
        return String(out) + ext
    }
}

final class MobileClipboardAdapter {
    private let pasteboard: MobilePasteboard
    private let isForeground: () -> Bool
    private let decode: ((Data, Int, Int) -> Bool)?
    private let onFileValidation: (() -> Void)?

    init(
        pasteboard: MobilePasteboard,
        isForeground: @escaping () -> Bool,
        decode: ((Data, Int, Int) -> Bool)? = nil,
        onFileValidation: (() -> Void)? = nil
    ) {
        self.pasteboard = pasteboard
        self.isForeground = isForeground
        self.decode = decode
        self.onFileValidation = onFileValidation
    }

    func perform(
        _ request: MobileClipboardRequest,
        admittedAction: Bool,
        allowImage: Bool,
        allowFiles: Bool? = nil
    ) -> MobileServiceResult {
        var settled: MobileServiceResult?
        perform(
            request,
            admittedAction: admittedAction,
            allowImage: allowImage,
            allowFiles: allowFiles,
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
        allowFiles: Bool? = nil,
        isActive: @escaping () -> Bool,
        offMain: @escaping (@escaping () -> Void) -> Void,
        onMain: @escaping (@escaping () -> Void) -> Void,
        completion: @escaping (MobileServiceResult) -> Void
    ) {
        let filesAllowed = allowFiles ?? allowImage
        switch request.operation ?? "" {
        case "", "write":
            guard request.image == nil, request.files == nil else {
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
            guard (request.text ?? "").isEmpty, request.image == nil, request.files == nil else {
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
            guard (request.text ?? "").isEmpty, request.files == nil, let image = request.image,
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
        case "read-files":
            performReadFiles(
                request,
                admittedAction: admittedAction,
                allowFiles: filesAllowed,
                isActive: isActive,
                offMain: offMain,
                onMain: onMain,
                completion: completion
            )
        case "write-files":
            performWriteFiles(
                request,
                admittedAction: admittedAction,
                allowFiles: filesAllowed,
                isActive: isActive,
                offMain: offMain,
                onMain: onMain,
                completion: completion
            )
        default:
            completion(MobileServiceResult(status: "unsupported", message: "This clipboard operation is unavailable."))
        }
    }

    private struct StagedReadItem {
        let typeIdentifier: String
        let data: Data
        let rawName: String?
        let explicitMediaType: String?
    }

    private func performReadFiles(
        _ request: MobileClipboardRequest,
        admittedAction: Bool,
        allowFiles: Bool,
        isActive: @escaping () -> Bool,
        offMain: @escaping (@escaping () -> Void) -> Void,
        onMain: @escaping (@escaping () -> Void) -> Void,
        completion: @escaping (MobileServiceResult) -> Void
    ) {
        guard allowFiles else {
            completion(MobileServiceResult(status: "unsupported", message: "Clipboard files require the native iOS renderer."))
            return
        }
        guard admittedAction, isForeground(), isActive() else {
            completion(MobileServiceResult(status: "cancelled", message: "Clipboard file reads require an active foreground screen action."))
            return
        }
        guard (request.text ?? "").isEmpty, request.image == nil, request.files == nil else {
            completion(MobileServiceResult(status: "failed", message: "The clipboard file request is invalid."))
            return
        }
        let count = pasteboard.itemCount
        guard count > 0 else {
            completion(MobileServiceResult(status: "unsupported", message: "The clipboard contains no files."))
            return
        }
        let scanCount = min(count, MobileClipboardFiles.maxPasteboardScan)
        var selected: [(index: Int, typeIdentifier: String, hasFilenameType: Bool, hasURLNameType: Bool, hasMediaType: Bool)] = []
        selected.reserveCapacity(min(count, MobileClipboardFiles.maxFiles))
        var sawFile = false
        var invalidItem = false
        for index in 0..<scanCount {
            let types = pasteboard.itemTypes(at: index)
            switch MobileClipboardFiles.classifyItem(types: types) {
            case .forbidden:
                invalidItem = true
            case .nonFile:
                if sawFile {
                    invalidItem = true
                }
            case .file(let typeIdentifier, let hasFilenameType, let hasURLNameType, let hasMediaType):
                sawFile = true
                if selected.count >= MobileClipboardFiles.maxFiles {
                    invalidItem = true
                } else {
                    selected.append((index, typeIdentifier, hasFilenameType, hasURLNameType, hasMediaType))
                }
            }
            if invalidItem { break }
        }
        if invalidItem {
            completion(MobileServiceResult(status: "failed", message: "The clipboard files are invalid or exceed the transfer limits."))
            return
        }
        if !sawFile {
            completion(MobileServiceResult(status: "unsupported", message: "The clipboard contains no files."))
            return
        }
        guard count <= scanCount, selected.count == count, !selected.isEmpty else {
            completion(MobileServiceResult(status: "failed", message: "The clipboard files are invalid or exceed the transfer limits."))
            return
        }

        var remaining = MobileClipboardFiles.maxTotalBytes
        var staged: [StagedReadItem] = []
        staged.reserveCapacity(selected.count)
        var cachedSuggestedNames: [String?]?
        func suggestedName(at index: Int) -> String? {
            if cachedSuggestedNames == nil {
                cachedSuggestedNames = pasteboard.itemSuggestedNames()
            }
            guard let names = cachedSuggestedNames, index >= 0, index < names.count else { return nil }
            return names[index]
        }
        for item in selected {
            guard let raw = pasteboard.data(forPasteboardType: item.typeIdentifier, at: item.index) else {
                completion(MobileServiceResult(status: "denied", message: "Clipboard file access was denied or unavailable."))
                return
            }
            guard !raw.isEmpty, raw.count <= remaining else {
                completion(MobileServiceResult(status: "failed", message: "The clipboard files are invalid or exceed the transfer limits."))
                return
            }
            remaining -= raw.count
            var rawName: String?
            if item.hasFilenameType {
                if let nameData = pasteboard.data(forPasteboardType: MobileClipboardFiles.filenameTypeIdentifier, at: item.index),
                   let decodedName = String(bytes: nameData, encoding: .utf8), !decodedName.isEmpty {
                    rawName = decodedName
                }
            }
            if rawName == nil, let suggested = suggestedName(at: item.index), !suggested.isEmpty {
                rawName = suggested
            }
            if rawName == nil, item.hasURLNameType {
                if let nameData = pasteboard.data(forPasteboardType: MobileClipboardFiles.urlNameTypeIdentifier, at: item.index),
                   let decodedName = String(bytes: nameData, encoding: .utf8), !decodedName.isEmpty {
                    rawName = decodedName
                }
            }
            var explicitMediaType: String?
            if item.hasMediaType,
               let mediaData = pasteboard.data(forPasteboardType: MobileClipboardFiles.mediaTypeIdentifier, at: item.index),
               let decodedMedia = String(bytes: mediaData, encoding: .utf8), !decodedMedia.isEmpty {
                explicitMediaType = decodedMedia
            }
            staged.append(StagedReadItem(
                typeIdentifier: item.typeIdentifier,
                data: raw,
                rawName: rawName,
                explicitMediaType: explicitMediaType
            ))
        }

        let hook = self.onFileValidation
        offMain {
            hook?()
            var documents: [MobileFileExport] = []
            documents.reserveCapacity(staged.count)
            var totalBytes = 0
            var valid = true
            for (index, item) in staged.enumerated() {
                guard !item.data.isEmpty, totalBytes <= MobileClipboardFiles.maxTotalBytes - item.data.count else {
                    valid = false
                    break
                }
                totalBytes += item.data.count
                let mediaType = MobileClipboardFiles.mediaType(
                    forTypeIdentifier: item.typeIdentifier,
                    explicitMediaType: item.explicitMediaType
                )
                let name = MobileClipboardFiles.sanitizeFilename(
                    item.rawName,
                    index: index,
                    mediaType: mediaType,
                    typeIdentifier: item.typeIdentifier
                )
                guard MobileClipboardFiles.isValidFilename(name),
                      MobileClipboardFiles.isValidMediaType(mediaType) else {
                    valid = false
                    break
                }
                documents.append(MobileFileExport(
                    name: name,
                    mediaType: mediaType,
                    data: item.data.base64EncodedString()
                ))
            }
            onMain {
                guard admittedAction, self.isForeground(), isActive() else {
                    completion(MobileServiceResult(status: "cancelled", message: "Clipboard file reads require an active foreground screen action."))
                    return
                }
                guard valid, !documents.isEmpty else {
                    completion(MobileServiceResult(status: "failed", message: "The clipboard files are invalid or exceed the transfer limits."))
                    return
                }
                completion(MobileServiceResult(
                    status: "completed",
                    clipboard: MobileClipboardResult(files: documents)
                ))
            }
        }
    }

    private func performWriteFiles(
        _ request: MobileClipboardRequest,
        admittedAction: Bool,
        allowFiles: Bool,
        isActive: @escaping () -> Bool,
        offMain: @escaping (@escaping () -> Void) -> Void,
        onMain: @escaping (@escaping () -> Void) -> Void,
        completion: @escaping (MobileServiceResult) -> Void
    ) {
        guard allowFiles else {
            completion(MobileServiceResult(status: "unsupported", message: "Clipboard files require the native iOS renderer."))
            return
        }
        guard admittedAction, isForeground(), isActive() else {
            completion(MobileServiceResult(status: "cancelled", message: "Clipboard file writes require an active foreground screen action."))
            return
        }
        guard (request.text ?? "").isEmpty, request.image == nil,
              let files = request.files,
              (1...MobileClipboardFiles.maxFiles).contains(files.count) else {
            completion(MobileServiceResult(status: "failed", message: "The clipboard files are invalid or exceed the transfer limits."))
            return
        }
        let hook = self.onFileValidation
        offMain {
            hook?()
            var remaining = MobileClipboardFiles.maxTotalBytes
            var items: [[String: Data]] = []
            items.reserveCapacity(files.count)
            var valid = true
            for file in files {
                guard remaining > 0,
                      MobileClipboardFiles.isValidFilename(file.name),
                      let normalizedMediaType = MobileClipboardFiles.normalizedBaseMediaType(file.mediaType),
                      let decoded = MobileClipboardPNG.decodeStrictBase64(file.data, maxDecodedBytes: remaining) else {
                    valid = false
                    break
                }
                remaining -= decoded.count
                let typeID = MobileClipboardFiles.typeIdentifier(forMediaType: normalizedMediaType)
                var item: [String: Data] = [
                    typeID: decoded,
                    MobileClipboardFiles.filenameTypeIdentifier: Data(file.name.utf8),
                ]
                if let concrete = MobileClipboardFiles.normalizedConcreteMediaType(normalizedMediaType) {
                    item[MobileClipboardFiles.mediaTypeIdentifier] = Data(concrete.utf8)
                }
                items.append(item)
            }
            onMain {
                guard admittedAction, self.isForeground(), isActive() else {
                    completion(MobileServiceResult(status: "cancelled", message: "Clipboard file writes require an active foreground screen action."))
                    return
                }
                guard valid, !items.isEmpty else {
                    completion(MobileServiceResult(status: "failed", message: "The clipboard files are invalid or exceed the transfer limits."))
                    return
                }
                self.pasteboard.setItems(items)
                completion(MobileServiceResult(status: "completed"))
            }
        }
    }
}
