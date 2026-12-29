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

    init(provider: NSItemProvider?, current: @escaping () -> Bool) {
        self.provider = provider
        self.current = current
    }

    func load(completion: @escaping (MobileServiceResult) -> Void) -> Progress? {
        precondition(Thread.isMainThread)
        guard current() else {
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
        return source.loadFileRepresentation(forTypeIdentifier: type) { url, error in
            let result: MobileServiceResult
            do {
                if let error { throw error }
                guard let url, !Thread.isMainThread else { throw MobileFileAccess.Failure.invalid }
                let image = try Self.image(at: url)
                result = MobileServiceResult(status: "completed", clipboard: MobileClipboardResult(files: [image]))
            } catch {
                result = MobileServiceResult(status: MobileFileAccess.status(for: error).rawValue)
            }
            DispatchQueue.main.async {
                completion(self.current() ? result : MobileServiceResult(status: "cancelled"))
            }
        }
    }

    private static func image(at url: URL) throws -> MobileFileExport {
        try MobileFileAccess.withStreamInput(url, allowedExtensions: [], limit: maxOriginalBytes) { _, size, _, _ in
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
                            at: url, rawMediaType: png ? "image/png" : "image/jpeg", request: request, maxAllowedBytes: limit)
                    }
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
