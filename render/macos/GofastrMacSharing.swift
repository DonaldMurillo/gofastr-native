import AppKit

struct MacShareRequest: Decodable {
    let title: String?
    let text: String?
    let hasAttachments: Bool

    private enum CodingKeys: String, CodingKey { case title, text, files }

    init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        title = try fields.decodeIfPresent(String.self, forKey: .title)
        text = try fields.decodeIfPresent(String.self, forKey: .text)
        if fields.contains(.files), try !fields.decodeNil(forKey: .files) {
            hasAttachments = try !fields.nestedUnkeyedContainer(forKey: .files).isAtEnd
        } else {
            hasAttachments = false
        }
    }

    var validText: String? {
        guard let text, !text.isEmpty, text.utf8.count <= 64 << 10, !text.utf8.contains(0) else { return nil }
        if let title {
            guard title.utf8.count <= 200,
                  !title.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) else { return nil }
        }
        return text
    }
}

/// One native chooser for the foreground pane. Retain its weak AppKit
/// delegates until a result, owner loss, or the deadline.
final class MacTextShare {
    typealias Present = (NSSharingServicePicker, NSView) -> Void

    private let timeout: TimeInterval
    private let present: Present
    private var task: MacTextShareTask?

    init(timeout: TimeInterval = 30, present: @escaping Present = { picker, anchor in
        let bounds = anchor.visibleRect
        let rect = NSRect(x: bounds.midX, y: anchor.isFlipped ? bounds.minY : bounds.maxY, width: 1, height: 1)
        picker.show(relativeTo: rect, of: anchor, preferredEdge: anchor.isFlipped ? .maxY : .minY)
    }) {
        self.timeout = timeout
        self.present = present
    }

    func show(_ request: MacShareRequest, on anchor: NSView, done: @escaping (MacServiceOutcome) -> Void) {
        guard let owner = anchor.window, owner.isVisible, !anchor.isHiddenOrHasHiddenAncestor,
              !anchor.visibleRect.isEmpty else { return done(.ownerLost) }
        guard !request.hasAttachments else {
            return done(.init(status: .unsupported, message: "AppKit sharing supports text."))
        }
        guard let text = request.validText, task == nil else {
            return done(.init(status: .failed, message: "Could not open the text sharing chooser."))
        }
        let task = MacTextShareTask(text: text, title: request.title, owner: owner) { [weak self] outcome in
            self?.task = nil
            done(outcome)
        }
        self.task = task
        task.show(on: anchor, timeout: timeout, present: present)
    }

    func ownerLost(_ owner: NSWindow) {
        guard let task, task.owner === owner else { return }
        task.finish(.ownerLost, closePicker: true)
    }
}

private final class MacTextShareTask: NSObject, NSSharingServicePickerDelegate, NSSharingServiceDelegate {
    weak var owner: NSWindow?
    private let picker: NSSharingServicePicker
    private let title: String?
    private var service: NSSharingService?
    private var deadline: Timer?
    private var done: ((MacServiceOutcome) -> Void)?

    init(text: String, title: String?, owner: NSWindow, done: @escaping (MacServiceOutcome) -> Void) {
        picker = NSSharingServicePicker(items: [text as NSString])
        self.title = title
        self.owner = owner
        self.done = done
        super.init()
    }

    func show(on anchor: NSView, timeout: TimeInterval, present: MacTextShare.Present) {
        picker.delegate = self
        let deadline = Timer(timeInterval: timeout, repeats: false) { [weak self] _ in
            self?.finish(.init(status: .failed, message: "The share handoff could not be confirmed."), closePicker: true)
        }
        self.deadline = deadline
        RunLoop.main.add(deadline, forMode: .common)
        present(picker, anchor)
    }

    func finish(_ outcome: MacServiceOutcome, closePicker: Bool = false) {
        guard let done else { return }
        self.done = nil
        deadline?.invalidate()
        picker.delegate = nil
        if service?.delegate === self { service?.delegate = nil }
        // AppKit can call didChoose while closing the picker.
        if closePicker { picker.close() }
        done(outcome)
    }

    func sharingServicePicker(_ picker: NSSharingServicePicker, delegateFor sharingService: NSSharingService) -> NSSharingServiceDelegate? {
        guard done != nil, picker === self.picker, service == nil || service === sharingService else { return nil }
        service = sharingService
        return self
    }

    func sharingServicePicker(_ picker: NSSharingServicePicker, didChoose service: NSSharingService?) {
        guard done != nil, picker === self.picker else { return }
        if let service, self.service == nil {
            self.service = service
        } else if service == nil, self.service == nil {
            finish(.init(status: .cancelled, message: "Sharing cancelled."))
        }
    }

    func sharingService(_ sharingService: NSSharingService, willShareItems items: [Any]) {
        guard done != nil, service === sharingService, let title, !title.isEmpty else { return }
        sharingService.subject = title
    }

    func sharingService(_ sharingService: NSSharingService, sourceWindowForShareItems items: [Any],
                        sharingContentScope: UnsafeMutablePointer<NSSharingService.SharingContentScope>) -> NSWindow? {
        done != nil && service === sharingService ? owner : nil
    }

    func sharingService(_ sharingService: NSSharingService, didShareItems items: [Any]) {
        guard service === sharingService else { return }
        finish(.init(status: .completed, message: "Text handed to the sharing service."))
    }

    func sharingService(_ sharingService: NSSharingService, didFailToShareItems items: [Any], error: Error) {
        guard service === sharingService else { return }
        let reported = error as NSError
        if reported.domain == NSCocoaErrorDomain, reported.code == NSUserCancelledError {
            finish(.init(status: .cancelled, message: "Sharing cancelled."))
        } else {
            finish(.init(status: .failed, message: "The sharing service could not accept the text."))
        }
    }
}
