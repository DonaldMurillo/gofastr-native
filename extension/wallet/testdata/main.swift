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
var replies: [String] = []
var outcomes: [MobileServiceExtensionResult] = []
func run(_ payload: String) {
    GofastrWallet.perform(payload: payload, presenter: owner) { outcomes.append($0) }
}
func take() -> MobileServiceExtensionResult {
    precondition(outcomes.count == 1)
    return outcomes.removeFirst()
}
@MainActor func authorize(_ sheet: Sheet, _ delegate: PKPaymentAuthorizationControllerDelegate, network: PKPaymentNetwork? = .visa,
               token: String = #"{"data":"opaque"}"#, success: Bool) {
    let payment = PKPayment(token: PKPaymentToken(paymentMethod: .init(network: network), paymentData: Data(token.utf8)))
    var calls = 0
    delegate.paymentAuthorizationController(sheet, didAuthorizePayment: payment) {
        calls += 1
        precondition($0.status == (success ? .success : .failure))
    }
    precondition(calls == 1)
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
    run(canPay)
    guard case .completed(let ready) = take() else { fatalError() }
    replies.append(ready)
    owner.activationState = .background
    run(pay)
    guard case .cancelled = take(), Sheet.last == nil else { fatalError() }
    owner.activationState = .foregroundActive
    run(pay)
    let sheet = Sheet.last!
    let delegate = sheet.delegate!
    sheet.presentation!(true)
    precondition(sheet.request.merchantIdentifier == merchant.identifier)
    precondition(sheet.request.paymentSummaryItems.last?.label == merchant.name)
    precondition(sheet.request.paymentSummaryItems.map { $0.amount.stringValue } == ["14.99", "-2", "12.99"])
    run(pay)
    guard case .failed = take() else { fatalError() }
    authorize(sheet, delegate, success: true)
    authorize(sheet, delegate, success: false)
    delegate.paymentAuthorizationControllerDidFinish(sheet)
    delegate.paymentAuthorizationControllerDidFinish(sheet)
    precondition(outcomes.isEmpty)
    sheet.dismissal!()
    sheet.dismissal!()
    guard case .completed(let result) = take() else { fatalError() }
    replies.append(result)

    run(pay)
    let cancelled = Sheet.last!
    cancelled.presentation!(true)
    cancelled.delegate!.paymentAuthorizationControllerDidFinish(cancelled)
    cancelled.dismissal!()
    guard case .cancelled = take() else { fatalError() }

    run(pay)
    Sheet.last!.presentation!(false)
    guard case .failed = take() else { fatalError() }

    for (network, token) in [(PKPaymentNetwork.interac, "{}"), (.visa, "[]"), (.visa, "private-malformed-token"),
                             (.visa, "{" + String(repeating: " ", count: 32_767) + "}")] {
        run(pay)
        let invalid = Sheet.last!
        invalid.presentation!(true)
        authorize(invalid, invalid.delegate!, network: network, token: token, success: false)
        invalid.dismissal!()
        guard case .failed(let message) = take(), message?.contains(token) == false else { fatalError() }
    }

    run(pay)
    let removed = Sheet.last!
    removed.presentation!(true)
    authorize(removed, removed.delegate!, success: true)
    removed.delegate!.paymentAuthorizationControllerDidFinish(removed)
    GofastrWallet.cancel()
    removed.dismissal!()
    guard case .cancelled = take() else { fatalError() }

    run(pay)
    let detached = Sheet.last!
    detached.presentation!(true)
    owner.attached = false
    authorize(detached, detached.delegate!, success: false)
    detached.dismissal!()
    guard case .cancelled = take() else { fatalError() }
    owner.attached = true

    run(pay)
    let interrupted = Sheet.last!
    GofastrWallet.cancel()
    RunLoop.main.run(until: Date(timeIntervalSinceNow: 2.2))
    guard case .cancelled = take() else { fatalError() }
    interrupted.dismissal!()
    precondition(outcomes.isEmpty)

    run(request("1", extra: #","timeoutMillis":1"#))
    let timed = Sheet.last!
    timed.presentation!(true)
    authorize(sheet, delegate, success: false)
    delegate.paymentAuthorizationControllerDidFinish(sheet)
    RunLoop.main.run(until: Date(timeIntervalSinceNow: 0.1))
    timed.dismissal!()
    guard case .failed = take() else { fatalError() }
    print(String(decoding: try JSONEncoder().encode(replies), as: UTF8.self))
}
