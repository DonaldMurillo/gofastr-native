import UIKit
import ImageIO
import UniformTypeIdentifiers

/// One explicit paste, held by its composer until Go admits the clipboard read.
final class MobileComposerImagePaste {
    static let id = "composer_paste_image"
    static let imageType = UTType.image.identifier
    private static let maxOriginalBytes: Int64 = 20 << 20
    private let provider: NSItemProvider?
    private let current: () -> Bool
    private let work = Progress(totalUnitCount: 1)

    init(provider: NSItemProvider?, current: @escaping () -> Bool) {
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
        // The native text edit menu supplies its own provider. Only the explicit
        // accessory menu action needs to ask the system for one.
        let source: NSItemProvider
        if let provider {
            source = provider
        } else {
            let board = UIPasteboard.general
            guard board.numberOfItems == 1, board.hasImages else {
                completion(MobileServiceResult(status: "unsupported"))
                return nil
            }
            guard let item = board.itemProviders.first else {
                completion(MobileServiceResult(status: "denied"))
                return nil
            }
            source = item
        }
        guard let type = MobileMediaPickerPolicy.preferredLoadTypeIdentifier(
            registeredTypeIdentifiers: source.registeredTypeIdentifiers, allowsPhoto: true, allowsVideo: false,
            conforms: { source.hasItemConformingToTypeIdentifier($0) }
        ) else {
            completion(MobileServiceResult(status: "unsupported"))
            return nil
        }
        let request = source.loadFileRepresentation(forTypeIdentifier: type) { [work] url, error in
            let result: MobileServiceResult
            do {
                guard !work.isCancelled else { throw CocoaError(.userCancelled) }
                if let error { throw error }
                guard let url, !Thread.isMainThread else { throw MobileFileAccess.Failure.invalid }
                let image = try Self.image(at: url, work: work)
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

    private static func image(at url: URL, work: Progress) throws -> MobileFileExport {
        try MobileFileAccess.withStreamInput(url, allowedExtensions: [], limit: maxOriginalBytes) { _, size, _, _ in
            guard !work.isCancelled else { throw CocoaError(.userCancelled) }
            guard size > 0,
                  let source = CGImageSourceCreateWithURL(url as CFURL, [kCGImageSourceShouldCache: false] as CFDictionary),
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
                            at: url, rawMediaType: png ? "image/png" : "image/jpeg", request: request,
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
}
