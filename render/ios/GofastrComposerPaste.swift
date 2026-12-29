import UIKit
import ImageIO
import UniformTypeIdentifiers

/// One explicit paste, held by its composer until Go admits the clipboard read.
final class MobileComposerImagePaste {
    static let id = "composer_paste_image"
    static let imageType = UTType.image.identifier
    private static let maxOriginalBytes: Int64 = 20 << 20
    private let provider: NSItemProvider
    private let current: () -> Bool
    private let work = Progress(totalUnitCount: 1)

    init(provider: NSItemProvider, current: @escaping () -> Bool) {
        self.provider = provider
        self.current = current
    }

    func cancel() {
        work.cancel()
    }

    func load(completion: @escaping (MobileServiceResult) -> Void) -> Progress? {
        precondition(Thread.isMainThread)
        guard !work.isCancelled, current() else {
            completion(MobileServiceResult(status: "cancelled"))
            return nil
        }
        guard let type = MobileMediaPickerPolicy.preferredLoadTypeIdentifier(
            registeredTypeIdentifiers: provider.registeredTypeIdentifiers, allowsPhoto: true, allowsVideo: false,
            conforms: { provider.hasItemConformingToTypeIdentifier($0) }
        ) else {
            completion(MobileServiceResult(status: "unsupported"))
            return nil
        }
        let request = provider.loadFileRepresentation(forTypeIdentifier: type) { [work] url, error in
            let result: MobileServiceResult
            do {
                guard !work.isCancelled else { throw CocoaError(.userCancelled) }
                if let error { throw error }
                guard let url, !Thread.isMainThread else { throw MobileFileAccess.Failure.invalid }
                let image = try MobileFileAccess.withStreamInput(
                    url, allowedExtensions: [], limit: Self.maxOriginalBytes
                ) { handle, size, _, _ in
                    try Self.image(from: handle, size: size, work: work)
                }
                result = MobileServiceResult(status: "completed", clipboard: MobileClipboardResult(files: [image]))
            } catch {
                result = MobileServiceResult(status: MobileFileAccess.status(for: error).rawValue)
            }
            DispatchQueue.main.async {
                completion(!work.isCancelled && self.current() ? result : MobileServiceResult(status: "cancelled"))
            }
        }
        work.cancellationHandler = { [weak request] in request?.cancel() }
        return work
    }

    // Keep ImageIO on the bounded snapshot of the verified descriptor, even
    // if the provider replaces the file while the paste is in progress.
    static func image(from handle: FileHandle, size: Int64, work: Progress) throws -> MobileFileExport {
        precondition(!Thread.isMainThread)
        guard !work.isCancelled else { throw CocoaError(.userCancelled) }
        guard size > 0 else { throw MobileFileAccess.Failure.invalid }
        guard size <= maxOriginalBytes else { throw MobileFileAccess.Failure.tooLarge }
        let length = Int(size)
        var data = Data(capacity: length)
        while data.count < length {
            guard !work.isCancelled else { throw CocoaError(.userCancelled) }
            let count = min(64 << 10, length - data.count)
            guard let chunk = try handle.read(upToCount: count), !chunk.isEmpty else { throw MobileFileAccess.Failure.invalid }
            data.append(chunk)
        }
        guard !work.isCancelled else { throw CocoaError(.userCancelled) }
        guard try handle.seekToEnd() == UInt64(size),
              let source = CGImageSourceCreateWithData(data as CFData, [kCGImageSourceShouldCache: false] as CFDictionary),
              let identifier = CGImageSourceGetType(source) as String?,
              let type = UTType(identifier), type.conforms(to: .image) else { throw MobileFileAccess.Failure.invalid }
        let limit = Int64(MobileClipboardFiles.maxTotalBytes)
        var png = type == .png
        var edge = MobileMediaPick.maxImageDimensionLimit
        while edge >= 512 {
            let request = MobileMediaPick(title: "Paste Image", kinds: ["photo"], maxItems: 1,
                                          maxItemBytes: limit, maxTotalBytes: limit, maxImageDimension: edge)
            do {
                let image = try autoreleasepool {
                    try MobileMediaPickerPolicy.normalizePhoto(
                        source: source, rawMediaType: png ? "image/png" : "image/jpeg", request: request,
                        maxAllowedBytes: limit, isCancelled: { work.isCancelled })
                }
                guard !work.isCancelled else { throw CocoaError(.userCancelled) }
                return MobileFileExport(name: png ? "image.png" : "image.jpg", mediaType: image.mediaType,
                                        data: image.data.base64EncodedString())
            } catch MobileFileAccess.Failure.tooLarge {
                if png { png = false } else { edge /= 2 }
            }
        }
        throw MobileFileAccess.Failure.tooLarge
    }
}
