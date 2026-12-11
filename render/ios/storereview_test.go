package ios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/storereview"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestStoreReviewSwiftContracts(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	request := nativeui.ServiceRequest{
		ID:          "review",
		StoreReview: &storereview.Request{Operation: storereview.RequestReview},
	}
	encodedRequest, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	requestPath := filepath.Join(directory, "request.json")
	if err := os.WriteFile(requestPath, encodedRequest, 0o600); err != nil {
		t.Fatal(err)
	}
	resultPath := filepath.Join(directory, "result.json")
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	compileRunChecks(t, directory, "store-review-checks", "import Foundation\n"+draftDTOs(t)+storeReviewChecks,
		"store review checks do not compile", "store review handoff, hello downgrade, or gating regression",
		append([]string{"-O"}, sources...), []string{requestPath, resultPath})

	encodedResult, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatal(err)
	}
	var result nativeui.ServiceResult
	if err := json.Unmarshal(encodedResult, &result); err != nil {
		t.Fatalf("Swift result did not decode into nativeui.ServiceResult: %v (%s)", err, encodedResult)
	}
	if result.Status != nativeui.EffectCompleted || result.StoreReview == nil || !result.StoreReview.HandedOff {
		t.Fatalf("Swift store-review result = %+v, want completed with HandedOff=true", result)
	}
	if err := (storereview.Request{Operation: storereview.RequestReview}).Accept(*result.StoreReview); err != nil {
		t.Fatalf("Go storereview validator rejected Swift result: %v", err)
	}
	if result.Permission != "" || result.Identifier != "" || result.File != nil || result.DurationMillis != 0 || result.Transcript != "" {
		t.Fatalf("Swift store-review result carried unexpected extra fields: %+v", result)
	}
}

func TestStoreReviewUIKitWiringAndGuards(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrStoreReview.swift": {
			"import StoreKit",
			"precondition(Thread.isMainThread)",
			"UIApplication.shared.applicationState == .active",
			"presenter.presentedViewController == nil",
			"let windowScene = window.windowScene",
			"windowScene.activationState == .foregroundActive",
			"SKStoreReviewController.requestReview(in: windowScene)",
		},
		"GofastrServiceRunner.swift": {
			`"store-review/v1": "available"`,
			"request.storeReview != nil",
			"MobileStoreReviewCoordinator.perform(",
			"GofastrStoreReviewProvider(presenter: presenter)",
			`(error as? MobileServiceFailure) == .unsupported ? "unsupported" : "failed"`,
		},
		"GofastrNative.swift": {
			`operations["store-review/v1"] = ["request"]`,
			"MobileHelloPayload(capabilities: capabilities, operations: operations)",
			"hello.downgraded(errorDescription: errorDescription, replyErrorMessage: replyErrorMessage)",
			"var foregroundGeneration = 0",
			"host.foregroundGeneration += 1",
			"let actionGeneration = host.foregroundGeneration",
			"actionGeneration == self.host.foregroundGeneration",
			"admittedAction: admittedAction",
		},
		"GofastrForeground.swift": {
			"admittedAction: Bool = false",
			"isForegroundActive: @escaping () -> Bool",
			"admittedAction: admittedAction, isForegroundActive: isForegroundActive",
		},
	}, "%s lost store-review UIKit guard")

	// WebView-shared capabilities() must NOT advertise store-review/v1.
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	_, afterCaps, found := strings.Cut(runner, "public static func capabilities()")
	capsBlock, _, closed := strings.Cut(afterCaps, "public func perform(")
	if !found || !closed {
		t.Fatal("could not locate GofastrServiceRunner.capabilities()")
	}
	if strings.Contains(capsBlock, "store-review/v1") {
		t.Fatal("WebView-shared capabilities() must not advertise store-review/v1")
	}

	// Store-review dispatch must run before the generic missing-presenter failed guard
	// so a detached presenter/window settles as cancelled rather than failed.
	storeReviewDispatch := strings.Index(runner, "if let storeReview = request.storeReview")
	missingPresenterGuard := strings.Index(runner, "The service has no available foreground presenter.")
	if storeReviewDispatch < 0 || missingPresenterGuard < 0 || storeReviewDispatch >= missingPresenterGuard {
		t.Fatal("store-review dispatch must run before the generic missing-presenter failed guard")
	}

	// Zero logging in GofastrStoreReview.swift.
	storeReviewSource := readSource(t, Sources, "GofastrStoreReview.swift")
	for _, forbidden := range []string{"NSLog(", "print(", "os_log(", "Logger("} {
		if strings.Contains(storeReviewSource, forbidden) {
			t.Errorf("GofastrStoreReview.swift must not log: found %s", forbidden)
		}
	}
}

const storeReviewChecks = `
final class FakeStoreReviewProvider: MobileStoreReview {
    var hasActiveWindowScene: Bool
    private(set) var calls = 0

    init(hasActiveWindowScene: Bool) {
        self.hasActiveWindowScene = hasActiveWindowScene
    }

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

        // Unknown operations fail strict validation with MobileServiceFailure.unsupported.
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

        // Combined service request must fail validation as invalid (not unsupported).
        let combined = Data(#"{"id":"two","storeReview":{"operation":"request"},"clipboard":{"text":"x"}}"#.utf8)
        do {
            try decoder.decode(MobileServiceRequest.self, from: combined).validate()
            preconditionFailure("accepted combined store-review and clipboard request")
        } catch MobileServiceFailure.invalid {}

        // 1. Explicit admitted foreground action with active UIWindowScene -> invokes seam once, settles completed with handedOff: true.
        let activeProvider = FakeStoreReviewProvider(hasActiveWindowScene: true)
        var completedResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(
            storeReview,
            nativeServices: true,
            admittedAction: true,
            isForegroundActive: true,
            provider: activeProvider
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

        // 2. Unadmitted action (admittedAction == false) -> settles cancelled with zero StoreKit calls.
        let unadmittedProvider = FakeStoreReviewProvider(hasActiveWindowScene: true)
        var unadmittedResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(
            storeReview,
            nativeServices: true,
            admittedAction: false,
            isForegroundActive: true,
            provider: unadmittedProvider
        ) { unadmittedResults.append($0) }
        precondition(unadmittedProvider.calls == 0, "unadmitted action must not invoke StoreKit")
        precondition(unadmittedResults.count == 1 && unadmittedResults[0].status == "cancelled")
        precondition(unadmittedResults[0].wire["storeReview"] == nil)

        // 3. Background/inactive scene (isForegroundActive == false) -> settles cancelled with zero StoreKit calls.
        let backgroundProvider = FakeStoreReviewProvider(hasActiveWindowScene: true)
        var backgroundResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(
            storeReview,
            nativeServices: true,
            admittedAction: true,
            isForegroundActive: false,
            provider: backgroundProvider
        ) { backgroundResults.append($0) }
        precondition(backgroundProvider.calls == 0, "background/inactive state must not invoke StoreKit")
        precondition(backgroundResults.count == 1 && backgroundResults[0].status == "cancelled")
        precondition(backgroundResults[0].wire["storeReview"] == nil)

        // 4. Missing or inactive UIWindowScene (provider returns false) -> settles cancelled.
        let noSceneProvider = FakeStoreReviewProvider(hasActiveWindowScene: false)
        var noSceneResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(
            storeReview,
            nativeServices: true,
            admittedAction: true,
            isForegroundActive: true,
            provider: noSceneProvider
        ) { noSceneResults.append($0) }
        precondition(noSceneProvider.calls == 1)
        precondition(noSceneResults.count == 1 && noSceneResults[0].status == "cancelled")
        precondition(noSceneResults[0].wire["storeReview"] == nil)

        // 5. Unknown operation -> settles unsupported with zero StoreKit calls.
        let unknownOpProvider = FakeStoreReviewProvider(hasActiveWindowScene: true)
        var unknownOpResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(
            MobileStoreReviewRequest(operation: "prompt"),
            nativeServices: true,
            admittedAction: true,
            isForegroundActive: true,
            provider: unknownOpProvider
        ) { unknownOpResults.append($0) }
        precondition(unknownOpProvider.calls == 0, "unknown operation must not invoke StoreKit")
        precondition(unknownOpResults.count == 1 && unknownOpResults[0].status == "unsupported")
        precondition(unknownOpResults[0].wire["storeReview"] == nil)

        // 6. WebView (nativeServices == false) -> refuses store-review/v1 as unsupported with zero StoreKit calls.
        let webViewProvider = FakeStoreReviewProvider(hasActiveWindowScene: true)
        var webViewResults: [MobileServiceResult] = []
        MobileStoreReviewCoordinator.perform(
            storeReview,
            nativeServices: false,
            admittedAction: true,
            isForegroundActive: true,
            provider: webViewProvider
        ) { webViewResults.append($0) }
        precondition(webViewProvider.calls == 0, "WebView must not invoke StoreKit")
        precondition(webViewResults.count == 1 && webViewResults[0].status == "unsupported")
        precondition(webViewResults[0].wire["storeReview"] == nil)

        // Non-completed MobileServiceResult never emits storeReview payload on the wire.
        for status in ["cancelled", "unsupported", "failed", "denied"] {
            let result = MobileServiceResult(status: status, storeReview: MobileStoreReviewResult(handedOff: true))
            precondition(result.wire["storeReview"] == nil)
        }

        // 7. Hello capability & operation advertisement and selective legacy downgrade.
        let initial = MobileHelloPayload(
            capabilities: [
                "navigation/v1": "available",
                "lifecycle/v1": "available",
                "network/v1": "available",
                "store-review/v1": "available"
            ],
            operations: [
                "network/v1": ["status"],
                "store-review/v1": ["request"]
            ]
        )
        let wire = initial.wire()
        precondition((wire["renderer"] as? String) == "uikit")
        precondition((wire["capabilities"] as? [String: String])?["store-review/v1"] == "available")
        precondition((wire["operations"] as? [String: [String]])?["store-review/v1"] == ["request"])

        // Older runtime rejects only store-review/v1 -> removes store-review/v1 capability & operations, preserves lifecycle/v1 & network/v1.
        let withoutStoreReview = initial.downgraded(
            errorDescription: nil,
            replyErrorMessage: "nativeui: invalid capability \"store-review/v1\""
        )!
        precondition(withoutStoreReview.capabilities["store-review/v1"] == nil)
        precondition(withoutStoreReview.operations["store-review/v1"] == nil)
        precondition(withoutStoreReview.capabilities["lifecycle/v1"] == "available")
        precondition(withoutStoreReview.operations["network/v1"] == ["status"])
        precondition(withoutStoreReview.includeOperations)
        // Repeating the same rejection does not loop.
        precondition(withoutStoreReview.downgraded(
            errorDescription: nil,
            replyErrorMessage: "nativeui: invalid capability \"store-review/v1\""
        ) == nil)

        // Older runtime rejects lifecycle/v1 next -> removes lifecycle/v1 while keeping network/v1 operations.
        let withoutBoth = withoutStoreReview.downgraded(
            errorDescription: nil,
            replyErrorMessage: "nativeui: invalid capability \"lifecycle/v1\""
        )!
        precondition(withoutBoth.capabilities["lifecycle/v1"] == nil)
        precondition(withoutBoth.capabilities["store-review/v1"] == nil)
        precondition(withoutBoth.operations["network/v1"] == ["status"])

        // Reverse rejection order (lifecycle/v1 first, then store-review/v1) works identically.
        let withoutLifecycleFirst = initial.downgraded(
            errorDescription: nil,
            replyErrorMessage: "nativeui: invalid capability \"lifecycle/v1\""
        )!
        precondition(withoutLifecycleFirst.capabilities["lifecycle/v1"] == nil)
        precondition(withoutLifecycleFirst.capabilities["store-review/v1"] == "available")
        precondition(withoutLifecycleFirst.operations["store-review/v1"] == ["request"])
        let withoutBothReversed = withoutLifecycleFirst.downgraded(
            errorDescription: nil,
            replyErrorMessage: "nativeui: invalid capability \"store-review/v1\""
        )!
        precondition(withoutBothReversed.capabilities == withoutBoth.capabilities)
        precondition(withoutBothReversed.operations == withoutBoth.operations)

        // Very old runtime rejects operations field -> drops operations, lifecycle/v1, and store-review/v1.
        let legacyNoOps = initial.downgraded(
            errorDescription: "nativeui: invalid command",
            replyErrorMessage: nil
        )!
        precondition(!legacyNoOps.includeOperations)
        precondition(legacyNoOps.capabilities["lifecycle/v1"] == nil)
        precondition(legacyNoOps.capabilities["store-review/v1"] == nil)
        precondition(legacyNoOps.capabilities["navigation/v1"] == "available")
        precondition(legacyNoOps.wire()["operations"] == nil)
        precondition(legacyNoOps.downgraded(errorDescription: "nativeui: invalid command", replyErrorMessage: nil) == nil)

        // Unrelated capability or protocol errors do not downgrade.
        precondition(initial.downgraded(errorDescription: nil, replyErrorMessage: "nativeui: invalid capability \"navigation/v1\"") == nil)
        precondition(initial.downgraded(errorDescription: "other error", replyErrorMessage: nil) == nil)
    }
}
`
