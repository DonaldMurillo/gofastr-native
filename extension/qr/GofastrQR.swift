import Foundation

/// A gofastr.qr/v1 snapshot. Go encodes the matrix and validates it against
/// the data; the adapter checks the shape again before painting.
struct GofastrQRPayload: Decodable, Equatable {
    let data: String
    let caption: String?
    let darkHex: String
    let lightHex: String
    let size: Int
    let quietZone: Int
    let correction: String
    let matrixSize: Int
    let matrix: String

    static func decode(_ payload: String) throws -> Self {
        guard !payload.isEmpty, payload.utf8.count <= MobileComponent.maximumPayloadBytes else {
            throw MobileComponentFailure.invalidPayload
        }
        let value = try JSONDecoder().decode(Self.self, from: Data(payload.utf8))
        let side = value.matrixSize
        guard !value.data.isEmpty, value.data.utf8.count <= 2048,
              (value.caption ?? "").utf8.count <= 256,
              (value.caption ?? "").unicodeScalars.allSatisfy({ $0.properties.generalCategory != .control }),
              (64...1024).contains(value.size), (0...8).contains(value.quietZone),
              ["L", "M", "Q", "H"].contains(value.correction),
              (21...177).contains(side), (side - 21) % 4 == 0,
              value.matrix.utf8.count == side * side,
              value.matrix.utf8.allSatisfy({ $0 == 0x30 || $0 == 0x31 }),
              rgb(value.darkHex) != nil, rgb(value.lightHex) != nil else {
            throw MobileComponentFailure.invalidPayload
        }
        return value
    }

    /// Parses an uppercase #RRGGBB color into components from 0 to 1.
    static func rgb(_ hex: String) -> (red: Double, green: Double, blue: Double)? {
        let bytes = Array(hex.utf8)
        guard bytes.count == 7, bytes[0] == 0x23 else { return nil }
        var channels: [Double] = []
        for index in stride(from: 1, to: 7, by: 2) {
            guard let value = UInt8(String(decoding: bytes[index..<index + 2], as: UTF8.self), radix: 16),
                  bytes[index..<index + 2].allSatisfy({ (0x30...0x39).contains($0) || (0x41...0x46).contains($0) }) else { return nil }
            channels.append(Double(value) / 255)
        }
        return (channels[0], channels[1], channels[2])
    }

    /// Dark modules in row-major order.
    var modules: [Bool] { matrix.utf8.map { $0 == 0x31 } }
}

#if canImport(UIKit)
import UIKit

enum GofastrQRComponent: MobileComponentExtensionFactory {
    static let name = "gofastr.qr/v1"
    static func capabilities() -> [String: String] { [name: "available"] }
    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        try GofastrQRView(payload: payload)
    }
}

/// Paints the matrix with Core Graphics, snapping modules to whole device
/// pixels so edges stay sharp at any scale.
final class GofastrQRCanvas: UIView {
    private(set) var content: GofastrQRPayload?
    private var dark = UIColor.black
    private var light = UIColor.white
    private var modules: [Bool] = []

    func apply(_ content: GofastrQRPayload) {
        self.content = content
        modules = content.modules
        dark = Self.color(content.darkHex)
        light = Self.color(content.lightHex)
        backgroundColor = light
        setNeedsDisplay()
    }

    private static func color(_ hex: String) -> UIColor {
        guard let rgb = GofastrQRPayload.rgb(hex) else { return .black }
        return UIColor(red: rgb.red, green: rgb.green, blue: rgb.blue, alpha: 1)
    }

    override func draw(_ rect: CGRect) {
        guard let content, let context = UIGraphicsGetCurrentContext() else { return }
        light.setFill()
        context.fill(bounds)
        let scale = max(1, window?.screen.scale ?? traitCollection.displayScale)
        let total = CGFloat(content.matrixSize + 2 * content.quietZone)
        let side = min(bounds.width, bounds.height)
        guard side > 0 else { return }
        // Whole device pixels per module when the view is large enough.
        let pixels = floor(side * scale / total)
        let module = pixels >= 1 ? pixels / scale : side / total
        let originX = (round((bounds.width - module * total) / 2 * scale) / scale) + module * CGFloat(content.quietZone)
        let originY = (round((bounds.height - module * total) / 2 * scale) / scale) + module * CGFloat(content.quietZone)
        let path = CGMutablePath()
        let count = content.matrixSize
        for row in 0..<count {
            var column = 0
            while column < count {
                guard modules[row * count + column] else { column += 1; continue }
                // Merge horizontal runs into one rectangle to avoid seams.
                let start = column
                while column < count && modules[row * count + column] { column += 1 }
                path.addRect(CGRect(x: originX + CGFloat(start) * module, y: originY + CGFloat(row) * module,
                                    width: CGFloat(column - start) * module, height: module))
            }
        }
        context.setShouldAntialias(false)
        context.addPath(path)
        context.setFillColor(dark.cgColor)
        context.fillPath()
    }
}

final class GofastrQRView: NSObject, MobileComponentExtensionView {
    private let stack = UIStackView()
    private let canvas = GofastrQRCanvas()
    private let caption = MobileAppearance.label("", style: .footnote, color: .secondaryLabel)
    private var width: NSLayoutConstraint!
    var view: UIView { stack }

    init(payload: String) throws {
        super.init()
        stack.axis = .vertical
        stack.alignment = .center
        stack.spacing = 8
        stack.accessibilityIdentifier = "native.qr"
        canvas.contentMode = .redraw
        canvas.isOpaque = true
        canvas.isAccessibilityElement = true
        canvas.accessibilityTraits = .image
        canvas.accessibilityLabel = "QR code"
        canvas.accessibilityIdentifier = "native.qr.code"
        caption.textAlignment = .center
        caption.accessibilityIdentifier = "native.qr.caption"
        stack.addArrangedSubview(canvas)
        stack.addArrangedSubview(caption)
        width = canvas.widthAnchor.constraint(equalToConstant: 256)
        width.priority = .defaultHigh
        NSLayoutConstraint.activate([
            width,
            canvas.widthAnchor.constraint(lessThanOrEqualTo: stack.widthAnchor),
            canvas.heightAnchor.constraint(equalTo: canvas.widthAnchor),
            caption.widthAnchor.constraint(lessThanOrEqualTo: stack.widthAnchor),
        ])
        try update(payload: payload, emit: { _ in })
    }

    func update(payload: String, emit: @escaping (String) -> Void) throws {
        let content = try GofastrQRPayload.decode(payload)
        width.constant = CGFloat(content.size)
        canvas.apply(content)
        let text = content.caption ?? ""
        caption.text = text
        caption.isHidden = text.isEmpty
    }

    func dispose() {
        caption.text = nil
    }
}
#endif
