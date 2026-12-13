import Foundation
#if canImport(UIKit)
import UIKit
import PassKit
#endif

// Merchant configuration belongs to the signed app. No request field can
// change the recipient or the label on the final summary item.
struct WalletMerchant {
    let identifier: String
    let name: String

    init?(_ info: [String: Any]) {
        guard let id = info["GofastrApplePayMerchantIdentifier"] as? String,
              id.utf8.count <= 256, id.hasPrefix("merchant."),
              id.split(separator: ".", omittingEmptySubsequences: false).allSatisfy({ !$0.isEmpty }),
              id.utf8.allSatisfy({ (65...90).contains($0) || (97...122).contains($0) ||
                  (48...57).contains($0) || $0 == 45 || $0 == 46 }),
              let name = info["GofastrApplePayMerchantName"] as? String,
              WalletRequest.validLabel(name, limit: 128) else { return nil }
        self.identifier = id
        self.name = name
    }
}

struct WalletRequest {
    // Keep the assigned codes and exponents in sync with iso.go, independent
    // of the locale database on the device.
    private static func codes(_ list: String) -> Set<String> {
        Set(list.split(whereSeparator: { $0.isWhitespace }).map { String($0) })
    }

    private static let countries = codes("""
        AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO
        BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ
        DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP
        GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG
        KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML
        MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE
        PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL
        SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM
        US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW
        """)

    private static let currencies: [Int: Set<String>] = [
        0: codes("""
        BIF CLP DJF GNF ISK JPY KMF KRW PYG RWF UGX VND VUV XAF XOF XPF
        """),
        2: codes("""
        AED AFN ALL AMD AOA ARS AUD AWG AZN BAM BBD BDT BMD BND BOB BRL BSD BTN BWP BYN BZD CAD
        CDF CHF CNY COP CRC CUP CVE CZK DKK DOP DZD EGP ERN ETB EUR FJD FKP GBP GEL GHS GIP GMD
        GTQ GYD HKD HNL HTG HUF IDR ILS INR IRR JMD KES KGS KHR KPW KYD KZT LAK LBP LKR LRD LSL
        MAD MDL MGA MKD MMK MNT MOP MRU MUR MVR MWK MXN MYR MZN NAD NGN NIO NOK NPR NZD PAB PEN
        PGK PHP PKR PLN QAR RON RSD RUB SAR SBD SCR SDG SEK SGD SHP SLE SOS SRD SSP STN SVC SYP
        SZL THB TJS TMT TOP TRY TTD TWD TZS UAH USD UYU UZS VED VES WST XCD XCG YER ZAR ZMW ZWG
        """),
        3: codes("""
        BHD IQD JOD KWD LYD OMR TND
        """)
    ]

    static let networks: [String: PKPaymentNetwork] = [
        "visa": .visa, "mastercard": .masterCard, "amex": .amex,
        "discover": .discover, "jcb": .JCB, "interac": .interac
    ]

    let supported: [PKPaymentNetwork]
    let payment: PKPaymentRequest?
    let amountMinor: Int64
    let timeoutMillis: Int

    static func validLabel(_ text: String, limit: Int) -> Bool {
        text.utf8.count <= limit && text.unicodeScalars.contains { !$0.properties.isWhitespace } &&
            text.unicodeScalars.allSatisfy { $0.properties.generalCategory != .control }
    }

    // JSONSerialization bridges booleans and floating-point numbers to
    // NSNumber too. Accept only integer encodings before converting to Int64.
    private static func integer(_ value: Any?) -> Int64? {
        if value == nil || value is NSNull { return 0 }
        guard let number = value as? NSNumber,
              ["i", "q", "s"].contains(String(cString: number.objCType)) else { return nil }
        return number.int64Value
    }

    private static func amount(_ value: Int64, exponent: Int) -> NSDecimalNumber? {
        guard value != 0, (-99_999_999_999...99_999_999_999).contains(value),
              exponent != 3 || value % 10 == 0 else { return nil }
        return NSDecimalNumber(mantissa: value.magnitude, exponent: -Int16(exponent), isNegative: value < 0)
    }

    init?(_ payload: String, merchant: WalletMerchant) {
        guard payload.utf8.count <= MobileServiceExtensionOperation.maximumPayloadBytes,
              let body = try? JSONSerialization.jsonObject(with: Data(payload.utf8)) as? [String: Any],
              Set(body.keys).isSubset(of: ["operation", "networks", "countryCode", "currencyCode",
                                            "amountMinor", "lineItems", "timeoutMillis"]),
              let operation = body["operation"] as? String,
              let names = body["networks"] as? [String], (1...6).contains(names.count),
              Set(names).count == names.count,
              let minor = Self.integer(body["amountMinor"]),
              let timeout = Self.integer(body["timeoutMillis"]), (0...120_000).contains(timeout)
        else { return nil }
        amountMinor = minor
        supported = names.compactMap { Self.networks[$0] }
        guard supported.count == names.count else { return nil }

        func field(_ key: String, default fallback: Any) -> Any {
            guard let value = body[key], !(value is NSNull) else { return fallback }
            return value
        }
        guard let country = field("countryCode", default: "") as? String,
              let currency = field("currencyCode", default: "") as? String,
              let lines = field("lineItems", default: []) as? [[String: Any]] else { return nil }
        if operation == "can-pay" {
            guard country.isEmpty, currency.isEmpty, minor == 0, timeout == 0, lines.isEmpty else { return nil }
            payment = nil
            timeoutMillis = 0
            return
        }

        guard operation == "pay", country.utf8.count == 2, Self.countries.contains(country),
              currency.utf8.count == 3, let exponent = Self.currencies.first(where: { $0.value.contains(currency) })?.key,
              minor > 0, let total = Self.amount(minor, exponent: exponent), lines.count <= 16 else { return nil }
        var items: [PKPaymentSummaryItem] = []
        var sum: Int64 = 0
        for line in lines {
            guard line.count == 2, let label = line["label"] as? String, Self.validLabel(label, limit: 96),
                  let units = Self.integer(line["amountMinor"]),
                  let amount = Self.amount(units, exponent: exponent) else { return nil }
            sum += units
            items.append(PKPaymentSummaryItem(label: label, amount: amount))
        }
        guard lines.isEmpty || sum == minor else { return nil }
        items.append(PKPaymentSummaryItem(label: merchant.name, amount: total))
        let request = PKPaymentRequest()
        request.merchantIdentifier = merchant.identifier
        request.merchantCapabilities = .capability3DS
        request.supportedNetworks = supported
        request.countryCode = country
        request.currencyCode = currency
        request.paymentSummaryItems = items
        payment = request
        timeoutMillis = timeout == 0 ? 60_000 : Int(timeout)
    }
}

// Foundation accepts trailing commas. Check the original UTF-8 bytes outside
// strings before asking Foundation to validate the complete object grammar.
private func validWalletToken(_ data: Data) -> Bool {
    // Some Foundation versions strip a leading BOM when decoding UTF-8.
    guard data.count <= 32_768, !data.starts(with: [0xEF, 0xBB, 0xBF]),
          let raw = String(data: data, encoding: .utf8) else { return false }
    var quoted = false
    var escaped = false
    var previous: Unicode.Scalar?
    for scalar in raw.unicodeScalars {
        if quoted {
            if scalar.value < 0x20 { return false }
            if escaped { escaped = false }
            else if scalar == "\\" { escaped = true }
            else if scalar == "\"" { quoted = false }
            continue
        }
        switch scalar {
        case " ", "\t", "\n", "\r": continue
        case "\"": quoted = true
        case "]", "}": if previous == "," { return false }
        case "/": return false
        default: if !(0x20...0x7e).contains(scalar.value) { return false }
        }
        if previous == nil && scalar != "{" { return false }
        previous = scalar
    }
    return previous == "}" && (try? JSONSerialization.jsonObject(with: data)) is [String: Any]
}

enum GofastrWallet: MobileServiceExtensionFactory {
    struct Authorization {
        let paymentData: Data
        let network: String
        let amountMinor: Int64
        let currencyCode: String
    }
    enum Decision: Sendable { case approved, declined, failed }
    typealias Authorizer = (Authorization, @escaping @Sendable (Decision) -> Void) -> Void

    @MainActor private static var authorizer: Authorizer?

    /// Install during host startup. Start processor work without blocking main
    /// and reply from any queue only after the processor returns its decision.
    @MainActor static func installAuthorizer(_ authorize: @escaping Authorizer) {
        authorizer = authorize
    }

    static let name = "gofastr.wallet/v1"
    private static let merchant = WalletMerchant(Bundle.main.infoDictionary ?? [:])
    @MainActor private static var active: Checkout?

    static func capabilities() -> [String: String] {
        MainActor.assumeIsolated {
            let available = merchant != nil && PKPaymentAuthorizationController.canMakePayments()
            return [name: available ? "available" : "unavailable"]
        }
    }

    static func perform(payload: String, presenter: UIViewController?,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)
    }

    static func perform(payload: String, presenter: UIViewController?, context: MobileServiceExtensionContext,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        MainActor.assumeIsolated {
            start(payload: payload, presenter: presenter, context: context, respond: respond)
        }
    }

    @MainActor private static func start(payload: String, presenter: UIViewController?,
                                         context: MobileServiceExtensionContext,
                                         respond: @escaping (MobileServiceExtensionResult) -> Void) {
        guard let merchant, PKPaymentAuthorizationController.canMakePayments() else {
            respond(.unsupported("Apple Pay is unavailable on this device."))
            return
        }
        guard let request = WalletRequest(payload, merchant: merchant) else {
            respond(.failed("The wallet request is invalid."))
            return
        }
        guard active == nil else {
            respond(.failed("Another wallet payment request is already in progress."))
            return
        }
        let ready = PKPaymentAuthorizationController.canMakePayments(usingNetworks: request.supported)
        guard let payment = request.payment else {
            respond(.completed(#"{"operation":"can-pay","provider":"apple-pay","ready":\#(ready)}"#))
            return
        }
        guard ready, let authorizer else {
            respond(.unsupported("Apple Pay is unavailable for this checkout."))
            return
        }
        guard context.canPresent, let presenter, let window = presenter.viewIfLoaded?.window,
              window.windowScene?.activationState == .foregroundActive,
              presenter.presentedViewController == nil, !presenter.isBeingDismissed,
              !presenter.isMovingFromParent else {
            respond(.cancelled)
            return
        }
        let checkout = Checkout(payment, amountMinor: request.amountMinor, presenter: presenter,
                                authorize: authorizer, respond: respond)
        active = checkout
        checkout.present(timeoutMillis: request.timeoutMillis)
    }

    static func cancel() {
        MainActor.assumeIsolated { active?.cancel() }
    }

    // The presentation and dismissal completions have no actor isolation.
    private static func onMain(_ action: @escaping @MainActor @Sendable () -> Void) {
        if Thread.isMainThread {
            MainActor.assumeIsolated { action() }
        } else {
            DispatchQueue.main.async(execute: action)
        }
    }

    // PassKit holds its delegate weakly. Keep the one active checkout alive
    // through dismissal and fence every asynchronous callback by identity.
    @MainActor private final class Checkout: NSObject, PKPaymentAuthorizationControllerDelegate {
        private let controller: PKPaymentAuthorizationController
        private let request: PKPaymentRequest
        private let amountMinor: Int64
        private let authorize: Authorizer
        private weak var presenter: UIViewController?
        private let respond: (MobileServiceExtensionResult) -> Void
        private var handler: ((PKPaymentAuthorizationResult) -> Void)?
        private var outcome: MobileServiceExtensionResult?
        private var dismissing = false
        private var deadline = DispatchTime.distantFuture

        init(_ request: PKPaymentRequest, amountMinor: Int64, presenter: UIViewController,
             authorize: @escaping Authorizer,
             respond: @escaping (MobileServiceExtensionResult) -> Void) {
            controller = PKPaymentAuthorizationController(paymentRequest: request)
            self.request = request
            self.amountMinor = amountMinor
            self.authorize = authorize
            self.presenter = presenter
            self.respond = respond
            super.init()
            controller.delegate = self
        }

        func present(timeoutMillis: Int) {
            deadline = .now() + .milliseconds(timeoutMillis)
            DispatchQueue.main.asyncAfter(deadline: deadline) { [weak self] in
                self?.dismiss(.failed("Wallet payment timed out."))
            }
            controller.present { [weak self, weak controller] shown in
                onMain { [weak self, weak controller] in
                    guard let self, active === self else {
                        if shown { controller?.dismiss(completion: nil) }
                        return
                    }
                    if !shown && !self.dismissing {
                        self.settle(.failed("Apple Pay could not present the payment sheet."))
                        self.finish()
                    }
                }
            }
        }

        func paymentAuthorizationController(_ controller: PKPaymentAuthorizationController,
                                            didAuthorizePayment payment: PKPayment,
                                            handler completion: @escaping (PKPaymentAuthorizationResult) -> Void) {
            guard active === self, controller === self.controller, !dismissing, outcome == nil, handler == nil else {
                completion(PKPaymentAuthorizationResult(status: .failure, errors: nil))
                return
            }
            handler = completion
            guard presenter?.viewIfLoaded?.window != nil else {
                cancel()
                return
            }
            let token = payment.token
            guard let network = token.paymentMethod.network, request.supportedNetworks.contains(network),
                  let name = WalletRequest.networks.first(where: { $0.value == network })?.key,
                  validWalletToken(token.paymentData) else {
                dismiss(.failed("The wallet provider returned an invalid payment token."))
                return
            }
            guard DispatchTime.now() < deadline else {
                dismiss(.failed("Wallet payment timed out."))
                return
            }
            let authorization = Authorization(paymentData: token.paymentData, network: name,
                                              amountMinor: amountMinor, currencyCode: request.currencyCode)
            authorize(authorization) { [weak self] decision in
                onMain { [weak self] in self?.processorReplied(decision, network: name) }
            }
        }

        private func processorReplied(_ decision: Decision, network: String) {
            guard active === self, handler != nil else { return }
            guard DispatchTime.now() < deadline else {
                dismiss(.failed("Wallet payment timed out."))
                return
            }
            switch decision {
            case .approved:
                // Only a network from the fixed mapping can reach this point.
                settle(.completed(#"{"operation":"pay","payment":{"provider":"apple-pay","network":"\#(network)","processorAuthorized":true}}"#))
            case .declined: dismiss(.denied("The payment was declined."))
            case .failed: dismiss(.failed("Wallet authorization failed."))
            }
        }

        // Commit the outcome before calling PassKit, which may synchronously
        // finish the sheet. Cancellation during dismissal cannot undo approval.
        private func settle(_ result: MobileServiceExtensionResult) {
            guard outcome == nil else { return }
            outcome = result
            guard let completion = handler else { return }
            handler = nil
            if case .completed = result {
                completion(PKPaymentAuthorizationResult(status: .success, errors: nil))
            } else {
                completion(PKPaymentAuthorizationResult(status: .failure, errors: nil))
            }
        }

        func paymentAuthorizationControllerDidFinish(_ controller: PKPaymentAuthorizationController) {
            guard controller === self.controller else { return }
            cancel()
        }

        func cancel() {
            dismiss(.cancelled)
        }

        private func dismiss(_ fallback: MobileServiceExtensionResult) {
            guard active === self, !dismissing else { return }
            dismissing = true
            settle(fallback)
            controller.delegate = nil
            controller.dismiss { [weak self] in
                onMain { [weak self] in self?.finish() }
            }
            // Teardown can interrupt a presentation before its dismissal
            // completion runs. Never leave the service occupied indefinitely.
            DispatchQueue.main.asyncAfter(deadline: .now() + .seconds(2)) { [weak self] in
                self?.finish()
            }
        }

        private func finish() {
            guard active === self else { return }
            active = nil
            controller.delegate = nil
            respond(outcome ?? .cancelled)
        }
    }
}
