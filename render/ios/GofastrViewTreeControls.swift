import Foundation

#if canImport(UIKit)
import ImageIO
import UIKit

// MARK: - view/v1 images, text inputs, sliders, pickers and grids (UIKit)
//
// The host in GofastrViewTree.swift mounts these views and sends their
// actions; each view keeps only the local state UIKit needs while the person
// edits, drags or chooses, and takes the app's value back when it differs.

/// Formats a number the way every renderer sends it: no exponent and no
/// trailing ".0", as Go's strconv.FormatFloat(v, 'f', -1, 64) does.
func mobileViewNumber(_ value: Double) -> String {
    if value == value.rounded(), abs(value) < 1e15 {
        return String(Int64(value))
    }
    let text = String(value)
    guard text.contains("e") else { return text }
    var fixed = String(format: "%.12f", value)
    while fixed.hasSuffix("0") { fixed.removeLast() }
    if fixed.hasSuffix(".") { fixed.removeLast() }
    return fixed
}

/// Clamps a slider value to its range and step, rounding away the noise
/// a step such as 0.1 leaves.
func mobileViewSnapSlider(_ value: Double, min lower: Double, max upper: Double, step: Double) -> Double {
    var v = Swift.max(lower, Swift.min(upper, value))
    guard step > 0 else { return v }
    v = lower + ((v - lower) / step).rounded() * step
    v = Swift.max(lower, Swift.min(upper, v))
    func places(_ x: Double) -> Int {
        let text = mobileViewNumber(x)
        guard let dot = text.firstIndex(of: ".") else { return 0 }
        return text.distance(from: dot, to: text.endIndex) - 1
    }
    let digits = Swift.max(places(step), places(lower))
    let scale = pow(10.0, Double(digits))
    return (v * scale).rounded() / scale
}

// MARK: Images

/// Go's cap on a data: image source in bytes (maxImageDataBytes in nativeui).
let mobileViewImageMaxDataSourceBytes = 512 * 1024

/// Loads view/v1 image sources: data images decode at once, assets come
/// from the app bundle, and HTTPS images load in the background through a
/// shared cache. Untrusted bytes are bounded before decoding: a data source
/// by Go's 512 KiB, a download by maxDownloadBytes as it streams in, and
/// the picture by its header's size, then decoded to at most maxSide pixels
/// a side, as the Android and desktop renderers do.
final class MobileViewImageLoader: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    static let shared = MobileViewImageLoader()
    /// The most an HTTPS image may download, as on Android.
    static let maxDownloadBytes = 8 * 1024 * 1024
    /// The longest side of a decoded image, as on Android and the desktop.
    static let maxSide = 4096
    /// Images whose header claims more are refused before any pixel decodes.
    /// The pixel limit matches the desktop's 4096 by 4096 bound, so a format
    /// that ImageIO decodes in full before scaling holds at most 64 MiB.
    static let maxSourceSide = 16_384
    static let maxSourcePixels = 4096 * 4096

    private let cache = NSCache<NSString, UIImage>()
    private(set) var session: URLSession!
    private let lock = NSLock()
    private var downloads: [Int: Download] = [:]

    /// One HTTPS image's bytes, refused once they pass maxDownloadBytes.
    final class Download {
        let source: String
        let done: (UIImage?) -> Void
        private(set) var data = Data()
        private(set) var refused = false

        init(source: String, done: @escaping (UIImage?) -> Void) {
            self.source = source
            self.done = done
        }

        /// Takes a 2xx response that declares no more than the cap.
        func accept(_ response: URLResponse) -> Bool {
            guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode),
                  response.expectedContentLength <= Int64(MobileViewImageLoader.maxDownloadBytes) else {
                refused = true
                return false
            }
            return true
        }

        /// Adds a chunk, or refuses the download once it would pass the cap.
        func append(_ chunk: Data) -> Bool {
            guard !refused, data.count + chunk.count <= MobileViewImageLoader.maxDownloadBytes else {
                refused = true
                data = Data()
                return false
            }
            data.append(chunk)
            return true
        }
    }

    override init() {
        super.init()
        cache.countLimit = 64
        cache.totalCostLimit = 128 * 1024 * 1024
        // No cookies, stored credentials or disk cache: an image host learns
        // nothing from the app's other requests.
        let config = URLSessionConfiguration.ephemeral
        config.httpCookieAcceptPolicy = .never
        config.httpShouldSetCookies = false
        config.httpCookieStorage = nil
        config.urlCredentialStorage = nil
        config.urlCache = nil
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        config.timeoutIntervalForRequest = 20
        config.timeoutIntervalForResource = 60
        let queue = OperationQueue()
        queue.maxConcurrentOperationCount = 1
        session = URLSession(configuration: config, delegate: self, delegateQueue: queue)
    }

    /// Whether an image of this header size may be decoded at all.
    static func acceptsSourceSize(width: Int, height: Int) -> Bool {
        width > 0 && height > 0 && width <= maxSourceSide && height <= maxSourceSide && width * height <= maxSourcePixels
    }

    /// Decodes image data to at most maxSide pixels a side, after checking
    /// the byte count and the header's size.
    static func decode(_ data: Data) -> UIImage? {
        guard !data.isEmpty, data.count <= maxDownloadBytes,
              let source = CGImageSourceCreateWithData(data as CFData, [kCGImageSourceShouldCache: false] as CFDictionary),
              CGImageSourceGetCount(source) > 0,
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let width = (properties[kCGImagePropertyPixelWidth] as? NSNumber)?.intValue,
              let height = (properties[kCGImagePropertyPixelHeight] as? NSNumber)?.intValue,
              acceptsSourceSize(width: width, height: height),
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                  kCGImageSourceCreateThumbnailFromImageAlways: true,
                  kCGImageSourceCreateThumbnailWithTransform: true,
                  kCGImageSourceThumbnailMaxPixelSize: maxSide,
                  kCGImageSourceShouldCacheImmediately: true,
              ] as CFDictionary),
              image.width <= maxSide, image.height <= maxSide else { return nil }
        return UIImage(cgImage: image)
    }

    private func store(_ image: UIImage, for source: String) {
        let pixels = Int(image.size.width * image.scale) * Int(image.size.height * image.scale)
        cache.setObject(image, forKey: source as NSString, cost: pixels * 4)
    }

    /// The image for a data or asset source, or nil for one that loads later.
    func immediate(_ source: String) -> UIImage? {
        if let cached = cache.object(forKey: source as NSString) { return cached }
        if source.hasPrefix("data:image/") {
            guard source.utf8.count <= mobileViewImageMaxDataSourceBytes,
                  let comma = source.range(of: ";base64,"),
                  let data = Data(base64Encoded: String(source[comma.upperBound...])),
                  let image = Self.decode(data) else { return nil }
            store(image, for: source)
            return image
        }
        if source.hasPrefix("asset:") {
            return UIImage(named: String(source.dropFirst("asset:".count)))
        }
        return nil
    }

    /// Whether a source is a remote image, which only loads over HTTPS.
    static func isRemote(_ source: String) -> Bool {
        URL(string: source)?.scheme?.lowercased() == "https"
    }

    /// Loads an HTTPS source and calls done on the main queue.
    func load(_ source: String, done: @escaping (UIImage?) -> Void) {
        guard Self.isRemote(source), let url = URL(string: source) else {
            done(nil)
            return
        }
        let task = session.dataTask(with: url)
        lock.lock()
        downloads[task.taskIdentifier] = Download(source: source, done: done)
        lock.unlock()
        task.resume()
    }

    private func download(_ task: URLSessionTask) -> Download? {
        lock.lock()
        defer { lock.unlock() }
        return downloads[task.taskIdentifier]
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse,
                    completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
        completionHandler(download(dataTask)?.accept(response) == true ? .allow : .cancel)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        if download(dataTask)?.append(data) != true { dataTask.cancel() }
    }

    /// Follows a redirect only to another HTTPS URL.
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(request.url?.scheme?.lowercased() == "https" ? request : nil)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        lock.lock()
        let finished = downloads.removeValue(forKey: task.taskIdentifier)
        lock.unlock()
        guard let finished else { return }
        var image: UIImage?
        if error == nil, !finished.refused {
            image = Self.decode(finished.data)
        }
        if let image { store(image, for: finished.source) }
        DispatchQueue.main.async { finished.done(image) }
    }
}

final class MobileViewImageView: UIImageView {
    private var source = ""
    private var generation = 0
    private var placeholderColor: UIColor?
    private var tint: UIColor?

    func update(_ node: MobileViewNode) {
        switch node.contentMode {
        case "cover": contentMode = .scaleAspectFill
        case "fill": contentMode = .scaleToFill
        case "center": contentMode = .center
        default: contentMode = .scaleAspectFit
        }
        clipsToBounds = true
        placeholderColor = node.placeholderHex.map(MobileViewTreeHost.color(hex:))
        tint = node.tintHex.map(MobileViewTreeHost.color(hex:))
        if let tint { tintColor = tint }
        let next = node.imageSource ?? ""
        if next != source {
            source = next
            generation += 1
            show(nil)
            if let image = MobileViewImageLoader.shared.immediate(next) {
                show(image)
            } else if MobileViewImageLoader.isRemote(next) {
                let expected = generation
                MobileViewImageLoader.shared.load(next) { [weak self] image in
                    // A newer source replaced this one while it loaded.
                    guard let self, self.generation == expected else { return }
                    self.show(image)
                }
            }
        } else {
            show(currentImage)
        }
    }

    private var currentImage: UIImage?

    private func show(_ image: UIImage?) {
        currentImage = image
        if let image {
            self.image = tint != nil ? image.withRenderingMode(.alwaysTemplate) : image
            backgroundColor = .clear
        } else {
            self.image = nil
            backgroundColor = placeholderColor ?? UIColor.secondarySystemFill
        }
        invalidateIntrinsicContentSize()
    }
}

// MARK: Text inputs

/// Go's cap on a text input's value in UTF-8 bytes (nativeui.MaxTextInputBytes).
let mobileViewTextMaxBytes = 8192

/// Returns text as a text input holds it, by Go's uitext.FitInput rules: a
/// line break becomes "\n" in a multiline field and a space otherwise, a tab
/// stays only in a multiline field, other control characters go, and the
/// text stops before maxScalars scalars (when >= 0) or maxBytes UTF-8 bytes.
func mobileViewFitText(_ text: String, multiline: Bool, maxScalars: Int, maxBytes: Int) -> String {
    let scalars = Array(text.unicodeScalars)
    var out = String.UnicodeScalarView()
    var count = 0
    var bytes = 0
    var i = 0
    while i < scalars.count {
        var scalar = scalars[i]
        i += 1
        let value = scalar.value
        if value == 0x0D, i < scalars.count, scalars[i].value == 0x0A { continue }
        if value == 0x0D || value == 0x0A {
            scalar = multiline ? "\n" : " "
        } else if value == 0x09 {
            if !multiline { scalar = " " }
        } else if value < 0x20 || (0x7F...0x9F).contains(value) {
            continue
        }
        let size = scalar.value < 0x80 ? 1 : scalar.value < 0x800 ? 2 : scalar.value < 0x10000 ? 3 : 4
        if (maxScalars >= 0 && count >= maxScalars) || bytes + size > maxBytes { break }
        out.append(scalar)
        count += 1
        bytes += size
    }
    return String(out)
}

/// A single-line UITextField or, for a multiline node, a UITextView with a
/// placeholder. Return submits a single line; Command-Return submits either.
/// Typing sends the change action after a short pause, and a value from the
/// app does not replace text the person is still typing.
final class MobileViewTextInput: UIView, UITextFieldDelegate, UITextViewDelegate {
    static let changeDelay: TimeInterval = 0.15

    let field: UITextField?
    let area: UITextView?
    private let placeholderLabel = UILabel()
    private var currentChrome = MobileFormChrome(theme: nil)
    private var customTextColor: UIColor?
    private var currentPlaceholder: String?
    private var maxLength = 0
    private(set) var dirty = false
    private var changeTimer: Timer?
    private(set) var hasChangeAction = false
    private(set) var hasSubmitAction = false
    var onSubmit: ((String) -> Void)?
    var onChange: ((String) -> Void)?

    init(multiline: Bool) {
        if multiline {
            let view = UITextView()
            view.isScrollEnabled = false
            view.backgroundColor = .secondarySystemBackground
            view.layer.cornerRadius = MobileFormChrome.cornerRadius
            view.layer.cornerCurve = .continuous
            view.layer.borderWidth = MobileFormChrome.borderWidth
            view.textContainerInset = UIEdgeInsets(top: 10, left: 10, bottom: 10, right: 10)
            view.textContainer.lineFragmentPadding = 0
            view.font = .preferredFont(forTextStyle: .body)
            view.textColor = .label
            view.adjustsFontForContentSizeCategory = true
            area = view
            field = nil
        } else {
            let view = UITextField()
            view.borderStyle = .none
            view.font = .preferredFont(forTextStyle: .body)
            view.textColor = .label
            view.adjustsFontForContentSizeCategory = true
            view.clearButtonMode = .whileEditing
            field = view
            area = nil
        }
        super.init(frame: .zero)
        let control: UIView = field ?? area!
        control.translatesAutoresizingMaskIntoConstraints = false
        addSubview(control)
        NSLayoutConstraint.activate([
            control.topAnchor.constraint(equalTo: topAnchor),
            control.leadingAnchor.constraint(equalTo: leadingAnchor),
            control.trailingAnchor.constraint(equalTo: trailingAnchor),
            control.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        if let field {
            field.delegate = self
            field.addTarget(self, action: #selector(textChanged), for: .editingChanged)
            field.heightAnchor.constraint(greaterThanOrEqualToConstant: 40).isActive = true
        }
        if let area {
            area.delegate = self
            placeholderLabel.textColor = .placeholderText
            placeholderLabel.font = area.font
            placeholderLabel.adjustsFontForContentSizeCategory = true
            placeholderLabel.numberOfLines = 0
            placeholderLabel.isUserInteractionEnabled = false
            placeholderLabel.isAccessibilityElement = false
            placeholderLabel.translatesAutoresizingMaskIntoConstraints = false
            area.addSubview(placeholderLabel)
            NSLayoutConstraint.activate([
                placeholderLabel.topAnchor.constraint(equalTo: area.topAnchor, constant: 10),
                placeholderLabel.leadingAnchor.constraint(equalTo: area.leadingAnchor, constant: 10),
                placeholderLabel.widthAnchor.constraint(lessThanOrEqualTo: area.widthAnchor, constant: -20),
                // About three lines of body text.
                area.heightAnchor.constraint(greaterThanOrEqualToConstant: 88),
            ])
        }
        applyChrome(currentChrome)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    var text: String { field?.text ?? area?.text ?? "" }

    var isMultiline: Bool { area != nil }

    func applyChrome(_ chrome: MobileFormChrome) {
        currentChrome = chrome
        let kb = MobileFormChrome.resolvedKeyboardAppearance(chrome, traits: traitCollection)
        if let field {
            MobileFormChrome.applyToTextField(
                field,
                placeholder: currentPlaceholder,
                chrome: chrome,
                documentField: false,
                traits: traitCollection,
                preserveRightView: true
            )
            field.textColor = customTextColor ?? chrome.textColor
            field.keyboardAppearance = kb
        }
        if let area {
            area.backgroundColor = chrome.surface
            area.layer.cornerRadius = MobileFormChrome.cornerRadius
            area.layer.cornerCurve = .continuous
            area.layer.borderWidth = MobileFormChrome.borderWidth
            area.layer.borderColor = chrome.border.resolvedColor(with: traitCollection).cgColor
            area.textColor = customTextColor ?? chrome.textColor
            area.tintColor = chrome.accentColor
            area.keyboardAppearance = kb
            placeholderLabel.textColor = chrome.placeholderColor
        }
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        guard traitCollection.hasDifferentColorAppearance(comparedTo: previousTraitCollection) else { return }
        applyChrome(currentChrome)
    }

    func configure(_ node: MobileViewNode, label: String?) {
        maxLength = node.maxLength ?? 0
        hasChangeAction = !(node.changeAction ?? "").isEmpty
        hasSubmitAction = !(node.action ?? "").isEmpty
        let enabled = node.disabled != true
        currentPlaceholder = node.placeholder
        customTextColor = node.typography?.colorHex.map { MobileViewTreeHost.color(hex: $0) }
        let keyboard: UIKeyboardType
        var contentType: UITextContentType?
        var capitalization: UITextAutocapitalizationType = .sentences
        var correction: UITextAutocorrectionType = .default
        switch node.keyboard {
        case "email":
            keyboard = .emailAddress; contentType = .emailAddress; capitalization = .none; correction = .no
        case "number": keyboard = .numberPad
        case "decimal": keyboard = .decimalPad
        case "phone": keyboard = .phonePad; contentType = .telephoneNumber
        case "url":
            keyboard = .URL; contentType = .URL; capitalization = .none; correction = .no
        case "search": keyboard = .webSearch
        default: keyboard = .default
        }
        if let field {
            MobileFormChrome.setPlaceholder(field, text: node.placeholder, color: currentChrome.placeholderColor)
            field.isSecureTextEntry = node.secure == true
            field.keyboardType = keyboard
            field.textContentType = node.secure == true ? .password : contentType
            field.autocapitalizationType = node.secure == true ? .none : capitalization
            field.autocorrectionType = node.secure == true ? .no : correction
            field.returnKeyType = node.keyboard == "search" ? .search : .done
            field.isEnabled = enabled
            field.accessibilityLabel = label
            field.accessibilityHint = node.accessibilityHint
            field.textColor = customTextColor ?? currentChrome.textColor
            field.keyboardAppearance = MobileFormChrome.resolvedKeyboardAppearance(currentChrome, traits: traitCollection)
        }
        if let area {
            area.keyboardType = keyboard
            area.textContentType = contentType
            area.autocapitalizationType = capitalization
            area.autocorrectionType = correction
            area.isEditable = enabled
            area.isSelectable = enabled
            area.alpha = enabled ? 1 : 0.5
            area.accessibilityLabel = label
            area.accessibilityHint = node.accessibilityHint
            area.textColor = customTextColor ?? currentChrome.textColor
            area.keyboardAppearance = MobileFormChrome.resolvedKeyboardAppearance(currentChrome, traits: traitCollection)
            placeholderLabel.text = node.placeholder
            placeholderLabel.textColor = currentChrome.placeholderColor
            placeholderLabel.isHidden = !area.text.isEmpty
        }
    }

    /// Shows the app's value. Equal text keeps the caret; while the person
    /// edits, unsent text stays.
    func setValue(_ value: String) {
        if text == value {
            dirty = false
            return
        }
        let editing = field?.isFirstResponder == true || area?.isFirstResponder == true
        if editing && dirty { return }
        if let field {
            let caret = field.selectedTextRange.map { field.offset(from: field.beginningOfDocument, to: $0.start) }
            field.text = value
            if editing, let caret, let position = field.position(from: field.beginningOfDocument, offset: Swift.min(caret, value.count)) {
                field.selectedTextRange = field.textRange(from: position, to: position)
            }
        }
        if let area {
            let range = area.selectedRange
            area.text = value
            if editing {
                area.selectedRange = NSRange(location: Swift.min(range.location, (value as NSString).length), length: 0)
            }
            placeholderLabel.isHidden = !value.isEmpty
        }
        dirty = false
    }

    /// Marks the text edited and restarts the change action's pause.
    @objc func textChanged() {
        dirty = true
        placeholderLabel.isHidden = !(area?.text.isEmpty ?? true)
        guard hasChangeAction else { return }
        changeTimer?.invalidate()
        changeTimer = Timer.scheduledTimer(withTimeInterval: Self.changeDelay, repeats: false) { [weak self] _ in
            self?.sendChange()
        }
    }

    /// Sends a pending change now, as leaving the field does.
    func sendChange() {
        guard let timer = changeTimer else { return }
        timer.invalidate()
        changeTimer = nil
        dirty = false
        onChange?(text)
    }

    @objc func submit() {
        if !hasSubmitAction {
            sendChange()
            return
        }
        changeTimer?.invalidate()
        changeTimer = nil
        dirty = false
        onSubmit?(text)
    }

    func cancelPending() {
        changeTimer?.invalidate()
        changeTimer = nil
    }

    func markUnsent() {
        dirty = true
    }

    func markSent(matching sent: String) {
        if text == sent { dirty = false }
    }

    /// The replacement for range that fits what the rest of current keeps,
    /// by mobileViewFitText, or nil when string already fits. Go counts
    /// maxLength in runes, which are Unicode scalars here.
    func fitted(_ current: String, replacing range: NSRange, with string: String) -> String? {
        let text = current as NSString
        guard range.location != NSNotFound, NSMaxRange(range) <= text.length else { return nil }
        let kept = text.replacingCharacters(in: range, with: "")
        let room = maxLength > 0 ? Swift.max(0, maxLength - kept.unicodeScalars.count) : -1
        let fit = mobileViewFitText(string, multiline: isMultiline, maxScalars: room,
                                    maxBytes: Swift.max(0, mobileViewTextMaxBytes - kept.utf8.count))
        return fit == string ? nil : fit
    }

    /// Lets an edit through when it fits; otherwise puts in what fits.
    private func change(_ range: NSRange, with string: String) -> Bool {
        guard let fit = fitted(text, replacing: range, with: string) else { return true }
        if fit.isEmpty && range.length == 0 { return false }
        let next = (text as NSString).replacingCharacters(in: range, with: fit)
        let caret = range.location + (fit as NSString).length
        if let field {
            field.text = next
            if let position = field.position(from: field.beginningOfDocument, offset: caret) {
                field.selectedTextRange = field.textRange(from: position, to: position)
            }
        }
        if let area {
            area.text = next
            area.selectedRange = NSRange(location: caret, length: 0)
        }
        textChanged()
        return false
    }

    func textField(_ textField: UITextField, shouldChangeCharactersIn range: NSRange, replacementString string: String) -> Bool {
        change(range, with: string)
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        submit()
        textField.resignFirstResponder()
        return false
    }

    func textFieldDidEndEditing(_ textField: UITextField) { sendChange() }

    func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText text: String) -> Bool {
        change(range, with: text)
    }

    func textViewDidChange(_ textView: UITextView) { textChanged() }

    func textViewDidEndEditing(_ textView: UITextView) { sendChange() }

    override var keyCommands: [UIKeyCommand]? {
        let command = UIKeyCommand(input: "\r", modifierFlags: .command, action: #selector(submit))
        command.discoverabilityTitle = "Submit"
        return [command]
    }
}

// MARK: Sliders

/// A UISlider that snaps to its step, sends its value when the drag ends
/// and moves by one step for VoiceOver's adjust gestures.
final class MobileViewSlider: UISlider {
    var step: Double = 0
    var onCommit: ((Double) -> Void)?
    private var lastSent: Double?

    override init(frame: CGRect) {
        super.init(frame: frame)
        isContinuous = true
        addTarget(self, action: #selector(moved), for: .valueChanged)
        addTarget(self, action: #selector(released), for: [.touchUpInside, .touchUpOutside])
        addTarget(self, action: #selector(cancelled), for: .touchCancel)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(_ node: MobileViewNode, label: String?) {
        let lower = node.min ?? 0, upper = node.max ?? 0
        step = node.step ?? 0
        minimumValue = Float(lower)
        maximumValue = Float(upper)
        isEnabled = node.disabled != true
        if let hex = node.tintHex { minimumTrackTintColor = MobileViewTreeHost.color(hex: hex) }
        accessibilityLabel = label
        accessibilityHint = node.accessibilityHint
        let value = mobileViewSnapSlider(node.sliderValue ?? 0, min: lower, max: upper, step: step)
        lastSent = value
        if !isTracking && Double(self.value) != value {
            setValue(Float(value), animated: false)
        }
    }

    private var snapped: Double {
        mobileViewSnapSlider(Double(value), min: Double(minimumValue), max: Double(maximumValue), step: step)
    }

    @objc private func moved() {
        if step > 0 { value = Float(snapped) }
    }

    @objc private func released() { commit() }

    @objc private func cancelled() {
        if let lastSent { setValue(Float(lastSent), animated: true) }
    }

    private func commit() {
        let value = snapped
        guard value != lastSent else { return }
        lastSent = value
        onCommit?(value)
    }

    private func adjust(by direction: Double) {
        guard isEnabled else { return }
        let span = Double(maximumValue - minimumValue)
        let delta = step > 0 ? step : span / 10
        setValue(Float(Double(value) + direction * delta), animated: true)
        moved()
        commit()
    }

    override func accessibilityIncrement() { adjust(by: 1) }
    override func accessibilityDecrement() { adjust(by: -1) }

    override var accessibilityValue: String? {
        get { mobileViewNumber(snapped) }
        set { super.accessibilityValue = newValue }
    }
}

// MARK: Pickers

/// A segmented control, or a menu button that lists the options, choosing
/// one sends its value.
final class MobileViewPicker: UIView {
    let segments: UISegmentedControl?
    let menuButton: UIButton?
    private var options: [MobileViewPickerOption] = []
    private var selected: String?
    var onPick: ((String) -> Void)?

    init(menu: Bool) {
        if menu {
            var config = UIButton.Configuration.gray()
            config.image = UIImage(systemName: "chevron.up.chevron.down")
            config.imagePlacement = .trailing
            config.imagePadding = 6
            config.preferredSymbolConfigurationForImage = UIImage.SymbolConfiguration(scale: .small)
            let button = UIButton(configuration: config)
            button.showsMenuAsPrimaryAction = true
            button.contentHorizontalAlignment = .leading
            menuButton = button
            segments = nil
        } else {
            segments = UISegmentedControl()
            menuButton = nil
        }
        super.init(frame: .zero)
        let control: UIView = segments ?? menuButton!
        control.translatesAutoresizingMaskIntoConstraints = false
        addSubview(control)
        NSLayoutConstraint.activate([
            control.topAnchor.constraint(equalTo: topAnchor),
            control.leadingAnchor.constraint(equalTo: leadingAnchor),
            control.trailingAnchor.constraint(equalTo: trailingAnchor),
            control.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        segments?.addTarget(self, action: #selector(segmentChanged), for: .valueChanged)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(_ node: MobileViewNode, label: String?) {
        let nextOptions = node.options ?? []
        let enabled = node.disabled != true
        if let segments {
            if nextOptions != options {
                segments.removeAllSegments()
                for (i, option) in nextOptions.enumerated() {
                    segments.insertSegment(withTitle: option.label, at: i, animated: false)
                }
            }
            segments.selectedSegmentIndex = nextOptions.firstIndex { $0.value == node.selected } ?? UISegmentedControl.noSegment
            segments.isEnabled = enabled
            if let hex = node.tintHex { segments.selectedSegmentTintColor = MobileViewTreeHost.color(hex: hex) }
            segments.accessibilityLabel = label
            segments.accessibilityHint = node.accessibilityHint
        }
        options = nextOptions
        selected = node.selected
        if let menuButton {
            var config = menuButton.configuration ?? .gray()
            config.title = nextOptions.first { $0.value == node.selected }?.label ?? "Choose…"
            if let hex = node.tintHex { config.baseForegroundColor = MobileViewTreeHost.color(hex: hex) }
            menuButton.configuration = config
            menuButton.isEnabled = enabled
            menuButton.menu = UIMenu(title: label ?? "", children: nextOptions.map { option in
                UIAction(title: option.label, state: option.value == node.selected ? .on : .off) { [weak self] _ in
                    self?.choose(option.value)
                }
            })
            menuButton.accessibilityLabel = label
            menuButton.accessibilityValue = config.title
            menuButton.accessibilityHint = node.accessibilityHint
        }
    }

    @objc private func segmentChanged() {
        guard let segments, segments.selectedSegmentIndex >= 0, segments.selectedSegmentIndex < options.count else { return }
        choose(options[segments.selectedSegmentIndex].value)
    }

    private func choose(_ value: String) {
        guard value != selected else { return }
        selected = value
        onPick?(value)
    }
}

// MARK: Grids

/// Lays its children out in rows of equal columns: a fixed count, or as
/// many columns of at least minItemWidth as fit. Rows are horizontal stacks
/// that fill equally inside a vertical stack, so each row is as tall as its
/// tallest child and Auto Layout sizes every cell. An adaptive grid
/// regroups its rows when its width changes the column count.
final class MobileViewGridView: UIView {
    private(set) var columns = 0
    private(set) var minItemWidth: CGFloat = 0
    private(set) var columnSpacing: CGFloat = 0
    private(set) var items: [UIView] = []
    private(set) var shownColumns = 0
    private let rows = UIStackView()

    override init(frame: CGRect) {
        super.init(frame: frame)
        rows.axis = .vertical
        rows.alignment = .fill
        rows.translatesAutoresizingMaskIntoConstraints = false
        addSubview(rows)
        NSLayoutConstraint.activate([
            rows.topAnchor.constraint(equalTo: topAnchor),
            rows.leadingAnchor.constraint(equalTo: leadingAnchor),
            rows.trailingAnchor.constraint(equalTo: trailingAnchor),
            rows.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(_ node: MobileViewNode) {
        let nextColumns = node.columns ?? 0
        let nextMin = CGFloat(node.minItemWidth ?? 0)
        let nextColumnSpacing = CGFloat(node.columnSpacing ?? node.spacing ?? 0)
        rows.spacing = CGFloat(node.spacing ?? 0)
        if nextColumns != columns || nextMin != minItemWidth || nextColumnSpacing != columnSpacing {
            columns = nextColumns
            minItemWidth = nextMin
            columnSpacing = nextColumnSpacing
            regroup()
        }
    }

    /// Shows views as the grid's cells, in order.
    func setItems(_ views: [UIView]) {
        guard views.count != items.count || zip(views, items).contains(where: { $0 !== $1 }) else { return }
        items = views
        regroup()
    }

    func columnCount(for width: CGFloat) -> Int {
        if columns > 0 { return columns }
        guard minItemWidth > 0, width > 0 else { return Swift.max(1, items.count) }
        return Swift.max(1, Int((width + columnSpacing) / (minItemWidth + columnSpacing)))
    }

    private func regroup() {
        let cols = columnCount(for: bounds.width)
        shownColumns = cols
        for row in rows.arrangedSubviews {
            rows.removeArrangedSubview(row)
            row.removeFromSuperview()
        }
        var index = 0
        while index < items.count {
            let row = UIStackView()
            row.axis = .horizontal
            row.alignment = .fill
            row.distribution = .fillEqually
            row.spacing = columnSpacing
            for slot in 0..<cols {
                if index + slot < items.count {
                    let item = items[index + slot]
                    item.translatesAutoresizingMaskIntoConstraints = false
                    row.addArrangedSubview(item)
                } else {
                    // Keeps the last row's cells the same width as the others.
                    let filler = UIView()
                    filler.isAccessibilityElement = false
                    filler.isUserInteractionEnabled = false
                    row.addArrangedSubview(filler)
                }
            }
            if columns <= 0, minItemWidth > 0, let first = row.arrangedSubviews.first {
                let least = first.widthAnchor.constraint(greaterThanOrEqualToConstant: minItemWidth)
                least.priority = .defaultHigh
                least.isActive = true
            }
            rows.addArrangedSubview(row)
            index += cols
        }
        invalidateIntrinsicContentSize()
    }

    override func layoutSubviews() {
        if columns <= 0, columnCount(for: bounds.width) != shownColumns {
            regroup()
        }
        super.layoutSubviews()
    }
}
#endif
