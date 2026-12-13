import Foundation

#if canImport(UIKit) && canImport(CarPlay)
import CarPlay
import UIKit

/// Concrete CarSessionClient wrapping CarPlay's CPInterfaceController.
///
/// All CPInterfaceController and CPTemplate operations execute on the main
/// thread. `detach()` installs a permanent tombstone so late completions or
/// delegate callbacks never touch UIKit/CarPlay after disconnect or teardown.
private final class RealCarPlayClient: NSObject, CPInterfaceControllerDelegate, CarSessionClient, @unchecked Sendable {
    private struct TrackedTemplate {
        let cpTemplate: CPTemplate
        var rendered: CarTemplatePolicy.RenderedTemplate
    }

    private let lock = NSLock()
    private weak var interfaceController: CPInterfaceController?
    private let controllerID: ObjectIdentifier
    private var gridImageProvider: (@Sendable (String, String) -> UIImage?)?
    private var detached = false

    // Main-thread-only state guarded by MainActor isolation.
    private var trackedTemplates: [TrackedTemplate] = []
    private var mutatingStackCount = 0

    init(
        interfaceController: CPInterfaceController,
        gridImageProvider: (@Sendable (String, String) -> UIImage?)?
    ) {
        self.interfaceController = interfaceController
        self.controllerID = ObjectIdentifier(interfaceController)
        self.gridImageProvider = gridImageProvider
        super.init()
        runOnMain { [weak self] in
            guard let self, !self.isDetached else { return }
            self.currentController()?.delegate = self
        }
    }

    func matches(_ controller: CPInterfaceController) -> Bool {
        ObjectIdentifier(controller) == controllerID
    }

    var isConnected: Bool {
        lock.lock()
        let connected = !detached && interfaceController != nil
        lock.unlock()
        return connected
    }

    private var isDetached: Bool {
        lock.lock()
        defer { lock.unlock() }
        return detached
    }

    private func currentController() -> CPInterfaceController? {
        lock.lock()
        defer { lock.unlock() }
        guard !detached else { return nil }
        return interfaceController
    }

    func setRootTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        runOnMain { [weak self] in
            guard let self, let controller = self.currentController() else {
                completion(false)
                return
            }
            let cpTemplate = self.buildCPTemplate(for: template)
            self.mutatingStackCount += 1
            controller.setRootTemplate(cpTemplate, animated: animated) { [weak self] success, error in
                guard let self else {
                    completion(false)
                    return
                }
                self.runOnMain {
                    self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                    let ok = !self.isDetached && success && error == nil
                    if ok {
                        self.trackedTemplates = [TrackedTemplate(cpTemplate: cpTemplate, rendered: template)]
                    }
                    completion(ok)
                }
            }
        }
    }

    func pushTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        runOnMain { [weak self] in
            guard let self, let controller = self.currentController() else {
                completion(false)
                return
            }
            let cpTemplate = self.buildCPTemplate(for: template)
            self.mutatingStackCount += 1
            controller.pushTemplate(cpTemplate, animated: animated) { [weak self] success, error in
                guard let self else {
                    completion(false)
                    return
                }
                self.runOnMain {
                    self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                    let ok = !self.isDetached && success && error == nil
                    if ok {
                        self.trackedTemplates.append(TrackedTemplate(cpTemplate: cpTemplate, rendered: template))
                    }
                    completion(ok)
                }
            }
        }
    }

    func popTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        runOnMain { [weak self] in
            guard let self, let controller = self.currentController() else {
                completion(false)
                return
            }
            self.mutatingStackCount += 1
            controller.popTemplate(animated: animated) { [weak self] success, error in
                guard let self else {
                    completion(false)
                    return
                }
                self.runOnMain {
                    self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                    let ok = !self.isDetached && success && error == nil
                    if ok && self.trackedTemplates.count > 1 {
                        self.trackedTemplates.removeLast()
                    }
                    completion(ok)
                }
            }
        }
    }

    func popToRootTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        runOnMain { [weak self] in
            guard let self, let controller = self.currentController() else {
                completion(false)
                return
            }
            self.mutatingStackCount += 1
            controller.popToRootTemplate(animated: animated) { [weak self] success, error in
                guard let self else {
                    completion(false)
                    return
                }
                self.runOnMain {
                    self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                    let ok = !self.isDetached && success && error == nil
                    if ok && self.trackedTemplates.count > 1 {
                        self.trackedTemplates = [self.trackedTemplates[0]]
                    }
                    completion(ok)
                }
            }
        }
    }

    func updateTopTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        stackDepth: Int,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        runOnMain { [weak self] in
            guard let self, let controller = self.currentController() else {
                completion(false)
                return
            }
            // Prefer in-place CarPlay updates when the active top CPTemplate matches.
            if let lastIndex = self.trackedTemplates.indices.last {
                let existing = self.trackedTemplates[lastIndex].cpTemplate
                if self.updateInPlace(existing: existing, with: template) {
                    self.trackedTemplates[lastIndex].rendered = template
                    completion(true)
                    return
                }
            }

            // Fallback when the template kind or immutable CPListTemplate title changed.
            if stackDepth <= 1 {
                self.setRootTemplate(template, animated: false, completion: completion)
                return
            }

            let replacement = self.buildCPTemplate(for: template)
            self.mutatingStackCount += 1
            controller.popTemplate(animated: false) { [weak self] popped, popError in
                guard let self else {
                    completion(false)
                    return
                }
                self.runOnMain {
                    guard !self.isDetached, popped, popError == nil,
                          let activeController = self.currentController() else {
                        self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                        completion(false)
                        return
                    }
                    activeController.pushTemplate(replacement, animated: false) { [weak self] pushed, pushError in
                        guard let self else {
                            completion(false)
                            return
                        }
                        self.runOnMain {
                            self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                            let ok = !self.isDetached && pushed && pushError == nil
                            if ok {
                                if !self.trackedTemplates.isEmpty {
                                    self.trackedTemplates[self.trackedTemplates.count - 1] = TrackedTemplate(
                                        cpTemplate: replacement,
                                        rendered: template
                                    )
                                } else {
                                    self.trackedTemplates = [TrackedTemplate(cpTemplate: replacement, rendered: template)]
                                }
                            }
                            completion(ok)
                        }
                    }
                }
            }
        }
    }

    func detach() {
        let previousController: CPInterfaceController?
        lock.lock()
        if detached {
            lock.unlock()
            return
        }
        detached = true
        previousController = interfaceController
        interfaceController = nil
        gridImageProvider = nil
        lock.unlock()

        runOnMain { [weak self, weak previousController] in
            if let self, let controller = previousController, controller.delegate === self {
                controller.delegate = nil
            }
            self?.trackedTemplates.removeAll()
            self?.mutatingStackCount = 0
        }
    }

    // MARK: CPInterfaceControllerDelegate

    func templateDidDisappear(_ aTemplate: CPTemplate, animated: Bool) {
        runOnMain { [weak self] in
            guard let self, !self.isDetached, self.mutatingStackCount == 0,
                  let controller = self.currentController() else {
                return
            }
            let liveTemplates = controller.templates
            while self.trackedTemplates.count > 1,
                  let top = self.trackedTemplates.last,
                  !liveTemplates.contains(where: { $0 === top.cpTemplate }) {
                self.trackedTemplates.removeLast()
                _ = top.rendered.onHeadUnitPop()
            }
        }
    }

    // MARK: CarPlay Template Builders (Main Thread)

    @MainActor
    private func buildCPTemplate(for rendered: CarTemplatePolicy.RenderedTemplate) -> CPTemplate {
        let model = rendered.template
        switch model.kind {
        case CarTemplatePolicy.kindList:
            let sections = buildListSections(for: rendered)
            let listTemplate = CPListTemplate(title: model.title, sections: sections)
            if !model.emptyText.isEmpty {
                listTemplate.emptyViewTitleVariants = [model.emptyText]
            }
            listTemplate.trailingNavigationBarButtons = buildBarButtons(for: rendered)
            return listTemplate

        case CarTemplatePolicy.kindGrid:
            let buttons = buildGridButtons(for: rendered)
            let gridTemplate = CPGridTemplate(title: model.title, gridButtons: buttons)
            gridTemplate.trailingNavigationBarButtons = buildBarButtons(for: rendered)
            return gridTemplate

        case CarTemplatePolicy.kindPane:
            let items = model.paneRows.map { row in
                CPInformationItem(
                    title: row.title,
                    detail: row.subtitle.isEmpty ? nil : row.subtitle
                )
            }
            let actions = buildTextButtons(for: rendered)
            return CPInformationTemplate(
                title: model.title,
                layout: .leading,
                items: items,
                actions: actions
            )

        case CarTemplatePolicy.kindMessage:
            let items = [CPInformationItem(title: model.message, detail: nil)]
            let actions = buildTextButtons(for: rendered)
            return CPInformationTemplate(
                title: model.title,
                layout: .leading,
                items: items,
                actions: actions
            )

        default:
            return CPInformationTemplate(title: model.title, layout: .leading, items: [], actions: [])
        }
    }

    @MainActor
    private func updateInPlace(existing: CPTemplate, with rendered: CarTemplatePolicy.RenderedTemplate) -> Bool {
        let model = rendered.template
        switch model.kind {
        case CarTemplatePolicy.kindList:
            guard let listTemplate = existing as? CPListTemplate, listTemplate.title == model.title else {
                return false
            }
            listTemplate.updateSections(buildListSections(for: rendered))
            listTemplate.emptyViewTitleVariants = model.emptyText.isEmpty ? [] : [model.emptyText]
            listTemplate.trailingNavigationBarButtons = buildBarButtons(for: rendered)
            return true

        case CarTemplatePolicy.kindGrid:
            guard let gridTemplate = existing as? CPGridTemplate else {
                return false
            }
            gridTemplate.updateTitle(model.title)
            gridTemplate.updateGridButtons(buildGridButtons(for: rendered))
            gridTemplate.trailingNavigationBarButtons = buildBarButtons(for: rendered)
            return true

        case CarTemplatePolicy.kindPane:
            guard let infoTemplate = existing as? CPInformationTemplate else {
                return false
            }
            infoTemplate.title = model.title
            infoTemplate.items = model.paneRows.map { row in
                CPInformationItem(
                    title: row.title,
                    detail: row.subtitle.isEmpty ? nil : row.subtitle
                )
            }
            infoTemplate.actions = buildTextButtons(for: rendered)
            return true

        case CarTemplatePolicy.kindMessage:
            guard let infoTemplate = existing as? CPInformationTemplate else {
                return false
            }
            infoTemplate.title = model.title
            infoTemplate.items = [CPInformationItem(title: model.message, detail: nil)]
            infoTemplate.actions = buildTextButtons(for: rendered)
            return true

        default:
            return false
        }
    }

    @MainActor
    private func buildListSections(for rendered: CarTemplatePolicy.RenderedTemplate) -> [CPListSection] {
        let items = rendered.template.items
        guard !items.isEmpty else { return [] }
        let cpItems: [CPListItem] = items.map { item in
            let cpItem = CPListItem(
                text: item.title,
                detailText: item.subtitle.isEmpty ? nil : item.subtitle
            )
            if !item.actionID.isEmpty {
                let actionID = item.actionID
                cpItem.handler = { [weak rendered] _, completion in
                    _ = rendered?.onAction(actionID)
                    completion()
                }
            }
            return cpItem
        }
        return [CPListSection(items: cpItems)]
    }

    @MainActor
    private func buildGridButtons(for rendered: CarTemplatePolicy.RenderedTemplate) -> [CPGridButton] {
        lock.lock()
        let provider = detached ? nil : gridImageProvider
        lock.unlock()

        return rendered.template.gridItems.map { item in
            let image = provider?(item.id, item.actionID) ?? Self.defaultGridImage()
            let actionID = item.actionID
            return CPGridButton(titleVariants: [item.title], image: image) { [weak rendered] _ in
                _ = rendered?.onAction(actionID)
            }
        }
    }

    @MainActor
    private func buildBarButtons(for rendered: CarTemplatePolicy.RenderedTemplate) -> [CPBarButton] {
        rendered.template.actions.map { action in
            let actionID = action.id
            let button = CPBarButton(title: action.label) { [weak rendered] _ in
                _ = rendered?.onAction(actionID)
            }
            button.buttonStyle = action.primary ? .rounded : .none
            return button
        }
    }

    @MainActor
    private func buildTextButtons(for rendered: CarTemplatePolicy.RenderedTemplate) -> [CPTextButton] {
        rendered.template.actions.map { action in
            let actionID = action.id
            return CPTextButton(
                title: action.label,
                textStyle: action.primary ? .confirm : .normal
            ) { [weak rendered] _ in
                _ = rendered?.onAction(actionID)
            }
        }
    }

    @MainActor
    private static func defaultGridImage() -> UIImage {
        if let symbol = UIImage(systemName: "square.grid.2x2") {
            return symbol
        }
        let renderer = UIGraphicsImageRenderer(size: CGSize(width: 24, height: 24))
        return renderer.image { context in
            UIColor.label.setFill()
            context.fill(CGRect(x: 4, y: 4, width: 16, height: 16))
        }
    }

    private func runOnMain(_ work: @escaping @MainActor () -> Void) {
        if Thread.isMainThread {
            MainActor.assumeIsolated {
                work()
            }
        } else {
            DispatchQueue.main.async {
                work()
            }
        }
    }
}

/// Optional CPTemplateApplicationSceneDelegate that forwards CarPlay scene
/// connection, disconnection, foreground, and background callbacks to GofastrCar.
///
/// Host apps with a CarPlay entitlement (`com.apple.developer.carplay-*`) and
/// `CPTemplateApplicationSceneSessionRoleApplication` declared in Info.plist can
/// either reference this delegate class directly or call `GofastrCar.didConnect`,
/// `GofastrCar.didDisconnect`, `GofastrCar.sceneWillEnterForeground`, and
/// `GofastrCar.sceneDidEnterBackground` from their own scene delegate.
@MainActor
class GofastrCarPlaySceneDelegate: UIResponder, CPTemplateApplicationSceneDelegate {
    func templateApplicationScene(
        _ templateApplicationScene: CPTemplateApplicationScene,
        didConnect interfaceController: CPInterfaceController
    ) {
        GofastrCar.didConnect(interfaceController: interfaceController)
    }

    func templateApplicationScene(
        _ templateApplicationScene: CPTemplateApplicationScene,
        didDisconnectInterfaceController interfaceController: CPInterfaceController
    ) {
        GofastrCar.didDisconnect(interfaceController: interfaceController)
    }

    func sceneWillEnterForeground(_ scene: UIScene) {
        GofastrCar.sceneWillEnterForeground()
    }

    func sceneDidEnterBackground(_ scene: UIScene) {
        GofastrCar.sceneDidEnterBackground()
    }
}

/// Native iOS UIKit CarPlay service extension for gofastr.car/v1 (adapter API 2).
enum GofastrCar: MobileServiceExtensionFactory {
    static let name = "gofastr.car/v1"

    private final class State: @unchecked Sendable {
        let lock = NSLock()
        var detached = false
        var customPresenter: CarTemplatePresenter?
        var sessionBridge: CarPlaySessionBridge?
        var activeClient: RealCarPlayClient?
        var policy: CarTemplatePolicy?
        var gridImageProvider: (@Sendable (String, String) -> UIImage?)?
        var observers: [NSObjectProtocol] = []

        func ensurePolicy() -> CarTemplatePolicy? {
            lock.lock()
            if detached {
                lock.unlock()
                return nil
            }
            if let existing = policy {
                lock.unlock()
                return existing
            }
            let presenter: CarTemplatePresenter
            if let custom = customPresenter {
                presenter = custom
            } else {
                let bridge = CarPlaySessionBridge(sceneConfigured: false)
                sessionBridge = bridge
                presenter = bridge
            }
            let created = CarTemplatePolicy(presenter: presenter)
            if customPresenter == nil {
                sessionBridge?.attach(policy: created)
            }
            policy = created
            registerObserversLocked()
            lock.unlock()
            return created
        }

        func installPresenter(_ presenter: CarTemplatePresenter?) {
            let oldPolicy: CarTemplatePolicy?
            let oldBridge: CarPlaySessionBridge?
            let oldClient: RealCarPlayClient?
            lock.lock()
            if detached {
                lock.unlock()
                return
            }
            oldPolicy = policy
            oldBridge = sessionBridge
            oldClient = activeClient
            policy = nil
            sessionBridge = nil
            activeClient = nil
            customPresenter = presenter
            lock.unlock()

            oldBridge?.detach()
            oldPolicy?.teardown()
            oldClient?.detach()
        }

        func installGridImageProvider(_ provider: (@Sendable (String, String) -> UIImage?)?) {
            lock.lock()
            if !detached {
                gridImageProvider = provider
            }
            lock.unlock()
        }

        func didConnect(interfaceController: CPInterfaceController) {
            _ = ensurePolicy()
            let bridge: CarPlaySessionBridge?
            let provider: (@Sendable (String, String) -> UIImage?)?
            let previousClient: RealCarPlayClient?
            lock.lock()
            guard !detached, customPresenter == nil, let currentBridge = sessionBridge else {
                lock.unlock()
                return
            }
            provider = gridImageProvider
            let client = RealCarPlayClient(
                interfaceController: interfaceController,
                gridImageProvider: provider
            )
            previousClient = activeClient
            activeClient = client
            bridge = currentBridge
            lock.unlock()

            _ = bridge?.handleDidConnect(client: client)
            if let previousClient, previousClient !== client {
                previousClient.detach()
            }
        }

        func didDisconnect(interfaceController: CPInterfaceController) {
            let bridge: CarPlaySessionBridge?
            let matchingClient: RealCarPlayClient?
            lock.lock()
            guard !detached else {
                lock.unlock()
                return
            }
            bridge = sessionBridge
            if let current = activeClient, current.matches(interfaceController) {
                matchingClient = current
                activeClient = nil
            } else {
                matchingClient = nil
            }
            lock.unlock()

            if let matchingClient {
                _ = bridge?.handleDidDisconnect(client: matchingClient)
            }
        }

        func sceneWillEnterForeground() {
            lock.lock()
            let bridge = detached ? nil : sessionBridge
            lock.unlock()
            _ = bridge?.handleWillEnterForeground()
        }

        func sceneDidEnterBackground() {
            lock.lock()
            let bridge = detached ? nil : sessionBridge
            lock.unlock()
            _ = bridge?.handleDidEnterBackground()
        }

        func cancelActiveOperation() {
            lock.lock()
            let current = detached ? nil : policy
            lock.unlock()
            current?.cancelActiveOperation()
        }

        /// Permanent teardown tombstone: detaches CarPlay delegates/controllers,
        /// tears down policy state, removes observers, and refuses re-attachment.
        func teardown() {
            let oldPolicy: CarTemplatePolicy?
            let oldBridge: CarPlaySessionBridge?
            let oldClient: RealCarPlayClient?
            let oldObservers: [NSObjectProtocol]

            lock.lock()
            if detached {
                lock.unlock()
                return
            }
            detached = true
            oldPolicy = policy
            oldBridge = sessionBridge
            oldClient = activeClient
            oldObservers = observers
            policy = nil
            sessionBridge = nil
            activeClient = nil
            customPresenter = nil
            gridImageProvider = nil
            observers = []
            lock.unlock()

            for token in oldObservers {
                NotificationCenter.default.removeObserver(token)
            }
            oldBridge?.detach()
            oldPolicy?.teardown()
            oldClient?.detach()
        }

        private func registerObserversLocked() {
            guard observers.isEmpty else { return }
            observers.append(NotificationCenter.default.addObserver(
                forName: UIApplication.willTerminateNotification,
                object: nil,
                queue: .main
            ) { [weak self] _ in
                self?.teardown()
            })
        }
    }

    private static let shared = State()

    /// Attaches a connected CarPlay CPInterfaceController from the host app's
    /// CPTemplateApplicationSceneDelegate.
    static func didConnect(interfaceController: CPInterfaceController) {
        shared.didConnect(interfaceController: interfaceController)
    }

    /// Detaches a disconnected CarPlay CPInterfaceController from the host app's
    /// CPTemplateApplicationSceneDelegate.
    static func didDisconnect(interfaceController: CPInterfaceController) {
        shared.didDisconnect(interfaceController: interfaceController)
    }

    /// Records that the CarPlay template scene entered the foreground.
    static func sceneWillEnterForeground() {
        shared.sceneWillEnterForeground()
    }

    /// Records that the CarPlay template scene entered the background.
    static func sceneDidEnterBackground() {
        shared.sceneDidEnterBackground()
    }

    /// Installs a custom CarTemplatePresenter; nil restores the CarPlay bridge.
    static func installPresenter(_ presenter: CarTemplatePresenter?) {
        shared.installPresenter(presenter)
    }

    /// Optionally supplies custom UIImages for CarGridItem tiles keyed by `(itemID, actionID)`.
    static func installGridImageProvider(_ provider: (@Sendable (String, String) -> UIImage?)?) {
        shared.installGridImageProvider(provider)
    }

    /// Permanently tears down the CarPlay adapter, detaching the active controller
    /// and refusing further operations or scene callbacks.
    static func teardown() {
        shared.teardown()
    }

    static func capabilities() -> [String: String] {
        precondition(Thread.isMainThread)
        guard let policy = shared.ensurePolicy() else {
            return [name: "unavailable"]
        }
        return [name: policy.capabilityStatus]
    }

    static func perform(
        payload: String,
        presenter: UIViewController?,
        respond: @escaping (MobileServiceExtensionResult) -> Void
    ) {
        perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)
    }

    static func perform(
        payload: String,
        presenter: UIViewController?,
        context: MobileServiceExtensionContext,
        respond: @escaping (MobileServiceExtensionResult) -> Void
    ) {
        precondition(Thread.isMainThread)
        guard let policy = shared.ensurePolicy() else {
            respond(.failed("Car adapter has been torn down."))
            return
        }
        let request: CarRequest
        do {
            request = try CarRequest.parse(payload)
        } catch let error as CarRequestError {
            respond(.failed(error.message))
            return
        } catch {
            respond(.failed("Car request is invalid."))
            return
        }
        policy.execute(request) { outcome in
            respond(outcome.toExtensionResult())
        }
    }

    static func cancel() {
        precondition(Thread.isMainThread)
        shared.cancelActiveOperation()
    }
}

private extension CarOutcome {
    func toExtensionResult() -> MobileServiceExtensionResult {
        switch status {
        case .completed:
            guard let json = encodeResultJSON() else {
                return .failed("Car template result could not be encoded.")
            }
            return .completed(json)
        case .cancelled:
            return .cancelled
        case .denied:
            return .denied(message.isEmpty ? nil : message)
        case .unsupported:
            return .unsupported(message.isEmpty ? nil : message)
        case .failed:
            return .failed(message.isEmpty ? nil : message)
        }
    }
}
#endif
