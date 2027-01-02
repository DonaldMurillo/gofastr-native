package ios

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"text/template"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/authentication"
	"github.com/DonaldMurillo/gofastr-native/device/bluetoothle"
	"github.com/DonaldMurillo/gofastr-native/device/brightness"
	"github.com/DonaldMurillo/gofastr-native/device/browser"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/handoff"
	"github.com/DonaldMurillo/gofastr-native/device/jobs"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/nfc"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/orientation"
	"github.com/DonaldMurillo/gofastr-native/device/passkeys"
	"github.com/DonaldMurillo/gofastr-native/device/push"
	"github.com/DonaldMurillo/gofastr-native/device/refresh"
	"github.com/DonaldMurillo/gofastr-native/device/securestore"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/statusbar"
	"github.com/DonaldMurillo/gofastr-native/device/storereview"
	"github.com/DonaldMurillo/gofastr-native/device/widgets"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	webhost "github.com/DonaldMurillo/gofastr-native/mobilehost/ios"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func assertNativeOnlyDispatch(t *testing.T, capName, dispatchSnippet string) {
	t.Helper()
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	_, afterCaps, found := strings.Cut(runner, "public static func capabilities()")
	capsBlock, _, closed := strings.Cut(afterCaps, "public func perform(")
	if !found || !closed || strings.Contains(capsBlock, capName) {
		t.Fatalf("WebView-shared capabilities() must exist and not advertise %s", capName)
	}
	if d, g := strings.Index(runner, dispatchSnippet), strings.Index(runner, "The service has no available foreground presenter."); d < 0 || g < 0 || d >= g {
		t.Fatalf("%s dispatch must run before the generic missing-presenter failed guard", capName)
	}
}

//gofastr:no-ci
func TestPasskeysSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	b64u := base64.RawURLEncoding.EncodeToString
	challenge, userID := b64u([]byte("0123456789abcdef0123456789abcdef")), b64u([]byte("user-canary-42"))
	excludeID, allowID := b64u([]byte{0x01, 0x02, 0xfb, 0xff}), b64u([]byte{0x03, 0x04, 0xfe, 0xff})
	createReq := nativeui.ServiceRequest{ID: "passkey-create", Passkey: &passkeys.Request{
		Operation:   passkeys.Create,
		RequestJSON: `{"challenge":"` + challenge + `","rp":{"id":"example.com","name":"Example"},"user":{"id":"` + userID + `","name":"alice@example.com","displayName":"Alice"},"attestation":"direct","authenticatorSelection":{"userVerification":"required"},"excludeCredentials":[{"type":"public-key","id":"` + excludeID + `"}],"pubKeyCredParams":[{"type":"public-key","alg":-7},{"type":"public-key","alg":-257}]}`,
	}}
	signInReq := nativeui.ServiceRequest{ID: "passkey-signin", Passkey: &passkeys.Request{
		Operation:   passkeys.SignIn,
		RequestJSON: `{"challenge":"` + challenge + `","rpId":"auth.example.com","userVerification":"preferred","allowCredentials":[{"type":"public-key","id":"` + allowID + `"}]}`,
	}}
	out := func(name string) string { return filepath.Join(dir, name) }
	createReqPath, signInReqPath := writeJSON(t, dir, "create-request.json", createReq), writeJSON(t, dir, "signin-request.json", signInReq)
	createOut, signInOut, signInNoHandleOut, createCrossOut, signInCrossOut, signInOmittedOut :=
		out("create-result.json"), out("signin-result.json"), out("signin-nohandle-result.json"),
		out("create-crossplatform-result.json"), out("signin-crossplatform-result.json"), out("signin-omitted-attachment-result.json")
	runFoundationChecks(t, "passkeys-checks", "", passkeysSwiftChecks, "passkeys Swift checks do not compile", "passkeys Swift contract regression",
		nil, createReqPath, signInReqPath, createOut, signInOut, signInNoHandleOut, createCrossOut, signInCrossOut, signInOmittedOut)

	decodeResult := func(path string, req *passkeys.Request) map[string]any {
		t.Helper()
		raw := mustVal(os.ReadFile(path))(t)
		var result nativeui.ServiceResult
		if err := json.Unmarshal(raw, &result); err != nil || result.Status != nativeui.EffectCompleted || result.Passkey == nil {
			t.Fatalf("unexpected Swift passkey result %s: %+v err=%v", filepath.Base(path), result, err)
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
		must(t, json.Unmarshal([]byte(result.Passkey.ResponseJSON), &payload))
		return payload
	}
	wantCredID := b64u([]byte{0xfb, 0xff, 0xfe, 0x10, 0x20})
	regPayload := decodeResult(createOut, createReq.Passkey)
	if regPayload["id"] != wantCredID || regPayload["rawId"] != wantCredID || regPayload["type"] != "public-key" || regPayload["authenticatorAttachment"] != "platform" {
		t.Fatalf("unexpected registration credential envelope: %+v", regPayload)
	}
	regResp, _ := regPayload["response"].(map[string]any)
	if got, err := base64.RawURLEncoding.DecodeString(regResp["clientDataJSON"].(string)); err != nil || string(got) != `{"type":"webauthn.create","origin":"https://example.com"}` {
		t.Fatalf("registration clientDataJSON mismatch: %q, err=%v", got, err)
	}
	if got, err := base64.RawURLEncoding.DecodeString(regResp["attestationObject"].(string)); err != nil || !bytes.Equal(got, []byte{0xa1, 0xfb, 0xff, 0x01}) {
		t.Fatalf("registration attestationObject mismatch: %x, err=%v", got, err)
	}
	assertPayload := decodeResult(signInOut, signInReq.Passkey)
	if assertPayload["id"] != wantCredID || assertPayload["rawId"] != wantCredID || assertPayload["type"] != "public-key" || assertPayload["authenticatorAttachment"] != "platform" {
		t.Fatalf("unexpected assertion credential envelope: %+v", assertPayload)
	}
	assertResp, _ := assertPayload["response"].(map[string]any)
	if got, err := base64.RawURLEncoding.DecodeString(assertResp["authenticatorData"].(string)); err != nil || !bytes.Equal(got, []byte{0x11, 0x22, 0xfb, 0xfe}) {
		t.Fatalf("assertion authenticatorData mismatch: %x, err=%v", got, err)
	}
	if got, err := base64.RawURLEncoding.DecodeString(assertResp["signature"].(string)); err != nil || !bytes.Equal(got, []byte{0x30, 0x44, 0xff, 0x02}) {
		t.Fatalf("assertion signature mismatch: %x, err=%v", got, err)
	}
	if got, err := base64.RawURLEncoding.DecodeString(assertResp["userHandle"].(string)); err != nil || string(got) != "user-canary-42" {
		t.Fatalf("assertion userHandle mismatch: %q, err=%v", got, err)
	}
	if _, present := decodeResult(signInNoHandleOut, signInReq.Passkey)["response"].(map[string]any)["userHandle"]; present {
		t.Fatal("empty/nil userHandle must be omitted from assertion responseJSON")
	}
	if got := decodeResult(createCrossOut, createReq.Passkey)["authenticatorAttachment"]; got != "cross-platform" {
		t.Fatalf("cross-platform registration authenticatorAttachment = %v", got)
	}
	if got := decodeResult(signInCrossOut, signInReq.Passkey)["authenticatorAttachment"]; got != "cross-platform" {
		t.Fatalf("cross-platform assertion authenticatorAttachment = %v", got)
	}
	if _, present := decodeResult(signInOmittedOut, signInReq.Passkey)["authenticatorAttachment"]; present {
		t.Fatal("unknown/nil authenticatorAttachment must be omitted from responseJSON")
	}
}

//gofastr:no-ci
func TestPasskeysUIKitWiringAndSimulatorCompile(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrPasskeys.swift": {
			"import AuthenticationServices", "ASAuthorizationPlatformPublicKeyCredentialProvider", "ASAuthorizationController",
			"ASAuthorizationPublicKeyCredentialAttachment", "registration.attachment", "assertion.attachment",
			"registration.excludedCredentials", "MobilePasskeysFlightFence", "FlightDelegate", "es256Algorithm",
			"presentationAnchor(for controller: ASAuthorizationController)", "windowScene.activationState == .foregroundActive",
			"UIApplication.shared.applicationState == .active", "presenter.presentedViewController == nil",
			".withoutEscapingSlashes", "active?.cancel()",
		},
		"GofastrServiceRunner.swift": {
			`"passkeys/v1": passkeys.isAvailable ? "available" : "unavailable"`, "request.passkey != nil",
			"performPasskeys(passkey, token: token)", "passkeysController.cancel()", "UIKitPasskeysPresenter(presenter: presenter)",
		},
		"GofastrForeground.swift": {"func suspendPasskeys()", "func cancelPasskeys(for source: UIViewController)", "passkeysConfiguration: MobilePasskeysConfiguration = .disabled"},
		"GofastrNative.swift": {
			`operations["passkeys/v1"] = ["create", "sign-in"]`, "passkeys: MobilePasskeysConfiguration = .disabled",
			"host.foreground.suspendPasskeys()", "host.foreground.cancelPasskeys(for: self)", "passkeysConfiguration: host.backend.passkeys",
		},
		"GofastrComponents.swift": {`"passkeys/v1"`},
	}, "%s lost passkeys UIKit guard")
	assertNativeOnlyDispatch(t, "passkeys/v1", "if let passkey = request.passkey")
	forbidTokens(t, readSource(t, Sources, "GofastrPasskeys.swift"), "GofastrPasskeys.swift must not log", "NSLog(", "print(", "os_log(", "Logger(")
	dir := t.TempDir()
	args := append(uikitSimulatorArguments(t, dir, "-O", "-parse-as-library", "-emit-library", "-module-name", "GofastrPasskeysChecks", "-o", filepath.Join(dir, "libGofastrPasskeysChecks.dylib")), swiftDirectorySources(t, dir, Sources)...)
	output, err := exec.Command("xcrun", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("iOS Simulator SDK passkeys compilation failed: %v\n%s", err, output)
	}
	if strings.Contains(string(output), "GofastrPasskeys.swift:") {
		t.Fatalf("GofastrPasskeys.swift produced compiler warnings:\n%s", output)
	}
}

//gofastr:no-ci
func TestServicesSwiftWireBoundsAndOneShotLifecycle(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	file := fixtures.WAV(16000, 4)
	fixturePath := writeJSON(t, dir, "go-wire.json", map[string]any{
		"requests": []nativeui.ServiceRequest{
			{ID: "copy", Clipboard: &sharing.Clipboard{Text: "explicit copy"}},
			{ID: "share", Share: &sharing.Request{Title: "Files", Text: "Share these", Files: []files.Document{file}}},
			{ID: "reminder", Notification: &notifications.Request{Operation: notifications.Schedule, Identifier: "notes:1", Title: "Reminder", Route: "/notes/1", Date: "2027-03-14", Time: "03:30"}},
			{ID: "record", Audio: &audio.Request{Title: "Voice note"}, Commit: true},
			{ID: "browser", Browser: &browser.Request{URL: "https://example.com", ReaderMode: true, DismissLabel: "close"}},
			{ID: "oauth", Authentication: &authentication.Request{Operation: authentication.OAuth, AuthorizationURL: "https://example.com/authorize", RedirectURI: "dev.example.app:/oauth", State: "state"}},
			{ID: "push", Push: &push.Request{Operation: push.Register}},
			{ID: "info", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}},
			{ID: "battery", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}},
		},
		"contacts": contacts.Selection{Contacts: []contacts.Contact{{ID: "opaque", GivenName: "Ada", FamilyName: "Lovelace", Phones: []contacts.Labeled{{Label: "mobile", Value: "+123"}}}}},
		"audio":    audio.Document{File: file, DurationMillis: 1},
		"result":   nativeui.ServiceResult{Status: nativeui.EffectCompleted, File: &file, DurationMillis: 1},
		"reply":    map[string]any{"version": 1, "instance": "instance", "revision": 0, "serviceId": "opaque-service", "dataVersion": "epoch:2", "changed": true},
	})
	resultPath := filepath.Join(dir, "swift-result.json")
	runFoundationChecks(t, "service-checks", "", serviceChecks,
		"service Foundation checks do not compile", "service DTO, local calendar, bounds, cancellation, or stale read regression",
		nil, fixturePath, resultPath)
	encoded := mustVal(os.ReadFile(resultPath))(t)
	var result nativeui.ServiceResult
	must(t, json.Unmarshal(encoded, &result))
	if result.Status != nativeui.EffectCompleted || result.File == nil {
		t.Fatalf("Swift result is not valid nativeui wire: %s", encoded)
	}
	if err := (audio.Request{Title: "Voice note"}).Accept(*result.File, result.DurationMillis); err != nil {
		t.Fatalf("Swift audio result must pass the actual Go validator: %v", err)
	}
}

func TestNotificationRoutesRetryAfterRendererResume(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	start, end := strings.Index(native, "public func resume()"), strings.Index(native, "private func lockProtectedScreens()")
	if start < 0 || end <= start {
		t.Fatal("missing renderer resume boundary")
	}
	resume := native[start:end]
	if active, flush := strings.Index(resume, "host.active = true"), strings.Index(resume, "MobileNotificationRouter.shared.flush()"); active < 0 || flush <= active {
		t.Fatal("notification routes must retry after the renderer becomes active")
	}
}

func TestServiceRunnerAndVisibleLiveContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			"if !nativeServices", "GofastrDeviceSnapshot.read(deviceInfo)", "GofastrNetworkSnapshot()",
			"public final class GofastrServiceRunner", "public convenience init(presenter: UIViewController, openRoute: @escaping (String) -> Bool)",
			"public static func capabilities() -> [String: String]", "public func perform(requestJSON: String, completion: @escaping (String) -> Void)", "public func cancel()",
			"NSMicrophoneUsageDescription", "UNUserNotificationCenterDelegate", "UNNotificationDefaultActionIdentifier", "self.routes.enqueue(route", "completionHandler([.banner, .sound])",
			"notifications.schedule(", "notifications.cancel(", "notifications.status(",
			"UIActivityViewController(activityItems: items", "completionWithItemsHandler", "removeItem(at: temporary)",
			"performClipboard(clipboard, token: token)", "UIPasteboard.general.data(forPasteboardType: type)", "UIPasteboard.general.items = [[type: data]]",
			"settlement.finish(token)", "queue.async", "DispatchQueue.main.async",
			"guard speech.operation == .speak || Self.speechCapabilities.recognitionConfigured else",
			"guard MobileSpeechController.isActive(window.windowScene) else",
		},
		"GofastrNotifications.swift": {
			"request.scheduledDate(", "includeBadge ? [.alert, .sound, .badge] : [.alert, .sound]",
			"getPendingNotificationRequests", "removePendingNotificationRequests", "removeDeliveredNotifications",
			"UNTextInputNotificationAction", "UNNotificationAction", "UNNotificationCategory",
			"UNNotificationAttachment", "UNNotificationAttachmentOptionsTypeHintKey", "content.badge = NSNumber(value: badgeCount)",
		},
		"GofastrAudio.swift": {
			"AVAudioRecorder", "requestRecordPermission", "recorder?.pause()", "record(forDuration:", "recorder.stop()", "configure(previewButton,", "configure(useButton,",
			"AVAudioSession.interruptionNotification", "UIApplication.didEnterBackgroundNotification", "MobileServiceBounds.read", "self.request.accept(file, durationMillis: duration)",
			`status: "cancelled"`, `status: "completed"`, "file: payload, durationMillis: durationMillis", "self.document.validatedBytes()", "player?.currentTime = Double(seek.value)",
		},
		"GofastrNative.swift": {
			"let service: MobileServiceRequest?", "let serviceId: String?", "let live: MobileLive?", "let dataVersion: String?", "let changed: Bool?",
			`send("service-result", extra: ["requestId": request, "serviceId": identifier, "serviceResult": result.wire, "values": submitted], numbers: numbers)`,
			"serviceID: reply.serviceId", "observedServices.insert(serviceID).inserted", "reply.response?.service != nil", "response.service == nil",
			`"live/v1": "available"`, "GofastrServiceRunner.nativeCapabilities()", "liveVisible", "screen.form == nil, (screen.list != nil || screen.view != nil)", "watchGeneration.accepts(token)",
			`"kind": "watch"`, `"values": query, "dataVersion": version`, "self.instance == instance", "selection.reconcile(list.orderedRows)",
			"restoreListScroll(anchor)", "private func cancelListRead()", "private func cancelWatch()", "operation.cancel()", "watchWorkers", `"native.list.retry"`, `"native.list.cancel"`,
			"liveReadRecovery.recover(error.code)", "self.reloadLiveContent(reopen: true)", "else { refreshViewTree(reopen: reopen) }",
			"liveReadRecovery.reset()", `openReadOnlyRefresh(keeping: \.view, values: query`, "self.liveVersion = reply.dataVersion ?? model.live?.version",
			`if capabilities["speech-recognition/v1"] == "available" { operations["speech-recognition/v1"] = ["recognize"] }`,
		},
		"GofastrForeground.swift":  {"final class MobileServiceTask: MobileForegroundTask", "runner.perform(requestJSON: json)", "runner.cancel()", "focus.restore(source)"},
		"GofastrAttachments.swift": {"let audio: MobileAudioDocument?", "MobileAudioPreview(audio, identifier: file.id)", "players.forEach { $0.stop() }"},
	}, "%s lost native services contract")
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	forbidTokens(t, runner, "runner must not read text clipboard, decode UIPasteboard.general.image, or import application bindings",
		"UIPasteboard.general.string\n", "UIPasteboard.general.image", "import Go")
	if c, f, cr := strings.Index(runner, "Self.speechCapabilities.recognitionConfigured else"),
		strings.Index(runner, "guard MobileSpeechController.isActive(window.windowScene) else"),
		strings.Index(runner, "MobileSpeechController(speech, scene:"); c < 0 || f <= c || cr <= f {
		t.Fatal("dictation must check purpose text and an active scene before creating the speech controller")
	}
	native := readSource(t, Sources, "GofastrNative.swift")
	start := strings.Index(native, "private func serviceResult(")
	end := -1
	if start >= 0 {
		end = strings.Index(native[start:], "private func finishForeground(") + start
	}
	if start < 0 || end <= start {
		t.Fatal("missing one-shot service result boundary")
	}
	submission := native[start:end]
	if strings.Count(submission, `send("service-result"`) != 1 ||
		!strings.Contains(submission, "self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: identifier,") ||
		!strings.Contains(submission, "numbers: self.host.supportsDraftNumbers || commits ? numbers : [:], fileGeneration: fileGeneration)") {
		t.Fatal("service results must write once and recover through read-only completion")
	}
}

//gofastr:no-ci
func TestStoreReviewSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	requestPath := writeJSON(t, dir, "request.json", nativeui.ServiceRequest{ID: "review", StoreReview: &storereview.Request{Operation: storereview.RequestReview}})
	resultPath := filepath.Join(dir, "result.json")
	runFoundationChecks(t, "store-review-checks", "", storeReviewChecks,
		"store review checks do not compile", "store review handoff, hello downgrade, or gating regression",
		nil, requestPath, resultPath)
	encoded := mustVal(os.ReadFile(resultPath))(t)
	var result nativeui.ServiceResult
	if err := json.Unmarshal(encoded, &result); err != nil || result.Status != nativeui.EffectCompleted || result.StoreReview == nil || !result.StoreReview.HandedOff {
		t.Fatalf("unexpected Swift store-review result: %+v err=%v", result, err)
	}
	must(t, (storereview.Request{Operation: storereview.RequestReview}).Accept(*result.StoreReview))
	if result.Permission != "" || result.Identifier != "" || result.File != nil || result.DurationMillis != 0 || result.Transcript != "" {
		t.Fatalf("Swift store-review result carried unexpected extra fields: %+v", result)
	}
}

func TestStoreReviewUIKitWiringAndGuards(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrStoreReview.swift": {
			"import StoreKit", "precondition(Thread.isMainThread)", "UIApplication.shared.applicationState == .active",
			"presenter.presentedViewController == nil", "let windowScene = window.windowScene",
			"windowScene.activationState == .foregroundActive", "SKStoreReviewController.requestReview(in: windowScene)",
		},
		"GofastrServiceRunner.swift": {
			`"store-review/v1": "available"`, "request.storeReview != nil", "MobileStoreReviewCoordinator.perform(",
			"GofastrStoreReviewProvider(presenter: presenter)", `(error as? MobileServiceFailure) == .unsupported ? "unsupported" : "failed"`,
		},
		"GofastrNative.swift": {
			`operations["store-review/v1"] = ["request"]`, "MobileHelloNegotiation(capabilities: capabilities, operations: operations)",
			"retry(protocolError: reply.error?.message)", "var foregroundGeneration = 0", "host.foregroundGeneration += 1",
			"let actionGeneration = host.foregroundGeneration", "actionGeneration == self.host.foregroundGeneration", "admittedAction: admittedAction",
		},
		"GofastrForeground.swift": {"admittedAction: Bool = false", "isForegroundActive: @escaping () -> Bool", "admittedAction: admittedAction, isForegroundActive: isForegroundActive"},
	}, "%s lost store-review UIKit guard")
	assertNativeOnlyDispatch(t, "store-review/v1", "if let storeReview = request.storeReview")
	forbidTokens(t, readSource(t, Sources, "GofastrStoreReview.swift"), "GofastrStoreReview.swift must not log", "NSLog(", "print(", "os_log(", "Logger(")
}

//gofastr:no-ci
func TestReliabilitySwiftCheckpointOrderingAndRestoration(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	compileRunChecks(t, dir, "reliability-checks", reliabilityChecks,
		"reliability checks do not compile", "checkpoint, expiration, or retained restoration regression",
		append([]string{"-O"}, swiftSources(t, dir, Sources, "GofastrReliability.swift")...), nil)
}

func TestReliabilityUIKitLifecycleContracts(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	requireTokens(t, native, "native reliability contract missing",
		"public func checkpoint(completion: @escaping (Bool) -> Void)", "public func suspend()", "public func resume()",
		"UIApplication.willResignActiveNotification", "UIApplication.didEnterBackgroundNotification", "UIApplication.didBecomeActiveNotification",
		"beginBackgroundTask(withName:", "UIApplication.shared.endBackgroundTask(task)", "batch.expire()", "expireCheckpoints()",
		"retainedScreens.forEach { $0.suspendReads() }", "retainedScreens.forEach { $0.resumeVisibleReads() }",
		"view.window != nil, navigationController?.topViewController === self", "guard liveVisible, host.active",
		"commandSequencer.prepare(operation", "checkpointFence.invalidate()", "checkpointFence.accepts(ticket",
		"checkpointDeferral.hold(completion)", "defer { self.finishCheckpointDeferral(discarded: self.privacyRevoked) }", "guard remainingReads > 0 else",
		"self.instance == instance, case .success(let reply) = result, reply.error == nil", "bufferRevision = reply?.revision ?? 0")
	start, end := strings.Index(native, "    public func checkpoint()"), strings.Index(native, "    private func finishStartup()")
	if start < 0 || end <= start {
		t.Fatal("missing lifecycle boundary")
	}
	forbidTokens(t, native[start:end], "lifecycle must not replay mutations or OS effects",
		`send("action"`, `send("respond"`, `send("file-result"`, `send("service-result"`, "host.dispatch(", "host.foreground.show(")
}

func TestUIKitAppEventWiring(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	requireTokens(t, native, "UIKit app-event wiring missing",
		`"lifecycle/v1": "available"`, `appEvents = reply.appEvents == true`,
		`guard appEvents, let command = backend.command else { return }`,
		`host.publishVisibility(UIApplication.shared.applicationState != .background)`,
		"UIApplication.willEnterForegroundNotification", "self?.host.publishVisibility(true)",
		"UIApplication.didEnterBackgroundNotification", "self?.host.publishVisibility(false)",
		`sendAppEvent(["kind": "events-close"])`, `operations["network/v1"] = ["status"]`)
	_, stop, ok := strings.Cut(native, "    public func stop()")
	if !ok || !strings.Contains(stop, "host.closeAppEvents()\n        host.queue.async") {
		t.Fatal("UIKit must close app events on the startup queue before stopping the backend")
	}
}

//gofastr:no-ci
func TestWebLinksSwiftContracts(t *testing.T) {
	requireSwift(t)
	app := mustVal(nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Root", Text: "Home"}, nil
		}},
		nativeui.Route{Path: "/notes/{id}", Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Note " + req.Params["id"], Text: req.Values["tag"] + " note"}, nil
		}},
	))(t)
	screens := map[string]string{}
	for _, route := range []string{"/", "/notes/1", "/notes/1?tag=work%20now", "/missing"} {
		encoded, err := app.RenderJSON(t.Context(), route, "{}")
		if route == "/missing" {
			if !errors.Is(err, nativeui.ErrScreenNotFound) {
				t.Fatalf("Go render of %q = %v", route, err)
			}
		} else {
			must(t, err)
		}
		screens[route] = encoded
	}
	path := writeJSON(t, t.TempDir(), "web-links.json", map[string]any{
		"request": nativeui.ServiceRequest{ID: "web", OpenURL: &links.Open{URL: "https://example.org/help?topic=links"}},
		"screens": screens,
	})
	runFoundationChecks(t, "web-link-checks", "", webLinkChecks, "web link checks do not compile", "web link handoff or route admission regression", nil, path)
}

//gofastr:no-ci
func TestCalendarSwiftContract(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	now := time.Date(2026, 1, 1, 12, 0, 0, 123456789, time.UTC)
	lunch := &calendar.Event{Title: "Lunch", Start: now, End: now.Add(time.Hour), Location: "Office", Notes: "Bring lunch"}
	day := time.Date(2026, 3, 8, 0, 0, 0, 0, time.FixedZone("UTC+14", 14*3600))
	path := writeJSON(t, dir, "wire.json", []calendar.Request{
		{Operation: calendar.Status}, {Operation: calendar.Add, Event: lunch}, {Operation: calendar.Read, From: now, To: now.Add(time.Hour)},
		{Operation: calendar.Edit, Event: lunch}, {Operation: calendar.Calendars},
		{Operation: calendar.Update, Identifier: "event-1", CalendarIdentifier: "work", Event: lunch}, {Operation: calendar.Delete, Identifier: "event-1"},
		{Operation: calendar.Edit, CalendarIdentifier: "work", Event: &calendar.Event{Title: "Away", AllDay: true, Start: day, End: day.AddDate(0, 0, 1)}},
	})
	compileRunChecks(t, dir, "calendar", calendarChecks, "calendar compile", "calendar contract", swiftSources(t, dir, Sources, "GofastrCalendar.swift"), []string{path})
}

func TestCalendarSourceContract(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrCalendar.swift": {
			"guard !recurring(event) else { throw MobileCalendarFailure.recurring }",
			"guard event.calendar?.allowsContentModifications == true else { throw MobileCalendarFailure.readOnly }",
			"guard target.allowsContentModifications else { throw MobileCalendarFailure.readOnly }",
			`if operation == "status" || operation == "edit" && (calendarIdentifier ?? "").isEmpty && editorCanSaveWithoutPermission { return .none }`,
			"if #available(iOS 17.0, *) { editorCanSaveWithoutPermission = true }", "else { editorCanSaveWithoutPermission = false }",
			"let access = request.access(editorCanSaveWithoutPermission: editorCanSaveWithoutPermission)",
			"if access == .writeOnly { store.requestWriteOnlyAccessToEvents(completion: granted) }",
			"guard let self, self.settlement.active == token else { return }",
			"guard editor === controller, let token = settlement.active else { return }",
			"guard settlement.finish(token) else { return }",
		},
		"GofastrNative.swift": {`operations["calendar/v1"] = MobileCalendarRequest.operations(enabled: true)`},
	}, "%s lost calendar contract")
}

//gofastr:no-ci
func TestLocationSwiftContract(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	fixturePath := writeJSON(t, dir, "wire.json", map[string]any{
		"requests": []nativeui.ServiceRequest{
			{ID: "status", Location: &location.Request{Operation: location.Status}},
			{ID: "authorize", Location: &location.Request{Operation: location.Authorize, Reason: "Nearby places"}},
			{ID: "current", Location: &location.Request{Operation: location.Current, Accuracy: location.Best}},
			{ID: "track", Location: &location.Request{Operation: location.Track, Accuracy: location.Balanced, MaxSamples: 5, DurationMillis: 1000, DistanceFilterMeters: 10}},
		},
		"result": location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Fixes: []location.Fix{{Latitude: 37.3349, Longitude: -122.009, HorizontalAccuracyMeters: 5, VerticalAccuracyMeters: -1, SpeedMetersPerSecond: -1, CourseDegrees: -1, TimestampMillis: 1234}}},
	})
	resultPath := filepath.Join(dir, "result.json")
	compileRunChecks(t, dir, "location-checks", locationChecks, "location wire checks compile", "location wire checks",
		swiftSources(t, dir, Sources, rendererSourceFiles...), []string{fixturePath, resultPath})
	content := mustVal(os.ReadFile(resultPath))(t)
	var result nativeui.ServiceResult
	must(t, json.Unmarshal(content, &result))
	if result.Status != nativeui.EffectCompleted || result.Location == nil {
		t.Fatalf("missing location: %s", content)
	}
	must(t, (location.Request{Operation: location.Current}).Accept(*result.Location))
}

//gofastr:no-ci
func TestLocationUIKitTypechecks(t *testing.T) {
	dir := t.TempDir()
	requireXcrun(t, "location adapter and service runner must compile without Go bindings",
		append(uikitSimulatorArguments(t, dir, "-parse-as-library", "-typecheck", "-module-name", "GofastrLocationChecks"), swiftDirectorySources(t, dir, Sources)...)...)
}

func TestLocationServiceNegotiationAndLifecycle(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {`"location/v1": GofastrLocation.enabled ? "available" : "unavailable"`, "location.perform(locationRequest)", "if locationActive { location.cancel(); return }"},
		"GofastrLocation.swift":      {"import CoreLocation", "manager.requestWhenInUseAuthorization()", "locationManagerDidChangeAuthorization", "manager === self.manager", "timer?.invalidate()", "manager?.stopUpdatingLocation()", "manager?.delegate = nil", "self.completion = nil", "UIApplicationDidEnterBackgroundNotification", "kCLLocationAccuracyBest", "kCLLocationAccuracyHundredMeters", "kCLLocationAccuracyKilometer", "manager.allowsBackgroundLocationUpdates = false"},
	}, "%s lost location lifecycle wiring")
	native := readSource(t, Sources, "GofastrNative.swift")
	start, end := strings.Index(native, "private var advertisedCapabilities:"), strings.Index(native, "func open(")
	if start < 0 || end <= start || !strings.Contains(native[start:end], ".merging(GofastrServiceRunner.nativeCapabilities())") ||
		!strings.Contains(native[start:end], "let capabilities = advertisedCapabilities") || !strings.Contains(readSource(t, Sources, "GofastrServiceRunner.swift"), "capabilities().merging(") {
		t.Fatal("host omits location capabilities")
	}
}

//gofastr:ci-uikit
func TestSystemHandoffSwiftContracts(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	type sample struct {
		Request json.RawMessage `json:"request"`
		URL     string          `json:"url"`
	}
	var samples []sample
	add := func(request handoff.Request, url string) {
		if err := request.Validate(); (err == nil) != (url != "") {
			t.Fatalf("Go validation of %+v = %v, want an address %q", request, err, url)
		}
		samples = append(samples, sample{mustVal(json.Marshal(nativeui.ServiceRequest{ID: "handoff", Handoff: &request}))(t), url})
	}
	add(handoff.Request{Operation: handoff.Dial, Number: "+12025550101"}, "tel:+12025550101")
	add(handoff.Request{Operation: handoff.Dial, Number: "911"}, "tel:911")
	add(handoff.Request{Operation: handoff.SMS}, "sms:")
	add(handoff.Request{Operation: handoff.SMS, Number: "5550101", Body: "Here & now?"}, "sms:5550101&body=Here%20%26%20now%3F")
	add(handoff.Request{Operation: handoff.Mail}, "mailto:")
	add(handoff.Request{Operation: handoff.Mail, Recipient: "demo+tag@example.invalid", Subject: "A & B", Body: "é=1#2"}, "mailto:demo%2Btag@example.invalid?subject=A%20%26%20B&body=%C3%A9%3D1%232")
	add(handoff.Request{Operation: handoff.SMS, Body: "👩\u200d💻"}, "sms:&body=%F0%9F%91%A9%E2%80%8D%F0%9F%92%BB")
	for _, bad := range []handoff.Request{
		{Operation: handoff.Dial}, {Operation: handoff.Dial, Number: "*21*5550101#"}, {Operation: handoff.Dial, Number: "5550101", Body: "Hi"},
		{Operation: handoff.Dial, Number: "1234567890123456"}, {Operation: handoff.Dial, Number: "911\n"},
		{Operation: handoff.SMS, Number: "5550101&body=x"}, {Operation: handoff.SMS, Subject: "Hi"},
		{Operation: handoff.Mail, Recipient: "a@example.invalid?bcc=b@example.invalid"}, {Operation: handoff.Mail, Recipient: "a@example.invalid,b@example.invalid"},
		{Operation: handoff.Mail, Number: "5550101"}, {Operation: handoff.Mail, Body: "two\nlines"}, {Operation: handoff.SMS, Body: "\u0085"},
	} {
		add(bad, "")
	}
	dir := t.TempDir()
	request := nativeui.ServiceRequest{ID: "settings", AppSettings: &settings.Request{Operation: settings.OpenApp}}
	runFoundationChecks(t, "handoff-checks", "", handoffChecks, "handoff checks do not compile", "system handoff regression", nil,
		writeJSON(t, dir, "handoff.json", samples), writeJSON(t, dir, "settings.json", request))
}

func TestSystemHandoffWiring(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"app-settings/v1": "available"`, "UIApplication.openSettingsURLString",
			"request.appSettings?.perform(canPresent: canPresent", "if !allowNativeServices, request.passkey != nil || request.audioRoute != nil || request.appSettings != nil",
			`"system-handoff/v1": handoffOperations.isEmpty ? "unavailable" : "available"`,
			"MobileSystemHandoffRequest.operations(canOpen: UIApplication.shared.canOpenURL)",
			"request.ar != nil || request.handoff != nil", "request.handoff?.perform(open: open, completion: settle)",
		},
		"GofastrNative.swift": {`operations["app-settings/v1"] = ["open-app"]`, `operations["system-handoff/v1"] = GofastrServiceRunner.handoffOperations`},
	}, "%s is missing system handoff wiring")
}

//gofastr:no-ci
func TestBrowserUI(t *testing.T) {
	device := os.Getenv("GOFASTR_BROWSER_UI_DEVICE")
	if device == "" {
		t.Skip("set GOFASTR_BROWSER_UI_DEVICE to a simulator with the native Starter app installed")
	}
	requireSwift(t)
	dir := t.TempDir()
	project := filepath.Join(dir, "Browser.xcodeproj")
	must(t, os.Mkdir(project, 0o700))
	writeFile(t, filepath.Join(project, "project.pbxproj"), []byte(browserUIProject))
	writeFile(t, filepath.Join(dir, "BrowserUITests.swift"), []byte(browserUIChecks))
	args := []string{"test", "-project", project, "-scheme", "BrowserUI", "-destination", "platform=iOS Simulator,id=" + device,
		"-derivedDataPath", filepath.Join(dir, "build"), "-collect-test-diagnostics", "never", "CODE_SIGNING_ALLOWED=NO"}
	if results := os.Getenv("GOFASTR_BROWSER_UI_RESULTS"); results != "" {
		args = append(args, "-resultBundlePath", results)
	}
	output, err := exec.Command("xcodebuild", args...).CombinedOutput()
	t.Log(string(output))
	must(t, err)
}

//gofastr:no-ci
func TestSecureStorageSwiftContract(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	fixturePath := writeJSON(t, dir, "wire.json", map[string]any{
		"requests": []securestore.Request{
			{Operation: securestore.Status},
			{Operation: securestore.Put, Key: "token", Protection: securestore.Device, Value: []byte{0, 1, 255}},
			{Operation: securestore.Get, Key: "token", Protection: securestore.Biometric, Reason: "Read private token"},
			{Operation: securestore.Authenticate, Protection: securestore.Biometric, Reason: "Unlock notes"},
			{Operation: securestore.Delete, Key: "token", Protection: securestore.Biometric},
		},
		"result": securestore.Result{Value: []byte{0, 1, 255}, Found: true},
	})
	compileRunChecks(t, dir, "checks", secureStorageChecks, "secure storage contract compile", "secure storage contract",
		swiftSources(t, dir, Sources, "GofastrSecureStorage.swift"), []string{fixturePath})
}

//gofastr:no-ci
func TestBackgroundRefreshSwiftContract(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	fixturePath := writeJSON(t, dir, "refresh-wire.json", []refresh.Request{
		{Operation: refresh.Schedule, IntervalMinutes: refresh.MinIntervalMinutes},
		{Operation: refresh.Schedule, IntervalMinutes: refresh.MaxIntervalMinutes},
		{Operation: refresh.Cancel}, {Operation: refresh.Status},
	})
	compileRunChecks(t, dir, "refresh-checks", refreshSwiftChecks, "compile background refresh DTOs", "execute background refresh DTOs",
		append([]string{"-O"}, swiftSources(t, dir, Sources, "GofastrBackgroundRefresh.swift")...), []string{fixturePath})
}

//gofastr:no-ci
func TestMapsUIKitOptimizedCompiles(t *testing.T) {
	compileExtUIKitLib(t, "GofastrMapsChecks", "../../extension/maps/GofastrMaps.swift",
		"import UIKit\nfunc installMapsCatalog() {\n precondition(GofastrMapComponent.name == \"gofastr.maps/v1\")\n MobileComponentExtensions.install([GofastrMapComponent.self])\n}\n",
		"libMaps.dylib", "maps-enabled UIKit library must compile and link")
}

//gofastr:no-ci
func TestMapsFoundationDecode(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	args := append(swiftSources(t, dir, Sources, rendererSourceFiles...), copyExtSwift(t, dir, "../../extension/maps/GofastrMaps.swift"))
	compileRunChecks(t, dir, "maps-checks", "import Foundation\n"+draftDTOs(t)+mapsFoundationChecks, "maps wire executable must compile", "maps payload regression", args, nil)
}

//gofastr:no-ci
func TestWidgetSwiftContract(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	progress := 0.5
	fixturePath := writeJSON(t, dir, "widget-wire.json", []widgets.Request{
		{Operation: widgets.Publish, Kind: "notes", Snapshot: &widgets.Snapshot{
			Title: "Recent notes", Text: "Published by Go", Route: "/notes?filter=recent%20notes",
			Items:     []widgets.Item{{ID: "1", Title: "Shopping", Subtitle: "Milk\nBread"}},
			Actions:   []widgets.Action{{ID: "new", Label: "New", Route: "/notes/new", Icon: "add", Style: "primary"}},
			Accessory: &widgets.Accessory{Inline: "1 note", Label: "Notes", Value: "1", Progress: &progress, Icon: "compose"},
		}},
		{Operation: widgets.Clear}, {Operation: widgets.Status},
	})
	compileRunChecks(t, dir, "widget-checks", widgetSwiftChecks, "compile Widget DTOs", "execute Widget DTOs",
		append([]string{"-O"}, swiftSources(t, dir, Sources, "GofastrWidgets.swift", "GofastrQuickActions.swift", "GofastrSpotlight.swift")...), []string{fixturePath})
	nativeSrc, err := Sources.ReadFile("GofastrNative.swift")
	if err != nil || !strings.Contains(string(nativeSrc), "self.screen.liveActivity = model.liveActivity") {
		t.Fatalf("GofastrNative.swift missing liveActivity refresh sync (err=%v)", err)
	}
	_, bgBody, hasBG := strings.Cut(string(nativeSrc), "func runBackgroundAppIntent(")
	bgBlock, _, _ := strings.Cut(bgBody, "private func openLocalRoute(")
	if !hasBG || !strings.Contains(bgBlock, "host.queue.async") || strings.Contains(bgBlock, "DispatchQueue.global") || !strings.Contains(bgBlock, "MobileResponse.acceptsBackgroundDispatch(") {
		t.Fatalf("runBackgroundAppIntent must serialize dispatch on host.queue and validate MobileResponse")
	}
	widgetExt, err := WidgetSources.ReadFile("widget-extension/GofastrWidgetExtension.swift")
	if err != nil || !strings.Contains(string(widgetExt), "GofastrGeneratedControlsBundle().body") {
		t.Fatalf("GofastrWidgetExtension.swift missing GofastrGeneratedControlsBundle().body (err=%v)", err)
	}
}

//gofastr:no-ci
func TestWKWebViewServicesMounted(t *testing.T) {
	device := os.Getenv("GOFASTR_UIKIT_DEVICE")
	if device == "" {
		t.Skip("set GOFASTR_UIKIT_DEVICE to an iOS Simulator ID")
	}
	runMountedUIKitTests(t, device, "YES", writeWebViewHost, "testdata/WebViewTests.swift", "testdata/WebView.plist")
}

func writeWebViewHost(t *testing.T, directory string) {
	t.Helper()
	swiftDirectorySources(t, directory, webhost.Sources)
	app := readSource(t, os.DirFS("../../cmd/gofastr-native/templates/ios"), "App.swift.tmpl")
	start, end := strings.Index(app, "final class GoWebViewController:"), strings.Index(app, "final class GoSchemeHandler:")
	if start < 0 || end <= start {
		t.Fatal("missing iOS WebView controller or bridge")
	}
	controller := mustVal(template.New("controller").Parse(app[start:end]))(t)
	var source strings.Builder
	source.WriteString("import UIKit\nimport WebKit\n")
	must(t, controller.Execute(&source, map[string]any{"Prefix": "Fixture", "Scheme": "gofastr"}))
	source.WriteString("\nlet webViewScripts = ###\"\"\"\n")
	for _, name := range []string{"components.js", "foreground.js", "services.js"} {
		source.WriteString(readSource(t, os.DirFS("../webview"), name))
		source.WriteString("\n")
	}
	source.WriteString("\"\"\"###\n")
	writeFile(t, filepath.Join(directory, "WebViewHost.swift"), []byte(source.String()))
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
        let validChallenge = "MDEyMzQ1Njc4OWFiY2RlZg" // 16 bytes
        let paddedChallenge = "MDEyMzQ1Njc4OWFiY2RlZg=="
        let stdBase64Challenge = "++++////0123456789abcd"
        let shortChallenge = "c2hvcnQ" // 5 bytes
        let nonCanonicalB64 = "MDEyMzQ1Njc4OWFiY2RlZh" // trailing non-zero padding bits for 16 bytes
        let longUserID = MobilePasskeysValidation.encodeBase64URL(Data(repeating: 0x41, count: 65))
        let oversized = "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"example.com\",\"pad\":\"\(String(repeating: "a", count: 16384))\"}"
        let badCreatePayloads = ["", "{}", "[]", "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}\0",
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
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"authenticatorSelection\":{\"authenticatorAttachment\":\"bogus\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"authenticatorSelection\":{\"authenticatorAttachment\":123}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"authenticatorSelection\":{\"authenticatorAttachment\":\"PLATFORM\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"excludeCredentials\":[{\"type\":\"other\",\"id\":\"AQID\"}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"excludeCredentials\":[{\"type\":\"public-key\",\"id\":\"bad+id=\"}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"excludeCredentials\":[{\"type\":null,\"id\":\"AQID\"}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"excludeCredentials\":[{\"type\":\"public-key\",\"id\":null}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"pubKeyCredParams\":[{\"type\":\"public-key\",\"alg\":true}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"pubKeyCredParams\":[{\"type\":\"public-key\",\"alg\":-7.5}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"pubKeyCredParams\":[{\"type\":\"public-key\",\"alg\":\"-7\"}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"pubKeyCredParams\":[{\"type\":\"public-key\",\"alg\":null}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"pubKeyCredParams\":[{\"type\":\"other\",\"alg\":-7}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"pubKeyCredParams\":[null]}",
            "{\"challenge\":null,\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}", "{\"challenge\":\"\(validChallenge)\",\"rp\":null,\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":null},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}", "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":null}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":null,\"name\":\"alice\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":null}}", "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"example.com\"}"]
        for bad in badCreatePayloads {
            do {
                _ = try MobilePasskeysParser.parse(operation: "create", requestJSON: bad)
                preconditionFailure("accepted invalid create payload: \(bad)")
            } catch MobileServiceFailure.invalid {}
        }
        let badSignInPayloads = ["", "{}", oversized, "{\"challenge\":null,\"rpId\":\"example.com\"}", "{\"challenge\":\"\(validChallenge)\",\"rpId\":null}",
            "{\"challenge\":\"\(paddedChallenge)\",\"rpId\":\"example.com\"}", "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"https://example.com\"}",
            "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"127.0.0.1\"}", "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"example.com\",\"userVerification\":\"bogus\"}",
            "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"example.com\",\"allowCredentials\":[{\"type\":\"public-key\",\"id\":\"bad+id=\"}]}",
            "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"example.com\",\"allowCredentials\":[{\"type\":\"public-key\",\"id\":null}]}", "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"}}"]
        for bad in badSignInPayloads {
            do {
                _ = try MobilePasskeysParser.parse(operation: "sign-in", requestJSON: bad)
                preconditionFailure("accepted invalid sign-in payload: \(bad)")
            } catch MobileServiceFailure.invalid {}
        }
        let createAllOptionalNull = """
        {"challenge":"\(validChallenge)","rp":{"id":"example.com","name":null},"user":{"id":"dTE","name":"alice","displayName":null},"attestation":null,"authenticatorSelection":null,"excludeCredentials":null,"pubKeyCredParams":null,"timeout":null}
        """
        if case .create(let parsedNulls) = try MobilePasskeysParser.parse(operation: "create", requestJSON: createAllOptionalNull) {
            precondition(parsedNulls.relyingPartyID == "example.com")
            precondition(parsedNulls.userDisplayName == nil)
            precondition(parsedNulls.attestation == nil)
            precondition(parsedNulls.userVerification == nil)
            precondition(parsedNulls.authenticatorAttachment == nil)
            precondition(parsedNulls.excludeCredentialIDs.isEmpty)
            precondition(parsedNulls.pubKeyCredAlgs.isEmpty)
        } else { preconditionFailure("expected parsed create options with optional nulls") }
        let createNestedSelectionNull = """
        {"challenge":"\(validChallenge)","rp":{"id":"example.com"},"user":{"id":"dTE","name":"alice"},"authenticatorSelection":{"userVerification":null,"authenticatorAttachment":null}}
        """
        if case .create(let parsedNestedNulls) = try MobilePasskeysParser.parse(operation: "create", requestJSON: createNestedSelectionNull) {
            precondition(parsedNestedNulls.userVerification == nil)
            precondition(parsedNestedNulls.authenticatorAttachment == nil)
        } else { preconditionFailure("expected parsed create options with nested optional nulls") }
        let signInAllOptionalNull = """
        {"challenge":"\(validChallenge)","rpId":"example.com","userVerification":null,"allowCredentials":null,"timeout":null}
        """
        if case .signIn(let parsedSignInNulls) = try MobilePasskeysParser.parse(operation: "sign-in", requestJSON: signInAllOptionalNull) {
            precondition(parsedSignInNulls.relyingPartyID == "example.com")
            precondition(parsedSignInNulls.userVerification == nil)
            precondition(parsedSignInNulls.allowCredentialIDs.isEmpty)
        } else { preconditionFailure("expected parsed sign-in options with optional nulls") }
        let mismatchPresenter = FakePasskeysPresenter()
        let mismatchController = MobilePasskeysController(configuration: config, presenter: mismatchPresenter, isForegroundActive: { true })
        for (op, payload) in [("create", "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"evil.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}"),
            ("create", "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"sub.example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}"),
            ("sign-in", "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"evil.com\"}"), ("sign-in", "{\"challenge\":\"\(validChallenge)\",\"rpId\":\"sub.example.com\"}")
        ] {
            var results: [MobileServiceResult] = []
            mismatchController.perform(MobilePasskeyRequest(operation: op, requestJSON: payload), nativeServices: true, admittedAction: true) { results.append($0) }
            precondition(results.count == 1 && results[0].status == "failed")
            precondition(results[0].passkey == nil && results[0].wire["passkey"] == nil)
            let msg = results[0].message ?? ""
            precondition(!msg.contains("evil.com") && !msg.contains("sub.example.com") && !msg.contains(validChallenge))
        }
        precondition(mismatchPresenter.startCalls == 0, "RP mismatch must never invoke presenter")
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
        } else { preconditionFailure("expected parsed create options") }
        var concurrentResults: [MobileServiceResult] = []
        createController.perform(signInPasskey, nativeServices: true, admittedAction: true) { concurrentResults.append($0) }
        precondition(concurrentResults.count == 1 && concurrentResults[0].status == "failed")
        precondition(createPresenter.startCalls == 1)
        let credID = Data([0xfb, 0xff, 0xfe, 0x10, 0x20])
        let regPayload = MobilePasskeyRegistrationPayload(credentialID: credID, clientDataJSON: Data(#"{"type":"webauthn.create","origin":"https://example.com"}"#.utf8), attestationObject: Data([0xa1, 0xfb, 0xff, 0x01]))
        createPresenter.callbacks[0](.registration(regPayload))
        createPresenter.callbacks[0](.registration(regPayload))
        precondition(!createController.isActive && createResults.count == 1 && createResults[0].status == "completed")
        try Data(createResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[3]))
        let signInPresenter = FakePasskeysPresenter()
        let signInController = MobilePasskeysController(configuration: config, presenter: signInPresenter, isForegroundActive: { true })
        var signInResults: [MobileServiceResult] = []
        signInController.perform(signInPasskey, nativeServices: true, admittedAction: true) { signInResults.append($0) }
        precondition(signInPresenter.startCalls == 1)
        if case .signIn(let parsedSignIn)? = signInPresenter.lastRequest {
            precondition(parsedSignIn.relyingPartyID == "auth.example.com")
            precondition(parsedSignIn.userVerification == .preferred)
            precondition(parsedSignIn.allowCredentialIDs == [Data([0x03, 0x04, 0xfe, 0xff])])
        } else { preconditionFailure("expected parsed sign-in options") }
        signInPresenter.callbacks[0](.assertion(MobilePasskeyAssertionPayload(credentialID: credID,
            clientDataJSON: Data(#"{"type":"webauthn.get","origin":"https://auth.example.com"}"#.utf8), authenticatorData: Data([0x11, 0x22, 0xfb, 0xfe]),
            signature: Data([0x30, 0x44, 0xff, 0x02]), userHandle: Data("user-canary-42".utf8)
        )))
        precondition(signInResults.count == 1 && signInResults[0].status == "completed")
        try Data(signInResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[4]))
        var noHandleResults: [MobileServiceResult] = []
        signInController.perform(signInPasskey, nativeServices: true, admittedAction: true) { noHandleResults.append($0) }
        signInPresenter.callbacks[1](.assertion(MobilePasskeyAssertionPayload(credentialID: credID,
            clientDataJSON: Data(#"{"type":"webauthn.get","origin":"https://auth.example.com"}"#.utf8), authenticatorData: Data([0x11, 0x22, 0xfb, 0xfe]), signature: Data([0x30, 0x44, 0xff, 0x02]), userHandle: Data()
        )))
        precondition(noHandleResults.count == 1 && noHandleResults[0].status == "completed")
        try Data(noHandleResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[5]))
        var wrongTypeResults: [MobileServiceResult] = []
        createController.perform(createPasskey, nativeServices: true, admittedAction: true) { wrongTypeResults.append($0) }
        createPresenter.callbacks[1](.assertion(MobilePasskeyAssertionPayload(credentialID: credID, clientDataJSON: Data("{}".utf8), authenticatorData: Data([0x01]), signature: Data([0x02]), userHandle: nil
        )))
        precondition(wrongTypeResults.count == 1 && wrongTypeResults[0].status == "failed" && wrongTypeResults[0].wire["passkey"] == nil)
        let errorCases: [(MobilePasskeyErrorCode, String)] = [(.canceled, "cancelled"), (.unavailable, "unsupported"), (.failed, "failed"),
            (.invalidResponse, "failed"), (.notHandled, "failed"), (.notInteractive, "failed"), (.unknown, "failed")]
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
        for status in ["cancelled", "unsupported", "failed", "denied"] {
            let result = MobileServiceResult(status: status, passkey: MobilePasskeyResult(responseJSON: #"{"id":"secret"}"#))
            precondition(result.wire["passkey"] == nil)
        }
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
        let fencePresenter = FakePasskeysPresenter()
        let fenceController = MobilePasskeysController(configuration: config, presenter: fencePresenter, isForegroundActive: { true })
        var flight1Results: [MobileServiceResult] = []
        fenceController.perform(createPasskey, nativeServices: true, admittedAction: true) { flight1Results.append($0) }
        let staleFlight1Callback = fencePresenter.callbacks[0]
        fencePresenter.onCancelCallback = { outcome in staleFlight1Callback(outcome) }
        fenceController.cancel()
        precondition(fencePresenter.cancelCalls == 1 && !fenceController.isActive)
        precondition(flight1Results.count == 1 && flight1Results[0].status == "cancelled")
        fencePresenter.onCancelCallback = nil
        var flight2Results: [MobileServiceResult] = []
        fenceController.perform(signInPasskey, nativeServices: true, admittedAction: true) { flight2Results.append($0) }
        staleFlight1Callback(.registration(regPayload))
        staleFlight1Callback(.error(.failed))
        precondition(flight1Results.count == 1 && flight2Results.isEmpty && fenceController.isActive)
        fencePresenter.callbacks[1](.assertion(MobilePasskeyAssertionPayload(credentialID: credID, clientDataJSON: Data(#"{"type":"webauthn.get"}"#.utf8), authenticatorData: Data([0x01, 0x02]),
            signature: Data([0x03, 0x04]), userHandle: nil
        )))
        precondition(flight2Results.count == 1 && flight2Results[0].status == "completed" && !fenceController.isActive)
        let initial = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "lifecycle/v1": "available", "store-review/v1": "available", "passkeys/v1": "available"
            ], operations: ["store-review/v1": ["request"], "passkeys/v1": ["create", "sign-in"]])
        let helloWire = initial.helloPayload()
        precondition((helloWire["capabilities"] as? [String: String])?["passkeys/v1"] == "available")
        precondition((helloWire["operations"] as? [String: [String]])?["passkeys/v1"] == ["create", "sign-in"])
        let withoutPasskeysCap = initial.retry(transportError: nil, protocolError: #"nativeui: invalid capability "passkeys/v1""#
        )!
        precondition(withoutPasskeysCap.capabilities["passkeys/v1"] == nil)
        precondition(withoutPasskeysCap.operations["passkeys/v1"] == nil)
        precondition(withoutPasskeysCap.capabilities["store-review/v1"] == "available")
        precondition(withoutPasskeysCap.operations["store-review/v1"] == ["request"])
        precondition(withoutPasskeysCap.retry(transportError: nil, protocolError: #"nativeui: invalid capability "passkeys/v1""#) == nil)
        for opErr in [#"nativeui: invalid operations for capability "passkeys/v1""#, #"nativeui: invalid operation for capability "passkeys/v1""#, #"nativeui: invalid operation "create" for capability "passkeys/v1""#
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
        let algPresenter = FakePasskeysPresenter()
        let algController = MobilePasskeysController(configuration: config, presenter: algPresenter, isForegroundActive: { true })
        for unsupportedParams in [#"[{"type":"public-key","alg":-257}]"#, #"[{"type":"public-key","alg":-8},{"type":"public-key","alg":-257}]"#
        ] {
            let payload = "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"pubKeyCredParams\":\(unsupportedParams)}"
            var out: [MobileServiceResult] = []
            algController.perform(MobilePasskeyRequest(operation: "create", requestJSON: payload), nativeServices: true, admittedAction: true) { out.append($0) }
            precondition(out.count == 1 && out[0].status == "unsupported" && out[0].wire["passkey"] == nil)
            let msg = out[0].message ?? ""
            precondition(!msg.contains("example.com") && !msg.contains(validChallenge))
        }
        precondition(algPresenter.startCalls == 0, "unsupported pubKeyCredParams must never invoke presenter")
        for supportedParams in [#"[{"type":"public-key","alg":-7}]"#, #"[{"type":"public-key","alg":-257},{"type":"public-key","alg":-7}]"#, #"[]"#, #"null"#
        ] {
            let p = FakePasskeysPresenter()
            let c = MobilePasskeysController(configuration: config, presenter: p, isForegroundActive: { true })
            let payload = "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"pubKeyCredParams\":\(supportedParams)}"
            var out: [MobileServiceResult] = []
            c.perform(MobilePasskeyRequest(operation: "create", requestJSON: payload), nativeServices: true, admittedAction: true) { out.append($0) }
            precondition(p.startCalls == 1 && out.isEmpty && c.isActive, "supported pubKeyCredParams \(supportedParams) must reach presenter")
        }
        let createWithExclusions = MobilePasskeyRequest(operation: "create",
            requestJSON: "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"excludeCredentials\":[{\"type\":\"public-key\",\"id\":\"AQID\"}]}")
        let ios174Config = MobilePasskeysConfiguration(relyingPartyIDs: ["example.com"], platformSupported: true, supportsExcludedCredentials: true)
        let ios174Presenter = FakePasskeysPresenter()
        let ios174Controller = MobilePasskeysController(configuration: ios174Config, presenter: ios174Presenter, isForegroundActive: { true })
        var ios174Out: [MobileServiceResult] = []
        ios174Controller.perform(createWithExclusions, nativeServices: true, admittedAction: true) { ios174Out.append($0) }
        precondition(ios174Presenter.startCalls == 1 && ios174Controller.isActive && ios174Out.isEmpty)
        let ios16Config = MobilePasskeysConfiguration(relyingPartyIDs: ["example.com"], platformSupported: true, supportsExcludedCredentials: false)
        let ios16Presenter = FakePasskeysPresenter()
        let ios16Controller = MobilePasskeysController(configuration: ios16Config, presenter: ios16Presenter, isForegroundActive: { true })
        var ios16Out: [MobileServiceResult] = []
        ios16Controller.perform(createWithExclusions, nativeServices: true, admittedAction: true) { ios16Out.append($0) }
        precondition(ios16Presenter.startCalls == 0, "non-empty excludeCredentials on iOS 16.0-17.3 must never invoke presenter")
        precondition(ios16Out.count == 1 && ios16Out[0].status == "unsupported" && ios16Out[0].wire["passkey"] == nil)
        precondition(!(ios16Out[0].message ?? "").contains(validChallenge) && !(ios16Out[0].message ?? "").contains("example.com"))
        for emptyExclusions in ["{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"excludeCredentials\":[]}",
            "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"excludeCredentials\":null}"
        ] {
            let p = FakePasskeysPresenter()
            let c = MobilePasskeysController(configuration: ios16Config, presenter: p, isForegroundActive: { true })
            var out: [MobileServiceResult] = []
            c.perform(MobilePasskeyRequest(operation: "create", requestJSON: emptyExclusions), nativeServices: true, admittedAction: true) { out.append($0) }
            precondition(p.startCalls == 1 && out.isEmpty && c.isActive)
        }
        let attachPresenter = FakePasskeysPresenter()
        let attachController = MobilePasskeysController(configuration: config, presenter: attachPresenter, isForegroundActive: { true })
        let crossPlatformCreate = MobilePasskeyRequest(operation: "create",
            requestJSON: "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"authenticatorSelection\":{\"authenticatorAttachment\":\"cross-platform\"}}")
        var crossPlatformOut: [MobileServiceResult] = []
        attachController.perform(crossPlatformCreate, nativeServices: true, admittedAction: true) { crossPlatformOut.append($0) }
        precondition(attachPresenter.startCalls == 0, "cross-platform create must never invoke presenter")
        precondition(crossPlatformOut.count == 1 && crossPlatformOut[0].status == "unsupported" && crossPlatformOut[0].wire["passkey"] == nil)
        precondition(!(crossPlatformOut[0].message ?? "").contains(validChallenge) && !(crossPlatformOut[0].message ?? "").contains("example.com"))
        for malformedAttach in [#"{"authenticatorAttachment":"bogus"}"#, #"{"authenticatorAttachment":123}"#] {
            let req = MobilePasskeyRequest(operation: "create",
                requestJSON: "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"authenticatorSelection\":\(malformedAttach)}")
            var out: [MobileServiceResult] = []
            attachController.perform(req, nativeServices: true, admittedAction: true) { out.append($0) }
            precondition(out.count == 1 && out[0].status == "failed" && out[0].wire["passkey"] == nil)
        }
        precondition(attachPresenter.startCalls == 0)
        let platformCreate = MobilePasskeyRequest(operation: "create",
            requestJSON: "{\"challenge\":\"\(validChallenge)\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"},\"authenticatorSelection\":{\"authenticatorAttachment\":\"platform\",\"userVerification\":\"required\"}}"
        )
        var platformOut: [MobileServiceResult] = []
        attachController.perform(platformCreate, nativeServices: true, admittedAction: true) { platformOut.append($0) }
        precondition(attachPresenter.startCalls == 1 && attachController.isActive && platformOut.isEmpty)
        if case .create(let parsedPlatform)? = attachPresenter.lastRequest {
            precondition(parsedPlatform.authenticatorAttachment == .platform)
            precondition(parsedPlatform.userVerification == .required)
        } else { preconditionFailure("expected parsed platform create request") }
        let crossRegPresenter = FakePasskeysPresenter()
        let crossRegController = MobilePasskeysController(configuration: config, presenter: crossRegPresenter, isForegroundActive: { true })
        var crossRegResults: [MobileServiceResult] = []
        crossRegController.perform(createPasskey, nativeServices: true, admittedAction: true) { crossRegResults.append($0) }
        crossRegPresenter.callbacks[0](.registration(MobilePasskeyRegistrationPayload(credentialID: credID,
            clientDataJSON: Data(#"{"type":"webauthn.create","origin":"https://example.com"}"#.utf8), attestationObject: Data([0xa1, 0xfb, 0xff, 0x01]), authenticatorAttachment: .crossPlatform
        )))
        precondition(crossRegResults.count == 1 && crossRegResults[0].status == "completed")
        try Data(crossRegResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[6]))
        let crossAssertPresenter = FakePasskeysPresenter()
        let crossAssertController = MobilePasskeysController(configuration: config, presenter: crossAssertPresenter, isForegroundActive: { true })
        var crossAssertResults: [MobileServiceResult] = []
        crossAssertController.perform(signInPasskey, nativeServices: true, admittedAction: true) { crossAssertResults.append($0) }
        crossAssertPresenter.callbacks[0](.assertion(MobilePasskeyAssertionPayload(credentialID: credID,
            clientDataJSON: Data(#"{"type":"webauthn.get","origin":"https://auth.example.com"}"#.utf8), authenticatorData: Data([0x11, 0x22, 0xfb, 0xfe]), signature: Data([0x30, 0x44, 0xff, 0x02]), userHandle: nil,
            authenticatorAttachment: .crossPlatform
        )))
        precondition(crossAssertResults.count == 1 && crossAssertResults[0].status == "completed")
        try Data(crossAssertResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[7]))
        var omittedAttachResults: [MobileServiceResult] = []
        crossAssertController.perform(signInPasskey, nativeServices: true, admittedAction: true) { omittedAttachResults.append($0) }
        crossAssertPresenter.callbacks[1](.assertion(MobilePasskeyAssertionPayload(credentialID: credID,
            clientDataJSON: Data(#"{"type":"webauthn.get","origin":"https://auth.example.com"}"#.utf8), authenticatorData: Data([0x11, 0x22, 0xfb, 0xfe]), signature: Data([0x30, 0x44, 0xff, 0x02]), userHandle: nil,
            authenticatorAttachment: nil
        )))
        precondition(omittedAttachResults.count == 1 && omittedAttachResults[0].status == "completed")
        try Data(omittedAttachResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[8]))
        let flightFence = MobilePasskeysFlightFence()
        var bgDeliveredOnMain = false
        var bgOutcomes: [MobilePasskeyPresenterOutcome] = []
        var bgBeforeCalled = false
        let bgFlight = flightFence.begin { outcome in
            precondition(Thread.isMainThread, "flight completion must execute on main thread")
            precondition(bgBeforeCalled, "beforeCallback must run before completion")
            bgDeliveredOnMain = true
            bgOutcomes.append(outcome)
        }
        let bgDispatched = DispatchSemaphore(value: 0)
        DispatchQueue.global(qos: .userInitiated).async {
            precondition(!Thread.isMainThread)
            bgFlight.deliver(.registration(regPayload)) {
                precondition(Thread.isMainThread)
                bgBeforeCalled = true
            }
            bgDispatched.signal()
        }
        precondition(bgDispatched.wait(timeout: .now() + 5) == .success)
        let bgDeadline = Date().addingTimeInterval(5)
        while !bgDeliveredOnMain && Date() < bgDeadline { RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01)) }
        precondition(bgDeliveredOnMain && bgOutcomes == [.registration(regPayload)] && !flightFence.isActive)
        bgFlight.deliver(.error(.failed))
        RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.02))
        precondition(bgOutcomes.count == 1)
        var staleFlight1Outcomes: [MobilePasskeyPresenterOutcome] = []
        let flight1 = flightFence.begin { staleFlight1Outcomes.append($0) }
        flightFence.cancel()
        var flight2Outcomes: [MobilePasskeyPresenterOutcome] = []
        let flight2 = flightFence.begin { outcome in
            precondition(Thread.isMainThread)
            flight2Outcomes.append(outcome)
        }
        let staleDone = DispatchSemaphore(value: 0)
        DispatchQueue.global(qos: .userInitiated).async {
            precondition(!Thread.isMainThread)
            flight1.deliver(.registration(regPayload))
            flight1.deliver(.error(.failed))
            staleDone.signal()
        }
        precondition(staleDone.wait(timeout: .now() + 5) == .success)
        flight1.deliver(.error(.canceled))
        let staleDrain = DispatchSemaphore(value: 0)
        DispatchQueue.main.async { staleDrain.signal() }
        let staleDeadline = Date().addingTimeInterval(5)
        while staleDrain.wait(timeout: .now()) != .success && Date() < staleDeadline { RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01)) }
        precondition(staleFlight1Outcomes.isEmpty && flight2Outcomes.isEmpty && flightFence.isActive)
        let flight2Assertion = MobilePasskeyAssertionPayload(credentialID: credID, clientDataJSON: Data(#"{"type":"webauthn.get"}"#.utf8), authenticatorData: Data([0x01, 0x02]),
            signature: Data([0x03, 0x04]), userHandle: nil, authenticatorAttachment: .crossPlatform)
        let f2Dispatched = DispatchSemaphore(value: 0)
        DispatchQueue.global(qos: .userInitiated).async {
            precondition(!Thread.isMainThread)
            flight2.deliver(.assertion(flight2Assertion))
            f2Dispatched.signal()
        }
        precondition(f2Dispatched.wait(timeout: .now() + 5) == .success)
        let f2Deadline = Date().addingTimeInterval(5)
        while flight2Outcomes.isEmpty && Date() < f2Deadline { RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01)) }
        precondition(flight2Outcomes == [.assertion(flight2Assertion)] && !flightFence.isActive)
        weak var weakCancelledFlight: MobilePasskeysFlightFence.Flight?
        do {
            let scopedFence = MobilePasskeysFlightFence()
            let f = scopedFence.begin { _ in }
            weakCancelledFlight = f
            scopedFence.cancel()
        }
        precondition(weakCancelledFlight == nil, "cancelled flight leaked")
        weak var weakCompletedFlight: MobilePasskeysFlightFence.Flight?
        do {
            let scopedFence = MobilePasskeysFlightFence()
            let f = scopedFence.begin { _ in }
            weakCompletedFlight = f
            f.deliver(.error(.canceled))
        }
        precondition(weakCompletedFlight == nil, "completed flight leaked")
    }
}
`

const serviceChecks = `
import AVFoundation
struct ServiceFixtures: Decodable {
    let contacts: MobileContactSelection
    let requests: [MobileServiceRequest]
    let audio: MobileAudioDocument
    let result: MobileServiceResult
    let reply: MobileReply
}
@main
enum ServiceChecks {
    static func rejected(_ operation: () throws -> Void) {
        do { try operation(); preconditionFailure("expected rejected service input") } catch {}
    }
    static func background<T>(_ operation: @escaping () throws -> T) throws -> T {
        let semaphore = DispatchSemaphore(value: 0)
        var result: Result<T, Error>?
        DispatchQueue.global().async { result = Result(catching: operation); semaphore.signal() }
        semaphore.wait()
        return try result!.get()
    }
    static func notification(_ date: String, _ time: String) -> MobileNotificationRequest {
        MobileNotificationRequest(operation: "schedule", identifier: "notes:1", title: "Reminder", body: nil, route: "/notes/1", date: date, time: time)
    }
    static func main() throws {
        let decoder = JSONDecoder()
        let fixture = try decoder.decode(ServiceFixtures.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let contactsRequest = MobileContactsRequest(multiple: false, fields: ["phone"])
        try contactsRequest.accept(fixture.contacts)
        let contactResult = MobileServiceResult(status: "completed", contacts: fixture.contacts)
        let contactRoundTrip = try decoder.decode(MobileServiceResult.self, from: Data(contactResult.json.utf8))
        try contactsRequest.accept(contactRoundTrip.contacts!)
        precondition(contactRoundTrip.contacts!.contacts[0].phones![0].value == "+123")
        rejected { try MobileContactsRequest(multiple: false, fields: ["bad"]).validate() }
        rejected { try MobileContactsRequest(multiple: false, fields: ["phone", "phone"]).validate() }
        rejected { try contactsRequest.accept(MobileContactSelection(contacts: [])) }
        rejected { try contactsRequest.accept(MobileContactSelection(contacts: fixture.contacts.contacts + fixture.contacts.contacts)) }
        rejected { try MobileContactsRequest(multiple: false, fields: []).accept(fixture.contacts) }
        for request in fixture.requests { try request.validate() }
        precondition(fixture.requests[6].push?.operation == "register")
        let push = MobilePushRequest(operation: "register")
        try push.accept(MobilePushState(permission: "authorized", registered: true, token: "abcdef", environment: "development"))
        try MobilePushRequest(operation: "status").accept(MobilePushState(permission: "notDetermined", registered: false))
        rejected { try MobilePushRequest(operation: "").validate() }
        rejected { try push.accept(MobilePushState(permission: "", registered: false)) }
        rejected { try push.accept(MobilePushState(permission: "authorized", registered: false, token: "ab")) }
        for token in ["AABB", "z0", "a", String(repeating: "ab", count: 257)] {
            rejected { try push.accept(MobilePushState(permission: "authorized", registered: true, token: token)) }
        }
        rejected { try MobilePushRequest(operation: "unregister").accept(MobilePushState(permission: "authorized", registered: true)) }
        let pushResult = MobileServiceResult(status: "completed", push: MobilePushState(permission: "authorized", registered: true, token: "aabb"))
        let pushJSON = try JSONSerialization.data(withJSONObject: pushResult.wire)
        let decodedPush = try decoder.decode(MobileServiceResult.self, from: pushJSON)
        precondition(decodedPush.push?.token == "aabb")
        precondition(decodedPush.push?.provider == "apns" && (pushResult.wire["push"] as? [String: Any])?["provider"] as? String == "apns")
        try MobilePushRequest(operation: "next").validate()
        try MobilePushRequest(operation: "acknowledge", identifier: String(repeating: "a", count: 32)).validate()
        try MobilePushRequest(operation: "next").accept(MobilePushState(permission: "authorized", registered: false))
        rejected { try push.accept(MobilePushState(permission: "authorized", registered: true, token: "aabb", provider: "fcm")) }
        precondition(MobilePushState.environment(profile: Data()) == nil)
        let profile = Data(#"<?xml version="1.0"?><plist version="1.0"><dict><key>Entitlements</key><dict><key>aps-environment</key><string>production</string></dict></dict></plist>"#.utf8)
        precondition(MobilePushState.environment(profile: profile) == "production")
        precondition(MobileServiceResult(status: "failed", push: pushResult.push).wire["push"] == nil)
        precondition(MobilePushRoute.route(remote: true, identifier: "remote", userInfo: ["gofastr.route": "/settings/push"]) == "/settings/push")
        precondition(MobilePushRoute.route(remote: false, identifier: "foreign", userInfo: ["gofastr.route": "/settings/push"]) == nil)
        precondition(MobilePushRoute.route(remote: false, identifier: "gofastr.notification.test", userInfo: ["gofastr.route": "/notes/1"]) == "/notes/1")
        precondition(MobilePushRoute.route(remote: true, identifier: "", userInfo: [:]) == nil)
        for remote in [true, false] {
            let queue = MobileNotificationRouteQueue()
            var active = false
            var opened: [String] = []
            let open: (String) -> Bool = { route in
                guard active else { return false }
                opened.append(route)
                return true
            }
            if let route = MobilePushRoute.route(remote: remote, identifier: "gofastr.notification.test", userInfo: ["gofastr.route": "/settings/push"]) { queue.enqueue(route) }
            queue.flush(nil)
            queue.flush(open)
            queue.flush(open)
            precondition(queue.pending == "/settings/push" && opened.isEmpty)
            active = true
            queue.flush(open)
            queue.flush(open)
            precondition(queue.pending == nil && opened == ["/settings/push"])
        }
        for route in ["", "//host/path", "https://host/path", "/a/../b", "/%2e%2e/b", "/%2fhost", "/bad\\route", "/a#b", "/a b", "/a%00b", "/bad%"] {
            precondition(MobilePushRoute.route(remote: true, identifier: "", userInfo: ["gofastr.route": route]) == nil)
        }
        precondition(fixture.requests[0].commit == nil, "false commit is omitted by canonical Go JSON")
        precondition(fixture.requests[3].commit == true)
        precondition(fixture.requests[4].browser?.readerMode == true)
        for url in ["", "/relative", "file:///etc/passwd", "https://user@example.com", "https:///path", "https://example.com/\n", String(repeating: "x", count: 2049)] {
            do {
                try MobileBrowserRequest(url: url, readerMode: nil, dismissLabel: nil).validate()
                preconditionFailure("invalid browser URL accepted")
            } catch {}
        }
        do {
            try MobileBrowserRequest(url: "https://example.com", readerMode: nil, dismissLabel: "other").validate()
            preconditionFailure("invalid browser label accepted")
        } catch {}
        let oauth = fixture.requests[5].authentication!
        let accepted = oauth.acceptCallback(URL(string: "dev.example.app:/oauth?code=code&state=state")!)
        precondition(accepted?.authorizationCode == "code" && accepted?.state == "state")
        for callback in ["other.app:/oauth?code=code&state=state", "dev.example.app:/elsewhere?code=code&state=state",
            "dev.example.app://other/oauth?code=code&state=state", "dev.example.app:/oauth?code=code&state=other", "dev.example.app:/oauth?code=code",
            "dev.example.app:/oauth?code=code&state=state&state=state", "dev.example.app:/oauth?code=code&code=extra&state=state",
            "dev.example.app:/oauth?error=access_denied&state=state", "dev.example.app:/oauth?code=code&state=state#fragment", ] { precondition(oauth.acceptCallback(URL(string: callback)!) == nil) }
        precondition(MobileServiceResult(status: "cancelled", authentication: accepted).wire["authentication"] == nil)
        let authWire = MobileServiceResult(status: "completed", authentication: accepted).wire["authentication"] as? [String: String]
        precondition(authWire == ["authorizationCode": "code", "state": "state"])
        precondition(fixture.reply.serviceId == "opaque-service" && fixture.reply.dataVersion == "epoch:2" && fixture.reply.changed == true)
        let roundTrip = try decoder.decode(MobileServiceResult.self, from: Data(fixture.result.json.utf8))
        precondition(roundTrip.file == fixture.audio.file && roundTrip.durationMillis == 1)
        _ = try fixture.audio.validatedBytes()
        try Data(fixture.result.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))
        let oldReply = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"revision":0}"#.utf8))
        precondition(oldReply.serviceId == nil && oldReply.changed == nil)
        let attachment = try decoder.decode(MobileAttachment.self, from: Data(#"{"id":"file","name":"voice","mediaType":"audio/wav","size":48,"destination":"/files/1"}"#.utf8))
        precondition(attachment.audio == nil)
        for json in [#"{"id":"bad"}"#, #"{"id":"bad","clipboard":{"text":"x"},"audio":{"title":"Record"}}"#, #"{"id":"","clipboard":{"text":"x"}}"#] {
            rejected { try decoder.decode(MobileServiceRequest.self, from: Data(json.utf8)).validate() }
        }
        for json in [#"{"id":"device","deviceInfo":{}}"#, #"{"id":"device","deviceInfo":{"operation":"subscribe"}}"#, #"{"id":"device","deviceInfo":{"operation":"info"},"clipboard":{"text":"x"}}"#] {
            rejected { try decoder.decode(MobileServiceRequest.self, from: Data(json.utf8)).validate() }
        }
        let device = try decoder.decode(MobileServiceRequest.self, from: Data(#"{"id":"device","deviceInfo":{"operation":"battery"}}"#.utf8))
        try device.validate()
        let deviceRoundTrip = try decoder.decode(MobileServiceRequest.self, from: JSONEncoder().encode(device))
        precondition(deviceRoundTrip.deviceInfo?.operation == "battery")
        let emptyClipboard = try decoder.decode(MobileServiceRequest.self, from: Data(#"{"id":"clear","clipboard":{"text":""}}"#.utf8))
        try emptyClipboard.validate()
        let hugeClipboard = try decoder.decode(MobileServiceRequest.self, from: JSONSerialization.data(withJSONObject: ["id":"copy", "clipboard":["text":String(repeating:"é", count:32769)]]))
        rejected { try hugeClipboard.validate() }
        let zone = TimeZone(identifier: "America/New_York")!
        let now = ISO8601DateFormatter().date(from: "2027-01-01T00:00:00Z")!
        let scheduled = try notification("2027-03-14", "03:30").scheduledDate(now: now, timeZone: zone)
        precondition(ISO8601DateFormatter().string(from: scheduled) == "2027-03-14T07:30:00Z")
        for pair in [("2027-03-14", "02:30"), ("2027-02-29", "10:00"), ("2027-04-31", "10:00"), ("2027-01-01", "24:00"), ("2027-1-01", "00:00"), ("2027-01-01", "0:00"), ("2026-12-31", "01:00"), ("2027-01-01", "00:60")] {
            rejected { _ = try notification(pair.0, pair.1).scheduledDate(now: now, timeZone: zone) }
        }
        rejected { _ = try notification("2027-03-14", "03:30").scheduledDate(now: scheduled, timeZone: zone) }
        _ = try notification("2027-11-07", "01:30").scheduledDate(now: now, timeZone: zone)
        for route in ["https://example.com", "//example.com/x", "/notes/../private", "/notes/%2e%2e/private", "/notes#code", "/notes\\private"] {
            precondition(!MobileNotificationRequest.localRoute(route))
        }
        let file = fixture.audio.file
        let oversized = MobileFileExport(name: "large.wav", mediaType: "audio/wav", data: Data(repeating: 0, count: 1_048_577).base64EncodedString())
        rejected { _ = try MobileServiceBounds.bytes(oversized) }
        rejected { _ = try MobileServiceBounds.bytes(MobileFileExport(name: "../../escape", mediaType: "text/plain", data: "")) }
        let duplicate = MobileFileExport(name: "recording.wav", mediaType: file.mediaType, data: file.data)
        let collision = MobileFileExport(name: "2-recording.wav", mediaType: file.mediaType, data: file.data)
        let share = MobileShareRequest(title: "Share", text: "Details", files: [file, duplicate, collision])
        let prepared = try background { try share.prepare() }
        defer { try? FileManager.default.removeItem(at: prepared.0) }
        precondition(prepared.1.count == 3 && Set(prepared.1).count == 3)
        for url in prepared.1 {
            precondition(url.deletingLastPathComponent() == prepared.0)
            let sharedBytes = try Data(contentsOf: url)
            precondition(sharedBytes == Data(base64Encoded: file.data))
        }
        rejected { try MobileShareRequest(title: nil, text: nil, files: Array(repeating: file, count: 5)).validate() }
        let half = MobileFileExport(name: "half.txt", mediaType: "text/plain", data: Data(repeating: 1, count: 524289).base64EncodedString())
        rejected { try MobileShareRequest(title: nil, text: nil, files: [half, half]).validate() }
        rejected { try MobileShareRequest(title: nil, text: nil, files: []).validate() }
        let maximumFile = MobileFileExport(name: "maximum.bin", mediaType: "application/octet-stream", data: Data(repeating: 255, count: 1_048_576).base64EncodedString())
        let maximumShare = MobileServiceRequest(id: "maximum", notification: nil, share: MobileShareRequest(title: "Share", text: String(repeating: "\u{1}", count: 65_536), files: [maximumFile]), clipboard: nil, audio: nil, incomingShare: nil, secureStorage: nil, location: nil, widget: nil, contacts: nil, authentication: nil, refresh: nil, commit: nil)
        try maximumShare.validate()
        let maximumJSON = try JSONEncoder().encode(maximumShare)
        precondition(maximumJSON.count <= MobileServiceBounds.maximumJSON, "the bounded JSON envelope must allow escaped slashes and legal 64 KiB text plus a full 1 MiB file")
        let audio = MobileAudioRequest(title: "Voice", maxSeconds: 0, maxBytes: 0)
        precondition(audio.seconds == 60 && audio.bytes == 1_048_576)
        try audio.accept(file, durationMillis: 1)
        for duration in [0, -1, 60001] { rejected { try audio.accept(file, durationMillis: duration) } }
        for seconds in [-1, 61] { rejected { try MobileAudioRequest(title: "Voice", maxSeconds: seconds, maxBytes: nil).validate() } }
        for maximum in [-1, 1048577] { rejected { try MobileAudioRequest(title: "Voice", maxSeconds: nil, maxBytes: maximum).validate() } }
        rejected { try MobileAudioRequest(title: "Voice", maxSeconds: 1, maxBytes: 2).accept(file, durationMillis: 1) }
        rejected { try audio.accept(MobileFileExport(name: "fake.m4a", mediaType: "audio/mp4", data: Data("0000ftypM4A ".utf8).base64EncodedString()), durationMillis: 1) }
        var wav = Data(base64Encoded: file.data)!
        wav[4] = 0
        precondition(!MobileAudioRequest.hasAudioSignature(wav, mediaType: "audio/wav"))
        precondition(!MobileAudioRequest.hasAudioSignature(Data(base64Encoded: file.data)!, mediaType: "audio/ogg"))
        rejected { try audio.accept(MobileFileExport(name: "empty.wav", mediaType: "audio/wav", data: ""), durationMillis: 1) }
        let local = prepared.0.appendingPathComponent("bounded")
        try Data(repeating: 1, count: 33).write(to: local)
        rejected { _ = try background { try MobileServiceBounds.read(local, maximum: 32) } }
        let boundedBytes = try background { try MobileServiceBounds.read(local, maximum: 33) }
        precondition(boundedBytes.count == 33)
        let aacURL = prepared.0.appendingPathComponent("encoded.m4a")
        let encodedAudio = try background { () throws -> MobileFileExport in
            let format = AVAudioFormat(standardFormatWithSampleRate: 16000, channels: 1)!
            let buffer = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: 1600)!
            buffer.frameLength = 1600
            for frame in 0..<1600 { buffer.floatChannelData![0][frame] = 0 }
            do {
                let output = try AVAudioFile(forWriting: aacURL, settings: [AVFormatIDKey: kAudioFormatMPEG4AAC, AVSampleRateKey: 16000, AVNumberOfChannelsKey: 1, AVEncoderBitRateKey: 32000], commonFormat: .pcmFormatFloat32, interleaved: false)
                try output.write(from: buffer)
            }
            let bytes = try MobileServiceBounds.read(aacURL, maximum: 1_048_576)
            let file = MobileFileExport(name: "encoded.m4a", mediaType: "audio/mp4", data: bytes.base64EncodedString())
            try audio.accept(file, durationMillis: 100)
            let player = try AVAudioPlayer(data: bytes)
            precondition(player.duration.isFinite && player.duration > 0 && player.duration <= 1)
            return file
        }
        let encodedResult = MobileServiceResult(status: "completed", permission: "granted", file: encodedAudio, durationMillis: 100)
        try Data(encodedResult.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))
        for status in ["cancelled", "denied", "unsupported", "failed"] {
            let result = MobileServiceResult(status: status, message: "line\nbreak" + String(repeating:"x", count:1024), file: file, durationMillis: 1)
            precondition(result.wire["file"] == nil && result.wire["durationMillis"] == nil)
            let message = result.wire["message"] as! String
            precondition(message.utf8.count <= 512 && !message.contains("\n"))
        }
        var settlement = MobileServiceSettlement()
        let first = settlement.begin()!
        precondition(settlement.begin() == nil)
        precondition(settlement.finish(first))
        precondition(!settlement.finish(first), "permission/share/record callbacks cannot settle twice")
        let second = settlement.begin()!
        precondition(!settlement.finish(first) && settlement.active == second)
        precondition(settlement.finish(second))
        var read = MobileReadGeneration()
        let old = read.begin()
        read.cancel()
        precondition(!read.accepts(old))
        let fresh = read.begin()
        precondition(read.accepts(fresh) && !read.accepts(old))
        var recovery = MobileReadRecovery()
        for code in ["forbidden", "unknown", "internal", "invalid_request", "pending", "cancelled"] {
            precondition(!recovery.recover(code), "Only obsolete read sessions can recover automatically")
        }
        precondition(recovery.recover("stale"))
        for code in ["pending", "cancelled"] {
            recovery.reset()
            precondition(recovery.retry(code))
            precondition(recovery.retry(code))
            precondition(recovery.retry(code))
            precondition(!recovery.retry(code), "Transient watch retries must be bounded")
        }
        precondition(!recovery.retry("forbidden"))
        recovery.reset()
        precondition(recovery.recover("stale"))
        precondition(!recovery.recover("expired"), "Recovery must not loop without a successful watch or explicit retry")
        recovery.reset()
        precondition(recovery.recover("expired"))
        precondition(!recovery.recover("stale"))
        recovery.reset()
        precondition(recovery.recover("stale"))
        let list = try decoder.decode(MobileList.self, from: Data(#"{"rows":[{"id":"kept","title":"Kept","destination":"/notes/kept"}],"selection":{"key":"selected","selected":["kept","deleted"],"maximum":10}}"#.utf8))
        var selection = MobileListSelectionState(list.selection)
        selection.reconcile(list.orderedRows)
        precondition(selection.selected == ["kept"])
        let live = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/notes","title":"Notes","list":{"rows":[]},"live":{"version":"epoch:1"}}"#.utf8))
        precondition(live.live?.version == "epoch:1" && live.form == nil)
    }
}
`

const storeReviewChecks = `
final class FakeStoreReviewProvider: MobileStoreReview {
    var hasActiveWindowScene: Bool
    private(set) var calls = 0
    init(hasActiveWindowScene: Bool) { self.hasActiveWindowScene = hasActiveWindowScene }
    func requestReview() -> Bool {
        calls += 1
        return hasActiveWindowScene
    }
}
@main
enum StoreReviewChecks {
    static func main() throws {
        let decoder = JSONDecoder()
        let request = try decoder.decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        try request.validate()
        let storeReview = request.storeReview!
        precondition(storeReview.operation == "request")
        for badOp in ["", "open", "prompt", "REQUEST", "request "] {
            do {
                try MobileStoreReviewRequest(operation: badOp).validate()
                preconditionFailure("accepted invalid store-review operation: \(badOp)")
            } catch MobileServiceFailure.unsupported {}
            let wire = Data("{\"id\":\"review\",\"storeReview\":{\"operation\":\"\(badOp)\"}}".utf8)
            do {
                try decoder.decode(MobileServiceRequest.self, from: wire).validate()
                preconditionFailure("accepted invalid store-review wire operation: \(badOp)")
            } catch MobileServiceFailure.unsupported {}
        }
        let combined = Data(#"{"id":"two","storeReview":{"operation":"request"},"clipboard":{"text":"x"}}"#.utf8)
        do {
            try decoder.decode(MobileServiceRequest.self, from: combined).validate()
            preconditionFailure("accepted combined store-review and clipboard request")
        } catch MobileServiceFailure.invalid {}
        let activeProvider = FakeStoreReviewProvider(hasActiveWindowScene: true)
        var completedResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(storeReview, nativeServices: true, admittedAction: true, isForegroundActive: true, provider: activeProvider
        ) { completedResults.append($0) }
        precondition(activeProvider.calls == 1, "expected StoreKit seam to be invoked exactly once")
        precondition(completedResults.count == 1, "expected single settlement")
        let completed = completedResults[0]
        precondition(completed.status == "completed")
        precondition(completed.storeReview == MobileStoreReviewResult(handedOff: true))
        precondition(completed.permission == nil && completed.identifier == nil)
        let wireStoreReview = completed.wire["storeReview"] as? [String: Bool]
        precondition(wireStoreReview == ["handedOff": true])
        try Data(completed.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))
        let unadmittedProvider = FakeStoreReviewProvider(hasActiveWindowScene: true)
        var unadmittedResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(storeReview, nativeServices: true, admittedAction: false, isForegroundActive: true, provider: unadmittedProvider
        ) { unadmittedResults.append($0) }
        precondition(unadmittedProvider.calls == 0, "unadmitted action must not invoke StoreKit")
        precondition(unadmittedResults.count == 1 && unadmittedResults[0].status == "cancelled")
        precondition(unadmittedResults[0].wire["storeReview"] == nil)
        let backgroundProvider = FakeStoreReviewProvider(hasActiveWindowScene: true)
        var backgroundResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(storeReview, nativeServices: true, admittedAction: true, isForegroundActive: false, provider: backgroundProvider
        ) { backgroundResults.append($0) }
        precondition(backgroundProvider.calls == 0, "background/inactive state must not invoke StoreKit")
        precondition(backgroundResults.count == 1 && backgroundResults[0].status == "cancelled")
        precondition(backgroundResults[0].wire["storeReview"] == nil)
        let noSceneProvider = FakeStoreReviewProvider(hasActiveWindowScene: false)
        var noSceneResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(storeReview, nativeServices: true, admittedAction: true, isForegroundActive: true, provider: noSceneProvider
        ) { noSceneResults.append($0) }
        precondition(noSceneProvider.calls == 1)
        precondition(noSceneResults.count == 1 && noSceneResults[0].status == "cancelled")
        precondition(noSceneResults[0].wire["storeReview"] == nil)
        let unknownOpProvider = FakeStoreReviewProvider(hasActiveWindowScene: true)
        var unknownOpResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(MobileStoreReviewRequest(operation: "prompt"), nativeServices: true, admittedAction: true, isForegroundActive: true, provider: unknownOpProvider
        ) { unknownOpResults.append($0) }
        precondition(unknownOpProvider.calls == 0, "unknown operation must not invoke StoreKit")
        precondition(unknownOpResults.count == 1 && unknownOpResults[0].status == "unsupported")
        precondition(unknownOpResults[0].wire["storeReview"] == nil)
        let webViewProvider = FakeStoreReviewProvider(hasActiveWindowScene: true)
        var webViewResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(storeReview, nativeServices: false, admittedAction: true, isForegroundActive: true, provider: webViewProvider
        ) { webViewResults.append($0) }
        precondition(webViewProvider.calls == 0, "WebView must not invoke StoreKit")
        precondition(webViewResults.count == 1 && webViewResults[0].status == "unsupported")
        precondition(webViewResults[0].wire["storeReview"] == nil)
        for status in ["cancelled", "unsupported", "failed", "denied"] {
            let result = MobileServiceResult(status: status, storeReview: MobileStoreReviewResult(handedOff: true))
            precondition(result.wire["storeReview"] == nil)
        }
        let initial = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "lifecycle/v1": "available", "network/v1": "available", "store-review/v1": "available"
            ], operations: ["network/v1": ["status"], "store-review/v1": ["request"]])
        let wire = initial.helloPayload()
        precondition((wire["renderer"] as? String) == "uikit")
        precondition((wire["capabilities"] as? [String: String])?["store-review/v1"] == "available")
        precondition((wire["operations"] as? [String: [String]])?["store-review/v1"] == ["request"])
        let withoutStoreReview = initial.retry(transportError: nil, protocolError: "nativeui: invalid capability \"store-review/v1\""
        )!
        precondition(withoutStoreReview.capabilities["store-review/v1"] == nil)
        precondition(withoutStoreReview.operations["store-review/v1"] == nil)
        precondition(withoutStoreReview.capabilities["lifecycle/v1"] == "available")
        precondition(withoutStoreReview.operations["network/v1"] == ["status"])
        precondition(withoutStoreReview.includeOperations)
        precondition(withoutStoreReview.retry(transportError: nil, protocolError: "nativeui: invalid capability \"store-review/v1\""
        ) == nil)
        let withoutBoth = withoutStoreReview.retry(transportError: nil, protocolError: "nativeui: invalid capability \"lifecycle/v1\""
        )!
        precondition(withoutBoth.capabilities["lifecycle/v1"] == nil)
        precondition(withoutBoth.capabilities["store-review/v1"] == nil)
        precondition(withoutBoth.operations["network/v1"] == ["status"])
        let withoutLifecycleFirst = initial.retry(transportError: nil, protocolError: "nativeui: invalid capability \"lifecycle/v1\""
        )!
        precondition(withoutLifecycleFirst.capabilities["lifecycle/v1"] == nil)
        precondition(withoutLifecycleFirst.capabilities["store-review/v1"] == "available")
        precondition(withoutLifecycleFirst.operations["store-review/v1"] == ["request"])
        let withoutBothReversed = withoutLifecycleFirst.retry(transportError: nil, protocolError: "nativeui: invalid capability \"store-review/v1\""
        )!
        precondition(withoutBothReversed.capabilities == withoutBoth.capabilities)
        precondition(withoutBothReversed.operations == withoutBoth.operations)
        let legacyNoOps = initial.retry(transportError: "nativeui: invalid command", protocolError: nil
        )!
        precondition(!legacyNoOps.includeOperations)
        precondition(legacyNoOps.capabilities["lifecycle/v1"] == nil)
        precondition(legacyNoOps.capabilities["store-review/v1"] == nil)
        precondition(legacyNoOps.capabilities["navigation/v1"] == "available")
        precondition(legacyNoOps.helloPayload()["operations"] == nil)
        precondition(legacyNoOps.retry(transportError: "nativeui: invalid command", protocolError: nil) == nil)
        precondition(initial.retry(transportError: nil, protocolError: "nativeui: invalid capability \"navigation/v1\"") == nil)
        precondition(initial.retry(transportError: "other error", protocolError: nil) == nil)
    }
}
`

const reliabilityChecks = `
import Foundation
final class CheckpointEvents: @unchecked Sendable {
    private let lock = NSLock()
    private var events: [String] = []
    func append(_ event: String) { lock.lock(); defer { lock.unlock() }; events.append(event) }
    var snapshot: [String] { lock.lock(); defer { lock.unlock() }; return events }
}
@main struct ReliabilityChecks {
    static func main() {
        var writes: [(String, Int, (Bool) -> Void)] = []
        let draft = MobileComposerDraft { writes.append(($0, $1, $2)) }
        draft.changed("p")
        draft.changed("pending")
        precondition(writes.isEmpty)
        draft.flush()
        precondition(writes.count == 1 && writes[0].0 == "pending")
        draft.changed("")
        draft.flush()
        var stored: Bool?
        draft.flush { stored = $0 }
        writes[0].2(false)
        precondition(stored == nil && writes.count == 2 && writes[1].0 == "" && writes[1].1 > writes[0].1)
        writes[1].2(true)
        precondition(stored == true)
        draft.changed("retry")
        draft.flush { stored = $0 }
        writes[2].2(false)
        precondition(stored == false)
        draft.flush()
        precondition(writes[3].0 == "retry" && writes[3].1 > writes[2].1)
        writes[3].2(true)
        draft.changed("before")
        draft.changed("after")
        RunLoop.main.run(until: Date().addingTimeInterval(0.5))
        precondition(writes.count == 5 && writes[4].0 == "after")
        writes[4].2(true)
        let sequencer = MobileCommandSequencer()
        let write = BlockOperation {}, reopen = BlockOperation {}, close = BlockOperation {}
        sequencer.prepare(write, kind: "composer-draft", instance: "chat")
        sequencer.prepare(close, kind: "close", instance: "chat")
        sequencer.prepare(reopen, kind: "open", instance: nil)
        precondition([close, reopen].allSatisfy { op in op.dependencies.contains { $0 === write } })
        let late = BlockOperation {}, clear = BlockOperation {}
        sequencer.prepare(late, kind: "composer-draft", instance: "source")
        sequencer.prepare(clear, kind: "composer-draft", instance: "replacement")
        precondition(clear.dependencies.contains { $0 === late })
        write.start()
        late.start()
        clear.start()
        let events = CheckpointEvents()
        let saveStarted = DispatchSemaphore(value: 0)
        let releaseSave = DispatchSemaphore(value: 0)
        let newerStored = DispatchSemaphore(value: 0)
        let first = BlockOperation { events.append("old-checkpoint") }
        sequencer.prepare(first, kind: "checkpoint", instance: "editor")
        let save = BlockOperation {
            events.append("save")
            saveStarted.signal()
            precondition(releaseSave.wait(timeout: .now() + 10) == .success)
        }
        sequencer.prepare(save, kind: "action", instance: "editor")
        precondition(save.dependencies.contains { $0 === first }, "older buffer checkpoints must precede a mutation")
        let newer = BlockOperation { events.append("new-checkpoint"); newerStored.signal() }
        sequencer.prepare(newer, kind: "checkpoint", instance: "editor")
        precondition(newer.dependencies.contains { $0 === first })
        precondition(!newer.dependencies.contains { $0 === save }, "typing checkpoints must not wait for a pending save")
        let completion = BlockOperation { events.append("complete") }
        sequencer.prepare(completion, kind: "complete", instance: "editor")
        precondition(completion.dependencies.contains { $0 === newer }, "complete must not overtake an older queued checkpoint")
        let other = BlockOperation {}
        sequencer.prepare(other, kind: "checkpoint", instance: "other-editor")
        precondition(other.dependencies.isEmpty, "independent editors must remain independent")
        let watch = BlockOperation {}
        sequencer.prepare(watch, kind: "watch", instance: "editor")
        precondition(watch.dependencies.isEmpty, "long reads must not hold the checkpoint lane")
        let queue = OperationQueue()
        queue.maxConcurrentOperationCount = 4
        queue.addOperations([first, save, newer], waitUntilFinished: false)
        precondition(saveStarted.wait(timeout: .now() + 10) == .success)
        precondition(newerStored.wait(timeout: .now() + 10) == .success, "a live pending save must not starve durability")
        releaseSave.signal()
        save.waitUntilFinished()
        queue.addOperations([completion, other, watch], waitUntilFinished: true)
        let recorded = events.snapshot
        precondition(recorded.filter { $0 == "save" }.count == 1, "no mutation may be replayed")
        precondition(recorded.firstIndex(of: "old-checkpoint")! < recorded.firstIndex(of: "save")!)
        precondition(recorded.firstIndex(of: "old-checkpoint")! < recorded.firstIndex(of: "new-checkpoint")!)
        precondition(recorded.firstIndex(of: "new-checkpoint")! < recorded.firstIndex(of: "complete")!)
        let after = BlockOperation {}
        sequencer.prepare(after, kind: "checkpoint", instance: "editor")
        precondition(after.dependencies.isEmpty, "finished operations must not accumulate a dependency history")
        for kind in ["respond", "file-result", "service-result", "open"] {
            let checkpoint = BlockOperation {}
            sequencer.prepare(checkpoint, kind: "checkpoint", instance: kind)
            let mutation = BlockOperation {}
            sequencer.prepare(mutation, kind: kind, instance: kind)
            precondition(mutation.dependencies.contains { $0 === checkpoint })
            let next = BlockOperation {}
            sequencer.prepare(next, kind: "checkpoint", instance: kind)
            precondition(!next.dependencies.contains { $0 === mutation }, "long operations must not block newer buffers")
            let close = BlockOperation {}
            sequencer.prepare(close, kind: "close", instance: kind)
            precondition(close.dependencies.contains { $0 === next }, "close must not release ownership ahead of a submitted checkpoint")
        }
        let inFlightExport = BlockOperation {}
        sequencer.prepare(inFlightExport, kind: "file-result", instance: "exporter")
        let lock = BlockOperation {}
        sequencer.prepare(lock, kind: "lock", instance: nil)
        let lateExport = BlockOperation {}
        sequencer.prepare(lateExport, kind: "file-result", instance: "exporter", afterPrivacyLock: true)
        precondition(lock.dependencies.isEmpty, "privacy lock must not wait for an outstanding export")
        precondition(lateExport.dependencies == [lock], "status-only export settlement must wait for privacy lock")
        var fence = MobileCheckpointFence()
        let beforeSave = fence.begin(revision: 3)
        precondition(fence.accepts(beforeSave, revision: 3, replyRevision: 3))
        fence.invalidate()
        precondition(!fence.accepts(beforeSave, revision: 3, replyRevision: 3), "a late clean checkpoint must not unlock a pending/unknown action at the same buffer revision")
        let pendingSave = fence.begin(revision: 3)
        fence.invalidate()
        precondition(!fence.accepts(pendingSave, revision: 3, replyRevision: 3), "a pending snapshot must not relock an already completed save")
        let older = fence.begin(revision: 4)
        let latest = fence.begin(revision: 4)
        precondition(!fence.accepts(older, revision: 4, replyRevision: 4))
        precondition(!fence.accepts(latest, revision: 5, replyRevision: 4), "never adopt over a newer local edit")
        precondition(!fence.accepts(latest, revision: 4, replyRevision: nil))
        precondition(!fence.accepts(latest, revision: 4, replyRevision: 3))
        precondition(fence.accepts(latest, revision: 4, replyRevision: 4))
        var deferral = MobileCheckpointDeferral()
        var deferredResults: [Bool] = []
        precondition(!deferral.hold { deferredResults.append($0) }, "pending business saves still allow immediate checkpoints")
        deferral.begin()
        precondition(deferral.hold { deferredResults.append($0) })
        precondition(deferral.hold { deferredResults.append($0) })
        deferral.begin()
        precondition(deferredResults.isEmpty, "hold raw buffers while a completion may canonicalize them or leave may discard them")
        let callbacks = deferral.finish()
        precondition(callbacks.count == 2)
        callbacks.forEach { $0(true) }
        precondition(deferredResults == [true, true], "coalesce deferred requests into one fresh post-completion snapshot")
        precondition(deferral.finish().isEmpty, "never repeat deferred storage or callbacks")
        precondition(!deferral.hold { _ in })
        deferral.begin()
        precondition(deferral.hold { deferredResults.append($0) })
        deferral.finish().forEach { $0(false) }
        precondition(deferredResults == [true, true, false], "successful explicit departure must not resurrect a discarded draft")
        var results: [Bool] = []
        let batch = MobileCheckpointBatch(count: 2) { results.append($0) }
        batch.complete(true)
        precondition(results.isEmpty, "hold background lifetime until every submitted checkpoint replies")
        batch.complete(true)
        batch.complete(false)
        batch.expire()
        precondition(results == [true], "end a completed batch only once")
        let failed = MobileCheckpointBatch(count: 2) { results.append($0) }
        failed.complete(false)
        failed.complete(true)
        precondition(results == [true, false], "one failed or uncertain editor prevents a durable-success claim")
        let expired = MobileCheckpointBatch(count: 2) { results.append($0) }
        expired.complete(true)
        expired.expire()
        expired.expire()
        expired.complete(true)
        precondition(results == [true, false, false], "expiration must finish once without replaying a checkpoint or mutation")
        let normal = MobileRetainedRoute(route: "/items/a", draftKey: "draft-a", uncertain: false)
        let unknown = MobileRetainedRoute(route: "/items/pending", draftKey: "draft-pending", uncertain: true)
        precondition(!MobileRestorationSafety.canOpen(route: normal.route, draftKey: nil, editor: true, retained: [normal]))
        precondition(!MobileRestorationSafety.canOpen(route: "/items/alias", draftKey: "draft-a", editor: true, retained: [normal]), "restore must not steal semantic draft ownership")
        precondition(!MobileRestorationSafety.canOpen(route: "/items/new", draftKey: "new", editor: true, retained: [unknown]), "a retained pending/unknown editor blocks speculative editor restoration")
        precondition(MobileRestorationSafety.canOpen(route: "/items", draftKey: nil, editor: false, retained: [unknown]), "safe read-only roots remain restorable")
        precondition(MobileRestorationSafety.canOpen(route: "/items/new", draftKey: "new", editor: true, retained: [normal]))
        precondition(MobileRestorationSafety.canOpen(route: "/other", draftKey: "", editor: true, retained: [MobileRetainedRoute(route: "/original", draftKey: "", uncertain: false)]))
    }
}
`

const webLinkChecks = `
@main
enum WebLinkChecks {
    struct Fixture: Decodable {
        let request: MobileServiceRequest
        let screens: [String: String]
    }
    static func main() throws {
        let decoder = JSONDecoder()
        let fixture = try decoder.decode(Fixture.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        try fixture.request.validate()
        for accepted in [false, true] {
            var finishOpen: ((Bool) -> Void)?
            var results: [String] = []
            fixture.request.openURL!.perform(open: { target, callback in
                precondition(target.absoluteString == "https://example.org/help?topic=links" && finishOpen == nil)
                finishOpen = callback
            }, completion: { results.append($0.status) })
            precondition(results.isEmpty, "handoff must wait for the system callback")
            finishOpen!(accepted)
            precondition(results == [accepted ? "completed" : "failed"])
        }
        for url in ["http://localhost:8080/help", "https://127.0.0.1/", "http://[::1]:8080/", "https://xn--bcher-kva.example"] {
            try MobileOpenURLRequest(url: url).validate()
        }
        for url in ["/notes/1", "file:///notes/1", "https:///notes/1", "https://user:secret@example.org",
            "https://example.org:", "https://example.org:0", "https://example.org:65536", "https://[a]", "https://bad_host.org/", "https://%65xample.org", "https://bücher.example",
            "https://example.org/%xx", "https://example.org/a b", "https://example.org/a\\b", "https://example.org/" + String(repeating: "x", count: 2048)
        ] {
            MobileOpenURLRequest(url: url).perform(open: { _, _ in
                preconditionFailure("invalid URL was handed off: \(url)")
            }, completion: { precondition($0.status == "failed") })
        }
        let both = Data(#"{"id":"two","openURL":{"url":"https://example.org"},"browser":{"url":"https://example.org"}}"#.utf8)
        do {
            try decoder.decode(MobileServiceRequest.self, from: both).validate()
            preconditionFailure("request included two effects")
        } catch MobileServiceFailure.invalid {}
        let hosts = ["links.example.org", "xn--bcher-kva.example"]
        func activity(_ url: String?, type: String = NSUserActivityTypeBrowsingWeb) -> NSUserActivity {
            let incoming = NSUserActivity(activityType: type)
            incoming.webpageURL = url.flatMap { URL(string: $0) }
            return incoming
        }
        var lookups: [String] = []
        func lookup(_ route: String) -> Bool {
            lookups.append(route)
            return MobileResponse.routeScreen(from: fixture.screens[route] ?? "", capabilities: [:]) != nil
        }
        let cases = [(activity("https://LINKS.example.org:443/notes/1?tag=work%20now#section"), true), (activity("http://links.example.org"), true), (activity("https://xn--bcher-kva.example/notes/1"), true),
            (activity("https://links.example.org/missing"), false), (activity("https://other.example.org/notes/1"), false),
            (activity("https://links.example.org.other.example/notes/1"), false), (activity("https://links.example.org./notes/1"), false),
            (activity("https://%6cinks.example.org/notes/1"), false), (activity("https://links.example.org:444/notes/1"), false),
            (activity("https://user@links.example.org/notes/1"), false), (activity("https://links.example.org//notes/1"), false),
            (activity("https://links.example.org/notes/%2e%2e/1"), false), (activity("https://links.example.org/notes%2F1"), false),
            (activity("https://links.example.org/notes/1?tag=%0a"), false), (activity("https://links.example.org/notes/1", type: "local.handoff"), false), (activity(nil), false)]
        let cold = cases.map { MobileUniversalLink.open($0.0, allowedHosts: hosts, route: lookup) }
        precondition(cold == cases.map { $0.1 })
        precondition(lookups == ["/notes/1?tag=work%20now", "/", "/notes/1", "/missing"])
        lookups.removeAll()
        for (incoming, expected) in cases {
            precondition(MobileUniversalLink.open(incoming, allowedHosts: hosts, route: lookup) == expected)
        }
        precondition(lookups == ["/notes/1?tag=work%20now", "/", "/notes/1", "/missing"])
        precondition(!MobileUniversalLink.open(cases[0].0, allowedHosts: []) { _ in preconditionFailure("an opt-out build attempted to route a link") })
        precondition(MobileResponse.acceptsBackgroundDispatch(#"{"version":1,"announcement":"Added."}"#))
        precondition(!MobileResponse.acceptsBackgroundDispatch(#"{"version":1,"service":{"id":"s1"}}"#))
        precondition(!MobileResponse.acceptsBackgroundDispatch(#"{"version":1,"navigation":{"kind":"push","route":"/next"}}"#))
        precondition(!MobileResponse.acceptsBackgroundDispatch(#"{"version":1,"share":"hi"}"#))
        precondition(!MobileResponse.acceptsBackgroundDispatch(#"{"version":2}"#))
        precondition(!MobileResponse.acceptsBackgroundDispatch("not-json"))
    }
}
`

const calendarChecks = `
import Foundation
@main struct Checks {
 static func main() throws {
  let requests = try JSONDecoder().decode([MobileCalendarRequest].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
  for request in requests { try request.validate() }
  precondition(requests[2].effectiveLimit == 20)
  precondition(MobileCalendarResult(authorization: "full").wire["authorization"] as? String == "full")
  precondition(MobileCalendarResult(events: []).wire["events"] != nil)
  try requests[0].accept(MobileCalendarResult(authorization: "full"))
  try requests[1].accept(MobileCalendarResult(identifier: "event-1"))
  try requests[2].accept(MobileCalendarResult(events: []))
  try requests[3].accept(MobileCalendarResult())
  precondition(requests[3].event?.title == "Lunch" && requests[3].event?.location == "Office" && requests[3].event?.notes == "Bring lunch")
  precondition(requests[1].access(editorCanSaveWithoutPermission: true) == .writeOnly)
  precondition(requests[3].access(editorCanSaveWithoutPermission: true) == .none)
  precondition(requests[3].access(editorCanSaveWithoutPermission: false) == .full)
  precondition(requests[7].access(editorCanSaveWithoutPermission: true) == .full)
  for request in requests[4...6] { precondition(request.access(editorCanSaveWithoutPermission: true) == .full) }
  precondition(MobileCalendarRequest.operations(enabled: false).isEmpty)
  precondition(Set(MobileCalendarRequest.operations(enabled: true)) == Set(requests.map(\.operation)))
  let saved = MobileCalendarEditorAction.saved
  precondition(saved.status == "completed" && saved.calendar?.wire["editorOutcome"] as? String == "saved")
  precondition(saved.calendar?.wire["identifier"] == nil)
  try requests[3].accept(saved.calendar!)
  let cancelled = MobileCalendarEditorAction.cancelled
  precondition(cancelled.status == "cancelled" && cancelled.calendar == nil)
  let closed = MobileCalendarEditorAction.closed
  precondition(closed.status == "completed" && closed.calendar?.wire["editorOutcome"] as? String == "closed")
  let deleted = MobileCalendarEditorAction.deleted
  precondition(deleted.status == "completed" && deleted.calendar?.wire["editorOutcome"] as? String == "deleted")
  let work = MobileCalendarDestination(identifier: "work", title: "Work")
  try requests[4].accept(MobileCalendarResult(calendars: [work]))
  try requests[5].accept(MobileCalendarResult(identifier: "moved-event"))
  try requests[6].accept(MobileCalendarResult())
  do { try requests[4].accept(MobileCalendarResult(calendars: [work, work])); fatalError("Accepted duplicate destinations") } catch {}
  do { try requests[5].accept(MobileCalendarResult(editorOutcome: .saved)); fatalError("Accepted editor outcome for a direct update") } catch {}
  do { try requests[6].accept(MobileCalendarResult(identifier: "event-1")); fatalError("Accepted an identifier on delete") } catch {}
  let (start, end) = try requests[7].event!.allDayDates(in: TimeZone(identifier: "America/New_York")!)
  precondition(start == MobileCalendarEvent.date("2026-03-08T00:00:00-05:00"))
  precondition(end == MobileCalendarEvent.date("2026-03-09T00:00:00-04:00"))
  var nonMidnight = requests[7]
  nonMidnight.event?.start = "2026-03-08T01:00:00+14:00"
  do { try nonMidnight.validate(); fatalError("Accepted non-midnight all-day date") } catch {}
  do { try requests[3].accept(MobileCalendarResult(identifier: "event-1")); fatalError("Accepted editor identifier") } catch {}
  do { try requests[0].accept(MobileCalendarResult()); fatalError("Accepted missing authorization") } catch {}
  do { try requests[1].accept(MobileCalendarResult(identifier: "event-1", events: [])); fatalError("Accepted unrelated events") } catch {}
  for wire in [#"{"operation":"add"}"#, #"{"operation":"edit"}"#, #"{"operation":"read","from":"2026-01-01T00:00:00Z","to":"2026-01-01T00:00:00Z"}"#, #"{"operation":"status","limit":1}"#, #"{"operation":"unknown"}"#
  ] {
   let request = try JSONDecoder().decode(MobileCalendarRequest.self, from: Data(wire.utf8))
   do { try request.validate(); fatalError("Accepted invalid request") } catch {}
  }
  var bad = requests[1]
  bad.event?.title = String(repeating: "x", count: 201)
  do { try bad.validate(); fatalError("Accepted oversized title") } catch {}
 }
}
`

const locationChecks = `
import Foundation
struct LocationFixture: Decodable { let requests: [MobileServiceRequest]; let result: MobileLocationResult }
@main struct Checks {
    static func main() throws {
        let fixture = try JSONDecoder().decode(LocationFixture.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        for request in fixture.requests { try request.validate() }
        precondition(fixture.result.fixes?.first?.latitude == 37.3349)
        precondition(fixture.result.wire["servicesEnabled"] as? Bool == true)
        precondition(fixture.result.wire["precise"] as? Bool == false)
        let empty = MobileLocationResult(permission: "not_determined", servicesEnabled: false, precise: false)
        precondition(empty.wire["servicesEnabled"] as? Bool == false && empty.wire["precise"] as? Bool == false)
        precondition(empty.wire["fixes"] == nil)
        for invalid in [#"{"operation":"unknown"}"#, #"{"operation":"status","reason":"prompt"}"#, #"{"operation":"authorize","accuracy":"best"}"#,
            #"{"operation":"current","accuracy":"invalid"}"#, #"{"operation":"current","timeoutMillis":60001}"#, #"{"operation":"current","maxSamples":1}"#, #"{"operation":"current","distanceFilterMeters":1}"#,
            #"{"operation":"track","maxSamples":101,"durationMillis":1000}"#, #"{"operation":"track","maxSamples":5,"durationMillis":999}"#,
            #"{"operation":"track","maxSamples":5,"durationMillis":120001}"#, #"{"operation":"track","maxSamples":5,"durationMillis":1000,"timeoutMillis":1}"#
        ] {
            let request = try JSONDecoder().decode(MobileLocationRequest.self, from: Data(invalid.utf8))
            do { try request.validate(); fatalError("accepted invalid location request") } catch {}
        }
        for wire in [#"{"permission":"denied","precise":false}"#, #"{"permission":"denied","servicesEnabled":false}"#] {
            do { _ = try JSONDecoder().decode(MobileLocationResult.self, from: Data(wire.utf8)); fatalError("accepted missing required flag") } catch {}
        }
        for status in ["cancelled", "failed", "denied", "unsupported"] {
            let result = MobileServiceResult(status: status, permission: "denied", location: fixture.result)
            precondition(result.wire["location"] == nil && result.wire["permission"] as? String == "denied")
        }
        let result = MobileServiceResult(status: "completed", location: fixture.result)
        try JSONSerialization.data(withJSONObject: result.wire).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))
    }
}
`

const handoffChecks = `
@main
enum HandoffChecks {
    static func main() throws {
        struct Sample: Decodable { let request: MobileServiceRequest; let url: String }
        let samples = try JSONDecoder().decode([Sample].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        for sample in samples {
            let handoff = sample.request.handoff!
            if sample.url.isEmpty {
                do {
                    try sample.request.validate()
                    preconditionFailure("accepted \(handoff)")
                } catch MobileServiceFailure.invalid {}
                handoff.perform(open: { url, _ in preconditionFailure("opened \(url)") }, completion: { precondition($0.status == "failed") })
                continue
            }
            try sample.request.validate()
            for accepted in [false, true] {
                var finishOpen: ((Bool) -> Void)?
                var results: [String] = []
                handoff.perform(open: { url, callback in
                    precondition(url.absoluteString == sample.url, "\(url.absoluteString) is not \(sample.url)")
                    finishOpen = callback
                }, completion: { results.append($0.status) })
                precondition(results.isEmpty, "the handoff must wait for the system callback")
                finishOpen!(accepted)
                precondition(results == [accepted ? "completed" : "unsupported"])
            }
        }
        let request = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        try request.validate()
        let settings = request.appSettings!
        var invalid = request
        invalid.handoff = samples[0].request.handoff
        precondition((try? invalid.validate()) == nil)
        invalid = request
        invalid.appSettings = MobileAppSettingsRequest(operation: "status")
        precondition((try? invalid.validate()) == nil)
        var cancelled: [MobileServiceResult] = []
        settings.perform(canPresent: false, open: { _ in preconditionFailure("background handoff") }) { cancelled.append($0) }
        precondition(cancelled.count == 1 && cancelled[0].status == "cancelled" && cancelled[0].wire["appSettings"] == nil)
        for accepted in [false, true] {
            var callback: ((Bool) -> Void)?
            var responses: [MobileServiceResult] = []
            settings.perform(canPresent: true, open: { callback = $0 }) { responses.append($0) }
            precondition(responses.isEmpty)
            callback!(accepted)
            precondition(responses.count == 1)
            let result = responses[0]
            precondition(result.status == (accepted ? "completed" : "failed"))
            let payload = result.wire["appSettings"] as? [String: Bool]
            precondition(accepted ? payload == ["handedOff": true] : payload == nil)
            precondition(result.wire["permission"] == nil)
        }
        var legacy = MobileHelloNegotiation(capabilities: ["app-settings/v1": "available"], operations: ["app-settings/v1": ["open-app"]])
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["app-settings/v1"] == nil && legacy.operations.isEmpty)
        let commit = Data(#"{"id":"one","commit":true,"handoff":{"operation":"dial","number":"911"}}"#.utf8)
        do {
            try JSONDecoder().decode(MobileServiceRequest.self, from: commit).validate()
            preconditionFailure("a handoff saved an editor")
        } catch MobileServiceFailure.invalid {}
        precondition(MobileSystemHandoffRequest.operations { $0.scheme != "tel" } == ["mail", "sms"])
        precondition(MobileSystemHandoffRequest.operations { _ in false }.isEmpty)
    }
}
`

const browserUIChecks = `
import XCTest
final class BrowserUITests: XCTestCase {
    func testOpenAndDismissDocs() {
        continueAfterFailure = false
        let app = XCUIApplication(bundleIdentifier: "dev.gofastr.starter")
        app.launch()
        let about = app.buttons["About"]
        let more = app.buttons["native.action.more"]
        XCTAssertTrue(more.waitForExistence(timeout: 15))
        more.tap()
        XCTAssertTrue(about.waitForExistence(timeout: 10))
        about.tap()
        let docs = app.buttons["Open docs"]
        XCTAssertTrue(docs.waitForExistence(timeout: 10))
        docs.tap()
        XCTAssertTrue(app.otherElements["gofastr.browser"].waitForExistence(timeout: 15))
        let safari = XCTAttachment(screenshot: app.screenshot())
        safari.name = "In-app Safari"
        safari.lifetime = .keepAlways
        add(safari)
        let done = app.buttons["Done"]
        XCTAssertTrue(done.waitForExistence(timeout: 10))
        let hittable = expectation(for: NSPredicate(format: "isHittable == true"), evaluatedWith: done)
        wait(for: [hittable], timeout: 10)
        RunLoop.current.run(until: Date().addingTimeInterval(1))
        done.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        XCTAssertTrue(app.navigationBars["Browser completed"].waitForExistence(timeout: 15))
        XCTAssertFalse(app.otherElements["gofastr.browser"].exists)
        let completed = XCTAttachment(screenshot: app.screenshot())
        completed.name = "Browser completed"
        completed.lifetime = .keepAlways
        add(completed)
    }
}
`

const browserUIProject = `
// !$*UTF8*$!
{
 archiveVersion = 1; objectVersion = 56; classes = {};
 objects = {
  A00000000000000000000001 = {isa = PBXProject; buildConfigurationList = A00000000000000000000002; compatibilityVersion = "Xcode 14.0"; mainGroup = A00000000000000000000003; targets = (A00000000000000000000004,); };
  A00000000000000000000002 = {isa = XCConfigurationList; buildConfigurations = (A00000000000000000000005,); defaultConfigurationName = Debug; defaultConfigurationIsVisible = 0; };
  A00000000000000000000003 = {isa = PBXGroup; children = (A00000000000000000000006,A00000000000000000000007,); sourceTree = "<group>"; };
  A00000000000000000000004 = {isa = PBXNativeTarget; name = BrowserUI; productName = BrowserUI; productReference = A00000000000000000000007; productType = "com.apple.product-type.bundle.ui-testing"; buildConfigurationList = A00000000000000000000008; buildPhases = (A00000000000000000000009,); dependencies = (); buildRules = (); };
  A00000000000000000000005 = {isa = XCBuildConfiguration; name = Debug; buildSettings = {SDKROOT = iphonesimulator; IPHONEOS_DEPLOYMENT_TARGET = 16.0; }; };
  A00000000000000000000006 = {isa = PBXFileReference; path = BrowserUITests.swift; sourceTree = "<group>"; lastKnownFileType = sourcecode.swift; };
  A00000000000000000000007 = {isa = PBXFileReference; path = BrowserUI.xctest; sourceTree = BUILT_PRODUCTS_DIR; explicitFileType = wrapper.cfbundle; };
  A00000000000000000000008 = {isa = XCConfigurationList; buildConfigurations = (A00000000000000000000010,); defaultConfigurationName = Debug; defaultConfigurationIsVisible = 0; };
  A00000000000000000000009 = {isa = PBXSourcesBuildPhase; buildActionMask = 2147483647; files = (A00000000000000000000011,); runOnlyForDeploymentPostprocessing = 0; };
  A00000000000000000000010 = {isa = XCBuildConfiguration; name = Debug; buildSettings = {PRODUCT_BUNDLE_IDENTIFIER = dev.gofastr.browseruitests; PRODUCT_NAME = "$(TARGET_NAME)"; GENERATE_INFOPLIST_FILE = YES; SWIFT_VERSION = 5.0; TARGETED_DEVICE_FAMILY = "1,2"; }; };
  A00000000000000000000011 = {isa = PBXBuildFile; fileRef = A00000000000000000000006; };
 };
 rootObject = A00000000000000000000001;
}

`

const secureStorageChecks = `
import Foundation
struct Fixture: Decodable { let requests: [MobileSecureStorageRequest]; let result: MobileSecureStorageResult }
@main struct Checks {
  static func main() throws {
    let fixture = try JSONDecoder().decode(Fixture.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
    for request in fixture.requests { try request.validate() }
    precondition(fixture.result.found && fixture.result.value == Data([0, 1, 255]))
    precondition(fixture.result.wire["value"] as? String == "AAH/")
    precondition(MobileSecureStorageResult().wire["value"] == nil)
    let invalid = [#"{"operation":"put","key":"token","protection":"device"}"#, #"{"operation":"get","key":"token","protection":"biometric"}"#, #"{"operation":"get","key":"../token","protection":"device"}"#,
      #"{"operation":"get","key":"token","protection":"device","value":"AAH/"}"#, #"{"operation":"authenticate","protection":"device","reason":"Unlock"}"#, #"{"operation":"status","key":"token"}"#]
    for wire in invalid {
      let request = try JSONDecoder().decode(MobileSecureStorageRequest.self, from: Data(wire.utf8))
      do { try request.validate(); fatalError("Accepted invalid secure storage request") } catch {}
    }
    var oversized = fixture.requests[1]
    oversized.value = Data(repeating: 0, count: 16_385)
    do { try oversized.validate(); fatalError("Accepted oversized secret") } catch {}
    var control = fixture.requests[2]
    control.reason = "Read\nsecret"
    do { try control.validate(); fatalError("Accepted control in authentication reason") } catch {}
  }
}
`

const refreshSwiftChecks = `
import Foundation
@main enum RefreshChecks {
    static func main() throws {
        let data = try Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))
        let requests = try JSONDecoder().decode([MobileRefreshRequest].self, from: data)
        precondition(requests.count == 4)
        for request in requests { try request.validate() }
        for invalid in [#"{"operation":"schedule"}"#, #"{"operation":"schedule","intervalMinutes":14}"#, #"{"operation":"schedule","intervalMinutes":10081}"#,
                        #"{"operation":"cancel","intervalMinutes":15}"#, #"{"operation":"run"}"#] {
            let request = try JSONDecoder().decode(MobileRefreshRequest.self, from: Data(invalid.utf8))
            precondition((try? request.validate()) == nil, invalid)
        }
        let state = String(decoding: try JSONEncoder().encode(MobileRefreshState(scheduled: false)), as: UTF8.self)
        precondition(state == #"{"scheduled":false}"#, state)
        let defaults = UserDefaults(suiteName: "gofastr.refresh.checks")!
        defaults.removePersistentDomain(forName: "gofastr.refresh.checks")
        let preference = MobileRefreshPreference(defaults: defaults)
        precondition(preference.intervalMinutes == nil)
        preference.save(60)
        precondition(preference.intervalMinutes == 60)
        defaults.set(5, forKey: MobileRefreshPreference.key)
        precondition(preference.intervalMinutes == nil)
        preference.save(nil)
        precondition(defaults.object(forKey: MobileRefreshPreference.key) == nil)
        for valid in ["dev.gofastr.features.refresh", "a-b.c"] { precondition(MobileRefreshIdentifier.valid(valid), valid) }
        for invalid in ["", ".refresh", "refresh.", "a..b", "a b", "a/b", String(repeating: "a", count: 201)] { precondition(!MobileRefreshIdentifier.valid(invalid), invalid) }
    }
}
`

const mapsFoundationChecks = `
@main struct MapsChecks {
 static func main() throws {
 let value = try GofastrMapsPayload.decode(#"{"pins":[{"id":"a","title":"Place","subtitle":"Plain","latitude":90,"longitude":180}],"showsUserLocation":true}"#)
 precondition(value.pins?.first?.title == "Place" && value.showsUserLocation)
 for payload in ["", "{}", #"{"pins":[],"showsUserLocation":false}"#, #"{"region":{"latitude":91,"longitude":0,"latitudeDelta":1,"longitudeDelta":1},"showsUserLocation":false}"#] {
 do { _ = try GofastrMapsPayload.decode(payload); preconditionFailure("invalid payload accepted") } catch {}
 }
 }
}
`

const widgetSwiftChecks = `
import Foundation
@main enum WidgetChecks {
    static func main() throws {
        let data = try Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))
        let requests = try JSONDecoder().decode([MobileWidgetRequest].self, from: data)
        precondition(requests.count == 3)
        for request in requests { try request.validate() }
        precondition(requests[0].snapshot?.items?.first?.subtitle == "Milk\nBread")
        for route in ["https://evil.test", "//evil.test", "/notes/../private", "/%2e%2e/private", "/notes%2fprivate", "/notes%0aother", "/notes?q=%0d", "/notes%5cprivate", "/notes#secret", "/notes?bad=%", "/white space"] {
            precondition(!MobileWidgetSnapshot.localRoute(route), route)
        }
        for route in ["/", "/notes/1", "/notes?query=hello%20world"] { precondition(MobileWidgetSnapshot.localRoute(route), route) }
        let invalid = MobileWidgetSnapshot(title: "Notes", text: nil, route: "/notes", items: [MobileWidgetItem(id: "1", title: "One", subtitle: nil), MobileWidgetItem(id: "1", title: "Two", subtitle: nil)])
        do { try invalid.validate(); fatalError("accepted duplicate widget items") } catch MobileWidgetFailure.invalid { }
        let state = try JSONEncoder().encode(MobileWidgetState(published: false))
        precondition(String(data: state, encoding: .utf8) == "{\"published\":false}")
        precondition(requests[0].kind == "notes" && requests[0].snapshot?.actions?.first?.id == "new" && requests[0].snapshot?.accessory?.progress == 0.5)
        precondition(MobileWidgetRequest.filename(forKind: nil) == "gofastr-widget-v1.json")
        precondition(MobileWidgetRequest.filename(forKind: "summary") == "gofastr-widget-v1-summary.json")
        precondition(MobileWidgetRequest.filename(forKind: MobileWidgetRequest.defaultSlotEntityID) == "gofastr-widget-v1.json")
        let qa = MobileQuickActionsRequest(operation: "publish", items: [MobileQuickActionItem(id: "new", title: "New", icon: "add", route: "/notes/new")])
        try qa.validate()
        let sp = MobileSpotlightRequest(operation: "publish", domain: "notes", items: [MobileSpotlightItem(id: "n1", title: "Shopping", keywords: ["milk"], route: "/notes/1")])
        try sp.validate()
        let spDir = URL(fileURLWithPath: CommandLine.arguments[1]).deletingLastPathComponent().appendingPathComponent("spotlight", isDirectory: true)
        let store = MobileSpotlightStore(directory: spDir)
        let runSpot: (MobileSpotlightRequest, Error?, Error?, (() -> Void)?) -> [String: Any] = { req, delErr, idxErr, onIdx in
            var out: [String: Any]?
            store.perform(req, deleteDomain: { _, done in done(delErr) }, indexItems: { _, _, _, done in onIdx?(); done(idxErr) }, completion: { out = $0 })
            let end = Date().addingTimeInterval(5)
            while out == nil && Date() < end { RunLoop.main.run(mode: .default, before: Date(timeIntervalSinceNow: 0.01)) }
            precondition(out != nil)
            return out!
        }
        let okPub = runSpot(sp, nil, nil, nil)
        precondition(okPub["status"] as? String == "completed" && store.readItems(domain: "notes").map(\.id) == ["n1"])
        let sp2 = MobileSpotlightRequest(operation: "publish", domain: "notes", items: [MobileSpotlightItem(id: "n2", title: "Release", route: "/notes/2")])
        var indexedOnDeleteErr = false
        let delFail = runSpot(sp2, MobileSpotlightFailure.unavailable, nil, { indexedOnDeleteErr = true })
        precondition(delFail["status"] as? String == "failed" && !indexedOnDeleteErr && store.readItems(domain: "notes").map(\.id) == ["n1"])
        let clearFail = runSpot(MobileSpotlightRequest(operation: "clear", domain: "notes", items: nil), MobileSpotlightFailure.unavailable, nil, nil)
        precondition(clearFail["status"] as? String == "failed" && store.readItems(domain: "notes").map(\.id) == ["n1"])
        let idxFail = runSpot(sp2, nil, MobileSpotlightFailure.unavailable, nil)
        precondition(idxFail["status"] as? String == "failed" && store.readItems(domain: "notes").isEmpty)
        precondition(runSpot(sp2, nil, nil, nil)["status"] as? String == "completed")
        let clearOk = runSpot(MobileSpotlightRequest(operation: "clear", domain: "notes", items: nil), nil, nil, nil)
        precondition(clearOk["status"] as? String == "completed" && store.readItems(domain: "notes").isEmpty)
        precondition(MobileSpotlightStore.filename(forDomain: nil) == "gofastr-entities-v1.json")
        precondition(MobileSpotlightStore.filename(forDomain: "default") == "gofastr-entities-v1-default.json")
        precondition(MobileSpotlightStore.spotlightDomainIdentifier(forDomain: nil, bundleIdentifier: "dev.app") != MobileSpotlightStore.spotlightDomainIdentifier(forDomain: "default", bundleIdentifier: "dev.app"))
        let emptyDom = MobileSpotlightRequest(operation: "publish", domain: nil, items: [MobileSpotlightItem(id: "d1", title: "Default", route: "/empty")])
        let namedDef = MobileSpotlightRequest(operation: "publish", domain: "default", items: [MobileSpotlightItem(id: "d1", title: "Named", route: "/named")])
        precondition(runSpot(emptyDom, nil, nil, nil)["status"] as? String == "completed")
        precondition(runSpot(namedDef, nil, nil, nil)["status"] as? String == "completed")
        precondition(store.routeForIdentifier("|d1") == "/empty" && store.routeForIdentifier("default|d1") == "/named")
        precondition(runSpot(MobileSpotlightRequest(operation: "clear", domain: "default", items: nil), nil, nil, nil)["status"] as? String == "completed")
        precondition(store.readItems(domain: "default").isEmpty && store.routeForIdentifier("|d1") == "/empty")
    }
}
`

func TestKeepAwakeWiring(t *testing.T) {
	assertNativeOnlyDispatch(t, "keep-awake/v1", "if let keepAwake = request.keepAwake")
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"keep-awake/v1": keepAwakeOperations.isEmpty ? "unavailable" : "available"`,
			"|| request.keepAwake != nil",
			"MobileKeepAwakeEnvironment.supportsKeepAwake",
			"private func releasePresentingScreenOverrides()",
		},
		"GofastrNative.swift": {
			`operations["keep-awake/v1"] = ["set"]`,
			"UIApplication.shared.isIdleTimerDisabled",
			"host.keepAwake.releaseAll()",
			"func releaseScreenOverrides()",
			"override func present(_ viewControllerToPresent: UIViewController",
			"coordinator.isInteractive",
			"UIScene.willDeactivateNotification",
			"self.foreground.onModalPresentation",
			"var keepAwakeController: MobileKeepAwakeController { host.keepAwake }",
		},
		"GofastrForeground.swift": {
			"var onModalPresentation: ((UIViewController) -> Void)?",
			"releasesScreenOverrides: true",
		},
		"GofastrComponents.swift": {`"keep-awake/v1"`},
	}, "%s is missing keep-awake wiring")
}

//gofastr:ci-uikit
func TestKeepAwakeSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	enableReq := nativeui.ServiceRequest{ID: "display", KeepAwake: &keepawake.Request{Enabled: true}}
	disableReq := nativeui.ServiceRequest{ID: "display", KeepAwake: &keepawake.Request{Enabled: false}}
	runFoundationChecks(t, "keepawake-checks", "", keepAwakeSwiftChecks, "keep-awake checks do not compile", "keep-awake contract regression", nil,
		writeJSON(t, dir, "enable.json", enableReq), writeJSON(t, dir, "disable.json", disableReq))
}

const keepAwakeSwiftChecks = `
@main
enum KeepAwakeChecks {
    static func main() throws {
        let enableReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let disableReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        try enableReq.validate()
        try disableReq.validate()
        precondition(enableReq.keepAwake?.enabled == true)
        precondition(disableReq.keepAwake?.enabled == false)

        let missingEnabled = Data(#"{"id":"display","keepAwake":{}}"#.utf8)
        precondition((try? JSONDecoder().decode(MobileServiceRequest.self, from: missingEnabled)) == nil)

        var competing = enableReq
        competing.appSettings = MobileAppSettingsRequest(operation: "open-app")
        precondition((try? competing.validate()) == nil)

        precondition(MobileKeepAwakeController.advertisedOperations(supportsKeepAwake: true) == ["set"])
        precondition(MobileKeepAwakeController.advertisedOperations(supportsKeepAwake: false).isEmpty)

        var idleDisabled = false
        var writes: [Bool] = []
        let controller = MobileKeepAwakeController(
            readIdleTimerDisabled: { idleDisabled },
            writeIdleTimerDisabled: { value in idleDisabled = value; writes.append(value) }
        )

        let cancelled = controller.perform(enableReq.keepAwake!, owner: "screen-a", canApply: false)
        precondition(cancelled.status == "cancelled" && !idleDisabled && writes.isEmpty && !controller.hasActiveOwners)

        let catalyst = controller.perform(enableReq.keepAwake!, owner: "screen-a", canApply: true, supportsKeepAwake: false)
        precondition(catalyst.status == "unsupported" && !idleDisabled && writes.isEmpty && !controller.hasActiveOwners)

        let okEnableA = controller.perform(enableReq.keepAwake!, owner: "screen-a", canApply: true)
        precondition(okEnableA.status == "completed" && idleDisabled && writes == [true] && controller.activeOwnerCount == 1)

        let okEnableB = controller.perform(enableReq.keepAwake!, owner: "screen-b", canApply: true)
        precondition(okEnableB.status == "completed" && idleDisabled && writes == [true] && controller.activeOwnerCount == 2)

        controller.release(owner: "screen-a")
        precondition(idleDisabled && writes == [true] && controller.activeOwnerCount == 1 && controller.isActive(for: "screen-b"))

        let okDisableB = controller.perform(disableReq.keepAwake!, owner: "screen-b", canApply: true)
        precondition(okDisableB.status == "completed" && !idleDisabled && writes == [true, false] && !controller.hasActiveOwners)

        let noopDisable = controller.perform(disableReq.keepAwake!, owner: "screen-b", canApply: true)
        precondition(noopDisable.status == "completed" && !idleDisabled && writes == [true, false])

        // Preserve external host keep-awake state when it was already true.
        idleDisabled = true
        writes.removeAll()
        let underExternal = controller.perform(enableReq.keepAwake!, owner: "screen-c", canApply: true)
        precondition(underExternal.status == "completed" && idleDisabled && writes.isEmpty)
        controller.releaseAll()
        precondition(idleDisabled && writes.isEmpty && !controller.hasActiveOwners)

        // If external host already disabled idle timer, then releases it while our owner is active,
        // re-asserting keep-awake must reset baseline to false so releasing all owners does not leave the device permanently awake.
        idleDisabled = true
        writes.removeAll()
        _ = controller.perform(enableReq.keepAwake!, owner: "screen-ext-a", canApply: true)
        precondition(idleDisabled && writes.isEmpty)
        idleDisabled = false
        _ = controller.perform(enableReq.keepAwake!, owner: "screen-ext-b", canApply: true)
        precondition(idleDisabled && writes == [true])
        controller.releaseAll()
        precondition(!idleDisabled && !controller.hasActiveOwners && writes == [true, false])

        // Lifecycle suspend / stop releases all owners and restores baseline.
        idleDisabled = false
        writes.removeAll()
        _ = controller.perform(enableReq.keepAwake!, owner: "screen-d", canApply: true)
        _ = controller.perform(enableReq.keepAwake!, owner: "screen-e", canApply: true)
        precondition(idleDisabled && controller.activeOwnerCount == 2)
        controller.releaseAll()
        precondition(!idleDisabled && writes == [true, false] && !controller.hasActiveOwners)

        // Re-assert if another subsystem re-enabled idle timer while an owner still holds keep-awake.
        writes.removeAll()
        _ = controller.perform(enableReq.keepAwake!, owner: "screen-f", canApply: true)
        idleDisabled = false
        _ = controller.perform(enableReq.keepAwake!, owner: "screen-g", canApply: true)
        precondition(idleDisabled && writes == [true, true])
        controller.releaseAll()
        precondition(!idleDisabled && writes == [true, true, false])

        // Deallocating the controller while active restores the baseline idle timer state.
        var deinitIdle = false
        do {
            let scoped = MobileKeepAwakeController(
                readIdleTimerDisabled: { deinitIdle },
                writeIdleTimerDisabled: { deinitIdle = $0 }
            )
            _ = scoped.perform(enableReq.keepAwake!, owner: "scoped", canApply: true)
            precondition(deinitIdle)
        }
        precondition(!deinitIdle)

        var legacy = MobileHelloNegotiation(capabilities: ["keep-awake/v1": "available"], operations: ["keep-awake/v1": ["set"]])
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["keep-awake/v1"] == nil && legacy.operations.isEmpty)
        var oldGo = MobileHelloNegotiation(capabilities: ["keep-awake/v1": "available"], operations: ["keep-awake/v1": ["set"]])
        precondition(oldGo.downgradeForErrorMessage(#"nativeui: invalid capability "keep-awake/v1""#))
        precondition(oldGo.capabilities["keep-awake/v1"] == nil && oldGo.operations["keep-awake/v1"] == nil)
    }
}
`

func TestScreenOrientationWiring(t *testing.T) {
	assertNativeOnlyDispatch(t, "screen-orientation/v1", "if let orientation = request.orientation")
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"screen-orientation/v1": screenOrientationOperations.isEmpty ? "unavailable" : "available"`,
			"|| request.orientation != nil",
			"MobileScreenOrientationEnvironment.advertisedOperations",
		},
		"GofastrNative.swift": {
			`operations["screen-orientation/v1"] = ["portrait", "landscape", "reset"]`,
			"override var supportedInterfaceOrientations: UIInterfaceOrientationMask",
			"host.releaseAllOrientation(in: window)",
			"host.releaseOrientation(owner: keepAwakeOwner, in: viewIfLoaded?.window)",
			"host.orientation.isOwned(by: keepAwakeOwner)",
			"host.recheckOrientationFullScreen(in: window)",
			"var orientationController: MobileScreenOrientationController { host.orientation }",
		},
		"GofastrNavigation.swift": {
			"class MobileNavigationController: UINavigationController",
			"override var supportedInterfaceOrientations: UIInterfaceOrientationMask",
			"(selectedViewController as? UINavigationController)?.topViewController ?? selectedViewController",
		},
		"GofastrScreenOrientation.swift": {
			"UIWindowScene.GeometryPreferences.iOS",
			"requestGeometryUpdate",
			"setNeedsUpdateOfSupportedInterfaceOrientations",
			"UIRequiresFullScreen",
			"isFullScreenPresenter",
			"recheckFullScreenEligibility",
		},
		"GofastrComponents.swift": {`"screen-orientation/v1"`},
	}, "%s is missing screen-orientation wiring")
}

//gofastr:ci-uikit
func TestScreenOrientationSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	portraitReq := nativeui.ServiceRequest{ID: "orientation", Orientation: &orientation.Request{Operation: orientation.Portrait}}
	landscapeReq := nativeui.ServiceRequest{ID: "orientation", Orientation: &orientation.Request{Operation: orientation.Landscape}}
	resetReq := nativeui.ServiceRequest{ID: "orientation", Orientation: &orientation.Request{Operation: orientation.Reset}}
	runFoundationChecks(t, "orientation-checks", "", screenOrientationSwiftChecks, "screen-orientation checks do not compile", "screen-orientation contract regression", nil,
		writeJSON(t, dir, "portrait.json", portraitReq), writeJSON(t, dir, "landscape.json", landscapeReq), writeJSON(t, dir, "reset.json", resetReq))
}

const screenOrientationSwiftChecks = `
@main
enum ScreenOrientationChecks {
    static func main() throws {
        let portraitReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let landscapeReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        let resetReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[3])))
        try portraitReq.validate()
        try landscapeReq.validate()
        try resetReq.validate()

        let badOp = Data(#"{"id":"orientation","orientation":{"operation":"sensor"}}"#.utf8)
        precondition((try? JSONDecoder().decode(MobileServiceRequest.self, from: badOp).validate()) == nil)
        let commitReq = Data(#"{"id":"orientation","commit":true,"orientation":{"operation":"landscape"}}"#.utf8)
        precondition((try? JSONDecoder().decode(MobileServiceRequest.self, from: commitReq).validate()) == nil)

        precondition(MobileOrientationMask.supportsGeometryUpdate(isPad: false, isCatalyst: false, ios16OrNewer: true, requiresFullScreen: false))
        precondition(!MobileOrientationMask.supportsGeometryUpdate(isPad: false, isCatalyst: false, ios16OrNewer: false, requiresFullScreen: false))
        precondition(!MobileOrientationMask.supportsGeometryUpdate(isPad: false, isCatalyst: true, ios16OrNewer: true, requiresFullScreen: true))
        precondition(!MobileOrientationMask.supportsGeometryUpdate(isPad: true, isCatalyst: false, ios16OrNewer: true, requiresFullScreen: false))
        precondition(MobileOrientationMask.supportsGeometryUpdate(isPad: true, isCatalyst: false, ios16OrNewer: true, requiresFullScreen: true))

        precondition(MobileOrientationMask.declaredMask(infoDictionary: nil, isPad: false) == .allButUpsideDown)
        precondition(MobileOrientationMask.declaredMask(infoDictionary: nil, isPad: true) == .all)
        let upsideDownOnly = MobileOrientationMask.fromInfoPlistStrings(["UIInterfaceOrientationPortraitUpsideDown"])
        precondition(upsideDownOnly.resolvedTarget(for: "portrait") == .portraitUpsideDown)

        let iphoneInfo: [String: Any] = ["UISupportedInterfaceOrientations": ["UIInterfaceOrientationPortrait", "UIInterfaceOrientationLandscapeLeft", "UIInterfaceOrientationLandscapeRight"]]
        let iphoneDeclared = MobileOrientationMask.declaredMask(infoDictionary: iphoneInfo, isPad: false)
        precondition(iphoneDeclared == .allButUpsideDown)
        precondition(MobileOrientationMask.advertisedOperations(declared: iphoneDeclared, supportsGeometryUpdate: true) == ["portrait", "landscape", "reset"])
        precondition(MobileOrientationMask.advertisedOperations(declared: iphoneDeclared, supportsGeometryUpdate: false).isEmpty)

        let portraitOnlyInfo: [String: Any] = ["UISupportedInterfaceOrientations": ["UIInterfaceOrientationPortrait"]]
        let portraitOnly = MobileOrientationMask.declaredMask(infoDictionary: portraitOnlyInfo, isPad: false)
        precondition(MobileOrientationMask.advertisedOperations(declared: portraitOnly, supportsGeometryUpdate: true) == ["portrait", "reset"])

        let ipadInfo: [String: Any] = [
            "UISupportedInterfaceOrientations": ["UIInterfaceOrientationPortrait"],
            "UISupportedInterfaceOrientations~ipad": ["UIInterfaceOrientationPortrait", "UIInterfaceOrientationPortraitUpsideDown", "UIInterfaceOrientationLandscapeLeft", "UIInterfaceOrientationLandscapeRight"]
        ]
        precondition(MobileOrientationMask.declaredMask(infoDictionary: ipadInfo, isPad: true) == .all)

        let controller = MobileScreenOrientationController()
        var appliedMasks: [MobileOrientationMask] = []
        var asyncReject: (() -> Void)?
        var rollbackRefreshes = 0

        let bgResult = controller.perform(landscapeReq.orientation!, owner: "s1", canApply: false, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { mask, _ in appliedMasks.append(mask) })
        precondition(bgResult.status == "cancelled" && appliedMasks.isEmpty && !controller.hasOverride)

        let catalystResult = controller.perform(landscapeReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: false, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { mask, _ in appliedMasks.append(mask) })
        precondition(catalystResult.status == "unsupported" && appliedMasks.isEmpty)

        let splitViewResult = controller.perform(landscapeReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: false, declared: .all, applyMask: { mask, _ in appliedMasks.append(mask) })
        precondition(splitViewResult.status == "unsupported" && appliedMasks.isEmpty)

        let undeclaredLandscape = controller.perform(landscapeReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: portraitOnly, applyMask: { mask, _ in appliedMasks.append(mask) })
        precondition(undeclaredLandscape.status == "unsupported" && appliedMasks.isEmpty)

        let okLandscape = controller.perform(landscapeReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { mask, reject in
            appliedMasks.append(mask)
            asyncReject = reject
        }, refreshAfterRollback: { rollbackRefreshes += 1 })
        precondition(okLandscape.status == "completed" && appliedMasks == [.landscape] && controller.effectiveMask(declared: iphoneDeclared) == .landscape)

        // Asynchronous OS rejection rolls back the rejected override.
        asyncReject?()
        precondition(!controller.hasOverride && controller.effectiveMask(declared: iphoneDeclared) == iphoneDeclared && rollbackRefreshes == 1)

        // Synchronous rejection reports unsupported and rolls back.
        let syncReject = controller.perform(portraitReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { _, reject in reject() }, refreshAfterRollback: { rollbackRefreshes += 1 })
        precondition(syncReject.status == "unsupported" && !controller.hasOverride && rollbackRefreshes == 2)

        // Overlapping requests that both reject (in order or out of order) must never leave a rejected override active.
        var rejectFirst: (() -> Void)?
        var rejectSecond: (() -> Void)?
        _ = controller.perform(portraitReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { _, reject in rejectFirst = reject }, refreshAfterRollback: { rollbackRefreshes += 1 })
        _ = controller.perform(landscapeReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { _, reject in rejectSecond = reject }, refreshAfterRollback: { rollbackRefreshes += 1 })
        rejectFirst?()
        precondition(controller.hasOverride && controller.effectiveMask(declared: iphoneDeclared) == .landscape)
        rejectSecond?()
        precondition(!controller.hasOverride && controller.effectiveMask(declared: iphoneDeclared) == iphoneDeclared)

        rejectFirst = nil
        rejectSecond = nil
        _ = controller.perform(portraitReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { _, reject in rejectFirst = reject }, refreshAfterRollback: { rollbackRefreshes += 1 })
        _ = controller.perform(landscapeReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { _, reject in rejectSecond = reject }, refreshAfterRollback: { rollbackRefreshes += 1 })
        rejectSecond?()
        precondition(controller.hasOverride && controller.effectiveMask(declared: iphoneDeclared) == .portrait)
        rejectFirst?()
        precondition(!controller.hasOverride && controller.effectiveMask(declared: iphoneDeclared) == iphoneDeclared)

        // Releasing an earlier owner prevents a later owner's rejection from restoring the released owner's mask.
        rejectSecond = nil
        _ = controller.perform(portraitReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { _, _ in })
        _ = controller.perform(landscapeReq.orientation!, owner: "s2", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { _, reject in rejectSecond = reject }, refreshAfterRollback: { rollbackRefreshes += 1 })
        controller.release(owner: "s1", declared: iphoneDeclared, applyMask: { _, _ in })
        precondition(controller.isOwned(by: "s2") && controller.effectiveMask(declared: iphoneDeclared) == .landscape)
        rejectSecond?()
        precondition(!controller.hasOverride && controller.effectiveMask(declared: iphoneDeclared) == iphoneDeclared)

        // Resizing out of fullscreen restores declared mask; staying fullscreen retains override.
        appliedMasks.removeAll()
        _ = controller.perform(landscapeReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { mask, _ in appliedMasks.append(mask) })
        controller.recheckFullScreenEligibility(isFullScreenScene: true, declared: iphoneDeclared, applyMask: { mask, _ in appliedMasks.append(mask) })
        precondition(controller.hasOverride && appliedMasks == [.landscape])
        controller.recheckFullScreenEligibility(isFullScreenScene: false, declared: iphoneDeclared, applyMask: { mask, _ in appliedMasks.append(mask) })
        precondition(!controller.hasOverride && appliedMasks == [.landscape, iphoneDeclared])

        // Release on screen departure and reset restore declared mask.
        appliedMasks.removeAll()
        let okPortrait = controller.perform(portraitReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { mask, _ in appliedMasks.append(mask) })
        precondition(okPortrait.status == "completed" && appliedMasks == [.portrait] && controller.isOwned(by: "s1"))
        controller.release(owner: "other", declared: iphoneDeclared, applyMask: { mask, _ in appliedMasks.append(mask) })
        precondition(controller.hasOverride && appliedMasks == [.portrait])
        controller.release(owner: "s1", declared: iphoneDeclared, applyMask: { mask, _ in appliedMasks.append(mask) })
        precondition(!controller.hasOverride && appliedMasks == [.portrait, iphoneDeclared])

        let okResetNoop = controller.perform(resetReq.orientation!, owner: "s1", canApply: true, supportsGeometryUpdate: true, isFullScreenScene: true, declared: iphoneDeclared, applyMask: { mask, _ in appliedMasks.append(mask) })
        precondition(okResetNoop.status == "completed" && appliedMasks == [.portrait, iphoneDeclared])

        var legacy = MobileHelloNegotiation(capabilities: ["screen-orientation/v1": "available"], operations: ["screen-orientation/v1": ["portrait", "landscape", "reset"]])
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["screen-orientation/v1"] == nil && legacy.operations.isEmpty)
        var oldGo = MobileHelloNegotiation(capabilities: ["screen-orientation/v1": "available"], operations: ["screen-orientation/v1": ["portrait", "landscape", "reset"]])
        precondition(oldGo.downgradeForErrorMessage(#"nativeui: invalid capability "screen-orientation/v1""#))
        precondition(oldGo.capabilities["screen-orientation/v1"] == nil && oldGo.operations["screen-orientation/v1"] == nil)
    }
}
`

func TestStatusBarWiring(t *testing.T) {
	assertNativeOnlyDispatch(t, "status-bar/v1", "if let statusBar = request.statusBar")
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"status-bar/v1": statusBarOperations.isEmpty ? "unavailable" : "available"`,
			"|| request.statusBar != nil",
			"MobileStatusBarEnvironment.advertisedOperations",
		},
		"GofastrNative.swift": {
			`operations["status-bar/v1"] = ["light-icons", "dark-icons", "reset"]`,
			"override var preferredStatusBarStyle: UIStatusBarStyle",
			"host.releaseAllStatusBar(in: window)",
			"host.releaseStatusBar(owner: keepAwakeOwner, from: self, in: viewIfLoaded?.window)",
			"var statusBarController: MobileStatusBarController { host.statusBar }",
		},
		"GofastrNavigation.swift": {
			"override var childForStatusBarStyle: UIViewController? { topViewController }",
			"(selectedViewController as? UINavigationController)?.topViewController ?? selectedViewController",
		},
		"GofastrStatusBar.swift": {
			"UIViewControllerBasedStatusBarAppearance",
			"setNeedsStatusBarAppearanceUpdate",
			"modalPresentationCapturesStatusBarAppearance",
		},
		"GofastrComponents.swift": {`"status-bar/v1"`},
	}, "%s is missing status-bar wiring")
}

//gofastr:ci-uikit
func TestStatusBarSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	lightReq := nativeui.ServiceRequest{ID: "appearance", StatusBar: &statusbar.Request{Operation: statusbar.LightIcons}}
	darkReq := nativeui.ServiceRequest{ID: "appearance", StatusBar: &statusbar.Request{Operation: statusbar.DarkIcons}}
	resetReq := nativeui.ServiceRequest{ID: "appearance", StatusBar: &statusbar.Request{Operation: statusbar.Reset}}
	runFoundationChecks(t, "statusbar-checks", "", statusBarSwiftChecks, "status-bar checks do not compile", "status-bar contract regression", nil,
		writeJSON(t, dir, "light.json", lightReq), writeJSON(t, dir, "dark.json", darkReq), writeJSON(t, dir, "reset.json", resetReq))
}

const statusBarSwiftChecks = `
@main
enum StatusBarChecks {
    static func main() throws {
        let lightReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let darkReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        let resetReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[3])))
        try lightReq.validate()
        try darkReq.validate()
        try resetReq.validate()

        let badHide = Data(#"{"id":"appearance","statusBar":{"operation":"hide"}}"#.utf8)
        precondition((try? JSONDecoder().decode(MobileServiceRequest.self, from: badHide).validate()) == nil)
        let commitReq = Data(#"{"id":"appearance","commit":true,"statusBar":{"operation":"dark-icons"}}"#.utf8)
        precondition((try? JSONDecoder().decode(MobileServiceRequest.self, from: commitReq).validate()) == nil)

        precondition(MobileStatusBarController.isViewControllerBased(infoDictionary: nil))
        precondition(MobileStatusBarController.isViewControllerBased(infoDictionary: ["UIViewControllerBasedStatusBarAppearance": true]))
        precondition(!MobileStatusBarController.isViewControllerBased(infoDictionary: ["UIViewControllerBasedStatusBarAppearance": false]))
        precondition(MobileStatusBarController.advertisedOperations(viewControllerBased: true, supportsStatusBar: true) == ["light-icons", "dark-icons", "reset"])
        precondition(MobileStatusBarController.advertisedOperations(viewControllerBased: false, supportsStatusBar: true).isEmpty)
        precondition(MobileStatusBarController.advertisedOperations(viewControllerBased: true, supportsStatusBar: false).isEmpty)

        let controller = MobileStatusBarController()
        var refreshes = 0

        let cancelled = controller.perform(lightReq.statusBar!, owner: "s1", canApply: false, viewControllerBased: true, supportsStatusBar: true, controlsStatusBarAppearance: true, applyAppearance: { refreshes += 1 })
        precondition(cancelled.status == "cancelled" && !controller.hasOverride && refreshes == 0)

        let noVCBased = controller.perform(lightReq.statusBar!, owner: "s1", canApply: true, viewControllerBased: false, supportsStatusBar: true, controlsStatusBarAppearance: true, applyAppearance: { refreshes += 1 })
        precondition(noVCBased.status == "unsupported" && refreshes == 0)

        let cardSheet = controller.perform(lightReq.statusBar!, owner: "sheet", canApply: true, viewControllerBased: true, supportsStatusBar: true, controlsStatusBarAppearance: false, applyAppearance: { refreshes += 1 })
        precondition(cardSheet.status == "unsupported" && refreshes == 0)
        let cardSheetDark = controller.perform(darkReq.statusBar!, owner: "sheet", canApply: true, viewControllerBased: true, supportsStatusBar: true, controlsStatusBarAppearance: false, applyAppearance: { refreshes += 1 })
        precondition(cardSheetDark.status == "unsupported" && refreshes == 0)
        let cardSheetReset = controller.perform(resetReq.statusBar!, owner: "sheet", canApply: true, viewControllerBased: true, supportsStatusBar: true, controlsStatusBarAppearance: false, applyAppearance: { refreshes += 1 })
        precondition(cardSheetReset.status == "completed" && refreshes == 0)

        // Reset when idle completes without redundant appearance refresh.
        let idleReset = controller.perform(resetReq.statusBar!, owner: "s1", canApply: true, viewControllerBased: true, supportsStatusBar: true, controlsStatusBarAppearance: true, applyAppearance: { refreshes += 1 })
        precondition(idleReset.status == "completed" && !controller.hasOverride && refreshes == 0)

        let okLight = controller.perform(lightReq.statusBar!, owner: "s1", canApply: true, viewControllerBased: true, supportsStatusBar: true, controlsStatusBarAppearance: true, applyAppearance: { refreshes += 1 })
        precondition(okLight.status == "completed" && controller.effectiveStyle(for: "s1") == .lightIcons && controller.effectiveStyle(for: "s2") == .defaultTheme && refreshes == 1)

        let okDark = controller.perform(darkReq.statusBar!, owner: "s1", canApply: true, viewControllerBased: true, supportsStatusBar: true, controlsStatusBarAppearance: true, applyAppearance: { refreshes += 1 })
        precondition(okDark.status == "completed" && controller.effectiveStyle(for: "s1") == .darkIcons && refreshes == 2)

        controller.release(owner: "s2", applyAppearance: { refreshes += 1 })
        precondition(controller.effectiveStyle(for: "s1") == .darkIcons && refreshes == 2)

        controller.release(owner: "s1", applyAppearance: { refreshes += 1 })
        precondition(!controller.hasOverride && controller.effectiveStyle(for: "s1") == .defaultTheme && refreshes == 3)

        _ = controller.perform(lightReq.statusBar!, owner: "s1", canApply: true, viewControllerBased: true, supportsStatusBar: true, controlsStatusBarAppearance: true, applyAppearance: { refreshes += 1 })
        let okReset = controller.perform(resetReq.statusBar!, owner: "s1", canApply: true, viewControllerBased: true, supportsStatusBar: true, controlsStatusBarAppearance: true, applyAppearance: { refreshes += 1 })
        precondition(okReset.status == "completed" && !controller.hasOverride && refreshes == 5)

        _ = controller.perform(darkReq.statusBar!, owner: "s1", canApply: true, viewControllerBased: true, supportsStatusBar: true, controlsStatusBarAppearance: true, applyAppearance: { refreshes += 1 })
        controller.releaseAll(applyAppearance: { refreshes += 1 })
        precondition(!controller.hasOverride && refreshes == 7)

        var legacy = MobileHelloNegotiation(capabilities: ["status-bar/v1": "available"], operations: ["status-bar/v1": ["light-icons", "dark-icons", "reset"]])
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["status-bar/v1"] == nil && legacy.operations.isEmpty)
        var oldGo = MobileHelloNegotiation(capabilities: ["status-bar/v1": "available"], operations: ["status-bar/v1": ["light-icons", "dark-icons", "reset"]])
        precondition(oldGo.downgradeForErrorMessage(#"nativeui: invalid capability "status-bar/v1""#))
        precondition(oldGo.capabilities["status-bar/v1"] == nil && oldGo.operations["status-bar/v1"] == nil)
    }
}
`

func TestWindowBrightnessWiring(t *testing.T) {
	assertNativeOnlyDispatch(t, "window-brightness/v1", "if let brightness = request.brightness")
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"window-brightness/v1": windowBrightnessOperations.isEmpty ? "unavailable" : "available"`,
			"|| request.brightness != nil",
			"MobileWindowBrightnessEnvironment.advertisedOperations",
			"private func releasePresentingScreenOverrides()",
		},
		"GofastrNative.swift": {
			`operations["window-brightness/v1"] = ["set", "reset"]`,
			"UIScreen.brightnessDidChangeNotification",
			"host.releaseAllBrightness(in: window)",
			"host.releaseBrightness(owner: keepAwakeOwner, in: viewIfLoaded?.window)",
			"host.brightness.isOwned(by: keepAwakeOwner)",
			"host.recheckBrightnessFullScreen(in: window)",
			"var brightnessController: MobileWindowBrightnessController { host.brightness }",
		},
		"GofastrWindowBrightness.swift": {
			"window?.windowScene?.screen",
			"externalBrightnessChanged",
			"isFullScreenScene",
			"recheckFullScreenEligibility",
			".windowApplication",
		},
		"GofastrComponents.swift": {`"window-brightness/v1"`},
	}, "%s is missing window-brightness wiring")
}

//gofastr:ci-uikit
func TestWindowBrightnessSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	setReq := nativeui.ServiceRequest{ID: "brightness", Brightness: &brightness.Request{Operation: brightness.Set, Percent: new(40)}}
	resetReq := nativeui.ServiceRequest{ID: "brightness", Brightness: &brightness.Request{Operation: brightness.Reset}}
	runFoundationChecks(t, "brightness-checks", "", windowBrightnessSwiftChecks, "window-brightness checks do not compile", "window-brightness contract regression", nil,
		writeJSON(t, dir, "set.json", setReq), writeJSON(t, dir, "reset.json", resetReq))
}

const windowBrightnessSwiftChecks = `
@main
enum WindowBrightnessChecks {
    static func main() throws {
        let setReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let resetReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        try setReq.validate()
        try resetReq.validate()

        for bad in [
            #"{"id":"brightness","brightness":{"operation":"set"}}"#,
            #"{"id":"brightness","brightness":{"operation":"set","percent":-1}}"#,
            #"{"id":"brightness","brightness":{"operation":"set","percent":101}}"#,
            #"{"id":"brightness","brightness":{"operation":"reset","percent":40}}"#,
            #"{"id":"brightness","brightness":{"operation":"auto"}}"#,
            #"{"id":"brightness","commit":true,"brightness":{"operation":"set","percent":40}}"#
        ] {
            precondition((try? JSONDecoder().decode(MobileServiceRequest.self, from: Data(bad.utf8)).validate()) == nil, "expected rejection for \(bad)")
        }

        precondition(MobileWindowBrightnessController.advertisedOperations(supportsDisplayBrightness: true) == ["set", "reset"])
        precondition(MobileWindowBrightnessController.advertisedOperations(supportsDisplayBrightness: false).isEmpty)

        let controller = MobileWindowBrightnessController()
        var hardwareBrightness = 0.72
        var writes: [Double] = []
        let read: () -> Double = { hardwareBrightness }
        let write: (Double) -> Void = { value in
            // Simulate minor OS display quantization within comparisonTolerance.
            let quantized = (value * 1000.0).rounded() / 1000.0
            hardwareBrightness = quantized
            writes.append(quantized)
        }

        let cancelled = controller.perform(setReq.brightness!, owner: "s1", canApply: false, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        precondition(cancelled.status == "cancelled" && writes.isEmpty && !controller.hasActiveOverride)

        let catalyst = controller.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: false, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        precondition(catalyst.status == "unsupported" && writes.isEmpty)

        let noScreen = controller.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, hasScreen: false, readBrightness: read, writeBrightness: write)
        precondition(noScreen.status == "unsupported" && writes.isEmpty)

        let splitView = controller.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: false, readBrightness: read, writeBrightness: write)
        precondition(splitView.status == "unsupported" && writes.isEmpty)

        // Set and repeated set preserve the original user baseline (0.72).
        let okSet1 = controller.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        precondition(okSet1.status == "completed" && controller.isOwned(by: "s1") && hardwareBrightness == 0.4 && writes == [0.4])

        // Re-entrant brightness notification from our own write must not drop ownership.
        controller.externalBrightnessChanged(current: 0.401)
        precondition(controller.isOwned(by: "s1"))

        // Async commit lag: read returns previous value immediately, then notification delivers target -> keeps ownership and restores baseline.
        let laggedController = MobileWindowBrightnessController()
        var laggedHardware = 0.70
        let laggedOK = laggedController.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: { laggedHardware }, writeBrightness: { _ in })
        precondition(laggedOK.status == "completed" && laggedController.isOwned(by: "s1"))
        laggedHardware = 0.40
        laggedController.externalBrightnessChanged(current: 0.40)
        precondition(laggedController.isOwned(by: "s1"))
        laggedController.release(owner: "s1", readBrightness: { laggedHardware }, writeBrightness: { laggedHardware = $0 })
        precondition(!laggedController.hasActiveOverride && laggedHardware == 0.70)

        let set80 = MobileWindowBrightnessRequest(operation: "set", percent: 80)
        let okSet2 = controller.perform(set80, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        precondition(okSet2.status == "completed" && controller.isOwned(by: "s1") && hardwareBrightness == 0.8 && writes == [0.4, 0.8])

        // Non-owner release does nothing; owner release restores the original 0.72 baseline.
        controller.release(owner: "other", readBrightness: read, writeBrightness: write)
        precondition(controller.isOwned(by: "s1") && hardwareBrightness == 0.8)
        controller.release(owner: "s1", readBrightness: read, writeBrightness: write)
        precondition(!controller.hasActiveOverride && hardwareBrightness == 0.72 && writes == [0.4, 0.8, 0.72])

        // Resizing out of fullscreen restores unmodified baseline; staying fullscreen keeps override; user edits before resize are preserved.
        writes.removeAll()
        hardwareBrightness = 0.68
        _ = controller.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        controller.recheckFullScreenEligibility(isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        precondition(controller.hasActiveOverride && hardwareBrightness == 0.4 && writes == [0.4])
        controller.recheckFullScreenEligibility(isFullScreenScene: false, readBrightness: read, writeBrightness: write)
        precondition(!controller.hasActiveOverride && hardwareBrightness == 0.68 && writes == [0.4, 0.68])

        writes.removeAll()
        _ = controller.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        hardwareBrightness = 0.85
        controller.recheckFullScreenEligibility(isFullScreenScene: false, readBrightness: read, writeBrightness: write)
        precondition(!controller.hasActiveOverride && hardwareBrightness == 0.85 && writes == [0.4])

        // User changes brightness via Control Center -> notification yields ownership; reset/release must NOT overwrite user preference.
        writes.removeAll()
        _ = controller.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        precondition(hardwareBrightness == 0.4 && controller.hasActiveOverride)
        hardwareBrightness = 0.91
        controller.externalBrightnessChanged(current: 0.91)
        precondition(!controller.hasActiveOverride)
        let resetAfterUser = controller.perform(resetReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        precondition(resetAfterUser.status == "completed" && hardwareBrightness == 0.91 && writes == [0.4])
        controller.release(owner: "s1", readBrightness: read, writeBrightness: write)
        precondition(hardwareBrightness == 0.91 && writes == [0.4])

        // Cumulative sub-tolerance external steps must still yield ownership against the fixed override reference.
        writes.removeAll()
        hardwareBrightness = 0.72
        _ = controller.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        for step in 1...100 {
            hardwareBrightness = 0.4 + Double(step) * 0.004
            controller.externalBrightnessChanged(current: hardwareBrightness)
        }
        precondition(!controller.hasActiveOverride && abs(hardwareBrightness - 0.8) < 0.0001)
        controller.release(owner: "s1", readBrightness: read, writeBrightness: write)
        precondition(abs(hardwareBrightness - 0.8) < 0.0001 && writes == [0.4])

        // Even if OS skipped the notification, drift beyond tolerance on releaseAll must not overwrite user brightness.
        writes.removeAll()
        _ = controller.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        hardwareBrightness = 0.25
        controller.releaseAll(readBrightness: read, writeBrightness: write)
        precondition(!controller.hasActiveOverride && hardwareBrightness == 0.25 && writes == [0.4])

        // Normal reset restores baseline when user did not modify brightness.
        writes.removeAll()
        hardwareBrightness = 0.65
        _ = controller.perform(setReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        let okReset = controller.perform(resetReq.brightness!, owner: "s1", canApply: true, supportsDisplayBrightness: true, isFullScreenScene: true, readBrightness: read, writeBrightness: write)
        precondition(okReset.status == "completed" && !controller.hasActiveOverride && hardwareBrightness == 0.65 && writes == [0.4, 0.65])

        var legacy = MobileHelloNegotiation(capabilities: ["window-brightness/v1": "available"], operations: ["window-brightness/v1": ["set", "reset"]])
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["window-brightness/v1"] == nil && legacy.operations.isEmpty)
        var oldGo = MobileHelloNegotiation(capabilities: ["window-brightness/v1": "available"], operations: ["window-brightness/v1": ["set", "reset"]])
        precondition(oldGo.downgradeForErrorMessage(#"nativeui: invalid capability "window-brightness/v1""#))
        precondition(oldGo.capabilities["window-brightness/v1"] == nil && oldGo.operations["window-brightness/v1"] == nil)
    }
}
`

func TestBackgroundJobsWiring(t *testing.T) {
	assertNativeOnlyDispatch(t, "background-jobs/v1", "if let backgroundJob = request.backgroundJob")
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"background-jobs/v1": GofastrNamedBackgroundJobs.enabled ? "available" : "unavailable"`,
			"|| request.backgroundJob != nil",
			"GofastrNamedBackgroundJobs.perform(backgroundJob)",
		},
		"GofastrBackgroundTasks.swift": {
			"public enum GofastrNamedBackgroundJobs",
			"BGAppRefreshTaskRequest",
			"BGProcessingTaskRequest",
			"requiresNetworkConnectivity",
			"requiresExternalPower",
			"earliestBeginDate",
			"GofastrBackgroundRefresh.identifier",
			"targetEnvironment(macCatalyst)",
			"BGTaskScheduler.Error.unavailable",
			"BGTaskScheduler.Error.notPermitted",
			"BGTaskScheduler.Error.tooManyPendingTaskRequests",
			"ready: { work in DispatchQueue.main.async { ready(work) } }",
		},
		"GofastrBackgroundJobs.swift": {
			"public struct GofastrBackgroundJobWork",
			"MobileBackgroundJobConfiguration",
			"MobileBackgroundJobPlan",
			"MobileBackgroundJobStore",
			"MobileBackgroundJobCoordinator",
			"isExcludedFromBackup",
			".completeFileProtectionUntilFirstUserAuthentication",
		},
		"GofastrComponents.swift": {`"background-jobs/v1"`},
	}, "%s is missing background-jobs wiring")
}

//gofastr:ci-uikit
func TestBackgroundJobsSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	oneShotReq := nativeui.ServiceRequest{ID: "jobs-oneshot", BackgroundJob: &jobs.Request{Operation: jobs.Schedule, Name: "sync", Spec: &jobs.Spec{Kind: jobs.OneShot}}}
	procReq := nativeui.ServiceRequest{ID: "jobs-proc", BackgroundJob: &jobs.Request{Operation: jobs.Schedule, Name: "sync", Spec: &jobs.Spec{Kind: jobs.OneShot, DelayMinutes: 30, Network: jobs.NetworkConnected, RequiresCharging: true}}}
	periodicReq := nativeui.ServiceRequest{ID: "jobs-periodic", BackgroundJob: &jobs.Request{Operation: jobs.Schedule, Name: "sync", Spec: &jobs.Spec{Kind: jobs.Periodic, IntervalMinutes: 60}}}
	unmeteredReq := nativeui.ServiceRequest{ID: "jobs-unmetered", BackgroundJob: &jobs.Request{Operation: jobs.Schedule, Name: "sync", Spec: &jobs.Spec{Kind: jobs.OneShot, Network: jobs.NetworkUnmetered}}}
	statusReq := nativeui.ServiceRequest{ID: "jobs-status", BackgroundJob: &jobs.Request{Operation: jobs.Status, Name: "sync"}}
	cancelReq := nativeui.ServiceRequest{ID: "jobs-cancel", BackgroundJob: &jobs.Request{Operation: jobs.Cancel, Name: "sync"}}
	outPath := filepath.Join(dir, "swift-results.json")

	runFoundationChecks(t, "jobs-checks", "", backgroundJobsSwiftChecks, "background-jobs checks do not compile", "background-jobs contract regression", nil,
		writeJSON(t, dir, "oneshot.json", oneShotReq),
		writeJSON(t, dir, "proc.json", procReq),
		writeJSON(t, dir, "periodic.json", periodicReq),
		writeJSON(t, dir, "unmetered.json", unmeteredReq),
		writeJSON(t, dir, "status.json", statusReq),
		writeJSON(t, dir, "cancel.json", cancelReq),
		outPath,
	)

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read swift results: %v", err)
	}
	var results struct {
		Schedule nativeui.ServiceResult `json:"schedule"`
		Status   nativeui.ServiceResult `json:"status"`
		Cancel   nativeui.ServiceResult `json:"cancel"`
	}
	if err := json.Unmarshal(raw, &results); err != nil {
		t.Fatalf("decode swift results: %v\n%s", err, raw)
	}
	for _, tc := range []struct {
		name string
		req  *jobs.Request
		res  nativeui.ServiceResult
	}{
		{"schedule", procReq.BackgroundJob, results.Schedule},
		{"status", statusReq.BackgroundJob, results.Status},
		{"cancel", cancelReq.BackgroundJob, results.Cancel},
	} {
		if tc.res.Status != nativeui.EffectCompleted || tc.res.BackgroundJob == nil {
			t.Fatalf("%s returned unexpected result: %+v", tc.name, tc.res)
		}
		if err := tc.req.Accept(*tc.res.BackgroundJob); err != nil {
			t.Fatalf("%s rejected by Go jobs.Request.Accept: %v (state=%+v)", tc.name, err, tc.res.BackgroundJob)
		}
		if tc.res.BackgroundJob.Persisted {
			t.Fatalf("%s must report Persisted=false on iOS: %+v", tc.name, tc.res.BackgroundJob)
		}
	}
	if results.Status.BackgroundJob.Phase != jobs.PhaseSucceeded || results.Status.BackgroundJob.AttemptCount != 1 || results.Status.BackgroundJob.Progress == nil || results.Status.BackgroundJob.Progress.Completed != 5 || results.Status.BackgroundJob.Progress.Total != 5 {
		t.Fatalf("unexpected succeeded status state: %+v", results.Status.BackgroundJob)
	}
}

const backgroundJobsSwiftChecks = `
@main
enum BackgroundJobsChecks {
    final class FakeScheduler: MobileBackgroundJobScheduler {
        let lock = NSLock()
        var isSupportedPlatform: Bool = true
        var submittedPlans: [MobileBackgroundJobPlan] = []
        var cancelledIdentifiers: [String] = []
        var pendingIdentifiers: Set<String> = []
        var nextSubmitError: MobileBackgroundJobSubmitError? = nil
        var holdNextPendingCallback = false
        var heldPendingCallbacks: [() -> Void] = []
        var heldPendingSem: DispatchSemaphore? = nil

        func submit(_ plan: MobileBackgroundJobPlan) -> MobileBackgroundJobSubmitError? {
            lock.lock()
            defer { lock.unlock() }
            if let nextSubmitError { return nextSubmitError }
            submittedPlans.append(plan)
            switch plan {
            case .appRefresh(let id, _), .processing(let id, _, _, _):
                pendingIdentifiers.insert(id)
            case .unsupported:
                return .unavailable
            }
            return nil
        }

        func cancel(identifier: String) {
            lock.lock()
            defer { lock.unlock() }
            cancelledIdentifiers.append(identifier)
            pendingIdentifiers.remove(identifier)
        }

        func getPendingIdentifiers(completion: @escaping (Set<String>) -> Void) {
            lock.lock()
            let snapshot = pendingIdentifiers
            if holdNextPendingCallback {
                holdNextPendingCallback = false
                let sem = heldPendingSem
                heldPendingCallbacks.append { completion(snapshot) }
                lock.unlock()
                sem?.signal()
                return
            }
            lock.unlock()
            completion(snapshot)
        }

        func releaseHeldPendingCallbacks() {
            lock.lock()
            let callbacks = heldPendingCallbacks
            heldPendingCallbacks.removeAll()
            lock.unlock()
            for cb in callbacks { cb() }
        }
    }

    final class FailingFileManager: FileManager, @unchecked Sendable {
        var savesLeft = Int.max
        var failing: Bool {
            get { savesLeft == 0 }
            set { savesLeft = newValue ? 0 : Int.max }
        }

        override func createDirectory(at url: URL, withIntermediateDirectories createIntermediates: Bool, attributes: [FileAttributeKey: Any]? = nil) throws {
            if failing { throw CocoaError(.fileWriteOutOfSpace) }
            savesLeft -= 1
            try super.createDirectory(at: url, withIntermediateDirectories: createIntermediates, attributes: attributes)
        }
    }

    static func performSync(
        _ coordinator: MobileBackgroundJobCoordinator,
        _ request: MobileBackgroundJobRequest,
        permission: MobileBackgroundJobPermission = .available
    ) -> MobileServiceResult {
        let sem = DispatchSemaphore(value: 0)
        var captured: MobileServiceResult?
        coordinator.perform(request, permission: permission) { result in
            captured = result
            sem.signal()
        }
        precondition(sem.wait(timeout: .now() + 5) == .success, "timed out waiting for perform")
        return captured!
    }

    static func main() throws {
        let oneShotReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let procReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        let periodicReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[3])))
        let unmeteredReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[4])))
        let statusReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[5])))
        let cancelReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[6])))
        let outURL = URL(fileURLWithPath: CommandLine.arguments[7])

        for req in [oneShotReq, procReq, periodicReq, unmeteredReq, statusReq, cancelReq] {
            try req.validate()
        }

        for bad in [
            #"{"id":"j","backgroundJob":{"operation":"schedule","name":"BadName","spec":{"kind":"one-shot"}}}"#,
            #"{"id":"j","backgroundJob":{"operation":"schedule","name":"sync"}}"#,
            #"{"id":"j","backgroundJob":{"operation":"schedule","name":"sync","spec":{"kind":"one-shot","intervalMinutes":15}}}"#,
            #"{"id":"j","backgroundJob":{"operation":"schedule","name":"sync","spec":{"kind":"one-shot","delayMinutes":10081}}}"#,
            #"{"id":"j","backgroundJob":{"operation":"schedule","name":"sync","spec":{"kind":"periodic","intervalMinutes":14}}}"#,
            #"{"id":"j","backgroundJob":{"operation":"schedule","name":"sync","spec":{"kind":"periodic","intervalMinutes":15,"delayMinutes":1}}}"#,
            #"{"id":"j","backgroundJob":{"operation":"schedule","name":"sync","spec":{"kind":"one-shot","network":"cellular"}}}"#,
            #"{"id":"j","backgroundJob":{"operation":"status","name":"sync","spec":{"kind":"one-shot"}}}"#,
            #"{"id":"j","backgroundJob":{"operation":"cancel","name":"sync","spec":{"kind":"one-shot"}}}"#,
            #"{"id":"j","backgroundJob":{"operation":"remove","name":"sync"}}"#
        ] {
            precondition((try? JSONDecoder().decode(MobileServiceRequest.self, from: Data(bad.utf8)).validate()) == nil, "expected rejection for \(bad)")
        }
        precondition(MobileBackgroundJobValidation.validProgressLabel("Syncing \u{1F469}\u{200D}\u{1F4BB}"))
        precondition(!MobileBackgroundJobValidation.validProgressLabel("a\u{7}") && !MobileBackgroundJobValidation.validProgressLabel("a\u{85}"))

        let cfg = MobileBackgroundJobConfiguration.parse(
            jobsDict: [
                "sync": "dev.gofastr.app.job.sync",
                "upload": "dev.gofastr.app.job.upload",
                "clash": "dev.gofastr.app.refresh",
                "dup1": "dev.gofastr.app.job.dup",
                "dup2": "dev.gofastr.app.job.dup",
                "unlisted": "dev.gofastr.app.job.unlisted",
                "BadName": "dev.gofastr.app.job.bad"
            ],
            permittedIdentifiers: [
                "dev.gofastr.app.refresh",
                "dev.gofastr.app.job.sync",
                "dev.gofastr.app.job.upload",
                "dev.gofastr.app.job.dup",
                "dev.gofastr.app.job.bad"
            ],
            refreshIdentifier: "dev.gofastr.app.refresh",
            backgroundModes: ["fetch", "processing"]
        )
        precondition(cfg.isEnabled)
        precondition(cfg.jobsByName == ["sync": "dev.gofastr.app.job.sync", "upload": "dev.gofastr.app.job.upload"])

        let noModesCfg = MobileBackgroundJobConfiguration.parse(
            jobsDict: ["sync": "dev.gofastr.app.job.sync"],
            permittedIdentifiers: ["dev.gofastr.app.job.sync"],
            refreshIdentifier: nil,
            backgroundModes: []
        )
        precondition(!noModesCfg.isEnabled)

        let fixedNow = Date(timeIntervalSince1970: 1_700_000_000)
        precondition(MobileBackgroundJobPlan.resolve(identifier: "dev.gofastr.app.job.sync", spec: oneShotReq.backgroundJob!.spec!, configuration: cfg, now: fixedNow) == .appRefresh(identifier: "dev.gofastr.app.job.sync", earliestBeginDate: nil))
        precondition(MobileBackgroundJobPlan.resolve(identifier: "dev.gofastr.app.job.sync", spec: procReq.backgroundJob!.spec!, configuration: cfg, now: fixedNow) == .processing(identifier: "dev.gofastr.app.job.sync", earliestBeginDate: fixedNow.addingTimeInterval(30 * 60), requiresNetworkConnectivity: true, requiresExternalPower: true))
        if case .unsupported = MobileBackgroundJobPlan.resolve(identifier: "dev.gofastr.app.job.sync", spec: periodicReq.backgroundJob!.spec!, configuration: cfg, now: fixedNow) {} else {
            preconditionFailure("periodic spec must be unsupported on iOS")
        }
        if case .unsupported = MobileBackgroundJobPlan.resolve(identifier: "dev.gofastr.app.job.sync", spec: unmeteredReq.backgroundJob!.spec!, configuration: cfg, now: fixedNow) {} else {
            preconditionFailure("unmetered network spec must be unsupported on iOS")
        }

        let fetchOnlyCfg = MobileBackgroundJobConfiguration(jobsByName: ["sync": "dev.gofastr.app.job.sync"], allowsFetch: true, allowsProcessing: false)
        if case .unsupported = MobileBackgroundJobPlan.resolve(identifier: "dev.gofastr.app.job.sync", spec: procReq.backgroundJob!.spec!, configuration: fetchOnlyCfg, now: fixedNow) {} else {
            preconditionFailure("processing constraints without processing background mode must be unsupported")
        }

        let storeDir = FileManager.default.temporaryDirectory.appendingPathComponent("gofastr-jobs-test-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: storeDir) }
        let scheduler = FakeScheduler()
        var currentConfig = cfg
        var clock = fixedNow
        let completionQueue = DispatchQueue.global(qos: .userInitiated)
        let makeCoordinator = {
            MobileBackgroundJobCoordinator(
                configuration: { currentConfig },
                scheduler: scheduler,
                store: MobileBackgroundJobStore(directory: storeDir),
                now: { clock },
                completionQueue: completionQueue
            )
        }
        let coordinator = makeCoordinator()

        scheduler.isSupportedPlatform = false
        precondition(performSync(coordinator, oneShotReq.backgroundJob!).status == "unsupported")
        scheduler.isSupportedPlatform = true

        currentConfig = noModesCfg
        precondition(performSync(coordinator, oneShotReq.backgroundJob!).status == "unsupported")
        currentConfig = cfg

        let undeclared = MobileBackgroundJobRequest(operation: "status", name: "missing")
        precondition(performSync(coordinator, undeclared).status == "failed")

        let denied = performSync(coordinator, oneShotReq.backgroundJob!, permission: .denied)
        precondition(denied.status == "denied" && denied.permission == "denied")
        let restricted = performSync(coordinator, oneShotReq.backgroundJob!, permission: .restricted)
        precondition(restricted.status == "denied" && restricted.permission == "restricted")

        scheduler.nextSubmitError = .unavailable
        precondition(performSync(coordinator, oneShotReq.backgroundJob!).status == "unsupported")
        scheduler.nextSubmitError = .notPermitted
        precondition(performSync(coordinator, oneShotReq.backgroundJob!).status == "unsupported")
        scheduler.nextSubmitError = .tooManyPendingTaskRequests
        precondition(performSync(coordinator, oneShotReq.backgroundJob!).status == "failed")
        scheduler.nextSubmitError = nil

        let scheduledPlain = performSync(coordinator, oneShotReq.backgroundJob!)
        precondition(scheduledPlain.status == "completed" && scheduledPlain.backgroundJob?.scheduled == true && scheduledPlain.backgroundJob?.phase == "scheduled" && scheduledPlain.backgroundJob?.persisted == nil)
        precondition(scheduler.submittedPlans.last == .appRefresh(identifier: "dev.gofastr.app.job.sync", earliestBeginDate: nil))

        let scheduledProc = performSync(coordinator, procReq.backgroundJob!)
        precondition(scheduledProc.status == "completed" && scheduledProc.backgroundJob?.scheduled == true && scheduledProc.backgroundJob?.phase == "scheduled")
        precondition(scheduler.submittedPlans.last == .processing(identifier: "dev.gofastr.app.job.sync", earliestBeginDate: fixedNow.addingTimeInterval(30 * 60), requiresNetworkConnectivity: true, requiresExternalPower: true))

        precondition(performSync(coordinator, periodicReq.backgroundJob!).status == "unsupported")
        precondition(performSync(coordinator, unmeteredReq.backgroundJob!).status == "unsupported")

        let relaunched = makeCoordinator()
        let relaunchedStatus = performSync(relaunched, statusReq.backgroundJob!)
        precondition(relaunchedStatus.status == "completed" && relaunchedStatus.backgroundJob?.scheduled == true && relaunchedStatus.backgroundJob?.phase == "scheduled")

        scheduler.pendingIdentifiers.remove("dev.gofastr.app.job.sync")
        var taskDoneSuccess: Bool?
        var taskDoneCount = 0
        let taskDoneSem = DispatchSemaphore(value: 0)
        let startedSem = DispatchSemaphore(value: 0)
        let proceedSem = DispatchSemaphore(value: 0)
        var capturedProgressSink: ((Int64, Int64, String) -> Bool)?

        relaunched.handleLaunch(
            name: "sync",
            ready: { $0() },
            prepare: { _, _ in
                GofastrBackgroundJobWork(
                    execute: {
                        precondition(capturedProgressSink?(2, 5, "Syncing") == true)
                        precondition(capturedProgressSink?(6, 5, "Overflow") == false)
                        precondition(capturedProgressSink?(2, 5, "Bad\nLabel") == false)
                        startedSem.signal()
                        precondition(proceedSem.wait(timeout: .now() + 5) == .success)
                        precondition(capturedProgressSink?(5, 5, "Done") == true)
                    },
                    cancel: {},
                    setProgressListener: { capturedProgressSink = $0 },
                    lastErrorCode: { "" }
                )
            },
            installExpirationHandler: { _ in },
            completeTask: { success in
                taskDoneCount += 1
                taskDoneSuccess = success
                taskDoneSem.signal()
            }
        )
        precondition(startedSem.wait(timeout: .now() + 5) == .success)
        let runningStatus = performSync(relaunched, statusReq.backgroundJob!)
        precondition(runningStatus.status == "completed" && runningStatus.backgroundJob?.phase == "running" && runningStatus.backgroundJob?.progress?.completed == 2)
        clock = fixedNow.addingTimeInterval(5)
        proceedSem.signal()
        precondition(taskDoneSem.wait(timeout: .now() + 5) == .success)
        precondition(taskDoneCount == 1 && taskDoneSuccess == true)

        let postRunCoordinator = makeCoordinator()
        let succeededStatus = performSync(postRunCoordinator, statusReq.backgroundJob!)
        precondition(succeededStatus.status == "completed" && succeededStatus.backgroundJob?.scheduled == false && succeededStatus.backgroundJob?.phase == "succeeded" && succeededStatus.backgroundJob?.attemptCount == 1 && succeededStatus.backgroundJob?.progress?.completed == 5)

        let failSem = DispatchSemaphore(value: 0)
        var failSuccess: Bool?
        postRunCoordinator.handleLaunch(
            name: "sync",
            ready: { $0() },
            prepare: { _, _ in
                GofastrBackgroundJobWork(
                    execute: { throw NSError(domain: "test", code: 1) },
                    cancel: {},
                    lastErrorCode: { "network_unavailable" }
                )
            },
            installExpirationHandler: { _ in },
            completeTask: { success in
                failSuccess = success
                failSem.signal()
            }
        )
        precondition(failSem.wait(timeout: .now() + 5) == .success && failSuccess == false)
        let failedStatus = performSync(postRunCoordinator, statusReq.backgroundJob!)
        precondition(failedStatus.backgroundJob?.phase == "failed" && failedStatus.backgroundJob?.lastErrorCode == "network_unavailable" && failedStatus.backgroundJob?.attemptCount == 2)

        let expDoneSem = DispatchSemaphore(value: 0)
        let expStartSem = DispatchSemaphore(value: 0)
        let expCancelSem = DispatchSemaphore(value: 0)
        let expWorkRelease = DispatchSemaphore(value: 0)
        var expireCallback: (() -> Void)?
        var expFinishCount = 0
        postRunCoordinator.handleLaunch(
            name: "sync",
            ready: { $0() },
            prepare: { _, _ in
                GofastrBackgroundJobWork(
                    execute: {
                        expStartSem.signal()
                        _ = expWorkRelease.wait(timeout: .now() + 5)
                    },
                    cancel: {
                        expCancelSem.signal()
                        expWorkRelease.signal()
                    }
                )
            },
            installExpirationHandler: { expireCallback = $0 },
            completeTask: { _ in
                expFinishCount += 1
                expDoneSem.signal()
            }
        )
        precondition(expStartSem.wait(timeout: .now() + 5) == .success)
        expireCallback?()
        precondition(expDoneSem.wait(timeout: .now() + 5) == .success)
        precondition(expCancelSem.wait(timeout: .now() + 5) == .success)
        precondition(expFinishCount == 1)
        let expiredStatus = performSync(postRunCoordinator, statusReq.backgroundJob!)
        precondition(expiredStatus.backgroundJob?.phase == "failed" && expiredStatus.backgroundJob?.lastErrorCode == "interrupted")

        var crashedRecord = MobileBackgroundJobStore(directory: storeDir).loadOrNew(name: "sync")
        crashedRecord.phase = "running"
        crashedRecord.lastErrorCode = ""
        precondition(MobileBackgroundJobStore(directory: storeDir).save(crashedRecord))
        let crashRecovered = performSync(makeCoordinator(), statusReq.backgroundJob!)
        precondition(crashRecovered.backgroundJob?.phase == "failed" && crashRecovered.backgroundJob?.lastErrorCode == "interrupted")

        _ = performSync(postRunCoordinator, oneShotReq.backgroundJob!)
        let cancelled = performSync(postRunCoordinator, cancelReq.backgroundJob!, permission: .denied)
        precondition(cancelled.status == "completed" && cancelled.backgroundJob?.scheduled == false && cancelled.backgroundJob?.phase == "cancelled")
        precondition(scheduler.cancelledIdentifiers.contains("dev.gofastr.app.job.sync"))

        let holdSemA = DispatchSemaphore(value: 0)
        let statusDoneA = DispatchSemaphore(value: 0)
        var statusResultA: MobileServiceResult?
        scheduler.lock.lock()
        scheduler.holdNextPendingCallback = true
        scheduler.heldPendingSem = holdSemA
        scheduler.lock.unlock()
        postRunCoordinator.perform(statusReq.backgroundJob!) { result in
            statusResultA = result
            statusDoneA.signal()
        }
        precondition(holdSemA.wait(timeout: .now() + 5) == .success)
        let scheduledDuringStatus = performSync(postRunCoordinator, oneShotReq.backgroundJob!)
        precondition(scheduledDuringStatus.backgroundJob?.scheduled == true && scheduledDuringStatus.backgroundJob?.phase == "scheduled")
        scheduler.releaseHeldPendingCallbacks()
        precondition(statusDoneA.wait(timeout: .now() + 5) == .success)
        precondition(statusResultA?.backgroundJob?.scheduled == true && statusResultA?.backgroundJob?.phase == "scheduled")
        let storedAfterRaceA = MobileBackgroundJobStore(directory: storeDir).load(name: "sync")
        precondition(storedAfterRaceA?.phase == "scheduled" && !(storedAfterRaceA?.generation ?? "").isEmpty)

        let holdSemB = DispatchSemaphore(value: 0)
        let statusDoneB = DispatchSemaphore(value: 0)
        var statusResultB: MobileServiceResult?
        scheduler.lock.lock()
        scheduler.holdNextPendingCallback = true
        scheduler.heldPendingSem = holdSemB
        scheduler.lock.unlock()
        postRunCoordinator.perform(statusReq.backgroundJob!) { result in
            statusResultB = result
            statusDoneB.signal()
        }
        precondition(holdSemB.wait(timeout: .now() + 5) == .success)
        let cancelledDuringStatus = performSync(postRunCoordinator, cancelReq.backgroundJob!)
        precondition(cancelledDuringStatus.backgroundJob?.scheduled == false && cancelledDuringStatus.backgroundJob?.phase == "cancelled")
        scheduler.releaseHeldPendingCallbacks()
        precondition(statusDoneB.wait(timeout: .now() + 5) == .success)
        precondition(statusResultB?.backgroundJob?.scheduled == false && statusResultB?.backgroundJob?.phase == "cancelled")
        let storedAfterRaceB = MobileBackgroundJobStore(directory: storeDir).load(name: "sync")
        precondition(storedAfterRaceB?.phase == "cancelled")

        let files = FailingFileManager()
        func lateLaunch(afterRelaunch: Bool, beforeReady: (MobileBackgroundJobCoordinator) -> Void = { _ in }, _ setUp: (MobileBackgroundJobCoordinator) -> Void) -> (ran: Bool, phase: String?, cancelPending: Bool) {
            let make = { MobileBackgroundJobCoordinator(configuration: { cfg }, scheduler: scheduler, store: MobileBackgroundJobStore(directory: storeDir, fileManager: files), now: { clock }, completionQueue: completionQueue) }
            var target = make()
            setUp(target)
            scheduler.pendingIdentifiers.removeAll()
            if afterRelaunch { target = make() }
            let done = DispatchSemaphore(value: 0)
            var start: (() -> Void)?
            var ran = false, success = false, completions = 0
            target.handleLaunch(
                name: "sync",
                ready: { start = $0 },
                prepare: { _, _ in GofastrBackgroundJobWork(execute: { ran = true }, cancel: {}) },
                installExpirationHandler: { _ in },
                completeTask: { success = $0; completions += 1; done.signal() }
            )
            beforeReady(target)
            start?()
            precondition(done.wait(timeout: .now() + 5) == .success && completions == 1 && success == ran)
            let record = MobileBackgroundJobStore(directory: storeDir).load(name: "sync")
            return (ran, record?.phase, record?.cancelPending ?? false)
        }
        let scheduleJob: (MobileBackgroundJobCoordinator) -> Void = { _ = performSync($0, oneShotReq.backgroundJob!) }
        let cancelJob: (MobileBackgroundJobCoordinator) -> Void = { _ = performSync($0, cancelReq.backgroundJob!) }
        for afterRelaunch in [false, true] {
            precondition(lateLaunch(afterRelaunch: afterRelaunch) { scheduleJob($0); cancelJob($0) } == (false, "cancelled", false), "a launch after a cancel must not run")
            precondition(lateLaunch(afterRelaunch: afterRelaunch) { scheduleJob($0); cancelJob($0); scheduleJob($0) } == (true, "succeeded", false), "a new schedule must run")
        }
        precondition(lateLaunch(afterRelaunch: true) {
            scheduleJob($0)
            var interrupted = MobileBackgroundJobStore(directory: storeDir).loadOrNew(name: "sync")
            interrupted.cancelPending = true
            precondition(MobileBackgroundJobStore(directory: storeDir).save(interrupted))
        } == (false, "cancelled", false), "a saved cancel intent must survive until the launch")
        precondition(lateLaunch(afterRelaunch: false, beforeReady: cancelJob, scheduleJob) == (false, "cancelled", false))
        let unsavedSchedule: (MobileBackgroundJobCoordinator) -> Void = {
            scheduleJob($0)
            cancelJob($0)
            files.failing = true
            precondition(performSync($0, oneShotReq.backgroundJob!).status == "failed")
            files.failing = false
        }
        precondition(lateLaunch(afterRelaunch: false, unsavedSchedule) == (true, "succeeded", false), "iOS accepted this schedule, so it must run")
        precondition(lateLaunch(afterRelaunch: false) { unsavedSchedule($0); cancelJob($0) } == (false, "cancelled", false))

        enum ExpireAt { case ready, prepare, beforeExecute }
        func expiredLaunch(_ point: ExpireAt, expire: Bool = true, then change: @escaping (MobileBackgroundJobCoordinator) -> Void = { _ in }, _ setUp: (MobileBackgroundJobCoordinator) -> Void) -> MobileBackgroundJobState {
            let target = MobileBackgroundJobCoordinator(configuration: { cfg }, scheduler: scheduler, store: MobileBackgroundJobStore(directory: storeDir, fileManager: files), now: { clock }, completionQueue: completionQueue)
            setUp(target)
            scheduler.pendingIdentifiers.removeAll()
            let done = DispatchSemaphore(value: 0), released = DispatchSemaphore(value: 0), stopped = DispatchSemaphore(value: 0)
            var expiration: (() -> Void)?
            var start: (() -> Void)?
            var ran = false, success = false, completions = 0, workCancelled = false
            let interrupt = {
                change(target)
                if expire { expiration?() }
            }
            target.handleLaunch(
                name: "sync",
                ready: { start = $0 },
                prepare: { _, _ in
                    if point == .prepare { interrupt() }
                    return GofastrBackgroundJobWork(
                        // Like Go's Run, a cancel before execute skips the handler.
                        execute: {
                            defer { released.signal() }
                            if workCancelled { throw CancellationError() }
                            ran = true
                        },
                        cancel: {
                            workCancelled = true
                            stopped.signal()
                            if point == .prepare { released.signal() }
                        },
                        setProgressListener: { listener in
                            guard point == .beforeExecute, listener != nil else { return }
                            interrupt()
                            precondition(stopped.wait(timeout: .now() + 5) == .success)
                        }
                    )
                },
                installExpirationHandler: { expiration = $0 },
                completeTask: { success = $0; completions += 1; done.signal() }
            )
            if point == .ready { interrupt() }
            start?()
            precondition(done.wait(timeout: .now() + 5) == .success)
            if point != .ready { precondition(released.wait(timeout: .now() + 5) == .success) }
            precondition(!ran && !success && completions == 1)
            return performSync(target, statusReq.backgroundJob!).backgroundJob!
        }
        let attempts = MobileBackgroundJobStore(directory: storeDir).loadOrNew(name: "sync").attemptCount
        for (index, point) in [ExpireAt.ready, .prepare].enumerated() {
            let expired = expiredLaunch(point, scheduleJob)
            precondition(expired.phase == "failed" && expired.lastErrorCode == "interrupted" && !expired.scheduled && expired.attemptCount ?? 0 == attempts, "expiry before running must be reported: \(index) \(expired)")
            precondition(expiredLaunch(point, unsavedSchedule).lastErrorCode == "interrupted")
            precondition(expiredLaunch(point) { scheduleJob($0); scheduler.pendingIdentifiers.removeAll(); _ = performSync($0, statusReq.backgroundJob!) }.lastErrorCode == "interrupted")
            let replaced = expiredLaunch(point, then: scheduleJob, scheduleJob)
            precondition(replaced.phase == "scheduled" && replaced.scheduled && replaced.lastErrorCode == nil, "expiry must not change a replacement: \(replaced)")
            precondition(expiredLaunch(point, then: cancelJob, scheduleJob).phase == "cancelled")
            let repeated = expiredLaunch(point) { _ in
                var earlier = MobileBackgroundJobStore(directory: storeDir).loadOrNew(name: "sync")
                earlier.phase = "succeeded"
                earlier.progress = MobileBackgroundJobProgress(completed: 5, total: 5)
                precondition(MobileBackgroundJobStore(directory: storeDir).save(earlier))
            }
            precondition(repeated.lastErrorCode == "interrupted" && repeated.progress == nil)
        }
        precondition(expiredLaunch(.beforeExecute, scheduleJob).lastErrorCode == "interrupted")
        precondition(expiredLaunch(.beforeExecute, expire: false, then: cancelJob, scheduleJob).phase == "cancelled")

        let jobID = "dev.gofastr.app.job.sync"
        let plainStore = MobileBackgroundJobStore(directory: storeDir)
        let failingCoordinator = { MobileBackgroundJobCoordinator(configuration: { cfg }, scheduler: scheduler, store: MobileBackgroundJobStore(directory: storeDir, fileManager: files), now: { clock }, completionQueue: completionQueue) }
        func saveCancelIntent(phase: String = "scheduled") {
            var record = plainStore.loadOrNew(name: "sync")
            record.phase = phase
            record.cancelPending = true
            precondition(plainStore.save(record))
            scheduler.cancelledIdentifiers.removeAll()
        }
        for phase in ["scheduled", "running"] {
            scheduleJob(postRunCoordinator)
            saveCancelIntent(phase: phase)
            let full = failingCoordinator()
            files.failing = true
            precondition(performSync(full, statusReq.backgroundJob!).status == "failed")
            precondition(plainStore.load(name: "sync")?.cancelPending == true, "a cancel that was not saved must stay pending")
            precondition(performSync(full, statusReq.backgroundJob!).backgroundJob?.phase == "cancelled", "the cancel did happen")
            files.failing = false
            let restarted = failingCoordinator()
            scheduler.pendingIdentifiers = [jobID]
            scheduler.cancelledIdentifiers.removeAll()
            let finished = performSync(restarted, statusReq.backgroundJob!).backgroundJob!
            precondition(finished.phase == "cancelled" && !finished.scheduled, "status must finish a saved cancel: \(finished)")
            precondition(scheduler.cancelledIdentifiers == [jobID] && scheduler.pendingIdentifiers.isEmpty)
            precondition(lateLaunch(afterRelaunch: false) { _ in } == (false, "cancelled", false))
        }

        // A cancel whose last save failed, then a schedule whose save failed.
        let staleIntent: (MobileBackgroundJobCoordinator) -> Void = {
            scheduleJob($0)
            files.savesLeft = 1
            precondition(performSync($0, cancelReq.backgroundJob!).status == "failed" && performSync($0, oneShotReq.backgroundJob!).status == "failed")
            files.failing = false
            precondition(plainStore.load(name: "sync")?.cancelPending == true)
            scheduler.cancelledIdentifiers.removeAll()
        }
        let newer = failingCoordinator()
        staleIntent(newer)
        let kept = performSync(newer, statusReq.backgroundJob!).backgroundJob!
        precondition(kept.phase == "scheduled" && kept.scheduled && scheduler.cancelledIdentifiers.isEmpty && plainStore.load(name: "sync")?.cancelPending == false)
        precondition(lateLaunch(afterRelaunch: false, staleIntent) == (true, "succeeded", false), "a newer schedule must run")
        precondition(expiredLaunch(.ready, staleIntent).phase == "failed", "an old cancel intent must not hide the expiry of a newer schedule")
        for setUp in [staleIntent, unsavedSchedule] {
            precondition(lateLaunch(afterRelaunch: false, beforeReady: { precondition(performSync($0, statusReq.backgroundJob!).backgroundJob?.phase == "running") }, setUp) == (true, "succeeded", false))
        }

        scheduleJob(postRunCoordinator)
        let busy = failingCoordinator()
        let held = DispatchSemaphore(value: 0), busyDone = DispatchSemaphore(value: 0)
        var busyResult: MobileServiceResult?
        scheduler.heldPendingSem = held
        scheduler.holdNextPendingCallback = true
        busy.perform(statusReq.backgroundJob!) { busyResult = $0; busyDone.signal() }
        for attempt in 0..<4 {
            precondition(held.wait(timeout: .now() + 5) == .success)
            files.failing = true
            precondition(performSync(busy, cancelReq.backgroundJob!).status == "failed")
            files.failing = false
            if attempt == 3 { saveCancelIntent() } else { scheduler.holdNextPendingCallback = true }
            scheduler.releaseHeldPendingCallbacks()
        }
        precondition(busyDone.wait(timeout: .now() + 5) == .success)
        precondition(busyResult?.backgroundJob?.phase == "cancelled" && busyResult?.backgroundJob?.scheduled == false && scheduler.cancelledIdentifiers == [jobID], "a status out of retries must finish a saved cancel")

        enum Ending: CaseIterable { case success, failure, expiry, prepareFailure, notStarted, expiryInPrepare }
        for ending in Ending.allCases {
            let target = failingCoordinator()
            scheduleJob(target)
            scheduler.pendingIdentifiers.removeAll()
            let done = DispatchSemaphore(value: 0)
            var expiration: (() -> Void)?
            var success = false, ran = false
            target.handleLaunch(
                name: "sync",
                ready: { $0() },
                prepare: { _, _ in
                    if ending == .notStarted || ending == .prepareFailure || ending == .expiryInPrepare { files.failing = true }
                    if ending == .prepareFailure { throw CancellationError() }
                    if ending == .expiryInPrepare { expiration?() }
                    return GofastrBackgroundJobWork(
                        execute: {
                            ran = true
                            files.failing = true
                            if ending == .expiry { expiration?() }
                            if ending == .failure { throw CancellationError() }
                        },
                        cancel: {},
                        lastErrorCode: { "network_unavailable" }
                    )
                },
                installExpirationHandler: { expiration = $0 },
                completeTask: { success = $0; done.signal() }
            )
            precondition(done.wait(timeout: .now() + 5) == .success)
            precondition(success == (ending == .success) && ran == [.success, .failure, .expiry].contains(ending))
            let code: String?
            switch ending {
            case .success: code = nil
            case .failure: code = "network_unavailable"
            case .expiry, .expiryInPrepare: code = "interrupted"
            case .prepareFailure, .notStarted: code = "failed"
            }
            let phase = ending == .success ? "succeeded" : "failed"
            for storageWorks in [false, true] {
                files.failing = !storageWorks
                let state = performSync(target, statusReq.backgroundJob!).backgroundJob
                precondition(state?.phase == phase && state?.lastErrorCode == code && state?.scheduled == false, "\(ending), storage works: \(storageWorks): \(String(describing: state))")
            }
            let saved = plainStore.load(name: "sync")
            precondition(saved?.phase == phase && saved?.lastErrorCode == code ?? "", "\(ending) was not saved after storage recovered")
        }

        scheduleJob(postRunCoordinator)
        saveCancelIntent()
        let refusing = failingCoordinator()
        scheduler.pendingIdentifiers.removeAll()
        files.failing = true
        refusing.handleLaunch(name: "sync", ready: { $0() }, prepare: { _, _ in preconditionFailure("a cancelled job must not be prepared") }, installExpirationHandler: { _ in }, completeTask: { precondition(!$0) })
        precondition(performSync(refusing, statusReq.backgroundJob!).backgroundJob?.phase == "cancelled")
        files.failing = false

        scheduleJob(newer)
        files.failing = true
        precondition(performSync(newer, cancelReq.backgroundJob!).status == "failed")
        precondition(performSync(newer, statusReq.backgroundJob!).backgroundJob?.phase == "scheduled", "a cancel that was refused must not be remembered")
        files.failing = false

        for _ in 0..<200 {
            scheduleJob(postRunCoordinator)
            scheduler.pendingIdentifiers.removeAll()
            let done = DispatchSemaphore(value: 0), statusDone = DispatchSemaphore(value: 0), expiryDone = DispatchSemaphore(value: 0)
            var expiration: (() -> Void)?
            var success = false, completions = 0
            var during: MobileServiceResult?
            postRunCoordinator.handleLaunch(
                name: "sync",
                ready: { $0() },
                prepare: { _, _ in
                    GofastrBackgroundJobWork(execute: {
                        DispatchQueue.global().async(execute: DispatchWorkItem { expiration?(); expiryDone.signal() })
                        postRunCoordinator.perform(statusReq.backgroundJob!) { during = $0; statusDone.signal() }
                    }, cancel: {})
                },
                installExpirationHandler: { expiration = $0 },
                completeTask: { success = $0; completions += 1; done.signal() }
            )
            for finished in [done, statusDone, expiryDone] { precondition(finished.wait(timeout: .now() + 5) == .success) }
            let final = performSync(postRunCoordinator, statusReq.backgroundJob!).backgroundJob!
            precondition(completions == 1 && final.phase == (success ? "succeeded" : "failed") && final.lastErrorCode == (success ? nil : "interrupted"), "iOS was told success=\(success), status says \(final)")
            precondition(["running", "succeeded", "failed"].contains(during?.backgroundJob?.phase) && during?.backgroundJob?.scheduled == false)
        }

        var legacy = MobileHelloNegotiation(capabilities: ["background-jobs/v1": "available"], operations: [:])
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["background-jobs/v1"] == nil)
        var oldGo = MobileHelloNegotiation(capabilities: ["background-jobs/v1": "available"], operations: [:])
        precondition(oldGo.downgradeForErrorMessage(#"nativeui: invalid capability "background-jobs/v1""#))
        precondition(oldGo.capabilities["background-jobs/v1"] == nil)

        let payload: [String: Any] = [
            "schedule": scheduledProc.wire,
            "status": succeededStatus.wire,
            "cancel": cancelled.wire
        ]
        try JSONSerialization.data(withJSONObject: payload).write(to: outURL)
    }
}
`

func TestBluetoothLEWiring(t *testing.T) {
	assertNativeOnlyDispatch(t, "bluetooth-le/v1", "if let bluetoothLE = request.bluetoothLE")
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"bluetooth-le/v1": bluetoothLEOperations.isEmpty ? "unavailable" : "available"`,
			"|| request.bluetoothLE != nil",
			"MobileBluetoothLEEnvironment.advertisedOperations",
			"func suspendBluetoothLE(preservePermissionPrompt: Bool)",
		},
		"GofastrNative.swift": {
			`operations["bluetooth-le/v1"] = ["scan", "connect", "disconnect", "read", "write", "read-notifications"]`,
			`["bluetooth-le-gatt/v1": "available"]`,
			"let bluetoothLE = MobileBluetoothLEController()",
			"host.foreground.suspendBluetoothLE(preservePermissionPrompt:",
			"host.bluetoothLE.suspend(preservePermissionPrompt:",
			"host.bluetoothLE.resume()",
			"host.bluetoothLE.dispose()",
			"host.bluetoothLE.ownerLost(",
			"UIScene.didActivateNotification",
			"if service.bluetoothLE != nil { return result.bluetoothLE != nil }",
			"var bluetoothLEController: MobileBluetoothLEController { host.bluetoothLE }",
		},
		"GofastrForeground.swift": {
			"func suspendBluetoothLE(preservePermissionPrompt: Bool)",
			"func cancelBluetoothLE(for source: UIViewController)",
		},
		"GofastrBluetoothLE.swift": {
			"NSBluetoothAlwaysUsageDescription",
			"CBCentralManager",
			"CBPeripheralDelegate",
			"WeakPeripheralAdapter",
			"CBCentralManagerOptionShowPowerAlertKey",
			"scanForPeripherals(",
			"withServices: services",
			"stopScan()",
			"forMode: .common",
			"cancelPeripheralConnection(",
			"releaseStaleConnection(",
		},
		"GofastrBluetoothLEGatt.swift": {
			"MobileBluetoothLEGattCoordinator",
			"disconnectingPeripheralIDs",
			"peripheral.isDisconnected",
			"closeAllSessions()",
			"setNotifyValue(false, for:",
			"onReadyToSendWriteWithoutResponse",
		},
		"GofastrComponents.swift": {`"bluetooth-le/v1"`, `"bluetooth-le-gatt/v1"`},
	}, "%s is missing bluetooth-le wiring")
}

//gofastr:ci-uikit
func TestBluetoothLESwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	const heartRate = "0000180d-0000-1000-8000-00805f9b34fb"
	const battery = "0000180f-0000-1000-8000-00805f9b34fb"
	scanReq := nativeui.ServiceRequest{ID: "ble", BluetoothLE: &bluetoothle.Request{
		Operation:      bluetoothle.Scan,
		ServiceUUIDs:   []string{heartRate, battery},
		DurationMillis: 2500,
		MaxResults:     2,
	}}
	runFoundationChecks(t, "bluetoothle-checks", "", bluetoothLESwiftChecks, "bluetooth-le checks do not compile", "bluetooth-le contract regression", nil,
		writeJSON(t, dir, "scan.json", scanReq))
}

const bluetoothLESwiftChecks = `
final class FakeBLETimer: MobileBluetoothTimer {
    let interval: TimeInterval
    private var fireBlock: (() -> Void)?
    private(set) var invalidated = false
    init(interval: TimeInterval, fire: @escaping () -> Void) { self.interval = interval; self.fireBlock = fire }
    func invalidate() { invalidated = true; fireBlock = nil }
    func fire() { guard !invalidated, let block = fireBlock else { return }; fireBlock = nil; block() }
}

final class FakeBLECentral: MobileBluetoothCentralProvider {
    var state: MobileBluetoothCentralState
    var authorization: MobileBluetoothAuthorization
    var onStateChange: ((MobileBluetoothCentralState) -> Void)?
    var onDiscover: ((MobileBluetoothAdvertisement) -> Void)?
    var onConnect: ((MobileBluetoothPeripheral) -> Void)?
    var onFailToConnect: ((MobileBluetoothPeripheral, Error?) -> Void)?
    var onDisconnect: ((MobileBluetoothPeripheral, Error?) -> Void)?
    var startCalls: [[String]] = []
    var stopCount = 0
    var disposed = false
    init(state: MobileBluetoothCentralState = .poweredOn, authorization: MobileBluetoothAuthorization = .allowedAlways) {
        self.state = state; self.authorization = authorization
    }
    func startScan(serviceUUIDs: [String]) { startCalls.append(serviceUUIDs) }
    func stopScan() { stopCount += 1 }
    func retrievePeripheral(identifier: UUID) -> MobileBluetoothPeripheral? { nil }
    func connect(_ peripheral: MobileBluetoothPeripheral) {}
    @discardableResult
    func cancelConnection(_ peripheral: MobileBluetoothPeripheral) -> Bool { false }
    func releaseStaleConnection(identifier: UUID) {}
    func dispose() { disposed = true; onStateChange = nil; onDiscover = nil; onConnect = nil; onFailToConnect = nil; onDisconnect = nil }
    func emitState(_ next: MobileBluetoothCentralState) { state = next; onStateChange?(next) }
    func emitDiscover(_ ad: MobileBluetoothAdvertisement) { onDiscover?(ad) }
}

@main
enum BluetoothLEChecks {
    static func main() throws {
        let heartRate = "0000180d-0000-1000-8000-00805f9b34fb"
        let battery = "0000180f-0000-1000-8000-00805f9b34fb"
        let scanReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        try scanReq.validate()
        precondition(scanReq.bluetoothLE?.operation == "scan")
        precondition(scanReq.bluetoothLE?.serviceUUIDs == [heartRate, battery])

        let commitJSON = Data(#"{"id":"ble","commit":true,"bluetoothLE":{"operation":"scan","serviceUUIDs":["0000180d-0000-1000-8000-00805f9b34fb"],"durationMillis":1000,"maxResults":1}}"#.utf8)
        let commitReq = try JSONDecoder().decode(MobileServiceRequest.self, from: commitJSON)
        precondition((try? commitReq.validate()) == nil)

        var badUUID = MobileBluetoothLERequest(operation: "scan", serviceUUIDs: ["180D"], durationMillis: 1000, maxResults: 1)
        precondition((try? badUUID.validate()) == nil)
        badUUID.serviceUUIDs = [heartRate, heartRate]
        precondition((try? badUUID.validate()) == nil)
        precondition((try? MobileBluetoothLERequest(operation: "connect", deviceID: "bad-id").validate()) == nil)

        precondition(MobileBluetoothLEUUID.canonical128Bit("180D") == heartRate)
        precondition(MobileBluetoothLEUUID.canonical128Bit("0000180F") == battery)
        precondition(MobileBluetoothLEUUID.canonical128Bit(heartRate.uppercased()) == heartRate)
        precondition(MobileBluetoothLEUUID.canonical128Bit("not-a-uuid") == nil)

        precondition(!MobileBluetoothLEEnvironment.hasUsageDescription(nil))
        precondition(!MobileBluetoothLEEnvironment.hasUsageDescription("   "))
        precondition(MobileBluetoothLEEnvironment.hasUsageDescription("Find nearby sensors."))
        precondition(MobileBluetoothLEEnvironment.advertisedOperations(enabled: true) == ["scan", "connect", "disconnect", "read", "write", "read-notifications"])
        precondition(MobileBluetoothLEEnvironment.advertisedOperations(enabled: false).isEmpty)

        var providerCreations = 0
        let missingDesc = MobileBluetoothLEController(
            hasUsageDescription: { false },
            authorizationCheck: { .allowedAlways },
            providerFactory: { providerCreations += 1; return FakeBLECentral() }
        )
        var outcome: MobileServiceResult?
        missingDesc.perform(scanReq.bluetoothLE!, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "unsupported" && providerCreations == 0)

        let deniedCtrl = MobileBluetoothLEController(
            hasUsageDescription: { true },
            authorizationCheck: { .denied },
            providerFactory: { providerCreations += 1; return FakeBLECentral() }
        )
        outcome = nil
        deniedCtrl.perform(scanReq.bluetoothLE!, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "denied" && providerCreations == 0)

        var timers: [FakeBLETimer] = []
        let schedule: MobileBluetoothTimerScheduler = { interval, fire in
            let t = FakeBLETimer(interval: interval, fire: fire)
            timers.append(t)
            return t
        }
        var auth: MobileBluetoothAuthorization = .notDetermined
        var foreground = true
        let central = FakeBLECentral(state: .unknown, authorization: .notDetermined)
        let ctrl = MobileBluetoothLEController(
            hasUsageDescription: { true },
            authorizationCheck: { auth },
            providerFactory: { providerCreations += 1; return central },
            scheduleTimer: schedule
        )

        outcome = nil
        let token = ctrl.perform(scanReq.bluetoothLE!, owner: "s1", canApply: true, isForeground: { foreground }) { outcome = $0 }
        precondition(token != nil && providerCreations == 1 && central.startCalls.isEmpty)
        foreground = false
        ctrl.suspend(preservePermissionPrompt: true)
        precondition(outcome == nil && ctrl.hasActiveOperation)
        auth = .allowedAlways
        central.authorization = .allowedAlways
        central.emitState(.poweredOn)
        precondition(central.startCalls.isEmpty)
        foreground = true
        ctrl.resume()
        precondition(central.startCalls == [[heartRate, battery]] && ctrl.isScanning)

        let p1 = UUID(uuidString: "11111111-2222-3333-4444-555555555555")!
        let p2 = UUID(uuidString: "66666666-7777-8888-9999-aaaaaaaaaaaa")!
        central.emitDiscover(MobileBluetoothAdvertisement(peripheralID: p1, serviceUUIDs: ["180D"], rssi: 127))
        central.emitDiscover(MobileBluetoothAdvertisement(peripheralID: p1, serviceUUIDs: ["9999"], rssi: -55))
        central.emitDiscover(MobileBluetoothAdvertisement(peripheralID: p1, serviceUUIDs: ["180D"], rssi: -62))
        central.emitDiscover(MobileBluetoothAdvertisement(peripheralID: p1, serviceUUIDs: ["180F"], rssi: -58))
        precondition(outcome == nil && ctrl.isScanning)
        central.emitDiscover(MobileBluetoothAdvertisement(peripheralID: p2, serviceUUIDs: [battery.uppercased()], rssi: -70))
        precondition(outcome?.status == "completed" && !ctrl.isScanning && central.stopCount == 1)
        let devices = outcome?.bluetoothLE?.devices ?? []
        precondition(devices.count == 2)
        precondition(MobileBluetoothLEUUID.isValidDeviceID(devices[0].id) && devices[0].id != p1.uuidString)
        precondition(devices[0].id == ctrl.opaqueDeviceID(for: p1))
        precondition(devices[0].serviceUUIDs == [heartRate, battery] && devices[0].rssi == -58)
        precondition(devices[1].id == ctrl.opaqueDeviceID(for: p2) && devices[1].serviceUUIDs == [battery] && devices[1].rssi == -70)
        precondition(timers.last?.invalidated == true)

        outcome = nil
        _ = ctrl.perform(scanReq.bluetoothLE!, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(ctrl.isScanning)
        timers.last?.fire()
        precondition(outcome?.status == "completed" && outcome?.bluetoothLE?.devices?.isEmpty == true && central.stopCount == 2)

        foreground = true
        outcome = nil
        _ = ctrl.perform(scanReq.bluetoothLE!, owner: "s1", canApply: true, isForeground: { foreground }) { outcome = $0 }
        precondition(ctrl.isScanning)
        foreground = false
        timers.last?.fire()
        precondition(outcome?.status == "cancelled" && !ctrl.isScanning && central.stopCount == 3)
        foreground = true

        outcome = nil
        let cancelToken = ctrl.perform(scanReq.bluetoothLE!, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(ctrl.cancel(token: cancelToken) && outcome?.status == "cancelled" && central.stopCount == 4)

        outcome = nil
        _ = ctrl.perform(scanReq.bluetoothLE!, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        ctrl.suspend(preservePermissionPrompt: false)
        precondition(outcome?.status == "cancelled" && central.stopCount == 5)

        outcome = nil
        _ = ctrl.perform(scanReq.bluetoothLE!, owner: "s2", canApply: true, isForeground: { true }) { outcome = $0 }
        ctrl.ownerLost("other")
        precondition(outcome == nil && ctrl.isScanning)
        ctrl.ownerLost("s2")
        precondition(outcome?.status == "cancelled" && central.stopCount == 6)

        outcome = nil
        _ = ctrl.perform(scanReq.bluetoothLE!, owner: "s2", canApply: true, isForeground: { true }) { outcome = $0 }
        central.emitState(.poweredOff)
        precondition(outcome?.status == "failed" && central.stopCount == 7)

        outcome = nil
        ctrl.perform(scanReq.bluetoothLE!, owner: "s2", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "failed")

        central.emitState(.unsupported)
        outcome = nil
        ctrl.perform(scanReq.bluetoothLE!, owner: "s2", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "unsupported")

        central.emitState(.poweredOn)
        outcome = nil
        _ = ctrl.perform(scanReq.bluetoothLE!, owner: "s2", canApply: true, isForeground: { true }) { outcome = $0 }
        ctrl.dispose()
        precondition(outcome?.status == "cancelled" && central.disposed && central.stopCount == 8 && ctrl.knownDeviceCount == 0)

        var legacy = MobileHelloNegotiation(capabilities: ["bluetooth-le/v1": "available", "bluetooth-le-gatt/v1": "available"], operations: ["bluetooth-le/v1": MobileBluetoothLEEnvironment.allOperations])
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["bluetooth-le/v1"] == nil && legacy.capabilities["bluetooth-le-gatt/v1"] == nil && legacy.operations.isEmpty)
        var scanOnlyGo = MobileHelloNegotiation(capabilities: ["bluetooth-le/v1": "available", "bluetooth-le-gatt/v1": "available"], operations: ["bluetooth-le/v1": MobileBluetoothLEEnvironment.allOperations])
        precondition(scanOnlyGo.downgradeForErrorMessage(#"nativeui: invalid capability "bluetooth-le-gatt/v1""#))
        precondition(scanOnlyGo.capabilities["bluetooth-le-gatt/v1"] == nil && scanOnlyGo.capabilities["bluetooth-le/v1"] == "available" && scanOnlyGo.operations["bluetooth-le/v1"] == ["scan"])
        var oldGo = MobileHelloNegotiation(capabilities: ["bluetooth-le/v1": "available", "bluetooth-le-gatt/v1": "available"], operations: ["bluetooth-le/v1": MobileBluetoothLEEnvironment.allOperations])
        precondition(oldGo.downgradeForErrorMessage(#"nativeui: invalid capability "bluetooth-le/v1""#))
        precondition(oldGo.capabilities["bluetooth-le/v1"] == nil && oldGo.capabilities["bluetooth-le-gatt/v1"] == nil && oldGo.operations["bluetooth-le/v1"] == nil)
    }
}
`

//gofastr:ci-uikit
func TestBluetoothLEGattSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	const heartRate = "0000180d-0000-1000-8000-00805f9b34fb"
	const measurement = "00002a37-0000-1000-8000-00805f9b34fb"
	const control = "00002a39-0000-1000-8000-00805f9b34fb"
	const devID = "ble-0123456789abcdef0123456789abcdef"
	const sessID = "bles-0123456789abcdef0123456789abcdef"
	connectReq := nativeui.ServiceRequest{ID: "ble", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Connect, DeviceID: devID, ServiceUUIDs: []string{heartRate}, TimeoutMillis: 5000,
	}}
	readReq := nativeui.ServiceRequest{ID: "ble", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Read, SessionID: sessID, ServiceUUID: heartRate, CharacteristicUUID: measurement, TimeoutMillis: 3000,
	}}
	writeReq := nativeui.ServiceRequest{ID: "ble", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Write, SessionID: sessID, ServiceUUID: heartRate, CharacteristicUUID: control, Data: []byte{0x01, 0x02}, TimeoutMillis: 3000,
	}}
	writeNoRespReq := nativeui.ServiceRequest{ID: "ble", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Write, SessionID: sessID, ServiceUUID: heartRate, CharacteristicUUID: control, Data: []byte{0x03}, WithoutResponse: true, TimeoutMillis: 3000,
	}}
	notifyReq := nativeui.ServiceRequest{ID: "ble", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.ReadNotifications, SessionID: sessID, ServiceUUID: heartRate, CharacteristicUUID: measurement, DurationMillis: 4000, MaxNotifications: 2,
	}}
	disconnectReq := nativeui.ServiceRequest{ID: "ble", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Disconnect, SessionID: sessID,
	}}
	runFoundationChecks(t, "bluetoothle-gatt-checks", "", bluetoothLEGattSwiftChecks, "bluetooth-le-gatt checks do not compile", "bluetooth-le-gatt contract regression", nil,
		writeJSON(t, dir, "connect.json", connectReq),
		writeJSON(t, dir, "read.json", readReq),
		writeJSON(t, dir, "write.json", writeReq),
		writeJSON(t, dir, "write-noresp.json", writeNoRespReq),
		writeJSON(t, dir, "notify.json", notifyReq),
		writeJSON(t, dir, "disconnect.json", disconnectReq))
}

const bluetoothLEGattSwiftChecks = `
final class FakeGattTimer: MobileBluetoothTimer {
    let interval: TimeInterval
    private var fireBlock: (() -> Void)?
    private(set) var invalidated = false
    init(interval: TimeInterval, fire: @escaping () -> Void) { self.interval = interval; self.fireBlock = fire }
    func invalidate() { invalidated = true; fireBlock = nil }
    func fire() { guard !invalidated, let block = fireBlock else { return }; fireBlock = nil; block() }
}

final class FakeGattCharacteristic: MobileBluetoothCharacteristic {
    let uuidString: String
    let serviceUUIDString: String
    let properties: MobileBluetoothCharacteristicProperties
    var value: Data?
    var isNotifying = false
    init(uuid: String, serviceUUID: String, properties: MobileBluetoothCharacteristicProperties, value: Data? = nil) {
        self.uuidString = uuid; self.serviceUUIDString = serviceUUID; self.properties = properties; self.value = value
    }
}

final class FakeGattService: MobileBluetoothService {
    let uuidString: String
    var characteristics: [MobileBluetoothCharacteristic]
    init(uuid: String, characteristics: [MobileBluetoothCharacteristic]) {
        self.uuidString = uuid; self.characteristics = characteristics
    }
}

final class FakeGattPeripheral: MobileBluetoothPeripheral {
    let identifier: UUID
    var isDisconnected = false
    var services: [MobileBluetoothService]
    var canSendWriteWithoutResponse = true
    var maxWriteNoResponse = 20
    var onDiscoverServices: ((Error?) -> Void)?
    var onDiscoverCharacteristics: ((MobileBluetoothService, Error?) -> Void)?
    var onUpdateValue: ((MobileBluetoothCharacteristic, Data?, Error?) -> Void)?
    var onWriteValue: ((MobileBluetoothCharacteristic, Error?) -> Void)?
    var onUpdateNotificationState: ((MobileBluetoothCharacteristic, Bool, Error?) -> Void)?
    var onReadyToSendWriteWithoutResponse: (() -> Void)?
    var discoverServiceFilters: [[String]?] = []
    var discoveredCharServices: [String] = []
    var readCalls: [String] = []
    var writeCalls: [(String, Data, Bool)] = []
    var notifyCalls: [(String, Bool)] = []
    var detachCount = 0

    init(identifier: UUID, services: [MobileBluetoothService]) {
        self.identifier = identifier; self.services = services
    }
    func maximumWriteValueLength(withoutResponse: Bool) -> Int { withoutResponse ? maxWriteNoResponse : 512 }
    func discoverServices(_ serviceUUIDs: [String]?) { discoverServiceFilters.append(serviceUUIDs) }
    func discoverCharacteristics(for service: MobileBluetoothService) { discoveredCharServices.append(service.uuidString) }
    func readValue(for characteristic: MobileBluetoothCharacteristic) { readCalls.append(characteristic.uuidString) }
    func writeValue(_ data: Data, for characteristic: MobileBluetoothCharacteristic, withoutResponse: Bool) {
        writeCalls.append((characteristic.uuidString, data, withoutResponse))
    }
    func setNotifyValue(_ enabled: Bool, for characteristic: MobileBluetoothCharacteristic) {
        notifyCalls.append((characteristic.uuidString, enabled))
    }
    func detachDelegate() {
        detachCount += 1
        onDiscoverServices = nil; onDiscoverCharacteristics = nil; onUpdateValue = nil
        onWriteValue = nil; onUpdateNotificationState = nil; onReadyToSendWriteWithoutResponse = nil
    }
}

final class FakeGattCentral: MobileBluetoothCentralProvider {
    var state: MobileBluetoothCentralState = .poweredOn
    var authorization: MobileBluetoothAuthorization = .allowedAlways
    var onStateChange: ((MobileBluetoothCentralState) -> Void)?
    var onDiscover: ((MobileBluetoothAdvertisement) -> Void)?
    var onConnect: ((MobileBluetoothPeripheral) -> Void)?
    var onFailToConnect: ((MobileBluetoothPeripheral, Error?) -> Void)?
    var onDisconnect: ((MobileBluetoothPeripheral, Error?) -> Void)?
    var connectedIDs: [UUID] = []
    var cancelledIDs: [UUID] = []
    var releasedStaleIDs: [UUID] = []
    var retrieved: [UUID: FakeGattPeripheral] = [:]
    var asyncDisconnect = false
    var disposed = false

    func startScan(serviceUUIDs: [String]) {}
    func stopScan() {}
    func retrievePeripheral(identifier: UUID) -> MobileBluetoothPeripheral? { retrieved[identifier] }
    func connect(_ peripheral: MobileBluetoothPeripheral) { connectedIDs.append(peripheral.identifier) }
    @discardableResult
    func cancelConnection(_ peripheral: MobileBluetoothPeripheral) -> Bool {
        cancelledIDs.append(peripheral.identifier)
        return asyncDisconnect
    }
    func releaseStaleConnection(identifier: UUID) { releasedStaleIDs.append(identifier) }
    func dispose() { disposed = true; onStateChange = nil; onDiscover = nil; onConnect = nil; onFailToConnect = nil; onDisconnect = nil }
}

@main
enum BluetoothLEGattChecks {
    static func main() throws {
        let heartRate = "0000180d-0000-1000-8000-00805f9b34fb"
        let battery = "0000180f-0000-1000-8000-00805f9b34fb"
        let measurement = "00002a37-0000-1000-8000-00805f9b34fb"
        let control = "00002a39-0000-1000-8000-00805f9b34fb"

        for idx in 1...6 {
            let decoded = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[idx])))
            try decoded.validate()
        }

        var timers: [FakeGattTimer] = []
        let schedule: MobileBluetoothTimerScheduler = { interval, fire in
            let t = FakeGattTimer(interval: interval, fire: fire)
            timers.append(t)
            return t
        }
        var clock: Int64 = 100
        let central = FakeGattCentral()
        let ctrl = MobileBluetoothLEController(
            hasUsageDescription: { true },
            authorizationCheck: { .allowedAlways },
            providerFactory: { central },
            scheduleTimer: schedule,
            nowNanos: { clock += 50; return clock }
        )

        func makePeripheral(_ id: UUID) -> (FakeGattPeripheral, FakeGattService, FakeGattCharacteristic, FakeGattCharacteristic) {
            let m = FakeGattCharacteristic(uuid: "2A37", serviceUUID: "180D", properties: [.read, .notify])
            let c = FakeGattCharacteristic(uuid: "2A39", serviceUUID: "180D", properties: [.write, .writeWithoutResponse])
            let hrSvc = FakeGattService(uuid: "180D", characteristics: [m, c])
            let batSvc = FakeGattService(uuid: "180F", characteristics: [])
            return (FakeGattPeripheral(identifier: id, services: [hrSvc, batSvc]), hrSvc, m, c)
        }

        func scanAndDiscover(_ peripheral: FakeGattPeripheral) -> String {
            var res: MobileServiceResult?
            let req = MobileBluetoothLERequest(operation: "scan", serviceUUIDs: [heartRate], durationMillis: 2000, maxResults: 1)
            ctrl.perform(req, owner: "s1", canApply: true, isForeground: { true }) { res = $0 }
            central.onDiscover?(MobileBluetoothAdvertisement(peripheralID: peripheral.identifier, serviceUUIDs: ["180D"], rssi: -55, peripheral: peripheral))
            precondition(res?.status == "completed")
            return res!.bluetoothLE!.devices![0].id
        }

        var outcome: MobileServiceResult?
        let unknownConnect = MobileBluetoothLERequest(operation: "connect", deviceID: "ble-0123456789abcdef0123456789abcdef", timeoutMillis: 2000)
        ctrl.perform(unknownConnect, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "failed")

        let staleRead = MobileBluetoothLERequest(operation: "read", sessionID: "bles-0123456789abcdef0123456789abcdef", serviceUUID: heartRate, characteristicUUID: measurement, timeoutMillis: 1000)
        outcome = nil
        ctrl.perform(staleRead, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "failed")

        let (p1, hrSvc, mChar, cChar) = makePeripheral(UUID())
        let dev1 = scanAndDiscover(p1)

        outcome = nil
        let connReq = MobileBluetoothLERequest(operation: "connect", serviceUUIDs: [heartRate], deviceID: dev1, timeoutMillis: 5000)
        ctrl.perform(connReq, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(central.connectedIDs == [p1.identifier] && outcome == nil)
        central.onConnect?(p1)
        precondition(p1.discoverServiceFilters.count == 1 && p1.discoverServiceFilters[0] == [heartRate])
        p1.onDiscoverServices?(nil)
        precondition(p1.discoveredCharServices == ["180D"])
        p1.onDiscoverCharacteristics?(hrSvc, nil)
        precondition(outcome?.status == "completed" && ctrl.activeSessionCount == 1)
        let sid1 = outcome!.bluetoothLE!.sessionID!
        precondition(MobileBluetoothLEUUID.isValidSessionID(sid1))
        let svcs = outcome!.bluetoothLE!.services!
        precondition(svcs.count == 1 && svcs[0].uuid == heartRate && svcs[0].characteristicUUIDs == [measurement, control])

        outcome = nil
        ctrl.perform(connReq, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "failed" && ctrl.activeSessionCount == 1)

        outcome = nil
        let readReq = MobileBluetoothLERequest(operation: "read", sessionID: sid1, serviceUUID: heartRate, characteristicUUID: measurement, timeoutMillis: 2000)
        ctrl.perform(readReq, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(p1.readCalls == ["2A37"])
        p1.onUpdateValue?(mChar, Data([0x10, 0x48]), nil)
        precondition(outcome?.status == "completed" && outcome?.bluetoothLE?.data == Data([0x10, 0x48]).base64EncodedString())

        outcome = nil
        ctrl.perform(readReq, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        p1.onUpdateValue?(mChar, Data(), nil)
        precondition(outcome?.status == "completed" && outcome?.bluetoothLE?.data == "")

        outcome = nil
        let writeReq = MobileBluetoothLERequest(operation: "write", sessionID: sid1, serviceUUID: heartRate, characteristicUUID: control, data: Data([0x01, 0x02]).base64EncodedString(), withoutResponse: false, timeoutMillis: 2000)
        ctrl.perform(writeReq, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(p1.writeCalls.count == 1 && p1.writeCalls[0].2 == false)
        p1.onWriteValue?(cChar, nil)
        precondition(outcome?.status == "completed" && outcome?.bluetoothLE != nil)

        outcome = nil
        let writeNoResp = MobileBluetoothLERequest(operation: "write", sessionID: sid1, serviceUUID: heartRate, characteristicUUID: control, data: Data([0x09]).base64EncodedString(), withoutResponse: true, timeoutMillis: 2000)
        ctrl.perform(writeNoResp, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "completed" && p1.writeCalls.count == 2 && p1.writeCalls[1].2 == true)

        p1.canSendWriteWithoutResponse = false
        outcome = nil
        ctrl.perform(writeNoResp, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome == nil && p1.writeCalls.count == 2)
        p1.canSendWriteWithoutResponse = true
        p1.onReadyToSendWriteWithoutResponse?()
        precondition(outcome?.status == "completed" && p1.writeCalls.count == 3)

        p1.maxWriteNoResponse = 2
        let oversizedNoResp = MobileBluetoothLERequest(operation: "write", sessionID: sid1, serviceUUID: heartRate, characteristicUUID: control, data: Data([1, 2, 3]).base64EncodedString(), withoutResponse: true, timeoutMillis: 2000)
        outcome = nil
        ctrl.perform(oversizedNoResp, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "failed")
        p1.maxWriteNoResponse = 20

        outcome = nil
        let notifyReq = MobileBluetoothLERequest(operation: "read-notifications", durationMillis: 4000, sessionID: sid1, serviceUUID: heartRate, characteristicUUID: measurement, maxNotifications: 2)
        ctrl.perform(notifyReq, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(p1.notifyCalls.count == 1 && p1.notifyCalls[0].1 == true)
        mChar.isNotifying = true
        p1.onUpdateNotificationState?(mChar, true, nil)
        p1.onUpdateValue?(mChar, Data([0x10, 0x44]), nil)
        precondition(outcome == nil)
        p1.onUpdateValue?(mChar, Data([0x10, 0x46]), nil)
        precondition(outcome == nil && p1.notifyCalls.count == 2 && p1.notifyCalls[1].1 == false)
        mChar.isNotifying = false
        p1.onUpdateNotificationState?(mChar, false, nil)
        precondition(outcome?.status == "completed")
        let packets = outcome!.bluetoothLE!.notifications!
        precondition(packets.count == 2 && packets[0].data == Data([0x10, 0x44]).base64EncodedString() && packets[1].timestampNanos > packets[0].timestampNanos)

        outcome = nil
        ctrl.perform(notifyReq, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        mChar.isNotifying = true
        p1.onUpdateNotificationState?(mChar, true, nil)
        timers.last?.fire()
        precondition(outcome == nil && p1.notifyCalls.last?.1 == false)
        mChar.isNotifying = false
        p1.onUpdateNotificationState?(mChar, false, nil)
        precondition(outcome?.status == "completed" && outcome!.bluetoothLE!.notifications!.isEmpty)

        outcome = nil
        let discReq = MobileBluetoothLERequest(operation: "disconnect", sessionID: sid1)
        ctrl.perform(discReq, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "completed" && ctrl.activeSessionCount == 0 && !ctrl.hasSession(sid1))

        outcome = nil
        ctrl.perform(discReq, owner: "s1", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "failed")

        var openSessions: [(String, FakeGattPeripheral)] = []
        for idx in 0..<4 {
            let (px, sx, _, _) = makePeripheral(UUID())
            let devX = scanAndDiscover(px)
            var connRes: MobileServiceResult?
            let owner = idx < 2 ? "ownerA" : "ownerB"
            ctrl.perform(MobileBluetoothLERequest(operation: "connect", deviceID: devX, timeoutMillis: 2000), owner: owner, canApply: true, isForeground: { true }) { connRes = $0 }
            central.onConnect?(px)
            px.onDiscoverServices?(nil)
            for s in px.services { px.onDiscoverCharacteristics?(s, nil) }
            precondition(connRes?.status == "completed")
            openSessions.append((connRes!.bluetoothLE!.sessionID!, px))
            _ = sx
        }
        precondition(ctrl.activeSessionCount == 4)

        let (p5, _, _, _) = makePeripheral(UUID())
        let dev5 = scanAndDiscover(p5)
        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "connect", deviceID: dev5, timeoutMillis: 2000), owner: "ownerB", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "failed")

        ctrl.ownerLost("ownerA")
        precondition(ctrl.activeSessionCount == 2 && !ctrl.hasSession(openSessions[0].0) && ctrl.hasSession(openSessions[2].0))

        ctrl.suspend(preservePermissionPrompt: false)
        precondition(ctrl.activeSessionCount == 0 && !ctrl.hasSession(openSessions[2].0) && !ctrl.hasSession(openSessions[3].0))

        let (pTimeout, sTimeout, _, _) = makePeripheral(UUID())
        let devT = scanAndDiscover(pTimeout)
        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "connect", deviceID: devT, timeoutMillis: 1500), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        timers.last?.fire()
        precondition(outcome?.status == "failed" && ctrl.activeSessionCount == 0)

        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "connect", serviceUUIDs: [heartRate], deviceID: devT, timeoutMillis: 1500), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        central.onConnect?(pTimeout)
        pTimeout.onDiscoverServices?(nil)
        pTimeout.onDiscoverCharacteristics?(sTimeout, nil)
        let sidT = outcome!.bluetoothLE!.sessionID!
        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "read", sessionID: sidT, serviceUUID: heartRate, characteristicUUID: measurement, timeoutMillis: 1000), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        timers.last?.fire()
        precondition(outcome?.status == "failed" && !ctrl.hasSession(sidT))

        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "connect", serviceUUIDs: [heartRate], deviceID: devT, timeoutMillis: 1500), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        central.onConnect?(pTimeout)
        pTimeout.onDiscoverServices?(nil)
        pTimeout.onDiscoverCharacteristics?(sTimeout, nil)
        let sidD = outcome!.bluetoothLE!.sessionID!
        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "read", sessionID: sidD, serviceUUID: heartRate, characteristicUUID: measurement, timeoutMillis: 1000), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        central.onDisconnect?(pTimeout, nil)
        precondition(outcome?.status == "failed" && !ctrl.hasSession(sidD))

        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "connect", serviceUUIDs: [heartRate], deviceID: devT, timeoutMillis: 1500), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        central.onConnect?(pTimeout)
        pTimeout.onDiscoverServices?(nil)
        pTimeout.onDiscoverCharacteristics?(sTimeout, nil)
        let sidReconn = outcome!.bluetoothLE!.sessionID!

        central.asyncDisconnect = true
        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "disconnect", sessionID: sidReconn), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "completed" && ctrl.activeSessionCount == 0)

        let connectsBefore = central.connectedIDs.count
        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "connect", serviceUUIDs: [heartRate], deviceID: devT, timeoutMillis: 1500), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome == nil && central.connectedIDs.count == connectsBefore)
        timers.last?.fire()
        precondition(outcome?.status == "failed" && central.connectedIDs.count == connectsBefore)

        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "connect", serviceUUIDs: [heartRate], deviceID: devT, timeoutMillis: 1500), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome == nil && central.connectedIDs.count == connectsBefore)
        central.onDisconnect?(pTimeout, nil)
        precondition(outcome == nil && central.connectedIDs.count == connectsBefore + 1)
        central.onConnect?(pTimeout)
        pTimeout.onDiscoverServices?(nil)
        pTimeout.onDiscoverCharacteristics?(sTimeout, nil)
        precondition(outcome?.status == "completed" && ctrl.activeSessionCount == 1)
        let sidDrop = outcome!.bluetoothLE!.sessionID!
        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "disconnect", sessionID: sidDrop), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(outcome?.status == "completed")
        central.onDisconnect?(pTimeout, nil)

        central.asyncDisconnect = true
        outcome = nil
        let cancelConnectingToken = ctrl.perform(MobileBluetoothLERequest(operation: "connect", serviceUUIDs: [heartRate], deviceID: devT, timeoutMillis: 1500), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(ctrl.cancel(token: cancelConnectingToken) && outcome?.status == "cancelled")
        pTimeout.isDisconnected = true
        let connectsAfterCancel = central.connectedIDs.count
        outcome = nil
        ctrl.perform(MobileBluetoothLERequest(operation: "connect", serviceUUIDs: [heartRate], deviceID: devT, timeoutMillis: 1500), owner: "ownerC", canApply: true, isForeground: { true }) { outcome = $0 }
        precondition(central.connectedIDs.count == connectsAfterCancel + 1 && central.releasedStaleIDs.contains(pTimeout.identifier))
        pTimeout.isDisconnected = false
        central.onConnect?(pTimeout)
        pTimeout.onDiscoverServices?(nil)
        pTimeout.onDiscoverCharacteristics?(sTimeout, nil)
        precondition(outcome?.status == "completed" && ctrl.activeSessionCount == 1)
        central.asyncDisconnect = false

        weak var evictedPeripheral: FakeGattPeripheral?
        do {
            let (firstEvict, _, _, _) = makePeripheral(UUID())
            evictedPeripheral = firstEvict
            _ = scanAndDiscover(firstEvict)
        }
        precondition(evictedPeripheral != nil)
        for _ in 0..<MobileBluetoothLEBounds.maxKnownDevices {
            let (extra, _, _, _) = makePeripheral(UUID())
            _ = scanAndDiscover(extra)
        }
        precondition(ctrl.knownDeviceCount == MobileBluetoothLEBounds.maxKnownDevices && evictedPeripheral == nil)

        ctrl.dispose()
        precondition(ctrl.activeSessionCount == 0 && central.disposed)
        _ = battery
    }
}
`

func TestNFCWiring(t *testing.T) {
	assertNativeOnlyDispatch(t, "nfc/v1", "if let nfc = request.nfc")
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"nfc/v1": nfcOperations.isEmpty ? "unavailable" : "available"`,
			"|| request.nfc != nil",
			"MobileNFCEnvironment.advertisedOperations",
			"if let nfcController { nfcController.cancel(); return }",
			"private func performNFC(_ request: MobileNFCRequest, token: UUID)",
			"self?.releasePresentingScreenOverrides()",
		},
		"GofastrNative.swift": {
			`operations["nfc/v1"] = ["read-ndef", "write-ndef"]`,
			"if service.nfc != nil { return result.nfc != nil }",
			"if !preservePermissionPrompts { host.foreground.suspendNFC() }",
			"self.host.foreground.suspendNFC()",
			"host.foreground.cancelNFC(for: self)",
		},
		"GofastrForeground.swift": {
			"func suspendNFC()",
			"func cancelNFC(for source: UIViewController)",
		},
		"GofastrServices.swift": {
			"var nfc: MobileNFCRequest? = nil",
			"var nfc: MobileNFCResult? = nil",
			`if let nfc { value["nfc"] = nfc.wire }`,
		},
		"GofastrComponents.swift": {
			`"nfc/v1"`,
			`removeOperations(["write-ndef"], for: "nfc/v1")`,
		},
		"GofastrNFC.swift": {
			"#if canImport(CoreNFC) && os(iOS) && !targetEnvironment(macCatalyst)",
			"import CoreNFC",
			"NFCNDEFReaderSession.readingAvailable",
			"NFCNDEFReaderSession(delegate: self, queue: nil, invalidateAfterFirstRead: false)",
			"ndefReaderSessionErrorZeroLengthMessage",
			"com.apple.developer.nfc.readersession.formats",
			`static let requiredFormat = "TAG"`,
			"NFCReaderUsageDescription",
			"GofastrNFC",
		},
	}, "%s is missing nfc/v1 wiring")
	forbidTokens(t, readSource(t, Sources, "GofastrNFC.swift"), "GofastrNFC.swift must never lock tags", ".writeLock(")
}

//gofastr:ci-uikit
func TestNFCSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	readReq := nativeui.ServiceRequest{
		ID: "nfc-read",
		NFC: &nfc.Request{
			Operation:      nfc.ReadNDEF,
			TimeoutMillis:  5000,
			MaxRecords:     8,
			MaxRecordBytes: 512,
		},
	}
	writeReq := nativeui.ServiceRequest{
		ID: "nfc-write",
		NFC: &nfc.Request{
			Operation:     nfc.WriteNDEF,
			TimeoutMillis: 8000,
			Records: []nfc.Record{
				{Kind: nfc.RecordText, Language: "en-US", Text: "Badge 42"},
				{Kind: nfc.RecordURI, URI: "https://www.example.com/badges/42"},
				{Kind: nfc.RecordMIME, MIMEType: "application/json; charset=utf-8", Payload: []byte(`{"id":42}`)},
				{Kind: nfc.RecordExternal, External: "example.com:badge", Payload: []byte{0x01, 0x02, 0x03}},
			},
		},
	}
	readOut := filepath.Join(dir, "read-result.json")
	emptyReadOut := filepath.Join(dir, "empty-read-result.json")
	writeOut := filepath.Join(dir, "write-result.json")
	runFoundationChecks(t, "nfc-checks", "", nfcSwiftChecks, "nfc checks do not compile", "nfc contract regression", nil,
		writeJSON(t, dir, "read.json", readReq), writeJSON(t, dir, "write.json", writeReq),
		readOut, emptyReadOut, writeOut)

	for _, tc := range []struct {
		name string
		req  nfc.Request
		path string
	}{
		{"read", *readReq.NFC, readOut},
		{"empty-read", *readReq.NFC, emptyReadOut},
		{"write", *writeReq.NFC, writeOut},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			var sr nativeui.ServiceResult
			if err := json.Unmarshal(raw, &sr); err != nil {
				t.Fatalf("decode %s ServiceResult: %v\n%s", tc.name, err, raw)
			}
			if sr.Status != nativeui.EffectCompleted || sr.NFC == nil {
				t.Fatalf("unexpected %s ServiceResult: %+v", tc.name, sr)
			}
			if err := tc.req.Accept(*sr.NFC); err != nil {
				t.Fatalf("Go nfc.Request.Accept rejected Swift %s result: %v\n%s", tc.name, err, raw)
			}
		})
	}
}

const nfcSwiftChecks = `
private final class MockNFCHandle: MobileNFCSessionHandle {
    var invalidated = 0
    var lastErrorMessage: String?
    func invalidate(errorMessage: String?) {
        invalidated += 1
        lastErrorMessage = errorMessage
    }
}

private final class MockNFCProvider: MobileNFCProvider {
    var isAvailable: Bool
    var lastOperation: MobileNFCPreparedOperation?
    var lastFlight: MobileNFCFlight?
    var lastHandle: MockNFCHandle?
    var lastCompletion: ((MobileServiceResult) -> Void)?
    var startCount = 0

    init(isAvailable: Bool) { self.isAvailable = isAvailable }

    func startSession(
        operation: MobileNFCPreparedOperation,
        flight: MobileNFCFlight,
        completion: @escaping (MobileServiceResult) -> Void
    ) -> MobileNFCSessionHandle? {
        guard isAvailable else { return nil }
        startCount += 1
        lastOperation = operation
        lastFlight = flight
        lastCompletion = completion
        let handle = MockNFCHandle()
        lastHandle = handle
        return handle
    }
}

@main
enum NFCChecks {
    static func main() throws {
        let readReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let writeReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        try readReq.validate()
        try writeReq.validate()
        precondition(readReq.nfc?.effectiveTimeoutMillis == 5000 && readReq.nfc?.effectiveMaxRecords == 8 && readReq.nfc?.effectiveMaxRecordBytes == 512)
        let defaultRead = MobileNFCRequest(operation: "read-ndef")
        try defaultRead.validate()
        precondition(defaultRead.effectiveTimeoutMillis == 10_000 && defaultRead.effectiveMaxRecords == 16 && defaultRead.effectiveMaxRecordBytes == 4096)

        for bad in [
            #"{"id":"n","commit":true,"nfc":{"operation":"read-ndef"}}"#,
            #"{"id":"n","nfc":{"operation":"lock-ndef"}}"#,
            #"{"id":"n","nfc":{"operation":"read-ndef","timeoutMillis":-1}}"#,
            #"{"id":"n","nfc":{"operation":"read-ndef","timeoutMillis":30001}}"#,
            #"{"id":"n","nfc":{"operation":"read-ndef","maxRecords":17}}"#,
            #"{"id":"n","nfc":{"operation":"read-ndef","maxRecordBytes":4097}}"#,
            #"{"id":"n","nfc":{"operation":"read-ndef","records":[{"kind":"text","text":"x"}]}}"#,
            #"{"id":"n","nfc":{"operation":"read-ndef","extra":true}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef"}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef","records":[]}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef","maxRecords":1,"records":[{"kind":"text","text":"x"}]}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef","records":[{"kind":"unknown","payload":"AQ=="}]}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef","records":[{"kind":"text","language":"en--US","text":"hi"}]}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef","records":[{"kind":"text","text":"a\u0000b"}]}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef","records":[{"kind":"uri","uri":"https://example.com/has space"}]}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef","records":[{"kind":"mime","mimeType":"not a mime"}]}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef","records":[{"kind":"external","external":"no-colon"}]}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef","records":[{"kind":"mime","mimeType":"application/octet-stream","payload":"not-base64!"}]}}"#,
            #"{"id":"n","nfc":{"operation":"write-ndef","records":[{"kind":"text","text":"x","extra":1}]}}"#
        ] {
            precondition((try? JSONDecoder().decode(MobileServiceRequest.self, from: Data(bad.utf8)).validate()) == nil, "expected rejection for \(bad)")
        }

        let prepared = try MobileNFCCodec.encodeWriteMessage(writeReq.nfc!.records!)
        precondition(prepared.recordCount == 4 && prepared.encodedBytes > 0 && prepared.encodedBytes <= MobileNFCConstants.maxEncodedMessageBytes)
        precondition(prepared.records[1].payload.first == 0x02)
        let roundTripped = try MobileNFCCodec.decodeReadMessage(prepared.records, maxRecords: 8, maxRecordBytes: 512)
        precondition(roundTripped == writeReq.nfc!.records!)

        let quotedSemi = [
            MobileNFCRecord(kind: "mime", mimeType: #"text/plain; name="a;b"; charset = utf-8"#, payload: Data("ok".utf8).base64EncodedString()),
            MobileNFCRecord(kind: "mime", mimeType: "text/plain; filename*= utf-8''report%20one.txt", payload: Data("ok".utf8).base64EncodedString()),
            MobileNFCRecord(kind: "mime", mimeType: #"text/plain; note=""; charset=utf-8;"#, payload: Data("ok".utf8).base64EncodedString())
        ]
        let preparedSemi = try MobileNFCCodec.encodeWriteMessage(quotedSemi)
        let decodedSemi = try MobileNFCCodec.decodeReadMessage(preparedSemi.records, maxRecords: 4, maxRecordBytes: 128)
        precondition(decodedSemi == quotedSemi)
        for badMIME in [#"text/plain; name="unterminated"#, "text/plain; ;a=1", "text/plain; boundary=", #"text/plain; a="1" b="2""#, "text/plain; charset=utf-8; CHARSET=latin1"] {
            precondition(!MobileNFCCodec.isValidMIMEType(badMIME), "expected invalid MIME \(badMIME)")
        }

        var utf16Payload = Data([0x82, 0x65, 0x6E, 0xFF, 0xFE, 0x48, 0x00, 0x69, 0x00])
        let padded = Data([0xAA, 0xBB]) + utf16Payload
        let sliced = padded.subdata(in: 2..<padded.count)
        let mixedRaw: [MobileRawNDEFRecord] = [
            MobileRawNDEFRecord(tnf: .empty, type: Data(), identifier: Data(), payload: Data()),
            MobileRawNDEFRecord(tnf: .wellKnown, type: Data("T".utf8), identifier: Data(), payload: sliced),
            MobileRawNDEFRecord(tnf: .absoluteURI, type: Data("https://example.org/abs".utf8), identifier: Data(), payload: Data()),
            MobileRawNDEFRecord(tnf: .unknown, type: Data(), identifier: Data(), payload: Data([0xDE, 0xAD]))
        ]
        let decodedMixed = try MobileNFCCodec.decodeReadMessage(mixedRaw, maxRecords: 8, maxRecordBytes: 512)
        precondition(decodedMixed.count == 3 && decodedMixed[0].kind == "text" && decodedMixed[0].language == "en" && decodedMixed[0].text == "Hi")
        precondition(decodedMixed[1].kind == "uri" && decodedMixed[1].uri == "https://example.org/abs")
        precondition(decodedMixed[2].kind == "unknown" && decodedMixed[2].payload == Data([0xDE, 0xAD]).base64EncodedString())
        utf16Payload[0] = 0x40
        precondition((try? MobileNFCCodec.decodeReadMessage([MobileRawNDEFRecord(tnf: .wellKnown, type: Data("T".utf8), identifier: Data(), payload: utf16Payload)], maxRecords: 4, maxRecordBytes: 128)) == nil)
        precondition((try? MobileNFCCodec.decodeReadMessage([MobileRawNDEFRecord(tnf: .wellKnown, type: Data("U".utf8), identifier: Data(), payload: Data([0x99]))], maxRecords: 4, maxRecordBytes: 128)) == nil)
        precondition((try? MobileNFCCodec.decodeReadMessage([MobileRawNDEFRecord(tnf: .unchanged, type: Data(), identifier: Data(), payload: Data())], maxRecords: 4, maxRecordBytes: 128)) == nil)
        precondition((try? MobileNFCCodec.decodeReadMessage(prepared.records, maxRecords: 2, maxRecordBytes: 512)) == nil)
        let joinedURI = [MobileNFCRecord(kind: "uri", uri: "https://example.com/\u{1F469}\u{200D}\u{1F4BB}")]
        let decodedJoined = try MobileNFCCodec.decodeReadMessage(MobileNFCCodec.encodeWriteMessage(joinedURI).records, maxRecords: 1, maxRecordBytes: 128)
        precondition(decodedJoined == joinedURI)
        for control in ["\u{7}", "\u{85}"] {
            precondition((try? MobileNFCCodec.encodeWriteMessage([MobileNFCRecord(kind: "uri", uri: "https://example.com/" + control)])) == nil)
            precondition((try? MobileNFCCodec.decodeReadMessage([MobileRawNDEFRecord(tnf: .absoluteURI, type: Data(("https://example.com/" + control).utf8), identifier: Data(), payload: Data())], maxRecords: 1, maxRecordBytes: 128)) == nil)
        }

        let readMIME: (String) -> [MobileNFCRecord]? = { type in
            try? MobileNFCCodec.decodeReadMessage([MobileRawNDEFRecord(tnf: .media, type: Data(type.utf8), identifier: Data(), payload: Data())], maxRecords: 1, maxRecordBytes: 128)
        }
        for foreign in ["text/plain ; charset=utf-8", " text/plain", "application/x%y", "a'b*\u{60}{|}~/c", "text/plain; name=\"caf\u{e9}\"", "text/plain\u{a0};\u{2003}a=1"] {
            precondition(readMIME(foreign) == [MobileNFCRecord(kind: "mime", mimeType: foreign)], "a tag may carry MIME \(foreign)")
            precondition((try? MobileNFCCodec.encodeWriteMessage([MobileNFCRecord(kind: "mime", mimeType: foreign)])) == nil, "the app must not write MIME \(foreign)")
        }
        for malformed in ["text", "text/", "/plain", "text/plain/x", "text /plain", "text/pl\u{e9}", "text/plain; a", "text/plain; a=\u{e9}", "text/plain; a=1 b=2", "text/plain; a=1; A=2", "text/plain; a=\"\u{e9}\"; a=\"e\u{301}\"", "text/plain\u{7}", "text/plain;\ta=1"] {
            precondition(readMIME(malformed) == nil, "malformed MIME \(malformed)")
        }
        precondition((try? MobileNFCCodec.encodeWriteMessage([MobileNFCRecord(kind: "uri", uri: "https://example.com/ \u{301}")])) == nil)

        precondition(MobileNFCOpaqueTagID.derive(from: Data()) == nil)
        let id1 = MobileNFCOpaqueTagID.derive(from: Data([0x04, 0xA1, 0xB2, 0xC3]))!
        let id2 = MobileNFCOpaqueTagID.derive(from: Data([0x04, 0xA1, 0xB2, 0xC3]))!
        precondition(id1 == id2 && id1.hasPrefix("nfc-") && id1.count == 36 && !id1.contains("04a1b2c3"))

        let profileNDEFOnly = Data(#"<?xml version="1.0"?><plist version="1.0"><dict><key>Entitlements</key><dict><key>com.apple.developer.nfc.readersession.formats</key><array><string>NDEF</string></array></dict></dict></plist>"#.utf8)
        let profileWithTag = Data(#"<?xml version="1.0"?><plist version="1.0"><dict><key>Entitlements</key><dict><key>com.apple.developer.nfc.readersession.formats</key><array><string>TAG</string></array></dict></dict></plist>"#.utf8)
        precondition(MobileNFCEnvironment.isEntitlementAllowed(profileData: nil))
        precondition(!MobileNFCEnvironment.isEntitlementAllowed(profileData: profileNDEFOnly))
        precondition(MobileNFCEnvironment.isEntitlementAllowed(profileData: profileWithTag))
        precondition(MobileNFCEnvironment.advertisedOperations(optIn: true, usageDescription: "Scan", hardwareAvailable: true, entitlementAllowed: true) == ["read-ndef", "write-ndef"])
        precondition(MobileNFCEnvironment.advertisedOperations(optIn: false, usageDescription: "Scan", hardwareAvailable: true, entitlementAllowed: true).isEmpty)
        precondition(MobileNFCEnvironment.advertisedOperations(optIn: true, usageDescription: "   ", hardwareAvailable: true, entitlementAllowed: true).isEmpty)
        precondition(MobileNFCEnvironment.advertisedOperations(optIn: true, usageDescription: "Scan", hardwareAvailable: false, entitlementAllowed: true).isEmpty)
        precondition(MobileNFCEnvironment.advertisedOperations(optIn: true, usageDescription: "Scan", hardwareAvailable: true, entitlementAllowed: false).isEmpty)

        var pendingTimeout: (() -> Void)?
        var timeoutCancelled = 0
        let provider = MockNFCProvider(isAvailable: true)
        let controller = MobileNFCController(provider: provider, scheduleTimeout: { _, action in
            pendingTimeout = action
            return { timeoutCancelled += 1 }
        })

        var presentedCount = 0
        var results: [MobileServiceResult] = []
        controller.perform(readReq.nfc!, nativeServices: false, admittedAction: true, isForegroundActive: true, onWillPresent: { presentedCount += 1 }) { results.append($0) }
        precondition(results.last?.status == "unsupported" && presentedCount == 0 && provider.startCount == 0)

        let unavailController = MobileNFCController(provider: MockNFCProvider(isAvailable: false))
        unavailController.perform(readReq.nfc!, nativeServices: true, admittedAction: true, isForegroundActive: true, onWillPresent: { presentedCount += 1 }) { results.append($0) }
        precondition(results.last?.status == "unsupported" && presentedCount == 0)

        controller.perform(readReq.nfc!, nativeServices: true, admittedAction: false, isForegroundActive: true, onWillPresent: { presentedCount += 1 }) { results.append($0) }
        precondition(results.last?.status == "cancelled" && presentedCount == 0 && provider.startCount == 0)

        controller.perform(readReq.nfc!, nativeServices: true, admittedAction: true, isForegroundActive: false, onWillPresent: { presentedCount += 1 }) { results.append($0) }
        precondition(results.last?.status == "cancelled" && presentedCount == 0 && provider.startCount == 0)

        results.removeAll()
        controller.perform(readReq.nfc!, nativeServices: true, admittedAction: true, isForegroundActive: true, onWillPresent: { presentedCount += 1 }) { results.append($0) }
        precondition(presentedCount == 1 && provider.startCount == 1 && controller.isActive)
        var concurrent: MobileServiceResult?
        controller.perform(readReq.nfc!, nativeServices: true, admittedAction: true, isForegroundActive: true) { concurrent = $0 }
        precondition(concurrent?.status == "failed")
        let readCompleted = MobileServiceResult(status: "completed", nfc: MobileNFCResult(tagId: nil, records: decodedMixed))
        provider.lastCompletion?(readCompleted)
        provider.lastCompletion?(MobileServiceResult(status: "failed", message: "late"))
        precondition(results.count == 1 && results[0].status == "completed" && !controller.isActive)
        try Data(results[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[3]))

        results.removeAll()
        controller.perform(readReq.nfc!, nativeServices: true, admittedAction: true, isForegroundActive: true) { results.append($0) }
        provider.lastCompletion?(MobileServiceResult(status: "completed", nfc: MobileNFCResult(tagId: nil, records: [])))
        precondition(results.count == 1 && results[0].status == "completed")
        try Data(results[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[4]))

        results.removeAll()
        controller.perform(writeReq.nfc!, nativeServices: true, admittedAction: true, isForegroundActive: true, onWillPresent: { presentedCount += 1 }) { results.append($0) }
        precondition(presentedCount == 2 && provider.lastOperation == .write(prepared))
        provider.lastCompletion?(MobileServiceResult(status: "completed", nfc: MobileNFCResult(tagId: nil, recordCount: prepared.recordCount, bytesWritten: prepared.encodedBytes, formatted: false)))
        precondition(results.count == 1 && results[0].status == "completed")
        try Data(results[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[5]))

        results.removeAll()
        controller.perform(readReq.nfc!, nativeServices: true, admittedAction: true, isForegroundActive: true) { results.append($0) }
        let timedOutHandle = provider.lastHandle!
        let timedOutFlight = provider.lastFlight!
        pendingTimeout?()
        provider.lastCompletion?(MobileServiceResult(status: "completed", nfc: MobileNFCResult(records: [])))
        precondition(results.count == 1 && results[0].status == "cancelled" && timedOutHandle.invalidated == 1 && timedOutFlight.isRetired)

        results.removeAll()
        controller.perform(writeReq.nfc!, nativeServices: true, admittedAction: true, isForegroundActive: true) { results.append($0) }
        let cancelledHandle = provider.lastHandle!
        let cancelledFlight = provider.lastFlight!
        controller.cancel()
        controller.cancel()
        provider.lastCompletion?(MobileServiceResult(status: "failed"))
        precondition(results.count == 1 && results[0].status == "cancelled" && cancelledHandle.invalidated == 1 && cancelledFlight.isRetired && timeoutCancelled >= 5)

        var downgradeWrite = MobileHelloNegotiation(capabilities: ["nfc/v1": "available"], operations: ["nfc/v1": ["read-ndef", "write-ndef"]])
        precondition(downgradeWrite.downgradeForErrorMessage(#"nativeui: invalid operation "write-ndef" for capability "nfc/v1""#))
        precondition(downgradeWrite.capabilities["nfc/v1"] == "available" && downgradeWrite.operations["nfc/v1"] == ["read-ndef"])
        var downgradeCap = MobileHelloNegotiation(capabilities: ["nfc/v1": "available"], operations: ["nfc/v1": ["read-ndef", "write-ndef"]])
        precondition(downgradeCap.downgradeForErrorMessage(#"nativeui: invalid capability "nfc/v1""#))
        precondition(downgradeCap.capabilities["nfc/v1"] == nil && downgradeCap.operations["nfc/v1"] == nil)
        var legacy = MobileHelloNegotiation(capabilities: ["nfc/v1": "available"], operations: ["nfc/v1": ["read-ndef", "write-ndef"]])
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["nfc/v1"] == nil && legacy.operations.isEmpty)
    }
}
`

func TestMotionWiring(t *testing.T) {
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	forbidTokens(t, runner, "GofastrServiceRunner must keep motion/v1 out of WebView/service runner capabilities", `"motion/v1"`)
	requireTokenMap(t, map[string][]string{
		"GofastrMotion.swift": {
			`static let capability = "motion/v1"`,
			`static let usageDescriptionKey = "NSMotionUsageDescription"`,
			"CMMotionManager",
			"isAccelerometerAvailable",
			"isGyroAvailable",
			"isDeviceMotionAvailable",
			"xMagneticNorthZVertical",
			"CMAltimeter.isRelativeAltitudeAvailable()",
			"CMPedometer.isStepCountingAvailable()",
			"CMAltimeter.authorizationStatus()",
			"CMPedometer.authorizationStatus()",
			"showsDeviceMovementDisplay = false",
			"stopAccelerometerUpdates()",
			"stopGyroUpdates()",
			"stopDeviceMotionUpdates()",
			"stopRelativeAltitudeUpdates()",
			"stopUpdates()",
			"#if canImport(CoreMotion) && os(iOS) && !targetEnvironment(macCatalyst)",
		},
		"GofastrNative.swift": {
			`"motion/v1": motionProvider.availableOperations().isEmpty ? "unavailable" : "available"`,
			`operations["motion/v1"] = ["accelerometer", "gyroscope", "compass"]`,
			"var motionWatch: MobileMotionWatch? = nil",
			"MobileMotionEventRelay(",
			"scene.activationState == .foregroundActive",
			"UIScene.didActivateNotification",
			"host.setMotionActive(self.isMotionSceneActive && host.active && !host.privacyShielded)",
			"host.setMotionActive(false, preservePermissionPrompt: preservePermissionPrompts)",
			"host.setMotionActive(isMotionSceneActive)",
			"motionRelay?.suspend(preservePermissionPrompt: preservePermissionPrompt, invalidateLeases: false)",
			"self.host.stopMotion()",
			"motionRelay?.close()",
		},
		"GofastrComponents.swift": {
			`"motion/v1"`,
			`let candidates = ["steps", "barometer", "compass", "gyroscope", "accelerometer"]`,
		},
	}, "%s is missing motion/v1 wiring")
}

//gofastr:ci-uikit
func TestMotionSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	idleWatch := nativeui.Reply{Version: 1, MotionWatch: &nativeui.MotionWatch{Generation: 1}}
	activeWatch := nativeui.Reply{Version: 1, MotionWatch: &nativeui.MotionWatch{
		Generation: 4, Accelerometer: 2, Gyroscope: 0, Compass: 3, Barometer: 0, Steps: 4,
	}}
	runFoundationChecks(t, "motion-checks", "", motionSwiftChecks, "motion checks do not compile", "motion contract regression", nil,
		writeJSON(t, dir, "idle-watch.json", idleWatch), writeJSON(t, dir, "active-watch.json", activeWatch))
}

const motionSwiftChecks = `
private final class FakeMotionProvider: MobileMotionProvider {
    private let lock = NSLock()
    var advertised: [String] = ["accelerometer", "gyroscope", "compass", "barometer", "steps"]
    var awaitingPermissionOps: Set<String> = []
    var sinks: [String: MobileMotionSampleSink] = [:]
    var startCounts: [String: Int] = [:]
    var stopCounts: [String: Int] = [:]
    var activeOps: Set<String> = []

    func availableOperations() -> [String] { advertised }

    func isAwaitingPermission(operation: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return awaitingPermissionOps.contains(operation)
    }

    private func start(_ op: String, _ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? {
        let token = UUID()
        lock.lock()
        startCounts[op, default: 0] += 1
        activeOps.insert(op)
        sinks[op] = sink
        let captured = token
        lock.unlock()
        var cancelled = false
        return { [weak self] in
            guard let self else { return }
            self.lock.lock()
            guard !cancelled else { self.lock.unlock(); return }
            cancelled = true
            _ = captured
            self.stopCounts[op, default: 0] += 1
            self.activeOps.remove(op)
            self.sinks.removeValue(forKey: op)
            self.lock.unlock()
        }
    }

    func emit(_ op: String, _ sample: [String: Any]) {
        lock.lock()
        let sink = sinks[op]
        lock.unlock()
        sink?(sample)
    }

    func isActive(_ op: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return activeOps.contains(op)
    }

    func observeAccelerometer(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? { start("accelerometer", sink) }
    func observeGyroscope(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? { start("gyroscope", sink) }
    func observeCompass(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? { start("compass", sink) }
    func observeBarometer(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? { start("barometer", sink) }
    func observeSteps(_ sink: @escaping MobileMotionSampleSink) -> MobileMotionCancel? { start("steps", sink) }
}

@main
enum MotionChecks {
    static func main() throws {
        // 1. Decode Go-encoded MotionWatch fixtures inside MobileReply.
        let idleReply = try JSONDecoder().decode(MobileReply.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let activeReply = try JSONDecoder().decode(MobileReply.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        precondition(idleReply.motionWatch == MobileMotionWatch(generation: 1, accelerometer: 0, gyroscope: 0, compass: 0, barometer: 0, steps: 0))
        precondition(activeReply.motionWatch == MobileMotionWatch(generation: 4, accelerometer: 2, gyroscope: 0, compass: 3, barometer: 0, steps: 4))

        // 2. Availability and NSMotionUsageDescription gating (never expose barometer/steps without purpose text).
        let fullHW = MobileMotionAvailability(accelerometer: true, gyroscope: true, compass: true, barometer: true, steps: true)
        precondition(fullHW.operations(hasMotionUsageDescription: false) == ["accelerometer", "gyroscope", "compass"])
        precondition(fullHW.operations(hasMotionUsageDescription: true) == ["accelerometer", "gyroscope", "compass", "barometer", "steps"])
        precondition(MobileMotionAvailability.none.operations(hasMotionUsageDescription: true).isEmpty)
        precondition(!MobileMotionMath.hasMotionUsageDescription(nil))
        precondition(!MobileMotionMath.hasMotionUsageDescription(""))
        precondition(!MobileMotionMath.hasMotionUsageDescription("   \n\t "))
        precondition(MobileMotionMath.hasMotionUsageDescription("Count steps and measure air pressure."))
        let defaultProvider = MobileMotionEnvironment.makeDefaultProvider()
        precondition(defaultProvider.availableOperations().isEmpty)
        precondition(defaultProvider.observeAccelerometer({ _ in }) == nil)

        // 3. Unit conversions, sign conventions, normalization, and invalid-sample rejection.
        let ts: Int64 = 1_000_000_000
        let acc = MobileMotionMath.accelerationPayload(gX: -0.0, gY: 0.0, gZ: -1.0, timestampNanos: ts)!
        precondition((acc["x"] as! Double) == 0.0 && (acc["x"] as! Double).sign == .plus)
        precondition(abs((acc["z"] as! Double) - 9.80665) < 1e-9 && (acc["timestampNanos"] as! Int64) == ts)
        precondition(MobileMotionMath.accelerationPayload(gX: .nan, gY: 0, gZ: 0, timestampNanos: ts) == nil)
        precondition(MobileMotionMath.accelerationPayload(gX: 0, gY: 0, gZ: -1, timestampNanos: 0) == nil)

        let gyro = MobileMotionMath.angularVelocityPayload(x: 0.5, y: -0.0, z: -1.25, timestampNanos: ts)!
        precondition((gyro["x"] as! Double) == 0.5 && (gyro["y"] as! Double) == 0.0 && (gyro["y"] as! Double).sign == .plus && (gyro["z"] as! Double) == -1.25)
        precondition(MobileMotionMath.angularVelocityPayload(x: .infinity, y: 0, z: 0, timestampNanos: ts) == nil)

        precondition(MobileMotionMath.headingPayload(degrees: -1.0, timestampNanos: ts) == nil)
        precondition(MobileMotionMath.headingPayload(degrees: .nan, timestampNanos: ts) == nil)
        precondition((MobileMotionMath.headingPayload(degrees: 360.0, timestampNanos: ts)?["degrees"] as? Double) == 0.0)
        precondition((MobileMotionMath.headingPayload(degrees: 720.5, timestampNanos: ts)?["degrees"] as? Double) == 0.5)

        let pressure = MobileMotionMath.pressurePayload(kilopascals: 101.325, timestampNanos: ts)!
        precondition(abs((pressure["hectopascals"] as! Double) - 1013.25) < 1e-9)
        precondition(MobileMotionMath.pressurePayload(kilopascals: 0.0, timestampNanos: ts) == nil)
        precondition(MobileMotionMath.pressurePayload(kilopascals: -10.0, timestampNanos: ts) == nil)
        precondition(MobileMotionMath.pressurePayload(kilopascals: .nan, timestampNanos: ts) == nil)

        // 4. 50 ms sampling floor and monotonic step accumulator with reset & clamp handling.
        var gate = MobileMotionSampleGate()
        precondition(!gate.accept(timestampNanos: 0))
        precondition(gate.accept(timestampNanos: 100_000_000))
        precondition(!gate.accept(timestampNanos: 100_000_000))
        precondition(!gate.accept(timestampNanos: 149_999_999))
        precondition(gate.accept(timestampNanos: 150_000_000))

        var accum = MobileMotionStepAccumulator()
        precondition(accum.record(rawSteps: -1, timestampNanos: 100_000_000) == nil)
        precondition((accum.record(rawSteps: 3, timestampNanos: 100_000_000)?["steps"] as? Int64) == 3)
        precondition(accum.record(rawSteps: 5, timestampNanos: 120_000_000) == nil) // < 50 ms
        precondition((accum.record(rawSteps: 7, timestampNanos: 160_000_000)?["steps"] as? Int64) == 7)
        precondition((accum.record(rawSteps: 1, timestampNanos: 220_000_000)?["steps"] as? Int64) == 7) // counter reset
        precondition((accum.record(rawSteps: 4, timestampNanos: 280_000_000)?["steps"] as? Int64) == 10)
        precondition((accum.record(rawSteps: MobileMotionConstants.maxSteps + 500, timestampNanos: 340_000_000)?["steps"] as? Int64) == MobileMotionConstants.maxSteps)

        // 5. MobileMotionEventRelay lifecycle, independent leases, coalescing, permission preservation, carried steps, and deinit cleanup.
        func waitUntil(_ condition: () -> Bool) {
            let deadline = Date().addingTimeInterval(5)
            while !condition() {
                precondition(Date() < deadline, "timed out waiting for motion relay state")
                Thread.sleep(forTimeInterval: 0.005)
            }
        }

        let provider = FakeMotionProvider()
        let interestLock = NSLock()
        var interestResponses: [MobileMotionWatch?] = [
            MobileMotionWatch(generation: 1, accelerometer: 0, gyroscope: 0, compass: 0, barometer: 0, steps: 0),
            MobileMotionWatch(generation: 2, accelerometer: 2, gyroscope: 0, compass: 0, barometer: 0, steps: 2),
            MobileMotionWatch(generation: 3, accelerometer: 0, gyroscope: 0, compass: 0, barometer: 0, steps: 2),
        ]
        let releaseBlockedInterest = DispatchSemaphore(value: 0)
        let enteredBlockedInterest = DispatchSemaphore(value: 0)

        let sampleLock = NSLock()
        var deliveredSamples: [[String: Any]] = []
        let sampleSem = DispatchSemaphore(value: 0)
        let firstControlEntered = DispatchSemaphore(value: 0)
        let blockControl = DispatchSemaphore(value: 0)
        var holdFirstControl = false

        let callbackQueue = DispatchQueue(label: "test.motion.callback")
        let waitQueue = DispatchQueue(label: "test.motion.wait")
        let controlQueue = DispatchQueue(label: "test.motion.control")

        let relay = MobileMotionEventRelay(
            connection: "conn-1",
            enabledOperations: ["accelerometer", "steps"],
            provider: provider,
            sendInterest: { _ in
                interestLock.lock()
                let hasNext = !interestResponses.isEmpty
                let next = hasNext ? interestResponses.removeFirst() : nil
                interestLock.unlock()
                if hasNext { return next }
                enteredBlockedInterest.signal()
                _ = releaseBlockedInterest.wait(timeout: .now() + 5)
                interestLock.lock()
                let after = !interestResponses.isEmpty ? interestResponses.removeFirst() : nil
                interestLock.unlock()
                return after
            },
            sendSample: { payload in
                sampleLock.lock()
                let shouldHold = holdFirstControl
                holdFirstControl = false
                sampleLock.unlock()
                if shouldHold {
                    firstControlEntered.signal()
                    _ = blockControl.wait(timeout: .now() + 5)
                }
                sampleLock.lock()
                deliveredSamples.append(payload)
                sampleLock.unlock()
                sampleSem.signal()
            },
            callbackQueue: callbackQueue,
            waitQueue: waitQueue,
            controlQueue: controlQueue
        )

        // Discovery alone starts zero sensors.
        precondition(provider.startCounts.isEmpty && provider.activeOps.isEmpty)

        relay.foreground()
        precondition(enteredBlockedInterest.wait(timeout: .now() + 5) == .success)
        waitUntil { !provider.isActive("accelerometer") && provider.isActive("steps") }

        // After gen 3, accelerometer was started and stopped while steps remained active once.
        precondition(provider.startCounts["accelerometer"] == 1 && provider.stopCounts["accelerometer"] == 1)
        precondition(provider.startCounts["steps"] == 1 && (provider.stopCounts["steps"] ?? 0) == 0)

        // Emit steps=5 on lease 2, wait until it is in-flight on controlQueue, then burst 7 and 9 so only 9 coalesces.
        sampleLock.lock()
        holdFirstControl = true
        sampleLock.unlock()
        provider.emit("steps", ["steps": Int64(5), "timestampNanos": Int64(500_000_000)])
        precondition(firstControlEntered.wait(timeout: .now() + 5) == .success)
        provider.emit("steps", ["steps": Int64(7), "timestampNanos": Int64(600_000_000)])
        provider.emit("steps", ["steps": Int64(9), "timestampNanos": Int64(700_000_000)])
        blockControl.signal()
        precondition(sampleSem.wait(timeout: .now() + 5) == .success)
        precondition(sampleSem.wait(timeout: .now() + 5) == .success)
        controlQueue.sync {}

        sampleLock.lock()
        precondition(deliveredSamples.count == 2)
        let firstSteps = (deliveredSamples[0]["stepCount"] as? [String: Any])?["steps"] as? Int64
        let lastSteps = (deliveredSamples[1]["stepCount"] as? [String: Any])?["steps"] as? Int64
        precondition(firstSteps == 5 && lastSteps == 9)
        sampleLock.unlock()

        // Transient suspend with preservePermissionPrompt=true preserves awaiting permission sensor,
        // stops non-prompting sensors, and foreground() restarts stopped sensors IMMEDIATELY even
        // while the previous motion-interest long poll is still blocked in Go.
        provider.awaitingPermissionOps = ["steps"]
        relay.suspend(preservePermissionPrompt: true)
        precondition(provider.isActive("steps"))
        provider.awaitingPermissionOps = []
        relay.suspend(preservePermissionPrompt: true)
        precondition(!provider.isActive("steps") && provider.stopCounts["steps"] == 1)

        // Reactivate WITHOUT releasing releaseBlockedInterest (simulates Control Center dismissal):
        // steps must restart immediately on lease 2 and carry carriedSteps=9 forward monotonically.
        relay.foreground()
        precondition(provider.isActive("steps") && provider.startCounts["steps"] == 2)
        provider.emit("steps", ["steps": Int64(3), "timestampNanos": Int64(800_000_000)])
        precondition(sampleSem.wait(timeout: .now() + 5) == .success)
        controlQueue.sync {}
        sampleLock.lock()
        let carried = (deliveredSamples.last?["stepCount"] as? [String: Any])?["steps"] as? Int64
        precondition(carried == 12, "expected 9 + 3 = 12 carried steps, got \(String(describing: carried))")
        sampleLock.unlock()

        // Transient suspend where the in-flight poll finishes while suspended (clearing waiting=false):
        // foreground() must still restore the cached watch immediately without waiting for the next poll.
        relay.suspend(preservePermissionPrompt: true)
        precondition(!provider.isActive("steps") && provider.stopCounts["steps"] == 2)
        interestLock.lock()
        interestResponses = [
            MobileMotionWatch(generation: 3, accelerometer: 0, gyroscope: 0, compass: 0, barometer: 0, steps: 2),
        ]
        interestLock.unlock()
        releaseBlockedInterest.signal()
        waitQueue.sync {}
        callbackQueue.sync {}
        precondition(!provider.isActive("steps"))
        relay.foreground()
        precondition(provider.isActive("steps") && provider.startCounts["steps"] == 3)
        precondition(enteredBlockedInterest.wait(timeout: .now() + 5) == .success)

        // Single-scene background on iPad multi-window (preservePermissionPrompt=false, invalidateLeases=false)
        // stops even permission-prompting sensors, yet keeps lastWatch so UIScene.didActivate restores immediately
        // when another scene kept the app foregrounded in Go.
        provider.awaitingPermissionOps = ["steps"]
        relay.suspend(preservePermissionPrompt: false, invalidateLeases: false)
        precondition(!provider.isActive("steps") && provider.stopCounts["steps"] == 3)
        provider.awaitingPermissionOps = []
        relay.foreground()
        precondition(provider.isActive("steps") && provider.startCounts["steps"] == 4)

        // Full app background (stop() -> invalidateLeases=true) clears cached watch and waits for fresh Go demand.
        relay.stop()
        precondition(!provider.isActive("steps") && provider.stopCounts["steps"] == 4)
        relay.foreground()
        precondition(!provider.isActive("steps"), "backgrounded relay must not restart stale pre-background leases")

        // After the pre-background wait unblocks, relay re-polls Go and acquires the fresh lease (5), resetting steps to 0.
        interestLock.lock()
        interestResponses = [
            nil, // stale response for pre-background epoch (ignored; triggers fresh poll)
            MobileMotionWatch(generation: 5, accelerometer: 0, gyroscope: 0, compass: 0, barometer: 0, steps: 5),
        ]
        interestLock.unlock()
        releaseBlockedInterest.signal()
        precondition(enteredBlockedInterest.wait(timeout: .now() + 5) == .success)
        waitUntil { provider.startCounts["steps"] == 5 && provider.isActive("steps") }
        provider.emit("steps", ["steps": Int64(2), "timestampNanos": Int64(900_000_000)])
        precondition(sampleSem.wait(timeout: .now() + 5) == .success)
        controlQueue.sync {}
        sampleLock.lock()
        let resetSteps = (deliveredSamples.last?["stepCount"] as? [String: Any])?["steps"] as? Int64
        precondition(resetSteps == 2, "expected fresh lease to reset steps to 2, got \(String(describing: resetSteps))")
        sampleLock.unlock()

        // Close stops all sensors and prevents restart.
        relay.close()
        releaseBlockedInterest.signal()
        precondition(!provider.isActive("steps") && provider.activeOps.isEmpty)
        relay.foreground()
        callbackQueue.sync {}
        precondition(provider.activeOps.isEmpty)

        // Deallocating a live relay stops active sensors.
        let scopedProvider = FakeMotionProvider()
        let scopedBlocked = DispatchSemaphore(value: 0)
        let scopedRelease = DispatchSemaphore(value: 0)
        let scopedWaitQueue = DispatchQueue(label: "test.motion.scoped.wait")
        let scopedCallbackQueue = DispatchQueue(label: "test.motion.scoped.cb")
        do {
            var sentOnce = false
            let scoped = MobileMotionEventRelay(
                connection: "conn-deinit",
                enabledOperations: ["accelerometer"],
                provider: scopedProvider,
                sendInterest: { _ in
                    if !sentOnce {
                        sentOnce = true
                        return MobileMotionWatch(generation: 1, accelerometer: 1, gyroscope: 0, compass: 0, barometer: 0, steps: 0)
                    }
                    scopedBlocked.signal()
                    _ = scopedRelease.wait(timeout: .now() + 5)
                    return MobileMotionWatch(generation: 1, accelerometer: 1, gyroscope: 0, compass: 0, barometer: 0, steps: 0)
                },
                sendSample: { _ in },
                callbackQueue: scopedCallbackQueue,
                waitQueue: scopedWaitQueue,
                controlQueue: DispatchQueue(label: "test.motion.scoped.ctrl")
            )
            scoped.foreground()
            precondition(scopedBlocked.wait(timeout: .now() + 5) == .success)
            waitUntil { scopedProvider.isActive("accelerometer") }
        }
        scopedRelease.signal()
        scopedWaitQueue.sync {}
        scopedCallbackQueue.sync {}
        precondition(!scopedProvider.isActive("accelerometer") && scopedProvider.stopCounts["accelerometer"] == 1)

        // 6. MobileHelloNegotiation selective downgrade for motion/v1.
        var stripSteps = MobileHelloNegotiation(
            capabilities: ["navigation/v1": "available", "motion/v1": "available"],
            operations: ["motion/v1": ["accelerometer", "gyroscope", "compass", "barometer", "steps"]]
        )
        precondition(stripSteps.downgradeForErrorMessage(#"nativeui: invalid operation "steps" for capability "motion/v1""#))
        precondition(stripSteps.capabilities["motion/v1"] == "available")
        precondition(stripSteps.operations["motion/v1"] == ["accelerometer", "gyroscope", "compass", "barometer"])

        var stripGeneric = MobileHelloNegotiation(
            capabilities: ["motion/v1": "available"],
            operations: ["motion/v1": ["accelerometer", "steps"]]
        )
        precondition(stripGeneric.downgradeForErrorMessage(#"nativeui: invalid operation for capability "motion/v1""#))
        precondition(stripGeneric.capabilities["motion/v1"] == "available" && stripGeneric.operations["motion/v1"] == ["accelerometer"])

        var stripSole = MobileHelloNegotiation(
            capabilities: ["motion/v1": "available"],
            operations: ["motion/v1": ["steps"]]
        )
        precondition(stripSole.downgradeForErrorMessage(#"nativeui: invalid operation "steps" for capability "motion/v1""#))
        precondition(stripSole.capabilities["motion/v1"] == nil && stripSole.operations["motion/v1"] == nil)

        var stripCap = MobileHelloNegotiation(
            capabilities: ["navigation/v1": "available", "motion/v1": "available"],
            operations: ["motion/v1": ["accelerometer", "compass"]]
        )
        precondition(stripCap.downgradeForErrorMessage(#"nativeui: invalid capability "motion/v1""#))
        precondition(stripCap.capabilities["motion/v1"] == nil && stripCap.operations["motion/v1"] == nil)

        var legacy = MobileHelloNegotiation(
            capabilities: ["navigation/v1": "available", "motion/v1": "available"],
            operations: ["motion/v1": ["accelerometer", "gyroscope", "compass"]]
        )
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["motion/v1"] == nil && legacy.operations.isEmpty)
    }
}
`

func TestRepeatingNotificationsWiring(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"repeating-notifications/v1": "available"`,
			`!(notification.repeat ?? "").isEmpty`,
		},
		"GofastrServices.swift": {
			`func repeatInterval() throws -> MobileNotificationRepeat?`,
			`_ = try repeatInterval()`,
		},
		"GofastrNotifications.swift": {
			`enum MobileNotificationRepeat: String, Equatable`,
			`static let minimumTimeInterval: TimeInterval = 60`,
			`static func trigger(for request: MobileNotificationRequest`,
			`UNCalendarNotificationTrigger(dateMatching: components, repeats: true)`,
			`var activeRepeating: [String] = []`,
		},
		"GofastrComponents.swift": {`"repeating-notifications/v1"`},
	}, "%s is missing repeating-notifications wiring")
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	_, sharedCaps, ok := strings.Cut(runner, "public static func capabilities()")
	sharedCaps, _, _ = strings.Cut(sharedCaps, "public func perform(")
	if !ok || strings.Contains(sharedCaps, `"repeating-notifications/v1"`) {
		t.Fatal("shared WebView capabilities() must not advertise repeating-notifications/v1")
	}
}

//gofastr:ci-uikit
func TestRepeatingNotificationsSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	actions := []notifications.Action{
		{ID: "open", Label: "Open", Route: "/notes/1"},
		{ID: "reply", Label: "Reply", Route: "/notes/1", Reply: &notifications.ReplyInput{Placeholder: "Write a reply", MaxBytes: 64}},
	}
	bundle := map[string]nativeui.ServiceRequest{
		"daily": {ID: "rem-daily", Notification: &notifications.Request{
			Operation: notifications.Schedule, Identifier: "notes:repeat-1", Title: "Daily review", Body: "Check notes",
			Route: "/notes/1", Date: "2030-05-13", Time: "09:00", Repeat: notifications.RepeatEvery24Hours, Actions: actions,
		}},
		"weekly": {ID: "rem-weekly", Notification: &notifications.Request{
			Operation: notifications.Schedule, Identifier: "notes:repeat-1", Title: "Weekly review", Body: "Check weekly notes",
			Route: "/notes/1", Date: "2030-05-15", Time: "09:00", Repeat: notifications.RepeatEvery7Days, Actions: actions,
		}},
		"oneshot": {ID: "rem-once", Notification: &notifications.Request{
			Operation: notifications.Schedule, Identifier: "notes:repeat-1", Title: "One-shot review", Body: "Final check",
			Route: "/notes/1", Date: "2030-05-20", Time: "09:00", Actions: actions,
		}},
		"cancel": {ID: "rem-cancel", Notification: &notifications.Request{Operation: notifications.Cancel, Identifier: "notes:repeat-1"}},
		"status": {ID: "rem-status", Notification: &notifications.Request{Operation: notifications.Status, Identifier: "notes:repeat-1"}},
	}
	runFoundationChecks(t, "repeating-notifications-checks", "import UserNotifications\n", repeatingNotificationsSwiftChecks,
		"repeating-notifications checks do not compile", "repeating-notifications contract regression", nil,
		writeJSON(t, dir, "bundle.json", bundle))
}

const repeatingNotificationsSwiftChecks = `
final class RepeatingFakeCenter: MobileNotificationCenter {
    private let lock = NSLock()
    var authCalls = 0
    var categories: Set<UNNotificationCategory> = []
    var pending: [String: UNNotificationRequest] = [:]
    var removedDelivered: [[String]] = []
    var removedPending: [[String]] = []
    var addError: Error?
    func requestAuthorization(includeBadge: Bool, completion: @escaping (Bool, Error?) -> Void) {
        lock.lock(); authCalls += 1; lock.unlock()
        completion(true, nil)
    }
    func getNotificationSettings(completion: @escaping (MobileNotificationSettings) -> Void) {
        completion(MobileNotificationSettings(authorizationStatus: .authorized, badgeSetting: .enabled))
    }
    func getPendingNotificationRequestIdentifiers(completion: @escaping ([String]) -> Void) {
        lock.lock(); let ids = Array(pending.keys); lock.unlock()
        completion(ids)
    }
    func getNotificationCategories(completion: @escaping (Set<UNNotificationCategory>) -> Void) {
        lock.lock(); let snap = categories; lock.unlock()
        completion(snap)
    }
    func setNotificationCategories(_ categories: Set<UNNotificationCategory>) {
        lock.lock(); self.categories = categories; lock.unlock()
    }
    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void) {
        lock.lock()
        let err = addError
        if err == nil { pending[request.identifier] = request }
        lock.unlock()
        completion(err)
    }
    func removePendingNotificationRequests(withIdentifiers identifiers: [String]) {
        lock.lock()
        removedPending.append(identifiers)
        for id in identifiers { pending.removeValue(forKey: id) }
        lock.unlock()
    }
    func removeDeliveredNotifications(withIdentifiers identifiers: [String]) {
        lock.lock(); removedDelivered.append(identifiers); lock.unlock()
    }
}

@main
enum RepeatingNotificationsChecks {
    static func awaitMain<T>(_ work: (@escaping (T) -> Void) -> Void) -> T {
        var output: T?
        work { output = $0 }
        let deadline = Date().addingTimeInterval(5)
        while output == nil && Date() < deadline {
            RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01))
        }
        precondition(output != nil, "timed out waiting for main callback")
        return output!
    }

    static func utcDate(_ y: Int, _ m: Int, _ d: Int, _ h: Int, _ min: Int, _ s: Int = 0) -> Date {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(secondsFromGMT: 0)!
        return cal.date(from: DateComponents(timeZone: cal.timeZone, year: y, month: m, day: d, hour: h, minute: min, second: s))!
    }

    static func main() throws {
        let bundle = try JSONDecoder().decode([String: MobileServiceRequest].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let daily = bundle["daily"]!.notification!
        let weekly = bundle["weekly"]!.notification!
        let oneshot = bundle["oneshot"]!.notification!
        let cancelReq = bundle["cancel"]!.notification!
        let statusReq = bundle["status"]!.notification!
        try daily.validate()
        try weekly.validate()
        try oneshot.validate()
        try cancelReq.validate()
        try statusReq.validate()

        precondition(MobileNotificationRepeat.minimumTimeInterval == 60)
        precondition(MobileNotificationRepeat.every24Hours.intervalSeconds == 86_400 && MobileNotificationRepeat.every24Hours.isValidTimeInterval)
        precondition(MobileNotificationRepeat.every7Days.intervalSeconds == 604_800 && MobileNotificationRepeat.every7Days.isValidTimeInterval)

        for bad in ["every-minute", "every-30-seconds", "daily", " "] {
            var req = daily; req.repeat = bad
            do {
                try req.validate()
                preconditionFailure("accepted unsupported repeat \(bad)")
            } catch let failure as MobileServiceFailure {
                precondition(failure == .unsupported, "expected unsupported for \(bad)")
            }
        }
        for op in ["cancel", "status"] {
            let bad = MobileNotificationRequest(operation: op, identifier: "notes:1", title: nil, body: nil, route: nil, date: nil, time: nil, repeat: "every-24-hours")
            precondition((try? bad.validate()) == nil, "\(op) must reject repeat")
        }

        let utc = TimeZone(secondsFromGMT: 0)!
        let mon08 = utcDate(2030, 5, 13, 8, 0)
        let mon10 = utcDate(2030, 5, 13, 10, 0)

        let tDailySameDay = try MobileNotificationBuilder.trigger(for: daily, now: mon08, timeZone: utc)
        precondition(tDailySameDay.repeats)
        precondition(tDailySameDay.dateComponents.year == nil && tDailySameDay.dateComponents.month == nil && tDailySameDay.dateComponents.day == nil && tDailySameDay.dateComponents.weekday == nil)
        precondition(tDailySameDay.dateComponents.hour == 9 && tDailySameDay.dateComponents.minute == 0 && tDailySameDay.dateComponents.second == 0)

        let dailyNextDay = MobileNotificationRequest(operation: "schedule", identifier: daily.identifier, title: daily.title, body: daily.body, route: daily.route, date: "2030-05-14", time: "09:00", repeat: "every-24-hours")
        let tDailyNext = try MobileNotificationBuilder.trigger(for: dailyNextDay, now: mon10, timeZone: utc)
        precondition(tDailyNext.repeats && tDailyNext.dateComponents.hour == 9 && tDailyNext.dateComponents.minute == 0 && tDailyNext.dateComponents.second == 0)

        let dailyExact24 = MobileNotificationRequest(operation: "schedule", identifier: daily.identifier, title: daily.title, body: daily.body, route: daily.route, date: "2030-05-14", time: "08:00", repeat: "every-24-hours")
        let tDailyExact24 = try MobileNotificationBuilder.trigger(for: dailyExact24, now: mon08, timeZone: utc)
        precondition(tDailyExact24.repeats && tDailyExact24.dateComponents.hour == 8 && tDailyExact24.dateComponents.minute == 0)

        do {
            _ = try MobileNotificationBuilder.trigger(for: dailyNextDay, now: mon08, timeZone: utc)
            preconditionFailure("delayed daily start must fail")
        } catch let err as MobileNotificationTriggerError {
            precondition(err == .delayedRepeatingStart)
        }

        let tWeeklyWed = try MobileNotificationBuilder.trigger(for: weekly, now: mon08, timeZone: utc)
        precondition(tWeeklyWed.repeats)
        precondition(tWeeklyWed.dateComponents.year == nil && tWeeklyWed.dateComponents.month == nil && tWeeklyWed.dateComponents.day == nil)
        precondition(tWeeklyWed.dateComponents.weekday == 4 && tWeeklyWed.dateComponents.hour == 9 && tWeeklyWed.dateComponents.minute == 0 && tWeeklyWed.dateComponents.second == 0)

        let weeklyNextMon = MobileNotificationRequest(operation: "schedule", identifier: weekly.identifier, title: weekly.title, body: weekly.body, route: weekly.route, date: "2030-05-20", time: "09:00", repeat: "every-7-days")
        let tWeeklyWrap = try MobileNotificationBuilder.trigger(for: weeklyNextMon, now: mon10, timeZone: utc)
        precondition(tWeeklyWrap.repeats && tWeeklyWrap.dateComponents.weekday == 2 && tWeeklyWrap.dateComponents.hour == 9)

        do {
            _ = try MobileNotificationBuilder.trigger(for: weeklyNextMon, now: mon08, timeZone: utc)
            preconditionFailure("delayed weekly start must fail")
        } catch let err as MobileNotificationTriggerError {
            precondition(err == .delayedRepeatingStart)
        }

        let tOneShot = try MobileNotificationBuilder.trigger(for: oneshot, now: mon08, timeZone: utc)
        precondition(!tOneShot.repeats && tOneShot.dateComponents.year == 2030 && tOneShot.dateComponents.month == 5 && tOneShot.dateComponents.day == 20)

        let ny = TimeZone(identifier: "America/New_York")!
        var nyCal = Calendar(identifier: .gregorian); nyCal.timeZone = ny
        let springNow = nyCal.date(from: DateComponents(timeZone: ny, year: 2030, month: 3, day: 9, hour: 23, minute: 0))!
        let springGap = MobileNotificationRequest(operation: "schedule", identifier: "dst:gap", title: "DST", body: nil, route: "/notes/1", date: "2030-03-10", time: "02:30", repeat: "every-24-hours")
        do {
            _ = try MobileNotificationBuilder.trigger(for: springGap, now: springNow, timeZone: ny)
            preconditionFailure("nonexistent spring-forward time must fail")
        } catch let err as MobileNotificationTriggerError {
            precondition(err == .invalidSchedule)
        }
        let fallNow = nyCal.date(from: DateComponents(timeZone: ny, year: 2030, month: 11, day: 3, hour: 0, minute: 30))!
        let fallReq = MobileNotificationRequest(operation: "schedule", identifier: "dst:fall", title: "DST Fall", body: nil, route: "/notes/1", date: "2030-11-03", time: "01:30", repeat: "every-24-hours")
        let tFall = try MobileNotificationBuilder.trigger(for: fallReq, now: fallNow, timeZone: ny)
        precondition(tFall.repeats && tFall.dateComponents.hour == 1 && tFall.dateComponents.minute == 30 && tFall.dateComponents.second == 0)

        let workDir = FileManager.default.temporaryDirectory.appendingPathComponent("gofastr-repeat-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: workDir) }
        let storeDir = workDir.appendingPathComponent("store", isDirectory: true)
        try FileManager.default.createDirectory(at: storeDir, withIntermediateDirectories: true)
        let legacyClaims = Data(#"{"activeOrder":["legacy:1"],"activeTokens":{"legacy:1":"legacy-tok"},"claimed":[]}"#.utf8)
        try legacyClaims.write(to: storeDir.appendingPathComponent("claims.json"))

        let store = MobileNotificationReplyStore(directory: storeDir)
        let legacyKey = MobileNotificationReplyStore.claimKey(requestIdentifier: "gofastr.notification.legacy:1", deliveryDate: mon08, token: "legacy-tok", actionID: "open")
        precondition(store.claimDelivery(identifier: "legacy:1", token: "legacy-tok", claimKey: legacyKey) == .claimed)
        let legacyKey2 = MobileNotificationReplyStore.claimKey(requestIdentifier: "gofastr.notification.legacy:1", deliveryDate: mon10, token: "legacy-tok", actionID: "open")
        precondition(store.claimDelivery(identifier: "legacy:1", token: "legacy-tok", claimKey: legacyKey2) == .staleOrDuplicate)

        let center = RepeatingFakeCenter()
        let hostCat = UNNotificationCategory(identifier: "host.keep", actions: [], intentIdentifiers: [], options: [])
        center.categories = [hostCat]
        var tokenSeq = 0
        let coordinator = MobileNotificationCoordinator(center: center, store: store, tokenFactory: {
            tokenSeq += 1
            return "rep-tok-\(tokenSeq)"
        })

        let rDelayed: MobileServiceResult = awaitMain { done in
            coordinator.schedule(dailyNextDay, now: { mon08 }, timeZone: utc, completion: done)
        }
        precondition(rDelayed.status == "unsupported" && center.authCalls == 0 && center.pending.isEmpty)

        let rDaily: MobileServiceResult = awaitMain { done in
            coordinator.schedule(daily, now: { mon08 }, timeZone: utc, completion: done)
        }
        precondition(rDaily.status == "completed" && rDaily.identifier == daily.identifier && center.authCalls == 1)
        let reqDaily = center.pending["gofastr.notification.notes:repeat-1"]!
        let trigDaily = reqDaily.trigger as! UNCalendarNotificationTrigger
        precondition(trigDaily.repeats && trigDaily.dateComponents.hour == 9 && trigDaily.dateComponents.weekday == nil)

        let authBeforeStatus = center.authCalls
        let statusAfterDaily: (UNAuthorizationStatus, Bool) = awaitMain { done in
            coordinator.status(daily.identifier) { done(($0, $1)) }
        }
        precondition(statusAfterDaily.0 == .authorized && statusAfterDaily.1 && center.authCalls == authBeforeStatus)

        let occ1 = utcDate(2030, 5, 13, 9, 0)
        let occ2 = utcDate(2030, 5, 14, 9, 0)
        let occ3 = utcDate(2030, 5, 15, 9, 0)
        let out1: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: reqDaily.identifier, deliveryDate: occ1,
                actionIdentifier: "gofastr.notification.action.reply", userText: "Day 1", userInfo: reqDaily.content.userInfo, completion: done)
        }
        precondition(out1 == .handledReply(MobileNotificationReply(identifier: daily.identifier, actionId: "reply", route: "/notes/1", text: "Day 1")))
        let dup1: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: reqDaily.identifier, deliveryDate: occ1,
                actionIdentifier: "gofastr.notification.action.reply", userText: "Day 1 dup", userInfo: reqDaily.content.userInfo, completion: done)
        }
        precondition(dup1 == .staleOrDuplicate)
        let otherActionSameOcc: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: reqDaily.identifier, deliveryDate: occ1,
                actionIdentifier: "gofastr.notification.action.open", userText: nil, userInfo: reqDaily.content.userInfo, completion: done)
        }
        precondition(otherActionSameOcc == .staleOrDuplicate)
        precondition(center.pending["gofastr.notification.notes:repeat-1"] != nil)

        let out2: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: reqDaily.identifier, deliveryDate: occ2,
                actionIdentifier: "gofastr.notification.action.reply", userText: "Day 2", userInfo: reqDaily.content.userInfo, completion: done)
        }
        precondition(out2 == .handledReply(MobileNotificationReply(identifier: daily.identifier, actionId: "reply", route: "/notes/1", text: "Day 2")))
        let out3: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: reqDaily.identifier, deliveryDate: occ3,
                actionIdentifier: "gofastr.notification.action.open", userText: nil, userInfo: reqDaily.content.userInfo, completion: done)
        }
        precondition(out3 == .handledAction(route: "/notes/1"))

        let rWeekly: MobileServiceResult = awaitMain { done in
            coordinator.schedule(weekly, now: { mon08 }, timeZone: utc, completion: done)
        }
        precondition(rWeekly.status == "completed")
        let reqWeekly = center.pending["gofastr.notification.notes:repeat-1"]!
        let trigWeekly = reqWeekly.trigger as! UNCalendarNotificationTrigger
        precondition(trigWeekly.repeats && trigWeekly.dateComponents.weekday == 4)

        let staleOldDaily: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: reqDaily.identifier, deliveryDate: utcDate(2030, 5, 16, 9, 0),
                actionIdentifier: "gofastr.notification.action.open", userText: nil, userInfo: reqDaily.content.userInfo, completion: done)
        }
        precondition(staleOldDaily == .staleOrDuplicate)

        center.addError = NSError(domain: "test", code: 7)
        let rFailedReplace: MobileServiceResult = awaitMain { done in
            coordinator.schedule(oneshot, now: { mon08 }, timeZone: utc, completion: done)
        }
        center.addError = nil
        precondition(rFailedReplace.status == "failed")
        let stillWeekly = center.pending["gofastr.notification.notes:repeat-1"]!
        precondition((stillWeekly.trigger as! UNCalendarNotificationTrigger).repeats)
        let outWeeklyAfterFailedReplace: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: reqWeekly.identifier, deliveryDate: utcDate(2030, 5, 15, 9, 0),
                actionIdentifier: "gofastr.notification.action.open", userText: nil, userInfo: reqWeekly.content.userInfo, completion: done)
        }
        precondition(outWeeklyAfterFailedReplace == .handledAction(route: "/notes/1"))

        let rOneShot: MobileServiceResult = awaitMain { done in
            coordinator.schedule(oneshot, now: { mon08 }, timeZone: utc, completion: done)
        }
        precondition(rOneShot.status == "completed")
        let reqOneShot = center.pending["gofastr.notification.notes:repeat-1"]!
        precondition(!(reqOneShot.trigger as! UNCalendarNotificationTrigger).repeats)
        let oneShot1: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: reqOneShot.identifier, deliveryDate: utcDate(2030, 5, 20, 9, 0),
                actionIdentifier: "gofastr.notification.action.open", userText: nil, userInfo: reqOneShot.content.userInfo, completion: done)
        }
        precondition(oneShot1 == .handledAction(route: "/notes/1"))
        let oneShot2: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: reqOneShot.identifier, deliveryDate: utcDate(2030, 5, 21, 9, 0),
                actionIdentifier: "gofastr.notification.action.open", userText: nil, userInfo: reqOneShot.content.userInfo, completion: done)
        }
        precondition(oneShot2 == .staleOrDuplicate)

        let rRescheduleWeekly: MobileServiceResult = awaitMain { done in
            coordinator.schedule(weekly, now: { mon08 }, timeZone: utc, completion: done)
        }
        precondition(rRescheduleWeekly.status == "completed")
        let reqBeforeCancel = center.pending["gofastr.notification.notes:repeat-1"]!
        let _: Void = awaitMain { done in coordinator.cancel(weekly.identifier) { done(()) } }
        precondition(center.pending["gofastr.notification.notes:repeat-1"] == nil)
        precondition(center.categories.contains(where: { $0.identifier == "host.keep" }))
        precondition(!center.categories.contains(where: { $0.identifier == "gofastr.notification.category.notes:repeat-1" }))
        let statusAfterCancel: (UNAuthorizationStatus, Bool) = awaitMain { done in
            coordinator.status(weekly.identifier) { done(($0, $1)) }
        }
        precondition(!statusAfterCancel.1)
        let afterCancel: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: reqBeforeCancel.identifier, deliveryDate: utcDate(2030, 5, 22, 9, 0),
                actionIdentifier: "gofastr.notification.action.open", userText: nil, userInfo: reqBeforeCancel.content.userInfo, completion: done)
        }
        precondition(afterCancel == .staleOrDuplicate)

        var oldGo = MobileHelloNegotiation(
            capabilities: ["notifications/v1": "available", "repeating-notifications/v1": "available", "notification-actions/v1": "available"],
            operations: ["notifications/v1": ["status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"]]
        )
        precondition(oldGo.downgradeForErrorMessage(#"nativeui: invalid capability "repeating-notifications/v1""#))
        precondition(oldGo.capabilities["repeating-notifications/v1"] == nil)
        precondition(oldGo.capabilities["notifications/v1"] == "available" && oldGo.capabilities["notification-actions/v1"] == "available")
        var legacy = MobileHelloNegotiation(
            capabilities: ["notifications/v1": "available", "repeating-notifications/v1": "available"],
            operations: ["notifications/v1": ["status", "schedule", "cancel"]]
        )
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["repeating-notifications/v1"] == nil && legacy.capabilities["notifications/v1"] == "available")
    }
}
`

func TestMediaControlsWiring(t *testing.T) {
	assertNativeOnlyDispatch(t, "media-controls/v1", "if let mediaControls = request.mediaControls")
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"media-controls/v1": "available"`,
			"|| request.mediaControls != nil",
			"MobileMediaControlsEnvironment.supportsBackgroundAudio",
		},
		"GofastrNative.swift": {
			`operations["media-controls/v1"] = ["publish", "clear", "observe-controls"]`,
			"MobileMediaControlsEventRelay(",
			"host.stopMediaControls()",
			"host.mediaControls.handleDidEnterBackground()",
			"host.mediaControls.handleWillEnterForeground()",
			"host.mediaControls.handleSceneDidDisconnect()",
			"UIScene.willEnterForegroundNotification",
			"UIScene.didActivateNotification",
			"var mediaControlsController: MobileMediaControlsController { host.mediaControls }",
		},
		"GofastrMediaControls.swift": {
			"MPNowPlayingInfoCenter.default()",
			"MPRemoteCommandCenter.shared()",
			"changePlaybackPositionCommand",
			"togglePlayPauseCommand",
			"removeTarget(token)",
			"UIBackgroundModes",
		},
		"GofastrComponents.swift": {`"media-controls/v1"`},
	}, "%s is missing media-controls wiring")
}

//gofastr:ci-uikit
func TestMediaControlsSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	pubReq := nativeui.ServiceRequest{ID: "media", MediaControls: &mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Episode 1", Artist: "Host", Album: "Series",
		State: mediacontrols.StatePlaying, PositionMillis: 5000, DurationMillis: 120000, PlaybackRate: 1.0,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionSeek},
	}}
	clearReq := nativeui.ServiceRequest{ID: "media", MediaControls: &mediacontrols.Request{Operation: mediacontrols.Clear}}
	runFoundationChecks(t, "media-controls-checks", "", mediaControlsSwiftChecks, "media-controls checks do not compile", "media-controls contract regression", nil,
		writeJSON(t, dir, "publish.json", pubReq), writeJSON(t, dir, "clear.json", clearReq))
}

const mediaControlsSwiftChecks = `
final class FakeMediaControlsBackend: MobileMediaControlsBackend {
    var snapshots: [MobileMediaControlsSnapshot] = []
    var handlers: [(String, Int64?) -> Void] = []
    var clearCount = 0

    func publish(_ snapshot: MobileMediaControlsSnapshot, onCommand: @escaping (String, Int64?) -> Void) {
        snapshots.append(snapshot)
        handlers.append(onCommand)
    }

    func clear() {
        clearCount += 1
    }
}

@main
enum MediaControlsChecks {
    static func main() throws {
        let pubReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let clearReq = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        try pubReq.validate()
        try clearReq.validate()

        let longTitle = String(repeating: "a", count: 129)
        for bad in [
            #"{"id":"media","mediaControls":{"operation":"publish","title":"   ","state":"playing","playbackRate":1.0}}"#,
            #"{"id":"media","mediaControls":{"operation":"publish","title":"bad\ntitle","state":"playing","playbackRate":1.0}}"#,
            #"{"id":"media","mediaControls":{"operation":"publish","title":""# + longTitle + #"","state":"playing","playbackRate":1.0}}"#,
            #"{"id":"media","mediaControls":{"operation":"publish","title":"Ok","state":"playing","playbackRate":0.0}}"#,
            #"{"id":"media","mediaControls":{"operation":"publish","title":"Ok","state":"playing","playbackRate":5.0}}"#,
            #"{"id":"media","mediaControls":{"operation":"publish","title":"Ok","state":"paused","playbackRate":1.0}}"#,
            #"{"id":"media","mediaControls":{"operation":"publish","title":"Ok","state":"playing","playbackRate":1.0,"positionMillis":200,"durationMillis":100}}"#,
            #"{"id":"media","mediaControls":{"operation":"publish","title":"Ok","state":"playing","playbackRate":1.0,"allowedActions":["play","play"]}}"#,
            #"{"id":"media","mediaControls":{"operation":"publish","title":"Ok","state":"playing","playbackRate":1.0,"allowedActions":["rewind"]}}"#,
            #"{"id":"media","mediaControls":{"operation":"clear","title":"extra"}}"#,
            #"{"id":"media","mediaControls":{"operation":"clear","backgroundAudio":true}}"#,
            #"{"id":"media","mediaControls":{"operation":"bogus"}}"#,
            #"{"id":"media","commit":true,"mediaControls":{"operation":"clear"}}"#
        ] {
            precondition((try? JSONDecoder().decode(MobileServiceRequest.self, from: Data(bad.utf8)).validate()) == nil, "expected rejection for \(bad)")
        }

        precondition(!MobileMediaControlsController.supportsBackgroundAudio(infoDictionary: nil))
        precondition(!MobileMediaControlsController.supportsBackgroundAudio(infoDictionary: ["UIBackgroundModes": ["fetch"]]))
        precondition(MobileMediaControlsController.supportsBackgroundAudio(infoDictionary: ["UIBackgroundModes": ["fetch", "audio"]]))

        precondition(MobileMediaControlsController.seekMillis(fromSeconds: -0.1) == nil)
        precondition(MobileMediaControlsController.seekMillis(fromSeconds: .nan) == nil)
        precondition(MobileMediaControlsController.seekMillis(fromSeconds: .infinity) == nil)
        precondition(MobileMediaControlsController.seekMillis(fromSeconds: 1e20) == nil)
        precondition(MobileMediaControlsController.seekMillis(fromSeconds: 12.3456) == 12346)

        let playToggle = MobileMediaControlsSnapshot(title: "T", artist: "", album: "", state: "playing", positionMillis: 0, durationMillis: 0, playbackRate: 1, allowedActions: ["pause"])
        precondition(playToggle.togglePlayPauseAction == "pause")
        let pauseToggle = MobileMediaControlsSnapshot(title: "T", artist: "", album: "", state: "paused", positionMillis: 0, durationMillis: 0, playbackRate: 0, allowedActions: ["play"])
        precondition(pauseToggle.togglePlayPauseAction == "play")
        let bufToggle = MobileMediaControlsSnapshot(title: "T", artist: "", album: "", state: "buffering", positionMillis: 0, durationMillis: 0, playbackRate: 0, allowedActions: ["play", "pause"])
        precondition(bufToggle.togglePlayPauseAction == "pause")
        let noneToggle = MobileMediaControlsSnapshot(title: "T", artist: "", album: "", state: "playing", positionMillis: 0, durationMillis: 0, playbackRate: 1, allowedActions: ["stop"])
        precondition(noneToggle.togglePlayPauseAction == nil)

        let backend = FakeMediaControlsBackend()
        let fixedClock: () -> Int64 = { 1_000 }
        let controller = MobileMediaControlsController(backend: backend, clockNanos: fixedClock)

        let idleClear = controller.perform(clearReq.mediaControls!, canApply: true, supportsBackgroundAudio: false)
        precondition(idleClear.status == "completed" && backend.clearCount == 0 && backend.snapshots.isEmpty)

        let cancelled = controller.perform(pubReq.mediaControls!, canApply: false, supportsBackgroundAudio: false)
        precondition(cancelled.status == "cancelled" && backend.snapshots.isEmpty)

        var bgReq = pubReq.mediaControls!
        bgReq.backgroundAudio = true
        let unsupportedBg = controller.perform(bgReq, canApply: true, supportsBackgroundAudio: false)
        precondition(unsupportedBg.status == "unsupported" && backend.snapshots.isEmpty)

        let fgNoUpdates = controller.perform(pubReq.mediaControls!, canApply: true, supportsBackgroundAudio: false)
        precondition(fgNoUpdates.status == "completed" && fgNoUpdates.mediaControlsId == nil && backend.snapshots.count == 1)

        controller.setUpdatesEnabled(true)
        var received: [(String, MobileMediaControlEvent)] = []
        controller.observe { sid, ev in received.append((sid, ev)) }
        let fgPub = controller.perform(pubReq.mediaControls!, canApply: true, supportsBackgroundAudio: false)
        guard fgPub.status == "completed", let fgId = fgPub.mediaControlsId, !fgId.isEmpty else {
            preconditionFailure("expected foreground publication ID")
        }
        precondition(fgPub.wire["mediaControlsId"] as? String == fgId)
        precondition(backend.snapshots.count == 2 && backend.snapshots[1].title == "Episode 1" && backend.snapshots[1].artist == "Host" && backend.snapshots[1].album == "Series")

        backend.handlers[0]("pause", nil)
        precondition(received.isEmpty)
        backend.handlers[1]("play", nil)
        precondition(received.isEmpty)
        backend.handlers[1]("seek", -5)
        precondition(received.isEmpty)
        backend.handlers[1]("seek", 999_999)
        backend.handlers[1]("pause", nil)
        precondition(received.count == 2)
        precondition(received[0].0 == fgId && received[0].1.command == "seek" && received[0].1.seekPositionMillis == 120000 && received[0].1.timestampNanos == 1_000)
        precondition(received[1].0 == fgId && received[1].1.command == "pause" && received[1].1.seekPositionMillis == nil && received[1].1.timestampNanos == 1_001)
        precondition(received[1].1.wire["seekPositionMillis"] == nil)

        controller.handleDidEnterBackground()
        precondition(!controller.hasActiveSession && backend.clearCount == 1)
        backend.handlers[1]("pause", nil)
        precondition(received.count == 2)
        controller.handleWillEnterForeground()

        let bgPub = controller.perform(bgReq, canApply: true, supportsBackgroundAudio: true)
        guard bgPub.status == "completed", let bgId = bgPub.mediaControlsId, bgId != fgId else {
            preconditionFailure("expected fresh background publication ID")
        }
        controller.handleDidEnterBackground()
        precondition(controller.hasActiveSession && controller.isBackgroundAudioSession && backend.clearCount == 1)
        backend.handlers.last?("stop", nil)
        precondition(received.count == 3 && received[2].1.command == "stop" && received[2].1.timestampNanos == 1_002)

        var pausedBg = bgReq
        pausedBg.state = "paused"
        pausedBg.playbackRate = 0.0
        pausedBg.positionMillis = 42_000
        pausedBg.allowedActions = ["play", "stop"]
        let updated = controller.update(publication: bgId, request: pausedBg, supportsBackgroundAudio: true)
        precondition(updated.status == "completed" && updated.mediaControlsId == nil && updated.wire["mediaControlsId"] == nil)
        let wrongPub = controller.update(publication: fgId, request: pausedBg, supportsBackgroundAudio: true)
        precondition(wrongPub.status == "cancelled")

        var downgradedFg = pausedBg
        downgradedFg.backgroundAudio = false
        let bgRejectFg = controller.update(publication: bgId, request: downgradedFg, supportsBackgroundAudio: true)
        precondition(bgRejectFg.status == "cancelled" && !controller.hasActiveSession && backend.clearCount == 2)

        controller.handleWillEnterForeground()
        let bgPub2 = controller.perform(bgReq, canApply: true, supportsBackgroundAudio: true)
        guard let bgId2 = bgPub2.mediaControlsId else { preconditionFailure("expected second bg id") }
        let stoppedReq = MobileMediaControlsRequest(operation: "publish", title: "Episode 1", state: "stopped", playbackRate: 0)
        let stoppedRes = controller.update(publication: bgId2, request: stoppedReq, supportsBackgroundAudio: true)
        precondition(stoppedRes.status == "completed" && stoppedRes.mediaControlsId == nil && !controller.hasActiveSession && backend.clearCount == 3)

        let relayBackend = FakeMediaControlsBackend()
        let relayCtrl = MobileMediaControlsController(backend: relayBackend, clockNanos: fixedClock)
        var sentPayloads: [[String: Any]] = []
        var interestStep = 0
        var relayPubId = ""
        let relay = MobileMediaControlsEventRelay(
            connection: "conn-1",
            controller: relayCtrl,
            allowUpdates: true,
            supportsBackgroundAudio: { true },
            sendCommand: { raw in
                let obj = (try? JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [String: Any]) ?? [:]
                sentPayloads.append(obj)
                let kind = obj["kind"] as? String ?? ""
                if kind == "media-controls-interest" {
                    interestStep += 1
                    if interestStep == 1 {
                        return #"{"version":1,"mediaControlsWatch":{"generation":2,"active":true}}"#
                    }
                    if interestStep == 2 {
                        relayBackend.handlers.last?("pause", nil)
                        return #"{"version":1,"mediaControlsWatch":{"generation":2,"active":true},"mediaControlsUpdate":{"id":"upd-1","publication":""# + relayPubId + #"","request":{"operation":"clear"}}}"#
                    }
                    if interestStep == 3 {
                        return #"{"version":1,"mediaControlsWatch":{"generation":3,"active":false}}"#
                    }
                    return #"{"version":1,"error":{"code":"expired","message":"closed"}}"#
                }
                return #"{"version":1}"#
            },
            mainExecutor: { $0() },
            waitExecutor: { $0() },
            controlExecutor: { $0() }
        )
        let relayPub = relayCtrl.perform(bgReq, canApply: true, supportsBackgroundAudio: true)
        relayPubId = relayPub.mediaControlsId ?? ""
        precondition(!relayPubId.isEmpty)
        relay.start()
        let kinds = sentPayloads.compactMap { $0["kind"] as? String }
        precondition(kinds.contains("media-controls-interest") && kinds.contains("media-controls-event") && kinds.contains("media-controls-result"))
        let eventMsg = sentPayloads.first { ($0["kind"] as? String) == "media-controls-event" }!
        precondition((eventMsg["eventGeneration"] as? Int) == 2)
        let resultMsg = sentPayloads.first { ($0["kind"] as? String) == "media-controls-result" }!
        precondition((resultMsg["mediaUpdateId"] as? String) == "upd-1")
        let sr = resultMsg["serviceResult"] as? [String: Any]
        precondition((sr?["status"] as? String) == "completed" && sr?["mediaControlsId"] == nil)
        precondition(!relayCtrl.hasActiveSession && relayBackend.clearCount == 1)
        relay.close()

        let activeBeforeDisconnect = relayCtrl.perform(bgReq, canApply: true, supportsBackgroundAudio: true)
        precondition(activeBeforeDisconnect.status == "completed" && relayCtrl.hasActiveSession)
        relayCtrl.handleDidEnterBackground()
        relayCtrl.handleSceneDidDisconnect()
        precondition(!relayCtrl.hasActiveSession && relayBackend.clearCount == 2)
        let afterReconnect = relayCtrl.perform(pubReq.mediaControls!, canApply: true, supportsBackgroundAudio: false)
        precondition(afterReconnect.status == "completed" && relayCtrl.hasActiveSession)
        relayCtrl.dispose()
        precondition(!relayCtrl.hasActiveSession && relayBackend.clearCount == 3)
        precondition(relayCtrl.perform(bgReq, canApply: true, supportsBackgroundAudio: true).status == "cancelled")

        var legacy = MobileHelloNegotiation(capabilities: ["media-controls/v1": "available"], operations: ["media-controls/v1": ["publish", "clear", "observe-controls"]])
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["media-controls/v1"] == nil && legacy.operations.isEmpty)
        var oldGo = MobileHelloNegotiation(capabilities: ["media-controls/v1": "available"], operations: ["media-controls/v1": ["publish", "clear", "observe-controls"]])
        precondition(oldGo.downgradeForErrorMessage(#"nativeui: invalid capability "media-controls/v1""#))
        precondition(oldGo.capabilities["media-controls/v1"] == nil && oldGo.operations["media-controls/v1"] == nil)
        var partialGo = MobileHelloNegotiation(capabilities: ["media-controls/v1": "available"], operations: ["media-controls/v1": ["publish", "clear", "observe-controls"]])
        precondition(partialGo.downgradeForErrorMessage(#"nativeui: invalid operation "observe-controls" for capability "media-controls/v1""#))
        precondition(partialGo.operations["media-controls/v1"] == ["publish", "clear"])
    }
}
`
