import Foundation

/// The canvas/v1 payload. Go validates it; this decoder re-checks the limits
/// and colours a renderer depends on.
struct GofastrCanvasScene: Decodable {
    struct Point: Decodable, Equatable { let x: Double; let y: Double }
    struct Rect: Decodable, Equatable { let x: Double; let y: Double; let w: Double; let h: Double }
    struct Stop: Decodable, Equatable { let offset: Double; let color: String }
    struct Gradient: Decodable, Equatable {
        let kind: String
        let x1: Double?, y1: Double?, x2: Double?, y2: Double?
        let cx: Double?, cy: Double?, r: Double?
        let stops: [Stop]
    }
    struct Fill: Decodable, Equatable { let color: String?; let gradient: Gradient? }
    struct Shadow: Decodable, Equatable {
        let color: String
        let blur: Double?, dx: Double?, dy: Double?, opacity: Double?
    }
    struct PathCmd: Decodable, Equatable {
        let op: String
        let x: Double?, y: Double?, x1: Double?, y1: Double?, x2: Double?, y2: Double?
    }
    struct Shape: Decodable {
        let kind: String
        let x: Double?, y: Double?, w: Double?, h: Double?, radius: Double?
        let cx: Double?, cy: Double?, r: Double?, rx: Double?, ry: Double?
        let x1: Double?, y1: Double?, x2: Double?, y2: Double?
        let startDeg: Double?, endDeg: Double?, clockwise: Bool?
        let points: [Point]?
        let commands: [PathCmd]?
        let text: String?, fontSize: Double?, weight: String?, tabular: Bool?, align: String?
        let fill: Fill?
        let stroke: String?, strokeWidth: Double?, lineCap: String?, lineJoin: String?
        let lineDash: [Double]?
        let strokeStart: Double?, strokeEnd: Double?
        let shadow: Shadow?
        let opacity: Double?
    }
    struct Animation: Decodable, Equatable {
        let kind: String
        let property: String?
        let durationMs: Int?
        let delayMs: Int?
        let repeatCount: Int?
        let autoReverse: Bool?
        let from: Double?
        let to: Double?
        let damping: Double?
        let trigger: String?
        let easing: String?
        let scalePeak: Double?
        let idleDurationMs: Int?
        let frames: [String]?
        let opacityFrames: [Double]?
        let stepMs: Int?
        let decelerate: Bool?
        let endSpring: Bool?
        let tickHaptic: String?
        let endHaptic: String?
    }
    struct Layer: Decodable {
        let id: String
        let opacity: Double?
        let rotationDeg: Double?
        let scaleX: Double?, scaleY: Double?
        let offsetX: Double?, offsetY: Double?
        let pivotX: Double?, pivotY: Double?
        let clip: Rect?
        let animation: Animation?
        let shapes: [Shape]
    }
    struct HitRegion: Decodable { let key: String; let x: Double; let y: Double; let w: Double; let h: Double; let label: String }

    let width: Double
    let height: Double
    let fit: String?
    let background: Fill?
    let minHeight: Double?
    let layers: [Layer]
    let hitRegions: [HitRegion]?
    let accessibilityLabel: String?

    static func decode(_ payload: String) throws -> Self {
        guard !payload.isEmpty, payload.utf8.count <= MobileComponent.maximumPayloadBytes else {
            throw MobileComponentFailure.invalidPayload
        }
        let scene = try JSONDecoder().decode(Self.self, from: Data(payload.utf8))
        guard scene.width.isFinite, scene.height.isFinite, scene.width > 0, scene.height > 0,
              scene.width <= 10000, scene.height <= 10000,
              !scene.layers.isEmpty, scene.layers.count <= 64,
              scene.layers.reduce(0, { $0 + $1.shapes.count }) <= 512,
              (scene.hitRegions ?? []).count <= 64,
              Set(scene.layers.map(\.id)).count == scene.layers.count else {
            throw MobileComponentFailure.invalidPayload
        }
        func valid(_ fill: Fill?) -> Bool {
            guard let fill else { return true }
            if let color = fill.color { return GofastrCanvasPaint.rgba(color) != nil }
            guard let gradient = fill.gradient, (2...8).contains(gradient.stops.count) else { return false }
            return gradient.stops.allSatisfy { GofastrCanvasPaint.rgba($0.color) != nil }
        }
        guard valid(scene.background) else { throw MobileComponentFailure.invalidPayload }
        for layer in scene.layers {
            for shape in layer.shapes {
                guard valid(shape.fill), shape.stroke.map({ GofastrCanvasPaint.rgba($0) != nil }) ?? true,
                      shape.shadow.map({ GofastrCanvasPaint.rgba($0.color) != nil }) ?? true,
                      (shape.points ?? []).count <= 256, (shape.commands ?? []).count <= 256 else {
                    throw MobileComponentFailure.invalidPayload
                }
            }
        }
        return scene
    }
}

/// Colour and geometry helpers shared by the layer builder.
enum GofastrCanvasPaint {
    static func rgba(_ hex: String) -> (Double, Double, Double, Double)? {
        guard hex.hasPrefix("#"), hex.count == 7 || hex.count == 9,
              hex.dropFirst().allSatisfy({ $0.isHexDigit }), let value = UInt64(hex.dropFirst(), radix: 16) else { return nil }
        let rgba = hex.count == 7 ? value << 8 | 0xff : value
        return (Double(rgba >> 24 & 0xff) / 255, Double(rgba >> 16 & 0xff) / 255, Double(rgba >> 8 & 0xff) / 255, Double(rgba & 0xff) / 255)
    }

    /// Signed sweep in degrees from start to end in the requested direction.
    static func sweep(_ start: Double, _ end: Double, clockwise: Bool) -> Double {
        let delta = end - start
        if clockwise { return delta >= 360 ? 360 : (delta.truncatingRemainder(dividingBy: 360) + 360).truncatingRemainder(dividingBy: 360) }
        return delta <= -360 ? -360 : -((-delta).truncatingRemainder(dividingBy: 360) + 360).truncatingRemainder(dividingBy: 360)
    }

    /// The from and to values an animation runs between, with per-kind defaults.
    static func range(_ animation: GofastrCanvasScene.Animation) -> (Double, Double) {
        let from = animation.from ?? 0, to = animation.to ?? 0
        guard from == 0 && to == 0 else { return (from, to) }
        switch animation.kind {
        case "spin": return (0, 360)
        case "flip-y": return (0, 180)
        case "pulse": return animation.property == "opacity" ? (1, 0.5) : (1, 1.06)
        case "stroke": return (0, 1)
        default: return (from, to)
        }
    }

    static func duration(_ animation: GofastrCanvasScene.Animation) -> Double {
        if let ms = animation.durationMs, ms > 0 { return Double(ms) / 1000 }
        switch animation.kind {
        case "spin": return 1
        case "pulse": return 1.2
        case "stroke": return 0.8
        default: return 0.6
        }
    }

    /// Spring constants for unit mass that settle within the animation's duration.
    static func spring(_ animation: GofastrCanvasScene.Animation) -> (stiffness: Double, damping: Double, duration: Double) {
        let ratio = min(max(animation.damping ?? 0, 0), 1) == 0 ? 0.6 : min(animation.damping ?? 0.6, 1)
        let settle = duration(animation)
        let omega = min(6.9 / (ratio * settle), 200)
        return (omega * omega, 2 * ratio * omega, settle)
    }
}

#if canImport(UIKit)
import UIKit

enum GofastrCanvasComponent: MobileComponentExtensionFactory {
    static let name = "gofastr.canvas/v1"
    static func capabilities() -> [String: String] { [name: "available"] }
    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        try GofastrCanvasView(payload: payload, emit: emit)
    }
}

final class GofastrCanvasHostView: UIView {
    var laidOut: (() -> Void)?
    var appearanceChanged: (() -> Void)?
    override func layoutSubviews() { super.layoutSubviews(); laidOut?() }
    override func traitCollectionDidChange(_ previous: UITraitCollection?) {
        super.traitCollectionDidChange(previous)
        if traitCollection.hasDifferentColorAppearance(comparedTo: previous) { appearanceChanged?() }
    }
}

/// Draws one line of text at screen scale.
final class GofastrCanvasTextLayer: CALayer {
    var text = NSAttributedString()
    override func draw(in context: CGContext) {
        UIGraphicsPushContext(context)
        text.draw(at: .zero)
        UIGraphicsPopContext()
    }
}

/// A canvas hit-region button that responds to touch, Full Keyboard Access
/// (Space/Return via .primaryActionTriggered) and VoiceOver activation.
final class GofastrCanvasRegionButton: UIButton {
    var regionKey: String = ""
    private var primaryTrigger: UIAction?

    func setPrimaryTrigger(_ action: @escaping () -> Void) {
        if let existing = primaryTrigger {
            removeAction(existing, for: .primaryActionTriggered)
        }
        let next = UIAction { _ in action() }
        primaryTrigger = next
        addAction(next, for: .primaryActionTriggered)
    }

    override func accessibilityActivate() -> Bool {
        guard isEnabled else { return false }
        sendActions(for: .primaryActionTriggered)
        return true
    }
}

final class GofastrCanvasView: NSObject, MobileComponentExtensionView {
    private typealias Scene = GofastrCanvasScene
    private struct Rest: Equatable { let rotation, scaleX, scaleY, offsetX, offsetY: Double }

    private let host = GofastrCanvasHostView()
    private let root = CALayer()
    private var scene: Scene
    private var emit: ((String) -> Void)?
    private var disposed = false
    private var renderedSize = CGSize.zero
    private var rests: [String: Rest] = [:]
    private var starts: [String: (Scene.Animation, CFTimeInterval)] = [:]
    private var cycleWorkItems: [DispatchWorkItem] = []
    private var regions: [GofastrCanvasRegionButton] = []
    private var summaryElement: UIAccessibilityElement?
    private var aspect: NSLayoutConstraint?
    private let minimum: NSLayoutConstraint
    /// Reports the system Reduce Motion setting; every canvas animation reads it here.
    var reducesMotion: () -> Bool = { UIAccessibility.isReduceMotionEnabled }
    var view: UIView { host }

    init(payload: String, emit: @escaping (String) -> Void) throws {
        scene = try Scene.decode(payload)
        minimum = host.heightAnchor.constraint(greaterThanOrEqualToConstant: 0)
        super.init()
        host.accessibilityIdentifier = "native.canvas"
        host.clipsToBounds = true
        host.layer.addSublayer(root)
        minimum.isActive = true
        host.laidOut = { [weak self] in
            guard let self, self.host.bounds.size != self.renderedSize else { return }
            self.render(changed: false)
        }
        host.appearanceChanged = { [weak self] in self?.render(changed: false) }
        NotificationCenter.default.addObserver(self, selector: #selector(reduceMotionStatusDidChange),
                                               name: UIAccessibility.reduceMotionStatusDidChangeNotification, object: nil)
        try update(payload: payload, emit: emit)
    }

    /// Redraws with the final frame of each animation, or restarts them, when Reduce Motion changes.
    @objc func reduceMotionStatusDidChange() {
        guard !disposed else { return }
        render(changed: false)
    }

    func update(payload: String, emit: @escaping (String) -> Void) throws {
        precondition(Thread.isMainThread)
        guard !disposed else { return }
        scene = try Scene.decode(payload)
        self.emit = emit
        aspect?.isActive = false
        aspect = host.heightAnchor.constraint(equalTo: host.widthAnchor, multiplier: CGFloat(scene.height / scene.width))
        aspect?.priority = .defaultHigh
        aspect?.isActive = true
        minimum.constant = CGFloat(scene.minHeight ?? 0)
        rebuildRegions()
        render(changed: true)
    }

    // MARK: Geometry

    private var fit: CGAffineTransform {
        let bounds = host.bounds.size
        let sx = bounds.width / CGFloat(scene.width), sy = bounds.height / CGFloat(scene.height)
        let k: (x: CGFloat, y: CGFloat)
        switch scene.fit {
        case "stretch": k = (sx, sy)
        case "cover": k = (max(sx, sy), max(sx, sy))
        default: k = (min(sx, sy), min(sx, sy))
        }
        let kx = k.x, ky = k.y
        return CGAffineTransform(a: kx, b: 0, c: 0, d: ky,
                                 tx: (bounds.width - CGFloat(scene.width) * kx) / 2,
                                 ty: (bounds.height - CGFloat(scene.height) * ky) / 2)
    }

    private func color(_ hex: String?, opacity: Double = 1) -> CGColor? {
        guard let hex, let (r, g, b, a) = GofastrCanvasPaint.rgba(hex) else { return nil }
        return UIColor(red: r, green: g, blue: b, alpha: a * opacity).cgColor
    }

    private func path(_ shape: Scene.Shape, _ fit: CGAffineTransform) -> CGPath {
        let path = CGMutablePath()
        let n = { (value: Double?) in CGFloat(value ?? 0) }
        switch shape.kind {
        case "rect", "roundrect":
            let rect = CGRect(x: n(shape.x), y: n(shape.y), width: n(shape.w), height: n(shape.h))
            let radius = min(n(shape.radius), rect.width / 2, rect.height / 2)
            if radius > 0 { path.addRoundedRect(in: rect, cornerWidth: radius, cornerHeight: radius) } else { path.addRect(rect) }
        case "circle":
            path.addEllipse(in: CGRect(x: n(shape.cx) - n(shape.r), y: n(shape.cy) - n(shape.r), width: 2 * n(shape.r), height: 2 * n(shape.r)))
        case "ellipse":
            path.addEllipse(in: CGRect(x: n(shape.cx) - n(shape.rx), y: n(shape.cy) - n(shape.ry), width: 2 * n(shape.rx), height: 2 * n(shape.ry)))
        case "line":
            path.move(to: CGPoint(x: n(shape.x1), y: n(shape.y1)))
            path.addLine(to: CGPoint(x: n(shape.x2), y: n(shape.y2)))
        case "arc":
            let start = shape.startDeg ?? 0
            let sweep = GofastrCanvasPaint.sweep(start, shape.endDeg ?? 0, clockwise: shape.clockwise ?? false)
            let arc = UIBezierPath(arcCenter: CGPoint(x: n(shape.cx), y: n(shape.cy)), radius: n(shape.r),
                                   startAngle: CGFloat(start * .pi / 180), endAngle: CGFloat((start + sweep) * .pi / 180),
                                   clockwise: sweep >= 0)
            path.addPath(arc.cgPath)
        case "polygon", "polyline":
            path.addLines(between: (shape.points ?? []).map { CGPoint(x: $0.x, y: $0.y) })
            if shape.kind == "polygon" { path.closeSubpath() }
        case "path":
            for command in shape.commands ?? [] {
                let point = CGPoint(x: n(command.x), y: n(command.y))
                switch command.op {
                case "M": path.move(to: point)
                case "L": path.addLine(to: point)
                case "Q": path.addQuadCurve(to: point, control: CGPoint(x: n(command.x1), y: n(command.y1)))
                case "C": path.addCurve(to: point, control1: CGPoint(x: n(command.x1), y: n(command.y1)), control2: CGPoint(x: n(command.x2), y: n(command.y2)))
                case "Z": path.closeSubpath()
                default: break
                }
            }
        default: break
        }
        var transform = fit
        return path.copy(using: &transform) ?? path
    }

    private func gradientLayer(_ gradient: Scene.Gradient, _ fit: CGAffineTransform, frame: CGRect, opacity: Double = 1) -> CAGradientLayer {
        let layer = CAGradientLayer()
        layer.frame = frame
        layer.colors = gradient.stops.compactMap { color($0.color, opacity: opacity) }
        layer.locations = gradient.stops.map { NSNumber(value: $0.offset) }
        let unit = { (x: Double, y: Double) -> CGPoint in
            let point = CGPoint(x: x, y: y).applying(fit)
            return CGPoint(x: (point.x - frame.minX) / max(frame.width, 1), y: (point.y - frame.minY) / max(frame.height, 1))
        }
        if gradient.kind == "radial" {
            let cx = gradient.cx ?? 0, cy = gradient.cy ?? 0, r = gradient.r ?? 0
            layer.type = .radial
            layer.startPoint = unit(cx, cy)
            let edge = unit(cx + r, cy + r)
            layer.endPoint = edge
        } else {
            layer.type = .axial
            layer.startPoint = unit(gradient.x1 ?? 0, gradient.y1 ?? 0)
            layer.endPoint = unit(gradient.x2 ?? 0, gradient.y2 ?? 0)
        }
        return layer
    }

    private func transform(_ rest: Rest, _ fit: CGAffineTransform) -> CATransform3D {
        var value = CATransform3DMakeTranslation(CGFloat(rest.offsetX) * fit.a, CGFloat(rest.offsetY) * fit.d, 0)
        value = CATransform3DRotate(value, CGFloat(rest.rotation * .pi / 180), 0, 0, 1)
        return CATransform3DScale(value, CGFloat(rest.scaleX), CGFloat(rest.scaleY), 1)
    }

    // MARK: Rendering

    private func render(changed: Bool) {
        precondition(Thread.isMainThread)
        guard !disposed else { return }
        let bounds = host.bounds
        guard bounds.width > 0, bounds.height > 0 else { return }
        renderedSize = bounds.size
        let fit = self.fit
        let scale = sqrt(fit.a * fit.d)
        let screen = host.window?.screen.scale ?? UIScreen.main.scale
        let reduceMotion = reducesMotion()
        let now = CACurrentMediaTime()
        let previous = rests
        var nextRests: [String: Rest] = [:]
        var nextStarts: [String: (Scene.Animation, CFTimeInterval)] = [:]

        CATransaction.begin()
        CATransaction.setDisableActions(true)
        cycleWorkItems.forEach { $0.cancel() }
        cycleWorkItems.removeAll()
        root.frame = bounds
        root.sublayers?.forEach { $0.removeFromSuperlayer() }
        root.backgroundColor = nil
        if let background = scene.background {
            if let gradient = background.gradient {
                root.addSublayer(gradientLayer(gradient, fit, frame: bounds))
            } else {
                root.backgroundColor = color(background.color)
            }
        }

        for layer in scene.layers {
            let pivot = CGPoint(x: layer.pivotX ?? scene.width / 2, y: layer.pivotY ?? scene.height / 2).applying(fit)
            let anchor = CGPoint(x: pivot.x / bounds.width, y: pivot.y / bounds.height)
            func stage() -> CALayer {
                let stage = CALayer()
                stage.bounds = CGRect(origin: .zero, size: bounds.size)
                stage.anchorPoint = anchor
                stage.position = pivot
                return stage
            }
            let holder = stage(), animated = stage(), base = stage(), clip = CALayer()
            holder.addSublayer(animated)
            animated.addSublayer(base)
            base.addSublayer(clip)
            clip.frame = CGRect(origin: .zero, size: bounds.size)
            root.addSublayer(holder)

            let rest = Rest(rotation: layer.rotationDeg ?? 0, scaleX: layer.scaleX ?? 1, scaleY: layer.scaleY ?? 1,
                            offsetX: layer.offsetX ?? 0, offsetY: layer.offsetY ?? 0)
            nextRests[layer.id] = rest
            base.transform = transform(rest, fit)
            base.opacity = Float(layer.opacity ?? 1)
            if let rect = layer.clip {
                let mask = CAShapeLayer()
                mask.path = CGPath(rect: CGRect(x: rect.x, y: rect.y, width: rect.w, height: rect.h).applying(fit), transform: nil)
                clip.mask = mask
            }
            var strokes: [CAShapeLayer] = []
            var textLayers: [(GofastrCanvasTextLayer, Scene.Shape)] = []
            for shape in layer.shapes {
                let sub = draw(shape, fit, scale: scale, screen: screen, bounds: bounds, strokes: &strokes)
                if shape.kind == "text", let tl = sub.sublayers?.first as? GofastrCanvasTextLayer {
                    textLayers.append((tl, shape))
                }
                clip.addSublayer(sub)
            }
            guard let animation = layer.animation else { continue }
            if animation.kind == "flip-y" {
                var perspective = CATransform3DIdentity
                perspective.m34 = -1 / (2.5 * max(bounds.width, bounds.height))
                holder.sublayerTransform = perspective
            }
            if animation.kind == "spring" {
                guard changed, !reduceMotion else { continue }
                springs(animation, layer: layer.id, base: base, animated: animated, rest: rest, previous: previous, fit: fit)
                continue
            }
            let start: CFTimeInterval
            if let prior = starts[layer.id], prior.0 == animation { start = prior.1 } else { start = now }
            nextStarts[layer.id] = (animation, start)
            if animation.kind == "cycle" {
                runCycle(animation, on: animated, texts: textLayers, fit: fit,
                         elapsedMs: (now - start) * 1000, reduceMotion: reduceMotion)
                runOpacityFrames(animation, on: animated, elapsedMs: (now - start) * 1000, reduceMotion: reduceMotion, fireHaptics: (animation.frames ?? []).isEmpty)
                continue
            }
            run(animation, on: animated, strokes: strokes, begin: start, reduceMotion: reduceMotion)
            if let opFrames = animation.opacityFrames, !opFrames.isEmpty {
                runOpacityFrames(animation, on: animated, elapsedMs: (now - start) * 1000, reduceMotion: reduceMotion, fireHaptics: true)
            }
        }
        CATransaction.commit()
        rests = nextRests
        starts = nextStarts
        layoutRegions(fit)
    }

    private func draw(_ shape: Scene.Shape, _ fit: CGAffineTransform, scale: CGFloat, screen: CGFloat, bounds: CGRect, strokes: inout [CAShapeLayer]) -> CALayer {
        let group = CALayer()
        group.frame = CGRect(origin: .zero, size: bounds.size)
        group.opacity = Float(shape.opacity ?? 1)
        if shape.kind == "text" {
            group.addSublayer(text(shape, fit, scale: scale, screen: screen))
            if let shadow = shape.shadow, let text = group.sublayers?.first { apply(shadow, to: text, path: nil, scale: scale) }
            return group
        }
        let outline = path(shape, fit)
        let lineWidth = CGFloat(shape.strokeWidth ?? 0) * scale
        let cap: CAShapeLayerLineCap = shape.lineCap == "round" ? .round : shape.lineCap == "square" ? .square : .butt
        let join: CAShapeLayerLineJoin = shape.lineJoin == "round" ? .round : shape.lineJoin == "bevel" ? .bevel : .miter
        if let shadow = shape.shadow {
            let caster = CALayer()
            caster.frame = group.bounds
            let silhouette = CGMutablePath()
            if shape.fill != nil { silhouette.addPath(outline) }
            if shape.stroke != nil, lineWidth > 0 {
                silhouette.addPath(outline.copy(strokingWithWidth: lineWidth, lineCap: cap == .round ? .round : cap == .square ? .square : .butt,
                                                lineJoin: join == .round ? .round : join == .bevel ? .bevel : .miter, miterLimit: 10))
            }
            apply(shadow, to: caster, path: silhouette, scale: scale)
            group.addSublayer(caster)
        }
        if let fill = shape.fill {
            if let gradient = fill.gradient {
                let painted = gradientLayer(gradient, fit, frame: group.bounds)
                let mask = CAShapeLayer()
                mask.path = outline
                painted.mask = mask
                group.addSublayer(painted)
            } else {
                let painted = CAShapeLayer()
                painted.path = outline
                painted.fillColor = color(fill.color)
                painted.strokeColor = nil
                group.addSublayer(painted)
            }
        }
        if let stroke = shape.stroke, lineWidth > 0 {
            let line = CAShapeLayer()
            line.path = outline
            line.fillColor = nil
            line.strokeColor = color(stroke)
            line.lineWidth = lineWidth
            line.lineCap = cap
            line.lineJoin = join
            if let dash = shape.lineDash, !dash.isEmpty {
                line.lineDashPattern = dash.map { NSNumber(value: Double($0) * Double(scale)) }
            }
            line.strokeStart = CGFloat(shape.strokeStart ?? 0)
            line.strokeEnd = CGFloat(shape.strokeEnd ?? 1)
            line.contentsScale = screen
            group.addSublayer(line)
            strokes.append(line)
        }
        return group
    }

    private func text(_ shape: Scene.Shape, _ fit: CGAffineTransform, scale: CGFloat, screen: CGFloat) -> CALayer {
        let weight: UIFont.Weight
        switch shape.weight {
        case "medium": weight = .medium
        case "semibold": weight = .semibold
        case "bold": weight = .bold
        case "heavy": weight = .heavy
        default: weight = .regular
        }
        let size = CGFloat(shape.fontSize ?? 12) * scale
        let font = shape.tabular == true ? UIFont.monospacedDigitSystemFont(ofSize: size, weight: weight) : UIFont.systemFont(ofSize: size, weight: weight)
        let ink = shape.fill?.color.flatMap { color($0) }.map { UIColor(cgColor: $0) } ?? UIColor.label.resolvedColor(with: host.traitCollection)
        let string = NSAttributedString(string: shape.text ?? "", attributes: [.font: font, .foregroundColor: ink])
        let measured = string.size()
        let anchor = CGPoint(x: shape.x ?? 0, y: shape.y ?? 0).applying(fit)
        let x: CGFloat
        switch shape.align {
        case "center": x = anchor.x - measured.width / 2
        case "right": x = anchor.x - measured.width
        default: x = anchor.x
        }
        let layer = GofastrCanvasTextLayer()
        layer.text = string
        layer.contentsScale = screen
        layer.frame = CGRect(x: x, y: anchor.y - measured.height / 2, width: ceil(measured.width) + 1, height: ceil(measured.height))
        layer.setNeedsDisplay()
        return layer
    }

    private func apply(_ shadow: Scene.Shadow, to layer: CALayer, path: CGPath?, scale: CGFloat) {
        layer.shadowColor = color(shadow.color)
        layer.shadowOpacity = Float(shadow.opacity ?? 1)
        layer.shadowRadius = CGFloat(shadow.blur ?? 0) * scale / 2
        layer.shadowOffset = CGSize(width: CGFloat(shadow.dx ?? 0) * scale, height: CGFloat(shadow.dy ?? 0) * scale)
        if let path { layer.shadowPath = path }
    }

    // MARK: Animation

    private func run(_ animation: Scene.Animation, on layer: CALayer, strokes: [CAShapeLayer], begin: CFTimeInterval, reduceMotion: Bool) {
        let (from, to) = GofastrCanvasPaint.range(animation)
        let repeats = animation.repeatCount ?? 0
        let reverse = animation.autoReverse ?? false
        let degrees = animation.kind == "spin" || animation.kind == "flip-y"
        let convert = { (value: Double) in degrees ? value * .pi / 180 : value }
        let keyPath: String
        switch animation.kind {
        case "spin": keyPath = "transform.rotation.z"
        case "flip-y": keyPath = "transform.rotation.y"
        case "pulse": keyPath = animation.property == "opacity" ? "opacity" : "transform.scale"
        case "stroke": keyPath = "strokeEnd"
        default: return
        }
        let targets: [CALayer] = animation.kind == "stroke" ? strokes : [layer]
        if reduceMotion {
            let still = repeats < 0 || reverse ? from : to
            for target in targets { target.setValue(convert(still), forKeyPath: keyPath) }
            return
        }
        let timing: CAMediaTimingFunction
        switch animation.easing {
        case "linear":
            timing = CAMediaTimingFunction(name: .linear)
        case "ease-out":
            timing = CAMediaTimingFunction(name: .easeOut)
        case "ease-in-out":
            timing = CAMediaTimingFunction(name: .easeInEaseOut)
        case "decelerate":
            timing = CAMediaTimingFunction(controlPoints: 0.16, 0.84, 0.26, 1.0)
        default:
            timing = CAMediaTimingFunction(name: animation.kind == "spin" ? .linear : .easeInEaseOut)
        }
        let delaySec = Double(animation.delayMs ?? 0) / 1000.0
        for target in targets {
            let basic = CABasicAnimation(keyPath: keyPath)
            basic.fromValue = convert(from)
            basic.toValue = convert(to)
            basic.duration = GofastrCanvasPaint.duration(animation)
            basic.repeatCount = repeats < 0 ? .infinity : Float(repeats + 1)
            basic.autoreverses = reverse
            basic.timingFunction = timing
            let startAt = target.convertTime(begin + delaySec, from: nil)
            basic.beginTime = startAt
            basic.fillMode = .both
            basic.isRemovedOnCompletion = false
            target.add(basic, forKey: "gofastr.canvas")

            if let peak = animation.scalePeak, peak > 0, (animation.kind == "spin" || animation.kind == "flip-y") {
                let swell = CAKeyframeAnimation(keyPath: "transform.scale")
                swell.values = [0.88, peak, 1.0]
                swell.keyTimes = [0.0, 0.40, 1.0]
                swell.duration = basic.duration
                swell.timingFunction = CAMediaTimingFunction(name: .easeOut)
                swell.beginTime = startAt
                swell.fillMode = .both
                swell.isRemovedOnCompletion = false
                target.add(swell, forKey: "gofastr.canvas.swell")
            }

            if let idleMs = animation.idleDurationMs, idleMs > 0, animation.kind == "spin", repeats >= 0 {
                let idle = CABasicAnimation(keyPath: "transform.rotation.z")
                idle.fromValue = convert(to)
                idle.toValue = convert(to + 360.0)
                idle.duration = Double(idleMs) / 1000.0
                idle.repeatCount = .infinity
                idle.timingFunction = CAMediaTimingFunction(name: .linear)
                idle.beginTime = startAt + basic.duration * Double(repeats + 1)
                idle.fillMode = .forwards
                idle.isRemovedOnCompletion = false
                target.add(idle, forKey: "gofastr.canvas.idle")
            }
        }
    }

    private func runCycle(_ animation: Scene.Animation, on layer: CALayer, texts: [(GofastrCanvasTextLayer, Scene.Shape)],
                          fit: CGAffineTransform, elapsedMs: Double, reduceMotion: Bool) {
        guard let frames = animation.frames, let first = frames.first, let final = frames.last, !texts.isEmpty else { return }
        let originals = texts.map { ($0.0, $0.1, $0.0.text) }
        func display(_ frameText: String) {
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            for (textLayer, shape, original) in originals {
                guard original.length > 0 else { continue }
                let attrs = original.attributes(at: 0, effectiveRange: nil)
                let next = NSAttributedString(string: frameText, attributes: attrs)
                let measured = next.size()
                let anchor = CGPoint(x: shape.x ?? 0, y: shape.y ?? 0).applying(fit)
                let x: CGFloat
                switch shape.align {
                case "center": x = anchor.x - measured.width / 2
                case "right": x = anchor.x - measured.width
                default: x = anchor.x
                }
                textLayer.text = next
                textLayer.frame = CGRect(x: x, y: anchor.y - measured.height / 2, width: ceil(measured.width) + 1, height: ceil(measured.height))
                textLayer.setNeedsDisplay()
            }
            CATransaction.commit()
        }
        if reduceMotion {
            display(final)
            return
        }
        let baseStepMs = Double(animation.stepMs ?? 72)
        let delayMs = Double(animation.delayMs ?? 0)
        let decelerate = animation.decelerate == true
        let endSpring = animation.endSpring == true
        let tickHaptic = animation.tickHaptic
        let endHaptic = animation.endHaptic

        var cumulativeMs = delayMs
        var currentFrame = first
        let total = frames.count
        for (idx, frameText) in frames.enumerated() {
            let isLast = (idx == total - 1)
            let progress = total > 1 ? Double(idx) / Double(total - 1) : 1.0
            let stepDur = decelerate ? baseStepMs * (0.72 + progress * progress * 1.95) : baseStepMs
            let fireAt = cumulativeMs
            cumulativeMs += stepDur
            if fireAt < elapsedMs {
                currentFrame = frameText
                continue
            }

            let item = DispatchWorkItem { [weak self, weak layer] in
                guard let self, !self.disposed, let layer else { return }
                display(frameText)
                if isLast {
                    if endSpring {
                        let pop = CASpringAnimation(keyPath: "transform.scale")
                        pop.mass = 1
                        pop.stiffness = 320
                        pop.damping = 14
                        pop.fromValue = 1.24
                        pop.toValue = 1.0
                        pop.duration = pop.settlingDuration
                        layer.add(pop, forKey: "gofastr.canvas.cycle.pop")
                    }
                    if let h = endHaptic, !h.isEmpty, self.host.window != nil {
                        Self.fireCanvasHaptic(h, intensity: 1.0)
                    }
                } else if let h = tickHaptic, !h.isEmpty, self.host.window != nil {
                    let intensity = max(0.30, 0.72 - progress * 0.42)
                    Self.fireCanvasHaptic(h, intensity: CGFloat(intensity))
                }
            }
            cycleWorkItems.append(item)
            DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(Int(fireAt - elapsedMs)), execute: item)
        }
        display(currentFrame)
    }

    private func runOpacityFrames(_ animation: Scene.Animation, on layer: CALayer, elapsedMs: Double, reduceMotion: Bool, fireHaptics: Bool) {
        guard let frames = animation.opacityFrames, let first = frames.first, let final = frames.last else { return }
        func applyOpacity(_ v: Double) {
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            layer.opacity = Float(max(0.0, min(1.0, v)))
            CATransaction.commit()
        }
        if reduceMotion {
            applyOpacity(final)
            return
        }
        let baseStepMs = Double(animation.stepMs ?? 72)
        let delayMs = Double(animation.delayMs ?? 0)
        let decelerate = animation.decelerate == true
        let endSpring = animation.endSpring == true
        let tickHaptic = fireHaptics ? animation.tickHaptic : nil
        let endHaptic = fireHaptics ? animation.endHaptic : nil

        var cumulativeMs = delayMs
        var currentVal = first
        let total = frames.count
        for (idx, opVal) in frames.enumerated() {
            let isLast = (idx == total - 1)
            let progress = total > 1 ? Double(idx) / Double(total - 1) : 1.0
            let stepDur = decelerate ? baseStepMs * (0.72 + progress * progress * 1.95) : baseStepMs
            let fireAt = cumulativeMs
            cumulativeMs += stepDur
            if fireAt < elapsedMs {
                currentVal = opVal
                continue
            }
            let item = DispatchWorkItem { [weak self, weak layer] in
                guard let self, !self.disposed, let layer else { return }
                applyOpacity(opVal)
                if isLast {
                    if endSpring {
                        let pop = CASpringAnimation(keyPath: "transform.scale")
                        pop.mass = 1
                        pop.stiffness = 320
                        pop.damping = 14
                        pop.fromValue = 1.20
                        pop.toValue = 1.0
                        pop.duration = pop.settlingDuration
                        layer.add(pop, forKey: "gofastr.canvas.opcycle.pop")
                    }
                    if let h = endHaptic, !h.isEmpty, self.host.window != nil {
                        Self.fireCanvasHaptic(h, intensity: 1.0)
                    }
                } else if let h = tickHaptic, !h.isEmpty, self.host.window != nil {
                    let intensity = max(0.30, 0.72 - progress * 0.42)
                    Self.fireCanvasHaptic(h, intensity: CGFloat(intensity))
                }
            }
            cycleWorkItems.append(item)
            DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(Int(fireAt - elapsedMs)), execute: item)
        }
        applyOpacity(currentVal)
    }

    private static func fireCanvasHaptic(_ style: String, intensity: CGFloat) {
        switch style {
        case "light":
            let g = UIImpactFeedbackGenerator(style: .light); g.prepare(); g.impactOccurred(intensity: intensity)
        case "medium":
            let g = UIImpactFeedbackGenerator(style: .medium); g.prepare(); g.impactOccurred(intensity: intensity)
        case "heavy":
            let g = UIImpactFeedbackGenerator(style: .heavy); g.prepare(); g.impactOccurred(intensity: intensity)
        case "rigid":
            let g = UIImpactFeedbackGenerator(style: .rigid); g.prepare(); g.impactOccurred(intensity: intensity)
        case "success":
            let g = UINotificationFeedbackGenerator(); g.prepare(); g.notificationOccurred(.success)
        case "warning":
            let g = UINotificationFeedbackGenerator(); g.prepare(); g.notificationOccurred(.warning)
        case "error":
            let g = UINotificationFeedbackGenerator(); g.prepare(); g.notificationOccurred(.error)
        default: break
        }
    }

    private func springs(_ animation: Scene.Animation, layer id: String, base: CALayer, animated: CALayer, rest: Rest, previous: [String: Rest], fit: CGAffineTransform) {
        let (stiffness, damping, duration) = GofastrCanvasPaint.spring(animation)
        func spring(_ keyPath: String, from: Any, to: Any) -> CASpringAnimation {
            let spring = CASpringAnimation(keyPath: keyPath)
            spring.mass = 1
            spring.stiffness = CGFloat(stiffness)
            spring.damping = CGFloat(damping)
            spring.initialVelocity = 0
            spring.duration = duration
            spring.fromValue = from
            spring.toValue = to
            return spring
        }
        if let old = previous[id] {
            if old != rest {
                base.add(spring("transform", from: NSValue(caTransform3D: transform(old, fit)), to: NSValue(caTransform3D: transform(rest, fit))), forKey: "gofastr.canvas.spring")
            }
            return
        }
        let from = animation.from ?? 0
        switch animation.property {
        case "scale": animated.add(spring("transform.scale", from: from, to: 1), forKey: "gofastr.canvas")
        case "rotation": animated.add(spring("transform.rotation.z", from: from * .pi / 180, to: 0), forKey: "gofastr.canvas")
        case "offset-x": animated.add(spring("transform.translation.x", from: from * Double(fit.a), to: 0), forKey: "gofastr.canvas")
        case "offset-y": animated.add(spring("transform.translation.y", from: from * Double(fit.d), to: 0), forKey: "gofastr.canvas")
        default: break
        }
    }

    // MARK: Hit regions and accessibility

    private func rebuildRegions() {
        var existingByKey: [String: GofastrCanvasRegionButton] = [:]
        for button in regions {
            existingByKey[button.regionKey] = button
        }
        var nextRegions: [GofastrCanvasRegionButton] = []
        var keptKeys = Set<String>()
        for region in scene.hitRegions ?? [] {
            let key = region.key
            let button: GofastrCanvasRegionButton
            if let reused = existingByKey[key], !keptKeys.contains(key) {
                button = reused
                keptKeys.insert(key)
            } else {
                button = GofastrCanvasRegionButton(type: .custom)
                button.regionKey = key
                host.addSubview(button)
            }
            button.isAccessibilityElement = true
            button.accessibilityLabel = region.label
            button.accessibilityTraits = .button
            button.accessibilityIdentifier = "native.canvas.region.\(key)"
            button.setPrimaryTrigger { [weak self] in
                guard let self, !self.disposed else { return }
                self.emit?(key)
            }
            // Keep subview z-order aligned with declaration order for overlapping hit tests.
            host.bringSubviewToFront(button)
            nextRegions.append(button)
        }
        for button in regions where !nextRegions.contains(where: { $0 === button }) {
            button.removeFromSuperview()
        }
        regions = nextRegions
        let label = scene.accessibilityLabel ?? ""
        host.isUserInteractionEnabled = !regions.isEmpty
        if regions.isEmpty {
            // A static scene is one image; without a label it is decoration.
            summaryElement = nil
            host.isAccessibilityElement = !label.isEmpty
            host.accessibilityElementsHidden = label.isEmpty
            host.accessibilityLabel = label.isEmpty ? nil : label
            host.accessibilityTraits = label.isEmpty ? [] : .image
            host.accessibilityElements = nil
        } else {
            host.isAccessibilityElement = false
            host.accessibilityElementsHidden = false
            host.accessibilityLabel = nil
            host.accessibilityTraits = []
            if !label.isEmpty {
                let summary = summaryElement ?? UIAccessibilityElement(accessibilityContainer: host)
                summary.accessibilityLabel = label
                summary.accessibilityTraits = .image
                summary.accessibilityFrameInContainerSpace = host.bounds
                summaryElement = summary
            } else {
                summaryElement = nil
            }
            updateAccessibilityOrder(useFrames: false)
        }
    }

    /// Orders hit-region buttons in visual reading order (top-to-bottom, leading-to-trailing)
    /// so VoiceOver and Full Keyboard Access Tab order agree while subviews keep z-order.
    private func updateAccessibilityOrder(useFrames: Bool) {
        guard !regions.isEmpty else { return }
        let rtl = host.effectiveUserInterfaceLayoutDirection == .rightToLeft
        let specs = scene.hitRegions ?? []
        let indexed = regions.enumerated().map { (idx: $0.offset, button: $0.element) }
        let ordered = indexed.sorted { a, b in
            let rectA: CGRect = useFrames
                ? a.button.frame
                : (a.idx < specs.count ? CGRect(x: specs[a.idx].x, y: specs[a.idx].y, width: specs[a.idx].w, height: specs[a.idx].h).standardized : .zero)
            let rectB: CGRect = useFrames
                ? b.button.frame
                : (b.idx < specs.count ? CGRect(x: specs[b.idx].x, y: specs[b.idx].y, width: specs[b.idx].w, height: specs[b.idx].h).standardized : .zero)
            let leadA = rtl ? -rectA.maxX : rectA.minX
            let leadB = rtl ? -rectB.maxX : rectB.minX
            let keyA = (Int(rectA.minY.rounded()), Int(leadA.rounded()), a.idx)
            let keyB = (Int(rectB.minY.rounded()), Int(leadB.rounded()), b.idx)
            return keyA < keyB
        }.map(\.button)
        var elements: [Any] = []
        if let summary = summaryElement {
            summary.accessibilityFrameInContainerSpace = host.bounds
            elements.append(summary)
        }
        host.accessibilityElements = elements + ordered
    }

    private func layoutRegions(_ fit: CGAffineTransform) {
        for (button, region) in zip(regions, scene.hitRegions ?? []) {
            button.frame = CGRect(x: region.x, y: region.y, width: region.w, height: region.h).applying(fit).standardized
        }
        updateAccessibilityOrder(useFrames: true)
    }

    func dispose() {
        precondition(Thread.isMainThread)
        guard !disposed else { return }
        disposed = true
        NotificationCenter.default.removeObserver(self, name: UIAccessibility.reduceMotionStatusDidChangeNotification, object: nil)
        cycleWorkItems.forEach { $0.cancel() }
        cycleWorkItems.removeAll()
        emit = nil
        host.laidOut = nil
        host.appearanceChanged = nil
        regions.forEach { $0.removeFromSuperview() }
        regions.removeAll()
        summaryElement = nil
        host.accessibilityElements = nil
        root.sublayers?.forEach { $0.removeAllAnimations(); $0.removeFromSuperlayer() }
    }
}
#endif
