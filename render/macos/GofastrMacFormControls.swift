import AppKit

// MARK: - Wire Models

struct MacNumberRange: Decodable, Equatable {
    let min: Double
    let max: Double
}

struct MacSliderRange: Decodable, Equatable {
    let min: Double
    let max: Double
    let step: Int
}

struct MacProgress: Decodable, Equatable {
    let label: String
    let value: Int
    let max: Int
    let indeterminate: Bool?

    init(label: String, value: Int, max: Int, indeterminate: Bool? = nil) {
        self.label = label
        self.value = value
        self.max = max
        self.indeterminate = indeterminate
    }

    var isIndeterminate: Bool { indeterminate == true || max <= 0 }
}

// MARK: - Helpers

func macFormatNumberBound(_ value: Double) -> String {
    guard value.isFinite else { return "0" }
    if value == 0 { return "0" }
    return String(format: "%g", value)
}

func macNumberRangeHelp(_ range: MacNumberRange) -> String {
    "Number from \(macFormatNumberBound(range.min)) to \(macFormatNumberBound(range.max))."
}

func macSliderRangeHelp(_ range: MacSliderRange) -> String {
    let minVal = Int(range.min.rounded())
    let maxVal = Int(range.max.rounded())
    let step = Swift.max(1, range.step)
    return "From \(minVal) to \(maxVal) in steps of \(step)."
}

func macSnapSliderValue(_ raw: Double, range: MacSliderRange) -> Int {
    let minVal = Int(range.min.rounded())
    let maxVal = Int(range.max.rounded())
    guard maxVal > minVal else { return minVal }
    let step = Swift.max(1, range.step)
    guard raw.isFinite else { return minVal }
    let clamped = Swift.min(Swift.max(raw, Double(minVal)), Double(maxVal))
    let stepCount = ((clamped - Double(minVal)) / Double(step)).rounded()
    var snapped = minVal + Int(stepCount) * step
    if snapped < minVal { snapped = minVal }
    if snapped > maxVal {
        let maxSteps = (maxVal - minVal) / step
        snapped = minVal + maxSteps * step
    }
    return snapped
}

func macFormatSliderValue(_ value: Int) -> String {
    String(value)
}

func macParseSliderValue(_ text: String, range: MacSliderRange) -> Int {
    let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
    if let parsed = Double(trimmed), parsed.isFinite {
        return macSnapSliderValue(parsed, range: range)
    }
    return Int(range.min.rounded())
}

func macIsValidSliderValue(_ text: String, range: MacSliderRange) -> Bool {
    guard !text.isEmpty, text.count <= 6, let parsed = Int(text), String(parsed) == text else { return false }
    let minVal = Int(range.min.rounded())
    let maxVal = Int(range.max.rounded())
    let step = Swift.max(1, range.step)
    guard maxVal > minVal, parsed >= minVal, parsed <= maxVal else { return false }
    return (parsed - minVal) % step == 0
}

func macProgressSummary(_ progress: MacProgress) -> (clamped: Int, percent: Int, text: String) {
    if progress.isIndeterminate {
        return (0, 0, "In progress")
    }
    let clamped = Swift.max(0, Swift.min(progress.value, progress.max))
    let percent = Int((Double(clamped) / Double(progress.max) * 100.0).rounded())
    return (clamped, percent, "\(clamped) of \(progress.max) (\(percent)%)")
}

func macDisableTextSubstitutions(on textView: NSTextView) {
    textView.isAutomaticQuoteSubstitutionEnabled = false
    textView.isAutomaticDashSubstitutionEnabled = false
    textView.isAutomaticTextReplacementEnabled = false
    textView.isAutomaticSpellingCorrectionEnabled = false
    textView.isContinuousSpellCheckingEnabled = false
    textView.isGrammarCheckingEnabled = false
    textView.isRichText = false
}

// MARK: - Number Field

/// Single-line numeric input that preserves exact raw decimal strings
/// (including partial edits and trailing zeros) for Go validation.
final class MacNumberField: NSTextField, NSTextFieldDelegate {
    var onChange: ((String) -> Void)?
    let fieldKey: String
    let numberRange: MacNumberRange?
    private let baseHelp: String?

    init(field: MacField, value: String) {
        fieldKey = field.key
        numberRange = field.number
        baseHelp = field.number.map(macNumberRangeHelp)
        super.init(frame: .zero)
        stringValue = value
        placeholderString = field.placeholder
        isEnabled = field.disabled != true
        isEditable = field.disabled != true
        isSelectable = field.disabled != true
        isBezeled = true
        bezelStyle = .squareBezel
        drawsBackground = true
        usesSingleLineMode = true
        lineBreakMode = .byTruncatingTail
        allowsEditingTextAttributes = false
        delegate = self
        identifier = NSUserInterfaceItemIdentifier(field.key)
        setAccessibilityLabel(field.label)
        setAccessibilityHelp(baseHelp)
        widthAnchor.constraint(greaterThanOrEqualToConstant: 260).isActive = true
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func setValidationError(_ message: String?) {
        if let message, !message.isEmpty {
            setAccessibilityHelp(message)
        } else {
            setAccessibilityHelp(baseHelp)
        }
    }

    func controlTextDidBeginEditing(_ notification: Notification) {
        if let editor = currentEditor() as? NSTextView {
            macDisableTextSubstitutions(on: editor)
        }
    }

    func controlTextDidChange(_ notification: Notification) {
        guard isEnabled, isEditable else { return }
        onChange?(stringValue)
    }
}

// MARK: - Secure Text Field

/// Masked single-line input with an optional Show/Hide toggle that preserves
/// caret/selection, re-masks on window resign or leave, and never echoes the
/// secret value into accessibility help or drafts.
final class MacSecureTextField: NSStackView, NSTextFieldDelegate {
    var onChange: ((String) -> Void)?
    let fieldKey: String
    let fieldLabel: String
    let isFieldDisabled: Bool
    let isFieldReadOnly: Bool
    let maskedField = NSSecureTextField()
    let plainField = NSTextField()
    let revealButton: NSButton
    private let slot = NSView()
    private(set) var isRevealed = false
    private var suppressChange = false
    private var observers: [NSObjectProtocol] = []

    var activeTextField: NSTextField { isRevealed ? plainField : maskedField }
    var textValue: String { activeTextField.stringValue }

    init(field: MacField) {
        fieldKey = field.key
        fieldLabel = field.label
        isFieldDisabled = field.disabled == true
        isFieldReadOnly = field.readOnly == true
        revealButton = NSButton(title: "Show", target: nil, action: nil)
        super.init(frame: .zero)

        orientation = .horizontal
        alignment = .firstBaseline
        spacing = 6
        identifier = NSUserInterfaceItemIdentifier(field.key)

        for input in [maskedField, plainField] {
            input.stringValue = ""
            input.placeholderString = field.placeholder
            input.isBezeled = true
            input.bezelStyle = .squareBezel
            input.drawsBackground = true
            input.usesSingleLineMode = true
            input.lineBreakMode = .byTruncatingTail
            input.allowsEditingTextAttributes = false
            input.delegate = self
            input.setAccessibilityLabel(field.label)
            input.translatesAutoresizingMaskIntoConstraints = false
            if isFieldDisabled {
                input.isEnabled = false
                input.isEditable = false
                input.isSelectable = false
            } else if isFieldReadOnly {
                input.isEnabled = true
                input.isEditable = false
                input.isSelectable = true
            } else {
                input.isEnabled = true
                input.isEditable = true
                input.isSelectable = true
            }
            slot.addSubview(input)
            NSLayoutConstraint.activate([
                input.leadingAnchor.constraint(equalTo: slot.leadingAnchor),
                input.trailingAnchor.constraint(equalTo: slot.trailingAnchor),
                input.topAnchor.constraint(equalTo: slot.topAnchor),
                input.bottomAnchor.constraint(equalTo: slot.bottomAnchor),
            ])
        }
        slot.widthAnchor.constraint(greaterThanOrEqualToConstant: 260).isActive = true
        plainField.isHidden = true

        revealButton.bezelStyle = .push
        revealButton.controlSize = .small
        revealButton.target = self
        revealButton.action = #selector(toggleReveal(_:))
        revealButton.isEnabled = !isFieldDisabled && !isFieldReadOnly
        revealButton.isHidden = isFieldDisabled || isFieldReadOnly
        updateRevealButton()

        addArrangedSubview(slot)
        addArrangedSubview(revealButton)

        let center = NotificationCenter.default
        observers.append(center.addObserver(forName: NSWindow.didResignKeyNotification, object: nil, queue: .main) { [weak self] notification in
            guard let self else { return }
            if let resigned = notification.object as? NSWindow, self.window == nil || resigned === self.window {
                self.remask()
            } else if notification.object == nil {
                self.remask()
            }
        })
        observers.append(center.addObserver(forName: NSApplication.willResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
            self?.remask()
        })
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    deinit {
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        maskedField.stringValue = ""
        plainField.stringValue = ""
    }

    override func accessibilityValue() -> Any? { nil }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
        super.viewWillMove(toWindow: newWindow)
        if newWindow == nil {
            remask()
        }
    }

    override func removeFromSuperview() {
        remask()
        super.removeFromSuperview()
    }

    func setValidationError(_ message: String?) {
        let help = (message?.isEmpty == false) ? message : nil
        maskedField.setAccessibilityHelp(help)
        plainField.setAccessibilityHelp(help)
    }

    @objc func toggleReveal(_ sender: Any?) {
        setRevealed(!isRevealed)
    }

    func setRevealed(_ revealed: Bool) {
        if revealed && (isFieldDisabled || isFieldReadOnly) {
            return
        }
        guard revealed != isRevealed else {
            if !revealed { plainField.stringValue = "" }
            return
        }
        let previous = activeTextField
        let currentText = previous.stringValue
        let previousEditor = previous.currentEditor() as? NSTextView
        let wasFocused = previousEditor != nil
        let savedRange = previousEditor?.selectedRange()

        suppressChange = true
        defer { suppressChange = false }

        isRevealed = revealed
        if revealed {
            plainField.stringValue = currentText
            maskedField.stringValue = ""
            maskedField.isHidden = true
            plainField.isHidden = false
        } else {
            maskedField.stringValue = currentText
            plainField.stringValue = ""
            plainField.isHidden = true
            maskedField.isHidden = false
        }
        updateRevealButton()

        if wasFocused, let hostWindow = window {
            let next = activeTextField
            hostWindow.makeFirstResponder(next)
            if let nextEditor = next.currentEditor() as? NSTextView {
                macDisableTextSubstitutions(on: nextEditor)
                if let savedRange {
                    let length = (next.stringValue as NSString).length
                    let location = Swift.min(savedRange.location, length)
                    let clampedLength = Swift.min(savedRange.length, length - location)
                    nextEditor.setSelectedRange(NSRange(location: location, length: clampedLength))
                }
            }
        }
    }

    func remask() {
        setRevealed(false)
    }

    func clearSecret() {
        suppressChange = true
        defer { suppressChange = false }
        isRevealed = false
        maskedField.stringValue = ""
        plainField.stringValue = ""
        plainField.isHidden = true
        maskedField.isHidden = false
        updateRevealButton()
    }

    private func updateRevealButton() {
        let title = isRevealed ? "Hide" : "Show"
        let accessible = "\(title) \(fieldLabel)"
        revealButton.title = title
        revealButton.toolTip = accessible
        revealButton.setAccessibilityLabel(accessible)
    }

    func controlTextDidBeginEditing(_ notification: Notification) {
        if let field = notification.object as? NSTextField, let editor = field.currentEditor() as? NSTextView {
            macDisableTextSubstitutions(on: editor)
        }
    }

    func controlTextDidChange(_ notification: Notification) {
        guard !suppressChange, !isFieldDisabled, !isFieldReadOnly,
              let field = notification.object as? NSTextField, field === activeTextField else { return }
        onChange?(field.stringValue)
    }
}

// MARK: - Slider Field

/// Horizontal NSSlider that steps cleanly in exact `MacSliderRange` increments
/// for keyboard and accessibility increment/decrement actions.
final class MacSteppedSlider: NSSlider {
    let range: MacSliderRange
    var isBusy = false
    var onStepChange: ((Int) -> Void)?

    init(range: MacSliderRange) {
        self.range = range
        super.init(frame: .zero)
        sliderType = .linear
        isContinuous = true
        let minVal = Int(range.min.rounded())
        let maxVal = Int(range.max.rounded())
        minValue = Double(minVal)
        maxValue = Double(maxVal)
        let step = Swift.max(1, range.step)
        let ticks = maxVal > minVal ? ((maxVal - minVal) / step) + 1 : 0
        if ticks >= 2 && ticks <= 25 {
            numberOfTickMarks = ticks
            allowsTickMarkValuesOnly = true
        }
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func step(by delta: Int) -> Bool {
        guard isEnabled, !isBusy else { return false }
        let current = macSnapSliderValue(doubleValue, range: range)
        let next = macSnapSliderValue(Double(current + delta), range: range)
        doubleValue = Double(next)
        onStepChange?(next)
        return true
    }

    func jump(to target: Int) -> Bool {
        guard isEnabled, !isBusy else { return false }
        let next = macSnapSliderValue(Double(target), range: range)
        doubleValue = Double(next)
        onStepChange?(next)
        return true
    }

    override func keyDown(with event: NSEvent) {
        guard isEnabled, !isBusy else { return }
        let stepSize = Swift.max(1, range.step)
        switch event.keyCode {
        case 123, 125, 121: // Left, Down, Page Down
            _ = step(by: -stepSize)
        case 124, 126, 116: // Right, Up, Page Up
            _ = step(by: stepSize)
        case 115: // Home
            _ = jump(to: Int(range.min.rounded()))
        case 119: // End
            _ = jump(to: Int(range.max.rounded()))
        default:
            super.keyDown(with: event)
        }
    }

    override func accessibilityPerformIncrement() -> Bool {
        step(by: Swift.max(1, range.step))
    }

    override func accessibilityPerformDecrement() -> Bool {
        step(by: -Swift.max(1, range.step))
    }
}

/// Bounded slider control with a live numeric readout, step snapping,
/// disabled/busy gating, and accessible label/value.
final class MacSliderField: NSStackView {
    var onChange: ((String) -> Void)?
    let fieldKey: String
    let range: MacSliderRange
    let isFieldDisabled: Bool
    let slider: MacSteppedSlider
    let readout: NSTextField
    private let baseHelp: String
    private(set) var currentValue: Int

    var stringValue: String { macFormatSliderValue(currentValue) }

    var isBusy = false {
        didSet { updateEnabled() }
    }

    init(field: MacField, value: String) {
        fieldKey = field.key
        let resolvedRange = field.slider ?? MacSliderRange(min: 0, max: 100, step: 1)
        range = resolvedRange
        isFieldDisabled = field.disabled == true
        baseHelp = macSliderRangeHelp(resolvedRange)
        slider = MacSteppedSlider(range: resolvedRange)
        readout = NSTextField(labelWithString: "")
        currentValue = macParseSliderValue(value, range: resolvedRange)
        super.init(frame: .zero)

        orientation = .horizontal
        alignment = .centerY
        spacing = 10
        identifier = NSUserInterfaceItemIdentifier(field.key)

        slider.target = self
        slider.action = #selector(sliderMoved(_:))
        slider.setAccessibilityLabel(field.label)
        slider.setAccessibilityHelp(baseHelp)
        slider.widthAnchor.constraint(greaterThanOrEqualToConstant: 220).isActive = true
        slider.onStepChange = { [weak self] next in
            self?.commitUserValue(next)
        }

        readout.font = .monospacedDigitSystemFont(ofSize: NSFont.systemFontSize, weight: .regular)
        readout.textColor = isFieldDisabled ? .disabledControlTextColor : .secondaryLabelColor
        readout.alignment = .right
        readout.setAccessibilityElement(false)
        readout.widthAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true

        addArrangedSubview(slider)
        addArrangedSubview(readout)

        syncDisplay(currentValue)
        updateEnabled()
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func setValue(_ text: String) {
        let parsed = macParseSliderValue(text, range: range)
        currentValue = parsed
        syncDisplay(parsed)
    }

    func applyUserValue(_ raw: Double) {
        guard !isFieldDisabled, !isBusy else {
            slider.doubleValue = Double(currentValue)
            return
        }
        let snapped = macSnapSliderValue(raw, range: range)
        commitUserValue(snapped)
    }

    func setValidationError(_ message: String?) {
        if let message, !message.isEmpty {
            slider.setAccessibilityHelp(message)
        } else {
            slider.setAccessibilityHelp(baseHelp)
        }
    }

    private func updateEnabled() {
        slider.isBusy = isBusy
        slider.isEnabled = !isFieldDisabled && !isBusy
    }

    private func syncDisplay(_ value: Int) {
        slider.doubleValue = Double(value)
        readout.stringValue = macFormatSliderValue(value)
        slider.setAccessibilityValue(NSNumber(value: value))
    }

    private func commitUserValue(_ snapped: Int) {
        guard !isFieldDisabled, !isBusy else {
            slider.doubleValue = Double(currentValue)
            return
        }
        let changed = snapped != currentValue
        currentValue = snapped
        syncDisplay(snapped)
        if changed {
            onChange?(macFormatSliderValue(snapped))
        }
    }

    @objc private func sliderMoved(_ sender: NSSlider) {
        applyUserValue(sender.doubleValue)
    }
}

// MARK: - Progress Indicator

/// Read-only horizontal progress bar with label, status/percentage readout,
/// determinate and indeterminate modes, and animation cleanup on unmount.
final class MacProgressView: NSStackView {
    let titleLabel = NSTextField(labelWithString: "")
    let statusLabel = NSTextField(labelWithString: "")
    let indicator = NSProgressIndicator()
    private(set) var current: MacProgress?
    private(set) var isAnimating = false

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        orientation = .vertical
        alignment = .leading
        spacing = 6
        edgeInsets = NSEdgeInsets(top: 4, left: 20, bottom: 4, right: 20)
        isHidden = true

        titleLabel.font = .preferredFont(forTextStyle: .body)
        titleLabel.textColor = .labelColor
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        statusLabel.font = .monospacedDigitSystemFont(ofSize: NSFont.smallSystemFontSize, weight: .regular)
        statusLabel.textColor = .secondaryLabelColor
        statusLabel.setContentHuggingPriority(.required, for: .horizontal)
        statusLabel.setContentCompressionResistancePriority(.required, for: .horizontal)

        let header = NSStackView(views: [titleLabel, statusLabel])
        header.orientation = .horizontal
        header.alignment = .firstBaseline
        header.distribution = .fill
        header.spacing = 8

        indicator.style = .bar
        indicator.controlSize = .regular
        indicator.isDisplayedWhenStopped = true
        indicator.isIndeterminate = false
        indicator.minValue = 0
        indicator.maxValue = 1
        indicator.doubleValue = 0

        addArrangedSubview(header)
        addArrangedSubview(indicator)

        header.widthAnchor.constraint(equalTo: widthAnchor, constant: -40).isActive = true
        indicator.widthAnchor.constraint(equalTo: widthAnchor, constant: -40).isActive = true
        setContentHuggingPriority(.required, for: .vertical)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    deinit {
        stopAnimatingIfNeeded()
    }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
        super.viewWillMove(toWindow: newWindow)
        if newWindow == nil {
            stopAnimatingIfNeeded()
        }
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if window != nil, !isHidden, current?.isIndeterminate == true, !isAnimating {
            indicator.startAnimation(nil)
            isAnimating = true
        }
    }

    override func removeFromSuperview() {
        stopAnimatingIfNeeded()
        super.removeFromSuperview()
    }

    func update(_ progress: MacProgress?) {
        guard let progress else {
            stopAnimatingIfNeeded()
            current = nil
            titleLabel.stringValue = ""
            statusLabel.stringValue = ""
            indicator.isIndeterminate = false
            indicator.minValue = 0
            indicator.maxValue = 1
            indicator.doubleValue = 0
            indicator.setAccessibilityLabel(nil)
            indicator.setAccessibilityHelp(nil)
            isHidden = true
            return
        }
        current = progress
        isHidden = false
        titleLabel.stringValue = progress.label
        indicator.setAccessibilityLabel(progress.label)

        let summary = macProgressSummary(progress)
        statusLabel.stringValue = summary.text
        indicator.setAccessibilityHelp(summary.text)

        if progress.isIndeterminate {
            indicator.isIndeterminate = true
            indicator.minValue = 0
            indicator.maxValue = 1
            indicator.doubleValue = 0
            indicator.setAccessibilityValue(summary.text)
            if !isAnimating {
                indicator.startAnimation(nil)
                isAnimating = true
            }
        } else {
            stopAnimatingIfNeeded()
            indicator.isIndeterminate = false
            indicator.minValue = 0
            indicator.maxValue = Double(progress.max)
            indicator.doubleValue = Double(summary.clamped)
            indicator.setAccessibilityValue(NSNumber(value: summary.clamped))
        }
    }

    func stopAnimatingIfNeeded() {
        if isAnimating {
            indicator.stopAnimation(nil)
            isAnimating = false
        }
    }
}
