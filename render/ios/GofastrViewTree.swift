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
    private var scrollViewsByID: [String: UIScrollView] = [:]
    private var savedScrollOffsets: [String: CGPoint] = [:]
    private struct MountedOneShotAnim {
        let kind: String
        let startedAt: CFTimeInterval
        let delay: Double
        let duration: Double
    }
    private var mountedOneShotAnims: [String: MountedOneShotAnim] = [:]
    private var seenOneShotAnimIDs = Set<String>()

    private final class ActiveHold {
        weak var touch: UITouch?
        let nodeID: String
        let startInHost: CGPoint
        let cancelPt: CGFloat
        let action: MobileViewHoldAction
        var fired = false
        var startTimer: Timer?
        var repeatTimer: Timer?

        init(touch: UITouch, nodeID: String, startInHost: CGPoint, cancelPt: CGFloat, action: MobileViewHoldAction) {
            self.touch = touch
            self.nodeID = nodeID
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
    private let dragSnapshotView = UIImageView()
    private weak var dragHiddenSourceView: UIView?
    private var activeDragSource: MobileViewDragSource?
    private var dragIsRemove = false
    private var swirlTracker = MobileSwirlTracker()
    private var hoveredDropID: String?
    private var lastDragEndedTime: CFTimeInterval = 0
    private var activeHolds: [ObjectIdentifier: ActiveHold] = [:]
    private var lastHoldEndedByID: [String: CFTimeInterval] = [:]

    var isDragActiveOrCoolingDown: Bool {
        let now = CACurrentMediaTime()
        return activeDragSource != nil || (now - lastDragEndedTime) < 0.24
    }

    private func isNodeCoolingDown(_ nodeID: String) -> Bool {
        if isDragActiveOrCoolingDown { return true }
        if let t = lastHoldEndedByID[nodeID], (CACurrentMediaTime() - t) < 0.24 { return true }
        return false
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

        // Preserve scroll offsets by node ID before rebuilding the layout tree.
        for (scrollID, sv) in scrollViewsByID {
            savedScrollOffsets[scrollID] = sv.contentOffset
        }
        scrollViewsByID.removeAll()

        // Detach retained slot hosts before replacing the surrounding layout tree
        // so keyed compiled components keep their state and receive update(payload:emit:).
        for host in slotHostsByID.values {
            host.removeFromSuperview()
        }
        mountedSlotIDs.removeAll()
        seenOneShotAnimIDs.removeAll()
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
            if !scrollViewsByID.isEmpty {
                layoutIfNeeded()
                for (scrollID, sv) in scrollViewsByID {
                    if let saved = savedScrollOffsets[scrollID] {
                        let maxY = max(0, sv.contentSize.height - sv.bounds.height)
                        let maxX = max(0, sv.contentSize.width - sv.bounds.width)
                        sv.contentOffset = CGPoint(x: min(max(0, saved.x), maxX), y: min(max(0, saved.y), maxY))
                    }
                }
            }
        }

        // Dispose only component slots no longer mounted in the updated view tree.
        let removedIDs = slotHostsByID.keys.filter { !mountedSlotIDs.contains($0) }
        for compID in removedIDs {
            if let removed = slotHostsByID.removeValue(forKey: compID) {
                removed.dispose()
                removed.removeFromSuperview()
            }
        }
        mountedOneShotAnims = mountedOneShotAnims.filter { seenOneShotAnimIDs.contains($0.key) }
    }

    func dispose() {
        active = false
        cancelAllHolds(recordCooldownIfFired: false)
        interactiveHoldViews.forEach { $0.cancelPendingTouch() }
        interactiveHoldViews.removeAll()
        scrollViewsByID.removeAll()
        savedScrollOffsets.removeAll()
        mountedOneShotAnims.removeAll()
        seenOneShotAnimIDs.removeAll()
        dropZones.removeAll()
        disposeSlots()
        rootRenderedView?.removeFromSuperview()
        rootRenderedView = nil
        currentTree = nil
        currentComponents = [:]
    }

    private func beginHold(touch: UITouch, nodeID: String, hold: MobileViewHoldAction) {
        let key = ObjectIdentifier(touch)
        activeHolds[key]?.invalidate()
        let holdState = ActiveHold(
            touch: touch,
            nodeID: nodeID,
            startInHost: touch.location(in: self),
            cancelPt: CGFloat(hold.dragCancelPt ?? 20.0),
            action: hold
        )
        activeHolds[key] = holdState
        let delay = Double(hold.delayMs ?? 380) / 1000.0
        let repeatSec = Double(hold.repeatMs ?? 300) / 1000.0
        holdState.startTimer = Timer.scheduledTimer(withTimeInterval: max(0.05, delay), repeats: false) { [weak self, weak holdState] _ in
            guard let self, let holdState, self.active, self.activeHolds[key] === holdState, self.activeDragSource == nil else {
                holdState?.invalidate()
                return
            }
            holdState.fired = true
            if let haptic = hold.haptic, !haptic.isEmpty { Self.fireHaptic(haptic) }
            self.onAction?(hold.action, hold.values ?? [:])
            if repeatSec > 0 {
                holdState.repeatTimer = Timer.scheduledTimer(withTimeInterval: repeatSec, repeats: true) { [weak self, weak holdState] _ in
                    guard let self, let holdState, self.active, self.activeHolds[key] === holdState, self.activeDragSource == nil else {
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
    private func cancelHold(for nodeID: String, recordCooldownIfFired: Bool = true) -> Bool {
        var didFire = false
        let keys = activeHolds.compactMap { $0.value.nodeID == nodeID ? $0.key : nil }
        for key in keys {
            if let holdState = activeHolds.removeValue(forKey: key) {
                if holdState.fired {
                    didFire = true
                    if recordCooldownIfFired { lastHoldEndedByID[holdState.nodeID] = CACurrentMediaTime() }
                }
                holdState.invalidate()
            }
        }
        return didFire
    }

    private func cancelAllHolds(recordCooldownIfFired: Bool = true) {
        for (_, holdState) in activeHolds {
            if recordCooldownIfFired && holdState.fired {
                lastHoldEndedByID[holdState.nodeID] = CACurrentMediaTime()
            }
            holdState.invalidate()
        }
        activeHolds.removeAll()
    }

    private func handleTrackedTouchesMoved(_ touches: Set<UITouch>) {
        for touch in touches {
            let key = ObjectIdentifier(touch)
            guard let holdState = activeHolds[key] else { continue }
            let pt = touch.location(in: self)
            if hypot(pt.x - holdState.startInHost.x, pt.y - holdState.startInHost.y) > holdState.cancelPt {
                _ = cancelHold(for: holdState.nodeID)
            }
        }
    }

    private func handleTrackedTouchesEnded(_ touches: Set<UITouch>) {
        for touch in touches {
            let key = ObjectIdentifier(touch)
            if let holdState = activeHolds.removeValue(forKey: key) {
                if holdState.fired {
                    lastHoldEndedByID[holdState.nodeID] = CACurrentMediaTime()
                }
                holdState.invalidate()
            }
        }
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
        case "vector":
            view = buildVector(node)
        case "slot":
            view = buildSlot(node)
        default: // "box"
            view = buildBox(node)
        }

        let styled = wrapStyled(view, node: node)
        applyAccessibility(styled, node: node)
        if let anim = node.animation {
            applyAnimation(anim, to: styled, nodeID: node.id)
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
        let container = MobilePassthroughView()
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
            case "top":
                NSLayoutConstraint.activate([
                    childView.topAnchor.constraint(equalTo: container.topAnchor),
                    childView.centerXAnchor.constraint(equalTo: container.centerXAnchor),
                ])
            case "bottom":
                NSLayoutConstraint.activate([
                    childView.bottomAnchor.constraint(equalTo: container.bottomAnchor),
                    childView.centerXAnchor.constraint(equalTo: container.centerXAnchor),
                ])
            case "top-leading":
                NSLayoutConstraint.activate([
                    childView.topAnchor.constraint(equalTo: container.topAnchor),
                    childView.leadingAnchor.constraint(equalTo: container.leadingAnchor),
                ])
            case "top-trailing":
                NSLayoutConstraint.activate([
                    childView.topAnchor.constraint(equalTo: container.topAnchor),
                    childView.trailingAnchor.constraint(equalTo: container.trailingAnchor),
                ])
            case "bottom-leading":
                NSLayoutConstraint.activate([
                    childView.bottomAnchor.constraint(equalTo: container.bottomAnchor),
                    childView.leadingAnchor.constraint(equalTo: container.leadingAnchor),
                ])
            case "bottom-trailing":
                NSLayoutConstraint.activate([
                    childView.bottomAnchor.constraint(equalTo: container.bottomAnchor),
                    childView.trailingAnchor.constraint(equalTo: container.trailingAnchor),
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
        let showInd = node.style?.showsIndicator == true
        scroll.showsVerticalScrollIndicator = showInd && node.axis != "horizontal"
        scroll.showsHorizontalScrollIndicator = showInd && node.axis == "horizontal"
        scroll.indicatorStyle = .white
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
        var constraints: [NSLayoutConstraint] = [
            stack.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor),
            stack.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor),
            stack.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor),
            isHorizontal
                ? stack.heightAnchor.constraint(equalTo: scroll.frameLayoutGuide.heightAnchor)
                : stack.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor),
        ]
        // Shrink-to-content height when bounded by maxHeight (e.g. centered floating modals).
        if !isHorizontal, let mh = node.style?.maxHeight, mh > 0 {
            let hug = scroll.heightAnchor.constraint(equalTo: stack.heightAnchor)
            hug.priority = .defaultHigh
            constraints.append(hug)
        }
        NSLayoutConstraint.activate(constraints)
        if let id = node.id, !id.isEmpty {
            scrollViewsByID[id] = scroll
        }
        return scroll
    }

    private func buildVector(_ node: MobileViewNode) -> UIView {
        let view = MobileVectorIconView(
            pathData: node.pathData ?? "",
            color: Self.color(hex: node.tintHex ?? "#F8FAFC"),
            strokeWidth: CGFloat(node.thickness ?? 0)
        )
        view.isUserInteractionEnabled = false
        return view
    }

    private func buildBox(_ node: MobileViewNode) -> UIView {
        let container = MobilePassthroughView()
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
        applyTypography(node.typography ?? MobileViewTextStyle(size: 11, weight: "heavy", colorHex: "#F8FAFC", align: "center", tabular: true, monospace: false, adjustsToFit: false, shadow: nil), to: lbl)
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

        let nodeKey = node.id ?? UUID().uuidString
        let wrapper = MobileInteractiveNodeView()
        wrapper.isMultipleTouchEnabled = style?.multiTouch == true
        wrapper.shouldIgnoreTap = { [weak self] in self?.isNodeCoolingDown(nodeKey) == true }
        wrapper.translatesAutoresizingMaskIntoConstraints = false

        if let s = style {
            wrapper.applyStyle(s)
        }

        inner.translatesAutoresizingMaskIntoConstraints = false
        wrapper.contentHolder.addSubview(inner)
        let pad = style?.padding
        if style?.safeArea == true {
            let guide = wrapper.contentHolder.safeAreaLayoutGuide
            NSLayoutConstraint.activate([
                inner.topAnchor.constraint(equalTo: guide.topAnchor, constant: CGFloat(pad?.top ?? 0)),
                inner.leadingAnchor.constraint(equalTo: guide.leadingAnchor, constant: CGFloat(pad?.leading ?? 0)),
                inner.trailingAnchor.constraint(equalTo: guide.trailingAnchor, constant: -CGFloat(pad?.trailing ?? 0)),
                inner.bottomAnchor.constraint(equalTo: guide.bottomAnchor, constant: -CGFloat(pad?.bottom ?? 0)),
            ])
        } else {
            NSLayoutConstraint.activate([
                inner.topAnchor.constraint(equalTo: wrapper.contentHolder.topAnchor, constant: CGFloat(pad?.top ?? 0)),
                inner.leadingAnchor.constraint(equalTo: wrapper.contentHolder.leadingAnchor, constant: CGFloat(pad?.leading ?? 0)),
                inner.trailingAnchor.constraint(equalTo: wrapper.contentHolder.trailingAnchor, constant: -CGFloat(pad?.trailing ?? 0)),
                inner.bottomAnchor.constraint(equalTo: wrapper.contentHolder.bottomAnchor, constant: -CGFloat(pad?.bottom ?? 0)),
            ])
        }

        if let s = style {
            if let w = s.width, w > 0 { wrapper.widthAnchor.constraint(equalToConstant: CGFloat(w)).isActive = true }
            if let h = s.height, h > 0 { wrapper.heightAnchor.constraint(equalToConstant: CGFloat(h)).isActive = true }
            if let mw = s.minWidth, mw > 0 { wrapper.widthAnchor.constraint(greaterThanOrEqualToConstant: CGFloat(mw)).isActive = true }
            if let mh = s.minHeight, mh > 0 { wrapper.heightAnchor.constraint(greaterThanOrEqualToConstant: CGFloat(mh)).isActive = true }
            if let xw = s.maxWidth, xw > 0 { wrapper.widthAnchor.constraint(lessThanOrEqualToConstant: CGFloat(xw)).isActive = true }
            if let xh = s.maxHeight, xh > 0 { wrapper.heightAnchor.constraint(lessThanOrEqualToConstant: CGFloat(xh)).isActive = true }
            if let op = s.opacity { wrapper.alpha = CGFloat(op) }
            if let deg = s.rotationDeg, abs(sin(deg * .pi / 180.0)) > 0.5 {
                wrapper.enableSidewaysLayout()
            }
            var contentTransform = CGAffineTransform.identity
            if let deg = s.rotationDeg, abs(deg) > 0.01 {
                contentTransform = contentTransform.rotated(by: CGFloat(deg * .pi / 180.0))
            }
            if let sc = s.scale, sc > 0 && abs(sc - 1.0) > 0.001 {
                contentTransform = contentTransform.scaledBy(x: CGFloat(sc), y: CGFloat(sc))
            }
            if contentTransform != .identity {
                wrapper.contentHolder.transform = contentTransform
            }
            let ox = CGFloat(s.offsetX ?? 0)
            let oy = CGFloat(s.offsetY ?? 0)
            if abs(ox) > 0.01 || abs(oy) > 0.01 {
                wrapper.transform = CGAffineTransform(translationX: ox, y: oy)
            }
        }

        if let g = gestures {
            if g.onTap != nil || g.onHold != nil {
                wrapper.onBeginHold = { [weak self] touch, hold in
                    self?.beginHold(touch: touch, nodeID: nodeKey, hold: hold)
                }
                wrapper.onCancelHold = { [weak self] in
                    self?.cancelHold(for: nodeKey) ?? false
                }
                wrapper.configureTouchActions(tap: g.onTap, hold: g.onHold) { [weak self] action, vals, haptic in
                    if let haptic, !haptic.isEmpty { Self.fireHaptic(haptic) }
                    self?.onAction?(action, vals)
                }
                interactiveHoldViews.append(wrapper)
            }
            if let drag = g.draggable {
                wrapper.hasDragRecognizer = true
                let pan = MobileDragSourcePanRecognizer(source: drag, target: self, action: #selector(handleDragPan(_:)))
                pan.minimumNumberOfTouches = 1
                pan.maximumNumberOfTouches = drag.multiTouchRemove == true ? 2 : 1
                pan.cancelsTouchesInView = true
                pan.delaysTouchesBegan = false
                wrapper.addGestureRecognizer(pan)
            }
            if let drop = g.dropTarget {
                let hl = UIView()
                hl.isUserInteractionEnabled = false
                hl.alpha = 0
                hl.layer.cornerRadius = CGFloat(style?.border?.radius ?? 14)
                hl.layer.cornerCurve = .continuous
                hl.layer.borderWidth = 3.0
                hl.translatesAutoresizingMaskIntoConstraints = false
                wrapper.contentHolder.addSubview(hl)

                let banner = UILabel()
                banner.font = .monospacedDigitSystemFont(ofSize: 12, weight: .heavy)
                banner.textAlignment = .center
                banner.layer.cornerRadius = 13
                banner.layer.cornerCurve = .continuous
                banner.clipsToBounds = true
                banner.alpha = 0
                banner.isUserInteractionEnabled = false
                banner.translatesAutoresizingMaskIntoConstraints = false
                wrapper.contentHolder.addSubview(banner)

                NSLayoutConstraint.activate([
                    hl.topAnchor.constraint(equalTo: wrapper.contentHolder.topAnchor),
                    hl.leadingAnchor.constraint(equalTo: wrapper.contentHolder.leadingAnchor),
                    hl.trailingAnchor.constraint(equalTo: wrapper.contentHolder.trailingAnchor),
                    hl.bottomAnchor.constraint(equalTo: wrapper.contentHolder.bottomAnchor),
                    banner.topAnchor.constraint(equalTo: wrapper.contentHolder.topAnchor, constant: 14),
                    banner.centerXAnchor.constraint(equalTo: wrapper.contentHolder.centerXAnchor),
                    banner.heightAnchor.constraint(equalToConstant: 26),
                ])
                dropZones.append((id: nodeKey, view: wrapper, zone: drop, highlightView: hl, bannerLabel: banner))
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

        let ringPath = UIBezierPath(arcCenter: CGPoint(x: 29, y: 29), radius: 34, startAngle: -.pi / 2, endAngle: 1.5 * .pi, clockwise: true)
        dragPuckRing.path = ringPath.cgPath
        dragPuckRing.fillColor = UIColor.clear.cgColor
        dragPuckRing.strokeColor = UIColor.white.cgColor
        dragPuckRing.lineWidth = 3.5
        dragPuckRing.lineCap = .round
        dragPuckRing.shadowOpacity = 0.85
        dragPuckRing.shadowRadius = 6
        dragPuckRing.shadowOffset = .zero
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

        dragSnapshotView.contentMode = .scaleAspectFit
        dragSnapshotView.isUserInteractionEnabled = false
        dragSnapshotView.isHidden = true
        dragSnapshotView.layer.shadowOpacity = 0.72
        dragSnapshotView.layer.shadowRadius = 14
        dragSnapshotView.layer.shadowOffset = .zero
        addSubview(dragSnapshotView)
    }

    private func handleTouchCountChanged(_ count: Int) {
        guard let src = activeDragSource else { return }
        cancelAllHolds()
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
            cancelAllHolds()
            interactiveHoldViews.forEach { $0.cancelPendingTouch() }
            activeDragSource = src
            dragIsRemove = src.multiTouchRemove == true && (gr.numberOfTouches >= 2 || touchCounter.activeTouchCount >= 2)
            swirlTracker = MobileSwirlTracker(maxCount: src.swirlMax ?? 20)
            hoveredDropID = nil
            Self.fireHaptic(dragIsRemove ? "rigid" : "heavy")
            if src.snapshotSource == true, let srcView = gr.view, srcView.bounds.width > 1, srcView.bounds.height > 1 {
                let renderSize = srcView.bounds.size
                let fmt = UIGraphicsImageRendererFormat()
                fmt.opaque = false
                fmt.scale = UIScreen.main.scale
                let renderer = UIGraphicsImageRenderer(size: renderSize, format: fmt)
                let snap = renderer.image { ctx in
                    srcView.layer.render(in: ctx.cgContext)
                }
                dragSnapshotView.image = snap
                dragSnapshotView.bounds = CGRect(origin: .zero, size: renderSize)
                dragSnapshotView.center = CGPoint(x: pt.x, y: pt.y - 16)
                dragSnapshotView.alpha = 1
                dragSnapshotView.transform = CGAffineTransform(scaleX: 0.9, y: 0.9)
                dragSnapshotView.layer.shadowColor = Self.color(hex: src.previewTintHex ?? "#F59E0B").cgColor
                dragSnapshotView.isHidden = false
                dragPuck.isHidden = true
                dragHiddenSourceView = srcView
                srcView.alpha = 0
                bringSubviewToFront(dragSnapshotView)
                UIView.animate(withDuration: 0.16, delay: 0, usingSpringWithDamping: 0.72, initialSpringVelocity: 0.6) {
                    self.dragSnapshotView.transform = CGAffineTransform(scaleX: 1.32, y: 1.32)
                }
            } else {
                dragSnapshotView.isHidden = true
                refreshDragPuck(src)
                dragPuck.isHidden = false
                dragPuck.center = CGPoint(x: pt.x, y: pt.y - 22)
                dragPuck.alpha = 1
                dragPuck.transform = CGAffineTransform(scaleX: 0.65, y: 0.65)
                bringSubviewToFront(dragPuck)
                UIView.animate(withDuration: 0.22, delay: 0, usingSpringWithDamping: 0.68, initialSpringVelocity: 0.8) {
                    self.dragPuck.transform = CGAffineTransform(scaleX: 1.08, y: 1.08)
                }
            }
        case .changed:
            if src.snapshotSource == true && !dragSnapshotView.isHidden {
                dragSnapshotView.center = CGPoint(x: pt.x, y: pt.y - 16)
            } else {
                dragPuck.center = CGPoint(x: pt.x, y: pt.y - 22)
            }
            if src.multiTouchRemove == true && !dragIsRemove && (gr.numberOfTouches >= 2 || touchCounter.activeTouchCount >= 2) {
                dragIsRemove = true
                Self.fireHaptic("rigid")
            }
            let hit = dropZones.first { dz in
                if let ex = src.excludeTargetId, !ex.isEmpty, dz.id == ex { return false }
                return dz.view.convert(dz.view.bounds, to: self).contains(pt)
            }?.id
            if hit != hoveredDropID {
                hoveredDropID = hit
                swirlTracker.reset()
                if hit != nil { Self.fireHaptic("light") }
            }
            if src.swirlMultiply == true, hit != nil {
                if swirlTracker.step(x: Double(pt.x), y: Double(pt.y)) {
                    let intensity = min(1.0, 0.68 + Double(swirlTracker.count) * 0.05)
                    let gen = UIImpactFeedbackGenerator(style: .medium)
                    gen.prepare()
                    gen.impactOccurred(intensity: CGFloat(intensity))
                    dragPuck.transform = CGAffineTransform(scaleX: 1.30, y: 1.30)
                    UIView.animate(withDuration: 0.22, delay: 0, usingSpringWithDamping: 0.58, initialSpringVelocity: 0.7) {
                        self.dragPuck.transform = CGAffineTransform(scaleX: 1.08, y: 1.08)
                    }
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
            if src.snapshotSource != true {
                refreshDragPuck(src)
            }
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
            let didDropOnTarget = gr.state == .ended && dropID != nil
            if let hiddenSrc = dragHiddenSourceView {
                dragHiddenSourceView = nil
                if !didDropOnTarget {
                    hiddenSrc.alpha = 1
                } else {
                    // Keep the old source hidden until the drop action reconciles the new tree,
                    // with a fallback restore only if the tree did not move/replace this view.
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.45) { [weak hiddenSrc] in
                        hiddenSrc?.alpha = 1
                    }
                }
            }
            UIView.animate(withDuration: 0.14, animations: {
                self.dragPuck.transform = CGAffineTransform(scaleX: 0.5, y: 0.5)
                self.dragPuck.alpha = 0
                self.dragSnapshotView.transform = CGAffineTransform(scaleX: 0.7, y: 0.7)
                self.dragSnapshotView.alpha = 0
            }, completion: { _ in
                if self.activeDragSource == nil {
                    self.dragPuck.isHidden = true
                    self.dragPuck.transform = .identity
                    self.dragSnapshotView.isHidden = true
                    self.dragSnapshotView.transform = .identity
                }
            })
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

    private static func contrastInk(for color: UIColor) -> UIColor {
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        if color.getRed(&r, green: &g, blue: &b, alpha: &a) {
            return (0.299 * r + 0.587 * g + 0.114 * b) < 0.62 ? .white : .black
        }
        return .black
    }

    private func refreshDragPuck(_ src: MobileViewDragSource) {
        let tint = dragIsRemove ? UIColor.systemRed : Self.color(hex: src.previewTintHex ?? "#7AE038")
        dragPuck.backgroundColor = tint.withAlphaComponent(0.92)
        dragPuck.layer.shadowColor = tint.cgColor
        dragPuckRing.strokeColor = (dragIsRemove ? UIColor.white : tint).cgColor
        dragPuckRing.shadowColor = (dragIsRemove ? UIColor.systemRed : tint).cgColor
        dragPuckLabel.text = src.previewLabel ?? src.payload.prefix(4).uppercased()
        dragPuckLabel.textColor = dragIsRemove ? .white : Self.contrastInk(for: tint)
        let showCount = src.swirlMultiply == true
        dragPuckBadge.isHidden = !showCount
        dragPuckRing.isHidden = !showCount
        if showCount {
            let sign = dragIsRemove ? "−" : "+"
            dragPuckBadge.text = "\(sign)\(swirlTracker.count)"
            dragPuckBadge.backgroundColor = dragIsRemove ? .white : .black
            dragPuckBadge.textColor = dragIsRemove ? .systemRed : tint
        }
    }

    private func refreshDropHighlights(_ src: MobileViewDragSource) {
        let sign = dragIsRemove ? "−" : "+"
        let showCount = src.swirlMultiply == true
        for dz in dropZones {
            let active = dz.id == hoveredDropID
            let tint = dragIsRemove ? UIColor.systemRed : Self.color(hex: src.previewTintHex ?? dz.zone.highlightTintHex ?? "#7AE038")
            dz.highlightView.layer.borderColor = tint.cgColor
            dz.highlightView.backgroundColor = tint.withAlphaComponent(0.22)
            dz.bannerLabel.backgroundColor = tint
            dz.bannerLabel.textColor = dragIsRemove ? .white : Self.contrastInk(for: tint)
            let customBanner = dragIsRemove ? (src.removeBanner ?? src.dropBanner) : src.dropBanner
            if let b = customBanner, !b.isEmpty {
                if showCount {
                    dz.bannerLabel.text = "  \(sign)\(swirlTracker.count) \(b)  "
                } else {
                    let resolved = b.replacingOccurrences(of: "{seat}", with: dz.zone.banner ?? "")
                    dz.bannerLabel.text = "  \(resolved)  "
                }
            } else if showCount {
                dz.bannerLabel.text = "  \(sign)\(swirlTracker.count) \(src.previewLabel ?? dz.zone.banner ?? "")  "
            } else {
                dz.bannerLabel.text = "  \(dz.zone.banner ?? src.previewLabel ?? "")  "
            }
            let targetAlpha: CGFloat = active ? 1 : 0
            if abs(dz.highlightView.alpha - targetAlpha) > 0.01 {
                UIView.animate(withDuration: 0.14) {
                    dz.highlightView.alpha = targetAlpha
                    dz.bannerLabel.alpha = targetAlpha
                }
            }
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
        if let sh = style?.shadow {
            label.layer.shadowColor = Self.color(hex: sh.colorHex).cgColor
            label.layer.shadowOpacity = Float(sh.opacity ?? 0.8)
            label.layer.shadowRadius = CGFloat(sh.radius ?? 3)
            label.layer.shadowOffset = CGSize(width: CGFloat(sh.dx ?? 0), height: CGFloat(sh.dy ?? 1))
            label.layer.masksToBounds = false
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

    private func applyAnimation(_ anim: MobileViewAnimation, to view: UIView, nodeID: String? = nil) {
        let delay = Double(anim.delayMs ?? 0) / 1000.0
        let duration = Double(anim.durationMs ?? 800) / 1000.0
        let isOneShot = anim.kind == "spring" || anim.kind == "ease-out" || anim.kind == "fade-out"
        if isOneShot, let id = nodeID, !id.isEmpty {
            seenOneShotAnimIDs.insert(id)
            let effectiveDuration = max(anim.kind == "spring" ? 0.15 : 0.12, duration)
            if let existing = mountedOneShotAnims[id], existing.kind == anim.kind {
                if anim.kind == "spring" {
                    return
                }
                let elapsed = max(0, CACurrentMediaTime() - existing.startedAt)
                if anim.kind == "ease-out" {
                    if elapsed >= existing.delay + existing.duration || UIAccessibility.isReduceMotionEnabled {
                        view.alpha = 1
                        return
                    }
                    if elapsed < existing.delay {
                        view.alpha = 0
                        DispatchQueue.main.asyncAfter(deadline: .now() + (existing.delay - elapsed)) { [weak view] in
                            guard let view else { return }
                            UIView.animate(withDuration: existing.duration, delay: 0, options: [.curveEaseOut]) {
                                view.alpha = 1
                            }
                        }
                    } else {
                        let remDur = max(0.01, existing.delay + existing.duration - elapsed)
                        view.alpha = CGFloat(max(0, min(1, (elapsed - existing.delay) / existing.duration)))
                        DispatchQueue.main.async { [weak view] in
                            guard let view else { return }
                            UIView.animate(withDuration: remDur, delay: 0, options: [.curveEaseOut]) {
                                view.alpha = 1
                            }
                        }
                    }
                    return
                }
                // Preserve remaining fade-out progress (or stay hidden once completed) across re-renders.
                if elapsed >= existing.delay + existing.duration {
                    view.alpha = 0
                    return
                }
                if UIAccessibility.isReduceMotionEnabled {
                    let remDelay = existing.delay - elapsed
                    if remDelay <= 0 {
                        view.alpha = 0
                    } else {
                        view.alpha = 1
                        DispatchQueue.main.asyncAfter(deadline: .now() + remDelay) { [weak view] in
                            view?.alpha = 0
                        }
                    }
                    return
                }
                if elapsed < existing.delay {
                    view.alpha = 1
                    DispatchQueue.main.asyncAfter(deadline: .now() + (existing.delay - elapsed)) { [weak view] in
                        guard let view else { return }
                        UIView.animate(withDuration: existing.duration, delay: 0, options: [.curveEaseOut, .allowUserInteraction]) {
                            view.alpha = 0
                        }
                    }
                } else {
                    let remDur = max(0.01, existing.delay + existing.duration - elapsed)
                    view.alpha = CGFloat(max(0, min(1, remDur / existing.duration)))
                    DispatchQueue.main.async { [weak view] in
                        guard let view else { return }
                        UIView.animate(withDuration: remDur, delay: 0, options: [.curveEaseOut, .allowUserInteraction]) {
                            view.alpha = 0
                        }
                    }
                }
                return
            }
            mountedOneShotAnims[id] = MountedOneShotAnim(
                kind: anim.kind,
                startedAt: CACurrentMediaTime(),
                delay: delay,
                duration: effectiveDuration
            )
        }
        if UIAccessibility.isReduceMotionEnabled {
            if anim.kind == "fade-out" {
                DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak view] in
                    view?.alpha = 0
                }
            }
            return
        }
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
            let finalTransform = view.transform
            view.transform = finalTransform.scaledBy(x: 0.94, y: 0.94)
            let damping = CGFloat(anim.damping ?? 0.72)
            DispatchQueue.main.async { [weak view] in
                guard let view else { return }
                UIView.animate(withDuration: max(0.15, duration), delay: 0, usingSpringWithDamping: damping, initialSpringVelocity: 0.6) {
                    view.transform = finalTransform
                }
            }
        case "ease-out":
            view.alpha = 0
            DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak view] in
                guard let view else { return }
                UIView.animate(withDuration: max(0.12, duration), delay: 0, options: [.curveEaseOut]) {
                    view.alpha = 1
                }
            }
        case "fade-out":
            view.alpha = 1
            DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak view] in
                guard let view else { return }
                UIView.animate(withDuration: max(0.12, duration), delay: 0, options: [.curveEaseOut, .allowUserInteraction]) {
                    view.alpha = 0
                }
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

private final class MobilePassthroughView: UIView {
    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        let hit = super.hitTest(point, with: event)
        return hit === self ? nil : hit
    }
}

private final class MobileInteractiveNodeView: UIView {
    let contentHolder: UIView = MobilePassthroughView()
    var shouldIgnoreTap: (() -> Bool)?
    var hasVisualBackground = false
    var hasDragRecognizer = false

    private static func isInteractiveDescendant(_ view: UIView, stopAt ancestor: UIView) -> Bool {
        var cur: UIView? = view
        while let v = cur, v !== ancestor {
            if v is UIControl || v is UIScrollView { return true }
            if let node = v as? MobileInteractiveNodeView,
               node.tapAction != nil || node.holdAction != nil || node.hasDragRecognizer {
                return true
            }
            if !(v.gestureRecognizers ?? []).isEmpty { return true }
            cur = v.superview
        }
        return false
    }

    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        let hit = super.hitTest(point, with: event)
        if tapAction != nil || holdAction != nil || hasDragRecognizer {
            if let h = hit, h !== self, Self.isInteractiveDescendant(h, stopAt: self) {
                return h
            }
            return hit != nil ? self : nil
        }
        if hit === self && !hasVisualBackground {
            return nil
        }
        return hit
    }

    private var gradientBgLayer: CAGradientLayer?
    private var borderGradientLayer: CAGradientLayer?
    private var borderMaskLayer: CAShapeLayer?
    private var blurView: UIVisualEffectView?
    private var borderRadius: CGFloat = 0
    private var borderWidth: CGFloat = 0
    private var hasShadow = false
    private var contentPinConstraints: [NSLayoutConstraint] = []
    private var sidewaysEnabled = false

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
        contentPinConstraints = [
            contentHolder.topAnchor.constraint(equalTo: topAnchor),
            contentHolder.leadingAnchor.constraint(equalTo: leadingAnchor),
            contentHolder.trailingAnchor.constraint(equalTo: trailingAnchor),
            contentHolder.bottomAnchor.constraint(equalTo: bottomAnchor),
        ]
        NSLayoutConstraint.activate(contentPinConstraints)
    }

    func enableSidewaysLayout() {
        guard !sidewaysEnabled else { return }
        sidewaysEnabled = true
        NSLayoutConstraint.deactivate(contentPinConstraints)
        contentPinConstraints = [
            contentHolder.centerXAnchor.constraint(equalTo: centerXAnchor),
            contentHolder.centerYAnchor.constraint(equalTo: centerYAnchor),
            contentHolder.widthAnchor.constraint(equalTo: heightAnchor),
            contentHolder.heightAnchor.constraint(equalTo: widthAnchor),
        ]
        NSLayoutConstraint.activate(contentPinConstraints)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func applyStyle(_ s: MobileViewStyle) {
        borderRadius = CGFloat(s.border?.radius ?? 0)
        borderWidth = CGFloat(s.border?.width ?? 0)
        layer.cornerRadius = borderRadius
        layer.cornerCurve = .continuous
        contentHolder.layer.cornerRadius = borderRadius
        contentHolder.layer.cornerCurve = .continuous
        contentHolder.clipsToBounds = s.clipToBounds == true || (s.clipToBounds == nil && borderRadius > 0)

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
            bv.layer.cornerCurve = .continuous
            bv.clipsToBounds = true
            insertSubview(bv, belowSubview: contentHolder)
            blurView = bv
        }

        if let bg = s.background {
            hasVisualBackground = true
            if let hex = bg.solidHex {
                backgroundColor = MobileViewTreeHost.color(hex: hex)
            } else if let grad = bg.gradient {
                let gl = makeGradientLayer(grad)
                gl.cornerRadius = borderRadius
                gl.cornerCurve = .continuous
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
            hasShadow = true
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
        if hasShadow && bounds.width > 0 && bounds.height > 0 {
            layer.shadowPath = UIBezierPath(roundedRect: bounds, cornerRadius: borderRadius).cgPath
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
        if let gi = tapAction?.guardInsets {
            let top = CGFloat(gi.top ?? 0)
            let leading = CGFloat(gi.leading ?? 0)
            let bottom = CGFloat(gi.bottom ?? 0)
            let trailing = CGFloat(gi.trailing ?? 0)
            if pt.x < leading || pt.x > bounds.width - trailing || pt.y < top || pt.y > bounds.height - bottom {
                return
            }
        } else if let guardInset = tapAction?.guardInset, guardInset > 0 {
            let inset = CGFloat(guardInset)
            if pt.x < inset || pt.x > bounds.width - inset || pt.y < inset || pt.y > bounds.height - inset {
                return
            }
        }
        if let flashHex = tapAction?.flashHex, !flashHex.isEmpty {
            let flash = UIView(frame: bounds)
            flash.isUserInteractionEnabled = false
            flash.backgroundColor = MobileViewTreeHost.color(hex: flashHex)
            flash.layer.cornerRadius = borderRadius
            flash.layer.cornerCurve = .continuous
            flash.clipsToBounds = true
            addSubview(flash)
            UIView.animate(withDuration: 0.22, delay: 0, options: [.curveEaseOut, .allowUserInteraction], animations: {
                flash.alpha = 0
            }, completion: { _ in
                flash.removeFromSuperview()
            })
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

// MARK: - Crisp 24x24 Vector Icon View

private final class MobileVectorIconView: UIView {
    private let shapeLayer = CAShapeLayer()
    private let rawPath: UIBezierPath
    private let strokeWidth: CGFloat

    init(pathData: String, color: UIColor, strokeWidth: CGFloat) {
        self.rawPath = Self.parseSVGPath(pathData)
        self.strokeWidth = strokeWidth
        super.init(frame: .zero)
        backgroundColor = .clear
        isUserInteractionEnabled = false
        if strokeWidth > 0 {
            shapeLayer.fillColor = UIColor.clear.cgColor
            shapeLayer.strokeColor = color.cgColor
            shapeLayer.lineCap = .round
            shapeLayer.lineJoin = .round
        } else {
            shapeLayer.fillColor = color.cgColor
            shapeLayer.strokeColor = nil
        }
        layer.addSublayer(shapeLayer)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func layoutSubviews() {
        super.layoutSubviews()
        guard bounds.width > 0, bounds.height > 0 else { return }
        shapeLayer.frame = bounds
        let sx = bounds.width / 24.0
        let sy = bounds.height / 24.0
        let scale = min(sx, sy)
        let tx = (bounds.width - 24.0 * scale) * 0.5
        let ty = (bounds.height - 24.0 * scale) * 0.5
        var xf = CGAffineTransform(translationX: tx, y: ty).scaledBy(x: scale, y: scale)
        shapeLayer.path = rawPath.cgPath.copy(using: &xf)
        if strokeWidth > 0 {
            shapeLayer.lineWidth = strokeWidth * scale
        }
    }

    private static func parseSVGPath(_ data: String) -> UIBezierPath {
        let path = UIBezierPath()
        var tokens: [String] = []
        var buf = ""
        for ch in data {
            if "MLQCZmlqcz".contains(ch) {
                if !buf.isEmpty { tokens.append(buf); buf = "" }
                tokens.append(String(ch))
            } else if ch == "," || ch == " " || ch == "\t" || ch == "\n" {
                if !buf.isEmpty { tokens.append(buf); buf = "" }
            } else if ch == "-" && !buf.isEmpty {
                tokens.append(buf)
                buf = "-"
            } else {
                buf.append(ch)
            }
        }
        if !buf.isEmpty { tokens.append(buf) }

        var idx = 0
        var cmd: Character = "M"
        var cur = CGPoint.zero
        func nextNum() -> CGFloat? {
            guard idx < tokens.count, let v = Double(tokens[idx]) else { return nil }
            idx += 1
            return CGFloat(v)
        }
        while idx < tokens.count {
            let tok = tokens[idx]
            if tok.count == 1, let c = tok.first, "MLQCZmlqcz".contains(c) {
                cmd = c
                idx += 1
                if cmd == "Z" || cmd == "z" {
                    path.close()
                    continue
                }
            }
            switch cmd {
            case "M", "m":
                guard let x = nextNum(), let y = nextNum() else { return path }
                let pt = cmd == "m" ? CGPoint(x: cur.x + x, y: cur.y + y) : CGPoint(x: x, y: y)
                path.move(to: pt)
                cur = pt
                cmd = (cmd == "m") ? "l" : "L"
            case "L", "l":
                guard let x = nextNum(), let y = nextNum() else { return path }
                let pt = cmd == "l" ? CGPoint(x: cur.x + x, y: cur.y + y) : CGPoint(x: x, y: y)
                path.addLine(to: pt)
                cur = pt
            case "Q", "q":
                guard let x1 = nextNum(), let y1 = nextNum(), let x = nextNum(), let y = nextNum() else { return path }
                let cp = cmd == "q" ? CGPoint(x: cur.x + x1, y: cur.y + y1) : CGPoint(x: x1, y: y1)
                let pt = cmd == "q" ? CGPoint(x: cur.x + x, y: cur.y + y) : CGPoint(x: x, y: y)
                path.addQuadCurve(to: pt, controlPoint: cp)
                cur = pt
            case "C", "c":
                guard let x1 = nextNum(), let y1 = nextNum(), let x2 = nextNum(), let y2 = nextNum(), let x = nextNum(), let y = nextNum() else { return path }
                let c1 = cmd == "c" ? CGPoint(x: cur.x + x1, y: cur.y + y1) : CGPoint(x: x1, y: y1)
                let c2 = cmd == "c" ? CGPoint(x: cur.x + x2, y: cur.y + y2) : CGPoint(x: x2, y: y2)
                let pt = cmd == "c" ? CGPoint(x: cur.x + x, y: cur.y + y) : CGPoint(x: x, y: y)
                path.addCurve(to: pt, controlPoint1: c1, controlPoint2: c2)
                cur = pt
            default:
                idx += 1
            }
        }
        return path
    }
}
#endif
