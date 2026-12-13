package ios

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/passkeys"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestPasskeysSwiftContracts(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()

	challenge := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	userID := base64.RawURLEncoding.EncodeToString([]byte("user-canary-42"))
	excludeID := base64.RawURLEncoding.EncodeToString([]byte{0x01, 0x02, 0xfb, 0xff})
	allowID := base64.RawURLEncoding.EncodeToString([]byte{0x03, 0x04, 0xfe, 0xff})

	createReq := nativeui.ServiceRequest{
		ID: "passkey-create",
		Passkey: &passkeys.Request{
			Operation:   passkeys.Create,
			RequestJSON: `{"challenge":"` + challenge + `","rp":{"id":"example.com","name":"Example"},"user":{"id":"` + userID + `","name":"alice@example.com","displayName":"Alice"},"attestation":"direct","authenticatorSelection":{"userVerification":"required"},"excludeCredentials":[{"type":"public-key","id":"` + excludeID + `"}],"pubKeyCredParams":[{"type":"public-key","alg":-7},{"type":"public-key","alg":-257}]}`,
		},
	}
	signInReq := nativeui.ServiceRequest{
		ID: "passkey-signin",
		Passkey: &passkeys.Request{
			Operation:   passkeys.SignIn,
			RequestJSON: `{"challenge":"` + challenge + `","rpId":"auth.example.com","userVerification":"preferred","allowCredentials":[{"type":"public-key","id":"` + allowID + `"}]}`,
		},
	}

	writeJSON := func(name string, value any) string {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	createReqPath := writeJSON("create-request.json", createReq)
	signInReqPath := writeJSON("signin-request.json", signInReq)
	createOutPath := filepath.Join(directory, "create-result.json")
	signInOutPath := filepath.Join(directory, "signin-result.json")
	signInNoHandleOutPath := filepath.Join(directory, "signin-nohandle-result.json")

	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	compileRunChecks(t, directory, "passkeys-checks", "import Foundation\n"+draftDTOs(t)+passkeysSwiftChecks,
		"passkeys Swift checks do not compile", "passkeys Swift contract regression",
		append([]string{"-O"}, sources...),
		[]string{createReqPath, signInReqPath, createOutPath, signInOutPath, signInNoHandleOutPath})

	// Round-trip Swift registration output through Go's device/passkeys validator and inspect WebAuthn JSON.
	decodeResult := func(path string, req *passkeys.Request) map[string]any {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var result nativeui.ServiceResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatalf("Swift result %s did not decode into nativeui.ServiceResult: %v (%s)", filepath.Base(path), err, raw)
		}
		if result.Status != nativeui.EffectCompleted || result.Passkey == nil {
			t.Fatalf("Swift passkey result %s = %+v, want completed with Passkey", filepath.Base(path), result)
		}
		if err := req.Accept(result.Passkey); err != nil {
			t.Fatalf("Go passkeys validator rejected Swift result %s: %v", filepath.Base(path), err)
		}
		if strings.Contains(result.Passkey.ResponseJSON, `\/`) {
			t.Fatalf("responseJSON escaped forward slashes: %s", result.Passkey.ResponseJSON)
		}
		if result.Permission != "" || result.Identifier != "" || result.File != nil || result.DurationMillis != 0 || result.Transcript != "" {
			t.Fatalf("Swift passkey result carried unexpected extra fields: %+v", result)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(result.Passkey.ResponseJSON), &payload); err != nil {
			t.Fatalf("responseJSON did not parse as JSON object: %v", err)
		}
		return payload
	}

	regPayload := decodeResult(createOutPath, createReq.Passkey)
	wantCredID := base64.RawURLEncoding.EncodeToString([]byte{0xfb, 0xff, 0xfe, 0x10, 0x20})
	if regPayload["id"] != wantCredID || regPayload["rawId"] != wantCredID ||
		regPayload["type"] != "public-key" || regPayload["authenticatorAttachment"] != "platform" {
		t.Fatalf("unexpected registration credential envelope: %+v", regPayload)
	}
	regResp, _ := regPayload["response"].(map[string]any)
	gotClientData, err := base64.RawURLEncoding.DecodeString(regResp["clientDataJSON"].(string))
	if err != nil || string(gotClientData) != `{"type":"webauthn.create","origin":"https://example.com"}` {
		t.Fatalf("registration clientDataJSON mismatch: %q, err=%v", gotClientData, err)
	}
	gotAttestation, err := base64.RawURLEncoding.DecodeString(regResp["attestationObject"].(string))
	if err != nil || !bytes.Equal(gotAttestation, []byte{0xa1, 0xfb, 0xff, 0x01}) {
		t.Fatalf("registration attestationObject mismatch: %x, err=%v", gotAttestation, err)
	}

	assertPayload := decodeResult(signInOutPath, signInReq.Passkey)
	if assertPayload["id"] != wantCredID || assertPayload["rawId"] != wantCredID ||
		assertPayload["type"] != "public-key" || assertPayload["authenticatorAttachment"] != "platform" {
		t.Fatalf("unexpected assertion credential envelope: %+v", assertPayload)
	}
	assertResp, _ := assertPayload["response"].(map[string]any)
	gotAuthData, err := base64.RawURLEncoding.DecodeString(assertResp["authenticatorData"].(string))
	if err != nil || !bytes.Equal(gotAuthData, []byte{0x11, 0x22, 0xfb, 0xfe}) {
		t.Fatalf("assertion authenticatorData mismatch: %x, err=%v", gotAuthData, err)
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(assertResp["signature"].(string))
	if err != nil || !bytes.Equal(gotSig, []byte{0x30, 0x44, 0xff, 0x02}) {
		t.Fatalf("assertion signature mismatch: %x, err=%v", gotSig, err)
	}
	gotHandle, err := base64.RawURLEncoding.DecodeString(assertResp["userHandle"].(string))
	if err != nil || string(gotHandle) != "user-canary-42" {
		t.Fatalf("assertion userHandle mismatch: %q, err=%v", gotHandle, err)
	}

	noHandlePayload := decodeResult(signInNoHandleOutPath, signInReq.Passkey)
	noHandleResp, _ := noHandlePayload["response"].(map[string]any)
	if _, present := noHandleResp["userHandle"]; present {
		t.Fatalf("empty/nil userHandle must be omitted from assertion responseJSON: %+v", noHandleResp)
	}
}

func TestPasskeysUIKitWiringAndSimulatorCompile(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrPasskeys.swift": {
			"import AuthenticationServices",
			"ASAuthorizationPlatformPublicKeyCredentialProvider",
			"ASAuthorizationController",
			"presentationAnchor(for controller: ASAuthorizationController)",
			"windowScene.activationState == .foregroundActive",
			"UIApplication.shared.applicationState == .active",
			"presenter.presentedViewController == nil",
			".withoutEscapingSlashes",
			"active?.cancel()",
		},
		"GofastrServiceRunner.swift": {
			`"passkeys/v1": passkeys.isAvailable ? "available" : "unavailable"`,
			"request.passkey != nil",
			"performPasskeys(passkey, token: token)",
			"passkeysController.cancel()",
			"UIKitPasskeysPresenter(presenter: presenter)",
		},
		"GofastrForeground.swift": {
			"func suspendPasskeys()",
			"func cancelPasskeys(for source: UIViewController)",
			"passkeysConfiguration: MobilePasskeysConfiguration = .disabled",
		},
		"GofastrNative.swift": {
			`operations["passkeys/v1"] = ["create", "sign-in"]`,
			"passkeys: MobilePasskeysConfiguration = .disabled",
			"host.foreground.suspendPasskeys()",
			"host.foreground.cancelPasskeys(for: self)",
			"passkeysConfiguration: host.backend.passkeys",
		},
		"GofastrComponents.swift": {
			`"passkeys/v1"`,
		},
	}, "%s lost passkeys UIKit guard")

	// WebView-shared capabilities() must NOT advertise passkeys/v1.
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	_, afterCaps, found := strings.Cut(runner, "public static func capabilities()")
	capsBlock, _, closed := strings.Cut(afterCaps, "public func perform(")
	if !found || !closed {
		t.Fatal("could not locate GofastrServiceRunner.capabilities()")
	}
	if strings.Contains(capsBlock, "passkeys/v1") {
		t.Fatal("WebView-shared capabilities() must not advertise passkeys/v1")
	}

	// Passkeys dispatch must run before the generic missing-presenter failed guard.
	passkeyDispatch := strings.Index(runner, "if let passkey = request.passkey")
	missingPresenterGuard := strings.Index(runner, "The service has no available foreground presenter.")
	if passkeyDispatch < 0 || missingPresenterGuard < 0 || passkeyDispatch >= missingPresenterGuard {
		t.Fatal("passkeys dispatch must run before the generic missing-presenter failed guard")
	}

	// Zero logging in GofastrPasskeys.swift.
	passkeysSource := readSource(t, Sources, "GofastrPasskeys.swift")
	for _, forbidden := range []string{"NSLog(", "print(", "os_log(", "Logger("} {
		if strings.Contains(passkeysSource, forbidden) {
			t.Errorf("GofastrPasskeys.swift must not log: found %s", forbidden)
		}
	}

	// Verify full iOS Simulator SDK library compilation (linking AuthenticationServices)
	// with zero warnings in GofastrPasskeys.swift.
	directory := t.TempDir()
	args := uikitSimulatorArguments(t, directory, "-O", "-parse-as-library", "-emit-library", "-module-name", "GofastrPasskeysChecks",
		"-o", filepath.Join(directory, "libGofastrPasskeysChecks.dylib"))
	args = append(args, swiftDirectorySources(t, directory, Sources)...)
	output, err := exec.Command("xcrun", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("iOS Simulator SDK passkeys compilation failed: %v\n%s", err, output)
	}
	if strings.Contains(string(output), "GofastrPasskeys.swift:") {
		t.Fatalf("GofastrPasskeys.swift produced compiler warnings:\n%s", output)
	}
}

const passkeysSwiftChecks = `
final class FakePasskeysPresenter: MobilePasskeysPresenter {
    var canPresent = true
    private(set) var startCalls = 0
    private(set) var cancelCalls = 0
    private(set) var lastRequest: MobilePasskeyParsedRequest?
    private(set) var callbacks: [(MobilePasskeyPresenterOutcome) -> Void] = []
    var onCancelCallback: ((MobilePasskeyPresenterOutcome) -> Void)?

    func start(_ request: MobilePasskeyParsedRequest, completion: @escaping (MobilePasskeyPresenterOutcome) -> Void) -> Bool {
        startCalls += 1
        lastRequest = request
        guard canPresent else { return false }
        callbacks.append(completion)
        return true
    }

    func cancel() {
        cancelCalls += 1
        if let onCancelCallback, let last = callbacks.last {
            onCancelCallback(.error(.canceled))
            _ = last
        }
    }
}

@main
enum PasskeysChecks {
    static func main() throws {
        let decoder = JSONDecoder()
        let createReq = try decoder.decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let signInReq = try decoder.decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        try createReq.validate()
        try signInReq.validate()
        let createPasskey = createReq.passkey!
        let signInPasskey = signInReq.passkey!

        // 1. Configuration and platform gating (iOS 16+ vs < iOS 16, invalid RP IDs filtered).
        precondition(!MobilePasskeysConfiguration.disabled.isAvailable)
        precondition(!MobilePasskeysConfiguration(relyingPartyIDs: ["localhost", "https://example.com", "Example.com", "*.example.com"]).isAvailable)
        let preIOS16 = MobilePasskeysConfiguration(relyingPartyIDs: ["example.com"], platformSupported: false)
        precondition(!preIOS16.isAvailable)
        let config = MobilePasskeysConfiguration(relyingPartyIDs: ["example.com", "auth.example.com", "example.com", "bad..host"], platformSupported: true)
        precondition(config.isAvailable)
        precondition(config.relyingPartyIDs == ["example.com", "auth.example.com"])
        precondition(config.allows(relyingPartyID: "example.com"))
        precondition(config.allows(relyingPartyID: "auth.example.com"))
        precondition(!config.allows(relyingPartyID: "evil.com"))

        // 2. ServiceRequest validation rejects commit: true, combined services, and unknown operations.
        let committingWire = Data(#"{"id":"pk","commit":true,"passkey":{"operation":"sign-in","requestJSON":"{\"challenge\":\"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY\",\"rpId\":\"example.com\"}"}}"#.utf8)
        do {
            try decoder.decode(MobileServiceRequest.self, from: committingWire).validate()
            preconditionFailure("accepted committing passkey request")
        } catch MobileServiceFailure.invalid {}

        let combinedWire = Data(#"{"id":"pk","clipboard":{"text":"x"},"passkey":{"operation":"sign-in","requestJSON":"{\"challenge\":\"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY\",\"rpId\":\"example.com\"}"}}"#.utf8)
        do {
            try decoder.decode(MobileServiceRequest.self, from: combinedWire).validate()
            preconditionFailure("accepted combined passkey and clipboard request")
        } catch MobileServiceFailure.invalid {}

        for badOp in ["", "delete", "CREATE", "sign-in "] {
            do {
                try MobilePasskeyRequest(operation: badOp, requestJSON: signInPasskey.requestJSON).validate()
                preconditionFailure("accepted invalid passkey operation \(badOp)")
            } catch MobileServiceFailure.unsupported {}
        }

        // 3. Base64URL and WebAuthn request parsing & rejection.
        let validChallenge = "MDEyMzQ1Njc4OWFiY2RlZg" // 16 bytes
        let paddedChallenge = "MDEyMzQ1Njc4OWFiY2RlZg=="
        let stdBase64Challenge = "++++////0123456789abcd"
        let shortChallenge = "c2hvcnQ" // 5 bytes
        let nonCanonicalB64 = "MDEyMzQ1Njc4OWFiY2RlZh" // trailing non-zero padding bits for 16 bytes
        let longUserID = MobilePasskeysValidation.encodeBase64URL(Data(repeating: 0x41, count: 65))
        let oversized = "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"example.com\",\"pad\":\"\(String(repeating: "a", count: 16384))\"}"

        let badCreatePayloads = [
            "",
            "{}",
            "[]",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}\0",
            "{\"challenge\":\"\(paddedChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}",
            "{\"challenge\":\"\(stdBase64Challenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}",
            "{\"challenge\":\"\(shortChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}",
            "{\"challenge\":\"\(nonCanonicalB64)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"localhost\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"Example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"\",\"name\":\"alice\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"\(longUserID)\",\"name\":\"alice\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"   \"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\\n\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\",\"displayName\":123}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"attestation\":\"bogus\"}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"authenticatorSelection\":{\"userVerification\":\"bogus\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"excludeCredentials\":[{\"type\":\"other\",\"id\":\"AQID\"}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"excludeCredentials\":[{\"type\":\"public-key\",\"id\":\"bad+id=\"}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"pubKeyCredParams\":[{\"type\":\"public-key\",\"alg\":true}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"example.com\"}"
        ]
        for bad in badCreatePayloads {
            do {
                _ = try MobilePasskeysParser.parse(operation: "create", requestJSON: bad)
                preconditionFailure("accepted invalid create payload: \(bad)")
            } catch MobileServiceFailure.invalid {}
        }

        let badSignInPayloads = [
            "",
            "{}",
            oversized,
            "{\"challenge\":\"\(paddedChallenge)\",\"rpId\":\"example.com\"}",
            "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"https://example.com\"}",
            "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"127.0.0.1\"}",
            "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"example.com\",\"userVerification\":\"bogus\"}",
            "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"example.com\",\"allowCredentials\":[{\"type\":\"public-key\",\"id\":\"bad+id=\"}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"}}"
        ]
        for bad in badSignInPayloads {
            do {
                _ = try MobilePasskeysParser.parse(operation: "sign-in", requestJSON: bad)
                preconditionFailure("accepted invalid sign-in payload: \(bad)")
            } catch MobileServiceFailure.invalid {}
        }

        // 4. RP ID mismatch refusal with zero presenter invocations and zero secret leakage.
        let mismatchPresenter = FakePasskeysPresenter()
        let mismatchController = MobilePasskeysController(configuration: config, presenter: mismatchPresenter, isForegroundActive: { true })
        for (op, payload) in [
            ("create", "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"evil.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}"),
            ("create", "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"sub.example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}"),
            ("sign-in", "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"evil.com\"}"),
            ("sign-in", "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"sub.example.com\"}")
        ] {
            var results: [MobileServiceResult] = []
            mismatchController.perform(MobilePasskeyRequest(operation: op, requestJSON: payload), nativeServices: true, admittedAction: true) {
                results.append($0)
            }
            precondition(results.count == 1 && results[0].status == "failed")
            precondition(results[0].passkey == nil && results[0].wire["passkey"] == nil)
            let msg = results[0].message ?? ""
            precondition(!msg.contains("evil.com") && !msg.contains("sub.example.com") && !msg.contains(validChallenge))
        }
        precondition(mismatchPresenter.startCalls == 0, "RP mismatch must never invoke presenter")

        // 5. Registration happy path + parsed WebAuthn fields verification + Go round-trip file.
        let createPresenter = FakePasskeysPresenter()
        let createController = MobilePasskeysController(configuration: config, presenter: createPresenter, isForegroundActive: { true })
        var createResults: [MobileServiceResult] = []
        createController.perform(createPasskey, nativeServices: true, admittedAction: true) { createResults.append($0) }
        precondition(createPresenter.startCalls == 1 && createController.isActive)
        if case .create(let parsedCreate)? = createPresenter.lastRequest {
            precondition(parsedCreate.relyingPartyID == "example.com")
            precondition(parsedCreate.challenge == Data("0123456789abcdef0123456789abcdef".utf8))
            precondition(parsedCreate.userID == Data("user-canary-42".utf8))
            precondition(parsedCreate.userName == "alice@example.com")
            precondition(parsedCreate.userDisplayName == "Alice")
            precondition(parsedCreate.attestation == .direct)
            precondition(parsedCreate.userVerification == .required)
            precondition(parsedCreate.excludeCredentialIDs == [Data([0x01, 0x02, 0xfb, 0xff])])
            precondition(parsedCreate.pubKeyCredAlgs == [-7, -257])
        } else {
            preconditionFailure("expected parsed create options")
        }

        // Concurrent request while active is rejected cleanly without touching presenter.
        var concurrentResults: [MobileServiceResult] = []
        createController.perform(signInPasskey, nativeServices: true, admittedAction: true) { concurrentResults.append($0) }
        precondition(concurrentResults.count == 1 && concurrentResults[0].status == "failed")
        precondition(createPresenter.startCalls == 1)

        // Complete registration and verify one-shot settlement (duplicate callback ignored).
        let credID = Data([0xfb, 0xff, 0xfe, 0x10, 0x20])
        let regPayload = MobilePasskeyRegistrationPayload(
            credentialID: credID,
            clientDataJSON: Data(#"{"type":"webauthn.create","origin":"https://example.com"}"#.utf8),
            attestationObject: Data([0xa1, 0xfb, 0xff, 0x01])
        )
        createPresenter.callbacks[0](.registration(regPayload))
        createPresenter.callbacks[0](.registration(regPayload))
        precondition(!createController.isActive && createResults.count == 1 && createResults[0].status == "completed")
        try Data(createResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[3]))

        // 6. Sign-in happy path (with userHandle and without userHandle) + Go round-trip files.
        let signInPresenter = FakePasskeysPresenter()
        let signInController = MobilePasskeysController(configuration: config, presenter: signInPresenter, isForegroundActive: { true })
        var signInResults: [MobileServiceResult] = []
        signInController.perform(signInPasskey, nativeServices: true, admittedAction: true) { signInResults.append($0) }
        precondition(signInPresenter.startCalls == 1)
        if case .signIn(let parsedSignIn)? = signInPresenter.lastRequest {
            precondition(parsedSignIn.relyingPartyID == "auth.example.com")
            precondition(parsedSignIn.userVerification == .preferred)
            precondition(parsedSignIn.allowCredentialIDs == [Data([0x03, 0x04, 0xfe, 0xff])])
        } else {
            preconditionFailure("expected parsed sign-in options")
        }
        signInPresenter.callbacks[0](.assertion(MobilePasskeyAssertionPayload(
            credentialID: credID,
            clientDataJSON: Data(#"{"type":"webauthn.get","origin":"https://auth.example.com"}"#.utf8),
            authenticatorData: Data([0x11, 0x22, 0xfb, 0xfe]),
            signature: Data([0x30, 0x44, 0xff, 0x02]),
            userHandle: Data("user-canary-42".utf8)
        )))
        precondition(signInResults.count == 1 && signInResults[0].status == "completed")
        try Data(signInResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[4]))

        var noHandleResults: [MobileServiceResult] = []
        signInController.perform(signInPasskey, nativeServices: true, admittedAction: true) { noHandleResults.append($0) }
        signInPresenter.callbacks[1](.assertion(MobilePasskeyAssertionPayload(
            credentialID: credID,
            clientDataJSON: Data(#"{"type":"webauthn.get","origin":"https://auth.example.com"}"#.utf8),
            authenticatorData: Data([0x11, 0x22, 0xfb, 0xfe]),
            signature: Data([0x30, 0x44, 0xff, 0x02]),
            userHandle: Data()
        )))
        precondition(noHandleResults.count == 1 && noHandleResults[0].status == "completed")
        try Data(noHandleResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[5]))

        // Mismatched credential response (assertion returned for create) fails safely without payload.
        var wrongTypeResults: [MobileServiceResult] = []
        createController.perform(createPasskey, nativeServices: true, admittedAction: true) { wrongTypeResults.append($0) }
        createPresenter.callbacks[1](.assertion(MobilePasskeyAssertionPayload(
            credentialID: credID,
            clientDataJSON: Data("{}".utf8),
            authenticatorData: Data([0x01]),
            signature: Data([0x02]),
            userHandle: nil
        )))
        precondition(wrongTypeResults.count == 1 && wrongTypeResults[0].status == "failed" && wrongTypeResults[0].wire["passkey"] == nil)

        // 7. Error mapping across all ASAuthorizationError categories.
        let errorCases: [(MobilePasskeyErrorCode, String)] = [
            (.canceled, "cancelled"),
            (.unavailable, "unsupported"),
            (.failed, "failed"),
            (.invalidResponse, "failed"),
            (.notHandled, "failed"),
            (.notInteractive, "failed"),
            (.unknown, "failed")
        ]
        for (code, expectedStatus) in errorCases {
            let p = FakePasskeysPresenter()
            let c = MobilePasskeysController(configuration: config, presenter: p, isForegroundActive: { true })
            var out: [MobileServiceResult] = []
            c.perform(signInPasskey, nativeServices: true, admittedAction: true) { out.append($0) }
            p.callbacks[0](.error(code))
            precondition(out.count == 1 && out[0].status == expectedStatus, "error \(code) mapped to \(out.first?.status ?? "nil"), want \(expectedStatus)")
            precondition(out[0].wire["passkey"] == nil)
            let message = out[0].message ?? ""
            precondition(!message.contains("auth.example.com") && !message.contains("0123456789abcdef"))
        }

        // Non-completed MobileServiceResult never emits passkey payload on the wire.
        for status in ["cancelled", "unsupported", "failed", "denied"] {
            let result = MobileServiceResult(status: status, passkey: MobilePasskeyResult(responseJSON: #"{"id":"secret"}"#))
            precondition(result.wire["passkey"] == nil)
        }

        // 8. Gating: WebView, unconfigured, pre-iOS 16, unadmitted, background, missing window scene.
        let gatedPresenter = FakePasskeysPresenter()
        let gatedController = MobilePasskeysController(configuration: config, presenter: gatedPresenter, isForegroundActive: { true })
        var webViewOut: [MobileServiceResult] = []
        gatedController.perform(signInPasskey, nativeServices: false, admittedAction: true) { webViewOut.append($0) }
        precondition(webViewOut.count == 1 && webViewOut[0].status == "unsupported" && gatedPresenter.startCalls == 0)

        let disabledController = MobilePasskeysController(configuration: .disabled, presenter: gatedPresenter, isForegroundActive: { true })
        var disabledOut: [MobileServiceResult] = []
        disabledController.perform(signInPasskey, nativeServices: true, admittedAction: true) { disabledOut.append($0) }
        precondition(disabledOut.count == 1 && disabledOut[0].status == "unsupported" && gatedPresenter.startCalls == 0)

        let pre16Controller = MobilePasskeysController(configuration: preIOS16, presenter: gatedPresenter, isForegroundActive: { true })
        var pre16Out: [MobileServiceResult] = []
        pre16Controller.perform(signInPasskey, nativeServices: true, admittedAction: true) { pre16Out.append($0) }
        precondition(pre16Out.count == 1 && pre16Out[0].status == "unsupported" && gatedPresenter.startCalls == 0)

        var unadmittedOut: [MobileServiceResult] = []
        gatedController.perform(signInPasskey, nativeServices: true, admittedAction: false) { unadmittedOut.append($0) }
        precondition(unadmittedOut.count == 1 && unadmittedOut[0].status == "cancelled" && gatedPresenter.startCalls == 0)

        let bgController = MobilePasskeysController(configuration: config, presenter: gatedPresenter, isForegroundActive: { false })
        var bgOut: [MobileServiceResult] = []
        bgController.perform(signInPasskey, nativeServices: true, admittedAction: true) { bgOut.append($0) }
        precondition(bgOut.count == 1 && bgOut[0].status == "cancelled" && gatedPresenter.startCalls == 0)

        let noScenePresenter = FakePasskeysPresenter()
        noScenePresenter.canPresent = false
        let noSceneController = MobilePasskeysController(configuration: config, presenter: noScenePresenter, isForegroundActive: { true })
        var noSceneOut: [MobileServiceResult] = []
        noSceneController.perform(signInPasskey, nativeServices: true, admittedAction: true) { noSceneOut.append($0) }
        precondition(noScenePresenter.startCalls == 1 && !noSceneController.isActive)
        precondition(noSceneOut.count == 1 && noSceneOut[0].status == "cancelled")

        // 9. In-flight cancellation & stale-callback fencing across flights.
        let fencePresenter = FakePasskeysPresenter()
        let fenceController = MobilePasskeysController(configuration: config, presenter: fencePresenter, isForegroundActive: { true })
        var flight1Results: [MobileServiceResult] = []
        fenceController.perform(createPasskey, nativeServices: true, admittedAction: true) { flight1Results.append($0) }
        let staleFlight1Callback = fencePresenter.callbacks[0]
        // Even if presenter synchronously invokes callback inside cancel(), controller settles once.
        fencePresenter.onCancelCallback = { outcome in staleFlight1Callback(outcome) }
        fenceController.cancel()
        precondition(fencePresenter.cancelCalls == 1 && !fenceController.isActive)
        precondition(flight1Results.count == 1 && flight1Results[0].status == "cancelled")

        // Start flight 2, then fire stale flight 1 success & error callbacks -> must not affect flight 2!
        fencePresenter.onCancelCallback = nil
        var flight2Results: [MobileServiceResult] = []
        fenceController.perform(signInPasskey, nativeServices: true, admittedAction: true) { flight2Results.append($0) }
        staleFlight1Callback(.registration(regPayload))
        staleFlight1Callback(.error(.failed))
        precondition(flight1Results.count == 1 && flight2Results.isEmpty && fenceController.isActive)

        // Flight 2 settles cleanly with its own callback.
        fencePresenter.callbacks[1](.assertion(MobilePasskeyAssertionPayload(
            credentialID: credID,
            clientDataJSON: Data(#"{"type":"webauthn.get"}"#.utf8),
            authenticatorData: Data([0x01, 0x02]),
            signature: Data([0x03, 0x04]),
            userHandle: nil
        )))
        precondition(flight2Results.count == 1 && flight2Results[0].status == "completed" && !fenceController.isActive)

        // 10. Hello capability/operation advertisement and selective legacy downgrade.
        let initial = MobileHelloNegotiation(
            capabilities: [
                "navigation/v1": "available",
                "lifecycle/v1": "available",
                "store-review/v1": "available",
                "passkeys/v1": "available"
            ],
            operations: [
                "store-review/v1": ["request"],
                "passkeys/v1": ["create", "sign-in"]
            ]
        )
        let helloWire = initial.helloPayload()
        precondition((helloWire["capabilities"] as? [String: String])?["passkeys/v1"] == "available")
        precondition((helloWire["operations"] as? [String: [String]])?["passkeys/v1"] == ["create", "sign-in"])

        let withoutPasskeysCap = initial.retry(
            transportError: nil,
            protocolError: #"nativeui: invalid capability "passkeys/v1""#
        )!
        precondition(withoutPasskeysCap.capabilities["passkeys/v1"] == nil)
        precondition(withoutPasskeysCap.operations["passkeys/v1"] == nil)
        precondition(withoutPasskeysCap.capabilities["store-review/v1"] == "available")
        precondition(withoutPasskeysCap.operations["store-review/v1"] == ["request"])
        precondition(withoutPasskeysCap.retry(transportError: nil, protocolError: #"nativeui: invalid capability "passkeys/v1""#) == nil)

        for opErr in [
            #"nativeui: invalid operations for capability "passkeys/v1""#,
            #"nativeui: invalid operation for capability "passkeys/v1""#,
            #"nativeui: invalid operation "create" for capability "passkeys/v1""#
        ] {
            let withoutPasskeysOps = initial.retry(transportError: nil, protocolError: opErr)!
            precondition(withoutPasskeysOps.capabilities["passkeys/v1"] == nil)
            precondition(withoutPasskeysOps.operations["passkeys/v1"] == nil)
            precondition(withoutPasskeysOps.operations["store-review/v1"] == ["request"])
            precondition(withoutPasskeysOps.retry(transportError: nil, protocolError: opErr) == nil)
        }

        let legacyNoOps = initial.retry(transportError: "nativeui: invalid command", protocolError: nil)!
        precondition(!legacyNoOps.includeOperations)
        precondition(legacyNoOps.capabilities["passkeys/v1"] == nil)
        precondition(legacyNoOps.capabilities["navigation/v1"] == "available")
        precondition(legacyNoOps.helloPayload()["operations"] == nil)
    }
}
`
