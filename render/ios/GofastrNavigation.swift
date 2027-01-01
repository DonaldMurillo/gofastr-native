import UIKit

class MobileNavigationController: UINavigationController {
    override var childForStatusBarStyle: UIViewController? { topViewController }

    override var supportedInterfaceOrientations: UIInterfaceOrientationMask {
        topViewController?.supportedInterfaceOrientations ?? super.supportedInterfaceOrientations
    }
}

private final class RootOnlyTabNavigationController: MobileNavigationController {
    override func pushViewController(_ viewController: UIViewController, animated: Bool) {
        viewController.hidesBottomBarWhenPushed = !viewControllers.isEmpty
        super.pushViewController(viewController, animated: animated)
    }

    override func setViewControllers(_ viewControllers: [UIViewController], animated: Bool) {
        for (index, controller) in viewControllers.enumerated() {
            controller.hidesBottomBarWhenPushed = index > 0
        }
        super.setViewControllers(viewControllers, animated: animated)
    }
}

private final class MobileTabMenuPopoverController: UITableViewController, UIPopoverPresentationControllerDelegate {
    private let items: [MobileTabItem]
    private let selectedRoute: String?
    private let accent: UIColor?
    private let onSelect: (MobileTabItem) -> Void

    init(items: [MobileTabItem], selectedRoute: String?, accent: UIColor?, interfaceStyle: UIUserInterfaceStyle, maxWidth: CGFloat, onSelect: @escaping (MobileTabItem) -> Void) {
        self.items = items
        self.selectedRoute = selectedRoute
        self.accent = accent
        self.onSelect = onSelect
        super.init(style: .plain)
        modalPresentationStyle = .popover
        overrideUserInterfaceStyle = interfaceStyle
        let width = min(272, max(224, maxWidth - 32))
        let height = CGFloat(min(items.count, 7)) * 46 + 12
        preferredContentSize = CGSize(width: width, height: height)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .clear
        tableView.backgroundColor = .clear
        tableView.rowHeight = 46
        tableView.separatorColor = .separator
        tableView.separatorInset = UIEdgeInsets(top: 0, left: 48, bottom: 0, right: 16)
        tableView.isScrollEnabled = items.count > 7
        tableView.tableHeaderView = UIView(frame: CGRect(x: 0, y: 0, width: 0, height: 6))
        tableView.tableFooterView = UIView(frame: CGRect(x: 0, y: 0, width: 0, height: 6))
    }

    func adaptivePresentationStyle(for controller: UIPresentationController) -> UIModalPresentationStyle { .none }

    func adaptivePresentationStyle(for controller: UIPresentationController, traitCollection: UITraitCollection) -> UIModalPresentationStyle { .none }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { items.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let item = items[indexPath.row]
        let cell = UITableViewCell(style: .default, reuseIdentifier: nil)
        cell.backgroundColor = .clear
        cell.selectionStyle = .default
        if indexPath.row == items.count - 1 {
            cell.separatorInset = UIEdgeInsets(top: 0, left: 0, bottom: 0, right: .greatestFiniteMagnitude)
        }
        let isSelected = item.push != true && item.route == selectedRoute
        let badge = (item.badge?.isEmpty == false) ? item.badge : nil
        cell.accessibilityIdentifier = "native.tab.menu.\(item.id)"
        cell.accessibilityLabel = badge.map { "\(item.label), \($0)" } ?? item.label
        cell.accessibilityTraits = isSelected ? [.button, .selected] : .button

        let stack = UIStackView()
        stack.axis = .horizontal
        stack.alignment = .center
        stack.spacing = 10
        stack.translatesAutoresizingMaskIntoConstraints = false

        let iconView = UIImageView(image: MobileTabController.symbolImage(for: item.icon ?? item.id))
        iconView.contentMode = .scaleAspectFit
        iconView.preferredSymbolConfiguration = UIImage.SymbolConfiguration(pointSize: 16, weight: isSelected ? .semibold : .medium)
        iconView.tintColor = isSelected ? (accent ?? .tintColor) : (item.push == true ? .secondaryLabel : .label)
        iconView.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            iconView.widthAnchor.constraint(equalToConstant: 22),
            iconView.heightAnchor.constraint(equalToConstant: 22),
        ])
        stack.addArrangedSubview(iconView)

        let titleLabel = UILabel()
        titleLabel.text = item.label
        titleLabel.font = .systemFont(ofSize: 15.5, weight: isSelected ? .semibold : .regular)
        titleLabel.textColor = isSelected ? (accent ?? .tintColor) : .label
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.setContentHuggingPriority(.defaultLow, for: .horizontal)
        stack.addArrangedSubview(titleLabel)

        if isSelected {
            let check = UIImageView(image: UIImage(systemName: "checkmark", withConfiguration: UIImage.SymbolConfiguration(pointSize: 13, weight: .semibold)))
            check.tintColor = accent ?? .tintColor
            check.contentMode = .scaleAspectFit
            check.setContentHuggingPriority(.required, for: .horizontal)
            stack.addArrangedSubview(check)
        }

        if let badge {
            let pill = UIView()
            pill.translatesAutoresizingMaskIntoConstraints = false
            pill.backgroundColor = UIColor(red: 225.0 / 255.0, green: 29.0 / 255.0, blue: 72.0 / 255.0, alpha: 1)
            pill.clipsToBounds = true
            if badge == "•" {
                pill.layer.cornerRadius = 4
                NSLayoutConstraint.activate([
                    pill.widthAnchor.constraint(equalToConstant: 8),
                    pill.heightAnchor.constraint(equalToConstant: 8),
                ])
            } else {
                let badgeLabel = UILabel()
                badgeLabel.translatesAutoresizingMaskIntoConstraints = false
                badgeLabel.text = badge
                badgeLabel.font = .monospacedDigitSystemFont(ofSize: 12, weight: .bold)
                badgeLabel.textColor = .white
                badgeLabel.textAlignment = .center
                badgeLabel.setContentHuggingPriority(.required, for: .horizontal)
                badgeLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
                pill.addSubview(badgeLabel)
                pill.layer.cornerRadius = 10
                pill.setContentHuggingPriority(.required, for: .horizontal)
                pill.setContentCompressionResistancePriority(.required, for: .horizontal)
                let tightWidth = pill.widthAnchor.constraint(equalToConstant: 20)
                tightWidth.priority = .defaultHigh
                NSLayoutConstraint.activate([
                    pill.heightAnchor.constraint(equalToConstant: 20),
                    pill.widthAnchor.constraint(greaterThanOrEqualToConstant: 20),
                    tightWidth,
                    badgeLabel.centerXAnchor.constraint(equalTo: pill.centerXAnchor),
                    badgeLabel.centerYAnchor.constraint(equalTo: pill.centerYAnchor),
                    badgeLabel.leadingAnchor.constraint(greaterThanOrEqualTo: pill.leadingAnchor, constant: 6),
                    badgeLabel.trailingAnchor.constraint(lessThanOrEqualTo: pill.trailingAnchor, constant: -6),
                ])
            }
            stack.addArrangedSubview(pill)
        }

        cell.contentView.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.leadingAnchor.constraint(equalTo: cell.contentView.leadingAnchor, constant: 16),
            stack.trailingAnchor.constraint(equalTo: cell.contentView.trailingAnchor, constant: -16),
            stack.topAnchor.constraint(equalTo: cell.contentView.topAnchor),
            stack.bottomAnchor.constraint(equalTo: cell.contentView.bottomAnchor),
        ])
        return cell
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        let chosen = items[indexPath.row]
        dismiss(animated: true) { [onSelect] in
            onSelect(chosen)
        }
    }
}

final class MobileTabController: UITabBarController, UITabBarControllerDelegate, UINavigationControllerDelegate {
    override var childForStatusBarStyle: UIViewController? {
        (selectedViewController as? UINavigationController)?.topViewController ?? selectedViewController
    }

    override var supportedInterfaceOrientations: UIInterfaceOrientationMask {
        let active = (selectedViewController as? UINavigationController)?.topViewController ?? selectedViewController
        return active?.supportedInterfaceOrientations ?? super.supportedInterfaceOrientations
    }

    private let host: MobileHost
    private var tabModels: [MobileTab]
    private let initial: NativeScreenController
    private let storageKey: String
    private let metadata: MobileNavigationMetadata?
    private var navigations: [UINavigationController] = []
    private var activeMenuRoutes: [Int: String] = [:]
    private var restoring = true
    private var cancelled = false
    private var switching = false
    private var restoredRoutes = Set<String>()
    private var appliedTabMetadataGeneration = 0
    var ready: (() -> Void)?

    fileprivate static func symbolImage(for name: String) -> UIImage? {
        let symbols = ["notes": "note.text", "files": "folder", "file": "folder", "settings": "gearshape", "refresh": "arrow.clockwise", "device": "iphone", "build": "shippingbox", "list": "list.bullet", "info": "info.circle", "compose": "square.and.pencil", "share": "square.and.arrow.up"]
        return UIImage(systemName: symbols[name] ?? name) ?? UIImage(systemName: "square.grid.2x2")
    }

    init(screen: MobileScreen, host: MobileHost, reply: MobileReply, restoreHistory: Bool = true) {
        self.host = host
        initial = NativeScreenController(screen, host: host, reply: reply)
        var identifiers = Set<String>()
        tabModels = Array((screen.tabs ?? []).filter {
            !$0.id.isEmpty && $0.id.utf8.count <= 128 && identifiers.insert($0.id).inserted && MobileLocalRoute.validate($0.route) != nil
        }.prefix(MobileNavigationMetadata.maximumTabs))
        storageKey = "gofastr.native.navigation.v1." + host.backend.root()
        if restoreHistory, let data = UserDefaults.standard.data(forKey: storageKey), data.count <= 65536 {
            metadata = try? JSONDecoder().decode(MobileNavigationMetadata.self, from: data)
        } else { metadata = nil }
        super.init(nibName: nil, bundle: nil)
        delegate = self
        let chrome = screen.theme.map { MobileFormChrome(theme: $0) }
        navigations = tabModels.map { tab in
            let placeholder = UIViewController()
            placeholder.title = tab.label
            placeholder.navigationItem.largeTitleDisplayMode = .always
            placeholder.view.backgroundColor = chrome?.canvas ?? .systemBackground
            let navigation = tab.hideBarOnPush == true
                ? RootOnlyTabNavigationController(rootViewController: placeholder)
                : MobileNavigationController(rootViewController: placeholder)
            navigation.navigationBar.prefersLargeTitles = true
            navigation.delegate = self
            let image = Self.symbolImage(for: tab.icon ?? tab.id)
            navigation.tabBarItem = UITabBarItem(title: tab.label, image: image, selectedImage: nil)
            navigation.tabBarItem.accessibilityIdentifier = "native.tab.\(tab.id)"
            applyTabMetadata(tab, to: navigation.tabBarItem)
            return navigation
        }
        viewControllers = navigations
        appliedTabMetadataGeneration = initial.tabMetadataGeneration
        customizableViewControllers = []
        selectedIndex = tabModels.firstIndex { $0.id == screen.activeTab && $0.isRegularTab }
            ?? tabModels.firstIndex { $0.isRegularTab }
            ?? 0
        if let chrome {
            MobileFormChrome.applyContainerInterfaceStyle(chrome.interfaceStyle, to: self)
            if let accent = chrome.accentColor {
                tabBar.tintColor = accent
            }
            for navigation in navigations {
                MobileFormChrome.applyContainerInterfaceStyle(chrome.interfaceStyle, to: navigation)
                if let accent = chrome.accentColor {
                    navigation.navigationBar.tintColor = accent
                }
            }
        }
        tabBar.isUserInteractionEnabled = false
        view.isUserInteractionEnabled = false
        host.navigationChanged = { [weak self] in self?.persist() }
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func restore() { restoreTab(0) }

    private func applyTabMetadata(_ tab: MobileTab, to item: UITabBarItem) {
        if item.title != tab.label { item.title = tab.label }
        if item.accessibilityLabel != tab.label { item.accessibilityLabel = tab.label }
        let badge = (tab.badge?.isEmpty == false) ? tab.badge : nil
        if item.badgeValue != badge { item.badgeValue = badge }
        if let hex = tab.badgeColor, !hex.isEmpty {
            item.badgeColor = MobileViewTreeHost.color(hex: hex)
        } else {
            item.badgeColor = nil
        }
    }

    func syncTabs(_ tabs: [MobileTab]?, generation: Int) {
        guard let tabs, !tabs.isEmpty, generation > appliedTabMetadataGeneration else { return }
        appliedTabMetadataGeneration = generation
        let byID = Dictionary(tabs.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        for (index, model) in tabModels.enumerated() where index < navigations.count {
            if let updated = byID[model.id] {
                applyTabMetadata(updated, to: navigations[index].tabBarItem)
                if model.isMenuTab, let updatedItems = updated.items {
                    let valid = updatedItems.filter { MobileLocalRoute.validate($0.route) != nil }
                    if !valid.isEmpty {
                        tabModels[index].items = valid
                    }
                }
            }
        }
    }

    func cancel() {
        guard !cancelled else { return }
        cancelled = true
        restoring = false
        ready = nil
        allRetainedScreens.forEach { $0.closeSession() }
    }

    // Invalidate restoration and selection callbacks before UIKit starts
    // removing children. didShow must not put the old routes back on disk.
    func purge() {
        cancel()
        host.navigationChanged = nil
        UserDefaults.standard.removeObject(forKey: storageKey)
        delegate = nil
        for navigation in navigations { navigation.delegate = nil }
        setViewControllers([], animated: false)
        navigations.removeAll()
    }

    private func restoreTab(_ index: Int) {
        guard !cancelled else { return }
        guard index < tabModels.count else {
            restoring = false
            tabBar.isUserInteractionEnabled = true
            view.isUserInteractionEnabled = true
            let hasRegularTab = navigations.enumerated().contains { idx, nav in
                tabModels[idx].isRegularTab && nav.tabBarItem.isEnabled
            }
            if !hasRegularTab, let regularIndex = tabModels.firstIndex(where: { $0.isRegularTab }) {
                navigations[regularIndex].setViewControllers([initial], animated: false)
                navigations[regularIndex].tabBarItem.isEnabled = true
            }
            if metadata?.version == 1, let active = metadata?.activeTab,
               let activeIdx = tabModels.firstIndex(where: { $0.id == active && $0.isRegularTab }),
               navigations[activeIdx].tabBarItem.isEnabled {
                selectedIndex = activeIdx
            } else if !tabModels.indices.contains(selectedIndex) || !tabModels[selectedIndex].isRegularTab || !navigations[selectedIndex].tabBarItem.isEnabled {
                selectedIndex = tabModels.indices.first { tabModels[$0].isRegularTab && navigations[$0].tabBarItem.isEnabled } ?? 0
            }
            if initial.navigationController == nil {
                if initial.hasUncertainEditor { navigations[selectedIndex].pushViewController(initial, animated: false) }
                else { initial.closeSession() }
            }
            if let uncertain = navigations.firstIndex(where: { navigation in
                navigation.viewControllers.contains { ($0 as? NativeScreenController)?.hasUncertainEditor == true }
            }) { selectedIndex = uncertain }
            persist()
            ready?()
            return
        }
        let tab = tabModels[index]
        if !tab.isRegularTab {
            navigations[index].tabBarItem.isEnabled = true
            restoreTab(index + 1)
            return
        }
        if tab.route == initial.route {
            navigations[index].setViewControllers([initial], animated: false)
            restoredRoutes.insert(initial.route)
            restoreStack(index, routes: metadata?.routes(for: tab) ?? [tab.route], depth: 1)
            return
        }
        let host = self.host
        openRestorationRoute(tab.route) { [weak self] result in
            guard let self, !self.cancelled else { host.closeStale(result); return }
            guard case .success(let reply) = result, reply.error == nil, let screen = reply.screen else {
                self.navigations[index].tabBarItem.isEnabled = false
                self.restoreTab(index + 1)
                return
            }
            let controller = NativeScreenController(screen, host: self.host, reply: reply)
            self.navigations[index].setViewControllers([controller], animated: false)
            self.restoredRoutes.insert(screen.route)
            self.restoreStack(index, routes: self.metadata?.routes(for: tab) ?? [tab.route], depth: 1)
        }
    }

    private func restoreStack(_ index: Int, routes: [String], depth: Int) {
        guard !cancelled else { return }
        guard depth < routes.count, !restoredRoutes.contains(routes[depth]),
              (navigations[index].topViewController as? NativeScreenController)?.hasUncertainEditor != true else {
            restoreTab(index + 1)
            return
        }
        let host = self.host
        openRestorationRoute(routes[depth]) { [weak self] result in
            guard let self, !self.cancelled else { host.closeStale(result); return }
            guard case .success(let reply) = result, reply.error == nil, let screen = reply.screen else {
                self.restoreTab(index + 1)
                return
            }
            let controller = NativeScreenController(screen, host: self.host, reply: reply)
            self.restoredRoutes.insert(screen.route)
            self.navigations[index].setViewControllers(self.navigations[index].viewControllers + [controller], animated: false)
            self.restoreStack(index, routes: routes, depth: depth + 1)
        }
    }

    private func openRestorationRoute(_ route: String, completion: @escaping (Result<MobileReply, Error>) -> Void) {
        host.render(route, values: [:]) { [weak self] result in
            guard let self, !self.cancelled else { return }
            guard case .success(let response) = result, let screen = response.screen else { completion(.failure(MobileHost.failure(nil))); return }
            let retained = self.allRetainedScreens
            guard MobileRestorationSafety.canOpen(route: screen.route, draftKey: screen.form?.draft?.key, editor: screen.form != nil,
                retained: retained.map { MobileRetainedRoute(route: $0.route, draftKey: $0.draftKey, uncertain: $0.hasUncertainEditor) }) else {
                completion(.failure(MobileHost.failure(nil)))
                return
            }
            self.host.open(route, completion: completion)
        }
    }

    private func openRetainingTabRoute(_ route: String, from current: UINavigationController,
                                       onOpen: @escaping (MobileScreen, MobileReply) -> Void) {
        let generation = host.foregroundGeneration
        let source = current.topViewController as? NativeScreenController
        let retaining = source?.instanceID ?? allRetainedScreens.compactMap(\.instanceID).first
        switching = true
        source?.setNavigationInFlight(true)
        let host = self.host
        let finishOpen: (Result<MobileReply, Error>) -> Void = { [weak self] result in
            source?.setNavigationInFlight(false)
            guard let self else { host.closeStale(result, keeping: retaining); return }
            self.switching = false
            guard !self.cancelled, self.host.active, !self.host.privacyShielded,
                  !self.host.foreground.isActive, self.host.foregroundGeneration == generation,
                  self.selectedViewController === current,
                  source == nil || current.topViewController === source,
                  source?.navigationBlocked != true,
                  self.presentedViewController == nil, current.presentedViewController == nil else {
                host.closeStale(result, keeping: retaining)
                return
            }
            guard case .success(let reply) = result, reply.error == nil, let screen = reply.screen,
                  retaining == nil || reply.instance != retaining else {
                host.closeStale(result, keeping: retaining)
                let message = (try? result.get())?.error?.message
                let error = message.map { NSError(domain: "GoFastrMobile", code: 1, userInfo: [NSLocalizedDescriptionKey: $0]) } ?? MobileHost.failure(nil)
                source?.showFailure(error)
                return
            }
            onOpen(screen, reply)
        }
        if let retaining, host.supportsRetainingOpen {
            host.open(route, from: retaining, replacing: false, completion: finishOpen)
            return
        }
        host.render(route, values: [:]) { [weak self] preview in
            guard let self else {
                source?.setNavigationInFlight(false)
                return
            }
            guard !self.cancelled, self.host.active, !self.host.privacyShielded,
                  !self.host.foreground.isActive, self.host.foregroundGeneration == generation,
                  self.selectedViewController === current,
                  source == nil || current.topViewController === source,
                  self.presentedViewController == nil, current.presentedViewController == nil else {
                source?.setNavigationInFlight(false)
                self.switching = false
                return
            }
            guard case .success(let response) = preview, let screen = response.screen else {
                source?.setNavigationInFlight(false)
                self.switching = false
                source?.showFailure(MobileHost.failure(nil))
                return
            }
            let retained = self.allRetainedScreens.map {
                MobileRetainedRoute(route: $0.route, draftKey: $0.draftKey, uncertain: $0.hasUncertainEditor)
            }
            guard MobileRestorationSafety.canOpen(route: screen.route, draftKey: screen.form?.draft?.key, editor: screen.form != nil, retained: retained) else {
                source?.setNavigationInFlight(false)
                self.switching = false
                source?.showFailure(NSError(domain: "GoFastrMobile", code: 1, userInfo: [NSLocalizedDescriptionKey: "This draft is already open. Return to that screen to continue editing it."]))
                return
            }
            host.open(route, from: retaining, replacing: false, completion: finishOpen)
        }
    }

    private func presentSheetTab(_ tab: MobileTab, from current: UINavigationController) {
        openRetainingTabRoute(tab.route, from: current) { [weak self] screen, reply in
            guard let self else { return }
            let controller = NativeScreenController(screen, host: self.host, reply: reply)
            self.syncTabs(screen.tabs, generation: controller.tabMetadataGeneration)
            let sheet = UINavigationController(rootViewController: controller)
            if let theme = screen.theme {
                let chrome = MobileFormChrome(theme: theme)
                MobileFormChrome.applyContainerInterfaceStyle(chrome.interfaceStyle, to: sheet)
                if let accent = chrome.accentColor {
                    sheet.navigationBar.tintColor = accent
                }
            }
            sheet.sheetPresentationController?.detents = [.medium(), .large()]
            sheet.sheetPresentationController?.prefersGrabberVisible = true
            self.present(sheet, animated: true)
        }
    }

    private func tabBarSlotRect(for index: Int) -> CGRect {
        let count = max(1, tabModels.count)
        let width = tabBar.bounds.width / CGFloat(count)
        let visualIndex = tabBar.effectiveUserInterfaceLayoutDirection == .rightToLeft ? (count - 1 - index) : index
        return CGRect(x: CGFloat(visualIndex) * width, y: 0, width: width, height: tabBar.bounds.height)
    }

    private func presentTabMenu(at target: Int, from current: UINavigationController) {
        guard tabModels.indices.contains(target) else { return }
        let items = (tabModels[target].items ?? []).filter { MobileLocalRoute.validate($0.route) != nil }
        guard !items.isEmpty, presentedViewController == nil, current.presentedViewController == nil else { return }
        let popoverMenu = MobileTabMenuPopoverController(
            items: items,
            selectedRoute: activeMenuRoutes[target],
            accent: tabBar.tintColor,
            interfaceStyle: overrideUserInterfaceStyle,
            maxWidth: view.bounds.width
        ) { [weak self] chosen in
            self?.selectMenuItem(chosen, forTab: target, from: current)
        }
        if let popover = popoverMenu.popoverPresentationController {
            popover.delegate = popoverMenu
            popover.sourceView = tabBar
            popover.sourceRect = tabBarSlotRect(for: target)
            popover.permittedArrowDirections = .down
        }
        present(popoverMenu, animated: true)
    }

    private func selectMenuItem(_ item: MobileTabItem, forTab target: Int, from current: UINavigationController) {
        guard !cancelled, !restoring, !switching, !host.foreground.isActive,
              host.active, !host.privacyShielded,
              presentedViewController == nil, current.presentedViewController == nil,
              tabModels.indices.contains(target), navigations.indices.contains(target),
              selectedViewController === current else { return }
        let targetNav = navigations[target]
        let source = current.topViewController as? NativeScreenController
        if item.push != true, activeMenuRoutes[target] == item.route,
           targetNav.viewControllers.first is NativeScreenController {
            if selectedIndex == target {
                guard targetNav.viewControllers.count > 1 else { return }
                let departing = targetNav.viewControllers.dropFirst().compactMap { $0 as? NativeScreenController }
                guard departing.allSatisfy({ !$0.navigationBlocked && !$0.hasUncertainEditor }),
                      departing.dropLast().allSatisfy({ !$0.hasDirtyForm }) else { return }
                guard let top = targetNav.topViewController as? NativeScreenController else {
                    targetNav.popToRootViewController(animated: true)
                    return
                }
                switching = true
                top.prepareForNavigation { [weak self] safe in
                    guard let self, !self.cancelled else { return }
                    self.switching = false
                    guard safe, self.selectedViewController === targetNav,
                          targetNav.topViewController === top, top.navigationStillSafe,
                          self.activeMenuRoutes[target] == item.route else { return }
                    let currentDeparting = targetNav.viewControllers.dropFirst().compactMap { $0 as? NativeScreenController }
                    guard currentDeparting.allSatisfy({ !$0.navigationBlocked && !$0.hasUncertainEditor }),
                          currentDeparting.dropLast().allSatisfy({ !$0.hasDirtyForm }) else { return }
                    targetNav.popToRootViewController(animated: true)
                }
                return
            }
            guard let source else {
                (targetNav.topViewController as? NativeScreenController)?.skipRefreshOnAppear = true
                selectedIndex = target
                return
            }
            switching = true
            source.prepareForNavigation { [weak self] safe in
                guard let self, !self.cancelled else { return }
                self.switching = false
                guard safe, self.selectedViewController === current,
                      current.topViewController === source, source.navigationStillSafe,
                      self.activeMenuRoutes[target] == item.route,
                      targetNav.viewControllers.first is NativeScreenController else { return }
                (targetNav.topViewController as? NativeScreenController)?.skipRefreshOnAppear = true
                self.selectedIndex = target
            }
            return
        }
        let canReplaceTargetStack: () -> Bool = {
            targetNav.viewControllers.allSatisfy {
                guard let existing = $0 as? NativeScreenController else { return true }
                return !existing.navigationBlocked && !existing.hasUncertainEditor && (existing === source || !existing.hasDirtyForm)
            }
        }
        if item.push != true {
            guard canReplaceTargetStack() else { return }
        }
        let openItem = { [weak self] in
            guard let self, !self.cancelled, self.selectedViewController === current else { return }
            self.openRetainingTabRoute(item.route, from: current) { [weak self] screen, reply in
                guard let self else { return }
                let controller = NativeScreenController(screen, host: self.host, reply: reply)
                self.syncTabs(screen.tabs, generation: controller.tabMetadataGeneration)
                if item.push == true {
                    current.pushViewController(controller, animated: true)
                    self.persist()
                    return
                }
                guard canReplaceTargetStack() else {
                    controller.closeSession()
                    return
                }
                let previous = targetNav.viewControllers.compactMap { $0 as? NativeScreenController }
                targetNav.setViewControllers([controller], animated: false)
                previous.forEach { $0.closeSession() }
                self.activeMenuRoutes[target] = item.route
                self.selectedIndex = target
            }
        }
        guard let source else {
            openItem()
            return
        }
        switching = true
        source.prepareForNavigation { [weak self] safe in
            guard let self, !self.cancelled else { return }
            self.switching = false
            guard safe, self.selectedViewController === current,
                  current.topViewController === source, source.navigationStillSafe else { return }
            openItem()
        }
    }

    func tabBarController(_ tabBarController: UITabBarController, shouldSelect viewController: UIViewController) -> Bool {
        guard !cancelled, !restoring, !switching, !host.foreground.isActive, presentedViewController == nil,
              let current = selectedViewController as? UINavigationController,
              current.presentedViewController == nil else { return false }
        let target = viewControllers?.firstIndex(of: viewController)
        guard target != nil || viewController === moreNavigationController else { return false }
        if let target, tabModels.indices.contains(target), tabModels[target].isMenuTab {
            guard (current.topViewController as? NativeScreenController)?.navigationBlocked != true else { return false }
            presentTabMenu(at: target, from: current)
            return false
        }
        if let target, tabModels.indices.contains(target), tabModels[target].sheet == true {
            guard (current.topViewController as? NativeScreenController)?.navigationBlocked != true else { return false }
            presentSheetTab(tabModels[target], from: current)
            return false
        }
        if viewController === selectedViewController { return false }
        guard let screen = current.topViewController as? NativeScreenController else {
            (viewController as? UINavigationController)?.topViewController.flatMap { $0 as? NativeScreenController }?.skipRefreshOnAppear = true
            return true
        }
        switching = true
        screen.prepareForNavigation { [weak self] safe in
            guard let self, !self.cancelled else { return }
            self.switching = false
            guard safe else { return }
            (viewController as? UINavigationController)?.topViewController.flatMap { $0 as? NativeScreenController }?.skipRefreshOnAppear = true
            self.selectedViewController = viewController
            self.persist()
        }
        return false
    }

    func tabBarController(_ tabBarController: UITabBarController, didSelect viewController: UIViewController) { persist() }

    func navigationController(_ navigationController: UINavigationController, didShow viewController: UIViewController, animated: Bool) { persist() }

    var canOpenRoute: Bool {
        !cancelled && !restoring && !switching && !host.foreground.isActive && presentedViewController == nil &&
        activeNavigation?.presentedViewController == nil && (activeNavigation?.topViewController as? NativeScreenController)?.navigationBlocked == false
    }

    var activeNavigation: UINavigationController? { selectedViewController as? UINavigationController }

    func open(_ route: String, draftKey: String?) {
        guard canOpenRoute, let source = activeNavigation?.topViewController as? NativeScreenController else { return }
        switching = true
        source.prepareForNavigation { [weak self] safe in
            guard let self, !self.cancelled else { return }
            guard safe else { self.switching = false; return }
            for (index, navigation) in self.navigations.enumerated() {
                if let target = navigation.viewControllers.firstIndex(where: {
                    guard let screen = $0 as? NativeScreenController else { return false }
                    return screen.route == route || (draftKey != nil && screen.draftKey == draftKey)
                }) {
                    guard navigation.viewControllers.dropFirst(target + 1).allSatisfy({ ($0 as? NativeScreenController)?.navigationBlocked != true }) else {
                        self.switching = false
                        return
                    }
                    for removed in navigation.viewControllers.dropFirst(target + 1) { (removed as? NativeScreenController)?.closeSession() }
                    (navigation.viewControllers[target] as? NativeScreenController)?.skipRefreshOnAppear = true
                    navigation.popToViewController(navigation.viewControllers[target], animated: false)
                    self.selectedIndex = index
                    self.switching = false
                    self.persist()
                    return
                }
            }
            guard self.navigations.flatMap(\.viewControllers).allSatisfy({ ($0 as? NativeScreenController)?.hasUncertainEditor != true }) else {
                self.switching = false
                return
            }
            source.setNavigationInFlight(true)
            let host = self.host
            host.open(route) { [weak self] result in
                guard let self, !self.cancelled else { host.closeStale(result); return }
                source.setNavigationInFlight(false)
                self.switching = false
                guard source.navigationStillSafe else {
                    self.host.closeStale(result)
                    return
                }
                guard case .success(let reply) = result, reply.error == nil, let screen = reply.screen else {
                    source.showFailure(MobileHost.failure(nil))
                    return
                }
                let path = route.split(separator: "?", maxSplits: 1).first.map(String.init) ?? route
                let target = self.tabModels.indices.filter {
                    let root = self.tabModels[$0].route.split(separator: "?", maxSplits: 1).first.map(String.init) ?? self.tabModels[$0].route
                    return self.tabModels[$0].isRegularTab && self.navigations[$0].tabBarItem.isEnabled && (path == root || path.hasPrefix(root + "/"))
                }.max { self.tabModels[$0].route.count < self.tabModels[$1].route.count } ?? self.selectedIndex
                self.selectedIndex = target
                self.navigations[target].pushViewController(NativeScreenController(screen, host: self.host, reply: reply), animated: true)
                self.persist()
            }
        }
    }

    func persist() {
        guard !cancelled, !restoring, tabModels.indices.contains(selectedIndex), tabModels[selectedIndex].isRegularTab else { return }
        var stacks: [String: [String]] = [:]
        for (index, tab) in tabModels.enumerated() where tab.isRegularTab {
            let controllers = navigations[index].viewControllers.compactMap { $0 as? NativeScreenController }.filter { $0.protectionReturnRoute == nil }
            let routes = controllers.prefix(MobileNavigationMetadata.maximumDepth).map(\.route)
            if routes.first == tab.route, routes.allSatisfy({ MobileLocalRoute.validate($0) != nil }) { stacks[tab.id] = routes }
        }
        let metadata = MobileNavigationMetadata(version: 1, activeTab: tabModels[selectedIndex].id, stacks: stacks)
        if let data = try? JSONEncoder().encode(metadata), data.count <= 65536 { UserDefaults.standard.set(data, forKey: storageKey) }
    }

    private var presentedScreens: [NativeScreenController] {
        var result: [NativeScreenController] = []
        var seen = Set<ObjectIdentifier>()
        var queue: [UIViewController] = [self] + navigations
        while !queue.isEmpty {
            let holder = queue.removeFirst()
            var presented = holder.presentedViewController
            while let controller = presented {
                let id = ObjectIdentifier(controller)
                if seen.insert(id).inserted {
                    if let nav = controller as? UINavigationController {
                        result.append(contentsOf: nav.viewControllers.compactMap { $0 as? NativeScreenController })
                    } else if let screen = controller as? NativeScreenController {
                        result.append(screen)
                    }
                    queue.append(controller)
                }
                presented = controller.presentedViewController
            }
        }
        return result
    }

    var retainedScreens: [NativeScreenController] {
        navigations.flatMap(\.viewControllers).compactMap { $0 as? NativeScreenController } + presentedScreens
    }

    var allRetainedScreens: [NativeScreenController] {
        let mounted = retainedScreens
        return initial.navigationController == nil ? mounted + [initial] : mounted
    }

    func retireProtectedScreens() {
        for (index, navigation) in navigations.enumerated() {
            let retained = navigation.viewControllers.filter { controller in
                guard let screen = controller as? NativeScreenController, screen.protectionReturnRoute != nil else { return true }
                screen.retireProtectedScreen()
                return false
            }
            navigation.setViewControllers(retained, animated: false)
            if retained.isEmpty {
                activeMenuRoutes.removeValue(forKey: index)
                if selectedIndex == index,
                   let regular = tabModels.indices.first(where: { tabModels[$0].isRegularTab && navigations[$0].tabBarItem.isEnabled }) {
                    selectedIndex = regular
                }
            }
        }
        let protectedPresented = presentedScreens.filter { $0.protectionReturnRoute != nil }
        if !protectedPresented.isEmpty {
            protectedPresented.forEach { $0.retireProtectedScreen() }
            if presentedViewController != nil { dismiss(animated: false) }
            for navigation in navigations where navigation.presentedViewController != nil {
                navigation.dismiss(animated: false)
            }
        }
        persist()
    }
}
