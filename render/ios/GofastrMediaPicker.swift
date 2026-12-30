import Foundation
import CoreGraphics
import ImageIO
import AVFoundation
import UniformTypeIdentifiers
import Darwin

struct MobileMediaVideoMetadata: Equatable {
    let width: Int
    let height: Int
    let durationMillis: Int64

    static func bounded(durationSeconds: Double, transformedSize: CGSize) -> Self? {
        let millis = (durationSeconds * 1_000).rounded()
        let duration = (1...Double(MobileMediaPick.maxDurationMillis)).contains(millis) ? Int64(millis) : 0
        let width = abs(transformedSize.width).rounded()
        let height = abs(transformedSize.height).rounded()
        let dimensions = 1...CGFloat(MobileMediaPick.maxMediaDimension)
        if dimensions.contains(width), dimensions.contains(height) {
            return Self(width: Int(width), height: Int(height), durationMillis: duration)
        }
        guard duration > 0 else { return nil }
        return Self(width: 0, height: 0, durationMillis: duration)
    }
}

private final class MobileMediaSendableBox<Value>: @unchecked Sendable {
    var value: Value
    init(_ value: Value) { self.value = value }
}

/// Pure media container sniffing, photo validation/normalization, filename
/// sanitation, video metadata probing, and bounded chunked streaming policy for
/// `photos/v1` `"pick-media"`. Matches `device/photos/media.go` 1:1.
enum MobileMediaPickerPolicy {
    static let sniffHeaderBytes = 64
    private static let maxDecodePixels: Int64 = 64_000_000
    private static let jpegQuality: CGFloat = 0.85

    static func contractSupportsMediaPick(
        capabilities: [String: String]?,
        operations: [String: [String]]?,
        advertised: Bool
    ) -> Bool {
        guard advertised,
              capabilities?["photos/v1"] == "available",
              capabilities?["files/v1"] == "available",
              let photoOps = operations?["photos/v1"],
              let fileOps = operations?["files/v1"] else {
            return false
        }
        return photoOps.contains("pick-media") && fileOps.contains("stream")
    }

    static func kindForMediaType(_ mediaType: String) -> String? {
        switch mediaType {
        case "image/jpeg", "image/png", "image/webp":
            return "photo"
        case "video/mp4", "video/quicktime", "video/webm":
            return "video"
        default:
            return nil
        }
    }

    static func canonicalExtension(for mediaType: String) -> String {
        switch mediaType {
        case "image/jpeg": return ".jpg"
        case "image/png": return ".png"
        case "image/webp": return ".webp"
        case "video/mp4": return ".mp4"
        case "video/quicktime": return ".mov"
        case "video/webm": return ".webm"
        default: return ""
        }
    }

    static func extensionMatches(name: String, mediaType: String) -> Bool {
        guard let dot = name.lastIndex(of: "."), dot > name.startIndex else { return false }
        let ext = String(name[dot...]).lowercased()
        switch mediaType {
        case "image/jpeg": return ext == ".jpg" || ext == ".jpeg"
        case "image/png": return ext == ".png"
        case "image/webp": return ext == ".webp"
        case "video/mp4": return ext == ".mp4" || ext == ".m4v"
        case "video/quicktime": return ext == ".mov" || ext == ".qt"
        case "video/webm": return ext == ".webm"
        default: return false
        }
    }

    static func isValidPlainMediaName(_ name: String) -> Bool {
        guard !name.isEmpty,
              name.utf8.count <= 200,
              name.trimmingCharacters(in: .whitespacesAndNewlines) == name,
              name != ".", name != "..",
              !name.contains(".."),
              !name.hasPrefix("."),
              !name.contains("/"), !name.contains("\\"), !name.contains(":"), !name.contains("\0"),
              !name.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) else {
            return false
        }
        return true
    }

    static func sanitizeDisplayName(_ rawName: String?, kind: String, mediaType: String, index: Int) -> String {
        let ext = canonicalExtension(for: mediaType)
        if let rawName, isValidPlainMediaName(rawName) {
            if extensionMatches(name: rawName, mediaType: mediaType) {
                return rawName
            }
            if let dot = rawName.lastIndex(of: "."), dot > rawName.startIndex, !ext.isEmpty {
                let stem = String(rawName[..<dot])
                let candidate = stem + ext
                if isValidPlainMediaName(candidate), extensionMatches(name: candidate, mediaType: mediaType) {
                    return candidate
                }
            } else if !rawName.contains("."), !ext.isEmpty {
                let candidate = rawName + ext
                if isValidPlainMediaName(candidate) {
                    return candidate
                }
            }
        }
        return "\(kind)-\(index + 1)\(ext)"
    }

    /// Sniffs one of the six Go wire-valid media types from a header prefix.
    /// Matches `device/photos/media.go` (`matchesMediaSignature`, `sniffISOFTYP`,
    /// `isWebMHeader`) 1:1. Non-video ISO-BMFF brands (HEIC/HEIF/AVIF/M4A/JP2)
    /// and Matroska / truncated EBML return `nil`.
    static func sniffMediaType(_ header: [UInt8]) -> String? {
        guard !header.isEmpty else { return nil }
        if header.count >= 3, header[0] == 0xFF, header[1] == 0xD8, header[2] == 0xFF {
            return "image/jpeg"
        }
        if header.count >= 8,
           header[0] == 0x89, header[1] == 0x50, header[2] == 0x4E, header[3] == 0x47,
           header[4] == 0x0D, header[5] == 0x0A, header[6] == 0x1A, header[7] == 0x0A {
            return "image/png"
        }
        if header.count >= 12,
           header[0] == 0x52, header[1] == 0x49, header[2] == 0x46, header[3] == 0x46,
           header[8] == 0x57, header[9] == 0x45, header[10] == 0x42, header[11] == 0x50 {
            return "image/webp"
        }
        if let isoType = sniffISOFTYP(header) {
            return isoType
        }
        if isWebMHeader(header) {
            return "video/webm"
        }
        return nil
    }

    static func sniffISOFTYP(_ header: [UInt8]) -> String? {
        guard header.count >= 16,
              header[4] == 0x66, header[5] == 0x74, header[6] == 0x79, header[7] == 0x70 else {
            return nil
        }
        let boxSize = (UInt32(header[0]) << 24)
            | (UInt32(header[1]) << 16)
            | (UInt32(header[2]) << 8)
            | UInt32(header[3])
        guard boxSize >= 16, boxSize <= UInt32(header.count), (boxSize - 16) % 4 == 0 else {
            return nil
        }
        guard isPrintableBrand(header, offset: 8) else { return nil }
        let major = brandString(header, offset: 8)
        let end = Int(boxSize)
        var off = 16
        while off < end {
            if header[off] == 0 && header[off + 1] == 0 && header[off + 2] == 0 && header[off + 3] == 0 {
                off += 4
                continue
            }
            guard isPrintableBrand(header, offset: off) else { return nil }
            if isRejectedISOBMFFBrand(brandString(header, offset: off)) {
                return nil
            }
            off += 4
        }
        if major == "qt  " {
            return "video/quicktime"
        }
        if isRejectedISOBMFFBrand(major) {
            return nil
        }
        if isMP4VideoBrand(major) {
            return "video/mp4"
        }
        return nil
    }

    /// Reports whether `header` begins with a well-formed ISO-BMFF `ftyp` box
    /// whose major brand is a HEIF/HEIC still-image container (for iOS Photos
    /// library normalization to wire-valid JPEG).
    static func isHEIFPhotoHeader(_ header: [UInt8]) -> Bool {
        guard header.count >= 16,
              header[4] == 0x66, header[5] == 0x74, header[6] == 0x79, header[7] == 0x70 else {
            return false
        }
        let boxSize = (UInt32(header[0]) << 24)
            | (UInt32(header[1]) << 16)
            | (UInt32(header[2]) << 8)
            | UInt32(header[3])
        guard boxSize >= 16, boxSize <= UInt32(header.count), (boxSize - 16) % 4 == 0 else {
            return false
        }
        guard isPrintableBrand(header, offset: 8) else { return false }
        let major = brandString(header, offset: 8)
        var off = 16
        while off < Int(boxSize) {
            if header[off] == 0 && header[off + 1] == 0 && header[off + 2] == 0 && header[off + 3] == 0 {
                off += 4
                continue
            }
            guard isPrintableBrand(header, offset: off) else { return false }
            off += 4
        }
        return isHEIFPhotoBrand(major)
    }

    private static func isHEIFPhotoBrand(_ brand: String) -> Bool {
        switch brand {
        case "heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs",
             "mif1", "msf1", "miaf":
            return true
        default:
            return false
        }
    }

    private static func isPrintableBrand(_ data: [UInt8], offset: Int) -> Bool {
        guard offset + 4 <= data.count else { return false }
        for i in offset..<(offset + 4) {
            if data[i] < 0x20 || data[i] > 0x7E { return false }
        }
        return true
    }

    private static func brandString(_ data: [UInt8], offset: Int) -> String {
        String(decoding: data[offset..<(offset + 4)], as: UTF8.self)
    }

    private static func isRejectedISOBMFFBrand(_ brand: String) -> Bool {
        switch brand {
        case "heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs",
             "mif1", "msf1", "miaf", "avif", "avis",
             "M4A ", "m4a ", "M4B ", "m4b ", "M4P ", "m4p ", "f4a ", "f4b ", "F4A ", "F4B ",
             "jp2 ", "jpx ", "jpm ", "jxl ":
            return true
        default:
            return false
        }
    }

    private static func isMP4VideoBrand(_ brand: String) -> Bool {
        switch brand {
        case "isom", "iso2", "iso3", "iso4", "iso5", "iso6", "iso7", "iso8", "iso9",
             "mp41", "mp42", "avc1", "M4V ", "m4v ", "f4v ", "F4V ",
             "3gp4", "3gp5", "3gp6", "3gp7", "3g2a",
             "mp71", "dash", "msdh", "msix", "msnv", "MSNV",
             "ndas", "ndsc", "ndsh", "ndsm", "ndsp", "ndss",
             "ndxc", "ndxh", "ndxm", "ndxp", "ndxs":
            return true
        default:
            return false
        }
    }

    static func isWebMHeader(_ header: [UInt8]) -> Bool {
        guard header.count >= 6,
              header[0] == 0x1A, header[1] == 0x45, header[2] == 0xDF, header[3] == 0xA3 else {
            return false
        }
        guard let (headerSize, startPos) = readEBMLVintSize(header, pos: 4, limit: header.count),
              headerSize > 0,
              headerSize <= UInt64(header.count - startPos) else {
            return false
        }
        let headerEnd = startPos + Int(headerSize)
        var pos = startPos
        var sawDocType = false
        while pos < headerEnd {
            guard let (elemID, afterID) = readEBMLElementID(header, pos: pos, limit: headerEnd) else {
                return false
            }
            guard let (elemSize, afterSize) = readEBMLVintSize(header, pos: afterID, limit: headerEnd),
                  elemSize <= UInt64(headerEnd - afterSize) else {
                return false
            }
            let payloadEnd = afterSize + Int(elemSize)
            if elemID == 0x4282 {
                if sawDocType || elemSize != 4 ||
                    header[afterSize] != 0x77 ||
                    header[afterSize + 1] != 0x65 ||
                    header[afterSize + 2] != 0x62 ||
                    header[afterSize + 3] != 0x6D {
                    return false
                }
                sawDocType = true
            }
            pos = payloadEnd
        }
        return pos == headerEnd && sawDocType
    }

    private static func readEBMLElementID(_ data: [UInt8], pos: Int, limit: Int) -> (UInt32, Int)? {
        guard pos < limit else { return nil }
        let first = data[pos]
        let width: Int
        if first & 0x80 != 0 { width = 1 }
        else if first & 0x40 != 0 { width = 2 }
        else if first & 0x20 != 0 { width = 3 }
        else if first & 0x10 != 0 { width = 4 }
        else { return nil }
        guard pos + width <= limit else { return nil }
        var id: UInt32 = 0
        for i in 0..<width {
            id = (id << 8) | UInt32(data[pos + i])
        }
        let dataMask = (UInt32(1) << (7 * width)) - 1
        if (id & dataMask) == 0 || (id & dataMask) == dataMask {
            return nil
        }
        return (id, pos + width)
    }

    private static func readEBMLVintSize(_ data: [UInt8], pos: Int, limit: Int) -> (UInt64, Int)? {
        guard pos < limit else { return nil }
        let first = data[pos]
        guard first != 0 else { return nil }
        var width = 1
        var mask: UInt8 = 0x80
        while (first & mask) == 0 {
            mask >>= 1
            width += 1
        }
        guard pos + width <= limit else { return nil }
        var val = UInt64(first & (mask - 1))
        for i in 1..<width {
            val = (val << 8) | UInt64(data[pos + i])
        }
        let unknown = (UInt64(1) << (7 * width)) - 1
        if val == unknown {
            return nil
        }
        return (val, pos + width)
    }

    static func parseWebPDimensions(_ b: [UInt8]) -> (width: Int, height: Int)? {
        guard b.count >= 20,
              b[0] == 0x52, b[1] == 0x49, b[2] == 0x46, b[3] == 0x46,
              b[8] == 0x57, b[9] == 0x45, b[10] == 0x42, b[11] == 0x50 else {
            return nil
        }
        let chunk = String(decoding: b[12..<16], as: UTF8.self)
        let w: Int
        let h: Int
        switch chunk {
        case "VP8X":
            guard b.count >= 30 else { return nil }
            w = 1 + (Int(b[24]) | (Int(b[25]) << 8) | (Int(b[26]) << 16))
            h = 1 + (Int(b[27]) | (Int(b[28]) << 8) | (Int(b[29]) << 16))
        case "VP8L":
            guard b.count >= 25, b[20] == 0x2F else { return nil }
            let bits = UInt32(b[21]) | (UInt32(b[22]) << 8) | (UInt32(b[23]) << 16) | (UInt32(b[24]) << 24)
            w = Int(bits & 0x3FFF) + 1
            h = Int((bits >> 14) & 0x3FFF) + 1
        case "VP8 ":
            guard b.count >= 30, b[23] == 0x9D, b[24] == 0x01, b[25] == 0x2A else { return nil }
            let wRaw = UInt16(b[26]) | (UInt16(b[27]) << 8)
            let hRaw = UInt16(b[28]) | (UInt16(b[29]) << 8)
            w = Int(wRaw & 0x3FFF)
            h = Int(hRaw & 0x3FFF)
        default:
            return nil
        }
        guard (1...MobileMediaPick.maxMediaDimension).contains(w),
              (1...MobileMediaPick.maxMediaDimension).contains(h) else {
            return nil
        }
        return (w, h)
    }

    static func preferredLoadTypeIdentifier(
        registeredTypeIdentifiers: [String],
        allowsPhoto: Bool,
        allowsVideo: Bool,
        conforms: (String) -> Bool
    ) -> String? {
        if allowsVideo {
            if let explicitVideo = registeredTypeIdentifiers.first(where: {
                guard let ut = UTType($0) else { return false }
                return ut.conforms(to: .movie) || ut.conforms(to: .video)
            }) {
                return explicitVideo
            }
        }
        if allowsPhoto {
            if let explicitPhoto = registeredTypeIdentifiers.first(where: {
                guard let ut = UTType($0) else { return false }
                return ut.conforms(to: .image)
            }) {
                return explicitPhoto
            }
        }
        if allowsVideo && conforms(UTType.movie.identifier) {
            return UTType.movie.identifier
        }
        if allowsPhoto && conforms(UTType.image.identifier) {
            return UTType.image.identifier
        }
        return nil
    }

    static func normalizePhoto(
        at url: URL,
        rawMediaType: String?,
        request: MobileMediaPick,
        maxAllowedBytes: Int64,
        isCancelled: () -> Bool = { false }
    ) throws -> (data: Data, mediaType: String, width: Int, height: Int) {
        precondition(!Thread.isMainThread)
        if isCancelled() { throw CocoaError(.userCancelled) }
        guard maxAllowedBytes >= 1 else { throw MobileFileAccess.Failure.tooLarge }
        guard let source = CGImageSourceCreateWithURL(url as CFURL, [kCGImageSourceShouldCache: false] as CFDictionary) else {
            throw MobileFileAccess.Failure.invalid
        }
        return try normalizePhoto(source: source, rawMediaType: rawMediaType, request: request,
                                  maxAllowedBytes: maxAllowedBytes, isCancelled: isCancelled)
    }

    static func normalizePhoto(
        source: CGImageSource,
        rawMediaType: String?,
        request: MobileMediaPick,
        maxAllowedBytes: Int64,
        isCancelled: () -> Bool
    ) throws -> (data: Data, mediaType: String, width: Int, height: Int) {
        precondition(!Thread.isMainThread)
        if isCancelled() { throw CocoaError(.userCancelled) }
        guard maxAllowedBytes >= 1 else { throw MobileFileAccess.Failure.tooLarge }
        guard CGImageSourceGetCount(source) > 0,
              CGImageSourceGetStatusAtIndex(source, 0) == .statusComplete,
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let rawWidth = (properties[kCGImagePropertyPixelWidth] as? NSNumber)?.intValue,
              let rawHeight = (properties[kCGImagePropertyPixelHeight] as? NSNumber)?.intValue,
              (1...MobileMediaPick.maxMediaDimension).contains(rawWidth),
              (1...MobileMediaPick.maxMediaDimension).contains(rawHeight) else {
            throw MobileFileAccess.Failure.invalid
        }
        let targetCap = request.effectiveMaxImageDimension > 0
            ? request.effectiveMaxImageDimension
            : MobileMediaPick.maxMediaDimension
        if request.effectiveMaxImageDimension == 0 && Int64(rawWidth) * Int64(rawHeight) > maxDecodePixels {
            throw MobileFileAccess.Failure.tooLarge
        }
        if isCancelled() { throw CocoaError(.userCancelled) }
        guard let decoded = CGImageSourceCreateThumbnailAtIndex(source, 0, [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: targetCap,
            kCGImageSourceShouldCacheImmediately: true
        ] as CFDictionary) else {
            throw MobileFileAccess.Failure.invalid
        }
        let width = decoded.width
        let height = decoded.height
        guard (1...targetCap).contains(width),
              (1...targetCap).contains(height),
              (1...MobileMediaPick.maxMediaDimension).contains(width),
              (1...MobileMediaPick.maxMediaDimension).contains(height) else {
            throw MobileFileAccess.Failure.invalid
        }
        if isCancelled() { throw CocoaError(.userCancelled) }
        let keepPNG = rawMediaType == "image/png"
        guard let colorSpace = CGColorSpace(name: CGColorSpace.sRGB) else {
            throw MobileFileAccess.Failure.invalid
        }
        let bitmapInfo: UInt32 = keepPNG
            ? CGImageAlphaInfo.premultipliedLast.rawValue
            : CGImageAlphaInfo.noneSkipLast.rawValue
        guard let context = CGContext(
            data: nil,
            width: width,
            height: height,
            bitsPerComponent: 8,
            bytesPerRow: 0,
            space: colorSpace,
            bitmapInfo: bitmapInfo
        ) else {
            throw MobileFileAccess.Failure.invalid
        }
        if !keepPNG {
            context.setFillColor(CGColor(gray: 1, alpha: 1))
            context.fill(CGRect(x: 0, y: 0, width: width, height: height))
        }
        context.interpolationQuality = .high
        context.draw(decoded, in: CGRect(x: 0, y: 0, width: width, height: height))
        guard let stripped = context.makeImage() else {
            throw MobileFileAccess.Failure.invalid
        }
        if isCancelled() { throw CocoaError(.userCancelled) }
        let outputType: String = keepPNG ? "image/png" : "image/jpeg"
        let utType: String = keepPNG ? UTType.png.identifier : UTType.jpeg.identifier
        let encoded = try autoreleasepool { () throws -> Data in
            let buffer = NSMutableData()
            guard let destination = CGImageDestinationCreateWithData(buffer, utType as CFString, 1, nil) else {
                throw MobileFileAccess.Failure.invalid
            }
            let options: CFDictionary? = keepPNG
                ? nil
                : ([kCGImageDestinationLossyCompressionQuality: jpegQuality] as CFDictionary)
            CGImageDestinationAddImage(destination, stripped, options)
            guard CGImageDestinationFinalize(destination) else {
                throw MobileFileAccess.Failure.invalid
            }
            return buffer as Data
        }
        if isCancelled() { throw CocoaError(.userCancelled) }
        guard !encoded.isEmpty, Int64(encoded.count) <= maxAllowedBytes else {
            throw MobileFileAccess.Failure.tooLarge
        }
        let sniff = Array(encoded.prefix(sniffHeaderBytes))
        guard sniffMediaType(sniff) == outputType else {
            throw MobileFileAccess.Failure.invalid
        }
        return (encoded, outputType, width, height)
    }

    static func probeVideoMetadata(at url: URL) -> MobileMediaVideoMetadata? {
        precondition(!Thread.isMainThread)
        #if os(macOS)
        guard #available(macOS 13.0, *) else { return nil }
        #endif
        let asset = AVURLAsset(url: url, options: [AVURLAssetPreferPreciseDurationAndTimingKey: false])
        let semaphore = DispatchSemaphore(value: 0)
        let box = MobileMediaSendableBox<MobileMediaVideoMetadata?>(nil)
        let task = Task.detached(priority: .userInitiated) {
            defer { semaphore.signal() }
            var durationSeconds = 0.0
            if let duration = try? await asset.load(.duration), duration.isNumeric {
                durationSeconds = duration.seconds
            }
            var transformedSize = CGSize.zero
            if let tracks = try? await asset.loadTracks(withMediaType: .video), let track = tracks.first,
               let (naturalSize, preferredTransform) = try? await track.load(.naturalSize, .preferredTransform) {
                transformedSize = naturalSize.applying(preferredTransform)
            }
            box.value = MobileMediaVideoMetadata.bounded(durationSeconds: durationSeconds, transformedSize: transformedSize)
        }
        if semaphore.wait(timeout: .now() + .seconds(2)) == .timedOut {
            task.cancel()
            return nil
        }
        return box.value
    }

    /// Validates and streams one picked media file directly into `stream`
    /// (`iosfilebind`). Must run strictly off the main thread and BEFORE any
    /// `NSItemProvider.loadFileRepresentation` completion handler returns.
    static func processMediaFile(
        at url: URL,
        suggestedName: String?,
        index: Int,
        request: MobileMediaPick,
        stream: MobileFileStream,
        remainingTotalBytes: Int64,
        videoMetadataProber: (URL) -> MobileMediaVideoMetadata? = probeVideoMetadata
    ) throws -> MobileMediaItem {
        precondition(!Thread.isMainThread)
        guard !stream.isCancelled else { throw CocoaError(.userCancelled) }
        guard url.isFileURL, request.isValid, remainingTotalBytes >= 1 else {
            throw MobileFileAccess.Failure.invalid
        }
        let maxAllowedBytes = min(request.maxItemBytes, remainingTotalBytes)
        let descriptor = url.withUnsafeFileSystemRepresentation { path in
            path.map { Darwin.open($0, O_RDONLY | O_NOFOLLOW | O_NONBLOCK) } ?? -1
        }
        guard descriptor >= 0 else {
            let code = errno
            if code == ELOOP { throw MobileFileAccess.Failure.unsupported }
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(code))
        }
        defer { Darwin.close(descriptor) }
        var info = stat()
        guard fstat(descriptor, &info) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        guard info.st_mode & S_IFMT == S_IFREG else {
            throw MobileFileAccess.Failure.unsupported
        }
        let fileSize = Int64(info.st_size)
        guard fileSize > 0 else {
            throw MobileFileAccess.Failure.invalid
        }

        let targetSniff = min(sniffHeaderBytes, Int(min(fileSize, Int64(sniffHeaderBytes))))
        var sniff = [UInt8]()
        sniff.reserveCapacity(targetSniff)
        var scratch = [UInt8](repeating: 0, count: targetSniff)
        while sniff.count < targetSniff {
            if stream.isCancelled { throw CocoaError(.userCancelled) }
            let want = targetSniff - sniff.count
            let count = scratch.withUnsafeMutableBytes { raw -> Int in
                Darwin.read(descriptor, raw.baseAddress!, want)
            }
            if count < 0 {
                let code = errno
                if code == EINTR { continue }
                throw NSError(domain: NSPOSIXErrorDomain, code: Int(code))
            }
            if count == 0 { break }
            sniff.append(contentsOf: scratch[0..<count])
        }
        guard !sniff.isEmpty else {
            throw MobileFileAccess.Failure.invalid
        }

        let sniffed = sniffMediaType(sniff)
        let candidateName = suggestedName ?? url.lastPathComponent

        if let mediaType = sniffed, kindForMediaType(mediaType) == "video" {
            guard request.allowsVideo else {
                throw MobileFileAccess.Failure.unsupported
            }
            guard fileSize <= maxAllowedBytes else {
                throw MobileFileAccess.Failure.tooLarge
            }
            let name = sanitizeDisplayName(candidateName, kind: "video", mediaType: mediaType, index: index)
            let copied = try stream.importValidatedDescriptorWithPrefix(
                descriptor,
                prefix: sniff,
                name: name,
                mediaType: mediaType,
                expectedSize: fileSize,
                maxBytes: maxAllowedBytes
            )
            if stream.isCancelled { throw CocoaError(.userCancelled) }
            var width = 0
            var height = 0
            var durationMillis: Int64 = 0
            if let meta = videoMetadataProber(url) {
                if (1...MobileMediaPick.maxMediaDimension).contains(meta.width),
                   (1...MobileMediaPick.maxMediaDimension).contains(meta.height) {
                    width = meta.width
                    height = meta.height
                }
                if meta.durationMillis > 0 && meta.durationMillis <= MobileMediaPick.maxDurationMillis {
                    durationMillis = meta.durationMillis
                }
            }
            return MobileMediaItem(
                kind: "video",
                name: name,
                mediaType: mediaType,
                size: copied,
                width: width,
                height: height,
                durationMillis: durationMillis
            )
        }

        if sniffed == "image/webp" {
            guard request.allowsPhoto else {
                throw MobileFileAccess.Failure.unsupported
            }
            guard let dims = parseWebPDimensions(sniff) else {
                throw MobileFileAccess.Failure.invalid
            }
            let cap = request.effectiveMaxImageDimension
            if cap > 0 && (dims.width > cap || dims.height > cap) {
                guard fileSize <= MobileMediaPick.maxMediaItemBytes else {
                    throw MobileFileAccess.Failure.tooLarge
                }
                let normalized = try normalizePhoto(
                    at: url,
                    rawMediaType: "image/webp",
                    request: request,
                    maxAllowedBytes: maxAllowedBytes,
                    isCancelled: { stream.isCancelled }
                )
                let name = sanitizeDisplayName(candidateName, kind: "photo", mediaType: normalized.mediaType, index: index)
                let copied = try stream.importValidatedMemoryData(
                    normalized.data,
                    name: name,
                    mediaType: normalized.mediaType,
                    maxBytes: maxAllowedBytes
                )
                return MobileMediaItem(
                    kind: "photo",
                    name: name,
                    mediaType: normalized.mediaType,
                    size: copied,
                    width: normalized.width,
                    height: normalized.height
                )
            }
            guard fileSize <= maxAllowedBytes else {
                throw MobileFileAccess.Failure.tooLarge
            }
            let name = sanitizeDisplayName(candidateName, kind: "photo", mediaType: "image/webp", index: index)
            let copied = try stream.importValidatedDescriptorWithPrefix(
                descriptor,
                prefix: sniff,
                name: name,
                mediaType: "image/webp",
                expectedSize: fileSize,
                maxBytes: maxAllowedBytes
            )
            return MobileMediaItem(
                kind: "photo",
                name: name,
                mediaType: "image/webp",
                size: copied,
                width: dims.width,
                height: dims.height
            )
        }

        if sniffed == "image/jpeg" || sniffed == "image/png" || isHEIFPhotoHeader(sniff) {
            guard request.allowsPhoto else {
                throw MobileFileAccess.Failure.unsupported
            }
            guard fileSize <= MobileMediaPick.maxMediaItemBytes else {
                throw MobileFileAccess.Failure.tooLarge
            }
            let normalized = try normalizePhoto(
                at: url,
                rawMediaType: sniffed,
                request: request,
                maxAllowedBytes: maxAllowedBytes,
                isCancelled: { stream.isCancelled }
            )
            let name = sanitizeDisplayName(candidateName, kind: "photo", mediaType: normalized.mediaType, index: index)
            let copied = try stream.importValidatedMemoryData(
                normalized.data,
                name: name,
                mediaType: normalized.mediaType,
                maxBytes: maxAllowedBytes
            )
            return MobileMediaItem(
                kind: "photo",
                name: name,
                mediaType: normalized.mediaType,
                size: copied,
                width: normalized.width,
                height: normalized.height
            )
        }

        throw MobileFileAccess.Failure.unsupported
    }

    static func status(for error: Error) -> MobileFileStatus {
        var underlying = error as NSError
        for _ in 0..<8 {
            if underlying.domain == NSCocoaErrorDomain, underlying.code == CocoaError.userCancelled.rawValue {
                return .cancelled
            }
            if underlying.domain == NSURLErrorDomain, underlying.code == NSURLErrorCancelled {
                return .cancelled
            }
            guard let next = underlying.userInfo[NSUnderlyingErrorKey] as? NSError else { break }
            underlying = next
        }
        return MobileFileAccess.status(for: error)
    }
}

#if canImport(UIKit)
import UIKit
import PhotosUI

/// Abstraction over a `PHPickerResult`'s `NSItemProvider` for deterministic
/// testing of ordered selection, temporary-file lifetime, and off-main reads.
struct MobileMediaPickerItem {
    let registeredTypeIdentifiers: [String]
    let suggestedName: String?
    let conformsToTypeIdentifier: (String) -> Bool
    let loadFileRepresentation: (String, @escaping (URL?, Error?) -> Void) -> Progress?

    init(
        registeredTypeIdentifiers: [String],
        suggestedName: String?,
        conformsToTypeIdentifier: @escaping (String) -> Bool,
        loadFileRepresentation: @escaping (String, @escaping (URL?, Error?) -> Void) -> Progress?
    ) {
        self.registeredTypeIdentifiers = registeredTypeIdentifiers
        self.suggestedName = suggestedName
        self.conformsToTypeIdentifier = conformsToTypeIdentifier
        self.loadFileRepresentation = loadFileRepresentation
    }

    init(provider: NSItemProvider) {
        self.registeredTypeIdentifiers = provider.registeredTypeIdentifiers
        self.suggestedName = provider.suggestedName
        self.conformsToTypeIdentifier = { provider.hasItemConformingToTypeIdentifier($0) }
        self.loadFileRepresentation = { typeIdentifier, completion in
            provider.loadFileRepresentation(forTypeIdentifier: typeIdentifier, completionHandler: completion)
        }
    }
}

protocol MobileMediaPickerPresenting: AnyObject {
    func presentMediaPicker(
        request: MobileMediaPick,
        from source: UIViewController,
        onSelect: @escaping ([MobileMediaPickerItem]) -> Void,
        onCancel: @escaping () -> Void
    ) -> UIViewController?
}

final class MobileSystemMediaPickerPresenter: NSObject, MobileMediaPickerPresenting,
                                              PHPickerViewControllerDelegate, UIAdaptivePresentationControllerDelegate {
    private var onSelect: (([MobileMediaPickerItem]) -> Void)?
    private var onCancel: (() -> Void)?
    private weak var presented: PHPickerViewController?
    private var delivered = false

    static func configuration(for request: MobileMediaPick) -> PHPickerConfiguration {
        var configuration = PHPickerConfiguration()
        configuration.selection = .ordered
        configuration.selectionLimit = request.maxItems
        configuration.preferredAssetRepresentationMode = .current
        if request.allowsPhoto && request.allowsVideo {
            configuration.filter = .any(of: [.images, .videos])
        } else if request.allowsPhoto {
            configuration.filter = .images
        } else {
            configuration.filter = .videos
        }
        return configuration
    }

    func presentMediaPicker(
        request: MobileMediaPick,
        from source: UIViewController,
        onSelect: @escaping ([MobileMediaPickerItem]) -> Void,
        onCancel: @escaping () -> Void
    ) -> UIViewController? {
        precondition(Thread.isMainThread)
        let picker = PHPickerViewController(configuration: Self.configuration(for: request))
        picker.delegate = self
        picker.title = request.title
        picker.view.accessibilityIdentifier = "native.media-picker"
        picker.view.accessibilityViewIsModal = true
        self.onSelect = onSelect
        self.onCancel = onCancel
        self.presented = picker
        self.delivered = false
        source.present(picker, animated: true) { [weak self] in
            picker.presentationController?.delegate = self
        }
        return picker
    }

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        guard presented === picker, !delivered else { return }
        delivered = true
        picker.delegate = nil
        picker.presentationController?.delegate = nil
        let select = onSelect
        let cancel = onCancel
        onSelect = nil
        onCancel = nil
        if results.isEmpty {
            cancel?()
        } else {
            select?(results.map { MobileMediaPickerItem(provider: $0.itemProvider) })
        }
    }

    func presentationControllerShouldDismiss(_ presentationController: UIPresentationController) -> Bool {
        !delivered
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        guard presented === presentationController.presentedViewController, !delivered else { return }
        delivered = true
        presented?.delegate = nil
        let cancel = onCancel
        onSelect = nil
        onCancel = nil
        cancel?()
    }
}

/// Foreground task implementing `photos/v1` `"pick-media"` on native iOS UIKit
/// via `PHPickerViewController` (or an injected presenter seam) and `iosfilebind`.
final class MobileMediaPickTask: NSObject, MobileStreamForegroundTask {
    let identifier: String
    private let request: MobileMediaPick
    private weak var source: UIViewController?
    private let focus: MobileForegroundFocus
    private let queue: DispatchQueue
    private let stream: MobileFileStream
    private let presenter: MobileMediaPickerPresenting
    private let videoMetadataProber: (URL) -> MobileMediaVideoMetadata?
    private let submission: (MobileFileResult) -> Void
    private var controller: UIViewController?
    private var activeProgress: Progress?
    private var state = MobileFileTaskState()

    init(
        _ request: MobileMediaPick,
        identifier: String,
        source: UIViewController,
        focus: MobileForegroundFocus,
        fileStreams: GofastrIOSFileStreams,
        scratchDirectory: String = FileManager.default.temporaryDirectory.path,
        queue: DispatchQueue = DispatchQueue(label: "gofastr.native.media-picker", qos: .userInitiated),
        presenter: MobileMediaPickerPresenting? = nil,
        videoMetadataProber: ((URL) -> MobileMediaVideoMetadata?)? = nil,
        respond: @escaping (MobileFileResult) -> Void
    ) {
        self.request = request
        self.identifier = identifier
        self.source = source
        self.focus = focus
        self.queue = queue
        self.stream = MobileFileStream(fileStreams, id: identifier, directory: scratchDirectory)
        self.presenter = presenter ?? MobileSystemMediaPickerPresenter()
        self.videoMetadataProber = videoMetadataProber ?? MobileMediaPickerPolicy.probeVideoMetadata
        self.submission = respond
        super.init()
    }

    deinit {
        activeProgress?.cancel()
        stream.cancel()
        stream.discard()
    }

    func isStreamOwned(by controller: UIViewController) -> Bool {
        source === controller
    }

    func suspendForBackground() {
        guard state.phase != .reported else { return }
        cancelStream()
    }

    func cancelStream() {
        guard state.phase != .finished else { return }
        cancelAndReport(.cancelled)
    }

    func show() {
        precondition(Thread.isMainThread)
        guard request.isValid,
              let source,
              source.viewIfLoaded?.window != nil,
              source.presentedViewController == nil else {
            cancelAndReport(.failed)
            return
        }
        guard state.present() else { return }
        let presented = presenter.presentMediaPicker(
            request: request,
            from: source,
            onSelect: { [weak self] items in
                DispatchQueue.main.async { self?.didSelect(items) }
            },
            onCancel: { [weak self] in
                DispatchQueue.main.async { self?.didCancel() }
            }
        )
        if let presented {
            controller = presented
        } else if state.phase == .presented {
            cancelAndReport(.failed)
        }
    }

    private func didCancel() {
        guard state.receive() else { return }
        cancelAndReport(.cancelled)
    }

    private func didSelect(_ items: [MobileMediaPickerItem]) {
        guard state.receive() else { return }
        guard !items.isEmpty else {
            cancelAndReport(.cancelled)
            return
        }
        guard items.count <= request.maxItems else {
            cancelAndReport(.failed)
            return
        }
        controller?.isModalInPresentation = true
        processItem(at: 0, items: items, remainingTotal: request.maxTotalBytes, collected: [])
    }

    private func processItem(
        at index: Int,
        items: [MobileMediaPickerItem],
        remainingTotal: Int64,
        collected: [MobileMediaItem]
    ) {
        precondition(Thread.isMainThread)
        guard state.phase == .reading, !stream.isCancelled, source?.viewIfLoaded?.window != nil else {
            cancelAndReport(.cancelled)
            return
        }
        if index >= items.count {
            let finalItems = collected
            let stream = self.stream
            queue.async { [weak self] in
                let status: MobileFileStatus
                do {
                    try stream.finishMultiImport()
                    status = stream.isCancelled ? .cancelled : .completed
                } catch {
                    stream.discard()
                    status = stream.isCancelled ? .cancelled : MobileMediaPickerPolicy.status(for: error)
                }
                DispatchQueue.main.async {
                    guard let self, self.state.phase == .reading else { return }
                    guard self.source?.viewIfLoaded?.window != nil, !stream.isCancelled, status == .completed else {
                        self.cancelAndReport(status == .completed ? .cancelled : status)
                        return
                    }
                    self.report(MobileFileResult(status: .completed, media: MobileMediaPickResult(items: finalItems)))
                }
            }
            return
        }

        let item = items[index]
        guard let typeIdentifier = MobileMediaPickerPolicy.preferredLoadTypeIdentifier(
            registeredTypeIdentifiers: item.registeredTypeIdentifiers,
            allowsPhoto: request.allowsPhoto,
            allowsVideo: request.allowsVideo,
            conforms: item.conformsToTypeIdentifier
        ) else {
            cancelAndReport(.unsupported)
            return
        }

        let request = self.request
        let stream = self.stream
        let suggestedName = item.suggestedName
        let prober = self.videoMetadataProber
        let progress = item.loadFileRepresentation(typeIdentifier) { [weak self] url, error in
            // Read, validate, normalize, probe, and stream completely BEFORE this
            // handler returns: iOS deletes provider temporary files on return.
            let outcome = Result<MobileMediaItem, Error> {
                if stream.isCancelled { throw CocoaError(.userCancelled) }
                if let error { throw error }
                guard let url, !Thread.isMainThread else { throw MobileFileAccess.Failure.invalid }
                return try autoreleasepool {
                    try MobileMediaPickerPolicy.processMediaFile(
                        at: url,
                        suggestedName: suggestedName,
                        index: index,
                        request: request,
                        stream: stream,
                        remainingTotalBytes: remainingTotal,
                        videoMetadataProber: prober
                    )
                }
            }
            DispatchQueue.main.async {
                guard let self, self.state.phase == .reading else { return }
                self.activeProgress = nil
                guard self.source?.viewIfLoaded?.window != nil, !stream.isCancelled else {
                    self.cancelAndReport(.cancelled)
                    return
                }
                switch outcome {
                case .success(let mediaItem):
                    var nextCollected = collected
                    nextCollected.append(mediaItem)
                    let nextRemaining = remainingTotal - mediaItem.size
                    guard nextRemaining >= 0 else {
                        self.cancelAndReport(.failed)
                        return
                    }
                    self.processItem(at: index + 1, items: items, remainingTotal: nextRemaining, collected: nextCollected)
                case .failure(let err):
                    let status: MobileFileStatus = stream.isCancelled ? .cancelled : MobileMediaPickerPolicy.status(for: err)
                    self.cancelAndReport(status)
                }
            }
        }
        if state.phase == .reading {
            activeProgress = progress
        } else {
            progress?.cancel()
        }
    }

    private func cancelAndReport(_ status: MobileFileStatus) {
        activeProgress?.cancel()
        activeProgress = nil
        stream.cancel()
        stream.discard()
        report(MobileFileResult(status: status))
    }

    private func report(_ result: MobileFileResult) {
        precondition(Thread.isMainThread)
        guard state.report() else { return }
        controller?.isModalInPresentation = true
        activeProgress?.cancel()
        activeProgress = nil
        if result.status != .completed {
            stream.cancel()
            stream.discard()
        }
        submission(result)
    }

    func finish(restoreFocus: Bool, completion: @escaping () -> Void) {
        precondition(Thread.isMainThread)
        state.finish()
        activeProgress?.cancel()
        activeProgress = nil
        stream.cancel()
        stream.discard()
        (controller as? PHPickerViewController)?.delegate = nil
        controller?.presentationController?.delegate = nil
        MobileForegroundDismissal.dismiss(controller) { [self] in
            controller = nil
            if restoreFocus { focus.restore(source) }
            completion()
        }
    }
}
#endif
