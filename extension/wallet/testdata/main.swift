import Foundation

typealias Sheet = PKPaymentAuthorizationController
let info = Bundle.main.infoDictionary!
let merchant = WalletMerchant(info)!
for id in ["", "merchant.", "shop", "merchant..shop", "merchant.a\n", "merchant." + String(repeating: "x", count: 248)] {
    var invalid = info
    invalid["GofastrApplePayMerchantIdentifier"] = id
    precondition(WalletMerchant(invalid) == nil)
}
for name in ["", "   ", "a\nb", String(repeating: "é", count: 65)] {
    var invalid = info
    invalid["GofastrApplePayMerchantName"] = name
    precondition(WalletMerchant(invalid) == nil)
}
precondition(WalletMerchant([:]) == nil)

let canPay = CommandLine.arguments[1]
let pay = CommandLine.arguments[2]
func request(_ amount: String, _ currency: String = "USD", extra: String = "") -> String {
    #"{"operation":"pay","networks":["visa"],"countryCode":"US","currencyCode":"\#(currency)","amountMinor":\#(amount)\#(extra)}"#
}
for (units, code, price) in [("1", "USD", "0.01"), ("99999999999", "USD", "999999999.99"),
                             ("500", "JPY", "500"), ("1510", "KWD", "1.51")] {
    let parsed = WalletRequest(request(units, code), merchant: merchant)!
    precondition(parsed.payment?.paymentSummaryItems.last?.amount.stringValue == price)
    precondition(parsed.timeoutMillis == 60_000)
}
let all = #"{"operation":"can-pay","networks":["visa","mastercard","amex","discover","jcb","interac"]}"#
precondition(WalletRequest(all, merchant: merchant)?.supported == [.visa, .masterCard, .amex, .discover, .JCB, .interac])
for bad in ["0", "-1", "100000000000", "1.0", "1e2", "0.01", "true", "null", #""1""#] {
    precondition(WalletRequest(request(bad), merchant: merchant) == nil)
}
for bad in [request("1501", "KWD"), request("1", "XXX"), request("1", "usd"),
            request("1").replacingOccurrences(of: #""US""#, with: #""ZZ""#),
            request("1", extra: #","merchantIdentifier":"merchant.other""#),
            request("1", extra: #","timeoutMillis":120001"#),
            request("1", extra: #","lineItems":[{"label":"A","amountMinor":2}]"#),
            request("1", extra: #","lineItems":[{"label":"A","amountMinor":1,"extra":true}]"#),
            #"{"operation":"can-pay","networks":["visa"],"amountMinor":1}"#,
            #"{"operation":"can-pay","networks":["visa","visa"]}"#,
            #"{"operation":"can-pay","networks":["other"]}"#,
            #"{"operation":"can-pay","networks":[]}"#] {
    precondition(WalletRequest(bad, merchant: merchant) == nil)
}

let owner = UIViewController()
let current = MobileServiceExtensionContext(admittedAction: true, isForegroundActive: { true })
var replies: [String] = []
var outcomes: [MobileServiceExtensionResult] = []
func run(_ payload: String) {
    GofastrWallet.perform(payload: payload, presenter: owner, context: current) { outcomes.append($0) }
}
func take() -> MobileServiceExtensionResult {
    precondition(outcomes.count == 1)
    return outcomes.removeFirst()
}

// U+FEFF inside a JSON string is data and must reach the processor unchanged.
let tokenJSON = #" {"data":"opaque\",}","nested":[true,null,{"x":"\#u{FEFF},]"}]} "#
final class Handler {
    var calls: [PKPaymentAuthorizationResult.Status] = []
    @MainActor init(_ sheet: Sheet, _ delegate: PKPaymentAuthorizationControllerDelegate,
                    network: PKPaymentNetwork? = .visa, token: String = tokenJSON) {
        let payment = PKPayment(token: PKPaymentToken(paymentMethod: .init(network: network), paymentData: Data(token.utf8)))
        delegate.paymentAuthorizationController(sheet, didAuthorizePayment: payment) { result in
            self.calls.append(result.status)
        }
    }
}

try MainActor.assumeIsolated {
    Sheet.supported = false
    precondition(GofastrWallet.capabilities()[GofastrWallet.name] == "unavailable")
    run(pay)
    guard case .unsupported = take() else { fatalError() }
    Sheet.supported = true
    Sheet.ready = false
    run(canPay)
    guard case .completed(let noCard) = take(), noCard.contains(#""ready":false"#) else { fatalError() }
    run(pay)
    guard case .unsupported = take() else { fatalError() }
    Sheet.ready = true
    run(pay)
    guard case .unsupported = take(), Sheet.last == nil else { fatalError("missing authorizer") }

    var pending: (@Sendable (GofastrWallet.Decision) -> Void)?
    GofastrWallet.installAuthorizer { request, reply in
        precondition(pending == nil, "Overlapping processor requests")
        precondition(request.paymentData == Data(tokenJSON.utf8), "Unexpected token bytes sent to processor")
        precondition(request.network == "visa" && request.amountMinor == 1299 && request.currencyCode == "USD")
        pending = reply
    }

    // Delay dispatch across suspension. An attached, active scene after
    // resume cannot renew the original action or a stale runner's generation.
    MobileServiceExtensions.install([GofastrWallet.self])
    var generation = 1
    let actionGeneration = generation
    let delayed = MobileServiceExtensionContext(admittedAction: true) { generation == actionGeneration }
    precondition(delayed.canPresent)
    owner.activationState = .background
    run(pay)
    guard case .cancelled = take(), Sheet.last == nil else { fatalError() }
    generation += 1
    owner.activationState = .foregroundActive
    var dispatched: [MobileServiceResult] = []
    for payload in [pay, canPay] {
        MobileServiceExtensions.perform(.init(name: GofastrWallet.name, payload: payload),
                                        presenter: owner, context: delayed) { dispatched.append($0) }
    }
    RunLoop.main.run(until: Date(timeIntervalSinceNow: 0.05))
    precondition(dispatched.map { $0.status } == ["cancelled", "completed"] && Sheet.last == nil)
    replies.append(dispatched[1].extensionResult!)
    MobileServiceExtensions.perform(.init(name: GofastrWallet.name, payload: pay),
                                    presenter: owner, context: current) { dispatched.append($0) }
    let fresh = Sheet.last!
    fresh.presentation!(true)
    let staleDelegate = fresh.delegate!
    staleDelegate.paymentAuthorizationControllerDidFinish(fresh)
    fresh.dismissal!()
    RunLoop.main.run(until: Date(timeIntervalSinceNow: 0.05))
    precondition(dispatched.map { $0.status } == ["cancelled", "completed", "cancelled"])
    Sheet.last = nil
    let refused = MobileServiceExtensionContext(admittedAction: false, isForegroundActive: { true })
    GofastrWallet.perform(payload: pay, presenter: owner, context: refused) { outcomes.append($0) }
    guard case .cancelled = take(), Sheet.last == nil else { fatalError() }
    GofastrWallet.perform(payload: pay, presenter: owner) { outcomes.append($0) }
    guard case .cancelled = take(), Sheet.last == nil else { fatalError() }

    enum Event { case approval, decline, error, cancel, close, timeout }
    for event in [Event.approval, .decline, .error, .cancel, .close, .timeout] {
        run(event == .timeout ? request("1299", extra: #","timeoutMillis":50"#) : pay)
        let sheet = Sheet.last!
        let delegate = sheet.delegate!
        sheet.presentation!(true)
        precondition(sheet.request.merchantIdentifier == merchant.identifier)
        precondition(sheet.request.paymentSummaryItems.last?.label == merchant.name)
        if event == .approval {
            precondition(sheet.request.paymentSummaryItems.map { $0.amount.stringValue } == ["14.99", "-2", "12.99"])
            run(pay)
            guard case .failed = take() else { fatalError() }
        }
        let handler = Handler(sheet, delegate)
        precondition(handler.calls.isEmpty && outcomes.isEmpty && sheet.dismissal == nil)
        if event == .approval {
            precondition(Handler(sheet, delegate).calls == [.failure])
            precondition(Handler(fresh, staleDelegate).calls == [.failure])
            staleDelegate.paymentAuthorizationControllerDidFinish(fresh)
            precondition(handler.calls.isEmpty && outcomes.isEmpty && sheet.dismissal == nil)
        }
        let reply = pending!
        pending = nil
        switch event {
        case .approval:
            reply(.approved)
            precondition(handler.calls == [.success] && sheet.dismissal == nil)
            delegate.paymentAuthorizationControllerDidFinish(sheet)
            owner.attached = false
            GofastrWallet.cancel()
        case .decline: reply(.declined)
        case .error: reply(.failed)
        case .cancel: GofastrWallet.cancel()
        case .close: delegate.paymentAuthorizationControllerDidFinish(sheet)
        case .timeout: RunLoop.main.run(until: Date(timeIntervalSinceNow: 0.15))
        }
        let expected: PKPaymentAuthorizationResult.Status = event == .approval ? .success : .failure
        precondition(handler.calls == [expected] && outcomes.isEmpty)
        reply(.approved)
        reply(.declined)
        delegate.paymentAuthorizationControllerDidFinish(sheet)
        sheet.dismissal!()
        sheet.dismissal!()
        reply(.approved)
        precondition(handler.calls == [expected] && pending == nil)
        switch (event, take()) {
        case (.approval, .completed(let result)): replies.append(result)
        case (.decline, .denied), (.error, .failed), (.timeout, .failed),
             (.cancel, .cancelled), (.close, .cancelled): break
        default: fatalError("wrong checkout result")
        }
        owner.attached = true
    }

    run(pay)
    let cancelled = Sheet.last!
    cancelled.presentation!(true)
    cancelled.delegate!.paymentAuthorizationControllerDidFinish(cancelled)
    cancelled.dismissal!()
    guard case .cancelled = take() else { fatalError() }

    run(pay)
    Sheet.last!.presentation!(false)
    guard case .failed = take() else { fatalError() }

    var invalidTokens: [(PKPaymentNetwork, String)] = [(.interac, "{}"), (.visa, "[]"), (.visa, "private-malformed-token"),
                                                       (.visa, "{" + String(repeating: " ", count: 32_767) + "}")]
    invalidTokens += CommandLine.arguments.dropFirst(3).map { (.visa, $0) }
    for (network, token) in invalidTokens {
        run(pay)
        let invalid = Sheet.last!
        invalid.presentation!(true)
        let handler = Handler(invalid, invalid.delegate!, network: network, token: token)
        invalid.dismissal!()
        precondition(handler.calls == [.failure] && pending == nil)
        guard case .failed(let message) = take(), message?.contains(token) == false else { fatalError() }
    }

    run(pay)
    let detached = Sheet.last!
    detached.presentation!(true)
    owner.attached = false
    let detachedHandler = Handler(detached, detached.delegate!)
    detached.dismissal!()
    precondition(detachedHandler.calls == [.failure] && pending == nil)
    guard case .cancelled = take() else { fatalError() }
    owner.attached = true

    run(pay)
    let interrupted = Sheet.last!
    GofastrWallet.cancel()
    RunLoop.main.run(until: Date(timeIntervalSinceNow: 2.2))
    guard case .cancelled = take() else { fatalError() }
    interrupted.dismissal!()
    precondition(outcomes.isEmpty)
    print(String(decoding: try JSONEncoder().encode(replies), as: UTF8.self))
}
