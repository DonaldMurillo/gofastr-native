import Foundation

#if canImport(UIKit)
import UIKit
import UIKit.UIGestureRecognizerSubclass

// MARK: - UIKit Composable View Tree Host (view/v1)

final class MobileViewTreeHost: UIView {
    var onAction: ((String, [String: String]) -> Void)?
    var onDestination: ((String) -> Void)?
    var onComponentEvent: ((MobileComponentEvent) -> Void)?

    private var active = true
    private var currentTree: MobileViewNode?
    private var currentComponents: [String: MobileComponent] = [:]
    private var rootRenderedView: UIView?
    private var slotHostsByID: [String: MobileComponentViews] = [:]
    private var mountedSlotIDs = Set<String>()
    private var dropZones: [(id: String, view: UIView, zone: MobileViewDropZone, highlightView: UIView, bannerLabel: UILabel)] = []
    private var interactiveHoldViews: [MobileInteractiveNodeView] = []

    private final class ActiveHold {
        weak var touch: UITouch?
        let startInHost: CGPoint
        let cancelPt: CGFloat
        let action: MobileViewHoldAction
        var fired = false
        var startTimer: Timer?
        var repeatTimer: Timer?

        init(touch: UITouch, startInHost: CGPoint, cancelPt: CGFloat, action: MobileViewHoldAction) {
            self.touch = touch
            self.startInHost = startInHost
            self.cancelPt = cancelPt
            self.action = action
        }

        func invalidate() {
            startTimer?.invalidate()
            startTimer = nil
            repeatTimer?.invalidate()
            repeatTimer = nil
        }
    }

    // Board-wide drag, hold & swirl state
    private let touchCounter = MobileViewTouchCountRecognizer()
    private let dragPuck = UIView()
    private let dragPuckRing = CAShapeLayer()
    private let dragPuckLabel = UILabel()
    private let dragPuckBadge = UILabel()
    private var activeDragSource: MobileViewDragSource?
    private var dragIsRemove = false
    private var swirlTracker = MobileSwirlTracker()
    private var hoveredDropID: String?
    private var lastDragEndedTime: CFTimeInterval = 0
    private var activeHold: ActiveHold?
    private var lastHoldEndedTime: CFTimeInterval = 0

    var isDragActiveOrCoolingDown: Bool {
        let now = CACurrentMediaTime()
        return activeDragSource != nil || (now - lastDragEndedTime) < 0.24 || (now - lastHoldEndedTime) < 0.24
    }

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear
        isMultipleTouchEnabled = true
        touchCounter.onTouchCountChanged = { [weak self] count in
            self?.handleTouchCountChanged(count)
        }
        touchCounter.onTouchesMoved = { [weak self] touches in
            self?.handleTrackedTouchesMoved(touches)
        }
        touchCounter.onTouchesEnded = { [weak self] touches in
            self?.handleTrackedTouchesEnded(touches)
        }
        addGestureRecognizer(touchCounter)
        setupDragPuck()
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func activate(_ tree: MobileViewNode?, components: [MobileComponent]) {
        active = true
        for (compID, host) in slotHostsByID {
            if let comp = components.first(where: { $0.id == compID }) {
                host.activate([comp])
            }
        }
        reconcile(tree, components: components)
    }

    func reconcile(_ tree: MobileViewNode?, components: [MobileComponent]) {
        guard active else { return }
        let compMap = Dictionary(uniqueKeysWithValues: components.map { ($0.id, $0) })
        if tree == currentTree && rootRenderedView != nil {
            guard compMap != currentComponents else { return }
            currentComponents = compMap
            for (compID, host) in slotHostsByID {
                if let comp = compMap[compID] {
                    host.reconcile([comp])
                } else {
                    host.reconcile([])
                }
            }
            return
        }
        currentTree = tree
        currentComponents = compMap

        // Detach retained slot hosts before replacing the surrounding layout tree
        // so keyed compiled components keep their state and receive update(payload:emit:).
        for host in slotHostsByID.values {
            host.removeFromSuperview()
        }
        mountedSlotIDs.removeAll()
        interactiveHoldViews.forEach { $0.cancelPendingTouch() }
        interactiveHoldViews.removeAll()
        dropZones.removeAll()
        rootRenderedView?.removeFromSuperview()
        rootRenderedView = nil

        if let tree {
            let built = buildView(tree)
            built.translatesAutoresizingMaskIntoConstraints = false
            insertSubview(built, belowSubview: dragPuck)
            NSLayoutConstraint.activate([
                built.topAnchor.constraint(equalTo: topAnchor),
                built.leadingAnchor.constraint(equalTo: leadingAnchor),
                built.trailingAnchor.constraint(equalTo: trailingAnchor),
                built.bottomAnchor.constraint(equalTo: bottomAnchor),
            ])
            rootRenderedView = built
        }

        // Dispose only component slots no longer mounted in the updated view tree.
        let removedIDs = slotHostsByID.keys.filter { !mountedSlotIDs.contains($0) }
        for compID in removedIDs {
            if let removed = slotHostsByID.removeValue(forKey: compID) {
                removed.dispose()
                removed.removeFromSuperview()
            }
        }
    }

    func dispose() {
        active = false
        cancelActiveHold(recordCooldownIfFired: false)
        interactiveHoldViews.forEach { $0.cancelPendingTouch() }
        interactiveHoldViews.removeAll()
        dropZones.removeAll()
        disposeSlots()
        rootRenderedView?.removeFromSuperview()
        rootRenderedView = nil
        currentTree = nil
        currentComponents = [:]
    }

    private func beginHold(touch: UITouch, hold: MobileViewHoldAction) {
        cancelActiveHold(recordCooldownIfFired: false)
        let holdState = ActiveHold(
            touch: touch,
            startInHost: touch.location(in: self),
            cancelPt: CGFloat(hold.dragCancelPt ?? 20.0),
            action: hold
        )
        activeHold = holdState
        let delay = Double(hold.delayMs ?? 380) / 1000.0
        let repeatSec = Double(hold.repeatMs ?? 300) / 1000.0
        holdState.startTimer = Timer.scheduledTimer(withTimeInterval: max(0.05, delay), repeats: false) { [weak self, weak holdState] _ in
            guard let self, let holdState, self.active, self.activeHold === holdState, self.activeDragSource == nil else {
                holdState?.invalidate()
                return
            }
            holdState.fired = true
            if let haptic = hold.haptic, !haptic.isEmpty { Self.fireHaptic(haptic) }
            self.onAction?(hold.action, hold.values ?? [:])
            if repeatSec > 0 {
                holdState.repeatTimer = Timer.scheduledTimer(withTimeInterval: repeatSec, repeats: true) { [weak self, weak holdState] _ in
                    guard let self, let holdState, self.active, self.activeHold === holdState, self.activeDragSource == nil else {
                        holdState?.invalidate()
                        return
                    }
                    if let haptic = hold.haptic, !haptic.isEmpty { Self.fireHaptic(haptic) }
                    self.onAction?(hold.action, hold.values ?? [:])
                }
            }
        }
    }

    @discardableResult
    private func cancelActiveHold(recordCooldownIfFired: Bool = true) -> Bool {
        guard let holdState = activeHold else { return false }
        let didFire = holdState.fired
        if recordCooldownIfFired && didFire {
            lastHoldEndedTime = CACurrentMediaTime()
        }
        holdState.invalidate()
        activeHold = nil
        return didFire
    }

    private func handleTrackedTouchesMoved(_ touches: Set<UITouch>) {
        guard let holdState = activeHold else { return }
        guard let trackedTouch = holdState.touch else {
            cancelActiveHold()
            return
        }
        guard touches.contains(trackedTouch) else { return }
        let pt = trackedTouch.location(in: self)
        if hypot(pt.x - holdState.startInHost.x, pt.y - holdState.startInHost.y) > holdState.cancelPt {
            cancelActiveHold()
        }
    }

    private func handleTrackedTouchesEnded(_ touches: Set<UITouch>) {
        guard let holdState = activeHold else { return }
        if let trackedTouch = holdState.touch, !touches.contains(trackedTouch) {
            return
        }
        cancelActiveHold()
    }

    private func disposeSlots() {
        for slot in slotHostsByID.values {
            slot.dispose()
            slot.removeFromSuperview()
        }
        slotHostsByID.removeAll()
        mountedSlotIDs.removeAll()
    }

    // MARK: - Node Builders

    private func buildView(_ node: MobileViewNode) -> UIView {
        let view: UIView
        switch node.kind {
        case "vstack":
            view = buildStack(node, axis: .vertical)
        case "hstack":
            view = buildStack(node, axis: .horizontal)
        case "zstack":
            view = buildZStack(node)
        case "scroll":
            view = buildScroll(node)
        case "spacer":
            let spacer = UIView()
            spacer.backgroundColor = .clear
            spacer.isUserInteractionEnabled = false
            spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)
            spacer.setContentHuggingPriority(.defaultLow, for: .vertical)
            view = spacer
        case "text":
            view = buildText(node)
        case "button":
            view = buildButton(node)
        case "badge":
            view = buildBadge(node)
        case "switch":
            view = buildSwitch(node)
        case "divider":
            let div = UIView()
            div.backgroundColor = Self.color(hex: node.tintHex ?? "#FFFFFF24")
            let t = CGFloat(node.thickness ?? 1.0)
            div.heightAnchor.constraint(equalToConstant: max(0.5, t)).isActive = true
            view = div
        case "slot":
            view = buildSlot(node)
        default: // "box"
            view = buildBox(node)
        }

        let styled = wrapStyled(view, node: node)
        applyAccessibility(styled, node: node)
        if let anim = node.animation {
            applyAnimation(anim, to: styled)
        }
        return styled
    }

    private func buildStack(_ node: MobileViewNode, axis: NSLayoutConstraint.Axis) -> UIView {
        let stack = UIStackView()
        stack.axis = axis
        stack.spacing = CGFloat(node.spacing ?? 0)
        stack.alignment = stackAlignment(node.align)
        stack.distribution = stackDistribution(node.justify)
        stack.isMultipleTouchEnabled = node.style?.multiTouch == true
        let children = node.children ?? []
        var flexViews: [(UIView, CGFloat)] = []
        for child in children {
            let childView = buildView(child)
            stack.addArrangedSubview(childView)
            if let flex = child.style?.flex, flex > 0 {
                flexViews.append((childView, CGFloat(flex)))
            }
        }
        if flexViews.count > 1 && stack.distribution != .fillEqually {
            let first = flexViews[0]
            for next in flexViews.dropFirst() {
                let ratio = next.1 / first.1
                if axis == .vertical {
                    next.0.heightAnchor.constraint(equalTo: first.0.heightAnchor, multiplier: ratio).isActive = true
                } else {
                    next.0.widthAnchor.constraint(equalTo: first.0.widthAnchor, multiplier: ratio).isActive = true
                }
            }
        }
        return stack
    }

    private func buildZStack(_ node: MobileViewNode) -> UIView {
        let container = UIView()
        container.backgroundColor = .clear
        container.isMultipleTouchEnabled = node.style?.multiTouch == true
        for child in node.children ?? [] {
            let childView = buildView(child)
            childView.translatesAutoresizingMaskIntoConstraints = false
            container.addSubview(childView)
            switch node.align ?? "fill" {
            case "center":
                NSLayoutConstraint.activate([
                    childView.centerXAnchor.constraint(equalTo: container.centerXAnchor),
                    childView.centerYAnchor.constraint(equalTo: container.centerYAnchor),
                    childView.leadingAnchor.constraint(greaterThanOrEqualTo: container.leadingAnchor),
                    childView.trailingAnchor.constraint(lessThanOrEqualTo: container.trailingAnchor),
                    childView.topAnchor.constraint(greaterThanOrEqualTo: container.topAnchor),
                    childView.bottomAnchor.constraint(lessThanOrEqualTo: container.bottomAnchor),
                ])
            case "leading":
                NSLayoutConstraint.activate([
                    childView.leadingAnchor.constraint(equalTo: container.leadingAnchor),
                    childView.centerYAnchor.constraint(equalTo: container.centerYAnchor),
                ])
            case "trailing":
                NSLayoutConstraint.activate([
                    childView.trailingAnchor.constraint(equalTo: container.trailingAnchor),
                    childView.centerYAnchor.constraint(equalTo: container.centerYAnchor),
                ])
            default:
                NSLayoutConstraint.activate([
                    childView.topAnchor.constraint(equalTo: container.topAnchor),
                    childView.leadingAnchor.constraint(equalTo: container.leadingAnchor),
                    childView.trailingAnchor.constraint(equalTo: container.trailingAnchor),
                    childView.bottomAnchor.constraint(equalTo: container.bottomAnchor),
                ])
            }
        }
        return container
    }

    private func buildScroll(_ node: MobileViewNode) -> UIView {
        let scroll = UIScrollView()
        scroll.showsVerticalScrollIndicator = false
        scroll.showsHorizontalScrollIndicator = false
        let isHorizontal = node.axis == "horizontal"
        let stack = UIStackView()
        stack.axis = isHorizontal ? .horizontal : .vertical
        stack.spacing = CGFloat(node.spacing ?? 8)
        stack.alignment = stackAlignment(node.align)
        stack.translatesAutoresizingMaskIntoConstraints = false
        scroll.addSubview(stack)
        for child in node.children ?? [] {
            stack.addArrangedSubview(buildView(child))
        }
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor),
            stack.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor),
            stack.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor),
            isHorizontal
                ? stack.heightAnchor.constraint(equalTo: scroll.frameLayoutGuide.heightAnchor)
                : stack.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor),
        ])
        return scroll
    }

    private func buildBox(_ node: MobileViewNode) -> UIView {
        let container = UIView()
        container.backgroundColor = .clear
        container.isMultipleTouchEnabled = node.style?.multiTouch == true
        let children = node.children ?? []
        if children.count == 1 {
            let child = buildView(children[0])
            child.translatesAutoresizingMaskIntoConstraints = false
            container.addSubview(child)
            NSLayoutConstraint.activate([
                child.topAnchor.constraint(equalTo: container.topAnchor),
                child.leadingAnchor.constraint(equalTo: container.leadingAnchor),
                child.trailingAnchor.constraint(equalTo: container.trailingAnchor),
                child.bottomAnchor.constraint(equalTo: container.bottomAnchor),
            ])
        } else if children.count > 1 {
            let stack = UIStackView()
            stack.axis = .vertical
            stack.spacing = CGFloat(node.spacing ?? 6)
            stack.alignment = stackAlignment(node.align)
            stack.translatesAutoresizingMaskIntoConstraints = false
            container.addSubview(stack)
            for c in children {
                stack.addArrangedSubview(buildView(c))
            }
            NSLayoutConstraint.activate([
                stack.topAnchor.constraint(equalTo: container.topAnchor),
                stack.leadingAnchor.constraint(equalTo: container.leadingAnchor),
                stack.trailingAnchor.constraint(equalTo: container.trailingAnchor),
                stack.bottomAnchor.constraint(equalTo: container.bottomAnchor),
            ])
        }
        return container
    }

    private func buildText(_ node: MobileViewNode) -> UIView {
        let lbl = UILabel()
        lbl.text = node.text ?? ""
        lbl.numberOfLines = node.maxLines ?? 0
        applyTypography(node.typography, to: lbl)
        return lbl
    }

    private func buildButton(_ node: MobileViewNode) -> UIView {
        let btn = UIButton(type: .system)
        btn.setTitle(node.label ?? "", for: .normal)
        btn.isEnabled = node.disabled != true
        if let lbl = btn.titleLabel {
            applyTypography(node.typography, to: lbl)
        }
        if let hex = node.typography?.colorHex {
            btn.setTitleColor(Self.color(hex: hex), for: .normal)
        }
        if let iconName = node.icon, let sym = Self.systemSymbol(iconName) {
            btn.setImage(UIImage(systemName: sym), for: .normal)
        }
        btn.addAction(UIAction { [weak self] _ in
            guard let self else { return }
            if let haptic = node.gestures?.onTap?.haptic {
                Self.fireHaptic(haptic)
            }
            if let dest = node.destination, !dest.isEmpty {
                self.onDestination?(dest)
            } else if let act = node.action, !act.isEmpty {
                self.onAction?(act, node.values ?? [:])
            }
        }, for: .touchUpInside)
        return btn
    }

    private func buildBadge(_ node: MobileViewNode) -> UIView {
        let lbl = UILabel()
        lbl.text = node.label ?? ""
        lbl.textAlignment = .center
        applyTypography(node.typography ?? MobileViewTextStyle(size: 11, weight: "heavy", colorHex: "#F8FAFC", align: "center", tabular: true, monospace: false, adjustsToFit: false), to: lbl)
        return lbl
    }

    private func buildSwitch(_ node: MobileViewNode) -> UIView {
        let row = UIStackView()
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 10
        let lbl = UILabel()
        lbl.text = node.label ?? ""
        applyTypography(node.typography, to: lbl)
        let toggle = UISwitch()
        toggle.accessibilityLabel = node.accessibilityLabel ?? lbl.text
        toggle.accessibilityHint = node.accessibilityHint
        lbl.isAccessibilityElement = false
        toggle.isOn = node.checked == true
        toggle.isEnabled = node.disabled != true
        if let hex = node.tintHex {
            toggle.onTintColor = Self.color(hex: hex)
        }
        toggle.addAction(UIAction { [weak self] action in
            guard let self, let sw = action.sender as? UISwitch, let act = node.action, !act.isEmpty else { return }
            var vals = node.values ?? [:]
            vals["checked"] = sw.isOn ? "true" : "false"
            self.onAction?(act, vals)
        }, for: .valueChanged)
        row.addArrangedSubview(lbl)
        row.addArrangedSubview(toggle)
        return row
    }

    private func buildSlot(_ node: MobileViewNode) -> UIView {
        guard let compID = node.componentId, !compID.isEmpty else {
            return UIView()
        }
        let host: MobileComponentViews
        if let existing = slotHostsByID[compID] {
            host = existing
        } else {
            let created = MobileComponentViews(compact: false)
            created.open = { [weak self] event in
                self?.onComponentEvent?(event)
            }
            slotHostsByID[compID] = created
            host = created
        }
        mountedSlotIDs.insert(compID)
        if let comp = currentComponents[compID] {
            host.activate([comp])
        } else {
            host.reconcile([])
        }
        return host
    }

    // MARK: - Styling, Transforms, Gestures

    private func wrapStyled(_ inner: UIView, node: MobileViewNode) -> UIView {
        let style = node.style
        let gestures = node.gestures
        let needsWrapper = style != nil || gestures != nil
        guard needsWrapper else { return inner }

        let wrapper = MobileInteractiveNodeView()
        wrapper.isMultipleTouchEnabled = style?.multiTouch == true
        wrapper.shouldIgnoreTap = { [weak self] in self?.isDragActiveOrCoolingDown == true }
        wrapper.translatesAutoresizingMaskIntoConstraints = false

        if let s = style {
            wrapper.applyStyle(s)
        }

        inner.translatesAutoresizingMaskIntoConstraints = false
        wrapper.contentHolder.addSubview(inner)
        let pad = style?.padding
        NSLayoutConstraint.activate([
            inner.topAnchor.constraint(equalTo: wrapper.contentHolder.topAnchor, constant: CGFloat(pad?.top ?? 0)),
            inner.leadingAnchor.constraint(equalTo: wrapper.contentHolder.leadingAnchor, constant: CGFloat(pad?.leading ?? 0)),
            inner.trailingAnchor.constraint(equalTo: wrapper.contentHolder.trailingAnchor, constant: -CGFloat(pad?.trailing ?? 0)),
            inner.bottomAnchor.constraint(equalTo: wrapper.contentHolder.bottomAnchor, constant: -CGFloat(pad?.bottom ?? 0)),
        ])

        if let s = style {
            if let w = s.width, w > 0 { wrapper.widthAnchor.constraint(equalToConstant: CGFloat(w)).isActive = true }
            if let h = s.height, h > 0 { wrapper.heightAnchor.constraint(equalToConstant: CGFloat(h)).isActive = true }
            if let mw = s.minWidth, mw > 0 { wrapper.widthAnchor.constraint(greaterThanOrEqualToConstant: CGFloat(mw)).isActive = true }
            if let mh = s.minHeight, mh > 0 { wrapper.heightAnchor.constraint(greaterThanOrEqualToConstant: CGFloat(mh)).isActive = true }
            if let xw = s.maxWidth, xw > 0 { wrapper.widthAnchor.constraint(lessThanOrEqualToConstant: CGFloat(xw)).isActive = true }
            if let xh = s.maxHeight, xh > 0 { wrapper.heightAnchor.constraint(lessThanOrEqualToConstant: CGFloat(xh)).isActive = true }
            if let op = s.opacity { wrapper.alpha = CGFloat(op) }
            var transform = CGAffineTransform.identity
            if let deg = s.rotationDeg, abs(deg) > 0.01 {
                transform = transform.rotated(by: CGFloat(deg * .pi / 180.0))
            }
            if let sc = s.scale, sc > 0 && abs(sc - 1.0) > 0.001 {
                transform = transform.scaledBy(x: CGFloat(sc), y: CGFloat(sc))
            }
            if transform != .identity {
                wrapper.contentHolder.transform = transform
            }
        }

        if let g = gestures {
            if g.onTap != nil || g.onHold != nil {
                wrapper.onBeginHold = { [weak self] touch, hold in
                    self?.beginHold(touch: touch, hold: hold)
                }
                wrapper.onCancelHold = { [weak self] in
                    self?.cancelActiveHold() ?? false
                }
                wrapper.configureTouchActions(tap: g.onTap, hold: g.onHold) { [weak self] action, vals, haptic in
                    if let haptic, !haptic.isEmpty { Self.fireHaptic(haptic) }
                    self?.onAction?(action, vals)
                }
                interactiveHoldViews.append(wrapper)
            }
            if let drag = g.draggable {
                let pan = MobileDragSourcePanRecognizer(source: drag, target: self, action: #selector(handleDragPan(_:)))
                pan.minimumNumberOfTouches = 1
                pan.maximumNumberOfTouches = drag.multiTouchRemove == true ? 2 : 1
                pan.cancelsTouchesInView = true
                wrapper.addGestureRecognizer(pan)
            }
            if let drop = g.dropTarget {
                let hl = UIView()
                hl.isUserInteractionEnabled = false
                hl.alpha = 0
                hl.layer.cornerRadius = CGFloat(style?.border?.radius ?? 14)
                hl.layer.borderWidth = 2.5
                hl.translatesAutoresizingMaskIntoConstraints = false
                wrapper.addSubview(hl)

                let banner = UILabel()
                banner.font = .monospacedDigitSystemFont(ofSize: 11, weight: .heavy)
                banner.textAlignment = .center
                banner.layer.cornerRadius = 10
                banner.clipsToBounds = true
                banner.alpha = 0
                banner.isUserInteractionEnabled = false
                banner.translatesAutoresizingMaskIntoConstraints = false
                wrapper.addSubview(banner)

                NSLayoutConstraint.activate([
                    hl.topAnchor.constraint(equalTo: wrapper.topAnchor),
                    hl.leadingAnchor.constraint(equalTo: wrapper.leadingAnchor),
                    hl.trailingAnchor.constraint(equalTo: wrapper.trailingAnchor),
                    hl.bottomAnchor.constraint(equalTo: wrapper.bottomAnchor),
                    banner.topAnchor.constraint(equalTo: wrapper.topAnchor, constant: 10),
                    banner.centerXAnchor.constraint(equalTo: wrapper.centerXAnchor),
                    banner.heightAnchor.constraint(equalToConstant: 22),
                ])
                dropZones.append((id: node.id ?? UUID().uuidString, view: wrapper, zone: drop, highlightView: hl, bannerLabel: banner))
            }
        }

        return wrapper
    }

    // MARK: - Board-Wide Drag & Swirl

    private func setupDragPuck() {
        dragPuck.bounds = CGRect(x: 0, y: 0, width: 58, height: 58)
        dragPuck.layer.cornerRadius = 29
        dragPuck.layer.borderWidth = 2
        dragPuck.layer.borderColor = UIColor.white.withAlphaComponent(0.85).cgColor
        dragPuck.layer.shadowOpacity = 0.85
        dragPuck.layer.shadowRadius = 14
        dragPuck.layer.shadowOffset = .zero
        dragPuck.isHidden = true
        dragPuck.isUserInteractionEnabled = false

        let ringPath = UIBezierPath(arcCenter: CGPoint(x: 29, y: 29), radius: 33, startAngle: -.pi / 2, endAngle: 1.5 * .pi, clockwise: true)
        dragPuckRing.path = ringPath.cgPath
        dragPuckRing.fillColor = UIColor.clear.cgColor
        dragPuckRing.strokeColor = UIColor.white.cgColor
        dragPuckRing.lineWidth = 3.2
        dragPuckRing.lineCap = .round
        dragPuckRing.strokeEnd = 0
        dragPuck.layer.addSublayer(dragPuckRing)

        dragPuckLabel.font = .systemFont(ofSize: 12, weight: .heavy)
        dragPuckLabel.textAlignment = .center
        dragPuckLabel.textColor = .black
        dragPuckLabel.frame = dragPuck.bounds.insetBy(dx: 4, dy: 4)
        dragPuck.addSubview(dragPuckLabel)

        dragPuckBadge.font = .monospacedDigitSystemFont(ofSize: 11, weight: .heavy)
        dragPuckBadge.textAlignment = .center
        dragPuckBadge.layer.cornerRadius = 9
        dragPuckBadge.clipsToBounds = true
        dragPuckBadge.frame = CGRect(x: 30, y: -5, width: 34, height: 18)
        dragPuck.addSubview(dragPuckBadge)

        addSubview(dragPuck)
    }

    private func handleTouchCountChanged(_ count: Int) {
        guard let src = activeDragSource else { return }
        cancelActiveHold()
        interactiveHoldViews.forEach { $0.cancelPendingTouch() }
        if src.multiTouchRemove == true && count >= 2 && !dragIsRemove {
            dragIsRemove = true
            Self.fireHaptic("rigid")
            refreshDragPuck(src)
            refreshDropHighlights(src)
        }
    }

    @objc private func handleDragPan(_ gr: MobileDragSourcePanRecognizer) {
        let src = gr.source
        let pt = gr.location(in: self)
        switch gr.state {
        case .began:
            cancelActiveHold()
            interactiveHoldViews.forEach { $0.cancelPendingTouch() }
            activeDragSource = src
            dragIsRemove = src.multiTouchRemove == true && (gr.numberOfTouches >= 2 || touchCounter.activeTouchCount >= 2)
            swirlTracker = MobileSwirlTracker(maxCount: src.swirlMax ?? 20)
            hoveredDropID = nil
            Self.fireHaptic(dragIsRemove ? "rigid" : "heavy")
            refreshDragPuck(src)
            dragPuck.isHidden = false
            dragPuck.center = CGPoint(x: pt.x, y: pt.y - 22)
            dragPuck.alpha = 1
            bringSubviewToFront(dragPuck)
        case .changed:
            dragPuck.center = CGPoint(x: pt.x, y: pt.y - 22)
            if src.multiTouchRemove == true && !dragIsRemove && (gr.numberOfTouches >= 2 || touchCounter.activeTouchCount >= 2) {
                dragIsRemove = true
                Self.fireHaptic("rigid")
            }
            let hit = dropZones.first { $0.view.convert($0.view.bounds, to: self).contains(pt) }?.id
            if hit != hoveredDropID {
                hoveredDropID = hit
                swirlTracker.reset()
                if hit != nil { Self.fireHaptic("light") }
            }
            if src.swirlMultiply == true, hit != nil {
                if swirlTracker.step(x: Double(pt.x), y: Double(pt.y)) {
                    Self.fireHaptic("medium")
                    dragPuck.transform = CGAffineTransform(scaleX: 1.28, y: 1.28)
                    UIView.animate(withDuration: 0.18) { self.dragPuck.transform = .identity }
                }
                CATransaction.begin()
                CATransaction.setDisableActions(true)
                dragPuckRing.strokeEnd = CGFloat(swirlTracker.progress)
                CATransaction.commit()
            } else {
                CATransaction.begin()
                CATransaction.setDisableActions(true)
                dragPuckRing.strokeEnd = 0
                CATransaction.commit()
            }
            refreshDragPuck(src)
            refreshDropHighlights(src)
        case .ended, .cancelled, .failed:
            let dropID = hoveredDropID
            let wasRemove = dragIsRemove
            let count = max(1, swirlTracker.count)
            activeDragSource = nil
            dragIsRemove = false
            hoveredDropID = nil
            swirlTracker.reset()
            lastDragEndedTime = CACurrentMediaTime()
            dragPuck.isHidden = true
            dragPuckRing.strokeEnd = 0
            for dz in dropZones {
                dz.highlightView.alpha = 0
                dz.bannerLabel.alpha = 0
            }
            if gr.state == .ended, let dropID, let target = dropZones.first(where: { $0.id == dropID }) {
                var vals = target.zone.values ?? [:]
                vals["dragPayload"] = src.payload
                vals["dropTarget"] = dropID
                vals["count"] = "\(wasRemove ? -count : count)"
                vals["remove"] = wasRemove ? "true" : "false"
                Self.fireHaptic(wasRemove ? "medium" : "heavy")
                onAction?(target.zone.action, vals)
            }
        default:
            break
        }
    }

    private func refreshDragPuck(_ src: MobileViewDragSource) {
        let tint = dragIsRemove ? UIColor.systemRed : Self.color(hex: src.previewTintHex ?? "#7AE038")
        dragPuck.backgroundColor = tint.withAlphaComponent(0.92)
        dragPuck.layer.shadowColor = tint.cgColor
        dragPuckRing.strokeColor = (dragIsRemove ? UIColor.white : tint).cgColor
        dragPuckLabel.text = src.previewLabel ?? src.payload.prefix(4).uppercased()
        dragPuckLabel.textColor = dragIsRemove ? .white : .black
        let sign = dragIsRemove ? "−" : "+"
        dragPuckBadge.text = "\(sign)\(swirlTracker.count)"
        dragPuckBadge.backgroundColor = dragIsRemove ? .white : .black
        dragPuckBadge.textColor = dragIsRemove ? .systemRed : tint
    }

    private func refreshDropHighlights(_ src: MobileViewDragSource) {
        let sign = dragIsRemove ? "−" : "+"
        for dz in dropZones {
            let active = dz.id == hoveredDropID
            let tint = dragIsRemove ? UIColor.systemRed : Self.color(hex: dz.zone.highlightTintHex ?? src.previewTintHex ?? "#7AE038")
            dz.highlightView.layer.borderColor = tint.cgColor
            dz.highlightView.backgroundColor = tint.withAlphaComponent(0.14)
            dz.highlightView.alpha = active ? 1 : 0
            dz.bannerLabel.backgroundColor = tint
            dz.bannerLabel.textColor = dragIsRemove ? .white : .black
            dz.bannerLabel.text = "  \(sign)\(swirlTracker.count) \(dz.zone.banner ?? src.previewLabel ?? "")  "
            dz.bannerLabel.alpha = active ? 1 : 0
        }
    }

    // MARK: - Helpers

    private func applyTypography(_ style: MobileViewTextStyle?, to label: UILabel) {
        let size = CGFloat(style?.size ?? 15)
        let weight: UIFont.Weight
        switch style?.weight {
        case "light": weight = .light
        case "medium": weight = .medium
        case "semibold": weight = .semibold
        case "bold": weight = .bold
        case "heavy": weight = .heavy
        default: weight = .regular
        }
        if style?.monospace == true {
            label.font = .monospacedSystemFont(ofSize: size, weight: weight)
        } else if style?.tabular == true {
            label.font = .monospacedDigitSystemFont(ofSize: size, weight: weight)
        } else {
            label.font = .systemFont(ofSize: size, weight: weight)
        }
        if let hex = style?.colorHex {
            label.textColor = Self.color(hex: hex)
        }
        switch style?.align {
        case "center": label.textAlignment = .center
        case "trailing": label.textAlignment = .right
        case "leading": label.textAlignment = .left
        default: break
        }
        if style?.adjustsToFit == true {
            label.adjustsFontSizeToFitWidth = true
            label.minimumScaleFactor = 0.5
        }
    }

    private func applyAccessibility(_ view: UIView, node: MobileViewNode) {
        if let label = node.accessibilityLabel { view.accessibilityLabel = label }
        if let hint = node.accessibilityHint { view.accessibilityHint = hint }
        if let id = node.accessibilityId ?? node.id { view.accessibilityIdentifier = id }
        if view.isAccessibilityElement, (view.accessibilityLabel ?? "").isEmpty {
            let texts = Self.collectLabelText(in: view)
            if !texts.isEmpty {
                view.accessibilityLabel = texts.joined(separator: ", ")
            }
        }
    }

    private static func collectLabelText(in view: UIView) -> [String] {
        var out: [String] = []
        if let lbl = view as? UILabel, let text = lbl.text, !text.isEmpty {
            out.append(text)
        }
        for sub in view.subviews {
            out.append(contentsOf: collectLabelText(in: sub))
        }
        return out
    }

    private func applyAnimation(_ anim: MobileViewAnimation, to view: UIView) {
        guard !UIAccessibility.isReduceMotionEnabled else { return }
        let duration = Double(anim.durationMs ?? 800) / 1000.0
        let repeatVal: Float = anim.repeatCount == -1 ? .infinity : Float(max(1, anim.repeatCount ?? 1))
        switch anim.kind {
        case "spin":
            let ca = CABasicAnimation(keyPath: "transform.rotation.z")
            ca.fromValue = 0
            ca.toValue = CGFloat.pi * 2
            ca.duration = max(0.15, duration)
            ca.repeatCount = repeatVal
            view.layer.add(ca, forKey: "gofastr.view.spin")
        case "flip-y":
            var t = CATransform3DIdentity
            t.m34 = -1.0 / 600.0
            view.layer.transform = t
            let ca = CABasicAnimation(keyPath: "transform.rotation.y")
            ca.fromValue = 0
            ca.toValue = CGFloat.pi * 2
            ca.duration = max(0.2, duration)
            ca.repeatCount = repeatVal
            view.layer.add(ca, forKey: "gofastr.view.flipy")
        case "pulse":
            let ca = CABasicAnimation(keyPath: "opacity")
            ca.fromValue = 0.65
            ca.toValue = 1.0
            ca.duration = max(0.2, duration)
            ca.autoreverses = true
            ca.repeatCount = repeatVal
            view.layer.add(ca, forKey: "gofastr.view.pulse")
        case "spring":
            view.transform = CGAffineTransform(scaleX: 0.94, y: 0.94)
            UIView.animate(withDuration: max(0.15, duration), delay: 0, usingSpringWithDamping: CGFloat(anim.damping ?? 0.72), initialSpringVelocity: 0.6) {
                view.transform = .identity
            }
        case "ease-out":
            view.alpha = 0
            UIView.animate(withDuration: max(0.12, duration), delay: 0, options: [.curveEaseOut]) {
                view.alpha = 1
            }
        default:
            break
        }
    }

    private func stackAlignment(_ align: String?) -> UIStackView.Alignment {
        switch align {
        case "leading": return .leading
        case "center": return .center
        case "trailing": return .trailing
        default: return .fill
        }
    }

    private func stackDistribution(_ justify: String?) -> UIStackView.Distribution {
        switch justify {
        case "equal": return .fillEqually
        case "space-between": return .equalSpacing
        case "center": return .equalCentering
        default: return .fill
        }
    }

    static func color(hex: String) -> UIColor {
        let clean = hex.hasPrefix("#") ? String(hex.dropFirst()) : hex
        var val: UInt64 = 0
        Scanner(string: clean).scanHexInt64(&val)
        if clean.count == 8 {
            return UIColor(
                red: CGFloat((val >> 24) & 0xFF) / 255.0,
                green: CGFloat((val >> 16) & 0xFF) / 255.0,
                blue: CGFloat((val >> 8) & 0xFF) / 255.0,
                alpha: CGFloat(val & 0xFF) / 255.0
            )
        }
        return UIColor(
            red: CGFloat((val >> 16) & 0xFF) / 255.0,
            green: CGFloat((val >> 8) & 0xFF) / 255.0,
            blue: CGFloat(val & 0xFF) / 255.0,
            alpha: 1.0
        )
    }

    static func fireHaptic(_ style: String) {
        switch style {
        case "light": UIImpactFeedbackGenerator(style: .light).impactOccurred()
        case "medium": UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        case "heavy": UIImpactFeedbackGenerator(style: .heavy).impactOccurred()
        case "rigid": UIImpactFeedbackGenerator(style: .rigid).impactOccurred()
        case "soft": UIImpactFeedbackGenerator(style: .soft).impactOccurred()
        case "selection": UISelectionFeedbackGenerator().selectionChanged()
        case "success": UINotificationFeedbackGenerator().notificationOccurred(.success)
        case "warning": UINotificationFeedbackGenerator().notificationOccurred(.warning)
        case "error": UINotificationFeedbackGenerator().notificationOccurred(.error)
        default: break
        }
    }

    static func systemSymbol(_ icon: String) -> String? {
        let symbols = [
            "compose": "square.and.pencil", "info": "info.circle", "share": "square.and.arrow.up",
            "file": "doc.text", "photo": "photo", "audio": "waveform", "notes": "note.text",
            "settings": "gearshape", "refresh": "arrow.clockwise", "device": "iphone", "build": "shippingbox"
        ]
        return symbols[icon]
    }
}

// MARK: - Styled + Touch-Guarded Node Container

private final class MobileInteractiveNodeView: UIView {
    let contentHolder = UIView()
    var shouldIgnoreTap: (() -> Bool)?

    private var gradientBgLayer: CAGradientLayer?
    private var borderGradientLayer: CAGradientLayer?
    private var borderMaskLayer: CAShapeLayer?
    private var blurView: UIVisualEffectView?
    private var borderRadius: CGFloat = 0
    private var borderWidth: CGFloat = 0

    private var tapAction: MobileViewAction?
    private var holdAction: MobileViewHoldAction?
    private var dispatch: ((String, [String: String], String?) -> Void)?
    var onBeginHold: ((UITouch, MobileViewHoldAction) -> Void)?
    var onCancelHold: (() -> Bool)?
    private var touchStartPoint: CGPoint?

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear
        contentHolder.backgroundColor = .clear
        contentHolder.translatesAutoresizingMaskIntoConstraints = false
        addSubview(contentHolder)
        NSLayoutConstraint.activate([
            contentHolder.topAnchor.constraint(equalTo: topAnchor),
            contentHolder.leadingAnchor.constraint(equalTo: leadingAnchor),
            contentHolder.trailingAnchor.constraint(equalTo: trailingAnchor),
            contentHolder.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func applyStyle(_ s: MobileViewStyle) {
        borderRadius = CGFloat(s.border?.radius ?? 0)
        borderWidth = CGFloat(s.border?.width ?? 0)
        layer.cornerRadius = borderRadius
        contentHolder.layer.cornerRadius = borderRadius
        contentHolder.clipsToBounds = s.clipToBounds == true || borderRadius > 0

        if let blur = s.blur, !blur.isEmpty {
            let effectStyle: UIBlurEffect.Style
            switch blur {
            case "ultra-thin-dark": effectStyle = .systemUltraThinMaterialDark
            case "dark": effectStyle = .systemThinMaterialDark
            case "light": effectStyle = .systemThinMaterialLight
            default: effectStyle = .systemMaterial
            }
            let bv = UIVisualEffectView(effect: UIBlurEffect(style: effectStyle))
            bv.isUserInteractionEnabled = false
            bv.layer.cornerRadius = borderRadius
            bv.clipsToBounds = true
            insertSubview(bv, belowSubview: contentHolder)
            blurView = bv
        }

        if let bg = s.background {
            if let hex = bg.solidHex {
                backgroundColor = MobileViewTreeHost.color(hex: hex)
            } else if let grad = bg.gradient {
                let gl = makeGradientLayer(grad)
                gl.cornerRadius = borderRadius
                layer.insertSublayer(gl, at: 0)
                gradientBgLayer = gl
            }
        }

        if let border = s.border {
            if let grad = border.gradient {
                let bgl = makeGradientLayer(grad)
                let mask = CAShapeLayer()
                mask.fillColor = UIColor.clear.cgColor
                mask.strokeColor = UIColor.white.cgColor
                mask.lineWidth = max(1, borderWidth)
                bgl.mask = mask
                layer.addSublayer(bgl)
                borderGradientLayer = bgl
                borderMaskLayer = mask
            } else if let hex = border.colorHex {
                layer.borderColor = MobileViewTreeHost.color(hex: hex).cgColor
                layer.borderWidth = borderWidth
            }
        }

        if let shadow = s.shadow {
            layer.shadowColor = MobileViewTreeHost.color(hex: shadow.colorHex).cgColor
            layer.shadowRadius = CGFloat(shadow.radius ?? 8)
            layer.shadowOpacity = Float(shadow.opacity ?? 0.5)
            layer.shadowOffset = CGSize(width: CGFloat(shadow.dx ?? 0), height: CGFloat(shadow.dy ?? 0))
        }
    }

    private func makeGradientLayer(_ grad: MobileViewGradient) -> CAGradientLayer {
        let gl = CAGradientLayer()
        gl.type = grad.kind == "radial" ? .radial : .axial
        gl.colors = grad.stops.map { MobileViewTreeHost.color(hex: $0.colorHex).cgColor }
        gl.locations = grad.stops.map { NSNumber(value: $0.location) }
        if grad.kind == "radial" {
            gl.startPoint = CGPoint(x: 0.5, y: 0.5)
            gl.endPoint = CGPoint(x: 1.0, y: 1.0)
        } else {
            let rad = (grad.angleDeg ?? 180.0) * .pi / 180.0
            let dx = sin(rad) * 0.5
            let dy = -cos(rad) * 0.5
            gl.startPoint = CGPoint(x: 0.5 - dx, y: 0.5 - dy)
            gl.endPoint = CGPoint(x: 0.5 + dx, y: 0.5 + dy)
        }
        return gl
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        blurView?.frame = bounds
        gradientBgLayer?.frame = bounds
        if let bgl = borderGradientLayer, let mask = borderMaskLayer {
            bgl.frame = bounds
            mask.frame = bounds
            let inset = max(1, borderWidth) * 0.5
            mask.path = UIBezierPath(roundedRect: bounds.insetBy(dx: inset, dy: inset), cornerRadius: max(0, borderRadius - inset)).cgPath
        }
    }

    func configureTouchActions(tap: MobileViewAction?, hold: MobileViewHoldAction?, dispatch: @escaping (String, [String: String], String?) -> Void) {
        self.tapAction = tap
        self.holdAction = hold
        self.dispatch = dispatch
        if tap != nil || hold != nil {
            isAccessibilityElement = true
            accessibilityTraits.insert(.button)
            if let hold, tap != nil {
                accessibilityCustomActions = [
                    UIAccessibilityCustomAction(name: "Hold") { [weak self] _ in
                        self?.dispatch?(hold.action, hold.values ?? [:], hold.haptic)
                        return true
                    }
                ]
            }
        }
    }

    override func accessibilityActivate() -> Bool {
        if let tap = tapAction {
            dispatch?(tap.action, tap.values ?? [:], tap.haptic)
            return true
        }
        if let hold = holdAction {
            dispatch?(hold.action, hold.values ?? [:], hold.haptic)
            return true
        }
        return super.accessibilityActivate()
    }

    func cancelPendingTouch() {
        touchStartPoint = nil
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        guard tapAction != nil || holdAction != nil,
              shouldIgnoreTap?() != true,
              let touch = touches.first else {
            super.touchesBegan(touches, with: event)
            return
        }
        let pt = touch.location(in: self)
        if let guardInset = tapAction?.guardInset, guardInset > 0 {
            let inset = CGFloat(guardInset)
            if pt.x < inset || pt.x > bounds.width - inset || pt.y < inset || pt.y > bounds.height - inset {
                return
            }
        }
        touchStartPoint = pt
        if let hold = holdAction {
            onBeginHold?(touch, hold)
        }
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        if shouldIgnoreTap?() == true {
            _ = onCancelHold?()
            cancelPendingTouch()
            return
        }
        if let start = touchStartPoint, let touch = touches.first {
            let pt = touch.location(in: self)
            let limit = CGFloat(holdAction?.dragCancelPt ?? 20.0)
            if hypot(pt.x - start.x, pt.y - start.y) > limit {
                _ = onCancelHold?()
                cancelPendingTouch()
            }
        }
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
        let holdHadFired = onCancelHold?() ?? false
        let shouldFireTap = shouldIgnoreTap?() != true && !holdHadFired && touchStartPoint != nil
        let tap = tapAction
        cancelPendingTouch()
        if shouldFireTap, let tap {
            dispatch?(tap.action, tap.values ?? [:], tap.haptic)
        }
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
        _ = onCancelHold?()
        cancelPendingTouch()
    }
}

private final class MobileDragSourcePanRecognizer: UIPanGestureRecognizer {
    let source: MobileViewDragSource
    init(source: MobileViewDragSource, target: Any?, action: Selector?) {
        self.source = source
        super.init(target: target, action: action)
    }
}

private final class MobileViewTouchCountRecognizer: UIGestureRecognizer, UIGestureRecognizerDelegate {
    var onTouchCountChanged: ((Int) -> Void)?
    var onTouchesMoved: ((Set<UITouch>) -> Void)?
    var onTouchesEnded: ((Set<UITouch>) -> Void)?
    private var tracked = Set<UITouch>()
    var activeTouchCount: Int { tracked.count }

    override init(target: Any?, action: Selector?) {
        super.init(target: target, action: action)
        cancelsTouchesInView = false
        delaysTouchesBegan = false
        delaysTouchesEnded = false
        delegate = self
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        tracked.formUnion(touches)
        onTouchCountChanged?(tracked.count)
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent) {
        onTouchesMoved?(touches)
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) {
        tracked.subtract(touches)
        onTouchCountChanged?(tracked.count)
        onTouchesEnded?(touches)
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) {
        tracked.subtract(touches)
        onTouchCountChanged?(tracked.count)
        onTouchesEnded?(touches)
    }

    override func reset() {
        tracked.removeAll()
        super.reset()
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith otherGestureRecognizer: UIGestureRecognizer) -> Bool {
        true
    }
}
#endif
