import AppKit

// The supported subset of nativeui.ServiceRequest. Go validates the full
// request and admits exactly one operation before it reaches this adapter.
struct MacServiceRequest: Decodable {
    struct Clipboard: Decodable {
        let operation: String?
        let text: String?
    }

    struct OpenURL: Decodable {
        let url: String
    }

    let clipboard: Clipboard?
    let openURL: OpenURL?
    let share: MacShareRequest?
    let print: MacPrintRequest?

    init(clipboard: Clipboard? = nil, openURL: OpenURL? = nil, share: MacShareRequest? = nil, print: MacPrintRequest? = nil) {
        self.clipboard = clipboard
        self.openURL = openURL
        self.share = share
        self.print = print
    }
}

struct MacServiceOutcome {
    enum Status: String { case completed, cancelled, denied, failed, unsupported }

    let status: Status
    let message: String
    var clipboardText: String? = nil

    static let ownerLost = Self(status: .cancelled, message: "The window that requested the service closed or became unavailable.")

    var wire: [String: Any] {
        var result: [String: Any] = ["status": status.rawValue, "message": message]
        if let clipboardText { result["clipboard"] = ["text": clipboardText] }
        return result
    }
}

struct MacDesktopServices {
    private static let clipboardTextLimit = 64 << 10

    // Resolve the general pasteboard only when an admitted operation needs it.
    var pasteboard: () -> NSPasteboard = { .general }
    var openURL: (URL) -> Bool = { NSWorkspace.shared.open($0) }

    func perform(_ request: MacServiceRequest) -> MacServiceOutcome {
        switch (request.clipboard, request.openURL, request.share, request.print) {
        case (let clipboard?, nil, nil, nil):
            return clipboardOutcome(clipboard)
        case (nil, let request?, nil, nil):
            guard let target = webURL(request.url) else {
                return MacServiceOutcome(status: .failed, message: "The web URL is invalid.")
            }
            return openURL(target)
                ? MacServiceOutcome(status: .completed, message: "Link handed to macOS.")
                : MacServiceOutcome(status: .failed, message: "macOS could not hand off this link.")
        case (nil, nil, _, nil), (nil, nil, nil, _):
            return MacServiceOutcome(status: .unsupported, message: "This service is unavailable on AppKit.")
        default:
            return MacServiceOutcome(status: .failed, message: "The device service request is invalid.")
        }
    }

    private func clipboardOutcome(_ request: MacServiceRequest.Clipboard) -> MacServiceOutcome {
        let text = request.text ?? ""
        switch request.operation ?? "" {
        case "read" where text.isEmpty:
            guard let data = pasteboard().data(forType: .string), data.count <= Self.clipboardTextLimit,
                  !data.contains(0) else {
                return MacServiceOutcome(status: .failed, message: "Could not read supported text from the clipboard.")
            }
            let text = String(decoding: data, as: UTF8.self)
            // Reject bytes the decoder would have repaired with replacement characters.
            guard text.utf8.elementsEqual(data) else {
                return MacServiceOutcome(status: .failed, message: "The clipboard text is not valid UTF-8.")
            }
            return MacServiceOutcome(status: .completed, message: "Read text from the clipboard.", clipboardText: text)
        case "", "write":
            guard text.utf8.count <= Self.clipboardTextLimit, !text.utf8.contains(0) else { break }
            let board = pasteboard()
            let before = board.changeCount
            guard board.clearContents() != before, text.isEmpty || board.setString(text, forType: .string) else {
                return MacServiceOutcome(status: .failed, message: "Could not write to the clipboard.")
            }
            return MacServiceOutcome(status: .completed, message: text.isEmpty ? "Clipboard cleared." : "Copied to the clipboard.")
        default:
            break
        }
        return MacServiceOutcome(status: .failed, message: "The clipboard request is invalid.")
    }

    // device/links validates the admitted URL. Check the Foundation target
    // as well, since URLComponents can repair invalid input and rewrite hosts.
    private func webURL(_ value: String) -> URL? {
        guard value.utf8.count <= 2048, !value.contains("\\"),
              !value.unicodeScalars.contains(where: { $0.properties.isWhitespace || CharacterSet.controlCharacters.contains($0) }),
              value.range(of: "%(?![a-fA-F0-9]{2})", options: .regularExpression) == nil,
              let parts = URLComponents(string: value), let scheme = parts.scheme?.lowercased(),
              scheme == "http" || scheme == "https", parts.user == nil, parts.password == nil,
              let host = parts.encodedHost, !host.isEmpty, let separator = value.range(of: "://") else { return nil }
        let authority = value[separator.upperBound...].prefix { !"/?#".contains($0) }
        guard authority.hasPrefix(host) else { return nil }
        let suffix = authority.dropFirst(host.count)
        if !suffix.isEmpty {
            guard suffix.first == ":", suffix.dropFirst().utf8.allSatisfy({ (48...57).contains($0) }),
                  let port = parts.port, (1...65535).contains(port) else { return nil }
        }
        return parts.url
    }
}
