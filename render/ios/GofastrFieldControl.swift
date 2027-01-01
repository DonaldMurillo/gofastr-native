import UIKit

final class MobileTypedControl: UIStackView {
    private(set) var field: MobileField
    let isGroupedRow: Bool
    private var storedValue: String
    private var menuField: MobileField?
    private var menuValue: String?
    private var menuLocalization: MobileScreenLocalization?
    private var enabled = true
    private var currentChrome = MobileFormChrome(theme: nil)
    private let toggle = UISwitch()
    let select = UIButton(type: .system)
    private let selectChevron = UIImageView()
    private let rowTitleLabel = UILabel()
    private let rowValueLabel = UILabel()
    private let rowContentStack = UIStackView()
    private let rowTrailingStack = UIStackView()
    private let picker = UIDatePicker()
    private let clear = UIButton(type: .system)
    private let set = UIButton(type: .system)
    private let empty = UILabel()
    var changed: (() -> Void)?
    var onPresent: ((UIViewController) -> Void)?

    private var isPickerKind: Bool { field.kind == "select" || field.kind == "combobox" }

    init(_ field: MobileField, groupedRow: Bool = false) {
        self.field = field
        self.isGroupedRow = groupedRow
        storedValue = field.value
        super.init(frame: .zero)
        axis = .horizontal
        alignment = isPickerKind ? .fill : (groupedRow ? .center : .leading)
        spacing = 8
        if field.kind == "toggle" {
            toggle.setContentHuggingPriority(.required, for: .horizontal)
            toggle.setContentCompressionResistancePriority(.required, for: .horizontal)
            addArrangedSubview(toggle)
            toggle.addTarget(self, action: #selector(toggled), for: .valueChanged)
            toggle.accessibilityIdentifier = "native.field.\(field.key)"
            toggle.accessibilityLabel = field.label
        } else if isPickerKind {
            let symbolName = field.kind == "combobox" ? "chevron.right" : "chevron.up.chevron.down"
            selectChevron.image = UIImage(
                systemName: symbolName,
                withConfiguration: UIImage.SymbolConfiguration(pointSize: 12, weight: .semibold)
            )
            selectChevron.tintColor = .secondaryLabel
            selectChevron.contentMode = .scaleAspectFit
            selectChevron.isUserInteractionEnabled = false
            selectChevron.isAccessibilityElement = false
            selectChevron.setContentHuggingPriority(.required, for: .horizontal)
            selectChevron.setContentCompressionResistancePriority(.required, for: .horizontal)

            select.accessibilityIdentifier = "native.field.\(field.key)"
            select.accessibilityLabel = field.label + (field.required == true ? " (required)" : "")
            select.showsMenuAsPrimaryAction = field.kind == "select"
            if field.kind == "combobox" {
                select.addTarget(self, action: #selector(openCombobox), for: .touchUpInside)
            }

            if groupedRow {
                select.heightAnchor.constraint(greaterThanOrEqualToConstant: 48).isActive = true
                rowTitleLabel.font = .preferredFont(forTextStyle: .subheadline)
                rowTitleLabel.adjustsFontForContentSizeCategory = true
                rowTitleLabel.numberOfLines = 0
                rowTitleLabel.isUserInteractionEnabled = false
                rowTitleLabel.isAccessibilityElement = false
                rowTitleLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
                rowTitleLabel.setContentHuggingPriority(.defaultHigh, for: .horizontal)

                rowValueLabel.font = .preferredFont(forTextStyle: .subheadline)
                rowValueLabel.adjustsFontForContentSizeCategory = true
                rowValueLabel.textAlignment = .right
                rowValueLabel.numberOfLines = 1
                rowValueLabel.lineBreakMode = .byTruncatingTail
                rowValueLabel.isUserInteractionEnabled = false
                rowValueLabel.isAccessibilityElement = false
                rowValueLabel.setContentHuggingPriority(.defaultLow, for: .horizontal)
                rowValueLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

                rowTrailingStack.axis = .horizontal
                rowTrailingStack.alignment = .center
                rowTrailingStack.spacing = 6
                rowTrailingStack.isUserInteractionEnabled = false
                rowTrailingStack.isAccessibilityElement = false
                rowTrailingStack.addArrangedSubview(rowValueLabel)
                rowTrailingStack.addArrangedSubview(selectChevron)

                rowContentStack.axis = traitCollection.preferredContentSizeCategory.isAccessibilityCategory ? .vertical : .horizontal
                rowContentStack.alignment = rowContentStack.axis == .vertical ? .fill : .center
                rowContentStack.spacing = rowContentStack.axis == .vertical ? 4 : 12
                rowContentStack.isUserInteractionEnabled = false
                rowContentStack.isAccessibilityElement = false
                rowContentStack.translatesAutoresizingMaskIntoConstraints = false
                rowContentStack.addArrangedSubview(rowTitleLabel)
                rowContentStack.addArrangedSubview(rowTrailingStack)
                select.addSubview(rowContentStack)
                NSLayoutConstraint.activate([
                    rowContentStack.topAnchor.constraint(equalTo: select.topAnchor, constant: 12),
                    rowContentStack.bottomAnchor.constraint(equalTo: select.bottomAnchor, constant: -12),
                    rowContentStack.leadingAnchor.constraint(equalTo: select.leadingAnchor, constant: 16),
                    rowContentStack.trailingAnchor.constraint(equalTo: select.trailingAnchor, constant: -14),
                ])
            } else {
                select.titleLabel?.font = .preferredFont(forTextStyle: .body)
                select.titleLabel?.adjustsFontForContentSizeCategory = true
                select.titleLabel?.numberOfLines = 0
                select.contentHorizontalAlignment = .leading
                select.layer.cornerRadius = MobileFormChrome.cornerRadius
                select.layer.cornerCurve = .continuous
                select.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
                selectChevron.translatesAutoresizingMaskIntoConstraints = false
                select.addSubview(selectChevron)
                NSLayoutConstraint.activate([
                    selectChevron.trailingAnchor.constraint(equalTo: select.trailingAnchor, constant: -12),
                    selectChevron.centerYAnchor.constraint(equalTo: select.centerYAnchor),
                ])
            }

            select.configurationUpdateHandler = { [weak self] button in
                guard let self, var config = button.configuration else { return }
                let highlighted = button.isHighlighted && button.isEnabled
                if self.isGroupedRow {
                    config.background.backgroundColor = highlighted
                        ? self.currentChrome.divider.withAlphaComponent(0.35)
                        : .clear
                } else {
                    config.background.backgroundColor = highlighted
                        ? self.currentChrome.divider.withAlphaComponent(0.35)
                        : self.currentChrome.surface
                    config.background.strokeColor = self.currentChrome.border.resolvedColor(with: self.traitCollection)
                    config.background.strokeWidth = MobileFormChrome.borderWidth
                }
                button.configuration = config
            }
            addArrangedSubview(select)
        } else {
            picker.datePickerMode = field.kind == "date" ? .date : .time
            picker.preferredDatePickerStyle = .compact
            picker.calendar = Calendar(identifier: .gregorian)
            picker.timeZone = TimeZone(secondsFromGMT: 0)
            picker.accessibilityIdentifier = "native.field.\(field.key)"
            picker.accessibilityLabel = field.label
            picker.addTarget(self, action: #selector(dateChanged), for: .valueChanged)
            addArrangedSubview(picker)
            empty.font = .preferredFont(forTextStyle: .footnote)
            empty.adjustsFontForContentSizeCategory = true
            empty.textColor = .secondaryLabel
            empty.numberOfLines = 0
            empty.isHidden = true
            set.setTitle("Set \(field.label)", for: .normal)
            set.titleLabel?.font = .preferredFont(forTextStyle: .body)
            set.titleLabel?.adjustsFontForContentSizeCategory = true
            set.accessibilityIdentifier = "native.field.\(field.key).set"
            set.addTarget(self, action: #selector(dateStarted), for: .touchUpInside)
            set.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
            addArrangedSubview(set)
            clear.setTitle("Clear", for: .normal)
            clear.accessibilityLabel = "Clear \(field.label)"
            clear.titleLabel?.font = .preferredFont(forTextStyle: .body)
            clear.titleLabel?.adjustsFontForContentSizeCategory = true
            clear.accessibilityIdentifier = "native.field.\(field.key).clear"
            clear.addTarget(self, action: #selector(cleared), for: .touchUpInside)
            clear.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
            addArrangedSubview(clear)
        }
        update()
    }

    required init(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    var value: String {
        get { field.disabled == true ? field.value : storedValue }
        set { storedValue = field.disabled == true ? field.value : newValue; update() }
    }

    func configure(_ field: MobileField, enabled: Bool) {
        self.field = field
        setInteractionEnabled(enabled)
        if field.disabled == true { storedValue = field.value }
        update()
    }

    func applyChrome(_ chrome: MobileFormChrome) {
        currentChrome = chrome
        toggle.onTintColor = chrome.accentColor
        picker.tintColor = chrome.accentColor
        set.tintColor = chrome.accentColor
        clear.tintColor = chrome.accentColor
        empty.textColor = chrome.secondaryTextColor
        update()
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        let colorChanged = traitCollection.hasDifferentColorAppearance(comparedTo: previousTraitCollection)
        let sizeChanged = traitCollection.preferredContentSizeCategory != previousTraitCollection?.preferredContentSizeCategory
        guard colorChanged || sizeChanged else { return }
        if isGroupedRow && isPickerKind {
            let accessibility = traitCollection.preferredContentSizeCategory.isAccessibilityCategory
            rowContentStack.axis = accessibility ? .vertical : .horizontal
            rowContentStack.alignment = accessibility ? .fill : .center
            rowContentStack.spacing = accessibility ? 4 : 12
            rowValueLabel.textAlignment = accessibility ? .natural : .right
            rowValueLabel.numberOfLines = accessibility ? 0 : 1
        }
        if isPickerKind {
            update()
        }
    }

    func setInteractionEnabled(_ enabled: Bool) {
        self.enabled = enabled
        isUserInteractionEnabled = enabled
        update()
    }

    func makeComboboxPicker() -> MobileComboboxPickerController {
        MobileComboboxPickerController(
            field: field,
            selectedValue: storedValue,
            chrome: currentChrome
        ) { [weak self] selected in
            guard let self, self.enabled, self.field.disabled != true else { return }
            if selected != self.storedValue {
                self.value = selected
                self.changed?()
            }
        }
    }

    @objc private func openCombobox() {
        guard enabled, field.disabled != true, field.kind == "combobox" else { return }
        let pickerController = makeComboboxPicker()
        let nav = UINavigationController(rootViewController: pickerController)
        nav.overrideUserInterfaceStyle = currentChrome.interfaceStyle
        if let accent = currentChrome.accentColor {
            nav.view.tintColor = accent
        }
        nav.modalPresentationStyle = .pageSheet
        if let sheet = nav.sheetPresentationController {
            sheet.detents = [.medium(), .large()]
            sheet.prefersGrabberVisible = true
            sheet.prefersScrollingExpandsWhenScrolledToEdge = true
        }
        if let onPresent {
            onPresent(nav)
        } else {
            var responder: UIResponder? = next
            while let current = responder {
                if let vc = current as? UIViewController {
                    vc.present(nav, animated: true)
                    break
                }
                responder = current.next
            }
        }
    }

    private func update() {
        let loc = currentChrome.localization
        let available = enabled && field.disabled != true
        toggle.isEnabled = available
        select.isEnabled = available
        picker.isEnabled = available
        picker.locale = loc.resolvedLocale ?? .current
        clear.isEnabled = available
        set.isEnabled = available
        set.setTitle(loc.prefixed("set_prefix", fallbackPrefix: "Set", value: field.label), for: .normal)
        clear.setTitle(loc.text("clear", fallback: "Clear"), for: .normal)
        clear.accessibilityLabel = loc.prefixed("clear_prefix", fallbackPrefix: "Clear", value: field.label)
        toggle.isOn = storedValue == "true"
        if isPickerKind {
            let selected = field.options?.first { $0.value == storedValue }
            let isPlaceholder = selected == nil && storedValue.isEmpty
            let displayTitle = selected?.label ?? (storedValue.isEmpty ? field.placeholder ?? loc.text("choose", fallback: "Choose…") : storedValue)
            var config = UIButton.Configuration.plain()
            config.cornerStyle = .fixed
            if isGroupedRow {
                config.title = nil
                config.contentInsets = .zero
                config.background.cornerRadius = 0
                config.background.backgroundColor = .clear
                config.background.strokeWidth = 0
                config.background.strokeColor = nil
                rowTitleLabel.text = field.label
                rowTitleLabel.textColor = available ? currentChrome.textColor : .tertiaryLabel
                rowValueLabel.text = displayTitle
                rowValueLabel.textColor = available
                    ? (isPlaceholder ? currentChrome.placeholderColor : currentChrome.secondaryTextColor)
                    : .tertiaryLabel
                select.backgroundColor = .clear
                select.layer.borderWidth = 0
                select.layer.borderColor = nil
            } else {
                config.title = displayTitle
                config.titleAlignment = .leading
                config.titleLineBreakMode = .byWordWrapping
                config.contentInsets = NSDirectionalEdgeInsets(top: 10, leading: MobileFormChrome.horizontalInset, bottom: 10, trailing: 34)
                config.background.cornerRadius = MobileFormChrome.cornerRadius
                config.background.backgroundColor = currentChrome.surface
                config.background.strokeColor = currentChrome.border.resolvedColor(with: traitCollection)
                config.background.strokeWidth = MobileFormChrome.borderWidth
                config.baseForegroundColor = available
                    ? (isPlaceholder ? currentChrome.placeholderColor : currentChrome.textColor)
                    : .tertiaryLabel
                config.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { incoming in
                    var out = incoming
                    out.font = .preferredFont(forTextStyle: .body)
                    return out
                }
                select.backgroundColor = .clear
                select.layer.cornerRadius = MobileFormChrome.cornerRadius
                select.layer.cornerCurve = .continuous
                select.layer.borderWidth = 0
                select.layer.borderColor = nil
            }
            select.configuration = config
            select.titleLabel?.adjustsFontForContentSizeCategory = true
            select.titleLabel?.numberOfLines = 0
            selectChevron.tintColor = available ? currentChrome.secondaryTextColor : .tertiaryLabel

            if field.kind == "select" && (menuField != field || menuValue != storedValue || menuLocalization != loc) {
                var options = (field.options ?? []).map { option in
                    UIAction(title: option.label, attributes: option.disabled == true ? [.disabled] : [], state: option.value == storedValue ? .on : .off) { [weak self] _ in
                        guard let self, self.enabled, self.field.disabled != true, option.disabled != true else { return }
                        self.value = option.value
                        self.changed?()
                    }
                }
                if field.required != true && !(field.options ?? []).contains(where: { $0.value.isEmpty }) {
                    options.insert(UIAction(title: loc.text("none", fallback: "None"), state: storedValue.isEmpty ? .on : .off) { [weak self] _ in self?.cleared() }, at: 0)
                }
                select.menu = UIMenu(children: options)
                menuField = field
                menuValue = storedValue
                menuLocalization = loc
            } else if field.kind != "select" {
                select.menu = nil
                menuField = nil
                menuValue = nil
                menuLocalization = nil
            }
            let reqSuffix = loc.text("required_suffix", fallback: " (required)")
            select.accessibilityLabel = field.label + (field.required == true ? reqSuffix : "")
            select.accessibilityValue = selected?.label ?? storedValue
        }
        if let date = MobileFieldDate.parse(storedValue, kind: field.kind) { picker.setDate(date, animated: false) }
        let notSet = loc.text("not_set", fallback: "Not set")
        empty.text = storedValue.isEmpty ? notSet : storedValue
        picker.accessibilityValue = storedValue.isEmpty ? notSet : storedValue
        picker.isHidden = storedValue.isEmpty
        clear.isHidden = field.required == true || storedValue.isEmpty
        set.isHidden = !storedValue.isEmpty
    }

    @objc private func toggled() {
        guard enabled, field.disabled != true else { update(); return }
        storedValue = toggle.isOn ? "true" : "false"
        changed?()
    }

    @objc private func dateStarted() {
        picker.setDate(MobileFieldDate.start(), animated: false)
        dateChanged()
    }

    @objc private func dateChanged() {
        guard enabled, field.disabled != true else { update(); return }
        value = MobileFieldDate.formatter(field.kind).string(from: picker.date)
        changed?()
    }

    @objc private func cleared() {
        guard enabled, field.disabled != true, field.required != true else { return }
        value = ""
        changed?()
    }
}

final class MobileComboboxPickerController: UIViewController, UITableViewDataSource, UITableViewDelegate, UITextFieldDelegate {
    let field: MobileField
    let selectedValue: String
    let chrome: MobileFormChrome
    let onSelect: (String) -> Void

    let searchField = UISearchTextField()
    let tableView = UITableView(frame: .zero, style: .insetGrouped)
    let emptyLabel = UILabel()
    private(set) var filteredOptions: [MobileOption]

    init(field: MobileField, selectedValue: String, chrome: MobileFormChrome, onSelect: @escaping (String) -> Void) {
        self.field = field
        self.selectedValue = selectedValue
        self.chrome = chrome
        self.onSelect = onSelect
        self.filteredOptions = field.options ?? []
        super.init(nibName: nil, bundle: nil)
        title = field.label
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func viewDidLoad() {
        super.viewDidLoad()
        overrideUserInterfaceStyle = chrome.interfaceStyle
        if let accent = chrome.accentColor {
            view.tintColor = accent
        }
        let bg = chrome.canvas ?? .systemGroupedBackground
        view.backgroundColor = bg

        let loc = chrome.localization
        if let customDone = loc.strings?["done"], !customDone.isEmpty {
            navigationItem.rightBarButtonItem = UIBarButtonItem(
                title: customDone,
                style: .done,
                target: self,
                action: #selector(dismissSelf)
            )
        } else {
            navigationItem.rightBarButtonItem = UIBarButtonItem(
                barButtonSystemItem: .done,
                target: self,
                action: #selector(dismissSelf)
            )
        }
        if field.required != true && !selectedValue.isEmpty {
            let clearItem = UIBarButtonItem(
                title: loc.text("clear", fallback: "Clear"),
                style: .plain,
                target: self,
                action: #selector(clearTapped)
            )
            clearItem.accessibilityIdentifier = "native.combobox.clear"
            navigationItem.leftBarButtonItem = clearItem
        }

        let searchContainer = UIView()
        searchContainer.translatesAutoresizingMaskIntoConstraints = false
        searchField.placeholder = field.placeholder ?? loc.prefixed("search_prefix", fallbackPrefix: "Search", value: field.label, suffix: "…")
        searchField.accessibilityIdentifier = "native.combobox.search"
        searchField.accessibilityLabel = loc.prefixed("search_prefix", fallbackPrefix: "Search", value: field.label)
        searchField.clearButtonMode = .whileEditing
        searchField.returnKeyType = .search
        searchField.autocorrectionType = .no
        searchField.autocapitalizationType = .none
        searchField.keyboardAppearance = MobileFormChrome.resolvedKeyboardAppearance(chrome, traits: traitCollection)
        searchField.textColor = chrome.textColor
        searchField.tintColor = chrome.accentColor
        searchField.delegate = self
        searchField.addTarget(self, action: #selector(searchChanged), for: .editingChanged)
        searchField.translatesAutoresizingMaskIntoConstraints = false
        searchContainer.addSubview(searchField)

        tableView.dataSource = self
        tableView.delegate = self
        tableView.backgroundColor = bg
        tableView.separatorColor = chrome.divider
        tableView.keyboardDismissMode = .onDrag
        tableView.accessibilityIdentifier = "native.combobox.list"
        tableView.translatesAutoresizingMaskIntoConstraints = false

        emptyLabel.text = loc.text("no_matching_options", fallback: "No matching options")
        emptyLabel.font = .preferredFont(forTextStyle: .subheadline)
        emptyLabel.adjustsFontForContentSizeCategory = true
        emptyLabel.textColor = chrome.secondaryTextColor
        emptyLabel.textAlignment = .center
        emptyLabel.numberOfLines = 0
        emptyLabel.accessibilityIdentifier = "native.combobox.empty"
        emptyLabel.isHidden = !filteredOptions.isEmpty
        emptyLabel.translatesAutoresizingMaskIntoConstraints = false

        view.addSubview(searchContainer)
        view.addSubview(tableView)
        view.addSubview(emptyLabel)

        NSLayoutConstraint.activate([
            searchContainer.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
            searchContainer.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            searchContainer.trailingAnchor.constraint(equalTo: view.trailingAnchor),

            searchField.topAnchor.constraint(equalTo: searchContainer.topAnchor, constant: 8),
            searchField.bottomAnchor.constraint(equalTo: searchContainer.bottomAnchor, constant: -8),
            searchField.leadingAnchor.constraint(equalTo: searchContainer.leadingAnchor, constant: 16),
            searchField.trailingAnchor.constraint(equalTo: searchContainer.trailingAnchor, constant: -16),
            searchField.heightAnchor.constraint(greaterThanOrEqualToConstant: 40),

            tableView.topAnchor.constraint(equalTo: searchContainer.bottomAnchor),
            tableView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            tableView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            tableView.bottomAnchor.constraint(equalTo: view.bottomAnchor),

            emptyLabel.centerXAnchor.constraint(equalTo: tableView.centerXAnchor),
            emptyLabel.topAnchor.constraint(equalTo: tableView.topAnchor, constant: 48),
            emptyLabel.leadingAnchor.constraint(greaterThanOrEqualTo: view.leadingAnchor, constant: 24),
            emptyLabel.trailingAnchor.constraint(lessThanOrEqualTo: view.trailingAnchor, constant: -24),
        ])
    }

    func applyFilter(_ query: String) {
        if searchField.text != query {
            searchField.text = query
        }
        let wasEmpty = filteredOptions.isEmpty
        filteredOptions = MobileComboboxFilter.filter(options: field.options ?? [], query: query)
        emptyLabel.isHidden = !filteredOptions.isEmpty
        tableView.reloadData()
        if filteredOptions.isEmpty && !wasEmpty {
            UIAccessibility.post(notification: .announcement, argument: "No matching options")
        }
    }

    func selectOption(at index: Int) {
        guard index >= 0 && index < filteredOptions.count else { return }
        let option = filteredOptions[index]
        guard option.disabled != true else { return }
        UISelectionFeedbackGenerator().selectionChanged()
        let commit = { self.onSelect(option.value) }
        if presentingViewController != nil || navigationController?.presentingViewController != nil {
            dismiss(animated: true, completion: commit)
        } else {
            commit()
        }
    }

    func clearSelection() {
        guard field.required != true else { return }
        UISelectionFeedbackGenerator().selectionChanged()
        let commit = { self.onSelect("") }
        if presentingViewController != nil || navigationController?.presentingViewController != nil {
            dismiss(animated: true, completion: commit)
        } else {
            commit()
        }
    }

    @objc private func searchChanged() {
        applyFilter(searchField.text ?? "")
    }

    @objc private func clearTapped() {
        clearSelection()
    }

    @objc private func dismissSelf() {
        dismiss(animated: true)
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        textField.resignFirstResponder()
        return true
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        filteredOptions.count
    }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let option = filteredOptions[indexPath.row]
        let cell = UITableViewCell(style: .default, reuseIdentifier: nil)
        var content = cell.defaultContentConfiguration()
        content.text = option.label
        content.textProperties.font = .preferredFont(forTextStyle: .body)
        content.textProperties.numberOfLines = 0
        content.textProperties.color = option.disabled == true ? .tertiaryLabel : chrome.textColor
        cell.contentConfiguration = content

        var bg = UIBackgroundConfiguration.listGroupedCell()
        bg.backgroundColor = chrome.surface
        cell.backgroundConfiguration = bg

        let isSelected = option.value == selectedValue
        if isSelected {
            let check = UIImageView(
                image: UIImage(
                    systemName: "checkmark",
                    withConfiguration: UIImage.SymbolConfiguration(pointSize: 15, weight: .semibold)
                )
            )
            check.tintColor = chrome.accentColor ?? view.tintColor
            cell.accessoryView = check
            cell.accessibilityTraits.insert(.selected)
        } else {
            cell.accessoryView = nil
            cell.accessibilityTraits.remove(.selected)
        }
        if option.disabled == true {
            cell.accessibilityTraits.insert(.notEnabled)
        } else {
            cell.accessibilityTraits.remove(.notEnabled)
        }
        cell.selectionStyle = option.disabled == true ? .none : .default
        cell.isUserInteractionEnabled = option.disabled != true
        cell.accessibilityIdentifier = "native.combobox.option.\(option.value)"
        return cell
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        selectOption(at: indexPath.row)
    }
}

final class MobileRowActionsController: UITableViewController {
    let row: MobileRow
    let moves: [MobileListReorderMove]
    var invoke: ((String) -> Void)?
    var invokeMove: ((MobileListReorderMove) -> Void)?

    init(row: MobileRow, moves: [MobileListReorderMove] = []) {
        self.row = row
        self.moves = moves
        super.init(style: .insetGrouped)
        title = "Actions for \(row.title)"
        preferredContentSize = CGSize(width: 340, height: min(500, CGFloat((row.actions.count + moves.count) * 60 + 60)))
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func viewDidLoad() {
        super.viewDidLoad()
        navigationItem.rightBarButtonItem = UIBarButtonItem(systemItem: .close, primaryAction: UIAction { [weak self] _ in self?.dismiss(animated: true) })
    }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        row.actions.count + moves.count
    }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let cell = UITableViewCell(style: .default, reuseIdentifier: nil)
        var content = cell.defaultContentConfiguration()
        content.textProperties.font = .preferredFont(forTextStyle: .body)
        content.textProperties.numberOfLines = 0
        if indexPath.row < row.actions.count {
            let action = row.actions[indexPath.row]
            content.text = action.label
            content.textProperties.color = action.role == "destructive" ? .systemRed : .label
            cell.accessibilityIdentifier = "native.row-action.\(row.id).\(action.id)"
        } else {
            let move = moves[indexPath.row - row.actions.count]
            content.text = move.label
            content.image = UIImage(systemName: move.direction == .up ? "arrow.up" : "arrow.down")
            content.textProperties.color = .label
            cell.accessibilityIdentifier = "native.reorder.\(move.direction.rawValue).\(row.id)"
        }
        cell.contentConfiguration = content
        cell.accessibilityTraits.insert(.button)
        return cell
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        if indexPath.row < row.actions.count {
            let action = row.actions[indexPath.row]
            dismiss(animated: true) { self.invoke?(action.id) }
            return
        }
        let move = moves[indexPath.row - row.actions.count]
        dismiss(animated: true) { self.invokeMove?(move) }
    }
}
