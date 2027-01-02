import Foundation

#if canImport(UIKit)
import UIKit
import UIKit.UIGestureRecognizerSubclass

// MARK: - UIKit Composable View Tree Host (view/v1)

final class MobileViewTreeHost: UIView {
    var onAction: ((String, [String: String]) -> Void)?
    var onDestination: ((String) -> Void)?
    var onComponentEvent: ((MobileComponentEvent) -> Void)?
    var hasUnsentInput: Bool {
        func unsent(_ node: MountedNode) -> Bool {
            (node.innerView as? MobileViewTextInput)?.dirty == true || node.children.contains(where: unsent)
        }
        return rootMounted.map(unsent) ?? false
    }
    /// Returns the primary vertical UIScrollView inside the rendered view tree,
    /// if any, so keyboard and composer scroll pinning can keep the final
    /// message visible above the composer.
    var primaryVerticalScrollView: UIScrollView? {
        func search(_ mounted: MountedNode?) -> UIScrollView? {
            guard let mounted else { return nil }
            if mounted.node.kind == "scroll", mounted.node.axis != "horizontal",
               let sv = mounted.innerView as? UIScrollView {
                return sv
            }
            for child in mounted.children {
                if let found = search(child) { return found }
            }
            return nil
        }
        return search(rootMounted)
    }
    /// Reports the system Reduce Motion setting. Every view/v1 animation,
    /// motion spring, drag puck bounce and repeating animation reads it here.
    var reducesMotion: () -> Bool = { UIAccessibility.isReduceMotionEnabled }

    private var active = true
    /// The tree Go sent; currentTree is the tree shown, with local state
    /// resolved into it.
    private var serverTree: MobileViewNode?
    private var stampedServerTree: MobileViewNode?
    private var currentTree: MobileViewNode?
    private var localStore: MobileLocalStore?
    /// Sequence runs by their node's scope key.
    private var seqRuns: [String: SeqRun] = [:]
    private var seqLink: CADisplayLink?
    /// The clock sequences run on; tests replace it.
    var sequenceClock: () -> CFTimeInterval = { CACurrentMediaTime() }
    private var currentComponents: [String: MobileComponent] = [:]
    private var lastPatchedTree: MobileViewNode?
    private var lastPatchedComponents: [MobileComponent]?
    private var rootRenderedView: UIView?
    private var rootMounted: MountedNode?
    private var mountedByID: [String: MountedNode] = [:]
    private var motionNodes: [MountedNode] = []
    private var draggableNodes: [MountedNode] = []
    private var dragHandleBindings: [ObjectIdentifier: (handleView: UIView, sourceView: UIView, recognizer: MobileDragSourcePanRecognizer)] = [:]
    private var slotHostsByID: [String: MobileComponentViews] = [:]
    private var mountedSlotIDs = Set<String>()
    private var dropZones: [(id: String, view: UIView, zone: MobileViewDropZone, highlightView: UIView, bannerLabel: UILabel, disabled: Bool)] = []
    private var interactiveHoldViews: [MobileInteractiveNodeView] = []
    private var accessibleWrappers: [MountedNode] = []
    private var scrollViewsByID: [String: UIScrollView] = [:]
    private var savedScrollOffsets: [String: CGPoint] = [:]
    struct DispatchedTextInput {
        private weak var input: MobileViewTextInput?
        private let text: String

        init(_ input: MobileViewTextInput, text: String) {
            self.input = input
            self.text = text
        }

        func markQueued() { input?.markUnsent() }
        func accept() { input?.markSent(matching: text) }
        func reject() { input?.markUnsent() }
    }

    private var dispatchingTextInput: DispatchedTextInput?
    private weak var actionAnchorView: UIView?

    func takeDispatchedTextInput() -> DispatchedTextInput? {
        defer { dispatchingTextInput = nil }
        return dispatchingTextInput
    }

    func takeActionAnchorView() -> UIView? {
        defer { actionAnchorView = nil }
        return actionAnchorView
    }
    /// Keeps overlays closed while a returning screen reads itself again, so a
    /// menu its last action closed does not flash open.
    var holdsOverlays = false {
        didSet {
            guard holdsOverlays != oldValue, active, let rootMounted else { return }
            syncOverlayVisibility(rootMounted, ancestorsOpen: true, newlyMounted: [])
        }
    }
    /// Overlay layers in tree order, mounted above the root view.
    private var overlayLayers: [MobileViewOverlayLayer] = []
    private var mountedOverlays: [MobileViewOverlayLayer] = []

    fileprivate struct FlexEntry: Equatable {
        let viewID: ObjectIdentifier
        let ratio: CGFloat
    }

    fileprivate final class MountedNode {
        var node: MobileViewNode
        let key: String?
        /// An unkeyed node's place in Go's tree among its unkeyed siblings,
        /// hidden ones counted. Read from the current node, so a view that a
        /// plain tree patched in place does not keep an older tree's key.
        var sourceKey: String? { (node.id ?? "").isEmpty ? node.localSourceKey : nil }
        let rootView: UIView
        let innerView: UIView
        var stackHost: UIStackView?
        var zStackHost: UIView?
        var children: [MountedNode] = []
        var buttonAction: (() -> Void)?
        var switchAction: ((Bool) -> Void)?
        var dividerHeight: NSLayoutConstraint?
        var sizeConstraints: [NSLayoutConstraint] = []
        var flexConstraints: [NSLayoutConstraint] = []
        var flexSignature: [FlexEntry] = []
        var flexAxis: NSLayoutConstraint.Axis?
        var paddingConstraints: [NSLayoutConstraint] = []
        var dropHighlight: UIView?
        var dropBanner: UILabel?
        var dragRecognizer: UIGestureRecognizer?
        var motionRecognizer: MobileMotionPanRecognizer?
        var scrubRecognizer: MobileScrubLongPressRecognizer?
        var scrubPanRecognizer: MobileScrubPanRecognizer?
        var swipeRecognizers: [MobileSwipeGestureRecognizer] = []
        var drawOverlay: MobileDrawOverlayView?
        var drawPanRecognizer: MobileDrawPanRecognizer?
        var motionTX: CGFloat = 0
        var motionTY: CGFloat = 0
        var motionBaseTX: CGFloat = 0
        var motionBaseTY: CGFloat = 0
        var motionPressActive: Bool = false
        /// An overlay's top-level layer; its rootView is an empty hidden anchor.
        var overlay: MobileViewOverlayLayer?

        init(node: MobileViewNode, rootView: UIView, innerView: UIView) {
            self.node = node
            self.key = node.id
            self.rootView = rootView
            self.innerView = innerView
        }
    }
    /// One node's animation sequence run, which keeps its pose between
    /// frames and reconciles.
    fileprivate final class SeqRun {
        var spec: MobileViewAnimation
        var trigger: String
        var start: CFTimeInterval = 0
        var running = false
        var ran = false
        var reduced = false
        /// Completions fired: one per step, then the animation's own.
        var fired = 0
        /// Counts starts, so completions owed by a replaced run are dropped.
        var run = 0

        init(spec: MobileViewAnimation, trigger: String) {
            self.spec = spec
            self.trigger = trigger
        }
    }

    private struct MountedOneShotAnim {
        let kind: String
        let startedAt: CFTimeInterval
        let delay: Double
        let duration: Double
    }
    private var currentTheme: MobileScreenTheme?
    private var currentLocalization: MobileScreenLocalization?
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
    private let dragPuckImageView = UIImageView()
    private let dragPuckLabel = UILabel()
    private let dragPuckBadge = UILabel()
    private let dragSnapshotView = UIImageView()
    private var dragSnapshotOffset: CGPoint = .zero
    private weak var dragHiddenSourceView: UIView?
    private var dragHiddenSourceAlpha: CGFloat = 1
    private weak var dragExtractedView: UIView?
    private var dragExtractedOriginTransform: CGAffineTransform = .identity
    private var dragExtractedOriginAlpha: CGFloat = 1
    private var dragHasExtractedImage = false
    private var activeDragSource: MobileViewDragSource?
    private var dragIsRemove = false
    private var dragTapCount = 1
    private var swirlTracker = MobileSwirlTracker()
    private var hoveredDropID: String?
    private var lastDragEndedTime: CFTimeInterval = 0
    private var activeHolds: [ObjectIdentifier: ActiveHold] = [:]
    private var lastHoldEndedByID: [String: CFTimeInterval] = [:]
    private var activeScrub: ActiveScrub?
    private var scrubLink: CADisplayLink?
    private var lastScrubEndedTime: CFTimeInterval = 0
    private var lastSwipeEndedTime: CFTimeInterval = 0

    var isDragActiveOrCoolingDown: Bool {
        let now = CACurrentMediaTime()
        return activeDragSource != nil || activeScrub != nil
            || (now - lastDragEndedTime) < 0.24
            || (now - lastScrubEndedTime) < 0.24
            || (now - lastSwipeEndedTime) < 0.24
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
        touchCounter.onAdditionalTouchesBegan = { [weak self] added in
            self?.handleAdditionalTouchesBegan(added)
        }
        touchCounter.onTouchesMoved = { [weak self] touches in
            self?.handleTrackedTouchesMoved(touches)
        }
        touchCounter.onTouchesEnded = { [weak self] touches in
            self?.handleTrackedTouchesEnded(touches)
        }
        addGestureRecognizer(touchCounter)
        setupDragPuck()
        NotificationCenter.default.addObserver(self, selector: #selector(reduceMotionStatusDidChange),
                                               name: UIAccessibility.reduceMotionStatusDidChangeNotification, object: nil)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func containsComponentEvent(_ event: MobileComponentEvent) -> Bool {
        guard active, let host = slotHostsByID[event.component.id] else { return false }
        return host.contains(event)
    }

    func activate(_ tree: MobileViewNode?, components: [MobileComponent]) {
        active = true
        let effectiveTree = lastPatchedTree ?? tree
        let effectiveComponents = lastPatchedComponents ?? components
        for (compID, host) in slotHostsByID {
            if let comp = effectiveComponents.first(where: { $0.id == compID }) {
                host.activate([comp])
            }
        }
        reconcileInternal(effectiveTree, components: effectiveComponents)
    }

    func reconcile(_ tree: MobileViewNode?, components: [MobileComponent]) {
        lastPatchedTree = nil
        lastPatchedComponents = nil
        reconcileInternal(tree, components: components)
    }

    private func reconcileInternal(_ tree: MobileViewNode?, components: [MobileComponent]) {
        guard active else { return }
        let compMap = Dictionary(uniqueKeysWithValues: components.map { ($0.id, $0) })
        let compsChanged = compMap != currentComponents
        if tree == serverTree && rootRenderedView != nil {
            // Go kept its tree: a node still shown in a dropped place goes back.
            restorePendingPlacement(animated: false)
            guard compsChanged else { return }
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
        currentComponents = compMap
        reconcileTree(tree, componentsChanged: compsChanged)
    }

    func applyPatch(_ patch: MobileViewPatch, components: [MobileComponent]?) -> Bool {
        guard active, let base = serverTree, let nextTree = base.applying(patch) else {
            return false
        }
        var compsChanged = false
        if let components {
            let compMap = Dictionary(uniqueKeysWithValues: components.map { ($0.id, $0) })
            compsChanged = compMap != currentComponents
            currentComponents = compMap
            lastPatchedComponents = components
        }
        lastPatchedTree = nextTree
        reconcileTree(nextTree, componentsChanged: compsChanged)
        return true
    }

    /// Shows a tree from Go: local state is synced to its declarations and
    /// resolved into the tree mounted.
    private func reconcileTree(_ tree: MobileViewNode?, componentsChanged: Bool) {
        serverTree = tree
        guard let tree, Self.usesLocal(tree) else {
            localStore = nil
            stampedServerTree = nil
            mountTree(tree, componentsChanged: componentsChanged)
            return
        }
        let store = localStore ?? MobileLocalStore()
        localStore = store
        store.sync(tree)
        let stamped = store.stampSourceKeys(tree)
        stampedServerTree = stamped
        mountTree(store.resolve(stamped), componentsChanged: componentsChanged)
    }

    /// Whether a tree declares local state or runs a sequence anywhere.
    static func usesLocal(_ node: MobileViewNode) -> Bool {
        if !(node.localState?.isEmpty ?? true) || !(node.animation?.sequence?.isEmpty ?? true) { return true }
        return (node.children ?? []).contains(where: usesLocal)
    }

    /// Runs a resolved LocalMutation with a control's new value and shows
    /// the result at once. It reports whether a value changed.
    @discardableResult
    func runLocal(_ m: MobileLocalMutation?, control: MobileLocalValue? = nil) -> Bool {
        guard active, let m, let store = localStore, store.apply(m, control: control) else { return false }
        mountTree(store.resolve(stampedServerTree ?? serverTree), componentsChanged: false)
        return true
    }

    /// The value of a local-state key in a scope, for tests.
    func localValue(_ key: String, scope: String) -> MobileLocalValue? {
        localStore?.value(of: key, scope: scope)
    }

    private func mountTree(_ tree: MobileViewNode?, componentsChanged: Bool) {
        // What the reader sees now, before a node shown early in a dropped place goes back: Go's tree is the authority.
        let readingPlace = captureReadingPlace()
        restorePendingPlacement(animated: false)
        currentTree = tree

        // Preserve scroll offsets by node ID for any scroll view that gets replaced structurally.
        for (scrollID, sv) in scrollViewsByID {
            savedScrollOffsets[scrollID] = sv.contentOffset
        }
        let previousScrollViews = scrollViewsByID
        scrollViewsByID.removeAll()
        mountedSlotIDs.removeAll()
        seenOneShotAnimIDs.removeAll()
        mountedByID.removeAll()
        motionNodes.removeAll()
        draggableNodes.removeAll()
        interactiveHoldViews.removeAll()
        dropZones.removeAll()
        accessibleWrappers.removeAll()
        mountedOverlays.removeAll()

        if let tree {
            let oldRoot = rootMounted
            let nextRoot = reconcileNode(existing: oldRoot, next: tree, componentsChanged: componentsChanged)
            if oldRoot == nil || nextRoot.rootView !== oldRoot?.rootView {
                oldRoot?.rootView.removeFromSuperview()
                nextRoot.rootView.translatesAutoresizingMaskIntoConstraints = false
                insertSubview(nextRoot.rootView, belowSubview: dragPuck)
                NSLayoutConstraint.activate([
                    nextRoot.rootView.topAnchor.constraint(equalTo: topAnchor),
                    nextRoot.rootView.leadingAnchor.constraint(equalTo: leadingAnchor),
                    nextRoot.rootView.trailingAnchor.constraint(equalTo: trailingAnchor),
                    nextRoot.rootView.bottomAnchor.constraint(equalTo: bottomAnchor),
                ])
            }
            rootMounted = nextRoot
            rootRenderedView = nextRoot.rootView
            for mn in motionNodes {
                if let motion = mn.node.gestures?.motion {
                    applyMotionTransformAndBindings(mn, motion: motion, tx: mn.motionTX, ty: mn.motionTY, press: mn.motionPressActive ? 1.0 : 0.0)
                }
            }
            // Restore saved offsets only for newly allocated scroll views; retained scroll views keep live momentum.
            var restoredAny = false
            for (scrollID, sv) in scrollViewsByID where previousScrollViews[scrollID] !== sv {
                if savedScrollOffsets[scrollID] != nil {
                    restoredAny = true
                    break
                }
            }
            if restoredAny {
                layoutIfNeeded()
                for (scrollID, sv) in scrollViewsByID where previousScrollViews[scrollID] !== sv {
                    if let saved = savedScrollOffsets[scrollID] {
                        let inset = sv.adjustedContentInset
                        let maxY = max(0, sv.contentSize.height - sv.bounds.height + inset.bottom)
                        let maxX = max(0, sv.contentSize.width - sv.bounds.width + inset.right)
                        // An offset at or above the top keeps the new view's own inset position.
                        sv.contentOffset = CGPoint(x: saved.x > 0 ? min(saved.x, maxX) : sv.contentOffset.x,
                                                   y: saved.y > 0 ? min(saved.y, maxY) : sv.contentOffset.y)
                    }
                }
            }
            syncDragHandles()
            syncOverlayLayers()
            restoreReadingPlace(readingPlace)
            if let picked = pickedUpID, mountedByID[picked] == nil { pickedUpID = nil }
            refreshAccessibility()
            // A held drag survives the refresh and reads the place under the finger again.
            if let src = activeDragSource { retrackDrag(src) }
        } else {
            clearDragHandles()
            rootMounted?.rootView.removeFromSuperview()
            rootMounted = nil
            rootRenderedView = nil
            syncOverlayLayers()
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
        syncSequences()
    }

    func dispose() {
        cancelDrag()
        clearDragHandles()
        boardEnd()
        pendingPlacement = nil
        pickedUpID = nil
        active = false
        stopSequences()
        cancelActiveScrub()
        localStore = nil
        serverTree = nil
        stampedServerTree = nil
        cancelAllHolds(recordCooldownIfFired: false)
        if let root = rootMounted { cancelDrawSubtree(root) }
        interactiveHoldViews.forEach { $0.cancelPendingTouch() }
        interactiveHoldViews.removeAll()
        // A covered screen is disposed and activated again on return; keep its place.
        for (scrollID, sv) in scrollViewsByID { savedScrollOffsets[scrollID] = sv.contentOffset }
        scrollViewsByID.removeAll()
        mountedOneShotAnims.removeAll()
        seenOneShotAnimIDs.removeAll()
        mountedByID.removeAll()
        motionNodes.removeAll()
        draggableNodes.removeAll()
        dropZones.removeAll()
        accessibleWrappers.removeAll()
        mountedOverlays.removeAll()
        overlayLayers.forEach { $0.tearDown() }
        overlayLayers.removeAll()
        disposeSlots()
        rootMounted?.rootView.removeFromSuperview()
        rootMounted = nil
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
            self.fireHold(hold)
            if repeatSec > 0 {
                holdState.repeatTimer = Timer.scheduledTimer(withTimeInterval: repeatSec, repeats: true) { [weak self, weak holdState] _ in
                    guard let self, let holdState, self.active, self.activeHolds[key] === holdState, self.activeDragSource == nil else {
                        holdState?.invalidate()
                        return
                    }
                    if let haptic = hold.haptic, !haptic.isEmpty { Self.fireHaptic(haptic) }
                    self.fireHold(hold)
                }
            }
        }
    }

    /// Runs a hold's LocalMutation, then its action.
    private func fireHold(_ hold: MobileViewHoldAction) {
        runLocal(hold.localMutation)
        if !hold.action.isEmpty { onAction?(hold.action, hold.values ?? [:]) }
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

    private func cancelDrawSubtree(_ m: MountedNode) {
        m.drawOverlay?.cancelPending()
        for child in m.children {
            cancelDrawSubtree(child)
        }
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

    // MARK: - Keyed In-Place Reconciliation & Node Builders

    /// Whether a node draws in a MobileInteractiveNodeView: one with a
    /// style, gestures or an animation sequence, which poses the wrapper.
    private static func needsWrapper(_ node: MobileViewNode) -> Bool {
        node.kind != "overlay" && (node.style != nil || node.gestures != nil || !(node.animation?.sequence?.isEmpty ?? true))
    }

    private static func canPatchInPlace(_ prev: MobileViewNode, _ next: MobileViewNode) -> Bool {
        if prev.kind != next.kind || prev.id != next.id { return false }
        if prev.axis != next.axis || prev.spacing != next.spacing ||
            prev.align != next.align || prev.justify != next.justify ||
            prev.icon != next.icon || prev.componentId != next.componentId {
            return false
        }
        if prev.multiline != next.multiline || prev.pickerStyle != next.pickerStyle ||
            prev.overlayStyle != next.overlayStyle {
            return false
        }
        if needsWrapper(prev) != needsWrapper(next) { return false }
        let prevSafe = prev.style?.safeArea == true
        let nextSafe = next.style?.safeArea == true
        if prevSafe != nextSafe { return false }
        let prevSideways = abs(sin((prev.style?.rotationDeg ?? 0) * .pi / 180.0)) > 0.5
        let nextSideways = abs(sin((next.style?.rotationDeg ?? 0) * .pi / 180.0)) > 0.5
        if prevSideways != nextSideways { return false }
        let prevBoxMulti = (prev.kind == "box" || prev.kind == "") && (prev.children?.count ?? 0) > 1
        let nextBoxMulti = (next.kind == "box" || next.kind == "") && (next.children?.count ?? 0) > 1
        if prevBoxMulti != nextBoxMulti { return false }
        let prevScrollMaxH = prev.kind == "scroll" && (prev.style?.maxHeight ?? 0) > 0
        let nextScrollMaxH = next.kind == "scroll" && (next.style?.maxHeight ?? 0) > 0
        if prevScrollMaxH != nextScrollMaxH { return false }
        return true
    }

    private func registerMounted(_ m: MountedNode, componentsChanged: Bool) {
        let node = m.node
        if let id = node.id, !id.isEmpty {
            mountedByID[id] = m
            if let sv = m.innerView as? UIScrollView {
                scrollViewsByID[id] = sv
            }
            if let anim = node.animation,
               anim.kind == "spring" || anim.kind == "ease-out" || anim.kind == "fade-out" {
                seenOneShotAnimIDs.insert(id)
            }
        }
        if node.kind == "slot", let compID = node.componentId, !compID.isEmpty {
            mountedSlotIDs.insert(compID)
            if componentsChanged, let host = slotHostsByID[compID] {
                if let comp = currentComponents[compID] {
                    host.activate([comp])
                } else {
                    host.reconcile([])
                }
            }
        }
        if let wrapper = m.rootView as? MobileInteractiveNodeView {
            accessibleWrappers.append(m)
            if node.gestures?.onTap != nil || node.gestures?.onHold != nil || node.gestures?.onMultiTap != nil {
                interactiveHoldViews.append(wrapper)
            }
            if let drop = node.gestures?.dropTarget, let hl = m.dropHighlight, let banner = m.dropBanner {
                dropZones.append((id: node.id ?? ObjectIdentifier(wrapper).debugDescription, view: wrapper, zone: drop,
                                  highlightView: hl, bannerLabel: banner, disabled: node.disabled == true))
            }
        }
        if node.gestures?.motion != nil {
            motionNodes.append(m)
        }
        if node.gestures?.draggable != nil {
            draggableNodes.append(m)
        }
        if let layer = m.overlay {
            mountedOverlays.append(layer)
        }
    }

    private func registerSubtree(_ m: MountedNode, componentsChanged: Bool) {
        registerMounted(m, componentsChanged: componentsChanged)
        for child in m.children {
            registerSubtree(child, componentsChanged: componentsChanged)
        }
    }

    private func reconcileNode(existing: MountedNode?, next: MobileViewNode, componentsChanged: Bool) -> MountedNode {
        if let existing, existing.node == next {
            registerSubtree(existing, componentsChanged: componentsChanged)
            return existing
        }
        if let existing, Self.canPatchInPlace(existing.node, next) {
            let prev = existing.node
            existing.node = next
            updateLeafInPlace(existing, prev: prev, next: next, componentsChanged: componentsChanged)
            if let wrapper = existing.rootView as? MobileInteractiveNodeView {
                updateWrapperInPlace(existing, wrapper: wrapper, prev: prev, next: next)
            }
            if prev.accessibilityLabel != next.accessibilityLabel ||
                prev.accessibilityHint != next.accessibilityHint ||
                prev.accessibilityId != next.accessibilityId ||
                prev.text != next.text || prev.label != next.label {
                applyAccessibility(existing.rootView, inner: existing.innerView, node: next)
            }
            if prev.animation != next.animation, let anim = next.animation, anim.sequence?.isEmpty ?? true {
                applyAnimation(anim, to: existing.rootView, nodeID: next.id)
            }
            registerMounted(existing, componentsChanged: false)
            return existing
        }
        return buildMountedNode(next)
    }

    private func buildMountedNode(_ node: MobileViewNode) -> MountedNode {
        let inner: UIView
        var stackHost: UIStackView?
        var zStackHost: UIView?
        var dividerHeight: NSLayoutConstraint?
        var children: [MountedNode] = []
        var buttonAction: (() -> Void)?
        var switchAction: ((Bool) -> Void)?
        var overlayLayer: MobileViewOverlayLayer?

        switch node.kind {
        case "vstack":
            let (stack, kids) = buildStackMounted(node, axis: .vertical)
            inner = stack; stackHost = stack; children = kids
        case "hstack":
            let (stack, kids) = buildStackMounted(node, axis: .horizontal)
            inner = stack; stackHost = stack; children = kids
        case "zstack":
            let (container, kids) = buildZStackMounted(node)
            inner = container; zStackHost = container; children = kids
        case "scroll":
            let (scroll, stack, kids) = buildScrollMounted(node)
            inner = scroll; stackHost = stack; children = kids
        case "spacer":
            let spacer = UIView()
            spacer.backgroundColor = .clear
            spacer.isUserInteractionEnabled = false
            spacer.setContentHuggingPriority(UILayoutPriority(1), for: .horizontal)
            spacer.setContentHuggingPriority(UILayoutPriority(1), for: .vertical)
            spacer.setContentCompressionResistancePriority(UILayoutPriority(1), for: .horizontal)
            spacer.setContentCompressionResistancePriority(UILayoutPriority(1), for: .vertical)
            inner = spacer
        case "text":
            inner = buildText(node)
        case "button":
            let (btn, act) = buildButtonMounted(node)
            inner = btn; buttonAction = act
        case "badge":
            inner = buildBadge(node)
        case "switch":
            let (row, act) = buildSwitchMounted(node)
            inner = row; switchAction = act
        case "divider":
            let div = UIView()
            div.backgroundColor = Self.color(hex: node.tintHex ?? "#FFFFFF24")
            let h = div.heightAnchor.constraint(equalToConstant: max(0.5, CGFloat(node.thickness ?? 1.0)))
            h.isActive = true
            dividerHeight = h
            inner = div
        case "vector":
            inner = buildVector(node)
        case "slot":
            inner = buildSlot(node)
        case "image":
            inner = MobileViewImageView()
        case "text-input":
            inner = MobileViewTextInput(multiline: node.multiline == true)
        case "slider":
            inner = MobileViewSlider()
        case "picker":
            inner = MobileViewPicker(menu: node.pickerStyle == "menu")
        case "grid":
            let grid = MobileViewGridView()
            grid.configure(node)
            for child in node.children ?? [] {
                children.append(buildMountedNode(child))
            }
            grid.setItems(children.map(\.rootView))
            inner = grid
        case "overlay":
            let (layer, stack, kids) = buildOverlayMounted(node)
            inner = layer.anchor; stackHost = stack; children = kids
            overlayLayer = layer
        default: // "box"
            let (container, stack, zHost, kids) = buildBoxMounted(node)
            inner = container; stackHost = stack; zStackHost = zHost; children = kids
        }

        let rootView: UIView = Self.needsWrapper(node) ? MobileInteractiveNodeView() : inner
        let mounted = MountedNode(node: node, rootView: rootView, innerView: inner)
        mounted.stackHost = stackHost
        mounted.zStackHost = zStackHost
        mounted.children = children
        mounted.dividerHeight = dividerHeight
        mounted.buttonAction = buttonAction
        mounted.switchAction = switchAction
        mounted.overlay = overlayLayer
        wireControl(mounted)

        if let btn = inner as? UIButton {
            btn.addAction(UIAction { [weak self, weak mounted] _ in
                if self?.isDragActiveOrCoolingDown == true { return }
                self?.actionAnchorView = mounted?.rootView
                mounted?.buttonAction?()
            }, for: .primaryActionTriggered)
        } else if node.kind == "switch", let row = inner as? UIStackView,
                  let toggle = row.arrangedSubviews.last as? UISwitch {
            toggle.addAction(UIAction { [weak self, weak mounted] action in
                guard let sw = action.sender as? UISwitch else { return }
                self?.actionAnchorView = mounted?.rootView
                mounted?.switchAction?(sw.isOn)
            }, for: .valueChanged)
        }
        if let stack = stackHost, node.kind == "vstack" || node.kind == "hstack" {
            updateFlexConstraints(mounted, stack: stack, axis: node.kind == "vstack" ? .vertical : .horizontal)
        }
        if let wrapper = rootView as? MobileInteractiveNodeView {
            setupWrapper(mounted, wrapper: wrapper, inner: inner, node: node)
        }
        configureControl(mounted, prev: nil)
        applyAccessibility(rootView, inner: inner, node: node)
        if let anim = node.animation, anim.sequence?.isEmpty ?? true {
            applyAnimation(anim, to: rootView, nodeID: node.id)
        }
        registerMounted(mounted, componentsChanged: false)
        return mounted
    }

    private func updateLeafInPlace(_ m: MountedNode, prev: MobileViewNode, next: MobileViewNode, componentsChanged: Bool) {
        switch next.kind {
        case "vstack", "hstack":
            if let stack = m.stackHost {
                stack.isMultipleTouchEnabled = next.style?.multiTouch == true
                reconcileStackChildren(m, stack: stack, nextChildren: next.children ?? [], componentsChanged: componentsChanged)
                updateFlexConstraints(m, stack: stack, axis: next.kind == "vstack" ? .vertical : .horizontal)
            }
        case "scroll":
            if let sv = m.innerView as? UIScrollView, let stack = m.stackHost {
                let showInd = next.style?.showsIndicator == true
                sv.showsVerticalScrollIndicator = showInd && next.axis != "horizontal"
                sv.showsHorizontalScrollIndicator = showInd && next.axis == "horizontal"
                reconcileStackChildren(m, stack: stack, nextChildren: next.children ?? [], componentsChanged: componentsChanged)
            }
        case "zstack":
            if let container = m.zStackHost {
                container.isMultipleTouchEnabled = next.style?.multiTouch == true
                reconcileZStackChildren(m, container: container, align: next.align, nextChildren: next.children ?? [], componentsChanged: componentsChanged)
            }
        case "text":
            if let lbl = m.innerView as? UILabel {
                if prev.text != next.text { lbl.text = next.text ?? "" }
                if prev.maxLines != next.maxLines { lbl.numberOfLines = next.maxLines ?? 0 }
                if prev.typography != next.typography { applyTypography(next.typography, to: lbl) }
            }
        case "badge":
            if let lbl = m.innerView as? UILabel {
                if prev.label != next.label { lbl.text = next.label ?? "" }
                if prev.typography != next.typography {
                    applyTypography(next.typography ?? MobileViewTextStyle(size: 11, weight: "heavy", colorHex: "#F8FAFC", align: "center", tabular: true, monospace: false, adjustsToFit: false, shadow: nil), to: lbl)
                }
            }
        case "button":
            if let btn = m.innerView as? UIButton {
                if prev.label != next.label { btn.setTitle(next.label ?? "", for: .normal) }
                if prev.disabled != next.disabled { btn.isEnabled = next.disabled != true }
                if prev.typography != next.typography {
                    if let lbl = btn.titleLabel { applyTypography(next.typography, to: lbl) }
                    if let hex = next.typography?.colorHex { btn.setTitleColor(Self.color(hex: hex), for: .normal) }
                }
                m.buttonAction = makeButtonAction(next)
            }
        case "switch":
            if let row = m.innerView as? UIStackView,
               let lbl = row.arrangedSubviews.first as? UILabel,
               let toggle = row.arrangedSubviews.last as? UISwitch {
                if prev.label != next.label { lbl.text = next.label ?? "" }
                if prev.typography != next.typography { applyTypography(next.typography, to: lbl) }
                if prev.checked != next.checked && toggle.isOn != (next.checked == true) {
                    toggle.setOn(next.checked == true, animated: true)
                }
                if prev.disabled != next.disabled { toggle.isEnabled = next.disabled != true }
                if prev.tintHex != next.tintHex, let hex = next.tintHex { toggle.onTintColor = Self.color(hex: hex) }
                toggle.accessibilityLabel = next.accessibilityLabel ?? lbl.text
                toggle.accessibilityHint = next.accessibilityHint
                m.switchAction = makeSwitchAction(next)
            }
        case "divider":
            if prev.tintHex != next.tintHex {
                m.innerView.backgroundColor = Self.color(hex: next.tintHex ?? "#FFFFFF24")
            }
            if prev.thickness != next.thickness {
                m.dividerHeight?.constant = max(0.5, CGFloat(next.thickness ?? 1.0))
            }
        case "vector":
            if let vec = m.innerView as? MobileVectorIconView,
               (prev.pathData != next.pathData || prev.tintHex != next.tintHex || prev.thickness != next.thickness) {
                vec.update(pathData: next.pathData ?? "", color: Self.color(hex: next.tintHex ?? "#F8FAFC"), strokeWidth: CGFloat(next.thickness ?? 0))
            }
        case "slot":
            if let compID = next.componentId, !compID.isEmpty, let host = slotHostsByID[compID] {
                mountedSlotIDs.insert(compID)
                if componentsChanged {
                    if let comp = currentComponents[compID] { host.activate([comp]) } else { host.reconcile([]) }
                }
            }
        case "spacer":
            break
        case "image", "text-input", "slider", "picker":
            configureControl(m, prev: prev)
        case "grid":
            if let grid = m.innerView as? MobileViewGridView {
                grid.configure(next)
                reconcileGridChildren(m, grid: grid, nextChildren: next.children ?? [], componentsChanged: componentsChanged)
            }
        case "overlay":
            if let stack = m.stackHost {
                reconcileStackChildren(m, stack: stack, nextChildren: next.children ?? [], componentsChanged: componentsChanged)
            }
            configureControl(m, prev: prev)
        default: // "box"
            if let stack = m.stackHost {
                reconcileStackChildren(m, stack: stack, nextChildren: next.children ?? [], componentsChanged: componentsChanged)
            } else if let container = m.zStackHost {
                reconcileZStackChildren(m, container: container, align: "fill", nextChildren: next.children ?? [], componentsChanged: componentsChanged)
            }
        }
    }

    // MARK: - Images, text inputs, sliders, pickers, grids and overlays

    /// Connects a control's callbacks once. Each reads the mounted node when
    /// it fires, so an in-place update changes the action without rewiring.
    private func wireControl(_ m: MountedNode) {
        switch m.innerView {
        case let input as MobileViewTextInput:
            input.onSubmit = { [weak self, weak m, weak input] text in
                guard let self, let node = m?.node else { return }
                let sent = input.map { DispatchedTextInput($0, text: text) }
                self.dispatchingTextInput = sent
                defer { self.dispatchingTextInput = nil }
                if !self.sendValue(node.action, node: node, value: text, anchor: m?.rootView) { sent?.reject() }
            }
            input.onChange = { [weak self, weak m, weak input] text in
                guard let self, let node = m?.node else { return }
                let sent = input.map { DispatchedTextInput($0, text: text) }
                self.dispatchingTextInput = sent
                defer { self.dispatchingTextInput = nil }
                if !self.sendValue(node.changeAction, node: node, value: text, anchor: m?.rootView) { sent?.reject() }
            }
        case let slider as MobileViewSlider:
            slider.onCommit = { [weak self, weak m] value in
                guard let self, let node = m?.node, node.disabled != true else { return }
                self.runLocal(node.localMutation, control: MobileLocalValue(type: "number", number: value))
                self.sendValue(node.action, node: node, value: mobileViewNumber(value), anchor: m?.rootView)
            }
        case let picker as MobileViewPicker:
            picker.onPick = { [weak self, weak m] value in
                guard let self, let node = m?.node, node.disabled != true else { return }
                self.runLocal(node.localMutation, control: MobileLocalValue(type: "string", string: value))
                self.sendValue(node.action, node: node, value: value, anchor: m?.rootView)
            }
        default:
            break
        }
        if let layer = m.overlay {
            layer.reducesMotion = { [weak self] in self?.reducesMotion() ?? false }
            layer.onDismiss = { [weak self, weak m] in
                guard let self, self.active, let node = m?.node else { return false }
                let action = node.dismissAction ?? ""
                guard !action.isEmpty || node.dismissLocalMutation != nil else { return false }
                self.runLocal(node.dismissLocalMutation)
                if !action.isEmpty {
                    self.actionAnchorView = nil
                    self.onAction?(action, node.values ?? [:])
                }
                return true
            }
        }
    }

    /// Sends a control's action with its value merged into the node's values.
    @discardableResult
    private func sendValue(_ action: String?, node: MobileViewNode, value: String, anchor: UIView? = nil) -> Bool {
        guard active, let action, !action.isEmpty, node.disabled != true, let onAction else { return false }
        var values = node.values ?? [:]
        values["value"] = value
        actionAnchorView = anchor
        onAction(action, values)
        return true
    }

    func applyTheme(_ theme: MobileScreenTheme?) {
        applyTheme(theme, localization: currentLocalization)
    }

    func applyTheme(_ theme: MobileScreenTheme?, localization: MobileScreenLocalization?) {
        currentTheme = theme
        currentLocalization = localization
        let chrome = MobileFormChrome(theme: theme, localization: currentLocalization)
        let loc = currentLocalization ?? MobileScreenLocalization()
        func walk(_ mounted: MountedNode?) {
            guard let mounted else { return }
            if let input = mounted.innerView as? MobileViewTextInput {
                input.applyChrome(chrome)
            }
            if let overlay = mounted.overlay {
                overlay.applyLocalization(loc)
            }
            for child in mounted.children { walk(child) }
        }
        walk(rootMounted)
    }

    /// Shows a control's node: on mount (prev is nil) and after each in-place update.
    private func configureControl(_ m: MountedNode, prev: MobileViewNode?) {
        let node = m.node
        let label = Self.spokenName(node.accessibilityLabel) ?? Self.spokenName(node.label)
        let identifier = node.accessibilityId ?? node.id
        switch m.innerView {
        case let image as MobileViewImageView:
            image.update(node)
            image.accessibilityIdentifier = identifier
        case let input as MobileViewTextInput:
            input.applyChrome(MobileFormChrome(theme: currentTheme, localization: currentLocalization))
            input.configure(node, label: label)
            // An unchanged value leaves the text and caret alone.
            if prev == nil || prev?.value != node.value { input.setValue(node.value ?? "") }
            (input.field ?? input.area)?.accessibilityIdentifier = identifier
        case let slider as MobileViewSlider:
            slider.configure(node, label: label)
            slider.accessibilityIdentifier = identifier
        case let picker as MobileViewPicker:
            picker.configure(node, label: label)
            (picker.segments ?? picker.menuButton)?.accessibilityIdentifier = identifier
        default:
            break
        }
        if let layer = m.overlay {
            layer.applyLocalization(currentLocalization ?? MobileScreenLocalization())
            layer.configure(node)
            if prev == nil || prev?.style != node.style { layer.applyPanelStyle(node.style) }
        }
    }

    private func buildOverlayMounted(_ node: MobileViewNode) -> (MobileViewOverlayLayer, UIStackView, [MountedNode]) {
        let layer = MobileViewOverlayLayer(style: node.overlayStyle ?? "")
        let stack = layer.stack
        stack.spacing = CGFloat(node.spacing ?? 0)
        stack.alignment = stackAlignment(node.align)
        var kids: [MountedNode] = []
        for child in node.children ?? [] {
            let m = buildMountedNode(child)
            stack.addArrangedSubview(m.rootView)
            kids.append(m)
        }
        return (layer, stack, kids)
    }

    private func reconcileGridChildren(_ m: MountedNode, grid: MobileViewGridView, nextChildren: [MobileViewNode], componentsChanged: Bool) {
        let nextMounted = matchChildren(existing: m.children, next: nextChildren, componentsChanged: componentsChanged)
        grid.setItems(nextMounted.map(\.rootView))
        m.children = nextMounted
    }

    /// Mounts each overlay's layer above the root view in tree order, so a
    /// later overlay covers an earlier one, and removes layers whose overlay
    /// left the tree.
    private func syncOverlayLayers() {
        let keep = Set(mountedOverlays.map { ObjectIdentifier($0) })
        for layer in overlayLayers where !keep.contains(ObjectIdentifier(layer)) {
            layer.tearDown()
        }
        var newlyMounted = Set<ObjectIdentifier>()
        for layer in mountedOverlays {
            if layer.superview !== self {
                newlyMounted.insert(ObjectIdentifier(layer))
                layer.translatesAutoresizingMaskIntoConstraints = false
                insertSubview(layer, belowSubview: dragPuck)
                NSLayoutConstraint.activate([
                    layer.topAnchor.constraint(equalTo: topAnchor),
                    layer.leadingAnchor.constraint(equalTo: leadingAnchor),
                    layer.trailingAnchor.constraint(equalTo: trailingAnchor),
                    layer.bottomAnchor.constraint(equalTo: bottomAnchor),
                ])
            } else {
                insertSubview(layer, belowSubview: dragPuck)
            }
        }
        overlayLayers = mountedOverlays
        if let rootMounted {
            syncOverlayVisibility(rootMounted, ancestorsOpen: true, newlyMounted: newlyMounted)
        }
    }

    /// Applies each overlay's effective open state in tree order so closing an
    /// ancestor overlay hides detached descendant overlay layers as well.
    private func syncOverlayVisibility(_ m: MountedNode, ancestorsOpen: Bool, newlyMounted: Set<ObjectIdentifier>) {
        var nextAncestorsOpen = ancestorsOpen
        if let layer = m.overlay {
            let effectiveOpen = ancestorsOpen && !holdsOverlays && (m.node.open == true)
            layer.setOpen(effectiveOpen, animated: !newlyMounted.contains(ObjectIdentifier(layer)))
            nextAncestorsOpen = effectiveOpen
        }
        for child in m.children {
            syncOverlayVisibility(child, ancestorsOpen: nextAncestorsOpen, newlyMounted: newlyMounted)
        }
    }

    private func matchChildren(existing: [MountedNode], next: [MobileViewNode], componentsChanged: Bool) -> [MountedNode] {
        // Keyed nodes match by ID. Unkeyed nodes of a tree with local state
        // match by their source key, their place among Go's unkeyed
        // siblings, so a node a local binding hides leaves its place empty
        // and the next sibling keeps its own view (and focus) instead of
        // taking over the hidden one's, and a keyed sibling Go adds or
        // removes moves no unkeyed view. A view mounted from a plain tree has
        // no source key: the first tree with local state adopts it by index.
        // Other unkeyed nodes match by index.
        var keyedPool: [String: MountedNode] = [:]
        var sourcePool: [String: MountedNode] = [:]
        for item in existing {
            if let k = item.key, !k.isEmpty {
                keyedPool[k] = item
            } else if let s = item.sourceKey, !s.isEmpty {
                sourcePool[s] = item
            }
        }
        var used = Set<ObjectIdentifier>()
        var result: [MountedNode] = []
        result.reserveCapacity(next.count)
        for (idx, childNode) in next.enumerated() {
            var candidate: MountedNode?
            if let k = childNode.id, !k.isEmpty, let matched = keyedPool[k], !used.contains(ObjectIdentifier(matched)) {
                candidate = matched
            } else if (childNode.id ?? "").isEmpty, let s = childNode.localSourceKey, !s.isEmpty {
                if let matched = sourcePool[s], !used.contains(ObjectIdentifier(matched)) {
                    candidate = matched
                } else if idx < existing.count {
                    let pos = existing[idx]
                    if (pos.key ?? "").isEmpty && (pos.sourceKey ?? "").isEmpty && !used.contains(ObjectIdentifier(pos)) {
                        candidate = pos
                    }
                }
            } else if idx < existing.count {
                let pos = existing[idx]
                if (pos.key == nil || pos.key?.isEmpty == true) && !used.contains(ObjectIdentifier(pos)) {
                    candidate = pos
                }
            }
            let mounted = reconcileNode(existing: candidate, next: childNode, componentsChanged: componentsChanged)
            if let candidate, mounted === candidate {
                used.insert(ObjectIdentifier(candidate))
            }
            result.append(mounted)
        }
        for old in existing where !used.contains(ObjectIdentifier(old)) {
            old.rootView.removeFromSuperview()
        }
        return result
    }

    private func reconcileStackChildren(_ m: MountedNode, stack: UIStackView, nextChildren: [MobileViewNode], componentsChanged: Bool) {
        let nextMounted = matchChildren(existing: m.children, next: nextChildren, componentsChanged: componentsChanged)
        let keepSet = Set(nextMounted.map { ObjectIdentifier($0.rootView) })
        var arranged: [UIView] = []
        arranged.reserveCapacity(nextMounted.count)
        for v in stack.arrangedSubviews {
            if keepSet.contains(ObjectIdentifier(v)) {
                arranged.append(v)
            } else {
                stack.removeArrangedSubview(v)
                v.removeFromSuperview()
            }
        }
        for (idx, child) in nextMounted.enumerated() {
            let v = child.rootView
            if idx < arranged.count && arranged[idx] === v {
                continue
            }
            if let existingIdx = arranged.firstIndex(where: { $0 === v }) {
                arranged.remove(at: existingIdx)
            }
            let target = min(idx, arranged.count)
            stack.insertArrangedSubview(v, at: target)
            arranged.insert(v, at: target)
        }
        m.children = nextMounted
    }

    private func reconcileZStackChildren(_ m: MountedNode, container: UIView, align: String?, nextChildren: [MobileViewNode], componentsChanged: Bool) {
        let prevSet = Set(m.children.map { ObjectIdentifier($0.rootView) })
        let nextMounted = matchChildren(existing: m.children, next: nextChildren, componentsChanged: componentsChanged)
        for (idx, child) in nextMounted.enumerated() {
            let v = child.rootView
            let isNew = !prevSet.contains(ObjectIdentifier(v)) || v.superview !== container
            if isNew {
                v.translatesAutoresizingMaskIntoConstraints = false
                container.insertSubview(v, at: min(idx, container.subviews.count))
                applyZStackConstraints(v, in: container, align: align)
            } else if idx < container.subviews.count && container.subviews[idx] !== v {
                container.insertSubview(v, at: min(idx, container.subviews.count - 1))
            }
        }
        m.children = nextMounted
    }

    private func updateFlexConstraints(_ m: MountedNode, stack: UIStackView, axis: NSLayoutConstraint.Axis) {
        var flexViews: [(UIView, CGFloat)] = []
        if stack.distribution != .fillEqually {
            for child in m.children {
                if let flex = child.node.style?.flex, flex > 0 {
                    flexViews.append((child.rootView, CGFloat(flex)))
                }
            }
        }
        if flexViews.count <= 1 {
            if !m.flexConstraints.isEmpty {
                NSLayoutConstraint.deactivate(m.flexConstraints)
                m.flexConstraints.removeAll()
            }
            m.flexSignature.removeAll()
            m.flexAxis = nil
            return
        }
        let first = flexViews[0]
        var nextSig: [FlexEntry] = []
        nextSig.reserveCapacity(flexViews.count)
        nextSig.append(FlexEntry(viewID: ObjectIdentifier(first.0), ratio: 1))
        for next in flexViews.dropFirst() {
            nextSig.append(FlexEntry(viewID: ObjectIdentifier(next.0), ratio: next.1 / first.1))
        }
        // UIKit drops a constraint when a dragged card leaves the stack, also when a refused drop puts it back.
        if m.flexAxis == axis && m.flexSignature == nextSig && m.flexConstraints.allSatisfy({ $0.isActive }) {
            return
        }
        if !m.flexConstraints.isEmpty {
            NSLayoutConstraint.deactivate(m.flexConstraints)
            m.flexConstraints.removeAll()
        }
        for next in flexViews.dropFirst() {
            let ratio = next.1 / first.1
            let c = (axis == .vertical)
                ? next.0.heightAnchor.constraint(equalTo: first.0.heightAnchor, multiplier: ratio)
                : next.0.widthAnchor.constraint(equalTo: first.0.widthAnchor, multiplier: ratio)
            m.flexConstraints.append(c)
        }
        m.flexSignature = nextSig
        m.flexAxis = axis
        NSLayoutConstraint.activate(m.flexConstraints)
    }

    private func buildStackMounted(_ node: MobileViewNode, axis: NSLayoutConstraint.Axis) -> (UIStackView, [MountedNode]) {
        let stack = UIStackView()
        stack.axis = axis
        stack.spacing = CGFloat(node.spacing ?? 0)
        stack.alignment = stackAlignment(node.align)
        stack.distribution = stackDistribution(node.justify)
        stack.isMultipleTouchEnabled = node.style?.multiTouch == true
        var kids: [MountedNode] = []
        for child in node.children ?? [] {
            let m = buildMountedNode(child)
            stack.addArrangedSubview(m.rootView)
            kids.append(m)
        }
        return (stack, kids)
    }

    private func applyZStackConstraints(_ childView: UIView, in container: UIView, align: String?) {
        switch align ?? "fill" {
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

    private func buildZStackMounted(_ node: MobileViewNode) -> (UIView, [MountedNode]) {
        let container = MobilePassthroughView()
        container.backgroundColor = .clear
        container.isMultipleTouchEnabled = node.style?.multiTouch == true
        var kids: [MountedNode] = []
        for child in node.children ?? [] {
            let m = buildMountedNode(child)
            m.rootView.translatesAutoresizingMaskIntoConstraints = false
            container.addSubview(m.rootView)
            applyZStackConstraints(m.rootView, in: container, align: node.align)
            kids.append(m)
        }
        return (container, kids)
    }

    private func buildScrollMounted(_ node: MobileViewNode) -> (UIScrollView, UIStackView, [MountedNode]) {
        let scroll = MobileScrollView()
        scroll.keyboardDismissMode = .onDrag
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
        var kids: [MountedNode] = []
        for child in node.children ?? [] {
            let m = buildMountedNode(child)
            stack.addArrangedSubview(m.rootView)
            kids.append(m)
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
        if !isHorizontal, let mh = node.style?.maxHeight, mh > 0 {
            // Stay below UILabel's vertical compression resistance (.defaultHigh = 750)
            // so overflowing content scrolls instead of compressing child labels, and
            // below an overlay panel's own height (749) so a list inside a full sheet
            // shrinks before the panel scrolls. Well above .defaultLow (250), so short
            // content still shrinks tightly.
            let hug = scroll.heightAnchor.constraint(equalTo: stack.heightAnchor)
            hug.priority = UILayoutPriority(UILayoutPriority.defaultHigh.rawValue - 2)
            constraints.append(hug)
        }
        NSLayoutConstraint.activate(constraints)
        return (scroll, stack, kids)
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

    private func buildBoxMounted(_ node: MobileViewNode) -> (UIView, UIStackView?, UIView?, [MountedNode]) {
        let container = MobilePassthroughView()
        container.backgroundColor = .clear
        container.isMultipleTouchEnabled = node.style?.multiTouch == true
        let children = node.children ?? []
        if children.count == 1 {
            let m = buildMountedNode(children[0])
            m.rootView.translatesAutoresizingMaskIntoConstraints = false
            container.addSubview(m.rootView)
            applyZStackConstraints(m.rootView, in: container, align: "fill")
            return (container, nil, container, [m])
        } else if children.count > 1 {
            let stack = UIStackView()
            stack.axis = .vertical
            stack.spacing = CGFloat(node.spacing ?? 6)
            stack.alignment = stackAlignment(node.align)
            stack.translatesAutoresizingMaskIntoConstraints = false
            container.addSubview(stack)
            var kids: [MountedNode] = []
            for c in children {
                let m = buildMountedNode(c)
                stack.addArrangedSubview(m.rootView)
                kids.append(m)
            }
            NSLayoutConstraint.activate([
                stack.topAnchor.constraint(equalTo: container.topAnchor),
                stack.leadingAnchor.constraint(equalTo: container.leadingAnchor),
                stack.trailingAnchor.constraint(equalTo: container.trailingAnchor),
                stack.bottomAnchor.constraint(equalTo: container.bottomAnchor),
            ])
            return (container, stack, nil, kids)
        }
        return (container, nil, container, [])
    }

    private func buildText(_ node: MobileViewNode) -> UIView {
        let lbl = UILabel()
        lbl.text = node.text ?? ""
        lbl.numberOfLines = node.maxLines ?? 0
        applyTypography(node.typography, to: lbl)
        return lbl
    }

    private func makeButtonAction(_ node: MobileViewNode) -> () -> Void {
        return { [weak self] in
            guard let self else { return }
            self.endEditing(true)
            if let haptic = node.gestures?.onTap?.haptic {
                Self.fireHaptic(haptic)
            }
            if let dest = node.destination, !dest.isEmpty {
                self.onDestination?(dest)
                return
            }
            // The local change shows first; the action follows.
            self.runLocal(node.localMutation)
            if let act = node.action, !act.isEmpty {
                self.onAction?(act, node.values ?? [:])
            }
        }
    }

    private func buildButtonMounted(_ node: MobileViewNode) -> (UIButton, () -> Void) {
        let btn = MobilePaddedButton(type: .system)
        btn.padding = node.style?.padding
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
        return (btn, makeButtonAction(node))
    }

    private func buildBadge(_ node: MobileViewNode) -> UIView {
        let lbl = UILabel()
        lbl.text = node.label ?? ""
        lbl.textAlignment = .center
        applyTypography(node.typography ?? MobileViewTextStyle(size: 11, weight: "heavy", colorHex: "#F8FAFC", align: "center", tabular: true, monospace: false, adjustsToFit: false, shadow: nil), to: lbl)
        return lbl
    }

    private func makeSwitchAction(_ node: MobileViewNode) -> (Bool) -> Void {
        return { [weak self] isOn in
            guard let self else { return }
            self.runLocal(node.localMutation, control: MobileLocalValue(type: "bool", bool: isOn))
            guard let act = node.action, !act.isEmpty else { return }
            var vals = node.values ?? [:]
            vals["checked"] = isOn ? "true" : "false"
            self.onAction?(act, vals)
        }
    }

    private func buildSwitchMounted(_ node: MobileViewNode) -> (UIStackView, (Bool) -> Void) {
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
        lbl.accessibilityElementsHidden = true // the switch carries this label
        toggle.isOn = node.checked == true
        toggle.isEnabled = node.disabled != true
        if let hex = node.tintHex {
            toggle.onTintColor = Self.color(hex: hex)
        }
        row.addArrangedSubview(lbl)
        row.addArrangedSubview(toggle)
        return (row, makeSwitchAction(node))
    }

    var mountedComponentHosts: [MobileComponentViews] {
        mountedSlotIDs.sorted().compactMap { slotHostsByID[$0] }.filter(\.hasMountedComponents)
    }

    private func buildSlot(_ node: MobileViewNode) -> UIView {
        guard let compID = node.componentId, !compID.isEmpty else {
            return UIView()
        }
        let host: MobileComponentViews
        if let existing = slotHostsByID[compID] {
            host = existing
            host.removeFromSuperview()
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

    // MARK: - Styling, Transforms, Gestures & 120Hz Motion

    private func setupWrapper(_ m: MountedNode, wrapper: MobileInteractiveNodeView, inner: UIView, node: MobileViewNode) {
        let style = node.style
        let nodeKey = node.id ?? ObjectIdentifier(wrapper).debugDescription
        wrapper.isMultipleTouchEnabled = style?.multiTouch == true
        wrapper.contentHolder.isMultipleTouchEnabled = style?.multiTouch == true
        wrapper.shouldIgnoreTap = { [weak self] in self?.isNodeCoolingDown(nodeKey) == true }
        wrapper.translatesAutoresizingMaskIntoConstraints = false

        inner.translatesAutoresizingMaskIntoConstraints = false
        wrapper.contentHolder.addSubview(inner)
        let pad = style?.padding
        if style?.safeArea == true {
            let guide = wrapper.contentHolder.safeAreaLayoutGuide
            m.paddingConstraints = [
                inner.topAnchor.constraint(equalTo: guide.topAnchor, constant: CGFloat(pad?.top ?? 0)),
                inner.leadingAnchor.constraint(equalTo: guide.leadingAnchor, constant: CGFloat(pad?.leading ?? 0)),
                inner.trailingAnchor.constraint(equalTo: guide.trailingAnchor, constant: -CGFloat(pad?.trailing ?? 0)),
                inner.bottomAnchor.constraint(equalTo: guide.bottomAnchor, constant: -CGFloat(pad?.bottom ?? 0)),
            ]
        } else {
            m.paddingConstraints = [
                inner.topAnchor.constraint(equalTo: wrapper.contentHolder.topAnchor, constant: CGFloat(pad?.top ?? 0)),
                inner.leadingAnchor.constraint(equalTo: wrapper.contentHolder.leadingAnchor, constant: CGFloat(pad?.leading ?? 0)),
                inner.trailingAnchor.constraint(equalTo: wrapper.contentHolder.trailingAnchor, constant: -CGFloat(pad?.trailing ?? 0)),
                inner.bottomAnchor.constraint(equalTo: wrapper.contentHolder.bottomAnchor, constant: -CGFloat(pad?.bottom ?? 0)),
            ]
        }
        NSLayoutConstraint.activate(m.paddingConstraints)
        if let deg = style?.rotationDeg, abs(sin(deg * .pi / 180.0)) > 0.5 {
            wrapper.enableSidewaysLayout()
        }
        applyWrapperStyle(m, wrapper: wrapper, style: style)
        applyWrapperGestures(m, wrapper: wrapper, nodeKey: nodeKey, style: style, gestures: node.gestures, isMount: true)
    }

    private func updateWrapperInPlace(_ m: MountedNode, wrapper: MobileInteractiveNodeView, prev: MobileViewNode, next: MobileViewNode) {
        let nodeKey = next.id ?? ObjectIdentifier(wrapper).debugDescription
        if prev.style != next.style {
            wrapper.isMultipleTouchEnabled = next.style?.multiTouch == true
            wrapper.contentHolder.isMultipleTouchEnabled = next.style?.multiTouch == true
            if prev.style?.padding != next.style?.padding, m.paddingConstraints.count == 4 {
                let pad = next.style?.padding
                m.paddingConstraints[0].constant = CGFloat(pad?.top ?? 0)
                m.paddingConstraints[1].constant = CGFloat(pad?.leading ?? 0)
                m.paddingConstraints[2].constant = -CGFloat(pad?.trailing ?? 0)
                m.paddingConstraints[3].constant = -CGFloat(pad?.bottom ?? 0)
                (m.innerView as? MobilePaddedButton)?.padding = pad
            }
            applyWrapperStyle(m, wrapper: wrapper, style: next.style)
        }
        if prev.gestures != next.gestures || prev.disabled != next.disabled {
            if prev.gestures?.onMultiTap != nil && next.gestures?.onMultiTap == nil {
                // Without OnMultiTap the wrapper goes back to its style's flag;
                // a draw or multi-finger swipe recognizer re-enables it below.
                wrapper.isMultipleTouchEnabled = next.style?.multiTouch == true
                wrapper.contentHolder.isMultipleTouchEnabled = next.style?.multiTouch == true
            }
            applyWrapperGestures(m, wrapper: wrapper, nodeKey: nodeKey, style: next.style, gestures: next.gestures, isMount: false)
        } else if m.drawPanRecognizer != nil || next.gestures?.onMultiTap != nil {
            // A style or child patch can reset the flags or mount new content.
            Self.enableMultiTouchSubtree(wrapper)
        }
    }

    private func applyWrapperStyle(_ m: MountedNode, wrapper: MobileInteractiveNodeView, style: MobileViewStyle?) {
        wrapper.resetStyle()
        NSLayoutConstraint.deactivate(m.sizeConstraints)
        m.sizeConstraints.removeAll()
        if let s = style {
            wrapper.applyStyle(s)
            if let w = s.width, w > 0 { m.sizeConstraints.append(wrapper.widthAnchor.constraint(equalToConstant: CGFloat(w))) }
            if let h = s.height, h > 0 { m.sizeConstraints.append(wrapper.heightAnchor.constraint(equalToConstant: CGFloat(h))) }
            if let mw = s.minWidth, mw > 0 { m.sizeConstraints.append(wrapper.widthAnchor.constraint(greaterThanOrEqualToConstant: CGFloat(mw))) }
            if let mh = s.minHeight, mh > 0 { m.sizeConstraints.append(wrapper.heightAnchor.constraint(greaterThanOrEqualToConstant: CGFloat(mh))) }
            if let xw = s.maxWidth, xw > 0 { m.sizeConstraints.append(wrapper.widthAnchor.constraint(lessThanOrEqualToConstant: CGFloat(xw))) }
            if let xh = s.maxHeight, xh > 0 { m.sizeConstraints.append(wrapper.heightAnchor.constraint(lessThanOrEqualToConstant: CGFloat(xh))) }
            if let ratio = s.aspectRatio, ratio > 0 {
                let aspect = wrapper.widthAnchor.constraint(equalTo: wrapper.heightAnchor, multiplier: CGFloat(ratio))
                aspect.priority = UILayoutPriority(999)
                m.sizeConstraints.append(aspect)
            }
            NSLayoutConstraint.activate(m.sizeConstraints)
            wrapper.sizeFractions = (s.widthFraction.map { CGFloat($0) }, s.heightFraction.map { CGFloat($0) })
            wrapper.alpha = CGFloat(s.opacity ?? 1.0)
            var contentTransform = CGAffineTransform.identity
            if let deg = s.rotationDeg, abs(deg) > 0.01 {
                contentTransform = contentTransform.rotated(by: CGFloat(deg * .pi / 180.0))
            }
            if let sc = s.scale, sc > 0 && abs(sc - 1.0) > 0.001 {
                contentTransform = contentTransform.scaledBy(x: CGFloat(sc), y: CGFloat(sc))
            }
            wrapper.contentHolder.transform = contentTransform
            let ox = CGFloat(s.offsetX ?? 0) + m.motionTX
            let oy = CGFloat(s.offsetY ?? 0) + m.motionTY
            wrapper.transform = (abs(ox) > 0.01 || abs(oy) > 0.01) ? CGAffineTransform(translationX: ox, y: oy) : .identity
        } else {
            wrapper.sizeFractions = (nil, nil)
            wrapper.alpha = 1.0
            wrapper.contentHolder.transform = .identity
            wrapper.transform = (abs(m.motionTX) > 0.01 || abs(m.motionTY) > 0.01)
                ? CGAffineTransform(translationX: m.motionTX, y: m.motionTY) : .identity
        }
        applySeqPose(m)
    }

    // MARK: - Animation sequences

    /// The pose a node's sequence holds it in now.
    private func seqPose(_ anim: MobileViewAnimation) -> MobileSeqPose {
        guard let key = anim.runKey, let run = seqRuns[key], run.ran, let steps = run.spec.sequence else { return MobileSeqPose() }
        if run.reduced { return MobileSeqPose(opacity: MobileSeq.finalPose(steps).opacity) }
        if !run.running { return MobileSeq.finalPose(steps) }
        return MobileSeq.pose(steps, at: sequenceClock() - run.start).pose
    }

    /// Draws a sequence's pose over the wrapper's style offset and opacity:
    /// scale, a turn about the vertical axis in perspective, a turn in the
    /// plane, then the offset.
    private func applySeqPose(_ m: MountedNode) {
        guard let wrapper = m.rootView as? MobileInteractiveNodeView,
              let anim = m.node.animation, !(anim.sequence?.isEmpty ?? true) else { return }
        let pose = seqPose(anim)
        let style = m.node.style
        wrapper.alpha = CGFloat((style?.opacity ?? 1) * pose.opacity)
        let ox = CGFloat(style?.offsetX ?? 0) + m.motionTX + CGFloat(pose.x)
        let oy = CGFloat(style?.offsetY ?? 0) + m.motionTY + CGFloat(pose.y)
        var t = CATransform3DMakeScale(CGFloat(pose.scale), CGFloat(pose.scale), 1)
        if abs(pose.rotY) > 0.001 {
            var perspective = CATransform3DIdentity
            perspective.m34 = -1.0 / 600
            t = CATransform3DConcat(t, CATransform3DConcat(CATransform3DMakeRotation(CGFloat(pose.rotY * .pi / 180), 0, 1, 0), perspective))
        }
        if abs(pose.rot) > 0.001 {
            t = CATransform3DConcat(t, CATransform3DMakeRotation(CGFloat(pose.rot * .pi / 180), 0, 0, 1))
        }
        wrapper.layer.transform = CATransform3DConcat(t, CATransform3DMakeTranslation(ox, oy, 0))
    }

    /// The mounted nodes that run a sequence, in tree order.
    private func sequenceNodes() -> [MountedNode] {
        var out: [MountedNode] = []
        func walk(_ m: MountedNode) {
            if let a = m.node.animation, a.runKey != nil, !(a.sequence?.isEmpty ?? true) { out.append(m) }
            m.children.forEach(walk)
        }
        if let rootMounted { walk(rootMounted) }
        return out
    }

    private func startSeq(_ run: SeqRun, at now: CFTimeInterval) {
        run.start = now
        run.running = true
        run.ran = true
        run.fired = 0
        run.run += 1
        run.reduced = reducesMotion()
    }

    /// Starts each sequence that appeared, changed or whose trigger moved,
    /// and leaves the others where they are. A sequence with a TriggerKey
    /// waits at rest for its trigger to change.
    private func syncSequences() {
        let now = sequenceClock()
        var seen = Set<String>()
        for m in sequenceNodes() {
            guard let anim = m.node.animation, let key = anim.runKey else { continue }
            seen.insert(key)
            var spec = anim
            spec.triggerValue = nil
            let trigger = anim.triggerValue ?? ""
            let waits = !(anim.triggerKey ?? "").isEmpty
            if let run = seqRuns[key] {
                if run.spec != spec {
                    run.spec = spec
                    run.trigger = trigger
                    run.running = false
                    run.ran = false
                    run.run += 1
                    if !waits { startSeq(run, at: now) }
                } else if waits && run.trigger != trigger {
                    run.trigger = trigger
                    startSeq(run, at: now)
                }
            } else {
                let run = SeqRun(spec: spec, trigger: trigger)
                seqRuns[key] = run
                if !waits { startSeq(run, at: now) }
            }
            applySeqPose(m)
        }
        for key in Array(seqRuns.keys) where !seen.contains(key) { seqRuns[key] = nil }
        updateSeqLink()
    }

    /// Moves running sequences to now and runs the completions due, in
    /// tree order: each step's OnComplete, then the animation's OnComplete
    /// and OnCompleteAction. With Reduce Motion every completion is due on
    /// the first frame after the start. Tests call it to step the clock.
    func stepSequences() {
        guard active else { return }
        let now = sequenceClock()
        var due: [(key: String, run: Int, step: Int)] = []
        for m in sequenceNodes() {
            guard let key = m.node.animation?.runKey, let run = seqRuns[key], run.running,
                  let steps = run.spec.sequence else { continue }
            let done = run.reduced ? steps.count : MobileSeq.pose(steps, at: now - run.start).done
            let events = done == steps.count ? done + 1 : done
            while run.fired < events {
                due.append((key, run.run, run.fired))
                run.fired += 1
            }
            if run.fired > steps.count { run.running = false }
            applySeqPose(m)
        }
        for d in due {
            // Each completion may change local state and mount the tree
            // again, which can restart or replace the run.
            guard active, let run = seqRuns[d.key], run.run == d.run, let steps = run.spec.sequence else { continue }
            if d.step < steps.count {
                runLocal(steps[d.step].onComplete)
                continue
            }
            runLocal(run.spec.onComplete)
            if let action = run.spec.onCompleteAction, !action.isEmpty {
                onAction?(action, run.spec.onCompleteValues ?? [:])
            }
        }
        updateSeqLink()
    }

    /// Whether a sequence still runs, for tests.
    var sequencesRunning: Bool { seqRuns.values.contains { $0.running } }

    private func updateSeqLink() {
        if active && sequencesRunning {
            if seqLink == nil {
                let link = CADisplayLink(target: MobileSeqLinkTarget(self), selector: #selector(MobileSeqLinkTarget.frame))
                link.add(to: .main, forMode: .common)
                seqLink = link
            }
        } else {
            seqLink?.invalidate()
            seqLink = nil
        }
    }

    private func stopSequences() {
        seqLink?.invalidate()
        seqLink = nil
        seqRuns.removeAll()
    }

    private func applyWrapperGestures(_ m: MountedNode, wrapper: MobileInteractiveNodeView, nodeKey: String, style: MobileViewStyle?, gestures: MobileViewGestures?, isMount: Bool) {
        if let g = gestures, g.onTap != nil || g.onHold != nil || g.onMultiTap != nil {
            if g.onMultiTap != nil {
                Self.enableMultiTouchSubtree(wrapper)
            }
            wrapper.onBeginHold = { [weak self] touch, hold in
                self?.beginHold(touch: touch, nodeID: nodeKey, hold: hold)
            }
            wrapper.onCancelHold = { [weak self] in
                self?.cancelHold(for: nodeKey) ?? false
            }
            wrapper.configureTouchActions(tap: g.onTap, hold: g.onHold, multiTap: g.onMultiTap) { [weak self, weak wrapper] action, vals, haptic, local in
                if let haptic, !haptic.isEmpty { Self.fireHaptic(haptic) }
                self?.runLocal(local)
                if !action.isEmpty {
                    self?.actionAnchorView = wrapper
                    self?.onAction?(action, vals)
                }
            }
        } else {
            wrapper.clearTouchActions()
        }

        if let oldDrag = m.dragRecognizer {
            wrapper.removeGestureRecognizer(oldDrag)
            m.dragRecognizer = nil
            wrapper.hasDragRecognizer = false
        }
        if let drag = gestures?.draggable {
            wrapper.hasDragRecognizer = true
            if let press = Self.dragHoldPressDuration(drag.holdDelayMs) {
                // A still press lifts the drag; moving past allowableMovement first fails the recognizer.
                let lp = MobileDragSourceHoldRecognizer(source: drag, target: self, action: #selector(handleDragHold(_:)))
                lp.minimumPressDuration = press
                lp.allowableMovement = Self.dragHoldAllowableMovement
                lp.cancelsTouchesInView = true
                lp.delaysTouchesBegan = false
                wrapper.addGestureRecognizer(lp)
                m.dragRecognizer = lp
            } else {
                let pan = MobileDragSourcePanRecognizer(source: drag, target: self, action: #selector(handleDragPan(_:)))
                pan.minimumNumberOfTouches = 1
                pan.maximumNumberOfTouches = drag.multiTouchRemove == true ? 2 : 1
                pan.cancelsTouchesInView = true
                pan.delaysTouchesBegan = false
                wrapper.addGestureRecognizer(pan)
                m.dragRecognizer = pan
            }
        }

        if gestures?.dropTarget != nil {
            if m.dropHighlight == nil {
                let hl = UIView()
                hl.isUserInteractionEnabled = false
                // Drop feedback is visual only; VoiceOver drops through the source's custom actions.
                hl.isAccessibilityElement = false
                hl.accessibilityElementsHidden = true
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
                banner.isAccessibilityElement = false
                banner.accessibilityElementsHidden = true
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
                m.dropHighlight = hl
                m.dropBanner = banner
            }
        } else {
            m.dropHighlight?.removeFromSuperview()
            m.dropBanner?.removeFromSuperview()
            m.dropHighlight = nil
            m.dropBanner = nil
        }

        wrapper.hasScrubRecognizer = false
        let scrubDisabled = m.node.disabled == true
        if let scrub = gestures?.onScrub {
            wrapper.hasScrubRecognizer = true
            let wantInstant = scrub.instantDrag == true
            if scrubDisabled {
                if let existing = m.scrubRecognizer, activeScrub?.recognizer === existing { cancelActiveScrub() }
                if let existingPan = m.scrubPanRecognizer, activeScrub?.recognizer === existingPan { cancelActiveScrub() }
            }
            if wantInstant {
                if let oldLP = m.scrubRecognizer {
                    if activeScrub?.recognizer === oldLP { cancelActiveScrub() }
                    wrapper.removeGestureRecognizer(oldLP)
                    m.scrubRecognizer = nil
                }
                if let existingPan = m.scrubPanRecognizer {
                    existingPan.scrub = scrub
                    existingPan.mounted = m
                    existingPan.isEnabled = !scrubDisabled
                } else {
                    let pan = MobileScrubPanRecognizer(mounted: m, scrub: scrub, target: self, action: #selector(handleScrubPan(_:)))
                    pan.minimumNumberOfTouches = 1
                    pan.maximumNumberOfTouches = 1
                    pan.cancelsTouchesInView = true
                    pan.delaysTouchesBegan = false
                    pan.isEnabled = !scrubDisabled
                    wrapper.addGestureRecognizer(pan)
                    m.scrubPanRecognizer = pan
                }
            } else {
                if let oldPan = m.scrubPanRecognizer {
                    if activeScrub?.recognizer === oldPan { cancelActiveScrub() }
                    wrapper.removeGestureRecognizer(oldPan)
                    m.scrubPanRecognizer = nil
                }
                if let existing = m.scrubRecognizer {
                    existing.scrub = scrub
                    existing.mounted = m
                    existing.isEnabled = !scrubDisabled
                    let delay = max(0.12, Double(scrub.delayMs ?? 240) / 1000.0)
                    if abs(existing.minimumPressDuration - delay) > 0.01 {
                        existing.minimumPressDuration = delay
                    }
                } else {
                    let lp = MobileScrubLongPressRecognizer(mounted: m, scrub: scrub, target: self, action: #selector(handleScrubGesture(_:)))
                    lp.minimumPressDuration = max(0.12, Double(scrub.delayMs ?? 240) / 1000.0)
                    lp.allowableMovement = 18
                    lp.cancelsTouchesInView = true
                    lp.delaysTouchesBegan = false
                    lp.isEnabled = !scrubDisabled
                    wrapper.addGestureRecognizer(lp)
                    m.scrubRecognizer = lp
                }
            }
        } else {
            if let oldScrub = m.scrubRecognizer {
                if activeScrub?.recognizer === oldScrub { cancelActiveScrub() }
                wrapper.removeGestureRecognizer(oldScrub)
                m.scrubRecognizer = nil
            }
            if let oldPan = m.scrubPanRecognizer {
                if activeScrub?.recognizer === oldPan { cancelActiveScrub() }
                wrapper.removeGestureRecognizer(oldPan)
                m.scrubPanRecognizer = nil
            }
        }

        for oldSwipe in m.swipeRecognizers {
            wrapper.removeGestureRecognizer(oldSwipe)
        }
        m.swipeRecognizers.removeAll()
        wrapper.hasSwipeRecognizer = false
        if let swipe = gestures?.onSwipe {
            wrapper.hasSwipeRecognizer = true
            let reqTouches = max(1, min(4, swipe.touches ?? 1))
            if reqTouches >= 2 {
                Self.enableMultiTouchSubtree(wrapper)
            }
            let dirs = Self.swipeDirections(for: swipe.direction)
            for dir in dirs {
                let gr = MobileSwipeGestureRecognizer(mounted: m, swipe: swipe, target: self, action: #selector(handleSwipeGesture(_:)))
                gr.direction = dir
                gr.numberOfTouchesRequired = reqTouches
                gr.cancelsTouchesInView = true
                gr.delaysTouchesBegan = false
                gr.isEnabled = m.node.disabled != true
                wrapper.addGestureRecognizer(gr)
                m.swipeRecognizers.append(gr)
            }
        }

        if let oldDrawPan = m.drawPanRecognizer {
            wrapper.removeGestureRecognizer(oldDrawPan)
            m.drawPanRecognizer = nil
        }

        if let draw = gestures?.onDraw {
            let drawDisabled = m.node.disabled == true
            let minTouches = max(1, min(5, draw.minTouches ?? 1))
            let overlay: MobileDrawOverlayView
            if let existing = m.drawOverlay {
                overlay = existing
            } else {
                overlay = MobileDrawOverlayView()
                overlay.translatesAutoresizingMaskIntoConstraints = false
                wrapper.contentHolder.addSubview(overlay)
                NSLayoutConstraint.activate([
                    overlay.topAnchor.constraint(equalTo: wrapper.contentHolder.topAnchor),
                    overlay.leadingAnchor.constraint(equalTo: wrapper.contentHolder.leadingAnchor),
                    overlay.trailingAnchor.constraint(equalTo: wrapper.contentHolder.trailingAnchor),
                    overlay.bottomAnchor.constraint(equalTo: wrapper.contentHolder.bottomAnchor),
                ])
                m.drawOverlay = overlay
            }
            wrapper.contentHolder.bringSubviewToFront(overlay)
            // A multi-finger pan draws above the content while the content receives single-finger input.
            overlay.isUserInteractionEnabled = !drawDisabled && minTouches <= 1
            overlay.configure(
                strokeColor: Self.color(hex: draw.strokeColorHex ?? "#F59E0B"),
                glowColor: Self.color(hex: draw.glowColorHex ?? draw.strokeColorHex ?? "#F59E0B"),
                lineWidth: CGFloat(draw.strokeWidth ?? 5.5),
                commitDelayMs: draw.commitDelayMs ?? 380,
                onStrokeStart: {
                    Self.fireHaptic("light")
                },
                onCommit: { [weak self, weak m] strokesJSON, cx, cy in
                    guard let self, self.active, let m, m.node.disabled != true,
                          let currentDraw = m.node.gestures?.onDraw else { return }
                    Self.fireHaptic(currentDraw.haptic ?? "medium")
                    var vals = currentDraw.values ?? [:]
                    vals["strokes"] = strokesJSON
                    vals["cx"] = "\(cx)"
                    vals["cy"] = "\(cy)"
                    self.onAction?(currentDraw.action, vals)
                }
            )
            if minTouches >= 2 && !drawDisabled {
                Self.enableMultiTouchSubtree(wrapper)
                let pan = MobileDrawPanRecognizer(target: self, action: #selector(handleDrawPan(_:)))
                pan.minimumNumberOfTouches = minTouches
                pan.maximumNumberOfTouches = 5
                pan.cancelsTouchesInView = true
                pan.delaysTouchesBegan = false
                pan.delaysTouchesEnded = false
                pan.mounted = m
                pan.shouldBegin = { [weak self, weak m] in
                    guard let self, let m else { return false }
                    return self.active && self.activeDragSource == nil && self.activeScrub == nil && m.node.disabled != true
                }
                wrapper.addGestureRecognizer(pan)
                m.drawPanRecognizer = pan
            }
            if drawDisabled {
                overlay.cancelPending()
            }
        } else if let existing = m.drawOverlay {
            existing.cancelPending()
            existing.removeFromSuperview()
            m.drawOverlay = nil
        }

        if let oldMotion = m.motionRecognizer {
            wrapper.removeGestureRecognizer(oldMotion)
            m.motionRecognizer = nil
        }
        wrapper.hasMotionRecognizer = false
        wrapper.offersMotionActions = false
        wrapper.onPressChanged = nil
        wrapper.isMotionOpen = nil
        wrapper.onCloseMotionTap = nil
        if let motion = gestures?.motion {
            wrapper.hasMotionRecognizer = true
            wrapper.offersMotionActions = motion.axis != "press" && !(motion.snapPoints ?? []).isEmpty
            if motion.axis == "x", let initID = motion.initialSnapId {
                wrapper.isMotionOpen = { [weak m] in
                    guard let m, m.node.disabled != true,
                          let snap = motion.snapPoints?.first(where: { $0.id == initID }) else { return false }
                    return abs(m.motionTX - CGFloat(snap.x ?? 0)) > 2
                }
                wrapper.onCloseMotionTap = { [weak self, weak m] in
                    guard let self, let m, m.node.disabled != true,
                          let snap = motion.snapPoints?.first(where: { $0.id == initID }) else { return false }
                    let initX = CGFloat(snap.x ?? 0)
                    guard abs(m.motionTX - initX) > 2 else { return false }
                    self.settleMotion(m, motion: motion, x: initX, y: m.motionTY, snap: snap, silent: motion.onSnap == nil)
                    return true
                }
            }
            if isMount, let initID = motion.initialSnapId,
               let snap = motion.snapPoints?.first(where: { $0.id == initID }) {
                m.motionTX = CGFloat(snap.x ?? 0)
                m.motionTY = CGFloat(snap.y ?? 0)
                applyMotionTransformAndBindings(m, motion: motion, tx: m.motionTX, ty: m.motionTY, press: 0)
            }
            if motion.axis == "press" {
                if m.node.disabled == true && m.motionPressActive {
                    m.motionPressActive = false
                    applyMotionTransformAndBindings(m, motion: motion, tx: m.motionTX, ty: m.motionTY, press: 0)
                }
                wrapper.onPressChanged = { [weak self, weak m] pressed in
                    guard let self, let m else { return }
                    if pressed && m.node.disabled == true { return }
                    m.motionPressActive = pressed
                    let dur = self.reducesMotion() ? 0.0 : Double(motion.springDurationMs ?? 220) / 1000.0
                    let damp = CGFloat(motion.springDamping ?? 0.78)
                    let apply = {
                        self.applyMotionTransformAndBindings(m, motion: motion, tx: m.motionTX, ty: m.motionTY, press: pressed ? 1.0 : 0.0)
                    }
                    if dur <= 0 {
                        apply()
                    } else {
                        UIView.animate(withDuration: dur, delay: 0, usingSpringWithDamping: damp, initialSpringVelocity: 0.4, options: [.allowUserInteraction], animations: apply)
                    }
                }
            } else {
                let pan = MobileMotionPanRecognizer(mounted: m, motion: motion, target: self, action: #selector(handleMotionPan(_:)))
                pan.maximumNumberOfTouches = 1
                pan.cancelsTouchesInView = true
                pan.isEnabled = m.node.disabled != true
                wrapper.addGestureRecognizer(pan)
                m.motionRecognizer = pan
            }
        } else if abs(m.motionTX) > 0.01 || abs(m.motionTY) > 0.01 {
            m.motionTX = 0
            m.motionTY = 0
            let ox = CGFloat(style?.offsetX ?? 0)
            let oy = CGFloat(style?.offsetY ?? 0)
            wrapper.transform = (abs(ox) > 0.01 || abs(oy) > 0.01) ? CGAffineTransform(translationX: ox, y: oy) : .identity
        }
    }

    private static func applyRubberBand(_ value: CGFloat, minVal: CGFloat, maxVal: CGFloat, rubberBand: Bool) -> CGFloat {
        if value < minVal {
            guard rubberBand else { return minVal }
            let over = minVal - value
            return minVal - (over / (1.0 + over / 120.0))
        }
        if value > maxVal {
            guard rubberBand else { return maxVal }
            let over = value - maxVal
            return maxVal + (over / (1.0 + over / 120.0))
        }
        return value
    }

    private func applyMotionTransformAndBindings(_ m: MountedNode, motion: MobileViewMotion, tx: CGFloat, ty: CGFloat, press: Double) {
        let baseOX = CGFloat(m.node.style?.offsetX ?? 0)
        let baseOY = CGFloat(m.node.style?.offsetY ?? 0)
        let selfView = m.rootView
        var selfScale: CGFloat = 1.0
        var selfRot: CGFloat = 0.0
        var selfExtraX: CGFloat = 0.0
        var selfExtraY: CGFloat = 0.0

        let minX = CGFloat(motion.minX ?? 0), maxX = CGFloat(motion.maxX ?? 0)
        let minY = CGFloat(motion.minY ?? 0), maxY = CGFloat(motion.maxY ?? 0)
        let spanX = maxX - minX, spanY = maxY - minY
        let progress: Double
        if motion.axis == "x", abs(spanX) > 0.001 {
            progress = Double((tx - minX) / spanX)
        } else if motion.axis == "y", abs(spanY) > 0.001 {
            progress = Double((ty - minY) / spanY)
        } else if abs(spanY) > 0.001 {
            progress = Double((ty - minY) / spanY)
        } else if abs(spanX) > 0.001 {
            progress = Double((tx - minX) / spanX)
        } else {
            progress = press
        }

        // Accumulate bindings per target view so multiple properties compose cleanly.
        struct TargetDelta {
            var opacity: CGFloat?
            var scale: CGFloat?
            var rotDeg: CGFloat?
            var offsetX: CGFloat?
            var offsetY: CGFloat?
        }
        var targetDeltas: [String: TargetDelta] = [:]

        for b in motion.bindings ?? [] {
            let raw: Double
            switch b.input {
            case "tx": raw = Double(tx)
            case "ty": raw = Double(ty)
            case "press": raw = press
            default: raw = progress
            }
            var t = (raw - b.inputMin) / (b.inputMax - b.inputMin)
            if b.clamp == true { t = min(1.0, max(0.0, t)) }
            let val = CGFloat(b.outputMin + t * (b.outputMax - b.outputMin))
            if let tid = b.targetId, !tid.isEmpty, tid != m.node.id {
                var d = targetDeltas[tid] ?? TargetDelta()
                switch b.property {
                case "opacity": d.opacity = min(1.0, max(0.0, val))
                case "scale": d.scale = max(0.05, val)
                case "rotationDeg": d.rotDeg = val
                case "offsetX": d.offsetX = val
                case "offsetY": d.offsetY = val
                default: break
                }
                targetDeltas[tid] = d
            } else {
                switch b.property {
                case "opacity": selfView.alpha = min(1.0, max(0.0, val))
                case "scale": selfScale = max(0.05, val)
                case "rotationDeg": selfRot = val
                case "offsetX": selfExtraX = val
                case "offsetY": selfExtraY = val
                default: break
                }
            }
        }

        var xf = CGAffineTransform(translationX: baseOX + tx + selfExtraX, y: baseOY + ty + selfExtraY)
        if abs(selfRot) > 0.01 { xf = xf.rotated(by: selfRot * .pi / 180.0) }
        if abs(selfScale - 1.0) > 0.001 { xf = xf.scaledBy(x: selfScale, y: selfScale) }
        selfView.transform = xf

        for (tid, d) in targetDeltas {
            guard let targetMounted = mountedByID[tid] else { continue }
            let tv = targetMounted.rootView
            if let op = d.opacity { tv.alpha = op }
            let tBaseOX = CGFloat(targetMounted.node.style?.offsetX ?? 0) + targetMounted.motionTX
            let tBaseOY = CGFloat(targetMounted.node.style?.offsetY ?? 0) + targetMounted.motionTY
            var txf = CGAffineTransform(translationX: tBaseOX + (d.offsetX ?? 0), y: tBaseOY + (d.offsetY ?? 0))
            if let deg = d.rotDeg, abs(deg) > 0.01 { txf = txf.rotated(by: deg * .pi / 180.0) }
            if let sc = d.scale, abs(sc - 1.0) > 0.001 { txf = txf.scaledBy(x: sc, y: sc) }
            tv.transform = txf
        }
    }

    @objc private func handleMotionPan(_ gr: MobileMotionPanRecognizer) {
        guard let m = gr.mounted, m.node.disabled != true else { return }
        let motion = gr.motion
        let allowX = motion.axis == "x" || motion.axis == "both"
        let allowY = motion.axis == "y" || motion.axis == "both"
        let minX = CGFloat(motion.minX ?? 0), maxX = CGFloat(motion.maxX ?? 0)
        let minY = CGFloat(motion.minY ?? 0), maxY = CGFloat(motion.maxY ?? 0)
        let rb = motion.rubberBand == true
        let delta = gr.translation(in: self)

        switch gr.state {
        case .began:
            cancelAllHolds(recordCooldownIfFired: false)
            if motion.axis == "x", motion.initialSnapId != nil, motion.onSnap == nil {
                closeOtherHorizontalMotions(except: m)
            }
            m.motionBaseTX = m.motionTX
            m.motionBaseTY = m.motionTY
        case .changed:
            let nextX = allowX ? Self.applyRubberBand(m.motionBaseTX + delta.x, minVal: minX, maxVal: maxX, rubberBand: rb) : m.motionBaseTX
            let nextY = allowY ? Self.applyRubberBand(m.motionBaseTY + delta.y, minVal: minY, maxVal: maxY, rubberBand: rb) : m.motionBaseTY
            m.motionTX = nextX
            m.motionTY = nextY
            applyMotionTransformAndBindings(m, motion: motion, tx: nextX, ty: nextY, press: 1.0)
        case .ended, .cancelled, .failed:
            let vel = gr.velocity(in: self)
            var finalX = min(maxX, max(minX, m.motionTX))
            var finalY = min(maxY, max(minY, m.motionTY))
            var chosenSnap: MobileMotionSnap?
            if let snaps = motion.snapPoints, !snaps.isEmpty {
                let projX = allowX ? (m.motionTX + vel.x * 0.14) : m.motionTX
                let projY = allowY ? (m.motionTY + vel.y * 0.14) : m.motionTY
                var bestDist = CGFloat.greatestFiniteMagnitude
                for s in snaps {
                    let sx = CGFloat(s.x ?? 0), sy = CGFloat(s.y ?? 0)
                    let dx = allowX ? (projX - sx) : 0
                    let dy = allowY ? (projY - sy) : 0
                    let dist = dx * dx + dy * dy
                    if dist < bestDist {
                        bestDist = dist
                        chosenSnap = s
                    }
                }
                if let snap = chosenSnap {
                    finalX = allowX ? CGFloat(snap.x ?? 0) : finalX
                    finalY = allowY ? CGFloat(snap.y ?? 0) : finalY
                }
            }
            settleMotion(m, motion: motion, x: finalX, y: finalY, snap: gr.state == .ended ? chosenSnap : nil)
        default:
            break
        }
    }

    private func closeOtherHorizontalMotions(except current: MountedNode) {
        func walk(_ node: MountedNode) {
            if node !== current, node.node.disabled != true,
               let motion = node.node.gestures?.motion, motion.axis == "x",
               motion.onSnap == nil,
               let initID = motion.initialSnapId,
               let snap = motion.snapPoints?.first(where: { $0.id == initID }) {
                let initX = CGFloat(snap.x ?? 0)
                if abs(node.motionTX - initX) > 2 {
                    settleMotion(node, motion: motion, x: initX, y: node.motionTY, snap: snap, silent: true)
                }
            }
            for child in node.children { walk(child) }
        }
        if let rootMounted { walk(rootMounted) }
    }

    // MARK: - Directional & Multi-Finger Swipe

    private static func swipeDirections(for raw: String?) -> [UISwipeGestureRecognizer.Direction] {
        switch raw {
        case "up": return [.up]
        case "down": return [.down]
        case "left": return [.left]
        case "right": return [.right]
        case "horizontal": return [.left, .right]
        case "vertical": return [.up, .down]
        default: return [.up, .down, .left, .right]
        }
    }

    private static func enableMultiTouchSubtree(_ view: UIView) {
        view.isMultipleTouchEnabled = true
        for sub in view.subviews {
            enableMultiTouchSubtree(sub)
        }
    }

    @objc private func handleSwipeGesture(_ gr: MobileSwipeGestureRecognizer) {
        guard gr.state == .ended else { return }
        if activeDragSource != nil || activeScrub != nil { return }
        if (CACurrentMediaTime() - lastSwipeEndedTime) < 0.24 { return }
        if let wrapper = gr.view as? MobileInteractiveNodeView, wrapper.actionsDisabled || gr.mounted?.node.disabled == true {
            return
        }
        cancelAllHolds(recordCooldownIfFired: true)
        interactiveHoldViews.forEach { $0.cancelPendingTouch() }
        lastSwipeEndedTime = CACurrentMediaTime()
        let sw = gr.swipe
        if let haptic = sw.haptic, !haptic.isEmpty {
            Self.fireHaptic(haptic)
        }
        runLocal(sw.localMutation)
        if !sw.action.isEmpty {
            actionAnchorView = gr.mounted?.rootView ?? gr.view
            onAction?(sw.action, sw.values ?? [:])
        }
    }

    @objc private func handleDrawPan(_ gr: MobileDrawPanRecognizer) {
        guard let m = gr.mounted as? MountedNode, let overlay = m.drawOverlay else { return }
        if !active || m.node.disabled == true || activeDragSource != nil || activeScrub != nil {
            if gr.state == .began || gr.state == .changed {
                overlay.touchesCancelled([], with: nil)
            }
            return
        }
        let pt = gr.location(in: overlay)
        switch gr.state {
        case .began:
            cancelAllHolds(recordCooldownIfFired: true)
            interactiveHoldViews.forEach { $0.cancelPendingTouch() }
            overlay.beginStroke(at: pt)
        case .changed:
            // When one finger begins lifting before the rest, UIKit drops numberOfTouches
            // below minimumNumberOfTouches and jumps location(in:) to the remaining finger.
            // Ignore that trailing single-finger jump so runes and swipes stay clean.
            if gr.numberOfTouches < gr.minimumNumberOfTouches {
                return
            }
            overlay.appendStrokePoint(pt)
        case .ended:
            // End at the last clean multi-finger centroid instead of a final single-finger lift point.
            overlay.endStroke(at: gr.numberOfTouches >= gr.minimumNumberOfTouches ? pt : nil)
        case .cancelled, .failed:
            overlay.touchesCancelled([], with: nil)
        default:
            break
        }
    }

    // MARK: - Hold-and-Scrub / Instant-Drag Right-Side Gauge

    private final class ActiveScrub {
        weak var recognizer: UIGestureRecognizer?
        weak var hostView: UIView?
        let scrub: MobileViewScrubAction
        let overlay: MobileScrubGaugeOverlay
        let initialValue: Int
        var currentValue: Int
        var anchorY: CGFloat
        var halfSpan: CGFloat
        var norm: CGFloat = 0 // +1 = top (up), 0 = center deadzone, -1 = bottom (down)
        var lastTickTime: CFTimeInterval = 0
        var lastHapticTime: CFTimeInterval = 0

        init(recognizer: UIGestureRecognizer, hostView: UIView, scrub: MobileViewScrubAction, overlay: MobileScrubGaugeOverlay, anchorY: CGFloat, halfSpan: CGFloat) {
            self.recognizer = recognizer
            self.hostView = hostView
            self.scrub = scrub
            self.overlay = overlay
            self.initialValue = scrub.initialValue
            self.currentValue = scrub.initialValue
            self.anchorY = anchorY
            self.halfSpan = max(48, halfSpan)
        }
    }

    /// Returns hostView when roomy enough for the vertical gauge, or walks up to
    /// the nearest roomy ancestor (e.g. a rotated seat card) for compact controls
    /// such as 44x44pt corner badges.
    private func resolveScrubOverlayHost(for hostView: UIView) -> UIView {
        if hostView.bounds.width >= 120 && hostView.bounds.height >= 120 {
            return hostView
        }
        var cur = hostView.superview
        while let v = cur, v !== self {
            if v.bounds.width >= 140 && v.bounds.height >= 140 {
                return v
            }
            cur = v.superview
        }
        return self
    }

    private func handleScrubEvent(_ gr: UIGestureRecognizer, mounted: MountedNode?, scrub: MobileViewScrubAction, initialAnchorOffsetY: CGFloat) {
        guard let hostView = gr.view else { return }
        if let wrapper = hostView as? MobileInteractiveNodeView, wrapper.actionsDisabled || mounted?.node.disabled == true {
            if activeScrub?.recognizer === gr { cancelActiveScrub() }
            return
        }
        let overlayHost = activeScrub?.recognizer === gr ? (activeScrub?.hostView ?? resolveScrubOverlayHost(for: hostView)) : resolveScrubOverlayHost(for: hostView)
        let pt = gr.location(in: overlayHost)
        switch gr.state {
        case .began:
            cancelAllHolds(recordCooldownIfFired: false)
            interactiveHoldViews.forEach { $0.cancelPendingTouch() }
            cancelActiveScrub()

            let accent = Self.color(hex: scrub.accentHex ?? "#F59E0B")
            let overlay = MobileScrubGaugeOverlay(accent: accent, hasTapHold: !(scrub.tapHoldAction ?? "").isEmpty)
            overlay.frame = overlayHost.bounds
            overlay.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            overlayHost.addSubview(overlay)
            overlayHost.bringSubviewToFront(overlay)

            let halfSpan = max(56, min(overlayHost.bounds.height * 0.44, 150))
            let anchorY = pt.y - initialAnchorOffsetY
            let state = ActiveScrub(
                recognizer: gr,
                hostView: overlayHost,
                scrub: scrub,
                overlay: overlay,
                anchorY: anchorY,
                halfSpan: halfSpan
            )
            state.lastTickTime = CACurrentMediaTime()
            activeScrub = state

            Self.fireHaptic(scrub.haptic?.isEmpty == false ? scrub.haptic! : "medium")
            let initialNorm = max(-1.0, min(1.0, -(pt.y - anchorY) / state.halfSpan))
            state.norm = initialNorm
            let initialZone = scrubZone(initialNorm)
            if initialZone != 0 {
                applyScrubStep(state, dir: initialZone > 0 ? 1 : -1, magnitude: max(1, scrub.step ?? 1))
            }
            overlay.update(value: state.currentValue, delta: state.currentValue - state.initialValue, norm: initialNorm, speedText: initialZone == 0 ? ((scrub.tapHoldAction ?? "").isEmpty ? "SLIDE ▲ ▼" : "SLIDE ▲▼ · RELEASE KEYPAD") : scrubSpeedCaption(state, norm: initialNorm))
            overlay.animateIn(reducedMotion: reducesMotion())
            startScrubDisplayLink()

        case .changed:
            guard let state = activeScrub, state.recognizer === gr else { return }
            let dy = -(pt.y - state.anchorY)
            let norm = max(-1.0, min(1.0, dy / state.halfSpan))
            let prevZone = scrubZone(state.norm)
            let nextZone = scrubZone(norm)
            state.norm = norm
            // Stepping immediately on crossing out of the center deadzone makes single ±1 adjustments effortless.
            if prevZone == 0 && nextZone != 0 {
                applyScrubStep(state, dir: nextZone > 0 ? 1 : -1, magnitude: max(1, state.scrub.step ?? 1))
                state.lastTickTime = CACurrentMediaTime()
            }
            state.overlay.update(value: state.currentValue, delta: state.currentValue - state.initialValue, norm: norm, speedText: scrubSpeedCaption(state, norm: norm))

        case .ended:
            guard let state = activeScrub, state.recognizer === gr else { return }
            let delta = state.currentValue - state.initialValue
            let finalVal = state.currentValue
            let inDeadzone = abs(state.norm) < 0.14
            let scrub = state.scrub
            finishActiveScrub(animated: true)
            lastScrubEndedTime = CACurrentMediaTime()

            if delta != 0 {
                Self.fireHaptic(scrub.haptic?.isEmpty == false ? scrub.haptic! : "medium")
                var vals = scrub.values ?? [:]
                vals["value"] = String(finalVal)
                vals["delta"] = String(delta)
                onAction?(scrub.action, vals)
            } else if inDeadzone, let tapHold = scrub.tapHoldAction, !tapHold.isEmpty {
                Self.fireHaptic("light")
                onAction?(tapHold, scrub.tapHoldValues ?? [:])
            }

        case .cancelled, .failed:
            guard let state = activeScrub, state.recognizer === gr else { return }
            finishActiveScrub(animated: true)
            lastScrubEndedTime = CACurrentMediaTime()
        default:
            break
        }
    }

    @objc private func handleScrubGesture(_ gr: MobileScrubLongPressRecognizer) {
        handleScrubEvent(gr, mounted: gr.mounted, scrub: gr.scrub, initialAnchorOffsetY: 0)
    }

    @objc private func handleScrubPan(_ gr: MobileScrubPanRecognizer) {
        let host = gr.view.map { resolveScrubOverlayHost(for: $0) } ?? self
        let initOffset = gr.state == .began ? gr.translation(in: host).y : 0
        handleScrubEvent(gr, mounted: gr.mounted, scrub: gr.scrub, initialAnchorOffsetY: initOffset)
    }

    private func scrubZone(_ norm: CGFloat) -> Int {
        if norm >= 0.14 { return 1 }
        if norm <= -0.14 { return -1 }
        return 0
    }

    private func scrubSpeedCaption(_ state: ActiveScrub, norm: CGFloat) -> String {
        let mag = abs(norm)
        let step = max(1, state.scrub.step ?? 1)
        let fast = max(step, state.scrub.fastStep ?? 5)
        if mag < 0.14 {
            let delta = state.currentValue - state.initialValue
            if delta == 0 && !(state.scrub.tapHoldAction ?? "").isEmpty {
                return "RELEASE FOR KEYPAD"
            }
            return "PAUSED"
        }
        let arrow = norm > 0 ? "▲" : "▼"
        let sign = norm > 0 ? "+" : "−"
        if mag >= 0.80 {
            return "\(arrow)\(arrow)\(arrow) \(sign)\(fast) TURBO"
        }
        if mag >= 0.48 {
            return "\(arrow)\(arrow) \(sign)\(step) FAST"
        }
        return "\(arrow) \(sign)\(step)"
    }

    private func applyScrubStep(_ state: ActiveScrub, dir: Int, magnitude: Int) {
        var next = state.currentValue + dir * magnitude
        if let minV = state.scrub.minValue { next = max(minV, next) }
        if let maxV = state.scrub.maxValue { next = min(maxV, next) }
        if next != state.currentValue {
            state.currentValue = next
            let now = CACurrentMediaTime()
            if now - state.lastHapticTime >= 0.055 {
                Self.fireHaptic("selection")
                state.lastHapticTime = now
            }
        }
    }

    fileprivate func stepScrub() {
        guard let state = activeScrub else {
            stopScrubDisplayLink()
            return
        }
        let norm = state.norm
        let mag = abs(norm)
        if mag < 0.14 { return }

        let dir = norm > 0 ? 1 : -1
        let step = max(1, state.scrub.step ?? 1)
        let fast = max(step, state.scrub.fastStep ?? 5)

        let interval: CFTimeInterval
        let amount: Int
        if mag >= 0.80 {
            interval = 0.095
            amount = fast
        } else if mag >= 0.48 {
            let t = Double((mag - 0.48) / 0.32)
            interval = 0.10 - 0.04 * t
            amount = step
        } else {
            let t = Double((mag - 0.14) / 0.34)
            interval = 0.26 - 0.15 * t
            amount = step
        }

        let now = CACurrentMediaTime()
        if now - state.lastTickTime >= interval {
            state.lastTickTime = now
            applyScrubStep(state, dir: dir, magnitude: amount)
            state.overlay.update(value: state.currentValue, delta: state.currentValue - state.initialValue, norm: norm, speedText: scrubSpeedCaption(state, norm: norm))
        }
    }

    private func startScrubDisplayLink() {
        stopScrubDisplayLink()
        let link = CADisplayLink(target: MobileScrubLinkTarget(self), selector: #selector(MobileScrubLinkTarget.frame))
        link.add(to: .main, forMode: .common)
        scrubLink = link
    }

    private func stopScrubDisplayLink() {
        scrubLink?.invalidate()
        scrubLink = nil
    }

    private func finishActiveScrub(animated: Bool) {
        stopScrubDisplayLink()
        guard let state = activeScrub else { return }
        activeScrub = nil
        if animated && !reducesMotion() {
            state.overlay.animateOutAndRemove()
        } else {
            state.overlay.removeFromSuperview()
        }
    }

    private func cancelActiveScrub() {
        finishActiveScrub(animated: false)
    }

    /// Springs a motion node to its resting offset and reports the snap point
    /// it landed on. Finger pans and VoiceOver snap actions share this path.
    private func settleMotion(_ m: MountedNode, motion: MobileViewMotion, x finalX: CGFloat, y finalY: CGFloat, snap: MobileMotionSnap?, silent: Bool = false) {
        m.motionTX = finalX
        m.motionTY = finalY
        let dur = reducesMotion() ? 0.0 : Double(motion.springDurationMs ?? 280) / 1000.0
        let damp = CGFloat(motion.springDamping ?? 0.78)
        let settle = {
            self.applyMotionTransformAndBindings(m, motion: motion, tx: finalX, ty: finalY, press: 0.0)
        }
        if dur <= 0 {
            settle()
        } else {
            UIView.animate(withDuration: dur, delay: 0, usingSpringWithDamping: damp, initialSpringVelocity: 0.5, options: [.allowUserInteraction], animations: settle)
        }
        if !silent, let snap, let onSnap = motion.onSnap {
            if let haptic = onSnap.haptic, !haptic.isEmpty { Self.fireHaptic(haptic) }
            var vals = onSnap.values ?? [:]
            vals["snapId"] = snap.id
            vals["x"] = "\(Int(finalX.rounded()))"
            vals["y"] = "\(Int(finalY.rounded()))"
            onAction?(onSnap.action, vals)
        }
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
        dragPuck.accessibilityElementsHidden = true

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

        dragPuckImageView.contentMode = .scaleAspectFill
        dragPuckImageView.clipsToBounds = true
        dragPuckImageView.isHidden = true
        dragPuckImageView.isUserInteractionEnabled = false
        dragPuckImageView.frame = dragPuck.bounds
        dragPuckImageView.layer.cornerRadius = 29
        dragPuck.addSubview(dragPuckImageView)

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
        dragSnapshotView.accessibilityElementsHidden = true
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

    private func handleAdditionalTouchesBegan(_ added: Int) {
        guard let src = activeDragSource, src.tapMultiply == true, added > 0 else { return }
        cancelAllHolds()
        interactiveHoldViews.forEach { $0.cancelPendingTouch() }
        let maxCount = max(1, min(99, src.swirlMax ?? 20))
        let next = min(maxCount, dragTapCount + added)
        if next != dragTapCount {
            dragTapCount = next
            let intensity = min(1.0, 0.65 + Double(dragTapCount) * 0.05)
            let gen = UIImpactFeedbackGenerator(style: .medium)
            gen.prepare()
            gen.impactOccurred(intensity: CGFloat(intensity))
            if !reducesMotion() && !dragPuck.isHidden {
                dragPuck.transform = CGAffineTransform(scaleX: 1.30, y: 1.30)
                animateMotion(0.20, damping: 0.58, velocity: 0.7) {
                    self.dragPuck.transform = CGAffineTransform(scaleX: 1.08, y: 1.08)
                }
            }
            refreshDragPuck(src)
            refreshDropHighlights(src)
        }
    }

    private func effectiveDragCount(for src: MobileViewDragSource) -> Int {
        if src.tapMultiply == true {
            return max(1, dragTapCount)
        }
        return max(1, swirlTracker.count)
    }

    /// The press duration DragSource.HoldDelayMs asks for, clamped to 50...3000 ms;
    /// nil keeps pan-to-drag.
    static func dragHoldPressDuration(_ holdDelayMs: Int?) -> TimeInterval? {
        guard let ms = holdDelayMs, ms > 0 else { return nil }
        return TimeInterval(max(50, min(3000, ms))) / 1000.0
    }

    /// Movement in points that cancels a pending hold-to-drag before its delay.
    static let dragHoldAllowableMovement: CGFloat = 14

    private static func firstImage(in view: UIView) -> UIImage? {
        if let imgView = view as? UIImageView, let img = imgView.image { return img }
        for sub in view.subviews {
            if let img = firstImage(in: sub) { return img }
        }
        return nil
    }

    private func extractDragImage(from mounted: MountedNode) -> UIImage? {
        if let img = Self.firstImage(in: mounted.innerView) ?? Self.firstImage(in: mounted.rootView) {
            return img
        }
        let target = mounted.rootView
        guard target.bounds.width > 2, target.bounds.height > 2 else { return nil }
        let fmt = UIGraphicsImageRendererFormat()
        fmt.opaque = false
        fmt.scale = UIScreen.main.scale
        let renderer = UIGraphicsImageRenderer(size: target.bounds.size, format: fmt)
        return renderer.image { ctx in
            target.layer.render(in: ctx.cgContext)
        }
    }

    private func configureDragPuckGeometry(diameter: CGFloat) {
        let radius = diameter * 0.5
        dragPuck.bounds = CGRect(x: 0, y: 0, width: diameter, height: diameter)
        dragPuck.layer.cornerRadius = radius
        dragPuckImageView.frame = dragPuck.bounds
        dragPuckImageView.layer.cornerRadius = radius
        dragPuckLabel.frame = dragPuck.bounds.insetBy(dx: 5, dy: 5)
        let ringPath = UIBezierPath(arcCenter: CGPoint(x: radius, y: radius), radius: radius + 5, startAngle: -.pi / 2, endAngle: 1.5 * .pi, clockwise: true)
        dragPuckRing.path = ringPath.cgPath
        dragPuckBadge.frame = CGRect(x: diameter - 28, y: -5, width: 34, height: 18)
    }

    private func restoreExtractedView(animated: Bool) {
        guard let extracted = dragExtractedView else { return }
        let orig = dragExtractedOriginTransform
        let origAlpha = dragExtractedOriginAlpha
        dragExtractedView = nil
        dragExtractedOriginTransform = .identity
        dragExtractedOriginAlpha = 1
        if animated {
            animateMotion(0.24, damping: 0.76, velocity: 0.4) {
                extracted.transform = orig
                extracted.alpha = origAlpha
            }
        } else {
            extracted.transform = orig
            extracted.alpha = origAlpha
        }
    }

    private func syncDragHandles() {
        var desired: [ObjectIdentifier: (handleView: UIView, sourceView: UIView, drag: MobileViewDragSource)] = [:]
        for m in draggableNodes {
            guard m.node.disabled != true,
                  let drag = m.node.gestures?.draggable,
                  let handleID = drag.handleId, !handleID.isEmpty,
                  let handleMounted = mountedByID[handleID] else { continue }
            let handleView = handleMounted.rootView
            let sourceView = m.rootView
            guard handleView !== sourceView, handleView.isDescendant(of: sourceView) else { continue }
            desired[ObjectIdentifier(handleView)] = (handleView, sourceView, drag)
        }
        for (id, binding) in dragHandleBindings {
            if let next = desired[id], next.sourceView === binding.sourceView {
                binding.recognizer.source = next.drag
                binding.recognizer.dragSourceView = next.sourceView
                binding.recognizer.maximumNumberOfTouches = next.drag.multiTouchRemove == true ? 2 : 1
                binding.handleView.isUserInteractionEnabled = true
                (binding.handleView as? MobileInteractiveNodeView)?.hasDragHandleRecognizer = true
                desired.removeValue(forKey: id)
            } else {
                binding.handleView.removeGestureRecognizer(binding.recognizer)
                (binding.handleView as? MobileInteractiveNodeView)?.hasDragHandleRecognizer = false
                dragHandleBindings.removeValue(forKey: id)
            }
        }
        for (id, next) in desired {
            let pan = MobileDragSourcePanRecognizer(source: next.drag, dragSourceView: next.sourceView, isHandle: true, target: self, action: #selector(handleDragPan(_:)))
            pan.minimumNumberOfTouches = 1
            pan.maximumNumberOfTouches = next.drag.multiTouchRemove == true ? 2 : 1
            pan.cancelsTouchesInView = true
            pan.delaysTouchesBegan = false
            next.handleView.isUserInteractionEnabled = true
            (next.handleView as? MobileInteractiveNodeView)?.hasDragHandleRecognizer = true
            next.handleView.addGestureRecognizer(pan)
            dragHandleBindings[id] = (next.handleView, next.sourceView, pan)
        }
    }

    private func clearDragHandles() {
        for (_, binding) in dragHandleBindings {
            binding.handleView.removeGestureRecognizer(binding.recognizer)
            (binding.handleView as? MobileInteractiveNodeView)?.hasDragHandleRecognizer = false
        }
        dragHandleBindings.removeAll()
    }

    @objc private func handleDragPan(_ gr: MobileDragSourcePanRecognizer) {
        if gr.state == .began { activeDragRecognizer = gr }
        handleDragGesture(src: gr.source, view: gr.dragSourceView ?? gr.view, state: gr.state, pt: gr.location(in: self), touches: gr.numberOfTouches)
    }

    @objc private func handleDragHold(_ gr: MobileDragSourceHoldRecognizer) {
        if gr.state == .began { activeDragRecognizer = gr }
        // A second finger ends a held drag that does not count fingers.
        if gr.state == .changed, gr.source.multiTouchRemove != true, gr.source.tapMultiply != true,
           touchCounter.activeTouchCount >= 2 {
            cancelDrag()
            return
        }
        handleDragGesture(src: gr.source, view: gr.view, state: gr.state, pt: gr.location(in: self), touches: gr.numberOfTouches)
    }

    /// Drives a drag from either recognizer. Internal so runtime checks can
    /// begin and end a drag without synthesizing UIKit touches.
    func handleDragGesture(src: MobileViewDragSource, view srcView: UIView?, state: UIGestureRecognizer.State, pt: CGPoint, touches: Int) {
        let isHoldBubble = (src.holdDelayMs ?? 0) > 0 || !(src.extractFromId ?? "").isEmpty
        let puckOffsetY: CGFloat = isHoldBubble ? 26 : 22
        switch state {
        case .began:
            cancelAllHolds()
            interactiveHoldViews.forEach { $0.cancelPendingTouch() }
            restoreExtractedView(animated: false)
            activeDragSource = src
            boardBegin(src, sourceView: srcView, point: pt)
            dragIsRemove = src.multiTouchRemove == true && (touches >= 2 || touchCounter.activeTouchCount >= 2)
            let maxCount = max(1, min(99, src.swirlMax ?? 20))
            dragTapCount = src.tapMultiply == true ? min(maxCount, max(1, touchCounter.activeTouchCount)) : 1
            swirlTracker = MobileSwirlTracker(maxCount: maxCount)
            hoveredDropID = nil
            dragHasExtractedImage = false
            Self.fireHaptic(dragIsRemove ? "rigid" : "heavy")
            if src.snapshotSource == true, let srcView, srcView.bounds.width > 1, srcView.bounds.height > 1 {
                let renderSize = srcView.bounds.size
                let srcCenter = srcView.superview?.convert(srcView.center, to: self) ?? pt
                let isWide = bounds.width > 0 && renderSize.width > bounds.width * 0.6
                dragSnapshotOffset = isWide
                    ? CGPoint(x: srcCenter.x - pt.x, y: srcCenter.y - pt.y - 8)
                    : CGPoint(x: 0, y: -16)
                let fmt = UIGraphicsImageRendererFormat()
                fmt.opaque = false
                fmt.scale = UIScreen.main.scale
                let renderer = UIGraphicsImageRenderer(size: renderSize, format: fmt)
                let snap = renderer.image { ctx in
                    srcView.layer.render(in: ctx.cgContext)
                }
                dragSnapshotView.image = snap
                dragSnapshotView.bounds = CGRect(origin: .zero, size: renderSize)
                dragSnapshotView.center = CGPoint(x: pt.x + dragSnapshotOffset.x, y: pt.y + dragSnapshotOffset.y)
                dragSnapshotView.alpha = 1
                dragSnapshotView.transform = isWide
                    ? CGAffineTransform(scaleX: 0.98, y: 0.98)
                    : CGAffineTransform(scaleX: 0.9, y: 0.9)
                dragSnapshotView.layer.shadowColor = Self.color(hex: src.previewTintHex ?? "#F59E0B").cgColor
                dragSnapshotView.isHidden = false
                dragPuck.isHidden = true
                dragHiddenSourceView = srcView
                if srcView.alpha > 0 { dragHiddenSourceAlpha = srcView.alpha }
                srcView.alpha = 0
                bringSubviewToFront(dragSnapshotView)
                let liftScale: CGFloat = isWide ? 1.03 : 1.32
                animateMotion(0.16, damping: 0.72, velocity: 0.6) {
                    self.dragSnapshotView.transform = CGAffineTransform(scaleX: liftScale, y: liftScale)
                }
            } else {
                dragSnapshotView.isHidden = true
                var extractedImg: UIImage?
                var startCenter = CGPoint(x: pt.x, y: pt.y - puckOffsetY)
                if let extractID = src.extractFromId, !extractID.isEmpty,
                   let targetMounted = mountedByID[extractID],
                   let img = extractDragImage(from: targetMounted) {
                    extractedImg = img
                    let targetView = targetMounted.rootView
                    dragExtractedView = targetView
                    dragExtractedOriginTransform = targetView.transform
                    dragExtractedOriginAlpha = targetView.alpha
                    let targetCenterInSelf = targetView.superview?.convert(targetView.center, to: self) ?? pt
                    startCenter = CGPoint(
                        x: pt.x + (targetCenterInSelf.x - pt.x) * 0.28,
                        y: pt.y + (targetCenterInSelf.y - pt.y) * 0.28
                    )
                    if let parent = targetView.superview {
                        let fingerInParent = convert(pt, to: parent)
                        let pullX = max(-26, min(26, (fingerInParent.x - targetView.center.x) * 0.22))
                        let pullY = max(-26, min(26, (fingerInParent.y - targetView.center.y) * 0.22))
                        let pulled = dragExtractedOriginTransform.translatedBy(x: pullX, y: pullY).scaledBy(x: 0.72, y: 0.72)
                        let dimmed = dragExtractedOriginAlpha * 0.26
                        animateMotion(0.28, damping: 0.72, velocity: 0.6) {
                            targetView.transform = pulled
                            targetView.alpha = dimmed
                        }
                    }
                }
                if let extractedImg {
                    dragHasExtractedImage = true
                    configureDragPuckGeometry(diameter: 76)
                    dragPuckImageView.image = extractedImg
                    dragPuckImageView.isHidden = false
                    dragPuckLabel.isHidden = true
                    let tint = Self.color(hex: src.previewTintHex ?? "#F59E0B")
                    dragPuck.layer.borderWidth = 3
                    dragPuck.layer.borderColor = tint.withAlphaComponent(0.95).cgColor
                    dragPuck.layer.shadowRadius = 18
                    dragPuck.layer.shadowOpacity = 0.92
                } else {
                    dragHasExtractedImage = false
                    configureDragPuckGeometry(diameter: isHoldBubble ? 66 : 58)
                    dragPuckImageView.image = nil
                    dragPuckImageView.isHidden = true
                    dragPuckLabel.isHidden = false
                    dragPuck.layer.borderWidth = 2
                    dragPuck.layer.borderColor = UIColor.white.withAlphaComponent(0.85).cgColor
                    dragPuck.layer.shadowRadius = 14
                    dragPuck.layer.shadowOpacity = 0.85
                }
                refreshDragPuck(src)
                dragPuck.isHidden = false
                dragPuck.center = startCenter
                dragPuck.alpha = dragHasExtractedImage ? 0.45 : 1
                dragPuck.transform = dragHasExtractedImage
                    ? CGAffineTransform(scaleX: 0.32, y: 0.32)
                    : CGAffineTransform(scaleX: 0.65, y: 0.65)
                bringSubviewToFront(dragPuck)
                if dragHasExtractedImage {
                    animateMotion(0.26, damping: 0.62, velocity: 1.0) {
                        self.dragPuck.center = CGPoint(x: pt.x, y: pt.y - puckOffsetY)
                        self.dragPuck.alpha = 1
                        self.dragPuck.transform = CGAffineTransform(scaleX: 1.08, y: 1.08)
                    }
                } else {
                    animateMotion(0.22, damping: 0.68, velocity: 0.8) {
                        self.dragPuck.center = CGPoint(x: pt.x, y: pt.y - puckOffsetY)
                        self.dragPuck.alpha = 1
                        self.dragPuck.transform = CGAffineTransform(scaleX: 1.08, y: 1.08)
                    }
                }
            }
        case .changed:
            if src.snapshotSource == true && !dragSnapshotView.isHidden {
                dragSnapshotView.center = CGPoint(x: pt.x + dragSnapshotOffset.x, y: pt.y + dragSnapshotOffset.y)
            } else {
                dragPuck.center = CGPoint(x: pt.x, y: pt.y - puckOffsetY)
            }
            if src.multiTouchRemove == true && !dragIsRemove && (touches >= 2 || touchCounter.activeTouchCount >= 2) {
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
                    if !reducesMotion() {
                        dragPuck.transform = CGAffineTransform(scaleX: 1.30, y: 1.30)
                        animateMotion(0.22, damping: 0.58, velocity: 0.7) {
                            self.dragPuck.transform = CGAffineTransform(scaleX: 1.08, y: 1.08)
                        }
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
            boardTrack(point: pt)
        case .ended, .cancelled, .failed:
            let dropID = hoveredDropID
            let wasRemove = dragIsRemove
            let count = effectiveDragCount(for: src)
            let snapBackCenter: CGPoint? = (state != .ended || dropID == nil)
                ? dragExtractedView?.superview?.convert(dragExtractedView?.center ?? pt, to: self)
                : nil
            activeDragSource = nil
            dragSnapshotOffset = .zero
            dragIsRemove = false
            dragTapCount = 1
            hoveredDropID = nil
            dragHasExtractedImage = false
            swirlTracker.reset()
            lastDragEndedTime = CACurrentMediaTime()
            let didDropOnTarget = state == .ended && dropID != nil
            restoreExtractedView(animated: true)
            if let hiddenSrc = dragHiddenSourceView {
                dragHiddenSourceView = nil
                let alpha = dragHiddenSourceAlpha
                if !didDropOnTarget {
                    hiddenSrc.alpha = alpha
                } else {
                    // Keep the old source hidden until the drop action reconciles the new tree,
                    // with a fallback restore only if the tree did not move/replace this view.
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.45) { [weak hiddenSrc] in
                        if hiddenSrc?.alpha == 0 { hiddenSrc?.alpha = alpha }
                    }
                }
            }
            animateMotion(snapBackCenter != nil ? 0.22 : 0.14, changes: {
                if let back = snapBackCenter {
                    self.dragPuck.center = back
                    self.dragPuck.transform = CGAffineTransform(scaleX: 0.30, y: 0.30)
                } else {
                    self.dragPuck.transform = CGAffineTransform(scaleX: 0.5, y: 0.5)
                }
                self.dragPuck.alpha = 0
                self.dragSnapshotView.transform = CGAffineTransform(scaleX: 0.7, y: 0.7)
                self.dragSnapshotView.alpha = 0
            }, completion: { _ in
                if self.activeDragSource == nil {
                    self.dragPuck.isHidden = true
                    self.dragPuck.transform = .identity
                    self.dragPuckImageView.image = nil
                    self.dragPuckImageView.isHidden = true
                    self.dragPuckLabel.isHidden = false
                    self.dragSnapshotView.isHidden = true
                    self.dragSnapshotView.transform = .identity
                }
            })
            dragPuckRing.strokeEnd = 0
            for dz in dropZones {
                dz.highlightView.alpha = 0
                dz.bannerLabel.alpha = 0
            }
            if state == .ended, let dropID, let target = dropZones.first(where: { $0.id == dropID }) {
                let slot = wasRemove ? nil : boardSlot(dropID: dropID, zone: target.zone, source: srcView, point: pt, index: nil)
                if let slot {
                    // A place among the target's items; the same place sends nothing.
                    if !slot.same {
                        Self.fireHaptic("heavy")
                        commitPositional(src, dropID: dropID, zone: target.zone, source: srcView, slot: slot)
                    }
                } else {
                    Self.fireHaptic(wasRemove ? "medium" : "heavy")
                    dispatchDrop(src, on: dropID, zone: target.zone, count: count, remove: wasRemove)
                }
            }
            boardEnd()
        default:
            break
        }
    }

    private func dispatchDrop(_ src: MobileViewDragSource, on dropID: String, zone: MobileViewDropZone, count: Int, remove: Bool) {
        var vals = zone.values ?? [:]
        vals["dragPayload"] = src.payload
        vals["dropTarget"] = dropID
        vals["count"] = "\(remove ? -count : count)"
        vals["remove"] = remove ? "true" : "false"
        onAction?(zone.action, vals)
    }

    /// Runs a spring or transform change, or applies it at once under Reduce Motion.
    private func animateMotion(_ duration: TimeInterval, damping: CGFloat? = nil, velocity: CGFloat = 0,
                               changes: @escaping () -> Void, completion: ((Bool) -> Void)? = nil) {
        if reducesMotion() {
            changes()
            completion?(true)
        } else if let damping {
            UIView.animate(withDuration: duration, delay: 0, usingSpringWithDamping: damping, initialSpringVelocity: velocity,
                           options: [], animations: changes, completion: completion)
        } else {
            UIView.animate(withDuration: duration, animations: changes, completion: completion)
        }
    }

    // MARK: - Board drags: a place among items, edge scrolling, moving without dragging

    /// A dropped node shown in its new place while its action runs.
    private struct PendingPlacement {
        let view: UIView
        let from: UIStackView
        let index: Int
    }

    private var pendingPlacement: PendingPlacement?
    private let dropLine = UIView()
    private var boardLink: CADisplayLink?
    private var boardLastFrame: CFTimeInterval = 0
    /// The finger in window coordinates: it stays put while areas scroll under it.
    private var boardWindowPoint: CGPoint = .zero
    private var boardWidth: CGFloat = 0
    private weak var boardSourceView: UIView?
    private weak var activeDragRecognizer: UIGestureRecognizer?
    /// The node picked up with its Move action, waiting for a Drop before or Drop after.
    private var pickedUpID: String?

    /// The node whose children are the items: the target, or its ContainerID node.
    private func positionContainer(_ dropID: String, _ positions: MobileViewDropPositions) -> MountedNode? {
        let id = positions.containerId ?? ""
        return mountedByID[id.isEmpty ? dropID : id]
    }

    /// The items of a positional target: children with an ID and a drag source.
    private func positionItems(_ container: MountedNode) -> [MountedNode] {
        container.children.filter { !($0.node.id ?? "").isEmpty && $0.node.gestures?.draggable != nil }
    }

    private func mountedNode(for view: UIView?) -> MountedNode? {
        guard let view else { return nil }
        return mountedByID.values.first { $0.rootView === view }
    }

    /// The place `source` takes in a positional target: under `point`, in this
    /// view's coordinates, or at `index` (nil for the end). Nil for a plain target.
    private func boardSlot(dropID: String, zone: MobileViewDropZone, source: UIView?, point: CGPoint?, index: Int?) -> MobileDragBoard.Slot? {
        guard let positions = zone.positions, let container = positionContainer(dropID, positions) else { return nil }
        let items = positionItems(container)
        let dragged = mountedNode(for: source)
        var place = index
        if let point {
            let horizontal = positions.axis == "horizontal"
            let frames = items.filter { $0 !== dragged }.map { $0.rootView.convert($0.rootView.bounds, to: self) }
            let reversed = horizontal && container.rootView.effectiveUserInterfaceLayoutDirection == .rightToLeft
            place = MobileDragBoard.index(starts: frames.map { Double(horizontal ? $0.minX : $0.minY) },
                                          ends: frames.map { Double(horizontal ? $0.maxX : $0.maxY) },
                                          position: Double(horizontal ? point.x : point.y), reversed: reversed)
        }
        return MobileDragBoard.slot(itemIDs: items.map { $0.node.id ?? "" }, dragID: dragged?.node.id ?? "", index: place)
    }

    /// Draws the insertion line in the gap the dropped node would open. VoiceOver never sees it.
    private func showDropLine(dropID: String, zone: MobileViewDropZone, slot: MobileDragBoard.Slot?, point: CGPoint? = nil) {
        guard let positions = zone.positions, let slot, !slot.same, let container = positionContainer(dropID, positions) else {
            dropLine.isHidden = true
            return
        }
        let box = container.rootView.convert(container.rootView.bounds, to: self)
        let before = mountedByID[slot.before].map { $0.rootView.convert($0.rootView.bounds, to: self) }
        let after = mountedByID[slot.after].map { $0.rootView.convert($0.rootView.bounds, to: self) }
        let thick: CGFloat = 3
        let gap: CGFloat = 8
        let inset: CGFloat = 4
        let frame: CGRect
        if positions.axis == "horizontal" {
            let rtl = container.rootView.effectiveUserInterfaceLayoutDirection == .rightToLeft
            let sign: CGFloat = rtl ? -1 : 1
            let x: CGFloat
            if let before, let after {
                x = ((rtl ? after.minX : after.maxX) + (rtl ? before.maxX : before.minX)) / 2
            } else if let before {
                x = (rtl ? before.maxX : before.minX) - sign * gap / 2
            } else if let after {
                x = (rtl ? after.minX : after.maxX) + sign * gap / 2
            } else {
                x = rtl ? box.maxX - thick : box.minX + thick
            }
            frame = CGRect(x: x - thick / 2, y: box.minY + inset, width: thick, height: max(8, box.height - inset * 2))
        } else {
            let y: CGFloat
            if let before, let after {
                y = (after.maxY + before.minY) / 2
            } else if let before {
                y = before.minY - gap / 2
            } else if let after {
                y = after.maxY + gap / 2
            } else if let point {
                let visible = box.intersection(bounds)
                let lo = (visible.isNull ? box.minY : visible.minY) + 12
                let hi = max(lo, (visible.isNull ? box.maxY : visible.maxY) - 12)
                y = min(max(point.y, lo), hi)
            } else {
                y = box.minY + thick
            }
            frame = CGRect(x: box.minX + inset, y: y - thick / 2, width: max(8, box.width - inset * 2), height: thick)
        }
        if dropLine.superview == nil {
            dropLine.isUserInteractionEnabled = false
            dropLine.isAccessibilityElement = false
            dropLine.accessibilityElementsHidden = true
            dropLine.layer.cornerRadius = thick / 2
            addSubview(dropLine)
        }
        dropLine.backgroundColor = Self.color(hex: positions.indicatorHex ?? zone.highlightTintHex ?? "#2F6FED")
        dropLine.frame = frame
        dropLine.isHidden = false
        bringSubviewToFront(dropLine)
    }

    /// Starts the board side of a drag: a new drag settles the last drop's placement first.
    private func boardBegin(_ src: MobileViewDragSource, sourceView: UIView?, point: CGPoint) {
        restorePendingPlacement(animated: false)
        boardSourceView = sourceView
        boardWidth = bounds.width
        boardWindowPoint = convert(point, to: nil)
        // A call, the home gesture or another app ends a held drag without a drop.
        NotificationCenter.default.removeObserver(self, name: UIApplication.willResignActiveNotification, object: nil)
        NotificationCenter.default.addObserver(self, selector: #selector(boardAppWillResignActive),
                                               name: UIApplication.willResignActiveNotification, object: nil)
        if src.edgeScroll == true, boardLink == nil {
            let link = CADisplayLink(target: self, selector: #selector(boardFrame(_:)))
            link.add(to: .main, forMode: .common)
            boardLink = link
            boardLastFrame = 0
        }
    }

    /// Follows the finger: the place among the hovered target's items and its line.
    private func boardTrack(point: CGPoint) {
        boardWindowPoint = convert(point, to: nil)
        if abs(bounds.width - boardWidth) > 0.5 {
            // A rotation or a resize moved everything under the finger.
            cancelDrag()
            return
        }
        guard !dragIsRemove, let dropID = hoveredDropID, let target = dropZones.first(where: { $0.id == dropID }) else {
            dropLine.isHidden = true
            return
        }
        let slot = boardSlot(dropID: dropID, zone: target.zone, source: boardSourceView, point: point, index: nil)
        showDropLine(dropID: dropID, zone: target.zone, slot: slot, point: point)
    }

    private func boardEnd() {
        boardLink?.invalidate()
        boardLink = nil
        dropLine.isHidden = true
        boardSourceView = nil
        activeDragRecognizer = nil
        NotificationCenter.default.removeObserver(self, name: UIApplication.willResignActiveNotification, object: nil)
    }

    @objc private func boardAppWillResignActive() {
        cancelDrag()
    }

    /// Ends a drag in progress without a drop: the app left the foreground,
    /// rotated or navigated, or a second finger landed on a held drag.
    func cancelDrag() {
        guard activeDragSource != nil, let recognizer = activeDragRecognizer, recognizer.isEnabled else { return }
        // A disabled recognizer cancels the gesture it is recognizing.
        recognizer.isEnabled = false
        recognizer.isEnabled = true
    }

    /// After the tree changed or an area scrolled under a held drag: read what is under the finger again.
    private func retrackDrag(_ src: MobileViewDragSource) {
        let point = convert(boardWindowPoint, from: nil)
        let hit = dropZones.first { dz in
            if let ex = src.excludeTargetId, !ex.isEmpty, dz.id == ex { return false }
            return dz.view.convert(dz.view.bounds, to: self).contains(point)
        }?.id
        hoveredDropID = hit
        let isHoldBubble = (src.holdDelayMs ?? 0) > 0 || !(src.extractFromId ?? "").isEmpty
        if src.snapshotSource == true && !dragSnapshotView.isHidden {
            dragSnapshotView.center = CGPoint(x: point.x + dragSnapshotOffset.x, y: point.y + dragSnapshotOffset.y)
        } else {
            dragPuck.center = CGPoint(x: point.x, y: point.y - (isHoldBubble ? 26 : 22))
        }
        refreshDropHighlights(src)
        boardTrack(point: point)
    }

    @objc private func boardFrame(_ link: CADisplayLink) {
        guard let src = activeDragSource else {
            boardEnd()
            return
        }
        let now = link.timestamp
        let elapsed = boardLastFrame == 0 ? 1.0 / 60.0 : min(0.05, max(0, now - boardLastFrame))
        boardLastFrame = now
        if edgeScrollStep(elapsed: elapsed) {
            retrackDrag(src)
        }
    }

    /// The scroll areas a held drag can drive, innermost first: the tree's own and the screen's.
    private func edgeScrollAreas() -> [UIScrollView] {
        var areas: [UIScrollView] = []
        func collect(_ mounted: MountedNode) {
            if let scroll = mounted.innerView as? UIScrollView { areas.append(scroll) }
            mounted.children.forEach(collect)
        }
        if let rootMounted { collect(rootMounted) }
        var ancestor = superview
        while let view = ancestor {
            if let scroll = view as? UIScrollView { areas.append(scroll) }
            ancestor = view.superview
        }
        func depth(_ view: UIView) -> Int {
            var count = 0
            var up = view.superview
            while let next = up {
                count += 1
                up = next.superview
            }
            return count
        }
        return areas.sorted { depth($0) > depth($1) }
    }

    /// One frame of edge scrolling. On each axis the innermost area the finger is at the
    /// edge of, and that can still move that way, scrolls; at its end an outer one takes over.
    private func edgeScrollStep(elapsed: Double) -> Bool {
        guard let window else { return false }
        let finger = boardWindowPoint
        let screen = window.bounds
        var moved = false
        let areas = edgeScrollAreas()
        for axis in 0..<2 {
            let horizontal = axis == 0
            for area in areas where area.isScrollEnabled {
                let inset = area.adjustedContentInset
                let lowest = horizontal ? -inset.left : -inset.top
                let highest = horizontal ? area.contentSize.width + inset.right - area.bounds.width
                                         : area.contentSize.height + inset.bottom - area.bounds.height
                if highest - lowest < 0.5 { continue }
                let box = area.convert(area.bounds, to: nil)
                let cross = horizontal ? finger.y : finger.x
                if cross < (horizontal ? box.minY : box.minX) || cross > (horizontal ? box.maxY : box.maxX) { continue }
                let low = max(horizontal ? box.minX : box.minY, horizontal ? screen.minX : screen.minY)
                let high = min(horizontal ? box.maxX : box.maxY, horizontal ? screen.maxX : screen.maxY)
                let velocity = MobileDragBoard.edgeVelocity(position: Double(horizontal ? finger.x : finger.y), low: Double(low), high: Double(high),
                                                            zoneLimit: MobileDragBoard.edgeZone, maxSpeed: MobileDragBoard.edgeSpeed)
                if velocity == 0 { continue }
                var offset = area.contentOffset
                let current = horizontal ? offset.x : offset.y
                let next = min(highest, max(lowest, current + CGFloat(velocity * elapsed)))
                // At its end: an outer area may take over.
                if abs(next - current) < 0.25 { continue }
                if horizontal {
                    offset.x = next
                } else {
                    offset.y = next
                }
                area.setContentOffset(offset, animated: false)
                moved = true
                break
            }
        }
        return moved
    }

    /// Sends a drop at a place, with dropBefore and dropAfter, and shows the node there
    /// while the action runs. The next tree from Go decides where the node is; a
    /// rejected action puts it back. The same place sends nothing.
    private func commitPositional(_ src: MobileViewDragSource, dropID: String, zone: MobileViewDropZone, source: UIView?, slot: MobileDragBoard.Slot) {
        guard !slot.same else { return }
        var vals = zone.values ?? [:]
        vals["dragPayload"] = src.payload
        vals["dropTarget"] = dropID
        vals["count"] = "1"
        vals["remove"] = "false"
        vals["dropBefore"] = slot.before
        vals["dropAfter"] = slot.after
        placeOptimistically(dropID: dropID, zone: zone, source: source, slot: slot)
        onAction?(zone.action, vals)
    }

    private func placeOptimistically(dropID: String, zone: MobileViewDropZone, source: UIView?, slot: MobileDragBoard.Slot) {
        restorePendingPlacement(animated: false)
        guard let positions = zone.positions, let container = positionContainer(dropID, positions),
              let card = source, let from = card.superview as? UIStackView,
              let index = from.arrangedSubviews.firstIndex(of: card) else { return }
        let target: UIStackView
        var place: Int
        if let before = mountedByID[slot.before]?.rootView, let stack = before.superview as? UIStackView,
           let found = stack.arrangedSubviews.firstIndex(of: before) {
            target = stack
            place = found
        } else if let after = mountedByID[slot.after]?.rootView, let stack = after.superview as? UIStackView,
                  let found = stack.arrangedSubviews.firstIndex(of: after) {
            target = stack
            place = found + 1
        } else if let stack = container.stackHost {
            target = stack
            place = stack.arrangedSubviews.count
        } else {
            return
        }
        if target === from, index < place { place -= 1 }
        from.removeArrangedSubview(card)
        target.insertArrangedSubview(card, at: min(max(0, place), target.arrangedSubviews.count))
        if card.alpha == 0 { card.alpha = dragHiddenSourceAlpha }
        pendingPlacement = PendingPlacement(view: card, from: from, index: index)
    }

    /// Puts an optimistically placed node back where the mounted tree has it.
    private func restorePendingPlacement(animated: Bool) {
        guard let placed = pendingPlacement else { return }
        pendingPlacement = nil
        guard let current = placed.view.superview as? UIStackView else { return }
        // Moved without leaving the window, which would end a touch that lifts it again.
        current.removeArrangedSubview(placed.view)
        placed.from.insertArrangedSubview(placed.view, at: min(placed.index, placed.from.arrangedSubviews.count))
        if animated, !reducesMotion() {
            let view = placed.view
            let alpha = view.alpha
            view.alpha = alpha * 0.35
            UIView.animate(withDuration: 0.18) { view.alpha = alpha }
        }
    }

    /// The screen calls this when a view action was refused or failed: a dropped node goes back.
    func actionRejected() {
        restorePendingPlacement(animated: true)
    }

    /// Where an optimistically placed node sits now, by node ID: the stack's
    /// node ID and the index among its arranged views. For tests.
    func arrangedPlace(ofNode id: String) -> Int? {
        guard let view = mountedByID[id]?.rootView, let stack = view.superview as? UIStackView else { return nil }
        return stack.arrangedSubviews.firstIndex(of: view)
    }

    /// Moving without dragging: a drag source offers "Move" (its MoveLabel) while a
    /// positional target exists. Once a node is picked up, every other item of a
    /// positional target offers "Drop before" and "Drop after" (the target's labels),
    /// and the picked-up node offers the way back.
    private func moveAccessibilityActions(_ m: MountedNode) -> [UIAccessibilityCustomAction] {
        var actions: [UIAccessibilityCustomAction] = []
        let id = m.node.id ?? ""
        if let src = m.node.gestures?.draggable, !id.isEmpty,
           dropZones.contains(where: { !$0.disabled && $0.zone.positions != nil }) {
            let picked = pickedUpID == id
            let name = Self.spokenName(picked ? src.cancelLabel : src.moveLabel) ?? (picked ? "Cancel move" : "Move")
            actions.append(UIAccessibilityCustomAction(name: name) { [weak self] _ in
                guard let self, self.active else { return false }
                self.pickedUpID = picked ? nil : id
                if !picked, let hint = Self.spokenName(src.moveHint) {
                    UIAccessibility.post(notification: .announcement, argument: hint)
                }
                self.refreshAccessibility()
                return true
            })
        }
        guard let pickedID = pickedUpID, pickedID != id, !id.isEmpty, let source = mountedByID[pickedID],
              source.node.disabled != true, let sourceDrag = source.node.gestures?.draggable else { return actions }
        for dz in dropZones where !dz.disabled {
            guard let positions = dz.zone.positions else { continue }
            if let excluded = sourceDrag.excludeTargetId, !excluded.isEmpty, dz.id == excluded { continue }
            guard let container = positionContainer(dz.id, positions),
                  positionItems(container).contains(where: { $0 === m }) else { continue }
            let dropID = dz.id
            for after in [false, true] {
                let name = Self.spokenName(after ? positions.afterLabel : positions.beforeLabel) ?? (after ? "Drop after" : "Drop before")
                actions.append(UIAccessibilityCustomAction(name: name) { [weak self] _ in
                    guard let self, self.active else { return false }
                    return self.dropPicked(on: dropID, besideID: id, after: after)
                })
            }
            break
        }
        return actions
    }

    /// Drops the picked-up node before or after an item. Internal so runtime
    /// checks can move a node without VoiceOver.
    @discardableResult
    func dropPicked(on dropID: String, besideID: String, after: Bool) -> Bool {
        let picked = pickedUpID
        pickedUpID = nil
        defer { refreshAccessibility() }
        guard let picked, let source = mountedByID[picked], source.node.disabled != true,
              let src = source.node.gestures?.draggable,
              let target = dropZones.first(where: { $0.id == dropID }), !target.disabled,
              let positions = target.zone.positions, let container = positionContainer(dropID, positions) else { return false }
        let others = positionItems(container).map { $0.node.id ?? "" }.filter { $0 != picked }
        guard let place = others.firstIndex(of: besideID),
              let slot = boardSlot(dropID: dropID, zone: target.zone, source: source.rootView, point: nil, index: place + (after ? 1 : 0)) else { return false }
        commitPositional(src, dropID: dropID, zone: target.zone, source: source.rootView, slot: slot)
        return true
    }

    /// Picks a node up, or puts it back with nil, as its Move action does. For tests.
    func pickUp(nodeID: String?) {
        pickedUpID = nodeID
        refreshAccessibility()
    }

    // MARK: - Reading place

    /// The screen sets this when an earlier page can load: rows added above the
    /// very top then keep the top row in place too.
    var keepsPlaceAtTop = false

    /// The area whose place is kept: the tree's own vertical scroll when it
    /// scrolls, otherwise the screen's scroll around the tree.
    private func readingScrollView() -> UIScrollView? {
        if let own = primaryVerticalScrollView, own.contentSize.height > own.bounds.height + 1 { return own }
        var ancestor = superview
        while let view = ancestor {
            if let scroll = view as? UIScrollView { return scroll }
            ancestor = view.superview
        }
        return primaryVerticalScrollView
    }

    private func readingTop(of view: UIView, in scroll: UIScrollView) -> CGFloat {
        view.convert(view.bounds, to: scroll).minY - (scroll.contentOffset.y + scroll.adjustedContentInset.top)
    }

    /// What was on screen before the tree changes: every mounted node's distance
    /// from the area's top, and the order of the tree's nodes.
    private struct ReadingPlace {
        let scroll: UIScrollView
        let ids: [String]
        let tops: [Double]
        let heights: [Double]
        let viewportHeight: Double
        let order: [String]
    }

    private static func nodeOrder(_ tree: MobileViewNode?) -> [String] {
        guard let tree else { return [] }
        var order: [String] = []
        var stack = [tree]
        while let node = stack.popLast() {
            if let id = node.id, !id.isEmpty { order.append(id) }
            stack.append(contentsOf: (node.children ?? []).reversed())
        }
        return order
    }

    /// A node shown early in a dropped place is about to go back, so it marks nothing.
    private func captureReadingPlace() -> ReadingPlace? {
        guard let scroll = readingScrollView(), scroll.bounds.height > 0 else { return nil }
        // At the very top new rows above should show, unless they are an earlier page.
        if scroll.contentOffset.y + scroll.adjustedContentInset.top <= 0.5 && !keepsPlaceAtTop { return nil }
        var ids: [String] = []
        var tops: [Double] = []
        var heights: [Double] = []
        for (id, mounted) in mountedByID {
            let view = mounted.rootView
            if view === scroll || mounted.innerView === scroll || view.isHidden || !view.isDescendant(of: scroll) { continue }
            if let placed = pendingPlacement?.view, view.isDescendant(of: placed) { continue }
            ids.append(id)
            tops.append(Double(readingTop(of: view, in: scroll)))
            heights.append(Double(view.bounds.height))
        }
        let inset = scroll.adjustedContentInset
        return ReadingPlace(scroll: scroll, ids: ids, tops: tops, heights: heights,
                            viewportHeight: Double(scroll.bounds.height - inset.top - inset.bottom), order: Self.nodeOrder(currentTree))
    }

    /// Scrolls so the first visible node that kept its order is where it was:
    /// rows added above it, or rows above that changed height, leave what is on
    /// screen in place. A node that moved elsewhere does not take the reader along.
    private func restoreReadingPlace(_ place: ReadingPlace?) {
        guard let place else { return }
        let scroll = place.scroll
        let kept = MobileDragBoard.keptInOrder(before: place.order, after: Self.nodeOrder(currentTree))
        let rows = place.ids.indices.filter { kept.contains(place.ids[$0]) && mountedByID[place.ids[$0]]?.rootView.isDescendant(of: scroll) == true }
        guard let anchor = MobileDragBoard.anchorIndex(tops: rows.map { place.tops[$0] }, heights: rows.map { place.heights[$0] },
                                                       viewportHeight: place.viewportHeight),
              let mounted = mountedByID[place.ids[rows[anchor]]] else { return }
        // New rows do not mark the scroll view itself, and its old frames would be read.
        scroll.setNeedsLayout()
        scroll.layoutIfNeeded()
        let delta = readingTop(of: mounted.rootView, in: scroll) - CGFloat(place.tops[rows[anchor]])
        guard abs(delta) >= 0.5 else { return }
        let inset = scroll.adjustedContentInset
        let highest = max(-inset.top, scroll.contentSize.height + inset.bottom - scroll.bounds.height)
        var offset = scroll.contentOffset
        offset.y = min(highest, max(-inset.top, offset.y + delta))
        scroll.setContentOffset(offset, animated: false)
    }

    /// Scrolls a node to the top or the center of its scroll area, and outer
    /// or sideways areas far enough to show it. False when the node is not mounted.
    @discardableResult
    func reveal(nodeID: String, position: String?, highlight: Bool, tint: UIColor?) -> Bool {
        guard active, let mounted = mountedByID[nodeID] else { return false }
        layoutIfNeeded()
        let view = mounted.rootView
        var aligned = false
        var ancestor = view.superview
        while let current = ancestor {
            ancestor = current.superview
            guard let scroll = current as? UIScrollView else { continue }
            scroll.layoutIfNeeded()
            let frame = view.convert(view.bounds, to: scroll)
            let inset = scroll.adjustedContentInset
            let lowest = -inset.top
            let highest = max(lowest, scroll.contentSize.height + inset.bottom - scroll.bounds.height)
            if !aligned, highest - lowest > 0.5 {
                let delta = MobileDragBoard.revealDelta(position: position, itemTop: Double(readingTop(of: view, in: scroll)),
                                                        itemHeight: Double(frame.height),
                                                        viewportHeight: Double(scroll.bounds.height - inset.top - inset.bottom))
                var offset = scroll.contentOffset
                offset.y = min(highest, max(lowest, offset.y + CGFloat(delta)))
                scroll.setContentOffset(offset, animated: false)
                aligned = true
            } else {
                scroll.scrollRectToVisible(frame, animated: false)
            }
        }
        if highlight {
            Self.flashHighlight(view, tint: tint, reduceMotion: reducesMotion())
        }
        return true
    }

    /// Tints a view briefly after a ScrollTo. With Reduce Motion the tint
    /// appears and leaves without a fade.
    static func flashHighlight(_ view: UIView, tint: UIColor?, reduceMotion: Bool) {
        let wash = UIView(frame: view.bounds)
        wash.backgroundColor = (tint ?? .systemBlue).withAlphaComponent(0.24)
        wash.isUserInteractionEnabled = false
        wash.isAccessibilityElement = false
        wash.accessibilityElementsHidden = true
        wash.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        wash.layer.cornerRadius = view.layer.cornerRadius
        view.addSubview(wash)
        if reduceMotion {
            DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { [weak wash] in wash?.removeFromSuperview() }
        } else {
            UIView.animate(withDuration: 0.7, delay: 0.8, options: [], animations: { wash.alpha = 0 },
                           completion: { _ in wash.removeFromSuperview() })
        }
    }

    // MARK: - VoiceOver actions

    /// Recomputes each styled or gestured node's accessibility after a reconcile:
    /// traits, VoiceOver drop and snap actions, and whether it is one element or
    /// a container that keeps nested controls reachable.
    private func refreshAccessibility() {
        for m in accessibleWrappers {
            guard let wrapper = m.rootView as? MobileInteractiveNodeView else { continue }
            let node = m.node
            let ownsState = !["button", "switch", "text-input", "slider", "picker"].contains(node.kind)
            wrapper.actionsDisabled = ownsState && node.disabled == true
            wrapper.accessibilitySelectedState = ownsState && node.checked == true
            var actions: [UIAccessibilityCustomAction] = []
            if !wrapper.actionsDisabled {
                if let src = node.gestures?.draggable {
                    actions += dropAccessibilityActions(src, from: wrapper)
                }
                actions += moveAccessibilityActions(m)
                if let motion = node.gestures?.motion {
                    actions += snapAccessibilityActions(m, motion: motion)
                }
                if let scrub = node.gestures?.onScrub {
                    actions += scrubAccessibilityActions(scrub)
                }
                if node.disabled != true, let swipe = node.gestures?.onSwipe {
                    let actionName = swipe.action.isEmpty ? "Swipe" : "Swipe: \(Self.spokenToken(swipe.action))"
                    actions.append(UIAccessibilityCustomAction(name: actionName) { [weak self, weak m] _ in
                        guard let self, self.active, let m, m.node.disabled != true,
                              m.node.gestures?.onSwipe == swipe else { return false }
                        if let haptic = swipe.haptic, !haptic.isEmpty { Self.fireHaptic(haptic) }
                        self.runLocal(swipe.localMutation)
                        if !swipe.action.isEmpty { self.onAction?(swipe.action, swipe.values ?? [:]) }
                        return true
                    })
                }
            }
            wrapper.hostAccessibilityActions = actions
        }
        for m in accessibleWrappers {
            (m.rootView as? MobileInteractiveNodeView)?.refreshAccessibility()
        }
    }

    /// One "Drop on" action per enabled drop zone, and a "Remove from" action
    /// when the source supports two-finger removal, so a drag needs no finger path.
    private func dropAccessibilityActions(_ src: MobileViewDragSource, from source: UIView) -> [UIAccessibilityCustomAction] {
        var actions: [UIAccessibilityCustomAction] = []
        for dz in dropZones where dz.view !== source && !dz.disabled {
            if let excluded = src.excludeTargetId, !excluded.isEmpty, dz.id == excluded { continue }
            let name = Self.spokenName(dz.zone.banner) ?? Self.spokenName(dz.view.accessibilityLabel) ?? Self.spokenToken(dz.id)
            let dropID = dz.id
            let modes = src.multiTouchRemove == true ? [false, true] : [false]
            for remove in modes {
                let title = remove ? "Remove from \(name)" : "Drop on \(name)"
                actions.append(UIAccessibilityCustomAction(name: title) { [weak self, weak source] _ in
                    guard let self, self.active, let target = self.dropZones.first(where: { $0.id == dropID }) else { return false }
                    // On a positional target this is a drop at its end.
                    if !remove, let slot = self.boardSlot(dropID: dropID, zone: target.zone, source: source, point: nil, index: nil) {
                        self.pickedUpID = nil
                        self.commitPositional(src, dropID: dropID, zone: target.zone, source: source, slot: slot)
                        return true
                    }
                    self.dispatchDrop(src, on: dropID, zone: target.zone, count: 1, remove: remove)
                    return true
                })
            }
        }
        return actions
    }

    /// One "Move to" action per snap point of a pan motion node.
    private func snapAccessibilityActions(_ m: MountedNode, motion: MobileViewMotion) -> [UIAccessibilityCustomAction] {
        guard motion.axis != "press", let snaps = motion.snapPoints else { return [] }
        let allowX = motion.axis == "x" || motion.axis == "both"
        let allowY = motion.axis == "y" || motion.axis == "both"
        return snaps.map { snap in
            UIAccessibilityCustomAction(name: "Move to \(Self.spokenToken(snap.id))") { [weak self, weak m] _ in
                guard let self, let m, self.active else { return false }
                let x = allowX ? CGFloat(snap.x ?? 0) : m.motionTX
                let y = allowY ? CGFloat(snap.y ?? 0) : m.motionTY
                self.settleMotion(m, motion: motion, x: x, y: y, snap: snap)
                UIAccessibility.post(notification: .layoutChanged, argument: m.rootView)
                return true
            }
        }
    }

    private func scrubAccessibilityActions(_ scrub: MobileViewScrubAction) -> [UIAccessibilityCustomAction] {
        var actions: [UIAccessibilityCustomAction] = []
        let step = max(1, scrub.step ?? 1)
        let fast = max(step, scrub.fastStep ?? 5)
        let label = Self.spokenName(scrub.label) ?? "value"
        let dispatchDelta: (Int) -> Bool = { [weak self] delta in
            guard let self, self.active else { return false }
            var next = scrub.initialValue + delta
            if let minV = scrub.minValue { next = max(minV, next) }
            if let maxV = scrub.maxValue { next = min(maxV, next) }
            let applied = next - scrub.initialValue
            guard applied != 0 else { return false }
            var vals = scrub.values ?? [:]
            vals["value"] = String(next)
            vals["delta"] = String(applied)
            self.onAction?(scrub.action, vals)
            return true
        }
        actions.append(UIAccessibilityCustomAction(name: "Increase \(label) by \(step)") { _ in dispatchDelta(step) })
        actions.append(UIAccessibilityCustomAction(name: "Decrease \(label) by \(step)") { _ in dispatchDelta(-step) })
        if fast != step {
            actions.append(UIAccessibilityCustomAction(name: "Increase \(label) by \(fast)") { _ in dispatchDelta(fast) })
            actions.append(UIAccessibilityCustomAction(name: "Decrease \(label) by \(fast)") { _ in dispatchDelta(-fast) })
        }
        if let tapHold = scrub.tapHoldAction, !tapHold.isEmpty {
            actions.append(UIAccessibilityCustomAction(name: "Set exact \(label)") { [weak self] _ in
                guard let self, self.active else { return false }
                self.onAction?(tapHold, scrub.tapHoldValues ?? [:])
                return true
            })
        }
        return actions
    }

    private static func spokenName(_ value: String?) -> String? {
        let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? nil : trimmed
    }

    /// Turns a wire token such as "seat_2" or "half-open" into spoken words.
    static func spokenToken(_ token: String) -> String {
        token.replacingOccurrences(of: "_", with: " ").replacingOccurrences(of: "-", with: " ")
    }

    /// Removes or restores repeating animations when the Reduce Motion setting changes.
    @objc func reduceMotionStatusDidChange() {
        guard active, let root = rootMounted else { return }
        refreshRepeatingAnimations(root)
    }

    private func refreshRepeatingAnimations(_ m: MountedNode) {
        if let anim = m.node.animation, anim.sequence?.isEmpty ?? true, Self.repeatingAnimationKeys[anim.kind] != nil {
            Self.repeatingAnimationKeys.values.forEach { m.rootView.layer.removeAnimation(forKey: $0) }
            if !reducesMotion() { applyAnimation(anim, to: m.rootView, nodeID: m.node.id) }
        }
        m.children.forEach(refreshRepeatingAnimations)
    }

    static let repeatingAnimationKeys = ["spin": "gofastr.view.spin", "flip-y": "gofastr.view.flipy", "pulse": "gofastr.view.pulse"]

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
        let showSwirl = src.swirlMultiply == true
        let showTap = src.tapMultiply == true
        dragPuckBadge.isHidden = !(showSwirl || showTap)
        dragPuckRing.isHidden = !showSwirl
        if showTap {
            dragPuckBadge.text = "×\(max(1, dragTapCount))"
            dragPuckBadge.backgroundColor = .black
            dragPuckBadge.textColor = tint
        } else if showSwirl {
            let sign = dragIsRemove ? "−" : "+"
            dragPuckBadge.text = "\(sign)\(swirlTracker.count)"
            dragPuckBadge.backgroundColor = dragIsRemove ? .white : .black
            dragPuckBadge.textColor = dragIsRemove ? .systemRed : tint
        }
    }

    private func refreshDropHighlights(_ src: MobileViewDragSource) {
        let sign = dragIsRemove ? "−" : "+"
        let showSwirl = src.swirlMultiply == true
        let showTap = src.tapMultiply == true
        let tapCount = max(1, dragTapCount)
        for dz in dropZones {
            let active = dz.id == hoveredDropID
            let tint = dragIsRemove ? UIColor.systemRed : Self.color(hex: src.previewTintHex ?? dz.zone.highlightTintHex ?? "#7AE038")
            dz.highlightView.layer.borderColor = tint.cgColor
            dz.highlightView.backgroundColor = tint.withAlphaComponent(0.22)
            dz.bannerLabel.backgroundColor = tint
            dz.bannerLabel.textColor = dragIsRemove ? .white : Self.contrastInk(for: tint)
            let customBanner = dragIsRemove ? (src.removeBanner ?? src.dropBanner) : src.dropBanner
            if let b = customBanner, !b.isEmpty {
                if showSwirl {
                    dz.bannerLabel.text = "  \(sign)\(swirlTracker.count) \(b)  "
                } else {
                    let resolved = b.replacingOccurrences(of: "{seat}", with: dz.zone.banner ?? "")
                    if showTap && tapCount > 1 {
                        dz.bannerLabel.text = "  \(tapCount)× \(resolved)  "
                    } else {
                        dz.bannerLabel.text = "  \(resolved)  "
                    }
                }
            } else if showSwirl {
                dz.bannerLabel.text = "  \(sign)\(swirlTracker.count) \(src.previewLabel ?? dz.zone.banner ?? "")  "
            } else if showTap && tapCount > 1 {
                dz.bannerLabel.text = "  \(tapCount)× \(src.previewLabel ?? dz.zone.banner ?? "")  "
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
        let rawSize = CGFloat(style?.size ?? 15)
        let size: CGFloat = rawSize > 0 ? rawSize : 15
        let weight: UIFont.Weight
        switch style?.weight {
        case "light": weight = .light
        case "medium": weight = .medium
        case "semibold": weight = .semibold
        case "bold": weight = .bold
        case "heavy": weight = .heavy
        default: weight = .regular
        }
        let baseFont: UIFont
        if style?.monospace == true {
            baseFont = .monospacedSystemFont(ofSize: size, weight: weight)
        } else if style?.tabular == true {
            baseFont = .monospacedDigitSystemFont(ofSize: size, weight: weight)
        } else {
            baseFont = .systemFont(ofSize: size, weight: weight)
        }
        let maxPt: CGFloat = size >= 36 ? size * 1.15 : min(size * 1.45, 40)
        label.font = UIFontMetrics.default.scaledFont(for: baseFont, maximumPointSize: maxPt)
        label.adjustsFontForContentSizeCategory = true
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

    private func applyAccessibility(_ view: UIView, inner: UIView, node: MobileViewNode) {
        // A slider, text input or picker is named by its visible label.
        let named = node.kind == "slider" || node.kind == "text-input" || node.kind == "picker"
        let label = Self.spokenName(node.accessibilityLabel) ?? (named ? Self.spokenName(node.label) : nil)
        // A wrapper keeps an explicit label and otherwise reads its visible
        // text children when VoiceOver asks, so later text changes stay current.
        view.accessibilityLabel = label
        view.accessibilityHint = Self.spokenName(node.accessibilityHint)
        if let id = node.accessibilityId ?? node.id { view.accessibilityIdentifier = id }
        if view !== inner, inner is UIButton || inner is UILabel {
            // A styled button or text is wrapped; the control itself is what VoiceOver focuses.
            inner.accessibilityLabel = label
            inner.accessibilityHint = view.accessibilityHint
        }
        if let image = inner as? MobileViewImageView {
            // A labeled image is an image; an unlabeled one is decoration.
            image.isAccessibilityElement = label != nil
            image.accessibilityElementsHidden = label == nil
            image.accessibilityLabel = label
            image.accessibilityTraits = label == nil ? [] : .image
        }
        if let vector = inner as? MobileVectorIconView {
            // A labeled vector is an image; an unlabeled one is decoration.
            vector.isAccessibilityElement = label != nil
            vector.accessibilityElementsHidden = label == nil
            vector.accessibilityLabel = label
            vector.accessibilityTraits = label == nil ? [] : .image
        }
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
                    if elapsed >= existing.delay + existing.duration || reducesMotion() {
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
                if reducesMotion() {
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
        if reducesMotion() {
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
            "add": "plus",
            "compose": "square.and.pencil", "info": "info.circle", "share": "square.and.arrow.up",
            "file": "doc.text", "photo": "photo", "audio": "waveform", "notes": "note.text",
            "settings": "gearshape", "refresh": "arrow.clockwise", "device": "iphone", "build": "shippingbox"
        ]
        return symbols[icon]
    }
}

// MARK: - Styled + Touch-Guarded Node Container

/// A button that also reacts to touches on the padding drawn around it.
private final class MobilePaddedButton: UIButton {
    var padding: MobileViewEdgeInsets?

    override func point(inside point: CGPoint, with event: UIEvent?) -> Bool {
        let leading = -CGFloat(padding?.leading ?? 0), trailing = -CGFloat(padding?.trailing ?? 0)
        let mirrored = effectiveUserInterfaceLayoutDirection == .rightToLeft
        return bounds.inset(by: UIEdgeInsets(
            top: -CGFloat(padding?.top ?? 0), left: mirrored ? trailing : leading,
            bottom: -CGFloat(padding?.bottom ?? 0), right: mirrored ? leading : trailing)).contains(point)
    }
}

private final class MobilePassthroughView: UIView {
    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        let hit = super.hitTest(point, with: event)
        return hit === self ? nil : hit
    }
}

/// A scroll view that lets a drag take over touches on controls while
/// keeping slider tracking and drawing gestures local to their views.
class MobileScrollView: UIScrollView {
    /// When true, scrolling stays disabled unless content overflows the scroll
    /// view's own bounds, preventing outer overlay scroll views from contending
    /// with nested inner scroll views when the overlay already fits on screen.
    var disableScrollWhenFitting = false
    /// Invoked with (oldHeight, newHeight) whenever bounds.height changes by
    /// more than 0.5pt after the scroll view has laid out with a non-zero height.
    var onBoundsHeightChange: ((CGFloat, CGFloat) -> Void)?
    /// Invoked at the end of every layout pass, when the content size and the
    /// viewport are known and nothing has been drawn yet.
    var onLayout: (() -> Void)?
    private var lastLayoutBoundsHeight: CGFloat = 0

    override init(frame: CGRect) {
        super.init(frame: frame)
        canCancelContentTouches = true
        delaysContentTouches = false
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override var contentSize: CGSize {
        didSet { updateScrollEnabledForFit() }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        updateScrollEnabledForFit()
        let currentHeight = bounds.height
        if currentHeight > 0 {
            let previousHeight = lastLayoutBoundsHeight
            lastLayoutBoundsHeight = currentHeight
            if previousHeight > 0, abs(currentHeight - previousHeight) > 0.5 {
                onBoundsHeightChange?(previousHeight, currentHeight)
            }
        }
        onLayout?()
    }

    private func updateScrollEnabledForFit() {
        guard disableScrollWhenFitting else { return }
        let overflows = contentSize.height > bounds.height + 1 || contentSize.width > bounds.width + 1
        guard isScrollEnabled != overflows else { return }
        isScrollEnabled = overflows
        if !overflows {
            let inset = adjustedContentInset
            setContentOffset(CGPoint(x: -inset.left, y: -inset.top), animated: false)
        }
    }

    override func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
        if gestureRecognizer === panGestureRecognizer {
            let point = gestureRecognizer.location(in: self)
            let delta = panGestureRecognizer.translation(in: self)
            let start = CGPoint(x: point.x - delta.x, y: point.y - delta.y)
            if hitsDrawingSurface(at: point) || hitsDragHandle(at: start) {
                return false
            }
        }
        return super.gestureRecognizerShouldBegin(gestureRecognizer)
    }

    func hitsDrawingSurface(at point: CGPoint) -> Bool {
        var hit = hitTest(point, with: nil)
        while let view = hit, view !== self {
            if view is MobileDrawOverlayView {
                return true
            }
            hit = view.superview
        }
        return false
    }

    func hitsDragHandle(at point: CGPoint) -> Bool {
        var hit = hitTest(point, with: nil)
        while let view = hit, view !== self {
            if (view.gestureRecognizers ?? []).contains(where: { ($0 as? MobileDragSourcePanRecognizer)?.isHandle == true }) {
                return true
            }
            hit = view.superview
        }
        return false
    }

    override func touchesShouldCancel(in view: UIView) -> Bool {
        if view is MobileDrawOverlayView || view is UISlider {
            return false
        }
        return view is UIControl || super.touchesShouldCancel(in: view)
    }
}

private final class MobileInteractiveNodeView: UIView {
    let contentHolder: UIView = MobilePassthroughView()
    var shouldIgnoreTap: (() -> Bool)?
    var hasVisualBackground = false
    var hasDragRecognizer = false
    var hasDragHandleRecognizer = false
    var hasMotionRecognizer = false
    var hasScrubRecognizer = false
    var hasSwipeRecognizer = false
    /// A pan motion with snap points, which VoiceOver reaches through "Move to" actions.
    var offersMotionActions = false
    var onPressChanged: ((Bool) -> Void)?
    var isMotionOpen: (() -> Bool)?
    var onCloseMotionTap: (() -> Bool)?
    /// Go ignores actions from a disabled node, so touches and VoiceOver do not send them.
    var actionsDisabled = false
    var accessibilitySelectedState = false
    /// Drop and snap actions the host builds after each reconcile.
    var hostAccessibilityActions: [UIAccessibilityCustomAction] = []
    private var explicitAccessibilityLabel: String?
    private var accessibilityProxy: MobileWrapperAccessibilityElement?

    private static func isInteractiveDescendant(_ view: UIView, stopAt ancestor: UIView) -> Bool {
        var cur: UIView? = view
        while let v = cur, v !== ancestor {
            if v is UIControl || v is UIScrollView { return true }
            if let node = v as? MobileInteractiveNodeView,
               node.tapAction != nil || node.holdAction != nil || node.multiTapAction != nil || node.hasDragRecognizer || node.hasMotionRecognizer || node.hasScrubRecognizer || node.hasSwipeRecognizer || node.hasDragHandleRecognizer {
                return true
            }
            if !(v.gestureRecognizers ?? []).isEmpty { return true }
            cur = v.superview
        }
        return false
    }

    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        let hit = super.hitTest(point, with: event)
        if tapAction != nil || holdAction != nil || multiTapAction != nil || hasDragRecognizer || hasMotionRecognizer || hasScrubRecognizer || hasSwipeRecognizer || hasDragHandleRecognizer {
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
    private var clipShape: String?
    private var fractionConstraints: [NSLayoutConstraint] = []
    /// Sizes this node to a share of its parent's width and height. The
    /// parent is known only once the node is mounted, so the constraints
    /// follow it in didMoveToSuperview.
    var sizeFractions: (width: CGFloat?, height: CGFloat?) = (nil, nil) {
        didSet { installFractionConstraints() }
    }

    override func didMoveToSuperview() {
        super.didMoveToSuperview()
        installFractionConstraints()
    }

    private func installFractionConstraints() {
        NSLayoutConstraint.deactivate(fractionConstraints)
        fractionConstraints.removeAll()
        guard let parent = superview else { return }
        // Below required, so a stack that fills its cross axis or a fixed
        // size keeps priority over the share.
        if let f = sizeFractions.width, f > 0 {
            let c = widthAnchor.constraint(equalTo: parent.widthAnchor, multiplier: f)
            c.priority = UILayoutPriority(999)
            fractionConstraints.append(c)
        }
        if let f = sizeFractions.height, f > 0 {
            let c = heightAnchor.constraint(equalTo: parent.heightAnchor, multiplier: f)
            c.priority = UILayoutPriority(999)
            fractionConstraints.append(c)
        }
        NSLayoutConstraint.activate(fractionConstraints)
    }

    private var tapAction: MobileViewAction?
    private var holdAction: MobileViewHoldAction?
    private var multiTapAction: MobileViewMultiTapAction?
    private var dispatch: ((String, [String: String], String?, MobileLocalMutation?) -> Void)?
    var onBeginHold: ((UITouch, MobileViewHoldAction) -> Void)?
    var onCancelHold: (() -> Bool)?
    private var touchStartPoint: CGPoint?
    private var multiTracker = MobileMultiTapTracker()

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

    func resetStyle() {
        blurView?.removeFromSuperview()
        blurView = nil
        gradientBgLayer?.removeFromSuperlayer()
        gradientBgLayer = nil
        borderGradientLayer?.removeFromSuperlayer()
        borderGradientLayer = nil
        borderMaskLayer = nil
        backgroundColor = .clear
        hasVisualBackground = false
        layer.borderColor = nil
        layer.borderWidth = 0
        layer.cornerRadius = 0
        contentHolder.layer.cornerRadius = 0
        contentHolder.clipsToBounds = false
        hasShadow = false
        layer.shadowOpacity = 0
        layer.shadowPath = nil
        borderRadius = 0
        borderWidth = 0
        clipShape = nil
    }

    func applyStyle(_ s: MobileViewStyle) {
        borderRadius = CGFloat(s.border?.radius ?? 0)
        borderWidth = CGFloat(s.border?.width ?? 0)
        layer.cornerRadius = borderRadius
        layer.cornerCurve = .continuous
        contentHolder.layer.cornerRadius = borderRadius
        contentHolder.layer.cornerCurve = .continuous
        contentHolder.clipsToBounds = s.clipToBounds == true || (s.clipToBounds == nil && borderRadius > 0)
        if let shape = s.clipShape, !shape.isEmpty {
            clipShape = shape
            contentHolder.clipsToBounds = true
        }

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
        syncLayerGeometry()
        if bounds.isEmpty {
            setNeedsLayout()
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

    func applyDefaultShadow(color: UIColor, opacity: Float, radius: CGFloat, offset: CGSize) {
        hasShadow = true
        layer.shadowColor = color.cgColor
        layer.shadowOpacity = opacity
        layer.shadowRadius = radius
        layer.shadowOffset = offset
        syncLayerGeometry()
        if bounds.isEmpty {
            setNeedsLayout()
        }
    }

    private func syncLayerGeometry() {
        if clipShape == "circle" || clipShape == "capsule" {
            // Half the shorter side: a circle when square, a capsule otherwise.
            borderRadius = min(bounds.width, bounds.height) / 2
            layer.cornerRadius = borderRadius
            contentHolder.layer.cornerRadius = borderRadius
            blurView?.layer.cornerRadius = borderRadius
            gradientBgLayer?.cornerRadius = borderRadius
        }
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

    override func layoutSubviews() {
        super.layoutSubviews()
        syncLayerGeometry()
    }

    func clearTouchActions() {
        tapAction = nil
        holdAction = nil
        multiTapAction = nil
        dispatch = nil
        onBeginHold = nil
        onCancelHold = nil
        cancelPendingTouch()
        refreshAccessibility()
    }

    func configureTouchActions(tap: MobileViewAction?, hold: MobileViewHoldAction?, multiTap: MobileViewMultiTapAction? = nil, dispatch: @escaping (String, [String: String], String?, MobileLocalMutation?) -> Void) {
        self.tapAction = tap
        self.holdAction = hold
        self.multiTapAction = multiTap
        self.dispatch = dispatch
        refreshAccessibility()
    }

    // MARK: Accessibility

    /// Whether VoiceOver can act on this node: tap, hold, multi-tap, scrub, drag or snap.
    var providesAccessibilityActions: Bool {
        tapAction != nil || holdAction != nil || multiTapAction != nil || hasScrubRecognizer || hasDragRecognizer || hasSwipeRecognizer || offersMotionActions
    }

    /// The explicit label, or else the visible text of non-interactive
    /// descendants, read at the moment VoiceOver asks.
    override var accessibilityLabel: String? {
        get {
            if let explicitAccessibilityLabel { return explicitAccessibilityLabel }
            let texts = Self.accessibilityText(in: contentHolder)
            return texts.isEmpty ? nil : texts.joined(separator: ", ")
        }
        set {
            let trimmed = newValue?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            explicitAccessibilityLabel = trimmed.isEmpty ? nil : trimmed
        }
    }

    override var accessibilityElements: [Any]? {
        get {
            guard providesAccessibilityActions, !isAccessibilityElement, let proxy = accessibilityProxy else {
                return super.accessibilityElements
            }
            return [proxy] + Self.interactiveAccessibilityDescendants(in: contentHolder, includeTransparent: false)
        }
        set {
            super.accessibilityElements = newValue
        }
    }

    /// An actionable node with no nested controls is one VoiceOver element
    /// whose label reads its text children once. One with nested controls stays
    /// a container: a proxy element carries its own actions, followed by each
    /// visible nested control, so neither is hidden or read twice. Structural
    /// membership ignores transient alpha so controls animated in via ease-out
    /// or ViewMotion appear dynamically once visible without another reconcile.
    func refreshAccessibility() {
        var traits: UIAccessibilityTraits = []
        if tapAction != nil || holdAction != nil || multiTapAction != nil { traits.insert(.button) }
        if actionsDisabled { traits.insert(.notEnabled) }
        if accessibilitySelectedState { traits.insert(.selected) }
        var actions: [UIAccessibilityCustomAction] = []
        if !actionsDisabled {
            if let hold = holdAction, tapAction != nil {
                actions.append(UIAccessibilityCustomAction(name: "Hold") { [weak self] _ in
                    guard let self, !self.actionsDisabled else { return false }
                    self.dispatch?(hold.action, hold.values ?? [:], hold.haptic, hold.localMutation)
                    return true
                })
            }
            if let multiTap = multiTapAction, tapAction != nil || holdAction != nil {
                let reqTouches = MobileMultiTapTracker.requiredTouches(multiTap.touches)
                let customLabel = multiTap.accessibilityLabel?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                let actionName = customLabel.isEmpty ? "\(reqTouches)-finger tap" : customLabel
                actions.append(UIAccessibilityCustomAction(name: actionName) { [weak self] _ in
                    guard let self, !self.actionsDisabled else { return false }
                    self.dispatch?(multiTap.action, multiTap.values ?? [:], multiTap.haptic, multiTap.localMutation)
                    return true
                })
            }
            actions += hostAccessibilityActions
        }
        guard providesAccessibilityActions else {
            isAccessibilityElement = false
            accessibilityElements = nil
            accessibilityTraits = []
            accessibilityCustomActions = nil
            accessibilityProxy = nil
            return
        }
        let structuralNested = Self.interactiveAccessibilityDescendants(in: contentHolder, includeTransparent: true)
        if structuralNested.isEmpty {
            accessibilityProxy = nil
            accessibilityElements = nil
            isAccessibilityElement = true
            accessibilityTraits = traits
            accessibilityCustomActions = actions.isEmpty ? nil : actions
            return
        }
        isAccessibilityElement = false
        accessibilityTraits = []
        accessibilityCustomActions = nil
        let proxy = accessibilityProxy ?? MobileWrapperAccessibilityElement(owner: self)
        proxy.accessibilityTraits = traits
        proxy.accessibilityCustomActions = actions.isEmpty ? nil : actions
        proxy.accessibilityIdentifier = accessibilityIdentifier
        proxy.accessibilityHint = accessibilityHint
        accessibilityProxy = proxy
        accessibilityElements = nil
    }

    static func isAccessibilityHidden(_ view: UIView, ignoreAlpha: Bool = false) -> Bool {
        view.isHidden || (!ignoreAlpha && view.alpha < 0.01) || view.accessibilityElementsHidden
    }

    /// Controls, scroll views, component slots and actionable nodes keep their own VoiceOver stops.
    static func isInteractiveForAccessibility(_ view: UIView) -> Bool {
        if view is UIControl || view is UIScrollView || view is MobileComponentViews { return true }
        if let node = view as? MobileInteractiveNodeView { return node.providesAccessibilityActions }
        return false
    }

    static func interactiveAccessibilityDescendants(in view: UIView, includeTransparent: Bool = false) -> [UIView] {
        var out: [UIView] = []
        for sub in view.subviews where !isAccessibilityHidden(sub, ignoreAlpha: includeTransparent) {
            if isInteractiveForAccessibility(sub) {
                out.append(sub)
            } else {
                out.append(contentsOf: interactiveAccessibilityDescendants(in: sub, includeTransparent: includeTransparent))
            }
        }
        return out
    }

    /// Labels of visible, non-interactive descendants in reading order.
    static func accessibilityText(in view: UIView) -> [String] {
        var out: [String] = []
        for sub in view.subviews where !isAccessibilityHidden(sub) && !isInteractiveForAccessibility(sub) {
            // UILabel reads its text directly: its default accessibility label
            // exists only once the system loads accessibility support.
            let leaf: String?? = (sub as? UILabel).map { $0.accessibilityLabel ?? $0.text }
                ?? (sub.isAccessibilityElement ? .some(sub.accessibilityLabel) : nil)
            if let leaf {
                if let label = leaf?.trimmingCharacters(in: .whitespacesAndNewlines), !label.isEmpty {
                    out.append(label)
                }
            } else {
                out.append(contentsOf: accessibilityText(in: sub))
            }
        }
        return out
    }

    override func accessibilityActivate() -> Bool {
        if actionsDisabled { return false }
        if let tap = tapAction {
            dispatch?(tap.action, tap.values ?? [:], tap.haptic, tap.localMutation)
            return true
        }
        if let hold = holdAction {
            dispatch?(hold.action, hold.values ?? [:], hold.haptic, hold.localMutation)
            return true
        }
        if let multiTap = multiTapAction {
            dispatch?(multiTap.action, multiTap.values ?? [:], multiTap.haptic, multiTap.localMutation)
            return true
        }
        return super.accessibilityActivate()
    }

    func cancelPendingTouch() {
        touchStartPoint = nil
        multiTracker.reset()
    }

    private func tracked(_ touches: Set<UITouch>) -> [(ObjectIdentifier, CGPoint)] {
        touches.map { (ObjectIdentifier($0), $0.location(in: self)) }
    }

    private func showPressFlash(hex: String) {
        // The press flash is an opacity fade, the Reduce Motion substitute
        // for movement, and is never a VoiceOver element.
        let flash = UIView(frame: bounds)
        flash.isUserInteractionEnabled = false
        flash.isAccessibilityElement = false
        flash.accessibilityElementsHidden = true
        flash.backgroundColor = MobileViewTreeHost.color(hex: hex)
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

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        // Dismiss the software keyboard when touching outside text inputs (including other form controls).
        if let touchView = touches.first?.view, !(touchView is UITextField || touchView is UITextView) {
            window?.endEditing(true)
        }
        if onPressChanged != nil {
            onPressChanged?(true)
        }
        guard tapAction != nil || holdAction != nil || multiTapAction != nil || isMotionOpen?() == true,
              shouldIgnoreTap?() != true,
              let firstTouch = touches.first else {
            super.touchesBegan(touches, with: event)
            return
        }
        // A disabled node still owns its touches, so a tappable parent does not act on them.
        if actionsDisabled { return }

        let joining = !multiTracker.isEmpty
        multiTracker.begin(tracked(touches), at: CACurrentMediaTime(), multiTap: multiTapAction != nil)

        if multiTapAction != nil && multiTracker.maxTouches >= 2 {
            // Once a second finger joins a multi-tap node, cancel any pending 1-finger tap or hold.
            if onCancelHold?() == true {
                multiTracker.holdFired = true
            }
            touchStartPoint = nil
            return
        }
        // Without OnMultiTap a finger that joins a touch neither restarts the hold nor moves the tap.
        if joining { return }

        guard tapAction != nil || holdAction != nil || isMotionOpen?() == true else {
            return
        }
        let pt = firstTouch.location(in: self)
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
            showPressFlash(hex: flashHex)
        }
        touchStartPoint = pt
        if let hold = holdAction {
            onBeginHold?(firstTouch, hold)
        }
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        if shouldIgnoreTap?() == true {
            _ = onCancelHold?()
            cancelPendingTouch()
            return
        }
        multiTracker.move(tracked(touches), limit: MobileMultiTapTracker.movementLimit(dragCancelPt: holdAction?.dragCancelPt))
        if multiTapAction != nil, (gestureRecognizers ?? []).contains(where: { $0 is UIPanGestureRecognizer && ($0.state == .began || $0.state == .changed) }) {
            // A touch that has started a drag or motion pan is not a multi-tap.
            multiTracker.abandon()
        }
        if let start = touchStartPoint, let touch = touches.first {
            let pt = touch.location(in: self)
            let limit = CGFloat(holdAction?.dragCancelPt ?? 20.0)
            if hypot(pt.x - start.x, pt.y - start.y) > limit {
                _ = onCancelHold?()
                touchStartPoint = nil
            }
        }
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
        let lifted = touches.map { ObjectIdentifier($0) }
        guard multiTracker.end(lifted) else {
            return
        }
        if onPressChanged != nil {
            onPressChanged?(false)
        }
        let holdHadFired = onCancelHold?() ?? false
        let ignored = shouldIgnoreTap?() == true
        let shouldFireTap = !ignored && !holdHadFired && !multiTracker.holdFired && touchStartPoint != nil
        let tap = tapAction
        let multiTap = multiTapAction
        let wasMultiTouch = multiTracker.maxTouches >= 2
        let fireMulti = multiTap != nil && multiTracker.shouldFire(touches: multiTap?.touches, at: CACurrentMediaTime(), holdFired: holdHadFired, ignored: ignored)
        cancelPendingTouch()

        if let multiTap, wasMultiTouch {
            if fireMulti {
                if let flashHex = multiTap.flashHex, !flashHex.isEmpty {
                    showPressFlash(hex: flashHex)
                }
                dispatch?(multiTap.action, multiTap.values ?? [:], multiTap.haptic, multiTap.localMutation)
            }
            return
        }
        if shouldFireTap, onCloseMotionTap?() == true {
            return
        }
        if shouldFireTap, let tap {
            dispatch?(tap.action, tap.values ?? [:], tap.haptic, tap.localMutation)
        }
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
        let cancelled = touches.map { ObjectIdentifier($0) }
        if multiTracker.cancel(cancelled) {
            if onPressChanged != nil {
                onPressChanged?(false)
            }
            _ = onCancelHold?()
            cancelPendingTouch()
        } else {
            _ = onCancelHold?()
            touchStartPoint = nil
        }
    }
}

/// Finger bookkeeping and the fire decision for `OnMultiTap`. It holds no
/// `UITouch`, so runtime checks drive it with plain identifiers, points and
/// times. A multi-tap fires when the last finger lifts, if enough fingers
/// landed, none moved past the slop, no touch was cancelled, no hold fired,
/// no gesture cooldown applies, and the touch lasted at most 0.45 s.
struct MobileMultiTapTracker {
    static let window: CFTimeInterval = 0.45

    private(set) var starts: [ObjectIdentifier: CGPoint] = [:]
    private(set) var maxTouches = 0
    private(set) var movedTooFar = false
    private(set) var startTime: CFTimeInterval = 0
    /// Set when a hold had already fired as a second finger landed.
    var holdFired = false

    var isEmpty: Bool { starts.isEmpty }

    /// The finger count a multi-tap needs: `touches` clamped to 2...4, default 2.
    static func requiredTouches(_ touches: Int?) -> Int {
        max(2, min(4, touches ?? 2))
    }

    /// How far a finger may move, in points, before the touch is no longer a multi-tap.
    static func movementLimit(dragCancelPt: Double?) -> CGFloat {
        max(24.0, CGFloat(dragCancelPt ?? 20.0))
    }

    /// Records fingers that land. The first finger of a touch starts a new
    /// gesture. Without `OnMultiTap` only that first finger is tracked.
    mutating func begin(_ touches: [(ObjectIdentifier, CGPoint)], at time: CFTimeInterval, multiTap: Bool) {
        if starts.isEmpty {
            startTime = time
            maxTouches = 0
            movedTooFar = false
            holdFired = false
        }
        for (id, point) in touches {
            if !multiTap && !starts.isEmpty { break }
            starts[id] = point
        }
        maxTouches = max(maxTouches, starts.count)
    }

    mutating func move(_ touches: [(ObjectIdentifier, CGPoint)], limit: CGFloat) {
        for (id, point) in touches {
            if let start = starts[id], hypot(point.x - start.x, point.y - start.y) > limit {
                movedTooFar = true
            }
        }
    }

    /// Ends the multi-tap for the rest of this touch, as when a drag has started.
    mutating func abandon() {
        movedTooFar = true
    }

    /// Removes lifted fingers and reports whether none remain.
    mutating func end(_ ids: [ObjectIdentifier]) -> Bool {
        for id in ids {
            starts.removeValue(forKey: id)
        }
        return starts.isEmpty
    }

    /// Removes cancelled fingers, which ends the multi-tap, and reports whether none remain.
    mutating func cancel(_ ids: [ObjectIdentifier]) -> Bool {
        movedTooFar = true
        return end(ids)
    }

    mutating func reset() {
        starts.removeAll()
        maxTouches = 0
        movedTooFar = false
        holdFired = false
        startTime = 0
    }

    /// Whether lifting the last finger at `time` fires a multi-tap that needs `touches` fingers.
    func shouldFire(touches: Int?, at time: CFTimeInterval, holdFired holdHadFired: Bool, ignored: Bool) -> Bool {
        let elapsed = startTime > 0 ? time - startTime : 0
        return !ignored && !holdHadFired && !holdFired && !movedTooFar
            && maxTouches >= Self.requiredTouches(touches) && elapsed <= Self.window
    }
}

/// Stands in for an actionable wrapper that also contains controls, so
/// VoiceOver reaches the wrapper's own tap, hold, drop and snap actions
/// without hiding the nested controls.
private final class MobileWrapperAccessibilityElement: UIAccessibilityElement {
    private weak var owner: MobileInteractiveNodeView?

    init(owner: MobileInteractiveNodeView) {
        self.owner = owner
        super.init(accessibilityContainer: owner)
    }

    override var accessibilityLabel: String? {
        get { owner?.accessibilityLabel }
        set {}
    }

    override var accessibilityFrame: CGRect {
        get {
            guard let owner else { return .zero }
            return UIAccessibility.convertToScreenCoordinates(owner.bounds, in: owner)
        }
        set {}
    }

    override func accessibilityActivate() -> Bool {
        owner?.accessibilityActivate() ?? false
    }
}

final class MobileDragSourcePanRecognizer: UIPanGestureRecognizer, UIGestureRecognizerDelegate {
    var source: MobileViewDragSource
    weak var dragSourceView: UIView?
    let isHandle: Bool

    init(source: MobileViewDragSource, dragSourceView: UIView? = nil, isHandle: Bool = false, target: Any?, action: Selector?) {
        self.source = source
        self.dragSourceView = dragSourceView
        self.isHandle = isHandle
        super.init(target: target, action: action)
        if isHandle { delegate = self }
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldBeRequiredToFailBy otherGestureRecognizer: UIGestureRecognizer) -> Bool {
        guard isHandle else { return false }
        if otherGestureRecognizer is UIScreenEdgePanGestureRecognizer { return false }
        return otherGestureRecognizer is UIPanGestureRecognizer || otherGestureRecognizer is MobileDragSourceHoldRecognizer
    }
}

final class MobileDragSourceHoldRecognizer: UILongPressGestureRecognizer {
    let source: MobileViewDragSource
    init(source: MobileViewDragSource, target: Any?, action: Selector?) {
        self.source = source
        super.init(target: target, action: action)
    }
}

private final class MobileMotionPanRecognizer: UIPanGestureRecognizer, UIGestureRecognizerDelegate {
    weak var mounted: MobileViewTreeHost.MountedNode?
    let motion: MobileViewMotion
    init(mounted: MobileViewTreeHost.MountedNode, motion: MobileViewMotion, target: Any?, action: Selector?) {
        self.mounted = mounted
        self.motion = motion
        super.init(target: target, action: action)
        delegate = self
    }

    func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
        guard mounted?.node.disabled != true else { return false }
        let v = velocity(in: view)
        switch motion.axis {
        case "x":
            if abs(v.x) <= abs(v.y) * 1.15 { return false }
            // Preserve the system back-swipe along the leading screen edge when closed.
            let initX: CGFloat = motion.initialSnapId.flatMap { id in
                motion.snapPoints?.first(where: { $0.id == id })?.x.map { CGFloat($0) }
            } ?? 0
            let isClosed = abs((mounted?.motionTX ?? 0) - initX) < 1
            if isClosed, let win = view?.window {
                let rtl = (view?.effectiveUserInterfaceLayoutDirection == .rightToLeft)
                let locX = location(in: win).x
                if (!rtl && v.x > 0 && locX < 28) || (rtl && v.x < 0 && win.bounds.width - locX < 28) {
                    return false
                }
            }
            return true
        case "y":
            return abs(v.y) > abs(v.x) * 1.15
        default:
            return true
        }
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldBeRequiredToFailBy otherGestureRecognizer: UIGestureRecognizer) -> Bool {
        guard motion.axis == "x", let scroll = otherGestureRecognizer.view as? UIScrollView,
              otherGestureRecognizer === scroll.panGestureRecognizer else { return false }
        return !(scroll.contentSize.width > scroll.bounds.width + 1)
    }
}

private final class MobileScrubLongPressRecognizer: UILongPressGestureRecognizer {
    weak var mounted: MobileViewTreeHost.MountedNode?
    var scrub: MobileViewScrubAction

    init(mounted: MobileViewTreeHost.MountedNode, scrub: MobileViewScrubAction, target: Any?, action: Selector?) {
        self.mounted = mounted
        self.scrub = scrub
        super.init(target: target, action: action)
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        if let view, let touch = touches.first {
            let frac = CGFloat(scrub.centerFraction ?? 0)
            if frac > 0 && frac < 1 && view.bounds.width > 0 {
                let pt = touch.location(in: view)
                let half = view.bounds.width * frac * 0.5
                if abs(pt.x - view.bounds.midX) > half {
                    state = .failed
                    return
                }
            }
        }
        super.touchesBegan(touches, with: event)
    }
}

private final class MobileScrubPanRecognizer: UIPanGestureRecognizer {
    weak var mounted: MobileViewTreeHost.MountedNode?
    var scrub: MobileViewScrubAction

    init(mounted: MobileViewTreeHost.MountedNode, scrub: MobileViewScrubAction, target: Any?, action: Selector?) {
        self.mounted = mounted
        self.scrub = scrub
        super.init(target: target, action: action)
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        if let view, let touch = touches.first {
            let frac = CGFloat(scrub.centerFraction ?? 0)
            if frac > 0 && frac < 1 && view.bounds.width > 0 {
                let pt = touch.location(in: view)
                let half = view.bounds.width * frac * 0.5
                if abs(pt.x - view.bounds.midX) > half {
                    state = .failed
                    return
                }
            }
        }
        super.touchesBegan(touches, with: event)
    }
}

private final class MobileSwipeGestureRecognizer: UISwipeGestureRecognizer, UIGestureRecognizerDelegate {
    weak var mounted: MobileViewTreeHost.MountedNode?
    var swipe: MobileViewSwipeAction

    init(mounted: MobileViewTreeHost.MountedNode, swipe: MobileViewSwipeAction, target: Any?, action: Selector?) {
        self.mounted = mounted
        self.swipe = swipe
        super.init(target: target, action: action)
        delegate = self
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith otherGestureRecognizer: UIGestureRecognizer) -> Bool {
        if otherGestureRecognizer is MobileViewTouchCountRecognizer || otherGestureRecognizer is MobileSwipeGestureRecognizer {
            return true
        }
        if (direction == .left || direction == .right),
           let scroll = otherGestureRecognizer.view as? UIScrollView,
           otherGestureRecognizer === scroll.panGestureRecognizer,
           !(scroll.contentSize.width > scroll.bounds.width + 1) {
            return true
        }
        return false
    }
}

/// Sleek frosted-obsidian vertical gauge anchored along the trailing (right)
/// edge of a scrubbed node, with a live value/delta readout pill.
private final class MobileScrubGaugeOverlay: UIView {
    private let track = UIView()
    private let upFill = UIView()
    private let downFill = UIView()
    private let centerTick = UIView()
    private let upGlyph = UILabel()
    private let downGlyph = UILabel()
    private let thumb = UIView()
    private let readoutPill = UIView()
    private let valueLabel = UILabel()
    private let deltaLabel = UILabel()
    private let speedLabel = UILabel()
    private let accent: UIColor
    private var currentNorm: CGFloat = 0

    init(accent: UIColor, hasTapHold: Bool) {
        self.accent = accent
        super.init(frame: .zero)
        isUserInteractionEnabled = false
        isAccessibilityElement = false
        accessibilityElementsHidden = true

        track.backgroundColor = UIColor(red: 0.05, green: 0.06, blue: 0.10, alpha: 0.92)
        track.layer.cornerRadius = 18
        track.layer.cornerCurve = .continuous
        track.layer.borderWidth = 1.2
        track.layer.borderColor = UIColor.white.withAlphaComponent(0.24).cgColor
        track.layer.shadowColor = UIColor.black.cgColor
        track.layer.shadowOpacity = 0.65
        track.layer.shadowRadius = 12
        track.layer.shadowOffset = CGSize(width: 0, height: 4)
        track.clipsToBounds = false
        addSubview(track)

        upFill.backgroundColor = UIColor(red: 0.13, green: 0.77, blue: 0.37, alpha: 0.28)
        upFill.layer.cornerRadius = 14
        upFill.layer.cornerCurve = .continuous
        track.addSubview(upFill)

        downFill.backgroundColor = UIColor(red: 0.94, green: 0.27, blue: 0.27, alpha: 0.28)
        downFill.layer.cornerRadius = 14
        downFill.layer.cornerCurve = .continuous
        track.addSubview(downFill)

        centerTick.backgroundColor = UIColor.white.withAlphaComponent(0.45)
        centerTick.layer.cornerRadius = 1
        track.addSubview(centerTick)

        upGlyph.text = "+"
        upGlyph.font = .systemFont(ofSize: 15, weight: .heavy)
        upGlyph.textColor = UIColor(red: 0.53, green: 0.94, blue: 0.67, alpha: 1)
        upGlyph.textAlignment = .center
        track.addSubview(upGlyph)

        downGlyph.text = "−"
        downGlyph.font = .systemFont(ofSize: 15, weight: .heavy)
        downGlyph.textColor = UIColor(red: 0.99, green: 0.65, blue: 0.65, alpha: 1)
        downGlyph.textAlignment = .center
        track.addSubview(downGlyph)

        thumb.backgroundColor = accent
        thumb.layer.cornerRadius = 12
        thumb.layer.borderWidth = 2
        thumb.layer.borderColor = UIColor.white.cgColor
        thumb.layer.shadowColor = accent.cgColor
        thumb.layer.shadowOpacity = 0.85
        thumb.layer.shadowRadius = 8
        thumb.layer.shadowOffset = .zero
        track.addSubview(thumb)

        readoutPill.backgroundColor = UIColor(red: 0.06, green: 0.08, blue: 0.13, alpha: 0.95)
        readoutPill.layer.cornerRadius = 16
        readoutPill.layer.cornerCurve = .continuous
        readoutPill.layer.borderWidth = 1.2
        readoutPill.layer.borderColor = accent.withAlphaComponent(0.75).cgColor
        readoutPill.layer.shadowColor = UIColor.black.cgColor
        readoutPill.layer.shadowOpacity = 0.72
        readoutPill.layer.shadowRadius = 14
        readoutPill.layer.shadowOffset = CGSize(width: 0, height: 4)
        addSubview(readoutPill)

        valueLabel.font = .monospacedDigitSystemFont(ofSize: 30, weight: .heavy)
        valueLabel.textColor = .white
        valueLabel.textAlignment = .center
        valueLabel.adjustsFontSizeToFitWidth = true
        valueLabel.minimumScaleFactor = 0.55
        readoutPill.addSubview(valueLabel)

        deltaLabel.font = .monospacedDigitSystemFont(ofSize: 13, weight: .heavy)
        deltaLabel.textAlignment = .center
        readoutPill.addSubview(deltaLabel)

        speedLabel.font = .systemFont(ofSize: 9.5, weight: .heavy)
        speedLabel.textColor = UIColor(white: 0.72, alpha: 1)
        speedLabel.textAlignment = .center
        speedLabel.adjustsFontSizeToFitWidth = true
        speedLabel.minimumScaleFactor = 0.7
        speedLabel.text = hasTapHold ? "SLIDE ▲▼ · RELEASE KEYPAD" : "SLIDE ▲ ▼"
        readoutPill.addSubview(speedLabel)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func layoutSubviews() {
        super.layoutSubviews()
        let b = bounds
        let trackW: CGFloat = 36
        let maxTrackH = max(52, b.height - 8)
        let trackH = min(maxTrackH, max(72, b.height * 0.88))
        let trackX = max(4, b.width - trackW - 6)
        let trackY = (b.height - trackH) * 0.5
        track.frame = CGRect(x: trackX, y: trackY, width: trackW, height: trackH)

        let midY = trackH * 0.5
        centerTick.frame = CGRect(x: 7, y: midY - 1, width: trackW - 14, height: 2)
        upGlyph.frame = CGRect(x: 0, y: 4, width: trackW, height: 20)
        downGlyph.frame = CGRect(x: 0, y: trackH - 24, width: trackW, height: 20)

        let pillW = min(max(92, b.width - trackW - 24), 146)
        let pillH = min(76, max(54, b.height - 8))
        let pillX = max(6, min(trackX - pillW - 10, (b.width - pillW) * 0.5))
        let pillY = (b.height - pillH) * 0.5
        readoutPill.frame = CGRect(x: pillX, y: pillY, width: pillW, height: pillH)
        let compact = pillH < 66
        valueLabel.frame = CGRect(x: 8, y: compact ? 3 : 6, width: pillW - 16, height: compact ? 26 : 34)
        deltaLabel.frame = CGRect(x: 8, y: compact ? 29 : 40, width: pillW - 16, height: compact ? 14 : 17)
        speedLabel.frame = CGRect(x: 6, y: compact ? 43 : 58, width: pillW - 12, height: compact ? 11 : 14)

        positionThumbAndFills()
    }

    private func positionThumbAndFills() {
        let trackW = track.bounds.width
        let trackH = track.bounds.height
        let midY = trackH * 0.5
        let travel = max(12, midY - 22)
        let thumbY = midY - currentNorm * travel
        thumb.frame = CGRect(x: (trackW - 24) * 0.5, y: thumbY - 12, width: 24, height: 24)

        if currentNorm > 0.05 {
            let h = max(0, midY - thumbY)
            upFill.frame = CGRect(x: 4, y: thumbY, width: trackW - 8, height: h)
            downFill.frame = .zero
            let green = UIColor(red: 0.13, green: 0.77, blue: 0.37, alpha: 1)
            thumb.backgroundColor = green
            thumb.layer.shadowColor = green.cgColor
            track.layer.borderColor = green.withAlphaComponent(0.75).cgColor
        } else if currentNorm < -0.05 {
            let h = max(0, thumbY - midY)
            downFill.frame = CGRect(x: 4, y: midY, width: trackW - 8, height: h)
            upFill.frame = .zero
            let red = UIColor(red: 0.94, green: 0.27, blue: 0.27, alpha: 1)
            thumb.backgroundColor = red
            thumb.layer.shadowColor = red.cgColor
            track.layer.borderColor = red.withAlphaComponent(0.75).cgColor
        } else {
            upFill.frame = .zero
            downFill.frame = .zero
            thumb.backgroundColor = accent
            thumb.layer.shadowColor = accent.cgColor
            track.layer.borderColor = UIColor.white.withAlphaComponent(0.26).cgColor
        }
    }

    func update(value: Int, delta: Int, norm: CGFloat, speedText: String) {
        currentNorm = norm
        valueLabel.text = String(value)
        if delta > 0 {
            deltaLabel.text = "+\(delta)"
            deltaLabel.textColor = UIColor(red: 0.53, green: 0.94, blue: 0.67, alpha: 1)
        } else if delta < 0 {
            deltaLabel.text = "\(delta)"
            deltaLabel.textColor = UIColor(red: 0.99, green: 0.65, blue: 0.65, alpha: 1)
        } else {
            deltaLabel.text = "±0"
            deltaLabel.textColor = UIColor(white: 0.65, alpha: 1)
        }
        speedLabel.text = speedText
        positionThumbAndFills()
    }

    func animateIn(reducedMotion: Bool) {
        if reducedMotion {
            alpha = 1
            return
        }
        alpha = 0
        track.transform = CGAffineTransform(translationX: 16, y: 0).scaledBy(x: 0.85, y: 0.85)
        readoutPill.transform = CGAffineTransform(scaleX: 0.86, y: 0.86)
        UIView.animate(withDuration: 0.20, delay: 0, usingSpringWithDamping: 0.78, initialSpringVelocity: 0.5, options: [.beginFromCurrentState]) {
            self.alpha = 1
            self.track.transform = .identity
            self.readoutPill.transform = .identity
        }
    }

    func animateOutAndRemove() {
        UIView.animate(withDuration: 0.15, delay: 0, options: [.beginFromCurrentState, .curveEaseOut], animations: {
            self.alpha = 0
            self.track.transform = CGAffineTransform(translationX: 12, y: 0).scaledBy(x: 0.9, y: 0.9)
            self.readoutPill.transform = CGAffineTransform(scaleX: 0.9, y: 0.9)
        }, completion: { _ in
            self.removeFromSuperview()
        })
    }
}

private final class MobileViewTouchCountRecognizer: UIGestureRecognizer, UIGestureRecognizerDelegate {
    var onTouchCountChanged: ((Int) -> Void)?
    var onAdditionalTouchesBegan: ((Int) -> Void)?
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
        let prev = tracked.count
        tracked.formUnion(touches)
        let added = tracked.count - prev
        if prev >= 1 && added > 0 {
            onAdditionalTouchesBegan?(added)
        }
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
    private var rawPath: UIBezierPath
    private var strokeWidth: CGFloat

    init(pathData: String, color: UIColor, strokeWidth: CGFloat) {
        self.rawPath = Self.parseSVGPath(pathData)
        self.strokeWidth = strokeWidth
        super.init(frame: .zero)
        backgroundColor = .clear
        isUserInteractionEnabled = false
        applyColor(color, strokeWidth: strokeWidth)
        layer.addSublayer(shapeLayer)
    }

    func update(pathData: String, color: UIColor, strokeWidth: CGFloat) {
        self.rawPath = Self.parseSVGPath(pathData)
        self.strokeWidth = strokeWidth
        applyColor(color, strokeWidth: strokeWidth)
        setNeedsLayout()
    }

    private func applyColor(_ color: UIColor, strokeWidth: CGFloat) {
        if strokeWidth > 0 {
            shapeLayer.fillColor = UIColor.clear.cgColor
            shapeLayer.strokeColor = color.cgColor
            shapeLayer.lineCap = .round
            shapeLayer.lineJoin = .round
        } else {
            shapeLayer.fillColor = color.cgColor
            shapeLayer.strokeColor = nil
        }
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

// MARK: - Overlay layer

/// A view/v1 overlay shown above the whole view tree: a scrim and a panel
/// that slides up as a sheet, appears centered or at the top trailing
/// corner as a popover, or fills the screen. The overlay's place in the
/// tree holds only the hidden anchor. While open the layer is modal for
/// VoiceOver, and the scrim, Escape and VoiceOver's escape gesture send the
/// dismiss action when the overlay has one.
private final class MobileViewOverlayLayer: UIView {
    let anchor = UIView()
    let scrim = UIControl()
    let panel = MobileInteractiveNodeView()
    let scroll = MobileScrollView()
    let stack = UIStackView()
    let style: String
    private(set) var isOpen = false
    private var transition = 0
    private var dismissible = false
    private var stackInsets: [NSLayoutConstraint] = []
    private var centerMaxWidthConstraint: NSLayoutConstraint?
    var onDismiss: (() -> Bool)?
    var reducesMotion: () -> Bool = { false }

    init(style: String) {
        self.style = ["sheet", "center", "popover", "fullscreen"].contains(style) ? style : "sheet"
        super.init(frame: .zero)
        anchor.isHidden = true
        anchor.isUserInteractionEnabled = false
        anchor.accessibilityElementsHidden = true
        isHidden = true
        isUserInteractionEnabled = false
        accessibilityElementsHidden = true
        accessibilityViewIsModal = true

        scrim.translatesAutoresizingMaskIntoConstraints = false
        scrim.accessibilityLabel = "Dismiss"
        scrim.accessibilityTraits = .button
        scrim.addTarget(self, action: #selector(scrimTapped), for: .touchUpInside)
        addSubview(scrim)

        panel.translatesAutoresizingMaskIntoConstraints = false
        addSubview(panel)
        scroll.translatesAutoresizingMaskIntoConstraints = false
        scroll.alwaysBounceVertical = false
        scroll.contentInsetAdjustmentBehavior = .never
        scroll.disableScrollWhenFitting = true
        panel.contentHolder.addSubview(scroll)
        stack.axis = .vertical
        stack.translatesAutoresizingMaskIntoConstraints = false
        scroll.addSubview(stack)

        let safe = safeAreaLayoutGuide
        let panelSafe = panel.safeAreaLayoutGuide
        // Below UILabel's vertical compression resistance, so a panel at its
        // height limit scrolls instead of flattening its text.
        let hug = scroll.heightAnchor.constraint(equalTo: scroll.contentLayoutGuide.heightAnchor)
        hug.priority = UILayoutPriority(UILayoutPriority.defaultHigh.rawValue - 1)
        stackInsets = [
            stack.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor),
            stack.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor),
            scroll.contentLayoutGuide.trailingAnchor.constraint(equalTo: stack.trailingAnchor),
            scroll.contentLayoutGuide.bottomAnchor.constraint(equalTo: stack.bottomAnchor),
            scroll.frameLayoutGuide.widthAnchor.constraint(equalTo: stack.widthAnchor),
        ]
        var constraints: [NSLayoutConstraint] = [
            scrim.topAnchor.constraint(equalTo: topAnchor),
            scrim.leadingAnchor.constraint(equalTo: leadingAnchor),
            scrim.trailingAnchor.constraint(equalTo: trailingAnchor),
            scrim.bottomAnchor.constraint(equalTo: bottomAnchor),
            scroll.topAnchor.constraint(equalTo: panelSafe.topAnchor),
            scroll.leadingAnchor.constraint(equalTo: panelSafe.leadingAnchor),
            scroll.trailingAnchor.constraint(equalTo: panelSafe.trailingAnchor),
            scroll.bottomAnchor.constraint(equalTo: panelSafe.bottomAnchor),
            hug,
        ] + stackInsets
        func preferred(_ c: NSLayoutConstraint) -> NSLayoutConstraint {
            c.priority = UILayoutPriority(999)
            return c
        }
        switch self.style {
        case "center":
            let maxWidth = panel.widthAnchor.constraint(lessThanOrEqualToConstant: Self.centerMaxWidth(for: traitCollection))
            centerMaxWidthConstraint = maxWidth
            constraints += [
                panel.centerXAnchor.constraint(equalTo: centerXAnchor),
                panel.centerYAnchor.constraint(equalTo: safe.centerYAnchor),
                maxWidth,
                preferred(panel.widthAnchor.constraint(equalTo: safe.widthAnchor, constant: -32)),
                panel.leadingAnchor.constraint(greaterThanOrEqualTo: safe.leadingAnchor, constant: 16),
                panel.topAnchor.constraint(greaterThanOrEqualTo: safe.topAnchor, constant: 16),
                panel.bottomAnchor.constraint(lessThanOrEqualTo: safe.bottomAnchor, constant: -16),
            ]
        case "popover":
            constraints += [
                panel.topAnchor.constraint(equalTo: safe.topAnchor, constant: 8),
                panel.trailingAnchor.constraint(equalTo: safe.trailingAnchor, constant: -8),
                preferred(panel.widthAnchor.constraint(equalToConstant: 320)),
                panel.leadingAnchor.constraint(greaterThanOrEqualTo: safe.leadingAnchor, constant: 8),
                panel.bottomAnchor.constraint(lessThanOrEqualTo: safe.bottomAnchor, constant: -8),
            ]
        case "fullscreen":
            constraints += [
                panel.topAnchor.constraint(equalTo: topAnchor),
                panel.leadingAnchor.constraint(equalTo: leadingAnchor),
                panel.trailingAnchor.constraint(equalTo: trailingAnchor),
                panel.bottomAnchor.constraint(equalTo: bottomAnchor),
            ]
        default: // "sheet"
            constraints += [
                panel.bottomAnchor.constraint(equalTo: bottomAnchor),
                panel.centerXAnchor.constraint(equalTo: centerXAnchor),
                panel.widthAnchor.constraint(lessThanOrEqualToConstant: 720),
                panel.widthAnchor.constraint(lessThanOrEqualTo: widthAnchor),
                preferred(panel.widthAnchor.constraint(equalTo: widthAnchor)),
                panel.heightAnchor.constraint(lessThanOrEqualTo: heightAnchor, multiplier: 0.9),
                panel.topAnchor.constraint(greaterThanOrEqualTo: safe.topAnchor, constant: 8),
            ]
        }
        NSLayoutConstraint.activate(constraints)
        applyPanelStyle(nil)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(_ node: MobileViewNode) {
        scrim.backgroundColor = MobileViewTreeHost.color(hex: node.backdropHex ?? "#00000066")
        dismissible = !(node.dismissAction ?? "").isEmpty || node.dismissLocalMutation != nil
        scrim.isAccessibilityElement = dismissible
        accessibilityElements = dismissible ? [panel, scrim] : [panel]
        panel.accessibilityIdentifier = node.accessibilityId ?? node.id
    }

    /// Styles the panel: the node's style when it has one, a rounded system
    /// background otherwise. Padding defaults to 16 points.
    func applyPanelStyle(_ style: MobileViewStyle?) {
        panel.resetStyle()
        if let style { panel.applyStyle(style) }
        if style?.background == nil { panel.backgroundColor = .systemBackground }
        // The panel takes every touch inside it, so a tap between its
        // controls never reaches the scrim.
        panel.hasVisualBackground = true
        if style?.border?.radius == nil && style?.clipShape == nil {
            let radius: CGFloat = self.style == "fullscreen" ? 0 : 14
            panel.layer.cornerRadius = radius
            panel.contentHolder.layer.cornerRadius = radius
            panel.contentHolder.clipsToBounds = radius > 0
        }
        let corners: CACornerMask = self.style == "sheet"
            ? [.layerMinXMinYCorner, .layerMaxXMinYCorner]
            : [.layerMinXMinYCorner, .layerMaxXMinYCorner, .layerMinXMaxYCorner, .layerMaxXMaxYCorner]
        panel.layer.maskedCorners = corners
        panel.contentHolder.layer.maskedCorners = corners
        if style?.shadow == nil && (self.style == "center" || self.style == "popover") {
            panel.applyDefaultShadow(color: .black, opacity: 0.18, radius: 18, offset: CGSize(width: 0, height: 6))
        }
        panel.alpha = 1
        let pad = style?.padding
        let top = CGFloat(pad?.top ?? 16), leading = CGFloat(pad?.leading ?? 16)
        let bottom = CGFloat(pad?.bottom ?? 16), trailing = CGFloat(pad?.trailing ?? 16)
        stackInsets[0].constant = top
        stackInsets[1].constant = leading
        stackInsets[2].constant = trailing
        stackInsets[3].constant = bottom
        stackInsets[4].constant = leading + trailing
    }

    func applyLocalization(_ localization: MobileScreenLocalization) {
        scrim.accessibilityLabel = localization.text("dismiss", fallback: "Dismiss")
    }

    /// Opens or closes the overlay, animating from where it is. Reduce
    /// Motion replaces the slide and scale with a short fade.
    func setOpen(_ open: Bool, animated: Bool) {
        guard open != isOpen else { return }
        isOpen = open
        transition += 1
        let token = transition
        let motionless = reducesMotion()
        let slides = style == "sheet" || style == "fullscreen"
        isUserInteractionEnabled = open
        accessibilityElementsHidden = !open
        let animate = animated && window != nil
        if open {
            isHidden = false
            if animate {
                layoutIfNeeded()
                scrim.alpha = 0
                panel.alpha = slides && !motionless ? 1 : 0
                panel.transform = motionless ? .identity : closedTransform()
                let changes = {
                    self.scrim.alpha = 1
                    self.panel.alpha = 1
                    self.panel.transform = .identity
                }
                if motionless {
                    UIView.animate(withDuration: 0.2, delay: 0, options: [.beginFromCurrentState, .allowUserInteraction], animations: changes)
                } else {
                    UIView.animate(withDuration: 0.38, delay: 0, usingSpringWithDamping: 0.88, initialSpringVelocity: 0,
                                   options: [.beginFromCurrentState, .allowUserInteraction], animations: changes)
                }
            } else {
                scrim.alpha = 1
                panel.alpha = 1
                panel.transform = .identity
            }
            claimFocus()
        } else {
            if isFirstResponder || containsFirstResponder(self) { endEditing(true); resignFirstResponder() }
            let changes = {
                self.scrim.alpha = 0
                if motionless || !slides { self.panel.alpha = 0 }
                if !motionless { self.panel.transform = self.closedTransform() }
            }
            let done = { (_: Bool) in
                guard self.transition == token, !self.isOpen else { return }
                self.isHidden = true
                self.panel.transform = .identity
                self.panel.alpha = 1
            }
            if animate {
                UIView.animate(withDuration: motionless ? 0.2 : 0.26, delay: 0, options: [.beginFromCurrentState, .curveEaseIn],
                               animations: changes, completion: done)
            } else {
                changes()
                done(true)
            }
            if window != nil { UIAccessibility.post(notification: .screenChanged, argument: nil) }
        }
    }

    private func closedTransform() -> CGAffineTransform {
        if style == "sheet" || style == "fullscreen" {
            let distance = max(panel.bounds.height, bounds.height * 0.3) + safeAreaInsets.bottom
            return CGAffineTransform(translationX: 0, y: distance)
        }
        return CGAffineTransform(scaleX: 0.94, y: 0.94)
    }

    private func containsFirstResponder(_ view: UIView) -> Bool {
        if view.isFirstResponder { return true }
        return view.subviews.contains { containsFirstResponder($0) }
    }

    /// Takes keyboard focus so Escape reaches the overlay, and moves
    /// VoiceOver into the panel.
    private func claimFocus() {
        guard window != nil, isOpen else { return }
        if !containsFirstResponder(self) { becomeFirstResponder() }
        UIAccessibility.post(notification: .screenChanged, argument: panel)
    }

    private static func centerMaxWidth(for traits: UITraitCollection) -> CGFloat {
        traits.horizontalSizeClass == .regular ? 620 : 420
    }

    private func updateCenterMaxWidth() {
        centerMaxWidthConstraint?.constant = Self.centerMaxWidth(for: traitCollection)
    }

    override func didMoveToSuperview() {
        super.didMoveToSuperview()
        updateCenterMaxWidth()
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        updateCenterMaxWidth()
        claimFocus()
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        if previousTraitCollection?.horizontalSizeClass != traitCollection.horizontalSizeClass {
            updateCenterMaxWidth()
        }
    }

    func tearDown() {
        if containsFirstResponder(self) { endEditing(true); resignFirstResponder() }
        let wasOpen = isOpen && window != nil
        removeFromSuperview()
        if wasOpen { UIAccessibility.post(notification: .screenChanged, argument: nil) }
    }

    override var canBecomeFirstResponder: Bool { isOpen }

    override var keyCommands: [UIKeyCommand]? {
        guard isOpen else { return nil }
        let escape = UIKeyCommand(input: UIKeyCommand.inputEscape, modifierFlags: [], action: #selector(escapePressed))
        escape.discoverabilityTitle = "Dismiss"
        return [escape]
    }

    @discardableResult
    func dismiss() -> Bool {
        guard isOpen else { return false }
        return onDismiss?() ?? false
    }

    @objc private func scrimTapped() { dismiss() }

    @objc private func escapePressed() { dismiss() }

    override func accessibilityPerformEscape() -> Bool { dismiss() }
}

final class MobileDrawPanRecognizer: UIPanGestureRecognizer, UIGestureRecognizerDelegate {
    weak var mounted: AnyObject?
    var shouldBegin: (() -> Bool)?

    override init(target: Any?, action: Selector?) {
        super.init(target: target, action: action)
        delegate = self
    }

    func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
        shouldBegin?() ?? true
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith otherGestureRecognizer: UIGestureRecognizer) -> Bool {
        false
    }
}

final class MobileDrawOverlayView: UIView {
    private let glowLayer = CAShapeLayer()
    private let inkLayer = CAShapeLayer()
    private var strokes: [[CGPoint]] = []
    private var activeStrokes: [ObjectIdentifier: [CGPoint]] = [:]
    private var activeOrder: [ObjectIdentifier] = []
    private var commitWork: DispatchWorkItem?
    private var commitDelayMs: Int = 380
    private var onStrokeStart: (() -> Void)?
    private var onCommit: ((String, Int, Int) -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear
        isOpaque = false
        isMultipleTouchEnabled = true

        glowLayer.fillColor = UIColor.clear.cgColor
        glowLayer.lineCap = .round
        glowLayer.lineJoin = .round
        glowLayer.opacity = 0.45

        inkLayer.fillColor = UIColor.clear.cgColor
        inkLayer.lineCap = .round
        inkLayer.lineJoin = .round
        inkLayer.shadowOffset = .zero
        inkLayer.shadowRadius = 10
        inkLayer.shadowOpacity = 0.85

        layer.addSublayer(glowLayer)
        layer.addSublayer(inkLayer)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

    deinit {
        commitWork?.cancel()
    }

    override func willMove(toWindow newWindow: UIWindow?) {
        super.willMove(toWindow: newWindow)
        if newWindow == nil {
            cancelPending()
        }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        glowLayer.frame = bounds
        inkLayer.frame = bounds
    }

    func configure(
        strokeColor: UIColor,
        glowColor: UIColor,
        lineWidth: CGFloat,
        commitDelayMs: Int,
        onStrokeStart: @escaping () -> Void,
        onCommit: @escaping (String, Int, Int) -> Void
    ) {
        let clampedW = max(1.5, min(32.0, lineWidth))
        inkLayer.strokeColor = strokeColor.cgColor
        inkLayer.lineWidth = clampedW
        inkLayer.shadowColor = glowColor.cgColor
        glowLayer.strokeColor = glowColor.cgColor
        glowLayer.lineWidth = clampedW * 2.4
        self.commitDelayMs = max(100, min(3000, commitDelayMs))
        self.onStrokeStart = onStrokeStart
        self.onCommit = onCommit
    }

    func cancelPending() {
        commitWork?.cancel()
        commitWork = nil
        strokes.removeAll()
        activeStrokes.removeAll()
        activeOrder.removeAll()
        inkLayer.path = nil
        glowLayer.path = nil
        inkLayer.opacity = 1
        glowLayer.opacity = 0.45
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        for touch in touches {
            beginStroke(at: touch.location(in: self), key: ObjectIdentifier(touch))
        }
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        for touch in touches {
            appendStrokePoint(touch.location(in: self), key: ObjectIdentifier(touch))
        }
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
        for touch in touches {
            endStroke(at: touch.location(in: self), key: ObjectIdentifier(touch))
        }
    }

    func beginStroke(at point: CGPoint, key: ObjectIdentifier? = nil) {
        let strokeKey = key ?? ObjectIdentifier(self)
        commitWork?.cancel()
        commitWork = nil
        inkLayer.opacity = 1
        glowLayer.opacity = 0.45
        if activeStrokes[strokeKey] == nil {
            activeOrder.append(strokeKey)
        }
        activeStrokes[strokeKey] = [point]
        onStrokeStart?()
        redrawPath()
    }

    func appendStrokePoint(_ point: CGPoint, key: ObjectIdentifier? = nil) {
        let strokeKey = key ?? ObjectIdentifier(self)
        var stroke = activeStrokes[strokeKey] ?? []
        if let last = stroke.last {
            let dx = point.x - last.x
            let dy = point.y - last.y
            if dx * dx + dy * dy < 9.0 { return }
        }
        if activeStrokes[strokeKey] == nil {
            activeOrder.append(strokeKey)
        }
        stroke.append(point)
        activeStrokes[strokeKey] = stroke
        redrawPath()
    }

    func endStroke(at point: CGPoint?, key: ObjectIdentifier? = nil) {
        let strokeKey = key ?? ObjectIdentifier(self)
        var stroke = activeStrokes.removeValue(forKey: strokeKey) ?? []
        activeOrder.removeAll { $0 == strokeKey }
        if let point, stroke.last != point {
            stroke.append(point)
        }
        if !stroke.isEmpty {
            while strokes.count >= 8 {
                strokes.removeFirst()
            }
            strokes.append(stroke)
        }
        redrawPath()
        if activeStrokes.isEmpty && !strokes.isEmpty {
            scheduleCommit()
        }
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
        if touches.isEmpty {
            activeStrokes.removeAll()
            activeOrder.removeAll()
        } else {
            for touch in touches {
                let strokeKey = ObjectIdentifier(touch)
                activeStrokes.removeValue(forKey: strokeKey)
                activeOrder.removeAll { $0 == strokeKey }
            }
        }
        if activeStrokes.isEmpty {
            if strokes.isEmpty {
                cancelPending()
            } else {
                redrawPath()
                scheduleCommit()
            }
        } else {
            redrawPath()
        }
    }

    private func redrawPath() {
        let path = UIBezierPath()
        var all = strokes
        for k in activeOrder {
            if let s = activeStrokes[k], !s.isEmpty {
                all.append(s)
            }
        }
        for s in all {
            guard let first = s.first else { continue }
            path.move(to: first)
            if s.count == 1 {
                path.addLine(to: CGPoint(x: first.x + 0.5, y: first.y + 0.5))
            } else if s.count == 2 {
                path.addLine(to: s[1])
            } else {
                for i in 1..<s.count {
                    let prev = s[i - 1]
                    let curr = s[i]
                    let mid = CGPoint(x: (prev.x + curr.x) * 0.5, y: (prev.y + curr.y) * 0.5)
                    path.addQuadCurve(to: mid, controlPoint: prev)
                }
                if let last = s.last {
                    path.addLine(to: last)
                }
            }
        }
        inkLayer.path = path.cgPath
        glowLayer.path = path.cgPath
    }

    private func scheduleCommit() {
        commitWork?.cancel()
        let work = DispatchWorkItem { [weak self] in
            self?.commitNow()
        }
        commitWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(commitDelayMs), execute: work)
    }

    private func commitNow() {
        commitWork = nil
        let captured = strokes
        strokes.removeAll()
        activeStrokes.removeAll()
        activeOrder.removeAll()

        var totalLen: CGFloat = 0
        var minX = CGFloat.greatestFiniteMagnitude
        var maxX = -CGFloat.greatestFiniteMagnitude
        var minY = CGFloat.greatestFiniteMagnitude
        var maxY = -CGFloat.greatestFiniteMagnitude
        for s in captured {
            for i in 0..<s.count {
                let p = s[i]
                minX = min(minX, p.x); maxX = max(maxX, p.x)
                minY = min(minY, p.y); maxY = max(maxY, p.y)
                if i > 0 {
                    totalLen += hypot(p.x - s[i - 1].x, p.y - s[i - 1].y)
                }
            }
        }

        // Fade out the glowing trail cleanly.
        CATransaction.begin()
        CATransaction.setAnimationDuration(0.18)
        inkLayer.opacity = 0
        glowLayer.opacity = 0
        CATransaction.setCompletionBlock { [weak self] in
            guard let self, self.strokes.isEmpty, self.activeStrokes.isEmpty else { return }
            self.inkLayer.path = nil
            self.glowLayer.path = nil
            self.inkLayer.opacity = 1
            self.glowLayer.opacity = 0.45
        }
        CATransaction.commit()

        guard totalLen >= 14.0, bounds.width > 1, bounds.height > 1 else { return }

        let w = bounds.width
        let h = bounds.height
        let cx = max(0, min(1000, Int((((minX + maxX) * 0.5) / w * 1000.0).rounded())))
        let cy = max(0, min(1000, Int((((minY + maxY) * 0.5) / h * 1000.0).rounded())))

        var encodedStrokes: [[[Int]]] = []
        for s in captured.prefix(8) {
            let sampled = Self.downsample(s, maxPoints: 32)
            var pts: [[Int]] = []
            pts.reserveCapacity(sampled.count)
            for p in sampled {
                let nx = max(0, min(1000, Int((p.x / w * 1000.0).rounded())))
                let ny = max(0, min(1000, Int((p.y / h * 1000.0).rounded())))
                pts.append([nx, ny])
            }
            if !pts.isEmpty { encodedStrokes.append(pts) }
        }
        guard !encodedStrokes.isEmpty,
              let data = try? JSONSerialization.data(withJSONObject: encodedStrokes),
              let json = String(data: data, encoding: .utf8) else { return }
        onCommit?(json, cx, cy)
    }

    private static func downsample(_ pts: [CGPoint], maxPoints: Int) -> [CGPoint] {
        guard pts.count > maxPoints, maxPoints >= 2 else { return pts }
        var out: [CGPoint] = []
        out.reserveCapacity(maxPoints)
        let lastIdx = Double(pts.count - 1)
        for i in 0..<maxPoints {
            let idx = Int((Double(i) / Double(maxPoints - 1) * lastIdx).rounded())
            out.append(pts[min(pts.count - 1, max(0, idx))])
        }
        return out
    }
}
#endif

/// Forwards display-link frames to a view host without retaining it.
private final class MobileSeqLinkTarget: NSObject {
    private weak var host: MobileViewTreeHost?

    init(_ host: MobileViewTreeHost) {
        self.host = host
    }

    @objc func frame() {
        host?.stepSequences()
    }
}

/// Forwards scrub display-link ticks to a view host without retaining it.
private final class MobileScrubLinkTarget: NSObject {
    private weak var host: MobileViewTreeHost?

    init(_ host: MobileViewTreeHost) {
        self.host = host
    }

    @objc func frame() {
        host?.stepScrub()
    }
}
