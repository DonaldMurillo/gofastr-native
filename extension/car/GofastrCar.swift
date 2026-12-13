import Foundation

#if canImport(UIKit) && canImport(CarPlay)
import CarPlay
import UIKit

/// Concrete CarInterfaceControllerDriver wrapping CarPlay's CPInterfaceController.
///
/// All CPInterfaceController and CPTemplate operations execute on the main
/// thread. `detachDriver()` installs a permanent tombstone so late completions
/// or delegate callbacks never touch UIKit/CarPlay after disconnect or teardown.
private final class RealCarPlayDriver: NSObject, CPInterfaceControllerDelegate, CarInterfaceControllerDriver, @unchecked Sendable {
    typealias NativeTemplate = CPTemplate

    private let lock = NSLock()
    private weak var interfaceController: CPInterfaceController?
    private let controllerID: ObjectIdentifier
    private var gridImageProviderLookup: (@Sendable () -> (@Sendable (String, String) -> UIImage?)?)?
    private weak var client: CarInterfaceControllerClient<RealCarPlayDriver>?
    private var detached = false

    init(
        interfaceController: CPInterfaceController,
        gridImageProviderLookup: @escaping @Sendable () -> (@Sendable (String, String) -> UIImage?)?
    ) {
        self.interfaceController = interfaceController
        self.controllerID = ObjectIdentifier(interfaceController)
        self.gridImageProviderLookup = gridImageProviderLookup
        super.init()
        runSerialized { [weak self] in
            guard let self, let controller = self.currentController() else { return }
            MainActor.assumeIsolated {
                controller.delegate = self
            }
        }
    }

    func setClient(_ client: CarInterfaceControllerClient<RealCarPlayDriver>) {
        lock.lock()
        if !detached {
            self.client = client
        }
        lock.unlock()
    }

    func matches(_ controller: CPInterfaceController) -> Bool {
        ObjectIdentifier(controller) == controllerID
    }

    var isAlive: Bool {
        currentController() != nil
    }

    var liveTemplates: [CPTemplate] {
        guard let controller = currentController() else { return [] }
        return MainActor.assumeIsolated {
            controller.templates
        }
    }

    private func currentController() -> CPInterfaceController? {
        lock.lock()
        defer { lock.unlock() }
        guard !detached else { return nil }
        return interfaceController
    }

    private func currentClient() -> CarInterfaceControllerClient<RealCarPlayDriver>? {
        lock.lock()
        defer { lock.unlock() }
        guard !detached else { return nil }
        return client
    }

    func runSerialized(_ work: @escaping @Sendable () -> Void) {
        if Thread.isMainThread {
            work()
        } else {
            DispatchQueue.main.async {
                work()
            }
        }
    }

    func buildTemplate(for rendered: CarTemplatePolicy.RenderedTemplate) -> CPTemplate {
        MainActor.assumeIsolated {
            buildCPTemplate(for: rendered)
        }
    }

    func updateInPlace(existing: CPTemplate, with rendered: CarTemplatePolicy.RenderedTemplate) -> Bool {
        MainActor.assumeIsolated {
            updateCPTemplateInPlace(existing: existing, with: rendered)
        }
    }

    func setRootTemplate(
        _ template: CPTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        guard let controller = currentController() else {
            completion(false)
            return
        }
        MainActor.assumeIsolated {
            controller.setRootTemplate(template, animated: animated) { success, error in
                completion(success && error == nil)
            }
        }
    }

    func pushTemplate(
        _ template: CPTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        guard let controller = currentController() else {
            completion(false)
            return
        }
        MainActor.assumeIsolated {
            controller.pushTemplate(template, animated: animated) { success, error in
                completion(success && error == nil)
            }
        }
    }

    func popTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        guard let controller = currentController() else {
            completion(false)
            return
        }
        MainActor.assumeIsolated {
            controller.popTemplate(animated: animated) { success, error in
                completion(success && error == nil)
            }
        }
    }

    func popToRootTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        guard let controller = currentController() else {
            completion(false)
            return
        }
        MainActor.assumeIsolated {
            controller.popToRootTemplate(animated: animated) { success, error in
                completion(success && error == nil)
            }
        }
    }

    func detachDriver() {
        let previousController: CPInterfaceController?
        lock.lock()
        if detached {
            lock.unlock()
            return
        }
        detached = true
        previousController = interfaceController
        interfaceController = nil
        gridImageProviderLookup = nil
        client = nil
        lock.unlock()

        runSerialized { [weak self, weak previousController] in
            MainActor.assumeIsolated {
                if let self, let controller = previousController, controller.delegate === self {
                    controller.delegate = nil
                }
            }
        }
    }

    // MARK: CPInterfaceControllerDelegate

    func templateDidDisappear(_ aTemplate: CPTemplate, animated: Bool) {
        currentClient()?.handleTemplateDidDisappear()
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
    private func updateCPTemplateInPlace(existing: CPTemplate, with rendered: CarTemplatePolicy.RenderedTemplate) -> Bool {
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
        let lookup = detached ? nil : gridImageProviderLookup
        lock.unlock()
        let provider = lookup?()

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
}

/// Concrete `CarSessionClient` binding `RealCarPlayDriver` to the pure-Foundation
/// `CarInterfaceControllerClient` stack coordinator.
private final class RealCarPlayClient: CarSessionClient, @unchecked Sendable {
    private let driver: RealCarPlayDriver
    private let client: CarInterfaceControllerClient<RealCarPlayDriver>

    init(
        interfaceController: CPInterfaceController,
        gridImageProviderLookup: @escaping @Sendable () -> (@Sendable (String, String) -> UIImage?)?
    ) {
        let driver = RealCarPlayDriver(
            interfaceController: interfaceController,
            gridImageProviderLookup: gridImageProviderLookup
        )
        let client = CarInterfaceControllerClient(driver: driver)
        driver.setClient(client)
        self.driver = driver
        self.client = client
    }

    func matches(_ controller: CPInterfaceController) -> Bool {
        driver.matches(controller)
    }

    var isConnected: Bool {
        client.isConnected
    }

    func setRootTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        client.setRootTemplate(template, animated: animated, completion: completion)
    }

    func pushTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        client.pushTemplate(template, animated: animated, completion: completion)
    }

    func popTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        client.popTemplate(animated: animated, completion: completion)
    }

    func popToRootTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        client.popToRootTemplate(animated: animated, completion: completion)
    }

    func updateTopTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        stackDepth: Int,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        client.updateTopTemplate(template, stackDepth: stackDepth, completion: completion)
    }

    func detach() {
        client.detach()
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
        let gridImageProvider = CarDynamicValueBox<@Sendable (String, String) -> UIImage?>()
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

            oldPolicy?.teardown()
            oldBridge?.detach()
            oldClient?.detach()
        }

        func installGridImageProvider(_ provider: (@Sendable (String, String) -> UIImage?)?) {
            gridImageProvider.set(provider)
        }

        func didConnect(interfaceController: CPInterfaceController) {
            _ = ensurePolicy()
            let bridge: CarPlaySessionBridge?
            let previousClient: RealCarPlayClient?
            lock.lock()
            guard !detached, customPresenter == nil, let currentBridge = sessionBridge else {
                lock.unlock()
                return
            }
            let providerBox = gridImageProvider
            let client = RealCarPlayClient(
                interfaceController: interfaceController,
                gridImageProviderLookup: { providerBox.get() }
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
            observers = []
            lock.unlock()

            gridImageProvider.detach()
            for token in oldObservers {
                NotificationCenter.default.removeObserver(token)
            }
            oldPolicy?.teardown()
            oldBridge?.detach()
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
