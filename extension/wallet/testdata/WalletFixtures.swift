import Foundation

// Minimal stand-ins for exercising the adapter without UIKit or a wallet.
// The iOS SDK compilation test uses the actual frameworks and factory.
enum MobileServiceFailure: Error { case invalid }
struct MobileServiceResult {
    let status: String
    var message: String?
    var extensionResult: String?
}
enum Bundle {
    static let main = BundleInfo()
    struct BundleInfo {
        let infoDictionary: [String: Any]? = [
            "GofastrApplePayMerchantIdentifier": "merchant.example.shop",
            "GofastrApplePayMerchantName": "Acme Coffee Roasters"
        ]
    }
}
class UIViewController {
    var viewIfLoaded: UIViewController? { self }
    var window: UIViewController? { attached ? self : nil }
    var windowScene: UIViewController? { self }
    enum State { case foregroundActive, background }
    var activationState = State.foregroundActive
    var attached = true
    var presentedViewController: UIViewController?
    var isBeingDismissed = false
    var isMovingFromParent = false
}

enum PKPaymentNetwork { case visa, masterCard, amex, discover, JCB, interac }
enum PKMerchantCapability { case capability3DS }
struct PKPaymentSummaryItem {
    let label: String
    let amount: NSDecimalNumber
}
class PKPaymentRequest {
    var merchantIdentifier = ""
    var merchantCapabilities: PKMerchantCapability?
    var supportedNetworks: [PKPaymentNetwork] = []
    var countryCode = ""
    var currencyCode = ""
    var paymentSummaryItems: [PKPaymentSummaryItem] = []
}
struct PKPaymentToken {
    struct Method { let network: PKPaymentNetwork? }
    let paymentMethod: Method
    let paymentData: Data
}
struct PKPayment { let token: PKPaymentToken }
struct PKPaymentAuthorizationResult {
    enum Status { case success, failure }
    let status: Status
    let errors: [Error]?
}
@MainActor protocol PKPaymentAuthorizationControllerDelegate: AnyObject {
    func paymentAuthorizationController(_ controller: PKPaymentAuthorizationController, didAuthorizePayment payment: PKPayment,
                                        handler completion: @escaping (PKPaymentAuthorizationResult) -> Void)
    func paymentAuthorizationControllerDidFinish(_ controller: PKPaymentAuthorizationController)
}
class PKPaymentAuthorizationController {
    static var supported = true
    static var ready = true
    static var last: PKPaymentAuthorizationController?
    static func canMakePayments() -> Bool { supported }
    static func canMakePayments(usingNetworks networks: [PKPaymentNetwork]) -> Bool {
        precondition(!networks.isEmpty)
        return ready
    }

    weak var delegate: PKPaymentAuthorizationControllerDelegate?
    var presentation: ((Bool) -> Void)?
    var dismissal: (() -> Void)?
    let request: PKPaymentRequest
    init(paymentRequest: PKPaymentRequest) { request = paymentRequest }
    func present(completion: @escaping @Sendable (Bool) -> Void) {
        Self.last = self
        presentation = completion
    }
    func dismiss(completion: (@Sendable () -> Void)?) {
        precondition(dismissal == nil)
        dismissal = completion
    }
}
