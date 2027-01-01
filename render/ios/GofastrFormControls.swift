import UIKit

struct MobileFormChrome {
    static let cornerRadius: CGFloat = 12
    static let borderWidth: CGFloat = 0.75
    static let focusBorderWidth: CGFloat = 1.5
    static let horizontalInset: CGFloat = 12

    let canvas: UIColor?
    let surface: UIColor
    let border: UIColor
    let divider: UIColor
    let textColor: UIColor
    let placeholderColor: UIColor
    let secondaryTextColor: UIColor
    let accentColor: UIColor?
    let interfaceStyle: UIUserInterfaceStyle
    let keyboardAppearance: UIKeyboardAppearance
    let localization: MobileScreenLocalization

    private static let themedContainers = NSHashTable<UIViewController>.weakObjects()
    private static let themedWindows = NSMapTable<UIWindow, NSNumber>.weakToStrongObjects()

    /// Alerts, menus and sheets take their light or dark look from the window.
    /// A screen without a look gives the window back the one it had.
    static func applyWindowInterfaceStyle(_ style: UIUserInterfaceStyle, to window: UIWindow) {
        if style != .unspecified {
            if themedWindows.object(forKey: window) == nil {
                themedWindows.setObject(NSNumber(value: window.overrideUserInterfaceStyle.rawValue), forKey: window)
            }
            window.overrideUserInterfaceStyle = style
        } else if let own = themedWindows.object(forKey: window) {
            window.overrideUserInterfaceStyle = UIUserInterfaceStyle(rawValue: own.intValue) ?? .unspecified
            themedWindows.removeObject(forKey: window)
        }
    }

    static func applyContainerInterfaceStyle(_ style: UIUserInterfaceStyle, to container: UIViewController?) {
        guard let container else { return }
        if style != .unspecified {
            container.overrideUserInterfaceStyle = style
            themedContainers.add(container)
        } else if themedContainers.contains(container) {
            container.overrideUserInterfaceStyle = .unspecified
            themedContainers.remove(container)
        }
    }

    init(theme: MobileScreenTheme?, localization: MobileScreenLocalization? = nil) {
        self.localization = localization ?? MobileScreenLocalization()
        accentColor = theme?.accentHex.flatMap { $0.isEmpty ? nil : MobileViewTreeHost.color(hex: $0) }
        textColor = .label
        placeholderColor = .placeholderText
        secondaryTextColor = .secondaryLabel
        let explicitAppearance = theme?.appearance ?? ""
        if let hex = theme?.background?.solidHex, !hex.isEmpty {
            let canvasColor = MobileViewTreeHost.color(hex: hex)
            canvas = canvasColor
            let dark = Self.isDarkColor(canvasColor, appearance: explicitAppearance.isEmpty ? nil : explicitAppearance)
            if explicitAppearance == "dark" || (explicitAppearance.isEmpty && dark) {
                interfaceStyle = .dark
                keyboardAppearance = .dark
            } else if explicitAppearance == "light" || (explicitAppearance.isEmpty && !dark) {
                interfaceStyle = .light
                keyboardAppearance = .light
            } else {
                interfaceStyle = .unspecified
                keyboardAppearance = .default
            }
            surface = Self.adjustBrightness(canvasColor, delta: dark ? 0.08 : -0.03)
            border = Self.adjustBrightness(canvasColor, delta: dark ? 0.16 : -0.18)
            divider = Self.adjustBrightness(canvasColor, delta: dark ? 0.13 : -0.13)
        } else {
            canvas = nil
            switch explicitAppearance {
            case "dark":
                interfaceStyle = .dark
                keyboardAppearance = .dark
            case "light":
                interfaceStyle = .light
                keyboardAppearance = .light
            default:
                interfaceStyle = .unspecified
                keyboardAppearance = .default
            }
            surface = .secondarySystemBackground
            border = .separator
            divider = .separator
        }
    }

    static func isDarkColor(_ color: UIColor, appearance: String?) -> Bool {
        if appearance == "dark" { return true }
        if appearance == "light" { return false }
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 1
        if color.getRed(&r, green: &g, blue: &b, alpha: &a) {
            return (0.2126 * r + 0.7152 * g + 0.0722 * b) < 0.5
        }
        return false
    }

    static func adjustBrightness(_ color: UIColor, delta: CGFloat) -> UIColor {
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 1
        guard color.getRed(&r, green: &g, blue: &b, alpha: &a) else { return color }
        if delta >= 0 {
            let t = min(1, delta)
            return UIColor(red: r + (1 - r) * t, green: g + (1 - g) * t, blue: b + (1 - b) * t, alpha: a)
        } else {
            let factor = max(0, 1 + delta)
            return UIColor(red: r * factor, green: g * factor, blue: b * factor, alpha: a)
        }
    }

    static func resolvedKeyboardAppearance(_ chrome: MobileFormChrome, traits: UITraitCollection) -> UIKeyboardAppearance {
        if chrome.keyboardAppearance != .default { return chrome.keyboardAppearance }
        switch traits.userInterfaceStyle {
        case .dark: return .dark
        case .light: return .light
        default: return .default
        }
    }

    static func setPlaceholder(_ textField: UITextField, text: String?, color: UIColor) {
        if let text, !text.isEmpty {
            textField.attributedPlaceholder = NSAttributedString(string: text, attributes: [.foregroundColor: color])
        } else {
            textField.attributedPlaceholder = nil
            textField.placeholder = nil
        }
    }

    static func applyFocusBorder(
        to view: UIView,
        focused: Bool,
        chrome: MobileFormChrome,
        documentField: Bool,
        traits: UITraitCollection
    ) {
        guard !documentField else { return }
        let color = focused ? (chrome.accentColor ?? view.tintColor ?? .tintColor) : chrome.border
        view.layer.borderWidth = focused ? focusBorderWidth : borderWidth
        view.layer.borderColor = color.resolvedColor(with: traits).cgColor
    }

    static func applyToTextField(
        _ textField: UITextField,
        placeholder: String?,
        chrome: MobileFormChrome,
        documentField: Bool,
        traits: UITraitCollection,
        preserveRightView: Bool = false
    ) {
        textField.textColor = chrome.textColor
        textField.tintColor = chrome.accentColor
        textField.keyboardAppearance = resolvedKeyboardAppearance(chrome, traits: traits)
        setPlaceholder(textField, text: placeholder, color: chrome.placeholderColor)
        if documentField {
            textField.borderStyle = .none
            textField.backgroundColor = .clear
            textField.layer.cornerRadius = 0
            textField.layer.borderWidth = 0
            textField.layer.borderColor = nil
            textField.leftView = nil
            textField.leftViewMode = .never
            if !preserveRightView {
                textField.rightView = nil
                textField.rightViewMode = .never
            }
            return
        }
        textField.borderStyle = .none
        textField.backgroundColor = chrome.surface
        textField.layer.cornerRadius = cornerRadius
        textField.layer.cornerCurve = .continuous
        applyFocusBorder(to: textField, focused: textField.isFirstResponder, chrome: chrome, documentField: false, traits: traits)
        if textField.leftView == nil {
            let spacer = UIView(frame: CGRect(x: 0, y: 0, width: horizontalInset, height: 1))
            spacer.isUserInteractionEnabled = false
            textField.leftView = spacer
        }
        textField.leftViewMode = .always
        if !preserveRightView {
            if textField.rightView == nil {
                let spacer = UIView(frame: CGRect(x: 0, y: 0, width: horizontalInset, height: 1))
                spacer.isUserInteractionEnabled = false
                textField.rightView = spacer
            }
            textField.rightViewMode = .always
        }
    }
}

final class MobileMultilineTextView: UITextView {
    let placeholderLabel = UILabel()
    private var topConstraint: NSLayoutConstraint?
    private var leadingConstraint: NSLayoutConstraint?
    private var widthConstraint: NSLayoutConstraint?
    private var currentChrome = MobileFormChrome(theme: nil)
    private var isDocumentField = false
    private var textChangeObserver: NSObjectProtocol?
    private var beginEditingObserver: NSObjectProtocol?
    private var endEditingObserver: NSObjectProtocol?

    var placeholder: String? {
        didSet {
            placeholderLabel.text = placeholder
            updatePlaceholderVisibility()
        }
    }

    override var text: String! {
        didSet { updatePlaceholderVisibility() }
    }

    override var attributedText: NSAttributedString! {
        didSet { updatePlaceholderVisibility() }
    }

    override var font: UIFont? {
        didSet { placeholderLabel.font = font }
    }

    init(placeholder: String? = nil, documentField: Bool = false) {
        self.isDocumentField = documentField
        super.init(frame: .zero, textContainer: nil)
        placeholderLabel.textColor = .placeholderText
        placeholderLabel.font = font ?? .preferredFont(forTextStyle: .body)
        placeholderLabel.adjustsFontForContentSizeCategory = true
        placeholderLabel.numberOfLines = 0
        placeholderLabel.isUserInteractionEnabled = false
        placeholderLabel.isAccessibilityElement = false
        placeholderLabel.translatesAutoresizingMaskIntoConstraints = false
        addSubview(placeholderLabel)
        let top = placeholderLabel.topAnchor.constraint(equalTo: frameLayoutGuide.topAnchor)
        let leading = placeholderLabel.leadingAnchor.constraint(equalTo: frameLayoutGuide.leadingAnchor)
        let width = placeholderLabel.widthAnchor.constraint(lessThanOrEqualTo: frameLayoutGuide.widthAnchor)
        topConstraint = top
        leadingConstraint = leading
        widthConstraint = width
        NSLayoutConstraint.activate([top, leading, width])
        textChangeObserver = NotificationCenter.default.addObserver(
            forName: UITextView.textDidChangeNotification,
            object: self,
            queue: nil
        ) { [weak self] _ in
            self?.updatePlaceholderVisibility()
        }
        beginEditingObserver = NotificationCenter.default.addObserver(
            forName: UITextView.textDidBeginEditingNotification,
            object: self,
            queue: nil
        ) { [weak self] _ in
            guard let self else { return }
            MobileFormChrome.applyFocusBorder(to: self, focused: true, chrome: self.currentChrome, documentField: self.isDocumentField, traits: self.traitCollection)
        }
        endEditingObserver = NotificationCenter.default.addObserver(
            forName: UITextView.textDidEndEditingNotification,
            object: self,
            queue: nil
        ) { [weak self] _ in
            guard let self else { return }
            MobileFormChrome.applyFocusBorder(to: self, focused: false, chrome: self.currentChrome, documentField: self.isDocumentField, traits: self.traitCollection)
        }
        self.placeholder = placeholder
        applyChrome(currentChrome, documentField: documentField)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    deinit {
        if let observer = textChangeObserver {
            NotificationCenter.default.removeObserver(observer)
        }
        if let observer = beginEditingObserver {
            NotificationCenter.default.removeObserver(observer)
        }
        if let observer = endEditingObserver {
            NotificationCenter.default.removeObserver(observer)
        }
    }

    func applyChrome(_ chrome: MobileFormChrome, documentField: Bool) {
        currentChrome = chrome
        isDocumentField = documentField
        textColor = chrome.textColor
        tintColor = chrome.accentColor
        keyboardAppearance = MobileFormChrome.resolvedKeyboardAppearance(chrome, traits: traitCollection)
        placeholderLabel.textColor = chrome.placeholderColor
        placeholderLabel.font = font ?? .preferredFont(forTextStyle: .body)
        textContainer.lineFragmentPadding = 0
        if documentField {
            backgroundColor = .clear
            layer.cornerRadius = 0
            layer.borderWidth = 0
            layer.borderColor = nil
            textContainerInset = .zero
            topConstraint?.constant = 0
            leadingConstraint?.constant = 0
            widthConstraint?.constant = 0
        } else {
            backgroundColor = chrome.surface
            layer.cornerRadius = MobileFormChrome.cornerRadius
            layer.cornerCurve = .continuous
            MobileFormChrome.applyFocusBorder(to: self, focused: isFirstResponder, chrome: chrome, documentField: false, traits: traitCollection)
            textContainerInset = UIEdgeInsets(top: 11, left: 11, bottom: 11, right: 11)
            topConstraint?.constant = 11
            leadingConstraint?.constant = 11
            widthConstraint?.constant = -22
        }
        updatePlaceholderVisibility()
    }

    func updatePlaceholderVisibility() {
        let currentPlaceholder = placeholder ?? ""
        let isEmpty = (text ?? "").isEmpty
        let hasPlaceholder = !currentPlaceholder.isEmpty
        placeholderLabel.isHidden = !hasPlaceholder || !isEmpty
        accessibilityHint = (isEmpty && hasPlaceholder) ? currentPlaceholder : nil
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        guard traitCollection.hasDifferentColorAppearance(comparedTo: previousTraitCollection) else { return }
        if !isDocumentField {
            MobileFormChrome.applyFocusBorder(to: self, focused: isFirstResponder, chrome: currentChrome, documentField: false, traits: traitCollection)
        }
        keyboardAppearance = MobileFormChrome.resolvedKeyboardAppearance(currentChrome, traits: traitCollection)
    }
}

final class MobileNumberTextField: UITextField {
    private(set) var field: MobileField
    private var currentChrome = MobileFormChrome(theme: nil)
    private var isDocumentField: Bool

    var isReadOnly: Bool { field.readOnly == true }

    func wireValue(locale: Locale = .current) -> String {
        MobileNumberRange.wireValue(text ?? "", locale: locale)
    }

    init(_ field: MobileField, documentTitle: Bool = false) {
        self.field = field
        self.isDocumentField = documentTitle
        super.init(frame: .zero)
        text = field.value
        placeholder = field.placeholder
        font = .preferredFont(forTextStyle: field.style == "title" ? .title1 : .body)
        if documentTitle && field.style == "title" {
            let base = UIFont.preferredFont(forTextStyle: .title1).fontDescriptor
            font = UIFont(descriptor: base.withSymbolicTraits(.traitBold) ?? base, size: 0)
        }
        adjustsFontForContentSizeCategory = true
        autocorrectionType = .no
        autocapitalizationType = .none
        spellCheckingType = .no
        smartQuotesType = .no
        smartDashesType = .no
        smartInsertDeleteType = .no
        returnKeyType = .next
        setContentHuggingPriority(.required, for: .vertical)
        addTarget(self, action: #selector(focusBorderChanged), for: [.editingDidBegin, .editingDidEnd])
        applyConfiguration(enabled: true)
        applyChrome(currentChrome, documentField: documentTitle)
    }

    @objc private func focusBorderChanged() {
        MobileFormChrome.applyFocusBorder(to: self, focused: isFirstResponder, chrome: currentChrome, documentField: isDocumentField, traits: traitCollection)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(_ field: MobileField, enabled: Bool) {
        self.field = field
        applyConfiguration(enabled: enabled)
        MobileFormChrome.setPlaceholder(self, text: field.placeholder, color: currentChrome.placeholderColor)
    }

    func applyChrome(_ chrome: MobileFormChrome, documentField: Bool) {
        currentChrome = chrome
        isDocumentField = documentField
        MobileFormChrome.applyToTextField(
            self,
            placeholder: field.placeholder,
            chrome: chrome,
            documentField: documentField,
            traits: traitCollection
        )
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        guard traitCollection.hasDifferentColorAppearance(comparedTo: previousTraitCollection) else { return }
        applyChrome(currentChrome, documentField: isDocumentField)
    }

    private func applyConfiguration(enabled: Bool) {
        switch field.number?.keyboardStyle ?? .numbersAndPunctuation {
        case .decimalPad: keyboardType = .decimalPad
        case .numberPad: keyboardType = .numberPad
        case .numbersAndPunctuation: keyboardType = .numbersAndPunctuation
        }
        isEnabled = field.disabled != true && enabled
        if field.disabled == true || field.readOnly == true {
            if text != field.value { text = field.value }
        }
    }

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        if isReadOnly {
            if action == #selector(UIResponderStandardEditActions.paste(_:)) ||
               action == #selector(UIResponderStandardEditActions.cut(_:)) ||
               action == #selector(UIResponderStandardEditActions.delete(_:)) {
                return false
            }
        }
        return super.canPerformAction(action, withSender: sender)
    }
}

final class MobileSecureInputField: UITextField {
    var isReadOnly = false

    override init(frame: CGRect) {
        super.init(frame: frame)
        isSecureTextEntry = true
        autocorrectionType = .no
        autocapitalizationType = .none
        spellCheckingType = .no
        smartQuotesType = .no
        smartDashesType = .no
        smartInsertDeleteType = .no
        textContentType = nil
        returnKeyType = .next
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    // Never expose the secret value through accessibility properties even when visually revealed.
    override var accessibilityValue: String? {
        get { nil }
        set {}
    }

    override var accessibilityHint: String? {
        get { nil }
        set {}
    }

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        if action == #selector(UIResponderStandardEditActions.copy(_:)) ||
           action == #selector(UIResponderStandardEditActions.cut(_:)) {
            return false
        }
        if isReadOnly &&
           (action == #selector(UIResponderStandardEditActions.paste(_:)) ||
            action == #selector(UIResponderStandardEditActions.delete(_:))) {
            return false
        }
        return super.canPerformAction(action, withSender: sender)
    }
}

final class MobileSecureTextControl: UIStackView {
    private(set) var field: MobileField
    let inputField = MobileSecureInputField()
    let toggleButton = UIButton(type: .system)
    private var currentChrome = MobileFormChrome(theme: nil)
    private var enabled = true
    private var masked = true
    private var suppressEditingChanged = false
    var changed: ((String) -> Void)?
    var maskChanged: ((Bool) -> Void)?

    init(_ field: MobileField) {
        self.field = field
        super.init(frame: .zero)
        axis = .horizontal
        alignment = .center
        spacing = 8
        inputField.placeholder = field.placeholder
        inputField.font = .preferredFont(forTextStyle: field.style == "title" ? .title1 : .body)
        inputField.adjustsFontForContentSizeCategory = true
        inputField.accessibilityIdentifier = "native.field.\(field.key)"
        let suffix = currentChrome.localization.text("required_suffix", fallback: " (required)")
        inputField.accessibilityLabel = field.label + (field.required == true ? suffix : "")
        inputField.setContentHuggingPriority(.defaultLow, for: .horizontal)
        inputField.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        inputField.addTarget(self, action: #selector(editingChanged), for: .editingChanged)
        inputField.addTarget(self, action: #selector(focusBorderChanged), for: [.editingDidBegin, .editingDidEnd])
        inputField.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        addArrangedSubview(inputField)

        toggleButton.accessibilityIdentifier = "native.field.\(field.key).toggle"
        toggleButton.setContentHuggingPriority(.required, for: .horizontal)
        toggleButton.setContentCompressionResistancePriority(.required, for: .horizontal)
        toggleButton.widthAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        toggleButton.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        toggleButton.addTarget(self, action: #selector(toggleMask), for: .touchUpInside)
        addArrangedSubview(toggleButton)

        applyConfiguration()
        applyChrome(currentChrome)
    }

    required init(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    deinit {
        inputField.text = ""
        inputField.isSecureTextEntry = true
    }

    var secretText: String {
        guard field.disabled != true, field.readOnly != true else { return "" }
        return inputField.text ?? ""
    }

    var isMasked: Bool { masked }

    var isReadOnly: Bool { field.readOnly == true }

    func owns(_ textField: UITextField) -> Bool { inputField === textField }

    func setDelegate(_ delegate: UITextFieldDelegate?) { inputField.delegate = delegate }

    override var canBecomeFirstResponder: Bool { inputField.canBecomeFirstResponder }

    @discardableResult
    override func becomeFirstResponder() -> Bool { inputField.becomeFirstResponder() }

    func configure(_ field: MobileField, enabled: Bool) {
        self.field = field
        self.enabled = enabled
        applyConfiguration()
        MobileFormChrome.setPlaceholder(inputField, text: field.placeholder, color: currentChrome.placeholderColor)
    }

    func applyChrome(_ chrome: MobileFormChrome) {
        currentChrome = chrome
        MobileFormChrome.applyToTextField(
            inputField,
            placeholder: field.placeholder,
            chrome: chrome,
            documentField: false,
            traits: traitCollection
        )
        if let accent = chrome.accentColor {
            toggleButton.tintColor = accent
        } else {
            toggleButton.tintColor = nil
        }
        applyConfiguration()
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        guard traitCollection.hasDifferentColorAppearance(comparedTo: previousTraitCollection) else { return }
        applyChrome(currentChrome)
    }

    func remask() {
        setMasked(true, notify: true)
    }

    func clearSecret() {
        suppressEditingChanged = true
        inputField.text = ""
        suppressEditingChanged = false
        setMasked(true, notify: true)
    }

    @objc private func toggleMask() {
        guard enabled, field.disabled != true, field.readOnly != true else {
            setMasked(true, notify: false)
            return
        }
        setMasked(!masked, notify: true)
    }

    @objc private func editingChanged() {
        guard !suppressEditingChanged else { return }
        guard field.disabled != true, field.readOnly != true else {
            clearSecret()
            return
        }
        changed?(inputField.text ?? "")
    }

    @objc private func focusBorderChanged() {
        MobileFormChrome.applyFocusBorder(to: inputField, focused: inputField.isFirstResponder, chrome: currentChrome, documentField: false, traits: traitCollection)
    }

    private func setMasked(_ shouldMask: Bool, notify: Bool) {
        let effective = (enabled && field.disabled != true && field.readOnly != true) ? shouldMask : true
        if masked != effective || inputField.isSecureTextEntry != effective {
            let wasFirstResponder = inputField.isFirstResponder
            let currentText = inputField.text ?? ""
            let selection = inputField.selectedTextRange
            let startOffset = selection.map { inputField.offset(from: inputField.beginningOfDocument, to: $0.start) }
            let endOffset = selection.map { inputField.offset(from: inputField.beginningOfDocument, to: $0.end) }
            suppressEditingChanged = true
            inputField.isSecureTextEntry = effective
            if wasFirstResponder {
                inputField.text = ""
                inputField.insertText(currentText)
            } else {
                inputField.text = currentText
            }
            if let startOffset, let endOffset,
               let start = inputField.position(from: inputField.beginningOfDocument, offset: startOffset),
               let end = inputField.position(from: inputField.beginningOfDocument, offset: endOffset) {
                inputField.selectedTextRange = inputField.textRange(from: start, to: end)
            }
            suppressEditingChanged = false
            masked = effective
            if notify { maskChanged?(effective) }
        }
        updateToggleButton()
    }

    private func applyConfiguration() {
        let locked = field.disabled == true || field.readOnly == true
        inputField.isReadOnly = field.readOnly == true
        inputField.isEnabled = field.disabled != true && enabled
        let suffix = currentChrome.localization.text("required_suffix", fallback: " (required)")
        inputField.accessibilityLabel = field.label + (field.required == true ? suffix : "")
        if locked {
            suppressEditingChanged = true
            inputField.text = ""
            suppressEditingChanged = false
            masked = true
            inputField.isSecureTextEntry = true
        }
        toggleButton.isHidden = locked
        toggleButton.isEnabled = !locked && enabled
        updateToggleButton()
    }

    private func updateToggleButton() {
        let symbolName = masked ? "eye" : "eye.slash"
        let image = UIImage(systemName: symbolName)
        toggleButton.setImage(image, for: .normal)
        let showTitle = currentChrome.localization.text("show", fallback: "Show")
        let hideTitle = currentChrome.localization.text("hide", fallback: "Hide")
        toggleButton.setTitle(image == nil ? (masked ? showTitle : hideTitle) : nil, for: .normal)
        toggleButton.accessibilityLabel = masked ? "\(showTitle) \(field.label)" : "\(hideTitle) \(field.label)"
        toggleButton.accessibilityValue = nil
        toggleButton.accessibilityHint = nil
    }
}

final class MobileSteppedSlider: UISlider {
    var onAccessibilityIncrement: (() -> Void)?
    var onAccessibilityDecrement: (() -> Void)?

    override func accessibilityIncrement() {
        guard isEnabled else { return }
        onAccessibilityIncrement?()
    }

    override func accessibilityDecrement() {
        guard isEnabled else { return }
        onAccessibilityDecrement?()
    }
}

final class MobileSliderControl: UIStackView {
    private(set) var field: MobileField
    private var range: MobileSliderRange
    private var currentInt: Int
    private var enabled = true
    let slider = MobileSteppedSlider()
    let readout = UILabel()
    var changed: (() -> Void)?

    init(_ field: MobileField) {
        self.field = field
        let initialRange = field.slider ?? MobileSliderRange(min: 0, max: 1, step: 1)
        range = initialRange
        currentInt = initialRange.parse(field.value)
        super.init(frame: .zero)
        axis = traitCollection.preferredContentSizeCategory.isAccessibilityCategory ? .vertical : .horizontal
        alignment = axis == .vertical ? .fill : .center
        spacing = 12

        slider.isContinuous = true
        slider.accessibilityIdentifier = "native.field.\(field.key)"
        slider.accessibilityLabel = field.label
        slider.addTarget(self, action: #selector(sliderChanged), for: .valueChanged)
        slider.onAccessibilityIncrement = { [weak self] in self?.step(by: 1) }
        slider.onAccessibilityDecrement = { [weak self] in self?.step(by: -1) }
        slider.setContentHuggingPriority(.defaultLow, for: .horizontal)
        slider.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        addArrangedSubview(slider)

        readout.font = .preferredFont(forTextStyle: .body)
        readout.adjustsFontForContentSizeCategory = true
        readout.textColor = .secondaryLabel
        readout.textAlignment = .right
        readout.numberOfLines = 1
        readout.isAccessibilityElement = false
        readout.accessibilityIdentifier = "native.field.\(field.key).value"
        readout.setContentHuggingPriority(.required, for: .horizontal)
        readout.setContentCompressionResistancePriority(.required, for: .horizontal)
        addArrangedSubview(readout)

        syncUI()
    }

    required init(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    var value: String {
        get {
            if field.disabled == true { return field.value }
            return range.format(currentInt)
        }
        set {
            currentInt = field.disabled == true ? range.parse(field.value) : range.parse(newValue, fallback: currentInt)
            syncUI()
        }
    }

    func configure(_ field: MobileField, enabled: Bool) {
        self.field = field
        self.enabled = enabled
        if let updatedRange = field.slider { range = updatedRange }
        currentInt = field.disabled == true ? range.parse(field.value) : range.snap(Double(currentInt))
        syncUI()
    }

    func applyChrome(_ chrome: MobileFormChrome) {
        if let accent = chrome.accentColor {
            slider.minimumTrackTintColor = accent
            slider.tintColor = accent
        } else {
            slider.minimumTrackTintColor = nil
            slider.tintColor = nil
        }
        syncUI()
    }

    func step(by direction: Int) {
        guard isUserInteractionEnabled, enabled, field.disabled != true else {
            syncUI()
            return
        }
        let next = direction > 0 ? range.incremented(from: currentInt) : range.decremented(from: currentInt)
        guard next != currentInt else {
            syncUI()
            return
        }
        currentInt = next
        syncUI()
        changed?()
    }

    @objc private func sliderChanged() {
        guard isUserInteractionEnabled, enabled, field.disabled != true else {
            syncUI()
            return
        }
        let snapped = range.snap(Double(slider.value))
        let previous = currentInt
        currentInt = snapped
        syncUI()
        if snapped != previous { changed?() }
    }

    private func syncUI() {
        let available = enabled && field.disabled != true
        let formatted = field.disabled == true ? field.value : range.format(currentInt)
        slider.minimumValue = Float(range.minInt)
        slider.maximumValue = Float(range.maxInt)
        slider.value = Float(currentInt)
        slider.isEnabled = available
        slider.accessibilityLabel = field.label
        slider.accessibilityValue = formatted
        readout.text = formatted
        readout.textColor = available ? .secondaryLabel : .tertiaryLabel
    }
}

final class MobileProgressView: UIStackView {
    private var model: MobileProgress?
    private let headerRow = UIStackView()
    private let titleLabel = UILabel()
    private let detailLabel = UILabel()
    private let progressBar = UIProgressView(progressViewStyle: .default)

    override init(frame: CGRect) {
        super.init(frame: frame)
        axis = .vertical
        spacing = 8
        isHidden = true
        isAccessibilityElement = true
        accessibilityIdentifier = "native.progress"
        accessibilityTraits = [.staticText, .updatesFrequently]

        headerRow.axis = traitCollection.preferredContentSizeCategory.isAccessibilityCategory ? .vertical : .horizontal
        headerRow.alignment = headerRow.axis == .vertical ? .leading : .firstBaseline
        headerRow.spacing = 8

        titleLabel.font = .preferredFont(forTextStyle: .subheadline)
        titleLabel.adjustsFontForContentSizeCategory = true
        titleLabel.textColor = .label
        titleLabel.numberOfLines = 0
        titleLabel.isAccessibilityElement = false
        titleLabel.setContentHuggingPriority(.defaultLow, for: .horizontal)

        detailLabel.font = .preferredFont(forTextStyle: .footnote)
        detailLabel.adjustsFontForContentSizeCategory = true
        detailLabel.textColor = .secondaryLabel
        detailLabel.numberOfLines = 0
        detailLabel.isAccessibilityElement = false
        detailLabel.setContentHuggingPriority(.required, for: .horizontal)
        detailLabel.setContentCompressionResistancePriority(.required, for: .horizontal)

        headerRow.addArrangedSubview(titleLabel)
        headerRow.addArrangedSubview(detailLabel)
        addArrangedSubview(headerRow)

        progressBar.isAccessibilityElement = false
        addArrangedSubview(progressBar)
    }

    required init(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    var currentProgress: MobileProgress? { model }

    func update(_ progress: MobileProgress?, animated: Bool = false) {
        model = progress
        guard let progress else {
            isHidden = true
            accessibilityLabel = nil
            accessibilityValue = nil
            return
        }
        isHidden = false
        titleLabel.text = progress.label
        detailLabel.text = progress.detailText
        accessibilityLabel = progress.label
        accessibilityValue = progress.accessibilityValueText
        progressBar.setProgress(progress.clampedFraction, animated: animated)
    }
}

final class MobileInsetErrorLabel: UILabel {
    var textInsets = UIEdgeInsets(top: 0, left: 16, bottom: 8, right: 16)

    override func drawText(in rect: CGRect) {
        super.drawText(in: rect.inset(by: textInsets))
    }

    override func textRect(forBounds bounds: CGRect, limitedToNumberOfLines numberOfLines: Int) -> CGRect {
        let inset = bounds.inset(by: textInsets)
        let rect = super.textRect(forBounds: inset, limitedToNumberOfLines: numberOfLines)
        return CGRect(
            x: rect.origin.x - textInsets.left,
            y: rect.origin.y - textInsets.top,
            width: rect.width + textInsets.left + textInsets.right,
            height: rect.height + textInsets.top + textInsets.bottom
        )
    }
}

final class MobileGroupedCardView: UIView {
    let stack = UIStackView()
    private var dividers: [UIView] = []
    private var currentChrome = MobileFormChrome(theme: nil)

    override init(frame: CGRect) {
        super.init(frame: frame)
        clipsToBounds = true
        layer.cornerRadius = MobileFormChrome.cornerRadius
        layer.cornerCurve = .continuous
        layer.borderWidth = MobileFormChrome.borderWidth
        stack.axis = .vertical
        stack.spacing = 0
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: topAnchor),
            stack.bottomAnchor.constraint(equalTo: bottomAnchor),
            stack.leadingAnchor.constraint(equalTo: leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: trailingAnchor),
        ])
        applyChrome(currentChrome)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func addRow(_ row: UIView, errorLabel: UILabel? = nil) {
        if !stack.arrangedSubviews.isEmpty {
            let holder = UIView()
            holder.isUserInteractionEnabled = false
            holder.isAccessibilityElement = false
            let line = UIView()
            line.backgroundColor = currentChrome.divider
            line.translatesAutoresizingMaskIntoConstraints = false
            holder.addSubview(line)
            NSLayoutConstraint.activate([
                line.heightAnchor.constraint(equalToConstant: 0.5),
                line.topAnchor.constraint(equalTo: holder.topAnchor),
                line.bottomAnchor.constraint(equalTo: holder.bottomAnchor),
                line.leadingAnchor.constraint(equalTo: holder.leadingAnchor, constant: 16),
                line.trailingAnchor.constraint(equalTo: holder.trailingAnchor),
            ])
            dividers.append(line)
            stack.addArrangedSubview(holder)
        }
        stack.addArrangedSubview(row)
        if let errorLabel {
            stack.addArrangedSubview(errorLabel)
        }
    }

    func applyChrome(_ chrome: MobileFormChrome) {
        currentChrome = chrome
        backgroundColor = chrome.surface
        layer.borderColor = chrome.border.resolvedColor(with: traitCollection).cgColor
        for divider in dividers {
            divider.backgroundColor = chrome.divider
        }
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        guard traitCollection.hasDifferentColorAppearance(comparedTo: previousTraitCollection) else { return }
        applyChrome(currentChrome)
    }
}
