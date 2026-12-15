import Foundation

/// Renderer services for compiled Swift adapters (adapter API 2): events to
/// Go and, with UIKit, the renderer's appearance, haptics and view
/// identifiers.
enum MobileExtensionHost {
    /// The largest event payload, matching extension.MaxServiceResult in Go.
    static let maximumEventPayloadBytes = 64 * 1024

    private static let lock = NSLock()
    private static var sink: (token: UUID, send: (String, String) -> Bool)?

    /// Sends one event from a compiled extension to Go, where
    /// AppEvents.SubscribeExtension(extensionName) receives it. extensionName
    /// must be the library's manifest name and payload one JSON object of at
    /// most 64 KiB. Callable from any thread; the event is sent on the main
    /// thread.
    ///
    /// Returns false when the event cannot be sent: the payload is not a JSON
    /// object, it is too large, or no Go connection accepts app events. True
    /// means the event was queued, not that Go received it: Go drops events
    /// for names it has not registered and, when a subscriber falls behind,
    /// its oldest pending events.
    @discardableResult
    static func emitEvent(extensionName: String, payload: String) -> Bool {
        guard validEvent(extensionName: extensionName, payload: payload) else { return false }
        lock.lock()
        let current = sink
        lock.unlock()
        guard let current else { return false }
        if Thread.isMainThread {
            return current.send(extensionName, payload)
        }
        DispatchQueue.main.async { _ = current.send(extensionName, payload) }
        return true
    }

    /// Encodes value with sorted keys and sends it as emitEvent does.
    @discardableResult
    static func emitEvent<T: Encodable>(extensionName: String, encodable value: T) -> Bool {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        guard let data = try? encoder.encode(value) else { return false }
        return emitEvent(extensionName: extensionName, payload: String(decoding: data, as: UTF8.self))
    }

    /// Whether an event would pass the renderer's checks; Go checks again.
    static func validEvent(extensionName: String, payload: String) -> Bool {
        guard !extensionName.isEmpty, extensionName.utf8.count <= 85, !payload.isEmpty,
              payload.utf8.count <= maximumEventPayloadBytes,
              (try? JSONSerialization.jsonObject(with: Data(payload.utf8))) is [String: Any] else {
            return false
        }
        return true
    }

    /// Connects events to the host's Go connection. The host calls this once
    /// its connection accepts app events and passes the token to
    /// uninstallEventSink when the connection closes.
    static func installEventSink(_ send: @escaping (String, String) -> Bool) -> UUID {
        let token = UUID()
        lock.lock()
        sink = (token, send)
        lock.unlock()
        return token
    }

    /// Disconnects the sink token installed, if it is still the current one.
    static func uninstallEventSink(_ token: UUID) {
        lock.lock()
        if sink?.token == token { sink = nil }
        lock.unlock()
    }
}

#if canImport(UIKit)
import UIKit

extension MobileExtensionHost {
    /// System feedback patterns for haptic.
    enum Haptic {
        case light, medium, heavy, rigid, soft, selection, success, warning, error
    }

    /// Whether traits, by default the current ones, use the dark appearance.
    static func isDark(_ traits: UITraitCollection = .current) -> Bool {
        traits.userInterfaceStyle == .dark
    }

    /// Body text colour; dynamic, so it follows light and dark changes.
    static var ink: UIColor { .label }

    /// Secondary text colour.
    static var muted: UIColor { .secondaryLabel }

    /// Screen background colour.
    static var background: UIColor { .systemBackground }

    /// Accent colour the renderer uses for actions.
    static var accent: UIColor { MobileAppearance.accent }

    /// Plays system haptic feedback. Main thread; does nothing on hardware
    /// without a haptic engine.
    static func haptic(_ feedback: Haptic) {
        precondition(Thread.isMainThread)
        switch feedback {
        case .light: UIImpactFeedbackGenerator(style: .light).impactOccurred()
        case .medium: UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        case .heavy: UIImpactFeedbackGenerator(style: .heavy).impactOccurred()
        case .rigid: UIImpactFeedbackGenerator(style: .rigid).impactOccurred()
        case .soft: UIImpactFeedbackGenerator(style: .soft).impactOccurred()
        case .selection: UISelectionFeedbackGenerator().selectionChanged()
        case .success: UINotificationFeedbackGenerator().notificationOccurred(.success)
        case .warning: UINotificationFeedbackGenerator().notificationOccurred(.warning)
        case .error: UINotificationFeedbackGenerator().notificationOccurred(.error)
        }
    }

    /// Gives a view a stable identifier for UI automation and accessibility
    /// tools, as ExtensionHost.identifyView does on Android.
    static func identify(_ view: UIView, _ identifier: String) {
        view.accessibilityIdentifier = identifier
    }
}
#endif
