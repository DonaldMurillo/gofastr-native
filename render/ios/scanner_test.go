package ios

import "testing"

func TestScannerSwiftContract(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	compileRunChecks(t, directory, "scanner-checks", scannerChecks,
		"scanner wire checks do not compile", "scanner validation regression", append([]string{"-O"}, sources...), nil)
}

func TestScannerImageAcquisitionContract(t *testing.T) {
	scanner := readSource(t, Sources, "GofastrScanner.swift")
	requireTokens(t, scanner, "missing picker privacy or bounded file acquisition",
		"var configuration = PHPickerConfiguration()",
		"configuration.filter = .images", "configuration.selectionLimit = 1",
		"private static let maximumBytes = 16 * 1024 * 1024",
		"let size = file.fileSize,",
		"size > 0, size <= maximumBytes else { throw MobileServiceFailure.invalid }")
	requireTokens(t, scanner, "missing picker callback or settlement guard",
		"guard self.picker === picker else { return }",
		"guard state.finish() else { return }")
}

const scannerChecks = `
import Foundation
#if canImport(Vision)
import CoreImage
import ImageIO
import UniformTypeIdentifiers
#endif
@main struct Checks {
    static func main() throws {
        let decoder = JSONDecoder()
        let request = try decoder.decode(MobileServiceRequest.self, from: Data(#"{"id":"scan","scan":{"title":"Scan","symbologies":["qr"]}}"#.utf8))
        try request.validate()
        precondition(request.scan?.selected == ["qr"])
        func unexpectedCameraProbe() -> Bool {
            preconditionFailure("Camera discovery must be skipped when live scanning is disabled or simulated")
        }
        let configured = MobileScanRequest.operations(cameraPurpose: "Scan barcodes", cameraPresent: true)
        let imageOnly = MobileScanRequest.operations(cameraPurpose: "  ", cameraPresent: unexpectedCameraProbe())
        precondition(configured == [.live, .image])
        precondition(imageOnly == [.image])
        precondition(MobileScanRequest.operations(cameraPurpose: "Scan barcodes", cameraPresent: false) == [.image])
        precondition(MobileScanRequest.operations(cameraPurpose: nil, cameraPresent: unexpectedCameraProbe()) == [.image])
        precondition(MobileScanRequest.operations(cameraPurpose: "Scan barcodes", cameraPresent: unexpectedCameraProbe(), liveFixture: true) == configured)
        precondition(request.scan?.selectedMode(in: configured) == .live)
        precondition(request.scan?.selectedMode(in: imageOnly) == .image)
        let live = MobileScanRequest(title: "Scan live", symbologies: nil, mode: .live)
        precondition(live.selectedMode(in: imageOnly) == nil)
        let photo = MobileScanRequest(title: "Take photo", symbologies: nil, mode: .photo)
        precondition(photo.selectedMode(in: configured) == nil)
        let image = try decoder.decode(MobileScanRequest.self, from: Data(#"{"title":"Scan image","mode":"image","symbologies":["qr"]}"#.utf8))
        precondition(image.selectedMode(in: configured) == .image)

        var picker = MobileImageScanState()
        precondition(picker.receive(count: 0) == .cancelled)
        precondition(picker.finish())
        precondition(picker.receive(count: 1) == .ignore && !picker.finish())
        var loading = MobileImageScanState()
        precondition(loading.receive(count: 1) == .load)
        precondition(loading.receive(count: 1) == .ignore)
        precondition(loading.receive(count: 0) == .cancelled)
        precondition(loading.finish() && !loading.finish())
        var multiple = MobileImageScanState()
        precondition(multiple.receive(count: 2) == .invalid && multiple.finish())
        try MobileScanRequest(title: "Scan", symbologies: []).validate()
        for wire in [#"{"title":""}"#, #"{"title":"Scan","symbologies":["qr","qr"]}"#, #"{"title":"Scan","symbologies":["unknown"]}"#, #"{"title":"Scan","mode":"other"}"#] {
            do { try decoder.decode(MobileScanRequest.self, from: Data(wire.utf8)).validate(); preconditionFailure("accepted invalid scan") }
            catch {}
        }
        let result = MobileScanResult(value: "fixture", symbology: "qr")
        precondition(MobileServiceResult(status: "completed", scan: result).wire["scan"] != nil)
        precondition(MobileServiceResult(status: "cancelled", scan: result).wire["scan"] == nil)
        precondition(image.accept(String(repeating: "x", count: 4097), symbology: "qr") == nil)
        #if canImport(Vision)
        try verifyImage(image)
        #endif
    }

    #if canImport(Vision)
    static func verifyImage(_ request: MobileScanRequest) throws {
        let generated = CIFilter(name: "CIQRCodeGenerator")!
        generated.setValue(Data("selected image".utf8), forKey: "inputMessage")
        let symbol = generated.outputImage!
        let border = CIImage(color: .white).cropped(to: symbol.extent.insetBy(dx: -4, dy: -4))
        let raster = symbol.composited(over: border).transformed(by: CGAffineTransform(scaleX: 12, y: 12))
        let cg = CIContext(options: [.useSoftwareRenderer: true]).createCGImage(raster, from: raster.extent)!
        let png = NSMutableData()
        let destination = CGImageDestinationCreateWithData(png as CFMutableData, UTType.png.identifier as CFString, 1, nil)!
        CGImageDestinationAddImage(destination, cg, nil)
        precondition(CGImageDestinationFinalize(destination))
        let file = URL(fileURLWithPath: NSTemporaryDirectory()).appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: file) }
        try (png as Data).write(to: file)

        let bytes = try MobileScanImage.read(file)
        let found = try MobileScanImage.decode(bytes, request: request)
        precondition(found?.value == "selected image" && found?.symbology == "qr")
        let ean = MobileScanRequest(title: "EAN", symbologies: ["ean13"], mode: .image)
        let excluded = try MobileScanImage.decode(bytes, request: ean)
        precondition(excluded == nil)
        do {
            _ = try MobileScanImage.decode(Data("broken".utf8), request: request)
            preconditionFailure("Accepted malformed image")
        } catch {}
        let handle = try FileHandle(forWritingTo: file)
        try handle.truncate(atOffset: 16 * 1024 * 1024 + 1)
        try handle.close()
        do {
            _ = try MobileScanImage.read(file)
            preconditionFailure("Accepted oversized image")
        } catch {}
    }
    #endif
}
`
