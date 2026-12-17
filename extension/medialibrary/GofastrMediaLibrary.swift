import AVFoundation
import CryptoKit
import ImageIO
import Photos
import PhotosUI
import UIKit
import UniformTypeIdentifiers

enum GofastrMediaLibrary: MobileServiceExtensionFactory {
    static let name = "gofastr.medialibrary/v1"
    fileprivate static var active: MediaLibraryTask?
    fileprivate static let worker = DispatchQueue(label: "gofastr.medialibrary", qos: .userInitiated)
    fileprivate static let store = MediaLibrarySnapshots(root: FileManager.default.temporaryDirectory)
    fileprivate static let catalog = MediaLibraryCatalog(
        current: { .current },
        visibleCount: { PHAsset.fetchAssets(withLocalIdentifiers: Array($0), options: nil).count },
        discardInvisible: {
            worker.async {
                store.discardInvisible { id in
                    MediaLibraryAccess.current.readable &&
                        PHAsset.fetchAssets(withLocalIdentifiers: [id], options: nil).firstObject != nil
                }
            }
        }
    )

    private static let teardown = NotificationCenter.default.addObserver(
        forName: UIApplication.willTerminateNotification, object: nil, queue: .main
    ) { _ in
        cancel()
        worker.sync { store.clear() }
    }

    static func capabilities() -> [String: String] { [name: "available"] }

    /// Direct calls without a context count as not admitted.
    static func perform(payload: String, presenter: UIViewController?,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)
    }

    /// Like Android, pick-media presents the picker and list-albums prompts
    /// for access only from an admitted action. list-albums still lists when
    /// access is already granted, and the other operations never prompt.
    static func perform(payload: String, presenter: UIViewController?, context: MobileServiceExtensionContext,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        precondition(Thread.isMainThread)
        guard let request = try? MediaLibraryRequest(payload) else {
            respond(.failed("Invalid or busy media library request."))
            return
        }
        guard request.mayStart(admittedAction: context.admittedAction) else { respond(.cancelled); return }
        guard active == nil else {
            respond(.failed("Invalid or busy media library request."))
            return
        }
        guard UIApplication.shared.applicationState == .active else { respond(.cancelled); return }
        _ = teardown
        let task = MediaLibraryTask(request, context: context, respond: respond)
        active = task
        task.start(presenter)
    }

    static func cancel() {
        active?.cancel()
    }
}

private extension MediaLibraryHandles {
    private static let key = SymmetricKey(size: .bits256)

    static func token(_ prefix: String, _ identifier: String) -> String {
        let mac = HMAC<SHA256>.authenticationCode(for: Data((prefix + identifier).utf8), using: key)
        return prefix + mac.prefix(16).map { String(format: "%02x", $0) }.joined()
    }
}

private extension MediaLibraryAccess {
    static var current: Self {
        switch PHPhotoLibrary.authorizationStatus(for: .readWrite) {
        case .authorized: return .full
        case .limited: return .partial
        case .notDetermined: return .none
        case .restricted, .denied: return .denied
        @unknown default: return .unavailable
        }
    }
}

private final class MediaLibraryTask: NSObject, PHPickerViewControllerDelegate, UIAdaptivePresentationControllerDelegate {
    typealias Library = GofastrMediaLibrary
    typealias JSON = [String: Any]

    let request: MediaLibraryRequest
    private let context: MobileServiceExtensionContext
    private let respond: (MobileServiceExtensionResult) -> Void
    private let work = Progress(totalUnitCount: 1)
    private var picker: PHPickerViewController?
    private var dismissing = false
    private var stop: (() -> Void)?
    private var imageDelivery = MediaLibraryImageDelivery()

    // Only the serial worker touches an uncommitted batch.
    private var batch: [MediaLibrarySnapshot] = []
    private var remaining = 0
    private var contributingIDs = Set<String>()

    init(_ request: MediaLibraryRequest, context: MobileServiceExtensionContext,
         respond: @escaping (MobileServiceExtensionResult) -> Void) {
        self.request = request
        self.context = context
        self.respond = respond
    }

    func start(_ presenter: UIViewController?) {
        switch request {
        case .status:
            let access = MediaLibraryAccess.current
            if !access.readable { Library.catalog.clear() }
            complete(["operation": "access-status", "access": access.rawValue])
        case .albums:
            if MediaLibraryAccess.current == .none {
                guard let purpose = Bundle.main.object(forInfoDictionaryKey: "NSPhotoLibraryUsageDescription") as? String,
                      !purpose.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                    finish(.unsupported("Photo library access is not configured."))
                    return
                }
                guard context.canPresent else { finish(.cancelled); return }
                PHPhotoLibrary.requestAuthorization(for: .readWrite) { [weak self] _ in
                    DispatchQueue.main.async { self?.readLibrary() }
                }
            } else { readLibrary() }
        case .browse: readLibrary()
        case let .thumbnail(id, dimension, bytes):
            run {
                guard let file = Library.store.staged[id] else {
                    DispatchQueue.main.async { self.readLibrary() }
                    return
                }
                var access: MediaLibraryAccess?
                if let source = file.sourceID {
                    access = .current
                    guard access?.readable == true else { throw MediaLibraryFailure.denied }
                    self.contributingIDs.insert(source)
                }
                try self.encode(Self.preview(file, dimension), id, dimension, bytes, access: access)
            }
        case let .pick(kind, count, _, _):
            guard context.canPresent, let presenter, presenter.viewIfLoaded?.window != nil,
                  presenter.presentedViewController == nil
            else { finish(.cancelled); return }
            var config = MediaLibraryAccess.current.readable ? PHPickerConfiguration(photoLibrary: .shared()) : PHPickerConfiguration()
            config.filter = kind == "photo" ? .images : kind == "video" ? .videos : .any(of: [.images, .videos])
            config.selectionLimit = count
            config.preferredAssetRepresentationMode = .current
            let controller = PHPickerViewController(configuration: config)
            controller.delegate = self
            picker = controller
            presenter.present(controller, animated: true)
            controller.presentationController?.delegate = self
        case let .release(id):
            Library.worker.async {
                let released = Library.store.release(id)
                DispatchQueue.main.async { self.complete(["operation": "release", "released": released]) }
            }
        }
    }

    private func run(_ body: @escaping () throws -> Void) {
        Library.worker.async {
            guard !self.work.isCancelled else { return }
            do { try autoreleasepool(invoking: body) }
            catch {
                let denied = error as? MediaLibraryFailure == .denied
                DispatchQueue.main.async {
                    guard Library.active === self else { return }
                    if denied { Library.catalog.clear() }
                    self.finish(denied ? .denied("Photo library access changed.") : .failed("Media could not be read."))
                }
            }
        }
    }

    func cancel() {
        work.cancel()
        if dismissing { return }
        if let picker {
            self.picker = nil
            dismissing = true
            picker.dismiss(animated: false) { self.finish(.cancelled) }
        } else { finish(.cancelled) }
    }

    private func finish(_ result: MobileServiceExtensionResult) {
        guard Library.active === self else { return }
        Library.active = nil
        if case .completed = result {
            stop = nil
            respond(result)
            return
        }
        work.cancel()
        stop?()
        stop = nil
        Library.worker.async {
            Library.store.rollback(self.batch)
            DispatchQueue.main.async { self.respond(result) }
        }
    }

    private func complete(_ payload: JSON, commit: () -> Void = {}) {
        guard Library.active === self else { return }
        guard !work.isCancelled, UIApplication.shared.applicationState != .background else { finish(.cancelled); return }
        guard let data = try? JSONSerialization.data(withJSONObject: payload),
              data.count <= MobileServiceExtensionOperation.maximumResultBytes else {
            finish(.failed("Invalid media result."))
            return
        }
        commit()
        finish(.completed(String(decoding: data, as: UTF8.self)))
    }

    private func readLibrary() {
        guard Library.active === self else { return }
        let access = MediaLibraryAccess.current
        guard access.readable else {
            Library.catalog.clear()
            finish(access == .unavailable ? .unsupported(nil) : .denied("Photo library access is required."))
            return
        }
        switch request {
        case let .albums(kind, count):
            run { self.list(kind, count, access) }
        case let .browse(kind, id, limit, offset):
            guard let identifier = Library.catalog.albums.values[id] else { finish(.failed("Refresh the album list.")); return }
            run { try self.browse(identifier, kind, limit, offset, access) }
        case let .thumbnail(id, dimension, bytes):
            guard let identifier = Library.catalog.assets.values[id] else { finish(.failed("Refresh the media items.")); return }
            run {
                guard let asset = PHAsset.fetchAssets(withLocalIdentifiers: [identifier], options: nil).firstObject
                else { throw MediaLibraryFailure.denied }
                self.contributingIDs.insert(identifier)
                DispatchQueue.main.async { self.thumbnail(asset, id, dimension, bytes, access) }
            }
        default: finish(.failed(nil))
        }
    }

    // The grant can stay limited while individual rows disappear. Recheck all
    // contributors, including rows used only for counts, offset or lookahead.
    private func publish(_ payload: JSON, access: MediaLibraryAccess?,
                         albums: [String: String] = [:], assets: [String: String] = [:],
                         staged: [MediaLibrarySnapshot] = []) {
        Library.catalog.deliver(access: access, contributors: contributingIDs, active: { Library.active === self },
                                denied: { self.finish(.denied("Photo library access changed.")) }) {
            self.complete(payload) {
                Library.catalog.albums.insert(albums)
                Library.catalog.assets.insert(assets)
                if !staged.isEmpty { Library.worker.async { Library.store.commit(staged) } }
            }
        }
    }
}

private extension MediaLibraryTask {
    static func resource(_ asset: PHAsset, kind: String) -> (PHAssetResource, MediaLibraryFormat)? {
        let photo = asset.mediaType == .image
        guard photo || asset.mediaType == .video else { return nil }
        let resources = PHAssetResource.assetResources(for: asset)
        let types: [PHAssetResourceType] = photo ? [.fullSizePhoto, .photo] : [.fullSizeVideo, .video]
        for type in types {
            guard let resource = resources.first(where: { $0.type == type }),
                  let format = MediaLibraryFormat(UTType(resource.uniformTypeIdentifier)?.preferredMIMEType, matching: kind),
                  format.kind == (photo ? "photo" : "video") else { continue }
            return (resource, format)
        }
        return nil
    }

    // An empty internal collection key represents the visible library. Limited
    // access does not expose user albums, even when selected assets are visible.
    func scan(_ collection: PHAssetCollection?, kind: String, budget: inout Int,
              visit: (PHAsset, MediaLibraryFormat) -> Bool) {
        guard budget > 0, !work.isCancelled else { return }
        let options = PHFetchOptions()
        options.fetchLimit = budget
        options.sortDescriptors = [NSSortDescriptor(key: "modificationDate", ascending: false),
                                   NSSortDescriptor(key: "creationDate", ascending: false)]
        let types = [PHAssetMediaType.image, .video].filter { kind == "mixed" || kind == ($0 == .image ? "photo" : "video") }
        options.predicate = NSPredicate(format: "mediaType IN %@", types.map { $0.rawValue } as NSArray)
        let rows = collection.map { PHAsset.fetchAssets(in: $0, options: options) } ?? PHAsset.fetchAssets(with: options)
        for index in 0..<min(budget, rows.count) {
            if work.isCancelled { break }
            budget -= 1
            let more = autoreleasepool { () -> Bool in
                let asset = rows.object(at: index)
                guard let (_, format) = Self.resource(asset, kind: kind) else { return true }
                contributingIDs.insert(asset.localIdentifier)
                return visit(asset, format)
            }
            if !more { break }
        }
    }

    func list(_ kind: String, _ limit: Int, _ access: MediaLibraryAccess) {
        var budget = 4096
        var entries: [(id: String, key: String, title: String, count: Int, kind: String)] = []
        func include(_ collection: PHAssetCollection?, title: String) {
            var count = 0
            var kinds = Set<String>()
            scan(collection, kind: kind, budget: &budget) { _, format in
                count += 1
                kinds.insert(format.kind)
                return true
            }
            guard count > 0 else { return }
            let key = collection?.localIdentifier ?? ""
            let id = MediaLibraryHandles.token("album-", key)
            entries.append((id, key, title, count, kinds.count == 1 ? kinds.first! : "mixed"))
        }
        if access == .full {
            let options = PHFetchOptions()
            options.fetchLimit = 256
            let collections = PHAssetCollection.fetchAssetCollections(with: .album, subtype: .any, options: options)
            for index in 0..<min(256, collections.count) {
                if budget == 0 || work.isCancelled { break }
                let collection = collections.object(at: index)
                include(collection, title: MediaLibraryRequest.title(collection.localizedTitle))
            }
        }
        if budget > 0 { include(nil, title: access == .partial ? "Selected" : "Library") }
        entries.sort {
            if $0.count != $1.count { return $0.count > $1.count }
            if $0.title != $1.title { return $0.title < $1.title }
            return $0.id < $1.id
        }
        var handles: [String: String] = [:]
        let albums: [JSON] = entries.prefix(limit).map { entry in
            handles[entry.id] = entry.key
            return ["id": entry.id, "title": entry.title, "itemCount": entry.count, "kind": entry.kind]
        }
        publish(["operation": "list-albums", "access": access.rawValue, "albums": albums], access: access, albums: handles)
    }

    func browse(_ key: String, _ kind: String, _ limit: Int, _ offset: Int, _ access: MediaLibraryAccess) throws {
        var collection: PHAssetCollection?
        if !key.isEmpty {
            guard access == .full,
                  let album = PHAssetCollection.fetchAssetCollections(withLocalIdentifiers: [key], options: nil).firstObject
            else { throw MediaLibraryFailure.denied }
            collection = album
        }
        var budget = 4096
        var skip = offset
        var items: [JSON] = []
        var handles: [String: String] = [:]
        var more = false
        scan(collection, kind: kind, budget: &budget) { asset, format in
            if skip > 0 { skip -= 1; return true }
            guard items.count < limit else { more = true; return false }
            let id = MediaLibraryHandles.token("media-", asset.localIdentifier)
            handles[id] = asset.localIdentifier
            // PhotoKit has no public byte count for an unrequested resource.
            var item = format.item(id, bytes: 0)
            item["width"] = max(0, asset.pixelWidth)
            item["height"] = max(0, asset.pixelHeight)
            if format.kind == "video", let millis = Int64(exactly: (asset.duration * 1000).rounded()), millis > 0 {
                item["durationMillis"] = millis
            }
            if let date = asset.creationDate, let millis = Int64(exactly: (date.timeIntervalSince1970 * 1000).rounded()), millis > 0 {
                item["createdAtMillis"] = millis
            }
            items.append(item)
            return true
        }
        publish(["operation": "browse-album", "access": access.rawValue, "items": items, "hasMore": more],
                access: access, assets: handles)
    }

    func thumbnail(_ asset: PHAsset, _ id: String, _ dimension: Int, _ bytes: Int, _ access: MediaLibraryAccess) {
        guard Library.active === self else { return }
        let options = PHImageRequestOptions()
        options.isSynchronous = false
        options.deliveryMode = .highQualityFormat
        options.resizeMode = .exact
        options.isNetworkAccessAllowed = false
        let manager = PHImageManager.default()
        let target = CGSize(width: dimension, height: dimension)
        let token = manager.requestImage(for: asset, targetSize: target, contentMode: .aspectFit, options: options) {
            [weak self] image, info in
            DispatchQueue.main.async {
                guard let self, Library.active === self else { return }
                let cancelled = info?[PHImageCancelledKey] as? Bool == true
                let failed = info?[PHImageErrorKey] != nil
                let degraded = info?[PHImageResultIsDegradedKey] as? Bool == true
                guard self.imageDelivery.accept(degraded: degraded, cancelled: cancelled, failed: failed) else { return }
                self.stop = nil
                if cancelled { self.finish(.cancelled); return }
                guard let image, !failed else { self.finish(.failed("Thumbnail is unavailable.")); return }
                self.run { try self.encode(image, id, dimension, bytes, access: access) }
            }
        }
        stop = { manager.cancelImageRequest(token) }
    }

    static func preview(_ file: MediaLibrarySnapshot, _ dimension: Int) throws -> UIImage {
        if file.format.kind == "video" {
            let generator = AVAssetImageGenerator(asset: AVURLAsset(url: file.url))
            generator.appliesPreferredTrackTransform = true
            generator.maximumSize = CGSize(width: dimension, height: dimension)
            return UIImage(cgImage: try generator.copyCGImage(at: .zero, actualTime: nil))
        }
        guard let source = CGImageSourceCreateWithURL(file.url as CFURL, nil),
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceThumbnailMaxPixelSize: dimension
              ] as CFDictionary) else { throw MediaLibraryFailure.invalid }
        return UIImage(cgImage: image)
    }

    // Redraw only pixels at scale one. No source metadata enters the JPEG.
    func encode(_ image: UIImage, _ id: String, _ dimension: Int, _ bytes: Int, access: MediaLibraryAccess?) throws {
        let source = image.size
        guard source.width > 0, source.height > 0 else { throw MediaLibraryFailure.invalid }
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = true
        var bound = dimension
        while bound > 0 && !work.isCancelled {
            let scale = min(image.scale, CGFloat(bound) / max(source.width, source.height))
            let size = CGSize(width: max(1, floor(source.width * scale)), height: max(1, floor(source.height * scale)))
            let raster = UIGraphicsImageRenderer(size: size, format: format).image { _ in
                image.draw(in: CGRect(origin: .zero, size: size))
            }
            for quality in [0.85, 0.7, 0.55, 0.4, 0.25] {
                guard let data = raster.jpegData(compressionQuality: CGFloat(quality)), !data.isEmpty, data.count <= bytes
                else { continue }
                let thumbnail: JSON = ["assetId": id, "mediaType": "image/jpeg", "width": Int(size.width),
                                       "height": Int(size.height), "sizeBytes": data.count, "dataBase64": data.base64EncodedString()]
                publish(["operation": "thumbnail", "thumbnail": thumbnail], access: access)
                return
            }
            bound /= 2
        }
        throw MediaLibraryFailure.invalid
    }
}

extension MediaLibraryTask {
    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        guard picker === presentationController.presentedViewController else { return }
        picker = nil
        finish(.cancelled)
    }

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        guard self.picker === picker, case let .pick(_, count, _, total) = request else { return }
        self.picker = nil
        dismissing = true
        picker.dismiss(animated: true) {
            self.dismissing = false
            guard !self.work.isCancelled, !results.isEmpty else { self.finish(.cancelled); return }
            guard results.count <= count else { self.finish(.failed("Too many media items.")); return }
            let access = MediaLibraryAccess.current
            self.run {
                self.remaining = try Library.store.prepare(count: results.count, total: total)
                try self.stage(results[...], access)
            }
        }
    }

    private func stage(_ pending: ArraySlice<PHPickerResult>, _ access: MediaLibraryAccess) throws {
        guard !work.isCancelled, case let .pick(kind, _, itemLimit, _) = request else { return }
        guard let selection = pending.first else {
            let files = batch
            let items = files.map { $0.format.item($0.id, bytes: $0.size) }
            publish(["operation": "pick-media", "items": items],
                    access: contributingIDs.isEmpty ? nil : access, staged: files)
            return
        }
        guard remaining > 0 else { throw MediaLibraryFailure.invalid }
        let next = {
            self.run {
                guard let file = self.batch.last else { throw MediaLibraryFailure.invalid }
                try file.finish()
                self.remaining -= file.size
                try self.stage(pending.dropFirst(), access)
            }
        }
        let limit = min(remaining, itemLimit)
        if access.readable, let key = selection.assetIdentifier,
           let asset = PHAsset.fetchAssets(withLocalIdentifiers: [key], options: nil).firstObject,
           let (resource, format) = Self.resource(asset, kind: kind) {
            contributingIDs.insert(key)
            let file = try MediaLibrarySnapshot(in: Library.store, format: format, limit: limit, sourceID: key)
            batch.append(file)
            DispatchQueue.main.async { self.stream(resource, to: file, next: next) }
            return
        }

        // A picker grant is sufficient without PhotoKit authorization, including
        // selections outside a limited library. Never request broader access here.
        let provider = selection.itemProvider
        for type in provider.registeredTypeIdentifiers {
            guard let format = MediaLibraryFormat(UTType(type)?.preferredMIMEType, matching: kind) else { continue }
            let file = try MediaLibrarySnapshot(in: Library.store, format: format, limit: limit)
            batch.append(file)
            DispatchQueue.main.async { self.copy(provider, type, to: file, next: next) }
            return
        }
        throw MediaLibraryFailure.invalid
    }

    private func copy(_ provider: NSItemProvider, _ type: String, to file: MediaLibrarySnapshot,
                      next: @escaping () -> Void) {
        guard Library.active === self else { return }
        let progress = provider.loadFileRepresentation(forTypeIdentifier: type) { url, error in
            do {
                // The provider may unlink its file as soon as this callback returns.
                guard let url, error == nil, !Thread.isMainThread else { throw MediaLibraryFailure.invalid }
                try Library.worker.sync {
                    guard !self.work.isCancelled else { throw MediaLibraryFailure.invalid }
                    try file.copy(url) { self.work.isCancelled }
                }
                next()
            } catch {
                DispatchQueue.main.async { self.finish(.failed("Selected media could not be copied.")) }
            }
        }
        stop = { progress.cancel() }
    }

    private func stream(_ resource: PHAssetResource, to file: MediaLibrarySnapshot,
                        next: @escaping () -> Void) {
        guard Library.active === self else { return }
        let options = PHAssetResourceRequestOptions()
        options.isNetworkAccessAllowed = false
        let manager = PHAssetResourceManager.default()
        // PhotoKit delivers chunks and completion on one serial queue. Apply
        // backpressure before it sends another chunk or reports completion.
        var failed = false
        let token = manager.requestData(for: resource, options: options, dataReceivedHandler: { data in
            guard !failed, !self.work.isCancelled else { return }
            do {
                try Library.worker.sync { try file.append(data) }
            } catch {
                failed = true
                DispatchQueue.main.async { self.finish(.failed("Selected media exceeded the staging limits.")) }
            }
        }, completionHandler: { error in
            guard !failed, !self.work.isCancelled else { return }
            if error != nil {
                DispatchQueue.main.async { self.finish(.failed("Selected media is unavailable.")) }
            } else { next() }
        })
        stop = { manager.cancelDataRequest(token) }
    }
}
