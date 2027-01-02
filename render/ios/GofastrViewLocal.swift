import Foundation

// Client-side local state and animation sequences of view/v1 trees,
// matching nativeui.LocalStore and the WebView renderer.
//
// A scope is a node that declares LocalState. Its key is "#" and its ID, or
// for a node without one, its parent's key and its index ("/" for an
// unidentified root). A key used by a binding or mutation resolves to the
// nearest enclosing scope that declares it.

/// A local-state value.
struct MobileLocalValue: Equatable {
    var type: String
    var bool = false
    var number = 0.0
    var string = ""

    init(type: String, bool: Bool = false, number: Double = 0, string: String = "") {
        self.type = type
        self.bool = bool
        self.number = number
        self.string = string
    }

    init(declared decl: MobileLocalStateVar) {
        self.init(type: decl.type, bool: decl.bool ?? false, number: decl.number ?? 0, string: decl.string ?? "")
    }

    var truthy: Bool {
        switch type {
        case "bool": return bool
        case "number": return number != 0
        case "string": return !string.isEmpty
        default: return false
        }
    }

    /// The value as a text template shows it, as Go's
    /// strconv.FormatFloat(x, 'f', -1, 64) writes numbers.
    var text: String {
        switch type {
        case "bool": return bool ? "true" : "false"
        case "number": return mobileLocalNumberText(number)
        default: return string
        }
    }
}

/// Writes a number in its shortest round-trip form without an exponent.
func mobileLocalNumberText(_ n: Double) -> String {
    guard n.isFinite else { return "0" }
    if n == 0 { return "0" }
    var text = "\(n)"
    if text.hasSuffix(".0") { text.removeLast(2) }
    guard let e = text.firstIndex(where: { $0 == "e" || $0 == "E" }) else { return text }
    let mantissa = String(text[..<e])
    let exponent = Int(text[text.index(after: e)...]) ?? 0
    let negative = mantissa.hasPrefix("-")
    let bare = negative ? String(mantissa.dropFirst()) : mantissa
    let dot = bare.firstIndex(of: ".").map { bare.distance(from: bare.startIndex, to: $0) } ?? bare.count
    var digits = bare.replacingOccurrences(of: ".", with: "")
    let point = dot + exponent
    var out: String
    if point <= 0 {
        out = "0." + String(repeating: "0", count: -point) + digits
    } else if point >= digits.count {
        out = digits + String(repeating: "0", count: point - digits.count)
    } else {
        let at = digits.index(digits.startIndex, offsetBy: point)
        digits.insert(".", at: at)
        out = digits
    }
    if out.contains(".") {
        while out.hasSuffix("0") { out.removeLast() }
        if out.hasSuffix(".") { out.removeLast() }
    }
    return (negative ? "-" : "") + out
}

func mobileLocalConditionHolds(_ c: MobileLocalCondition, _ v: MobileLocalValue) -> Bool {
    switch c.op {
    case "truthy": return v.truthy
    case "falsy": return !v.truthy
    case "eq", "neq":
        var same = false
        switch v.type {
        case "bool": same = v.bool == (c.bool ?? false)
        case "number": same = v.number == (c.number ?? 0)
        case "string": same = v.string == (c.string ?? "")
        default: break
        }
        return same == (c.op == "eq")
    case "gt": return v.type == "number" && v.number > (c.number ?? 0)
    case "gte": return v.type == "number" && v.number >= (c.number ?? 0)
    case "lt": return v.type == "number" && v.number < (c.number ?? 0)
    case "lte": return v.type == "number" && v.number <= (c.number ?? 0)
    default: return false
    }
}

/// The value m makes of current, or nil when m does not apply to its type.
/// control is a switch's, picker's or slider's new value, which a "set" writes.
func mobileNextLocalValue(_ current: MobileLocalValue, _ m: MobileLocalMutation, control: MobileLocalValue?) -> MobileLocalValue? {
    var next = current
    switch m.op {
    case "toggle":
        guard current.type == "bool" else { return nil }
        next.bool.toggle()
    case "set":
        let src = control ?? MobileLocalValue(type: current.type, bool: m.bool ?? false, number: m.number ?? 0, string: m.string ?? "")
        guard src.type == current.type else { return nil }
        next = MobileLocalValue(type: current.type, bool: src.bool, number: src.number, string: src.string)
    case "increment", "decrement":
        guard current.type == "number" else { return nil }
        var step = m.number ?? 0
        if step == 0 { step = 1 }
        next.number = current.number + (m.op == "decrement" ? -step : step)
    case "cycle":
        guard current.type == "string", let cycle = m.cycle, !cycle.isEmpty else { return nil }
        let i = cycle.firstIndex(of: current.string) ?? -1
        next.string = cycle[(i + 1) % cycle.count]
    default:
        return nil
    }
    return next
}

func mobileMergeStyle(_ base: MobileViewStyle?, _ over: MobileViewStyle) -> MobileViewStyle {
    guard let b = base else { return over }
    return MobileViewStyle(
        background: over.background ?? b.background, blur: over.blur ?? b.blur, border: over.border ?? b.border,
        shadow: over.shadow ?? b.shadow, padding: over.padding ?? b.padding, flex: over.flex ?? b.flex,
        width: over.width ?? b.width, height: over.height ?? b.height, minWidth: over.minWidth ?? b.minWidth,
        minHeight: over.minHeight ?? b.minHeight, maxWidth: over.maxWidth ?? b.maxWidth, maxHeight: over.maxHeight ?? b.maxHeight,
        opacity: over.opacity ?? b.opacity, rotationDeg: over.rotationDeg ?? b.rotationDeg, scale: over.scale ?? b.scale,
        offsetX: over.offsetX ?? b.offsetX, offsetY: over.offsetY ?? b.offsetY, safeArea: over.safeArea ?? b.safeArea,
        showsIndicator: over.showsIndicator ?? b.showsIndicator, clipToBounds: over.clipToBounds ?? b.clipToBounds,
        multiTouch: over.multiTouch ?? b.multiTouch, aspectRatio: over.aspectRatio ?? b.aspectRatio,
        widthFraction: over.widthFraction ?? b.widthFraction, heightFraction: over.heightFraction ?? b.heightFraction,
        clipShape: over.clipShape ?? b.clipShape)
}

func mobileMergeTextStyle(_ base: MobileViewTextStyle?, _ over: MobileViewTextStyle) -> MobileViewTextStyle {
    guard let b = base else { return over }
    return MobileViewTextStyle(
        size: over.size ?? b.size, weight: over.weight ?? b.weight, colorHex: over.colorHex ?? b.colorHex,
        align: over.align ?? b.align, tabular: over.tabular ?? b.tabular, monospace: over.monospace ?? b.monospace,
        adjustsToFit: over.adjustsToFit ?? b.adjustsToFit, shadow: over.shadow ?? b.shadow)
}

func mobileLocalScopeKey(_ node: MobileViewNode, parent: String, index: Int) -> String {
    if let id = node.id, !id.isEmpty { return "#" + id }
    if parent.isEmpty { return "/" }
    return parent == "/" ? "/\(index)" : "\(parent)/\(index)"
}

/// A node's reconcile identity in Go's tree: its parent's path, then "#" and
/// its ID, or "~" and its index among its unkeyed siblings, hidden ones
/// counted. Keyed siblings are not counted, so Go adding or removing one
/// leaves an unkeyed control's path, and its view, as they were.
func mobileLocalSourcePath(parent: String, segment: String) -> String {
    if parent.isEmpty { return "/" }
    return (parent == "/" ? "/" : parent + "/") + segment
}

/// Keeps the local-state values of one mounted view tree.
final class MobileLocalStore {
    private struct Entry {
        var decl: MobileLocalStateVar
        var value: MobileLocalValue
    }

    private var scopes: [String: [String: Entry]] = [:]

    /// Whether a tree declares local state anywhere.
    static func declaresLocal(_ node: MobileViewNode) -> Bool {
        if !(node.localState?.isEmpty ?? true) { return true }
        return (node.children ?? []).contains(where: declaresLocal)
    }

    private static func clamp(_ v: MobileLocalValue, _ decl: MobileLocalStateVar) -> MobileLocalValue {
        guard v.type == "number" else { return v }
        var out = v
        out.number = Swift.max(-1e9, Swift.min(1e9, out.number))
        if let lo = decl.min { out.number = Swift.max(lo, out.number) }
        if let hi = decl.max { out.number = Swift.min(hi, out.number) }
        return out
    }

    /// Records the values declared in root. A new key starts at its declared
    /// value, a "server" key takes a changed declared value, and keys and
    /// scopes no longer declared are forgotten.
    func sync(_ root: MobileViewNode?) {
        var seen = Set<String>()
        func walk(_ node: MobileViewNode, _ key: String) {
            if let state = node.localState, !state.isEmpty {
                seen.insert(key)
                var vars = scopes[key] ?? [:]
                for name in vars.keys where state[name] == nil { vars[name] = nil }
                for (name, decl) in state {
                    guard var e = vars[name], e.decl.type == decl.type else {
                        vars[name] = Entry(decl: decl, value: MobileLocalValue(declared: decl))
                        continue
                    }
                    if decl.reconcile == "server" && MobileLocalValue(declared: e.decl) != MobileLocalValue(declared: decl) {
                        e.value = MobileLocalValue(declared: decl)
                    }
                    e.decl = decl
                    e.value = Self.clamp(e.value, decl)
                    vars[name] = e
                }
                scopes[key] = vars
            }
            for (i, child) in (node.children ?? []).enumerated() {
                walk(child, mobileLocalScopeKey(child, parent: key, index: i))
            }
        }
        if let root { walk(root, mobileLocalScopeKey(root, parent: "", index: 0)) }
        for key in scopes.keys where !seen.contains(key) { scopes[key] = nil }
    }

    private func scope(of key: String, in chain: [String]) -> String? {
        for scope in chain.reversed() where scopes[scope]?[key] != nil { return scope }
        return nil
    }

    private func value(_ key: String, in chain: [String]) -> MobileLocalValue? {
        guard let scope = scope(of: key, in: chain) else { return nil }
        return scopes[scope]?[key]?.value
    }

    /// The value key has in scope, for tests and diagnostics.
    func value(of key: String, scope: String) -> MobileLocalValue? { scopes[scope]?[key]?.value }

    /// The tree root shows with the store's values: nodes whose visible
    /// condition fails are left out; text, checked, selected, open and
    /// active styles follow their bindings; mutations carry the scope that
    /// declares their key; sequences carry their node's key and trigger value.
    func resolve(_ root: MobileViewNode?) -> MobileViewNode? {
        guard let root else { return nil }
        return resolveNode(root, key: mobileLocalScopeKey(root, parent: "", index: 0), chain: [],
                           source: mobileLocalSourcePath(parent: "", segment: ""))
    }

    /// Stamps each node's localSourceKey once on a server tree so repeated
    /// resolve(_:) calls keep shared copy-on-write Storage on unchanged subtrees.
    func stampSourceKeys(_ root: MobileViewNode) -> MobileViewNode {
        stampNode(root, source: mobileLocalSourcePath(parent: "", segment: ""))
    }

    private func stampNode(_ node: MobileViewNode, source: String) -> MobileViewNode {
        var out = node
        if out.localSourceKey != source { out.localSourceKey = source }
        if let children = node.children {
            var kids: [MobileViewNode] = []
            kids.reserveCapacity(children.count)
            var changed = false
            var unkeyed = 0
            for child in children {
                let segment: String
                if let id = child.id, !id.isEmpty {
                    segment = "#" + id
                } else {
                    segment = "~\(unkeyed)"
                    unkeyed += 1
                }
                let stamped = stampNode(child, source: mobileLocalSourcePath(parent: source, segment: segment))
                if stamped != child { changed = true }
                kids.append(stamped)
            }
            if changed { out.children = kids }
        }
        return out
    }

    private func resolveNode(_ node: MobileViewNode, key: String, chain parent: [String], source: String) -> MobileViewNode? {
        var chain = parent
        if !(node.localState?.isEmpty ?? true) { chain.append(key) }
        var out = node
        if out.localSourceKey != source { out.localSourceKey = source }
        func scoped(_ m: MobileLocalMutation?) -> MobileLocalMutation? {
            guard var m else { return nil }
            m.scope = scope(of: m.key, in: chain)
            return m
        }
        if let b = node.bindings {
            if let c = b.visible, let v = value(c.key, in: chain), !mobileLocalConditionHolds(c, v) {
                return nil
            }
            if let template = b.textTemplate, !template.isEmpty {
                let text = mobileExpandTemplate(template) { self.value($0, in: chain)?.text }
                if node.kind == "text" {
                    if out.text != text { out.text = text }
                } else {
                    if out.label != text { out.label = text }
                }
            }
            if let k = b.checkedKey, let v = value(k, in: chain), v.type == "bool" {
                let next: Bool? = v.bool ? true : nil
                if out.checked != next { out.checked = next }
            }
            if let k = b.selectedKey, let v = value(k, in: chain), v.type == "string" {
                if out.selected != v.string { out.selected = v.string }
            }
            if let k = b.openKey, let v = value(k, in: chain), v.type == "bool" {
                let next: Bool? = v.bool ? true : nil
                if out.open != next { out.open = next }
            }
            if let c = b.activeWhen, let v = value(c.key, in: chain), mobileLocalConditionHolds(c, v) {
                if let s = b.activeStyle {
                    let merged = mobileMergeStyle(node.style, s)
                    if out.style != merged { out.style = merged }
                }
                if let t = b.activeTypography {
                    let merged = mobileMergeTextStyle(node.typography, t)
                    if out.typography != merged { out.typography = merged }
                }
            }
        }
        let nextMutation = scoped(node.localMutation)
        if out.localMutation != nextMutation { out.localMutation = nextMutation }
        let nextDismiss = scoped(node.dismissLocalMutation)
        if out.dismissLocalMutation != nextDismiss { out.dismissLocalMutation = nextDismiss }
        if var g = node.gestures, g.onTap?.localMutation != nil || g.onHold?.localMutation != nil || g.onMultiTap?.localMutation != nil || g.onSwipe?.localMutation != nil {
            if var tap = g.onTap { tap.localMutation = scoped(tap.localMutation); g = MobileViewGestures(onTap: tap, onHold: g.onHold, onMultiTap: g.onMultiTap, onSwipe: g.onSwipe, onScrub: g.onScrub, onDraw: g.onDraw, draggable: g.draggable, dropTarget: g.dropTarget, motion: g.motion) }
            if var hold = g.onHold { hold.localMutation = scoped(hold.localMutation); g = MobileViewGestures(onTap: g.onTap, onHold: hold, onMultiTap: g.onMultiTap, onSwipe: g.onSwipe, onScrub: g.onScrub, onDraw: g.onDraw, draggable: g.draggable, dropTarget: g.dropTarget, motion: g.motion) }
            if var mt = g.onMultiTap { mt.localMutation = scoped(mt.localMutation); g = MobileViewGestures(onTap: g.onTap, onHold: g.onHold, onMultiTap: mt, onSwipe: g.onSwipe, onScrub: g.onScrub, onDraw: g.onDraw, draggable: g.draggable, dropTarget: g.dropTarget, motion: g.motion) }
            if var swipe = g.onSwipe { swipe.localMutation = scoped(swipe.localMutation); g = MobileViewGestures(onTap: g.onTap, onHold: g.onHold, onMultiTap: g.onMultiTap, onSwipe: swipe, onScrub: g.onScrub, onDraw: g.onDraw, draggable: g.draggable, dropTarget: g.dropTarget, motion: g.motion) }
            if out.gestures != g { out.gestures = g }
        }
        if var a = node.animation, let steps = a.sequence, !steps.isEmpty {
            a.sequence = steps.map { step in
                var step = step
                step.onComplete = scoped(step.onComplete)
                return step
            }
            a.onComplete = scoped(a.onComplete)
            a.runKey = key
            if let trigger = a.triggerKey, !trigger.isEmpty {
                a.triggerValue = value(trigger, in: chain).map { $0.type + ":" + $0.text } ?? ""
            }
            if out.animation != a { out.animation = a }
        }
        if let children = node.children {
            var kids: [MobileViewNode] = []
            kids.reserveCapacity(children.count)
            var childrenChanged = false
            var unkeyed = 0
            for (i, child) in children.enumerated() {
                let segment: String
                if let id = child.id, !id.isEmpty {
                    segment = "#" + id
                } else {
                    segment = "~\(unkeyed)"
                    unkeyed += 1
                }
                if let r = resolveNode(child, key: mobileLocalScopeKey(child, parent: key, index: i), chain: chain,
                                       source: mobileLocalSourcePath(parent: source, segment: segment)) {
                    if r != child { childrenChanged = true }
                    kids.append(r)
                } else {
                    childrenChanged = true
                }
            }
            if kids.isEmpty {
                if out.children != nil { out.children = nil }
            } else if childrenChanged {
                out.children = kids
            }
        }
        return out
    }

    /// Runs m, resolved by resolve, with control as a control's new value,
    /// and reports whether a value changed.
    @discardableResult
    func apply(_ m: MobileLocalMutation?, control: MobileLocalValue? = nil) -> Bool {
        guard let m, let scope = m.scope, var e = scopes[scope]?[m.key],
              let next = mobileNextLocalValue(e.value, m, control: control) else { return false }
        let clamped = Self.clamp(next, e.decl)
        guard clamped != e.value else { return false }
        e.value = clamped
        scopes[scope]?[m.key] = e
        return true
    }
}

/// Replaces each double-brace key token in template with lookup(key), leaving
/// unknown tokens as written.
func mobileExpandTemplate(_ template: String, lookup: (String) -> String?) -> String {
    let openMark = "\u{7B}\u{7B}"
    let closeMark = "\u{7D}\u{7D}"
    var out = ""
    var rest = template[...]
    while let open = rest.range(of: openMark) {
        out += rest[..<open.lowerBound]
        let after = rest[open.upperBound...]
        guard let close = after.range(of: closeMark) else {
            out += rest[open.lowerBound...]
            return out
        }
        let name = String(after[..<close.lowerBound])
        let valid = !name.isEmpty && name.unicodeScalars.allSatisfy {
            CharacterSet.alphanumerics.contains($0) && $0.isASCII || "_.:-".unicodeScalars.contains($0)
        }
        if valid, let text = lookup(name) {
            out += text
            rest = after[close.upperBound...]
        } else {
            out += openMark
            rest = after
        }
    }
    out += rest
    return out
}

// MARK: - Sequences

/// Where a sequence holds a node at a moment. rotY turns about the vertical axis.
struct MobileSeqPose: Equatable {
    var scale = 1.0
    var rot = 0.0
    var rotY = 0.0
    var x = 0.0
    var y = 0.0
    var opacity = 1.0
}

enum MobileSeq {
    static func stepSeconds(_ step: MobileViewAnimationStep) -> Double {
        if let ms = step.durationMs, ms > 0 { return Double(ms) / 1000 }
        return 0.3
    }

    static func easeOut(_ t: Double) -> Double { 1 - pow(1 - t, 3) }

    static func easeInOut(_ t: Double) -> Double {
        t < 0.5 ? 4 * t * t * t : 1 - pow(-2 * t + 2, 3) / 2
    }

    static func spring(_ t: Double, damping: Double?) -> Double {
        if t <= 0 { return 0 }
        if t >= 1 { return 1 }
        let d = (damping ?? 0) == 0 ? 0.72 : damping!
        let zeta = Swift.max(0.1, Swift.min(1, d))
        let omega = Swift.max(12, 6 / zeta)
        if zeta >= 0.999 { return 1 - exp(-omega * t) * (1 + omega * t) }
        let wd = omega * (1 - zeta * zeta).squareRoot()
        return 1 - exp(-zeta * omega * t) * (cos(wd * t) + (zeta * omega / wd) * sin(wd * t))
    }

    static func target(_ from: MobileSeqPose, _ step: MobileViewAnimationStep) -> MobileSeqPose {
        var to = from
        func orDefault(_ v: Double?, _ d: Double) -> Double { (v ?? 0) == 0 ? d : v! }
        switch step.kind {
        case "fade-out": to.opacity = step.opacity ?? 0
        case "pulse": break
        case "spin": to.rot += orDefault(step.rotationDeg, 360)
        case "flip-y": to.rotY += orDefault(step.rotationDeg, 360)
        default:
            to = MobileSeqPose(scale: orDefault(step.scale, 1), rot: step.rotationDeg ?? 0, rotY: from.rotY,
                               x: step.offsetX ?? 0, y: step.offsetY ?? 0, opacity: step.opacity ?? 1)
        }
        return to
    }

    static func sample(_ from: MobileSeqPose, _ to: MobileSeqPose, _ step: MobileViewAnimationStep, _ t: Double) -> MobileSeqPose {
        if step.kind == "pulse" {
            var out = to
            let scale = (step.scale ?? 0) == 0 ? 1.15 : step.scale!
            out.scale = from.scale * (1 + (scale - 1) * sin(Double.pi * t))
            return out
        }
        var e = t
        switch step.kind {
        case "spring": e = spring(t, damping: step.damping)
        case "ease-out", "fade-out": e = easeOut(t)
        case "ease-in-out", "flip-y": e = easeInOut(t)
        default: break
        }
        func lerp(_ a: Double, _ b: Double) -> Double { a + (b - a) * e }
        return MobileSeqPose(scale: Swift.max(0, lerp(from.scale, to.scale)), rot: lerp(from.rot, to.rot),
                             rotY: lerp(from.rotY, to.rotY), x: lerp(from.x, to.x), y: lerp(from.y, to.y),
                             opacity: Swift.max(0, Swift.min(1, lerp(from.opacity, to.opacity))))
    }

    /// The pose of steps elapsed seconds after they started and how many
    /// steps have ended by then.
    static func pose(_ steps: [MobileViewAnimationStep], at elapsed: Double) -> (pose: MobileSeqPose, done: Int) {
        var pose = MobileSeqPose()
        var at = 0.0
        for (i, step) in steps.enumerated() {
            let start = at + Double(Swift.max(0, step.delayMs ?? 0)) / 1000
            let end = start + stepSeconds(step)
            let to = target(pose, step)
            if elapsed < end {
                if elapsed <= start { return (pose, i) }
                return (sample(pose, to, step, (elapsed - start) / (end - start)), i)
            }
            pose = to
            at = end
        }
        return (pose, steps.count)
    }

    static func finalPose(_ steps: [MobileViewAnimationStep]) -> MobileSeqPose {
        pose(steps, at: .infinity).pose
    }
}
