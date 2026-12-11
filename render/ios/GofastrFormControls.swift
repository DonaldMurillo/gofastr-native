import UIKit

final class MobileNumberTextField: UITextField {
    private(set) var field: MobileField

    var isReadOnly: Bool { field.readOnly == true }

    init(_ field: MobileField, documentTitle: Bool = false) {
        self.field = field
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
        applyConfiguration(enabled: true)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(_ field: MobileField, enabled: Bool) {
        self.field = field
        applyConfiguration(enabled: enabled)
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
        inputField.accessibilityLabel = field.label + (field.required == true ? " (required)" : "")
        inputField.setContentHuggingPriority(.defaultLow, for: .horizontal)
        inputField.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        inputField.addTarget(self, action: #selector(editingChanged), for: .editingChanged)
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
        inputField.accessibilityLabel = field.label + (field.required == true ? " (required)" : "")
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
        toggleButton.setTitle(image == nil ? (masked ? "Show" : "Hide") : nil, for: .normal)
        toggleButton.accessibilityLabel = masked ? "Show \(field.label)" : "Hide \(field.label)"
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

    func step(by direction: Int) {
        guard enabled, field.disabled != true else {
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
        guard enabled, field.disabled != true else {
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
    private let spinner = UIActivityIndicatorView(style: .medium)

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

        spinner.hidesWhenStopped = true
        spinner.isAccessibilityElement = false
        spinner.isHidden = true

        headerRow.addArrangedSubview(titleLabel)
        headerRow.addArrangedSubview(detailLabel)
        headerRow.addArrangedSubview(spinner)
        addArrangedSubview(headerRow)

        progressBar.isAccessibilityElement = false
        addArrangedSubview(progressBar)
    }

    required init(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    deinit {
        spinner.stopAnimating()
    }

    var currentProgress: MobileProgress? { model }

    func update(_ progress: MobileProgress?, animated: Bool = false) {
        model = progress
        guard let progress else {
            stop()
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
        if progress.isIndeterminate {
            progressBar.isHidden = true
            spinner.isHidden = false
            if !spinner.isAnimating { spinner.startAnimating() }
        } else {
            spinner.stopAnimating()
            spinner.isHidden = true
            progressBar.isHidden = false
            progressBar.setProgress(progress.clampedFraction, animated: animated)
        }
    }

    func stop() {
        spinner.stopAnimating()
    }
}
