import AppKit

// MARK: - Dates

// Dates and times cross the wire as text: YYYY-MM-DD and 24-hour HH:MM,
// with no time zone. The pickers work in UTC so a value never shifts.

private func macFormatter(_ kind: String) -> DateFormatter {
    let formatter = DateFormatter()
    formatter.calendar = Calendar(identifier: .gregorian)
    formatter.locale = Locale(identifier: "en_US_POSIX")
    formatter.timeZone = TimeZone(identifier: "UTC")
    formatter.dateFormat = kind == "time" ? "HH:mm" : "yyyy-MM-dd"
    return formatter
}

/// Reads a wire date or time; nil for an empty or malformed value.
func macParseDate(_ value: String, kind: String) -> Date? {
    guard !value.isEmpty, let date = macFormatter(kind).date(from: value) else { return nil }
    // Round trips only: "2024-02-30" is not a date.
    return macFormatter(kind).string(from: date) == value ? date : nil
}

func macFormatDate(_ date: Date, kind: String) -> String {
    macFormatter(kind).string(from: date)
}

// MARK: - Form

/// A form laid out the Mac way: labels ending in a colon, aligned to the
/// trailing edge of their column, with the controls beside them. A
/// document form (a note) puts its title and text first, full width and
/// unboxed, and its other fields in a disclosure section below.
final class MacFormView: NSView, NSTextFieldDelegate, NSTextViewDelegate {
    var onChange: ((String, String) -> Void)?
    private let spec: MacForm
    private var controls: [String: NSView] = [:]
    private var lastTextValues: [String: String] = [:]
    private var errorLabels: [String: NSTextField] = [:]
    private let status = NSTextField(wrappingLabelWithString: "")
    private let note = NSTextField(wrappingLabelWithString: "")
    private var details: NSView?
    private var disclosure: NSButton?
    private var firstField: NSView?

    init(form: MacForm, values: [String: String]) {
        spec = form
        super.init(frame: .zero)
        build(values)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    private func build(_ values: [String: String]) {
        status.font = .preferredFont(forTextStyle: .footnote)
        status.textColor = .secondaryLabelColor
        note.font = .preferredFont(forTextStyle: .footnote)
        note.textColor = .secondaryLabelColor
        note.isHidden = true

        let column = NSStackView()
        column.orientation = .vertical
        column.alignment = .leading
        column.spacing = 12
        column.translatesAutoresizingMaskIntoConstraints = false
        addSubview(column)
        NSLayoutConstraint.activate([
            column.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 20),
            column.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -20),
            column.topAnchor.constraint(equalTo: topAnchor, constant: spec.isDocument ? 4 : 8),
            column.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        func add(_ view: NSView, fill: Bool = false) {
            column.addArrangedSubview(view)
            // A grid keeps its own width, labels and controls side by side
            // from the leading edge; everything else spans the column.
            if view is NSGridView {
                view.widthAnchor.constraint(lessThanOrEqualTo: column.widthAnchor).isActive = true
            } else {
                view.widthAnchor.constraint(equalTo: column.widthAnchor).isActive = true
            }
            view.setContentHuggingPriority(fill ? .defaultLow : .defaultHigh, for: .vertical)
            if fill { view.setContentCompressionResistancePriority(.defaultLow, for: .vertical) }
        }

        if spec.isDocument {
            let main = spec.fields.filter { $0.style != "detail" }
            let rest = spec.fields.filter { $0.style == "detail" }
            for field in main {
                if field.kind == "multiline" {
                    add(multiline(field, value: values[field.key] ?? field.value, document: true), fill: true)
                } else if field.kind == "text" {
                    add(text(field, value: values[field.key] ?? field.value, document: field.style == "title"))
                } else {
                    add(grid([field], values))
                }
                add(errorLabel(field.key))
            }
            if !rest.isEmpty {
                let toggle = NSButton(title: "", target: self, action: #selector(toggleDetails(_:)))
                toggle.bezelStyle = .disclosure
                toggle.setButtonType(.pushOnPushOff)
                toggle.state = .off
                let title = NSTextField(labelWithString: spec.detailsTitle ?? "Details")
                title.font = .preferredFont(forTextStyle: .headline)
                toggle.setAccessibilityLabel(title.stringValue)
                let header = NSStackView(views: [toggle, title])
                header.spacing = 4
                add(header)
                let body = grid(rest, values)
                body.isHidden = true
                add(body)
                details = body
                disclosure = toggle
            }
        } else {
            add(grid(spec.fields, values))
        }
        add(note)
        add(status)
        if !spec.isDocument {
            // A short form sits at the top; the space goes below it.
            let spacer = NSView()
            add(spacer, fill: true)
        }
    }

    // MARK: Controls

    private func label(_ field: MacField) -> NSTextField {
        let label = NSTextField(labelWithString: field.label + ":")
        label.alignment = .right
        label.textColor = field.disabled == true ? .disabledControlTextColor : .labelColor
        return label
    }

    private func errorLabel(_ key: String) -> NSTextField {
        let label = NSTextField(wrappingLabelWithString: "")
        label.font = .preferredFont(forTextStyle: .footnote)
        label.textColor = .systemRed
        label.isHidden = true
        errorLabels[key] = label
        return label
    }

    /// Labels and controls in two columns, with a row under each control
    /// for its error.
    private func grid(_ fields: [MacField], _ values: [String: String]) -> NSGridView {
        var rows: [[NSView]] = []
        for field in fields {
            let value = values[field.key] ?? field.value
            let control: NSView
            switch field.kind {
            case "multiline": control = multiline(field, value: value, document: false)
            case "toggle": control = toggle(field, value: value)
            case "select", "combobox": control = select(field, value: value)
            case "date", "time": control = date(field, value: value)
            case "number": control = number(field, value: value)
            case "secure-text": control = secure(field)
            case "slider": control = slider(field, value: value)
            default: control = text(field, value: value, document: false)
            }
            rows.append([label(field), control])
            rows.append([NSGridCell.emptyContentView, errorLabel(field.key)])
        }
        let grid = NSGridView(views: rows)
        grid.rowSpacing = 6
        grid.columnSpacing = 8
        grid.column(at: 0).xPlacement = .trailing
        grid.column(at: 1).xPlacement = .leading
        for index in 0..<grid.numberOfRows {
            grid.row(at: index).rowAlignment = .firstBaseline
            if index % 2 == 1 {
                grid.row(at: index).isHidden = true
                grid.row(at: index).topPadding = -4
            }
        }
        for field in fields where field.kind == "multiline" {
            if let index = fields.firstIndex(where: { $0.key == field.key }) {
                grid.row(at: index * 2).rowAlignment = .none
                grid.row(at: index * 2).yPlacement = .top
            }
        }
        for field in fields where field.kind == "slider" {
            if let index = fields.firstIndex(where: { $0.key == field.key }) {
                grid.row(at: index * 2).rowAlignment = .none
                grid.row(at: index * 2).yPlacement = .center
            }
        }
        return grid
    }

    private func remember(_ field: MacField, _ control: NSView) {
        control.identifier = NSUserInterfaceItemIdentifier(field.key)
        control.setAccessibilityLabel(field.label)
        controls[field.key] = control
        if !field.isSecureText { lastTextValues[field.key] = liveTextValue(control) }
        if firstField == nil, field.disabled != true { firstField = control }
    }

    private func text(_ field: MacField, value: String, document: Bool) -> NSTextField {
        let input = NSTextField(string: value)
        input.placeholderString = field.placeholder
        input.delegate = self
        input.isEnabled = field.disabled != true
        input.lineBreakMode = .byTruncatingTail
        input.usesSingleLineMode = true
        if document {
            // A document's title reads as its heading, not as a box.
            input.font = .preferredFont(forTextStyle: .title1)
            input.isBordered = false
            input.drawsBackground = false
            input.focusRingType = .none
        } else {
            input.widthAnchor.constraint(greaterThanOrEqualToConstant: 260).isActive = true
        }
        remember(field, input)
        return input
    }

    private func multiline(_ field: MacField, value: String, document: Bool) -> NSScrollView {
        let scroll = NSScrollView()
        let view = MacTextView()
        view.autoresizingMask = [.width]
        view.isVerticallyResizable = true
        view.textContainer?.widthTracksTextView = true
        view.minSize = NSSize(width: 0, height: 0)
        view.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: CGFloat.greatestFiniteMagnitude)
        scroll.documentView = view
        view.placeholder = field.placeholder ?? ""
        view.string = value
        view.font = .preferredFont(forTextStyle: .body)
        view.isRichText = false
        view.allowsUndo = true
        view.isAutomaticQuoteSubstitutionEnabled = false
        view.isEditable = field.disabled != true
        view.delegate = self
        view.textContainerInset = NSSize(width: 0, height: 4)
        view.textContainer?.lineFragmentPadding = document ? 2 : 5
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        if document {
            scroll.drawsBackground = false
            view.drawsBackground = false
            scroll.borderType = .noBorder
            scroll.heightAnchor.constraint(greaterThanOrEqualToConstant: 160).isActive = true
        } else {
            scroll.borderType = .bezelBorder
            scroll.heightAnchor.constraint(equalToConstant: 96).isActive = true
            scroll.widthAnchor.constraint(greaterThanOrEqualToConstant: 320).isActive = true
        }
        if let placeholder = field.placeholder, !placeholder.isEmpty {
            view.setAccessibilityPlaceholderValue(placeholder)
        }
        remember(field, view)
        return scroll
    }

    private func toggle(_ field: MacField, value: String) -> NSSwitch {
        let control = NSSwitch()
        control.controlSize = .small
        control.state = value == "true" ? .on : .off
        control.isEnabled = field.disabled != true
        control.target = self
        control.action = #selector(switched(_:))
        remember(field, control)
        return control
    }

    private func select(_ field: MacField, value: String) -> NSPopUpButton {
        let popup = NSPopUpButton(frame: .zero, pullsDown: false)
        popup.autoenablesItems = false
        for option in field.options ?? [] {
            popup.addItem(withTitle: option.label)
            popup.lastItem?.representedObject = option.value
            popup.lastItem?.isEnabled = option.disabled != true
        }
        if let index = (field.options ?? []).firstIndex(where: { $0.value == value }) { popup.selectItem(at: index) }
        popup.isEnabled = field.disabled != true
        popup.target = self
        popup.action = #selector(selected(_:))
        remember(field, popup)
        return popup
    }

    private func date(_ field: MacField, value: String) -> MacDateField {
        let control = MacDateField(kind: field.kind, optional: field.required != true, label: field.label)
        control.value = value
        control.isEnabled = field.disabled != true
        control.onChange = { [weak self] value in self?.onChange?(field.key, value) }
        remember(field, control)
        return control
    }

    private func number(_ field: MacField, value: String) -> MacNumberField {
        let control = MacNumberField(field: field, value: value)
        control.onChange = { [weak self] value in self?.onChange?(field.key, value) }
        remember(field, control)
        return control
    }

    private func secure(_ field: MacField) -> MacSecureTextField {
        let control = MacSecureTextField(field: field)
        control.onChange = { [weak self] value in self?.onChange?(field.key, value) }
        remember(field, control)
        return control
    }

    private func slider(_ field: MacField, value: String) -> MacSliderField {
        let control = MacSliderField(field: field, value: value)
        control.onChange = { [weak self] value in self?.onChange?(field.key, value) }
        remember(field, control)
        return control
    }

    // MARK: Changes

    func controlTextDidChange(_ notification: Notification) {
        guard let field = notification.object as? NSTextField, field.isEnabled else { return }
        reportTextChange(field)
    }

    func textDidChange(_ notification: Notification) {
        guard let view = notification.object as? NSTextView, view.isEditable else { return }
        reportTextChange(view)
    }

    private func reportTextChange(_ control: NSView) {
        guard let key = control.identifier?.rawValue, let value = liveTextValue(control) else { return }
        if !(control is MacSecureTextField) { lastTextValues[key] = value }
        onChange?(key, value)
    }

    @objc private func switched(_ sender: NSSwitch) {
        guard let key = sender.identifier?.rawValue else { return }
        onChange?(key, sender.state == .on ? "true" : "false")
    }

    @objc private func selected(_ sender: NSPopUpButton) {
        guard let key = sender.identifier?.rawValue, let value = sender.selectedItem?.representedObject as? String else { return }
        onChange?(key, value)
    }

    @objc private func toggleDetails(_ sender: NSButton) {
        setDetails(open: sender.state == .on)
    }

    private func setDetails(open: Bool) {
        disclosure?.state = open ? .on : .off
        details?.isHidden = !open
    }

    // MARK: Updates

    var initialFocusView: NSView? { firstField }

    func focusFirstField() {
        guard let field = firstField else { return }
        let target: NSView
        switch field {
        case let slider as MacSliderField: target = slider.slider
        default: target = field
        }
        DispatchQueue.main.async { target.window?.makeFirstResponder(target) }
    }

    private func liveTextValue(_ control: NSView?) -> String? {
        switch control {
        case let field as NSTextField: return field.currentEditor()?.string ?? field.stringValue
        case let view as NSTextView: return view.string
        default: return nil
        }
    }

    /// Collects edits still in editable text controls, including AppKit's
    /// active field editor. Switches, menus and pickers report via their
    /// actions because their displayed defaults can differ from wire values.
    func takeLiveTextEdits() -> [String: String] {
        var edits: [String: String] = [:]
        for field in spec.fields where field.disabled != true && field.readOnly != true {
            let key = field.key
            guard let value = liveTextValue(controls[key]), value != lastTextValues[key] else { continue }
            if !field.isSecureText { lastTextValues[key] = value }
            edits[key] = value
        }
        return edits
    }

    /// Shows values Go settled on. A control being typed in keeps its text.
    func setValues(_ values: [String: String]) {
        let editing = window?.firstResponder
        for (key, value) in values {
            switch controls[key] {
            case is MacSecureTextField:
                break
            case let slider as MacSliderField:
                slider.setValue(value)
            case let field as NSTextField:
                if let editor = field.currentEditor(), editing === editor { continue }
                if field.stringValue != value { field.stringValue = value }
                lastTextValues[key] = field.stringValue
            case let view as NSTextView:
                guard editing !== view else { continue }
                if view.string != value {
                    view.string = value
                    view.needsDisplay = true
                }
                lastTextValues[key] = view.string
            case let control as NSSwitch:
                control.state = value == "true" ? .on : .off
            case let popup as NSPopUpButton:
                if let index = popup.itemArray.firstIndex(where: { $0.representedObject as? String == value }) { popup.selectItem(at: index) }
            case let date as MacDateField:
                date.value = value
            default:
                break
            }
        }
    }

    func setBusy(_ busy: Bool) {
        for control in controls.values {
            if let slider = control as? MacSliderField {
                slider.isBusy = busy
            }
        }
    }

    func clearSecureFields(keys: [String]? = nil) {
        let targetKeys = keys ?? Array(controls.keys)
        for key in targetKeys {
            if let secure = controls[key] as? MacSecureTextField {
                secure.stringValue = ""
            }
        }
    }

    func control(for key: String) -> NSView? { controls[key] }

    func setErrors(_ errors: [String: String]) {
        for (key, label) in errorLabels {
            let text = errors[key] ?? ""
            label.stringValue = text
            label.isHidden = text.isEmpty
            if let grid = label.superview as? NSGridView, let cell = grid.cell(for: label) {
                cell.row?.isHidden = text.isEmpty
            }
            switch controls[key] {
            case let number as MacNumberField:
                number.setValidationError(text.isEmpty ? nil : text)
            case let slider as MacSliderField:
                slider.setValidationError(text.isEmpty ? nil : text)
            default:
                controls[key]?.setAccessibilityHelp(text.isEmpty ? nil : text)
            }
        }
        // An error in a closed section opens it.
        if let details = details as? NSGridView,
           errors.keys.contains(where: { key in errorLabels[key].map { details.cell(for: $0) != nil } ?? false }) {
            setDetails(open: true)
        }
    }

    func setStatus(_ text: String?, note noteText: String?, emphasized: Bool = false) {
        status.stringValue = text ?? ""
        status.isHidden = status.stringValue.isEmpty
        status.textColor = emphasized ? .systemRed : .secondaryLabelColor
        note.stringValue = noteText ?? ""
        note.isHidden = note.stringValue.isEmpty
    }
}

/// A text view that shows its placeholder while empty, as a text field does.
final class MacTextView: NSTextView {
    var placeholder = "" {
        didSet { needsDisplay = true }
    }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        guard string.isEmpty, !placeholder.isEmpty else { return }
        let padding = textContainer?.lineFragmentPadding ?? 0
        let origin = NSPoint(x: textContainerOrigin.x + padding, y: textContainerOrigin.y)
        (placeholder as NSString).draw(at: origin, withAttributes: [
            .font: font ?? .preferredFont(forTextStyle: .body),
            .foregroundColor: NSColor.placeholderTextColor,
        ])
    }

    override func didChangeText() {
        super.didChangeText()
        needsDisplay = true
    }
}

/// A date or time picker. An optional one has a checkbox in front, since
/// an AppKit picker always holds a value and the wire allows none.
final class MacDateField: NSStackView {
    var onChange: ((String) -> Void)?
    private let kind: String
    private let check = NSButton(checkboxWithTitle: "", target: nil, action: nil)
    private let picker = NSDatePicker()
    private let optional: Bool

    init(kind: String, optional: Bool, label: String) {
        self.kind = kind
        self.optional = optional
        super.init(frame: .zero)
        orientation = .horizontal
        spacing = 6
        picker.datePickerStyle = .textFieldAndStepper
        picker.datePickerElements = kind == "time" ? .hourMinute : .yearMonthDay
        picker.timeZone = TimeZone(identifier: "UTC")
        picker.calendar = Calendar(identifier: .gregorian)
        picker.target = self
        picker.action = #selector(picked(_:))
        picker.setAccessibilityLabel(label)
        check.target = self
        check.action = #selector(checked(_:))
        check.setAccessibilityLabel("Set \(label.lowercased())")
        if optional { addArrangedSubview(check) }
        addArrangedSubview(picker)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    var isEnabled = true {
        didSet { update() }
    }

    var value: String {
        get { optional && check.state == .off ? "" : macFormatDate(picker.dateValue, kind: kind) }
        set {
            if let date = macParseDate(newValue, kind: kind) {
                picker.dateValue = date
                check.state = .on
            } else {
                // Checking the box starts from today, or the current hour.
                check.state = .off
                picker.dateValue = Self.today(kind)
            }
            update()
        }
    }

    private static func today(_ kind: String) -> Date {
        // Today's date, or a whole hour, read in UTC like the wire value.
        let local = Calendar.current.dateComponents([.year, .month, .day, .hour], from: Date())
        var utc = Calendar(identifier: .gregorian)
        utc.timeZone = TimeZone(identifier: "UTC")!
        let parts = kind == "time" ? DateComponents(year: 2000, month: 1, day: 1, hour: local.hour) : DateComponents(year: local.year, month: local.month, day: local.day)
        return utc.date(from: parts) ?? Date()
    }

    private func update() {
        check.isEnabled = isEnabled
        picker.isEnabled = isEnabled && (!optional || check.state == .on)
    }

    @objc private func checked(_ sender: NSButton) {
        update()
        onChange?(value)
    }

    @objc private func picked(_ sender: NSDatePicker) {
        onChange?(value)
    }
}
