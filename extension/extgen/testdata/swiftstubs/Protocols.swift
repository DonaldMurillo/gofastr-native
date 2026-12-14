// Test stubs of the renderer's adapter API 2 protocols.
#if canImport(UIKit)
import UIKit

enum MobileServiceExtensionResult {
    case completed(String)
    case cancelled
    case denied(String?)
    case unsupported(String?)
    case failed(String?)
}

protocol MobileServiceExtensionFactory {
    static var name: String { get }
    static func capabilities() -> [String: String]
    static func perform(payload: String, presenter: UIViewController?, respond: @escaping (MobileServiceExtensionResult) -> Void)
}

protocol MobileComponentExtensionView: AnyObject {
    var view: UIView { get }
    func update(payload: String, emit: @escaping (String) -> Void) throws
    func dispose()
}

protocol MobileComponentExtensionFactory {
    static var name: String { get }
    static func capabilities() -> [String: String]
    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView
}
#endif
