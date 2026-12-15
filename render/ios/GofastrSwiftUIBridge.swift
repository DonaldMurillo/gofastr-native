#if canImport(UIKit) && canImport(SwiftUI)
import SwiftUI
import UIKit

/// What a SwiftUI component body may use besides its props.
struct MobileSwiftUIComponentContext {
    /// Whether the renderer asked for the compact presentation.
    let compact: Bool
    private let send: (String) -> Void

    init(compact: Bool, emit: @escaping (String) -> Void) {
        self.compact = compact
        self.send = emit
    }

    /// Sends an event key the manifest declares. It always uses the newest
    /// emitter the renderer supplied and does nothing after disposal.
    func emit(_ key: String) { send(key) }
}

/// Hosts a SwiftUI view as a component extension's view (adapter API 2).
///
/// It decodes each payload as Props, so a generated wire type from
/// gofastr-native extension gen works directly, and re-renders the content
/// when the renderer sends a changed payload. The hosted view has a clear
/// background and sizes itself with Auto Layout from the SwiftUI content's
/// ideal size.
///
///	enum BadgeFactory: MobileComponentExtensionFactory {
///	    static let name = "example.badge/v1"
///	    static func capabilities() -> [String: String] { [name: "available"] }
///	    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
///	        try MobileSwiftUIComponentView(payload: payload, compact: compact, emit: emit) { (props: BadgeWire.Props, context) in
///	            Button("\(props.count) new") { context.emit("open") }
///	        }
///	    }
///	}
final class MobileSwiftUIComponentView<Props: Decodable, Content: View>: MobileComponentExtensionView {
    /// Observable props and emitter shared with the SwiftUI tree.
    final class State: ObservableObject {
        @Published var props: Props
        var emit: (String) -> Void

        init(props: Props, emit: @escaping (String) -> Void) {
            self.props = props
            self.emit = emit
        }
    }

    struct Root: View {
        @ObservedObject var state: State
        let compact: Bool
        let content: (Props, MobileSwiftUIComponentContext) -> Content

        var body: some View {
            content(state.props, MobileSwiftUIComponentContext(compact: compact) { [weak state] key in state?.emit(key) })
        }
    }

    private let state: State
    private let decoder: JSONDecoder
    private let hosting: UIHostingController<Root>
    private(set) var disposed = false

    var view: UIView { hosting.view }

    /// Decodes payload as Props and builds the hosted view. Throws when the
    /// payload does not decode, which the renderer shows as an unavailable
    /// component.
    init(payload: String, compact: Bool = false, emit: @escaping (String) -> Void, decoder: JSONDecoder = JSONDecoder(),
         @ViewBuilder content: @escaping (Props, MobileSwiftUIComponentContext) -> Content) throws {
        self.decoder = decoder
        state = State(props: try Self.decode(payload, decoder: decoder), emit: emit)
        hosting = UIHostingController(rootView: Root(state: state, compact: compact, content: content))
        hosting.sizingOptions = [.intrinsicContentSize]
        if #available(iOS 16.4, macCatalyst 16.4, *) {
            hosting.safeAreaRegions = []
        }
        hosting.view.backgroundColor = .clear
        hosting.view.translatesAutoresizingMaskIntoConstraints = false
        hosting.view.setContentHuggingPriority(.defaultHigh, for: .vertical)
        hosting.view.setContentCompressionResistancePriority(.required, for: .vertical)
    }

    /// The props the view shows now.
    var props: Props { state.props }

    func update(payload: String, emit: @escaping (String) -> Void) throws {
        guard !disposed else { return }
        let props = try Self.decode(payload, decoder: decoder)
        state.emit = emit
        state.props = props
        hosting.view.invalidateIntrinsicContentSize()
    }

    func dispose() {
        guard !disposed else { return }
        disposed = true
        state.emit = { _ in }
        hosting.view.removeFromSuperview()
    }

    private static func decode(_ payload: String, decoder: JSONDecoder) throws -> Props {
        guard !payload.isEmpty, payload.utf8.count <= MobileComponent.maximumPayloadBytes else {
            throw MobileComponentFailure.invalidPayload
        }
        return try decoder.decode(Props.self, from: Data(payload.utf8))
    }
}
#endif
