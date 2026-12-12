import Foundation
import UIKit
import WebKit

extension GofastrServiceRunner: GofastrWebViewServicePerforming {}

public final class GofastrWebViewServices: NSObject, WKScriptMessageHandlerWithReply {
    private enum NavigationState {
        case ready
        case provisional(WKNavigation?)
    }

    private var navigationState = NavigationState.ready
    private weak var presenter: UIViewController?
    private weak var webView: WKWebView?
    private let origin: URL
    private let session: GofastrWebViewServiceSession
    private var pendingRoute: String?

    public init(presenter: UIViewController, origin: URL) {
        self.presenter = presenter
        self.origin = origin
        self.session = GofastrWebViewServiceSession(
            origin: GofastrServiceOrigin(url: origin),
            capabilitiesProvider: { GofastrServiceRunner.capabilities() }
        )
        super.init()
    }

    public func attach(_ webView: WKWebView) {
        self.webView = webView
        guard let presenter else { return }
        let runner = GofastrServiceRunner(presenter: presenter, openRoute: { [weak self] route in
            self?.open(route) ?? false
        })
        session.attach(runner: runner, currentURL: { [weak self] in self?.webView?.url })
    }

    public var currentGeneration: Int {
        session.currentGeneration
    }

    var messageGeneration: Int? {
        guard case .ready = navigationState else { return nil }
        return currentGeneration
    }

    func beginProvisionalNavigation(_ navigation: WKNavigation?) {
        navigationState = .provisional(navigation)
        navigationStarted()
    }

    func endProvisionalNavigation(_ navigation: WKNavigation?) {
        guard case let .provisional(pending) = navigationState, pending === navigation else { return }
        session.advanceGeneration()
        navigationState = .ready
    }

    public func observeGoReply(_ replyJSON: String, generation: Int? = nil) -> String {
        session.observeGoReply(replyJSON, expectedGeneration: generation)
    }

    public func navigationStarted() {
        session.navigationStarted()
    }

    public func navigationFinished() {
        guard let route = pendingRoute else { return }
        pendingRoute = nil
        _ = open(route)
    }

    private func open(_ route: String) -> Bool {
        guard GofastrServiceOrigin(url: origin).destination(route) != nil, let webView else { return false }
        guard webView.url != nil, !webView.isLoading else {
            pendingRoute = route
            return true
        }
        webView.callAsyncJavaScript("if (window.__gofastr && typeof window.__gofastr.navigate === 'function') { await window.__gofastr.navigate(route); return true; } return false;",
            arguments: ["route": route], in: nil, in: .page) { _ in }
        return true
    }

    public func userContentController(_ userContentController: WKUserContentController,
                                     didReceive message: WKScriptMessage,
                                     replyHandler: @escaping (Any?, String?) -> Void) {
        guard messageGeneration != nil else {
            replyHandler(nil, "The screen is changing.")
            return
        }
        let source = message.frameInfo.securityOrigin
        session.handle(
            mainFrame: message.frameInfo.isMainFrame,
            scheme: source.protocol,
            host: source.host,
            port: source.port,
            body: message.body,
            replyHandler: replyHandler
        )
    }
}
