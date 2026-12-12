import ContactsUI
import SafariServices
import WebKit
import XCTest

let appScheme = "gofastr"
let appOrigin = "gofastr://app"

func FixtureStart(_ directory: String, _ origin: String, _ error: inout NSError?) -> Bool {
    origin == appOrigin
}

private let callsLock = NSLock()
private var calls: [String] = []
private var releaseForm = DispatchSemaphore(value: 0)

func FixtureBridge(_ message: String) -> String {
    let formGate = callsLock.withLock {
        calls.append(message)
        return releaseForm
    }
    let service: [String: Any]
    switch message {
    case "info", "next": service = ["deviceInfo": ["operation": "info"]]
    case "battery": service = ["deviceInfo": ["operation": "battery"]]
    case "network", "calendar", "location": service = [message: ["operation": "status"]]
    case "picker", "replacement": service = ["contacts": ["multiple": false, "fields": ["phone"]]]
    case "browser": service = ["browser": ["url": "https://example.invalid/", "dismissLabel": "close"]]
    case "retire": return #"{"status":200,"iosService":{"serviceId":"picker"}}"#
    case "form", "delayed-form":
        if message == "delayed-form", formGate.wait(timeout: .now() + 10) != .success {
            return #"{"error":"timeout"}"#
        }
        let html = Data("<body>Form saved</body>".utf8).base64EncodedString()
        return #"{"navigate":true,"url":"gofastr://app/saved","status":200,"headers":[["Content-Type","text/html"]],"body":"\#(html)"}"#
    default: return #"{"error":"unexpected call"}"#
    }
    let request = service.merging(["id": "svc"]) { first, _ in first }
    let admission: [String: Any] = ["serviceId": message, "service": request]
    let body = try! JSONSerialization.data(withJSONObject: admission)
    let reply: [String: Any] = ["status": 200, "body": body.base64EncodedString(), "iosService": admission]
    return String(decoding: try! JSONSerialization.data(withJSONObject: reply), as: UTF8.self)
}

final class GoSchemeHandler: NSObject, WKURLSchemeHandler {
    private(set) var held: WKURLSchemeTask?

    func webView(_ webView: WKWebView, start task: WKURLSchemeTask) {
        switch task.request.url?.path {
        case "/hold": held = task
        case "/abort": task.didFailWithError(URLError(.cancelled))
        default: respond(to: task)
        }
    }

    func release(cancel: Bool) throws {
        let task = try XCTUnwrap(held)
        held = nil
        if cancel {
            task.didFailWithError(URLError(.cancelled))
        } else {
            respond(to: task)
        }
    }

    private func respond(to task: WKURLSchemeTask) {
        let url = task.request.url!
        let page = """
        <!doctype html><body><main></main><script>
        \(webViewScripts)
        const go = message => webkit.messageHandlers.gofastr.postMessage(message);
        const native = message => webkit.messageHandlers.gofastrServices.postMessage(message);
        const outcome = promise => promise.then(value => value, error => error.message);
        async function admit(name) {
          const reply = JSON.parse(await go(name));
          if ('iosService' in reply) throw Error('Admission metadata leaked');
          const {serviceId, service} = JSON.parse(atob(reply.body));
          return {kind: 'perform', serviceId, request: service};
        }
        async function run(name) {
          const {serviceId, request} = await admit(name);
          const result = await new Promise(respond => {
            __gofastr_services.open({root: document.querySelector('main'), serviceId, request, respond});
            document.querySelector('[data-gfw-service-perform]').click();
          });
          await Promise.resolve();
          if (__gofastr_foreground.has() || document.querySelector('dialog')) throw Error('Service still active');
          return result;
        }
        </script></body>
        """
        task.didReceive(URLResponse(url: url, mimeType: "text/html", expectedContentLength: page.utf8.count, textEncodingName: "utf-8"))
        task.didReceive(Data(page.utf8))
        task.didFinish()
    }

    func webView(_ webView: WKWebView, stop task: WKURLSchemeTask) {
        if held === task { held = nil }
    }
}

@MainActor
final class WebViewTests: XCTestCase {
    private let controller = GoWebViewController()
    private var window: UIWindow!
    private var webView: WKWebView!

    private func waitUntil(file: StaticString = #filePath, line: UInt = #line, _ ready: () -> Bool) async throws {
        let deadline = Date().addingTimeInterval(10)
        while !ready() {
            guard Date() < deadline else {
                XCTFail("Timed out waiting for WebKit or UIKit", file: file, line: line)
                throw URLError(.timedOut)
            }
            try await Task.sleep(nanoseconds: 10_000_000)
        }
    }

    override func setUp() async throws {
        callsLock.withLock {
            calls.removeAll()
            releaseForm = DispatchSemaphore(value: 0)
        }
        try await waitUntil { UIApplication.shared.applicationState == .active }
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        window = UIWindow(windowScene: scene)
        window.rootViewController = controller
        window.makeKeyAndVisible()
        webView = try XCTUnwrap(controller.view.subviews.compactMap { $0 as? WKWebView }.first)
        try await waitUntil { self.webView.url?.host == "app" && !self.webView.isLoading }
    }

    override func tearDown() async throws {
        controller.dismiss(animated: false)
        window?.isHidden = true
        window = nil
        webView = nil
    }

    private func script(_ body: String, _ arguments: [String: Any] = [:]) async throws -> Any? {
        let done = expectation(description: body)
        var answer: Result<Any, Error>?
        webView.callAsyncJavaScript(body, arguments: arguments, in: nil, in: .page) { result in
            answer = result
            done.fulfill()
        }
        await fulfillment(of: [done], timeout: 10)
        return try XCTUnwrap(answer).get()
    }

    private func check(_ expression: String, file: StaticString = #filePath, line: UInt = #line) async throws {
        let result = try await script("return \(expression);")
        XCTAssertEqual(result as? Bool, true, expression, file: file, line: line)
    }

    private func presented<Sheet: UIViewController>(_ type: Sheet.Type) async throws -> Sheet {
        try await waitUntil {
            guard let sheet = self.controller.presentedViewController as? Sheet else { return false }
            return sheet.viewIfLoaded?.window != nil && !sheet.isBeingPresented
        }
        return try XCTUnwrap(controller.presentedViewController as? Sheet)
    }

    func testNegotiatedSnapshotsReachPage() async throws {
        let result = try await script("""
        const {operations, capabilities} = await __gofastr_services.negotiate();
        if (capabilities['iap/v1'] !== 'unavailable' || operations['deviceinfo/v1'].join() !== 'info,battery' ||
            operations['network/v1'].join() !== 'status' || operations['browser/v1'].join() !== 'open' ||
            !operations['calendar/v1'].includes('status') || !operations['location/v1'].includes('status')) throw Error('Discovery mismatch');
        const results = [];
        for (const name of ['info','battery','network','calendar','location']) results.push(await run(name));
        return JSON.stringify(results);
        """)
        let json = try XCTUnwrap(result as? String)
        let results = try JSONDecoder().decode([MobileServiceResult].self, from: Data(json.utf8))
        guard results.count == 5 else { return XCTFail(json) }
        XCTAssertEqual(results.prefix(4).map(\.status), Array(repeating: "completed", count: 4), json)
        XCTAssertEqual(results[0].deviceInfo?.info?.platform, "ios")
        XCTAssertEqual(results[0].deviceInfo?.info?.osVersion, UIDevice.current.systemVersion)
        XCTAssertNotNil(results[1].deviceInfo?.battery)
        XCTAssertNotNil(results[2].network)
        XCTAssertNotNil(results[3].calendar?.authorization)
        if results[4].status == "completed" {
            XCTAssertNotNil(results[4].location?.permission)
        } else {
            XCTAssertTrue(["denied", "unsupported"].contains(results[4].status), json)
            XCTAssertNotNil(results[4].permission)
        }
    }

    func testPickerCancellationReleasesForegroundAndBrowserFinishes() async throws {
        _ = try await script("window.pending = run('picker');")
        weak var dismissed: CNContactPickerViewController?
        do {
            let picker = try await presented(CNContactPickerViewController.self)
            dismissed = picker
            try XCTUnwrap(picker.delegate).contactPickerDidCancel?(picker)
        }
        try await check("(await pending).status === 'cancelled'")
        XCTAssertNil(controller.presentedViewController)
        try await waitUntil { dismissed == nil }
        _ = try await script("window.pending = run('browser');")
        let browser = try await presented(SFSafariViewController.self)
        XCTAssertEqual(browser.dismissButtonStyle, .close)
        try XCTUnwrap(browser.delegate).safariViewControllerDidFinish?(browser)
        try await check("(await pending).status === 'completed'")
        XCTAssertNil(controller.presentedViewController)
        try await check("(await run('next')).deviceInfo.info.platform === 'ios'")
    }

    func testRetirementRejectsPendingPickerAndReplay() async throws {
        _ = try await script("window.request = await admit('picker'); window.pending = outcome(native(request));")
        let picker = try await presented(CNContactPickerViewController.self)
        try await check("(await native(await admit('info'))).status === 'failed'")
        XCTAssertTrue(controller.presentedViewController === picker)
        try await check("!('iosService' in JSON.parse(await go('retire')))")
        try await check("(await pending).includes('already settled')")
        try await waitUntil { self.controller.presentedViewController == nil }
        try await check("(await outcome(native(await admit('picker')))).includes('not admitted')")
        try await check("(await run('next')).status === 'completed'")
    }

    func testNavigationRevokesPickerAndUnusedAdmission() async throws {
        _ = try await script("window.pending = outcome(native(await admit('picker')));")
        let old = try await presented(CNContactPickerViewController.self)
        let delegate = try XCTUnwrap(old.delegate)
        let unused = try await script("return await admit('info');")
        let url = try XCTUnwrap(URL(string: appOrigin + "/new"))
        webView.load(URLRequest(url: url))
        try await waitUntil { self.webView.url == url && !self.webView.isLoading && self.controller.presentedViewController == nil }
        try await check("typeof window.pending === 'undefined'")
        let denied = try await script("return await outcome(native(unused));", ["unused": try XCTUnwrap(unused)])
        XCTAssertEqual(denied as? String, "Native service request was not admitted by the app.")
        _ = try await script("window.pending = run('replacement');")
        let replacement = try await presented(CNContactPickerViewController.self)
        delegate.contactPickerDidCancel?(old)
        XCTAssertTrue(controller.presentedViewController === replacement)
        try XCTUnwrap(replacement.delegate).contactPickerDidCancel?(replacement)
        try await check("(await pending).status === 'cancelled'")
        try await check("(await run('next')).status === 'completed'")
    }

    func testCurrentFormShowsReplyDocument() async throws {
        _ = try await script("void go('form');")
        try await waitUntil { self.webView.url?.path == "/saved" && !self.webView.isLoading }
        try await check("document.body.textContent === 'Form saved'")
    }

    private func holdNavigation() async throws -> GoSchemeHandler {
        let handler = try XCTUnwrap(webView.configuration.urlSchemeHandler(forURLScheme: appScheme) as? GoSchemeHandler)
        _ = try await script("window.outgoing = true;")
        webView.load(URLRequest(url: try XCTUnwrap(URL(string: appOrigin + "/hold"))))
        try await waitUntil { handler.held != nil && self.webView.isLoading }
        try await check("window.outgoing === true")
        return handler
    }

    func testProvisionalLoadBlocksOutgoingFormAndAdmissionUntilCommit() async throws {
        let handler = try await holdNavigation()
        let results = try await script("""
        window.form = outcome(go('delayed-form'));
        return [await outcome(admit('info')), await outcome(native({kind:'capabilities'}))];
        """)
        XCTAssertEqual(results as? [String], ["gofastr-native: refused", "The screen is changing."])
        let outgoingCalls = callsLock.withLock { calls }
        XCTAssertEqual(outgoingCalls, [])
        if !outgoingCalls.contains("delayed-form") {
            try await check("(await form) === 'gofastr-native: refused'")
        }
        try handler.release(cancel: false)
        try await waitUntil { self.webView.url?.path == "/hold" && !self.webView.isLoading }
        try await check("typeof window.outgoing === 'undefined'")
        let replay = try await script("""
        const request = {id:'svc', deviceInfo:{operation:'info'}};
        return await outcome(native({kind:'perform', serviceId:'info', request}));
        """)
        XCTAssertEqual(replay as? String, "Native service request was not admitted by the app.")
        releaseForm.signal()
        try await check("(await run('next')).deviceInfo.info.platform === 'ios'")
        try await check("location.pathname === '/hold'")
        XCTAssertEqual(callsLock.withLock { calls }, ["next"])
    }

    func testProvisionalCancellationRestoresBothBridgesWithoutOldAdmission() async throws {
        _ = try await script("window.unused = await admit('info');")
        let handler = try await holdNavigation()
        try await check("(await outcome(go('next'))) === 'gofastr-native: refused'")
        try await check("(await outcome(native({kind:'capabilities'}))) === 'The screen is changing.'")
        try handler.release(cancel: true)
        try await waitUntil { !self.webView.isLoading }
        try await check("window.outgoing === true && (await outcome(native(unused))).includes('not admitted')")
        try await check("(await run('next')).deviceInfo.info.platform === 'ios'")
        XCTAssertEqual(callsLock.withLock { calls }, ["info", "next"])
    }

    func testAbortedNavigationRejectsPendingServiceAndLateForm() async throws {
        _ = try await script("window.service = outcome(native(await admit('picker')));")
        _ = try await presented(CNContactPickerViewController.self)
        _ = try await script("window.form = outcome(go('delayed-form'));")
        try await waitUntil { callsLock.withLock { calls.contains("delayed-form") } }
        webView.load(URLRequest(url: try XCTUnwrap(URL(string: appOrigin + "/abort"))))
        try await waitUntil { !self.webView.isLoading && self.controller.presentedViewController == nil }
        releaseForm.signal()
        try await check("(await service).includes('screen changed')")
        try await check("(await form).includes('screen changed')")
        try await check("(await run('next')).status === 'completed'")
    }

    func testSubframeCannotConsumeMainFrameAdmission() async throws {
        let result = try await script("""
        const request = await admit('info');
        const frame = document.createElement('iframe');
        frame.src = '/child';
        await new Promise(resolve => { frame.onload = resolve; document.body.append(frame); });
        const handlers = frame.contentWindow.webkit.messageHandlers;
        const errors = await Promise.all([outcome(handlers.gofastr.postMessage('from-child')),
          outcome(handlers.gofastrServices.postMessage(request))]);
        if ((await native(request)).deviceInfo.info.platform !== 'ios') throw Error('Admission consumed');
        return errors;
        """)
        XCTAssertEqual(result as? [String], ["gofastr-native: refused", "Native services require the trusted app main frame."])
        XCTAssertEqual(callsLock.withLock { calls }, ["info"])
    }

    func testOtherMainFrameOriginsCannotReachEitherHandler() async throws {
        for origin in ["gofastr://other", "gofastr://app:8080"] {
            let url = try XCTUnwrap(URL(string: origin + "/foreign"))
            webView.load(URLRequest(url: url))
            try await waitUntil { self.webView.url == url && !self.webView.isLoading }
            let result = try await script("""
            return await Promise.all([outcome(go('from-foreign')), outcome(native({kind:'capabilities'})),
              outcome(native({kind:'perform', serviceId:'info', request:{id:'svc',deviceInfo:{operation:'info'}}}))]);
            """)
            let denied = "Native services require the trusted app main frame."
            XCTAssertEqual(result as? [String], ["gofastr-native: refused", denied, denied], origin)
            XCTAssertTrue(callsLock.withLock { calls.isEmpty }, origin)
        }
    }
}
