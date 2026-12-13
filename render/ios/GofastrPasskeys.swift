import Foundation

/// Build-time opt-in configuration for native iOS passkeys (`passkeys/v1`).
/// Only validated lowercase registrable domains are retained; without at least
/// one valid relying party ID on iOS 16+, passkeys remain unavailable.
public struct MobilePasskeysConfiguration: Equatable {
    public static let disabled = MobilePasskeysConfiguration(relyingPartyIDs: [])

    public let relyingPartyIDs: [String]
    private let platformSupported: Bool
    let supportsExcludedCredentials: Bool

    public init(relyingPartyIDs: [String]) {
        self.init(
            relyingPartyIDs: relyingPartyIDs,
            platformSupported: Self.defaultPlatformSupported,
            supportsExcludedCredentials: Self.defaultSupportsExcludedCredentials
        )
    }

    init(
        relyingPartyIDs: [String],
        platformSupported: Bool,
        supportsExcludedCredentials: Bool = Self.defaultSupportsExcludedCredentials
    ) {
        var unique: [String] = []
        var seen = Set<String>()
        for rpID in relyingPartyIDs {
            if MobilePasskeysValidation.isValidRPID(rpID), seen.insert(rpID).inserted {
                unique.append(rpID)
            }
        }
        self.relyingPartyIDs = unique
        self.platformSupported = platformSupported
        self.supportsExcludedCredentials = supportsExcludedCredentials
    }

    public var isAvailable: Bool {
        platformSupported && !relyingPartyIDs.isEmpty
    }

    func allows(relyingPartyID: String) -> Bool {
        relyingPartyIDs.contains(relyingPartyID)
    }

    private static var defaultPlatformSupported: Bool {
        #if canImport(UIKit)
        if #available(iOS 16.0, *) {
            return true
        }
        return false
        #else
        return true
        #endif
    }

    static var defaultSupportsExcludedCredentials: Bool {
        #if canImport(UIKit)
        if #available(iOS 17.4, macCatalyst 16.6, *) {
            return true
        }
        return false
        #else
        return true
        #endif
    }
}

struct MobilePasskeyRequest: Codable, Equatable {
    static let capability = "passkeys/v1"
    static let createOperation = "create"
    static let signInOperation = "sign-in"
    static let operations = [createOperation, signInOperation]

    let operation: String
    let requestJSON: String

    func validate() throws {
        guard operation == Self.createOperation || operation == Self.signInOperation else {
            throw MobileServiceFailure.unsupported
        }
        _ = try MobilePasskeysParser.parse(operation: operation, requestJSON: requestJSON)
    }
}

struct MobilePasskeyResult: Codable, Equatable {
    let responseJSON: String
}

enum MobilePasskeyUserVerification: String, Equatable {
    case preferred
    case required
    case discouraged
}

enum MobilePasskeyAttestation: String, Equatable {
    case none
    case indirect
    case direct
    case enterprise
}

enum MobilePasskeyAuthenticatorAttachment: String, Equatable {
    case platform = "platform"
    case crossPlatform = "cross-platform"
}

struct MobilePasskeyCreateOptions: Equatable {
    let relyingPartyID: String
    let challenge: Data
    let userID: Data
    let userName: String
    let userDisplayName: String?
    let attestation: MobilePasskeyAttestation?
    let userVerification: MobilePasskeyUserVerification?
    let authenticatorAttachment: MobilePasskeyAuthenticatorAttachment?
    let excludeCredentialIDs: [Data]
    let pubKeyCredAlgs: [Int]
}

struct MobilePasskeySignInOptions: Equatable {
    let relyingPartyID: String
    let challenge: Data
    let userVerification: MobilePasskeyUserVerification?
    let allowCredentialIDs: [Data]
}

enum MobilePasskeyParsedRequest: Equatable {
    case create(MobilePasskeyCreateOptions)
    case signIn(MobilePasskeySignInOptions)

    var relyingPartyID: String {
        switch self {
        case .create(let options): return options.relyingPartyID
        case .signIn(let options): return options.relyingPartyID
        }
    }

    var operation: String {
        switch self {
        case .create: return MobilePasskeyRequest.createOperation
        case .signIn: return MobilePasskeyRequest.signInOperation
        }
    }
}

struct MobilePasskeyRegistrationPayload: Equatable {
    let credentialID: Data
    let clientDataJSON: Data
    let attestationObject: Data
    let authenticatorAttachment: MobilePasskeyAuthenticatorAttachment?

    init(
        credentialID: Data,
        clientDataJSON: Data,
        attestationObject: Data,
        authenticatorAttachment: MobilePasskeyAuthenticatorAttachment? = .platform
    ) {
        self.credentialID = credentialID
        self.clientDataJSON = clientDataJSON
        self.attestationObject = attestationObject
        self.authenticatorAttachment = authenticatorAttachment
    }
}

struct MobilePasskeyAssertionPayload: Equatable {
    let credentialID: Data
    let clientDataJSON: Data
    let authenticatorData: Data
    let signature: Data
    let userHandle: Data?
    let authenticatorAttachment: MobilePasskeyAuthenticatorAttachment?

    init(
        credentialID: Data,
        clientDataJSON: Data,
        authenticatorData: Data,
        signature: Data,
        userHandle: Data?,
        authenticatorAttachment: MobilePasskeyAuthenticatorAttachment? = .platform
    ) {
        self.credentialID = credentialID
        self.clientDataJSON = clientDataJSON
        self.authenticatorData = authenticatorData
        self.signature = signature
        self.userHandle = userHandle
        self.authenticatorAttachment = authenticatorAttachment
    }
}

enum MobilePasskeyErrorCode: Equatable {
    case canceled
    case failed
    case invalidResponse
    case notHandled
    case notInteractive
    case unknown
    case unavailable
}

enum MobilePasskeyPresenterOutcome: Equatable {
    case registration(MobilePasskeyRegistrationPayload)
    case assertion(MobilePasskeyAssertionPayload)
    case error(MobilePasskeyErrorCode)
}

protocol MobilePasskeysPresenter: AnyObject {
    /// Starts one passkey flow. Returns false when no active foreground
    /// presentation anchor is available (never invoking completion).
    func start(_ request: MobilePasskeyParsedRequest, completion: @escaping (MobilePasskeyPresenterOutcome) -> Void) -> Bool
    func cancel()
}

enum MobilePasskeysValidation {
    static let maxRequestJSONBytes = 16 * 1024
    static let maxResponseJSONBytes = 64 * 1024
    static let minChallengeBytes = 16
    static let maxUserIDBytes = 64
    static let maxUserNameBytes = 256
    static let maxRPIDBytes = 253
    static let maxCredentialIDBytes = 1023
    static let es256Algorithm = -7

    static func encodeBase64URL(_ data: Data) -> String {
        data.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    static func decodeBase64URL(_ value: String, minBytes: Int = 1, maxBytes: Int = maxRequestJSONBytes) -> Data? {
        guard !value.isEmpty else { return nil }
        let utf8 = value.utf8
        guard utf8.count % 4 != 1 else { return nil }
        for byte in utf8 {
            let valid = (byte >= 65 && byte <= 90)
                || (byte >= 97 && byte <= 122)
                || (byte >= 48 && byte <= 57)
                || byte == 45
                || byte == 95
            if !valid { return nil }
        }
        var standard = value
            .replacingOccurrences(of: "-", with: "+")
            .replacingOccurrences(of: "_", with: "/")
        let remainder = standard.utf8.count % 4
        if remainder == 2 {
            standard.append("==")
        } else if remainder == 3 {
            standard.append("=")
        }
        guard let decoded = Data(base64Encoded: standard),
              encodeBase64URL(decoded) == value,
              decoded.count >= minBytes,
              decoded.count <= maxBytes else {
            return nil
        }
        return decoded
    }

    static func isValidRPID(_ rpID: String) -> Bool {
        guard !rpID.isEmpty, rpID.utf8.count <= maxRPIDBytes else { return false }
        if rpID.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) {
            return false
        }
        let forbidden: Set<Character> = [":", "/", "\\", "?", "#", "@", "*", " ", "\t", "\r", "\n"]
        if rpID.contains(where: { forbidden.contains($0) }) {
            return false
        }
        let labels = rpID.split(separator: ".", omittingEmptySubsequences: false)
        guard labels.count >= 2 else { return false }
        for label in labels {
            guard !label.isEmpty, label.utf8.count <= 63 else { return false }
            let bytes = Array(label.utf8)
            guard bytes.first != 45, bytes.last != 45 else { return false }
            for byte in bytes {
                let valid = (byte >= 97 && byte <= 122)
                    || (byte >= 48 && byte <= 57)
                    || byte == 45
                if !valid { return false }
            }
        }
        guard let last = labels.last, last != "localhost", let firstByte = last.utf8.first else {
            return false
        }
        return firstByte >= 97 && firstByte <= 122
    }

    static func isPlainText(_ value: String, maxBytes: Int) -> Bool {
        guard value.utf8.count <= maxBytes else { return false }
        return !value.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) })
    }

    static func parseJSONObject(_ raw: String, maxBytes: Int) -> [String: Any]? {
        guard !raw.isEmpty, raw.utf8.count <= maxBytes, !raw.contains("\0") else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.hasPrefix("{"), trimmed.hasSuffix("}") else { return nil }
        guard let parsed = try? JSONSerialization.jsonObject(with: Data(trimmed.utf8), options: []),
              let object = parsed as? [String: Any],
              !object.isEmpty else {
            return nil
        }
        return object
    }
}

enum MobilePasskeysParser {
    static func parse(operation: String, requestJSON: String) throws -> MobilePasskeyParsedRequest {
        guard operation == MobilePasskeyRequest.createOperation || operation == MobilePasskeyRequest.signInOperation else {
            throw MobileServiceFailure.unsupported
        }
        guard let object = MobilePasskeysValidation.parseJSONObject(
            requestJSON,
            maxBytes: MobilePasskeysValidation.maxRequestJSONBytes
        ) else {
            throw MobileServiceFailure.invalid
        }
        guard let challengeRaw = object["challenge"] as? String,
              let challenge = MobilePasskeysValidation.decodeBase64URL(
                  challengeRaw,
                  minBytes: MobilePasskeysValidation.minChallengeBytes,
                  maxBytes: MobilePasskeysValidation.maxRequestJSONBytes
              ) else {
            throw MobileServiceFailure.invalid
        }

        switch operation {
        case MobilePasskeyRequest.createOperation:
            guard let rp = object["rp"] as? [String: Any],
                  let rpID = rp["id"] as? String,
                  MobilePasskeysValidation.isValidRPID(rpID),
                  let user = object["user"] as? [String: Any],
                  let userIDRaw = user["id"] as? String,
                  let userID = MobilePasskeysValidation.decodeBase64URL(
                      userIDRaw,
                      minBytes: 1,
                      maxBytes: MobilePasskeysValidation.maxUserIDBytes
                  ),
                  let userName = user["name"] as? String,
                  !userName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                  MobilePasskeysValidation.isPlainText(userName, maxBytes: MobilePasskeysValidation.maxUserNameBytes) else {
                throw MobileServiceFailure.invalid
            }

            var displayName: String?
            if let rawDisplayName = presentOptional(user["displayName"]) {
                guard let name = rawDisplayName as? String,
                      MobilePasskeysValidation.isPlainText(name, maxBytes: MobilePasskeysValidation.maxUserNameBytes) else {
                    throw MobileServiceFailure.invalid
                }
                displayName = name
            }

            var attestation: MobilePasskeyAttestation?
            if let rawAttestation = presentOptional(object["attestation"]) {
                guard let value = rawAttestation as? String,
                      let parsed = MobilePasskeyAttestation(rawValue: value) else {
                    throw MobileServiceFailure.invalid
                }
                attestation = parsed
            }

            var userVerification: MobilePasskeyUserVerification?
            var authenticatorAttachment: MobilePasskeyAuthenticatorAttachment?
            if let rawSelection = presentOptional(object["authenticatorSelection"]) {
                guard let selection = rawSelection as? [String: Any] else {
                    throw MobileServiceFailure.invalid
                }
                if let rawUV = presentOptional(selection["userVerification"]) {
                    guard let value = rawUV as? String,
                          let parsed = MobilePasskeyUserVerification(rawValue: value) else {
                        throw MobileServiceFailure.invalid
                    }
                    userVerification = parsed
                }
                if let rawAttachment = presentOptional(selection["authenticatorAttachment"]) {
                    guard let value = rawAttachment as? String,
                          let parsed = MobilePasskeyAuthenticatorAttachment(rawValue: value) else {
                        throw MobileServiceFailure.invalid
                    }
                    authenticatorAttachment = parsed
                }
            }

            let excludeCredentialIDs = try parseCredentialDescriptors(object["excludeCredentials"])
            let pubKeyCredAlgs = try parsePubKeyCredParams(object["pubKeyCredParams"])

            return .create(MobilePasskeyCreateOptions(
                relyingPartyID: rpID,
                challenge: challenge,
                userID: userID,
                userName: userName,
                userDisplayName: displayName,
                attestation: attestation,
                userVerification: userVerification,
                authenticatorAttachment: authenticatorAttachment,
                excludeCredentialIDs: excludeCredentialIDs,
                pubKeyCredAlgs: pubKeyCredAlgs
            ))

        case MobilePasskeyRequest.signInOperation:
            guard let rpID = object["rpId"] as? String,
                  MobilePasskeysValidation.isValidRPID(rpID) else {
                throw MobileServiceFailure.invalid
            }

            var userVerification: MobilePasskeyUserVerification?
            if let rawUV = presentOptional(object["userVerification"]) {
                guard let value = rawUV as? String,
                      let parsed = MobilePasskeyUserVerification(rawValue: value) else {
                    throw MobileServiceFailure.invalid
                }
                userVerification = parsed
            }

            let allowCredentialIDs = try parseCredentialDescriptors(object["allowCredentials"])

            return .signIn(MobilePasskeySignInOptions(
                relyingPartyID: rpID,
                challenge: challenge,
                userVerification: userVerification,
                allowCredentialIDs: allowCredentialIDs
            ))

        default:
            throw MobileServiceFailure.unsupported
        }
    }

    private static func presentOptional(_ raw: Any?) -> Any? {
        guard let raw, !(raw is NSNull) else { return nil }
        return raw
    }

    private static func parseCredentialDescriptors(_ raw: Any?) throws -> [Data] {
        guard let raw = presentOptional(raw) else { return [] }
        guard let list = raw as? [Any] else { throw MobileServiceFailure.invalid }
        var ids: [Data] = []
        ids.reserveCapacity(list.count)
        for item in list {
            guard let descriptor = item as? [String: Any],
                  let type = descriptor["type"] as? String,
                  type == "public-key",
                  let idRaw = descriptor["id"] as? String,
                  let idData = MobilePasskeysValidation.decodeBase64URL(
                      idRaw,
                      minBytes: 1,
                      maxBytes: MobilePasskeysValidation.maxCredentialIDBytes
                  ) else {
                throw MobileServiceFailure.invalid
            }
            ids.append(idData)
        }
        return ids
    }

    private static func parsePubKeyCredParams(_ raw: Any?) throws -> [Int] {
        guard let raw = presentOptional(raw) else { return [] }
        guard let list = raw as? [Any] else { throw MobileServiceFailure.invalid }
        var algs: [Int] = []
        algs.reserveCapacity(list.count)
        for item in list {
            guard let param = item as? [String: Any],
                  let type = param["type"] as? String,
                  type == "public-key",
                  let alg = strictInt(param["alg"]) else {
                throw MobileServiceFailure.invalid
            }
            algs.append(alg)
        }
        return algs
    }

    private static func strictInt(_ raw: Any?) -> Int? {
        guard let number = raw as? NSNumber else { return nil }
        #if canImport(CoreFoundation)
        if CFGetTypeID(number) == CFBooleanGetTypeID() { return nil }
        #endif
        let doubleValue = number.doubleValue
        guard doubleValue.isFinite,
              doubleValue >= Double(Int32.min),
              doubleValue <= Double(Int32.max),
              doubleValue.rounded(.towardZero) == doubleValue else {
            return nil
        }
        return Int(doubleValue)
    }
}

enum MobilePasskeysEncoding {
    private struct RegistrationResponseWire: Encodable {
        struct Response: Encodable {
            let clientDataJSON: String
            let attestationObject: String
        }

        let id: String
        let rawId: String
        let type: String
        let authenticatorAttachment: String?
        let response: Response
    }

    private struct AssertionResponseWire: Encodable {
        struct Response: Encodable {
            let clientDataJSON: String
            let authenticatorData: String
            let signature: String
            let userHandle: String?
        }

        let id: String
        let rawId: String
        let type: String
        let authenticatorAttachment: String?
        let response: Response
    }

    static func encodeRegistration(_ payload: MobilePasskeyRegistrationPayload) -> String? {
        guard !payload.credentialID.isEmpty,
              !payload.clientDataJSON.isEmpty,
              !payload.attestationObject.isEmpty else {
            return nil
        }
        let encodedID = MobilePasskeysValidation.encodeBase64URL(payload.credentialID)
        let wire = RegistrationResponseWire(
            id: encodedID,
            rawId: encodedID,
            type: "public-key",
            authenticatorAttachment: payload.authenticatorAttachment?.rawValue,
            response: RegistrationResponseWire.Response(
                clientDataJSON: MobilePasskeysValidation.encodeBase64URL(payload.clientDataJSON),
                attestationObject: MobilePasskeysValidation.encodeBase64URL(payload.attestationObject)
            )
        )
        return encodeBoundedJSON(wire)
    }

    static func encodeAssertion(_ payload: MobilePasskeyAssertionPayload) -> String? {
        guard !payload.credentialID.isEmpty,
              !payload.clientDataJSON.isEmpty,
              !payload.authenticatorData.isEmpty,
              !payload.signature.isEmpty else {
            return nil
        }
        let encodedID = MobilePasskeysValidation.encodeBase64URL(payload.credentialID)
        let encodedUserHandle: String?
        if let handle = payload.userHandle, !handle.isEmpty {
            encodedUserHandle = MobilePasskeysValidation.encodeBase64URL(handle)
        } else {
            encodedUserHandle = nil
        }
        let wire = AssertionResponseWire(
            id: encodedID,
            rawId: encodedID,
            type: "public-key",
            authenticatorAttachment: payload.authenticatorAttachment?.rawValue,
            response: AssertionResponseWire.Response(
                clientDataJSON: MobilePasskeysValidation.encodeBase64URL(payload.clientDataJSON),
                authenticatorData: MobilePasskeysValidation.encodeBase64URL(payload.authenticatorData),
                signature: MobilePasskeysValidation.encodeBase64URL(payload.signature),
                userHandle: encodedUserHandle
            )
        )
        return encodeBoundedJSON(wire)
    }

    private static func encodeBoundedJSON<T: Encodable>(_ value: T) -> String? {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.withoutEscapingSlashes, .sortedKeys]
        guard let data = try? encoder.encode(value),
              !data.isEmpty,
              data.count <= MobilePasskeysValidation.maxResponseJSONBytes else {
            return nil
        }
        let text = String(decoding: data, as: UTF8.self)
        guard !text.contains("\0") else { return nil }
        return text
    }
}

enum MobilePasskeysErrorMapper {
    static func result(for code: MobilePasskeyErrorCode, operation: String) -> MobileServiceResult {
        switch code {
        case .canceled:
            return MobileServiceResult(status: "cancelled", message: "Passkey request cancelled.")
        case .unavailable:
            return MobileServiceResult(status: "unsupported", message: "Passkeys are unavailable on this device.")
        case .invalidResponse:
            return MobileServiceResult(status: "failed", message: "Passkey response was invalid.")
        case .notInteractive:
            return MobileServiceResult(status: "failed", message: "Passkey authentication requires an interactive foreground window.")
        case .notHandled:
            return MobileServiceResult(status: "failed", message: "No matching passkey or provider handled the request.")
        case .failed, .unknown:
            let message = operation == MobilePasskeyRequest.createOperation
                ? "Passkey creation failed."
                : "Passkey sign-in failed."
            return MobileServiceResult(status: "failed", message: message)
        }
    }
}

/// Main-thread-confined flight fence that binds each in-flight passkey request
/// to an immutable per-flight token. Delegate callbacks arriving off the main
/// thread read only the immutable flight generation, hop to the main queue, and
/// compare flight identity and generation strictly on the main thread.
final class MobilePasskeysFlightFence {
    final class Flight {
        let generation: UInt64
        private weak var fence: MobilePasskeysFlightFence?
        private let deliverOnMain: (@escaping () -> Void) -> Void

        fileprivate init(
            generation: UInt64,
            fence: MobilePasskeysFlightFence,
            deliverOnMain: @escaping (@escaping () -> Void) -> Void
        ) {
            self.generation = generation
            self.fence = fence
            self.deliverOnMain = deliverOnMain
        }

        /// Safe to call from any thread; reads no mutable state off the main thread.
        func deliver(_ outcome: MobilePasskeyPresenterOutcome, beforeCallback: (() -> Void)? = nil) {
            let flightGeneration = generation
            deliverOnMain { [weak self] in
                guard let self else { return }
                self.fence?.complete(
                    flight: self,
                    generation: flightGeneration,
                    outcome: outcome,
                    beforeCallback: beforeCallback
                )
            }
        }
    }

    private var generation: UInt64 = 0
    private var activeFlight: Flight?
    private var activeCompletion: ((MobilePasskeyPresenterOutcome) -> Void)?
    private let deliverOnMain: (@escaping () -> Void) -> Void

    init(deliverOnMain: @escaping (@escaping () -> Void) -> Void = { block in
        if Thread.isMainThread {
            block()
        } else {
            DispatchQueue.main.async(execute: block)
        }
    }) {
        self.deliverOnMain = deliverOnMain
    }

    var isActive: Bool {
        precondition(Thread.isMainThread)
        return activeFlight != nil
    }

    func begin(completion: @escaping (MobilePasskeyPresenterOutcome) -> Void) -> Flight {
        precondition(Thread.isMainThread)
        generation &+= 1
        let flight = Flight(generation: generation, fence: self, deliverOnMain: deliverOnMain)
        activeFlight = flight
        activeCompletion = completion
        return flight
    }

    func cancel() {
        precondition(Thread.isMainThread)
        generation &+= 1
        activeFlight = nil
        activeCompletion = nil
    }

    private func complete(
        flight: Flight,
        generation flightGeneration: UInt64,
        outcome: MobilePasskeyPresenterOutcome,
        beforeCallback: (() -> Void)?
    ) {
        precondition(Thread.isMainThread)
        guard activeFlight === flight, self.generation == flightGeneration else { return }
        self.generation &+= 1
        activeFlight = nil
        let callback = activeCompletion
        activeCompletion = nil
        beforeCallback?()
        callback?(outcome)
    }
}

final class MobilePasskeysController {
    private let configuration: MobilePasskeysConfiguration
    private let presenter: MobilePasskeysPresenter
    private let isForegroundActive: () -> Bool
    private let supportsExcludedCredentials: Bool
    private var generation: UInt64 = 0
    private var activeToken: UInt64?
    private var activeOperation: String?
    private var activeCompletion: ((MobileServiceResult) -> Void)?

    init(
        configuration: MobilePasskeysConfiguration,
        presenter: MobilePasskeysPresenter,
        isForegroundActive: @escaping () -> Bool,
        supportsExcludedCredentials: Bool? = nil
    ) {
        self.configuration = configuration
        self.presenter = presenter
        self.isForegroundActive = isForegroundActive
        self.supportsExcludedCredentials = supportsExcludedCredentials ?? configuration.supportsExcludedCredentials
    }

    var isActive: Bool { activeToken != nil }

    func perform(
        _ request: MobilePasskeyRequest,
        nativeServices: Bool,
        admittedAction: Bool,
        completion: @escaping (MobileServiceResult) -> Void
    ) {
        guard nativeServices else {
            completion(MobileServiceResult(status: "unsupported", message: "This device service requires the native iOS renderer."))
            return
        }
        guard request.operation == MobilePasskeyRequest.createOperation
            || request.operation == MobilePasskeyRequest.signInOperation else {
            completion(MobileServiceResult(status: "unsupported", message: "This passkey operation is unavailable."))
            return
        }
        guard configuration.isAvailable else {
            completion(MobileServiceResult(status: "unsupported", message: "Passkeys are unavailable on this device."))
            return
        }
        guard admittedAction, isForegroundActive() else {
            completion(MobileServiceResult(status: "cancelled", message: "Passkey request cancelled."))
            return
        }
        let parsed: MobilePasskeyParsedRequest
        do {
            parsed = try MobilePasskeysParser.parse(operation: request.operation, requestJSON: request.requestJSON)
        } catch MobileServiceFailure.unsupported {
            completion(MobileServiceResult(status: "unsupported", message: "This passkey operation is unavailable."))
            return
        } catch {
            completion(MobileServiceResult(status: "failed", message: "The passkey request is invalid."))
            return
        }
        guard configuration.allows(relyingPartyID: parsed.relyingPartyID) else {
            completion(MobileServiceResult(status: "failed", message: "The passkey request is invalid."))
            return
        }
        if case .create(let options) = parsed {
            if !options.pubKeyCredAlgs.isEmpty
                && !options.pubKeyCredAlgs.contains(MobilePasskeysValidation.es256Algorithm) {
                completion(MobileServiceResult(status: "unsupported", message: "The requested passkey algorithm is not supported on this device."))
                return
            }
            if options.authenticatorAttachment == .crossPlatform {
                completion(MobileServiceResult(status: "unsupported", message: "Cross-platform passkey creation is not supported on this device."))
                return
            }
            if !options.excludeCredentialIDs.isEmpty && !supportsExcludedCredentials {
                completion(MobileServiceResult(status: "unsupported", message: "Passkey credential exclusions require iOS 17.4 or newer."))
                return
            }
        }
        guard activeToken == nil else {
            completion(MobileServiceResult(status: "failed", message: "A passkey request is already active."))
            return
        }

        generation &+= 1
        let token = generation
        activeToken = token
        activeOperation = request.operation
        activeCompletion = completion

        let started = presenter.start(parsed) { [weak self] outcome in
            self?.handleOutcome(token: token, parsed: parsed, outcome: outcome)
        }
        if !started {
            settle(token: token, result: MobileServiceResult(status: "cancelled", message: "Passkeys require an active foreground window."))
        }
    }

    func cancel() {
        guard activeToken != nil else { return }
        generation &+= 1
        activeToken = nil
        activeOperation = nil
        let completion = activeCompletion
        activeCompletion = nil
        presenter.cancel()
        completion?(MobileServiceResult(status: "cancelled", message: "Passkey request cancelled."))
    }

    private func handleOutcome(token: UInt64, parsed: MobilePasskeyParsedRequest, outcome: MobilePasskeyPresenterOutcome) {
        guard activeToken == token else { return }
        let operation = activeOperation ?? parsed.operation
        switch outcome {
        case .registration(let payload):
            guard case .create = parsed,
                  let responseJSON = MobilePasskeysEncoding.encodeRegistration(payload) else {
                settle(token: token, result: MobileServiceResult(status: "failed", message: "Passkey response was invalid."))
                return
            }
            settle(token: token, result: MobileServiceResult(status: "completed", passkey: MobilePasskeyResult(responseJSON: responseJSON)))
        case .assertion(let payload):
            guard case .signIn = parsed,
                  let responseJSON = MobilePasskeysEncoding.encodeAssertion(payload) else {
                settle(token: token, result: MobileServiceResult(status: "failed", message: "Passkey response was invalid."))
                return
            }
            settle(token: token, result: MobileServiceResult(status: "completed", passkey: MobilePasskeyResult(responseJSON: responseJSON)))
        case .error(let code):
            settle(token: token, result: MobilePasskeysErrorMapper.result(for: code, operation: operation))
        }
    }

    private func settle(token: UInt64, result: MobileServiceResult) {
        guard activeToken == token else { return }
        generation &+= 1
        activeToken = nil
        activeOperation = nil
        let completion = activeCompletion
        activeCompletion = nil
        completion?(result)
    }
}

#if canImport(UIKit)
import AuthenticationServices
import UIKit

final class UIKitPasskeysPresenter: NSObject, MobilePasskeysPresenter {
    private final class FlightDelegate: NSObject,
        ASAuthorizationControllerDelegate, ASAuthorizationControllerPresentationContextProviding {
        let flight: MobilePasskeysFlightFence.Flight
        private weak var anchorWindow: UIWindow?
        private weak var fallbackPresenter: UIViewController?
        private let onClearActive: (MobilePasskeysFlightFence.Flight) -> Void

        init(
            flight: MobilePasskeysFlightFence.Flight,
            anchorWindow: UIWindow,
            fallbackPresenter: UIViewController?,
            onClearActive: @escaping (MobilePasskeysFlightFence.Flight) -> Void
        ) {
            self.flight = flight
            self.anchorWindow = anchorWindow
            self.fallbackPresenter = fallbackPresenter
            self.onClearActive = onClearActive
        }

        func presentationAnchor(for controller: ASAuthorizationController) -> ASPresentationAnchor {
            anchorWindow ?? fallbackPresenter?.viewIfLoaded?.window ?? ASPresentationAnchor()
        }

        func authorizationController(controller: ASAuthorizationController, didCompleteWithAuthorization authorization: ASAuthorization) {
            let outcome = UIKitPasskeysPresenter.extractOutcome(from: authorization)
            let flight = self.flight
            let onClearActive = self.onClearActive
            flight.deliver(outcome) {
                onClearActive(flight)
            }
        }

        func authorizationController(controller: ASAuthorizationController, didCompleteWithError error: Error) {
            let outcome = MobilePasskeyPresenterOutcome.error(UIKitPasskeysPresenter.mapError(error))
            let flight = self.flight
            let onClearActive = self.onClearActive
            flight.deliver(outcome) {
                onClearActive(flight)
            }
        }
    }

    private weak var presenter: UIViewController?
    private let supportsExcludedCredentials: Bool
    private let fence = MobilePasskeysFlightFence()
    private var anchorWindow: UIWindow?
    private var activeController: ASAuthorizationController?
    private var activeDelegate: FlightDelegate?

    init(
        presenter: UIViewController?,
        supportsExcludedCredentials: Bool = MobilePasskeysConfiguration.defaultSupportsExcludedCredentials
    ) {
        self.presenter = presenter
        self.supportsExcludedCredentials = supportsExcludedCredentials
    }

    func start(_ request: MobilePasskeyParsedRequest, completion: @escaping (MobilePasskeyPresenterOutcome) -> Void) -> Bool {
        precondition(Thread.isMainThread)
        guard #available(iOS 16.0, *) else {
            completion(.error(.unavailable))
            return true
        }
        guard UIApplication.shared.applicationState == .active,
              let presenter,
              presenter.presentedViewController == nil,
              let window = presenter.viewIfLoaded?.window,
              let windowScene = window.windowScene,
              windowScene.activationState == .foregroundActive else {
            return false
        }

        let provider = ASAuthorizationPlatformPublicKeyCredentialProvider(relyingPartyIdentifier: request.relyingPartyID)
        let authorizationRequest: ASAuthorizationRequest
        switch request {
        case .create(let options):
            if !options.pubKeyCredAlgs.isEmpty
                && !options.pubKeyCredAlgs.contains(MobilePasskeysValidation.es256Algorithm) {
                completion(.error(.unavailable))
                return true
            }
            if options.authenticatorAttachment == .crossPlatform {
                completion(.error(.unavailable))
                return true
            }
            let registration = provider.createCredentialRegistrationRequest(
                challenge: options.challenge,
                name: options.userName,
                userID: options.userID
            )
            if let displayName = options.userDisplayName, !displayName.isEmpty {
                registration.displayName = displayName
            }
            if let uv = options.userVerification {
                registration.userVerificationPreference = Self.mapUserVerification(uv)
            }
            if let attestation = options.attestation {
                registration.attestationPreference = Self.mapAttestation(attestation)
            }
            if !options.excludeCredentialIDs.isEmpty {
                guard supportsExcludedCredentials else {
                    completion(.error(.unavailable))
                    return true
                }
                if #available(iOS 17.4, macCatalyst 16.6, *) {
                    registration.excludedCredentials = options.excludeCredentialIDs.map {
                        ASAuthorizationPlatformPublicKeyCredentialDescriptor(credentialID: $0)
                    }
                } else {
                    completion(.error(.unavailable))
                    return true
                }
            }
            authorizationRequest = registration
        case .signIn(let options):
            let assertion = provider.createCredentialAssertionRequest(challenge: options.challenge)
            if let uv = options.userVerification {
                assertion.userVerificationPreference = Self.mapUserVerification(uv)
            }
            if !options.allowCredentialIDs.isEmpty {
                assertion.allowedCredentials = options.allowCredentialIDs.map {
                    ASAuthorizationPlatformPublicKeyCredentialDescriptor(credentialID: $0)
                }
            }
            authorizationRequest = assertion
        }

        let flight = fence.begin(completion: completion)
        let flightDelegate = FlightDelegate(
            flight: flight,
            anchorWindow: window,
            fallbackPresenter: presenter,
            onClearActive: { [weak self] finishedFlight in
                self?.clearActive(matching: finishedFlight)
            }
        )
        anchorWindow = window
        activeDelegate = flightDelegate
        let authController = ASAuthorizationController(authorizationRequests: [authorizationRequest])
        authController.delegate = flightDelegate
        authController.presentationContextProvider = flightDelegate
        activeController = authController
        authController.performRequests()
        return true
    }

    func cancel() {
        precondition(Thread.isMainThread)
        fence.cancel()
        let active = activeController
        activeController = nil
        activeDelegate = nil
        anchorWindow = nil
        active?.delegate = nil
        active?.presentationContextProvider = nil
        if #available(iOS 16.0, *) {
            active?.cancel()
        }
    }

    private func clearActive(matching flight: MobilePasskeysFlightFence.Flight) {
        precondition(Thread.isMainThread)
        guard activeDelegate?.flight === flight else { return }
        activeController?.delegate = nil
        activeController?.presentationContextProvider = nil
        activeController = nil
        activeDelegate = nil
        anchorWindow = nil
    }

    private static func extractOutcome(from authorization: ASAuthorization) -> MobilePasskeyPresenterOutcome {
        if let registration = authorization.credential as? ASAuthorizationPlatformPublicKeyCredentialRegistration {
            guard let attestationObject = registration.rawAttestationObject else {
                return .error(.invalidResponse)
            }
            let attachment: MobilePasskeyAuthenticatorAttachment?
            if #available(iOS 16.6, macCatalyst 16.6, *) {
                attachment = mapAttachment(registration.attachment)
            } else {
                attachment = .platform
            }
            return .registration(MobilePasskeyRegistrationPayload(
                credentialID: registration.credentialID,
                clientDataJSON: registration.rawClientDataJSON,
                attestationObject: attestationObject,
                authenticatorAttachment: attachment
            ))
        } else if let assertion = authorization.credential as? ASAuthorizationPlatformPublicKeyCredentialAssertion {
            guard let authenticatorData = assertion.rawAuthenticatorData,
                  let signature = assertion.signature else {
                return .error(.invalidResponse)
            }
            let attachment: MobilePasskeyAuthenticatorAttachment?
            if #available(iOS 16.6, macCatalyst 16.6, *) {
                attachment = mapAttachment(assertion.attachment)
            } else {
                attachment = .platform
            }
            return .assertion(MobilePasskeyAssertionPayload(
                credentialID: assertion.credentialID,
                clientDataJSON: assertion.rawClientDataJSON,
                authenticatorData: authenticatorData,
                signature: signature,
                userHandle: assertion.userID,
                authenticatorAttachment: attachment
            ))
        } else {
            return .error(.invalidResponse)
        }
    }

    @available(iOS 16.6, macCatalyst 16.6, *)
    private static func mapAttachment(_ attachment: ASAuthorizationPublicKeyCredentialAttachment) -> MobilePasskeyAuthenticatorAttachment? {
        switch attachment {
        case .platform: return .platform
        case .crossPlatform: return .crossPlatform
        @unknown default: return nil
        }
    }

    private static func mapUserVerification(_ preference: MobilePasskeyUserVerification) -> ASAuthorizationPublicKeyCredentialUserVerificationPreference {
        switch preference {
        case .preferred: return .preferred
        case .required: return .required
        case .discouraged: return .discouraged
        }
    }

    private static func mapAttestation(_ attestation: MobilePasskeyAttestation) -> ASAuthorizationPublicKeyCredentialAttestationKind {
        switch attestation {
        case .none: return .none
        case .indirect: return .indirect
        case .direct: return .direct
        case .enterprise: return .enterprise
        }
    }

    private static func mapError(_ error: Error) -> MobilePasskeyErrorCode {
        guard let authError = error as? ASAuthorizationError else {
            return .failed
        }
        switch authError.code {
        case .canceled: return .canceled
        case .invalidResponse: return .invalidResponse
        case .notHandled: return .notHandled
        case .notInteractive: return .notInteractive
        case .failed: return .failed
        case .unknown: return .unknown
        default:
            // ASAuthorizationError.deviceNotConfiguredForPasskeyCreation (rawValue 1010 on iOS 19+).
            if authError.errorCode == 1010 { return .unavailable }
            return .failed
        }
    }
}
#endif
