package nativeui

import (
	"fmt"
	"slices"
	"testing"
)

func TestRendererContractRejectsSilentFallback(t *testing.T) {
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilitySheets: SupportFallback,
	}}
	contract, err := Negotiate(hello)
	if err != nil {
		t.Fatal(err)
	}
	if err := contract.Check([]Requirement{{Capability: CapabilitySheets}}); err == nil {
		t.Fatal("native sheet requirement accepted a full-page fallback")
	}
	if err := contract.Check([]Requirement{{Capability: CapabilitySheets, AllowFallback: true}}); err != nil {
		t.Fatal(err)
	}
	hello.Capabilities[CapabilitySheets] = SupportAvailable
	if contract.Capabilities[CapabilitySheets] != SupportFallback {
		t.Fatal("advertisement mutation changed the connection contract")
	}
	for _, incompatible := range []Hello{
		{Minimum: 2, Maximum: 2, Renderer: "uikit"},
		{Minimum: 1, Maximum: 0, Renderer: "uikit"},
		{Minimum: 1, Maximum: 1, Renderer: "android-native"},
		{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[Capability]Support{CapabilityNavigation: SupportFallback, CapabilityEditor: SupportAvailable}},
	} {
		if _, err := Negotiate(incompatible); err == nil {
			t.Fatalf("accepted incompatible peer: %+v", incompatible)
		}
	}
}

func TestNegotiateOperationDetails(t *testing.T) {
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
		CapabilityScanner: SupportFallback, CapabilityCalendar: SupportUnavailable,
		CapabilityOAuthWebLogin: SupportAvailable, CapabilitySignInWithApple: SupportUnavailable,
	}, Operations: map[Capability][]string{CapabilityScanner: {"image"}, CapabilityOAuthWebLogin: {"oauth"}}}
	contract, err := Negotiate(hello)
	if err != nil {
		t.Fatal(err)
	}
	hello.Operations[CapabilityScanner][0] = "live"
	if contract.OperationSupport(CapabilityScanner, "image") != SupportFallback || contract.OperationSupport(CapabilityScanner, "live") != SupportUnavailable {
		t.Fatalf("operation support = %+v", contract)
	}
	if contract.OperationSupport(CapabilityOAuthWebLogin, "oauth") != SupportAvailable ||
		contract.OperationSupport(CapabilitySignInWithApple, "apple") != SupportUnavailable {
		t.Fatal("Android OAuth operation must be discoverable independently of Apple sign-in")
	}
	for _, operations := range []map[Capability][]string{
		{CapabilityLocation: {"status"}},
		{CapabilityCalendar: {"add"}},
		{CapabilityScanner: {}},
		{CapabilityScanner: {"image", "image"}},
		{CapabilityScanner: {"camera/denied"}},
		{CapabilityScanner: {"Image"}},
		{CapabilityScanner: make([]string, 33)},
	} {
		hello.Operations = operations
		if _, err := Negotiate(hello); err == nil {
			t.Errorf("accepted invalid operation details %v", operations)
		}
	}
}

// TestNegotiateAcceptsEveryBuiltInCapability guards the hello bound: a native
// Android build with every opt-in flag advertises all built-in capabilities.
func TestNegotiateAcceptsEveryBuiltInCapability(t *testing.T) {
	all := map[Capability]Support{}
	for _, capability := range []Capability{
		CapabilityAnnouncement,
		CapabilityAudio,
		CapabilityBackgroundRefresh,
		CapabilityBrowser,
		CapabilityCalendar,
		CapabilityCamera,
		CapabilityClipboard,
		CapabilityContacts,
		CapabilityDeviceInfo,
		CapabilityDrafts,
		CapabilityEditor,
		CapabilityFiles,
		CapabilityHaptics,
		CapabilityIAP,
		CapabilityIncomingShares,
		CapabilityLive,
		CapabilityLocation,
		CapabilityMediaControls,
		CapabilityNavigation,
		CapabilityNetwork,
		CapabilityNotifications,
		CapabilityNotificationActions,
		CapabilityOAuthWebLogin,
		CapabilityOpenURL,
		CapabilityPhotos,
		CapabilityPresentation,
		CapabilityPrivacy,
		CapabilityPrint,
		CapabilityPush,
		CapabilityRepeatingNotifications,
		CapabilityScanner,
		CapabilityAR,
		CapabilityScreenOrientation,
		CapabilitySecureStorage,
		CapabilityShare,
		CapabilitySharing,
		CapabilitySheets,
		CapabilitySignInWithApple,
		CapabilitySpeechRecognition,
		CapabilitySpeechPolicy,
		CapabilityStatusBar,
		CapabilityStoreReview,
		CapabilityTextToSpeech,
		CapabilityVideo,
		CapabilityWidgets,
		CapabilityWidgetActions,
	} {
		if !knownCapability(capability) {
			t.Fatalf("%s is not known", capability)
		}
		all[capability] = SupportAvailable
	}
	if _, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: all}); err != nil {
		t.Fatal(err)
	}
	many := map[Capability]Support{}
	for i := 0; i <= maxHelloCapabilities; i++ {
		many[Capability(fmt.Sprintf("extension-%d/v1", i))] = SupportAvailable
	}
	if _, err := negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: many}, func(Capability) bool { return true }); err == nil {
		t.Fatal("oversized hello accepted")
	}
}

func TestNegotiateAcceptsWin32(t *testing.T) {
	contract, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "win32", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
		CapabilityDrafts: SupportAvailable, CapabilityAnnouncement: SupportAvailable,
	}})
	if err != nil || contract.Renderer != "win32" || contract.Capabilities[CapabilityDrafts] != SupportAvailable {
		t.Fatalf("contract %+v, err %v", contract, err)
	}
	if !traceRenderer("win32") {
		t.Fatal("trace renderer names do not match negotiation")
	}
}

func TestNegotiateAcceptsGPU(t *testing.T) {
	contract, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "gpu", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
		CapabilityDrafts: SupportAvailable, CapabilityAnnouncement: SupportAvailable,
	}})
	if err != nil || contract.Renderer != "gpu" || !traceRenderer("gpu") {
		t.Fatalf("contract %+v, err %v", contract, err)
	}
}

func TestNegotiateAcceptsGTK(t *testing.T) {
	contract, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "gtk", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityAnnouncement: SupportAvailable,
	}})
	if err != nil || contract.Renderer != "gtk" || !traceRenderer("gtk") {
		t.Fatalf("contract %+v, err %v", contract, err)
	}
}

func TestNegotiateAcceptsAppKit(t *testing.T) {
	contract, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "appkit", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
	}})
	if err != nil || contract.Renderer != "appkit" {
		t.Fatalf("contract %+v, err %v", contract, err)
	}
	if !traceRenderer("appkit") || traceRenderer("qt") {
		t.Fatal("trace renderer names do not match negotiation")
	}
}

func TestNegotiateAcceptsTUI(t *testing.T) {
	contract, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "tui", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
		CapabilityDrafts: SupportAvailable, CapabilityAnnouncement: SupportAvailable,
		CapabilityPresentation: SupportAvailable, CapabilitySheets: SupportAvailable,
	}})
	if err != nil || contract.Renderer != "tui" || !traceRenderer("tui") {
		t.Fatalf("contract %+v, err %v", contract, err)
	}
}

func TestCapabilityMatrixCoversEveryBuiltinCapability(t *testing.T) {
	matrix := CapabilityMatrix()
	builtins := BuiltinCapabilities()
	if len(matrix) != len(builtins) {
		t.Fatalf("matrix has %d entries, want %d built-ins", len(matrix), len(builtins))
	}
	for i, spec := range matrix {
		if spec.Capability != builtins[i] {
			t.Fatalf("matrix[%d] = %q, want %q", i, spec.Capability, builtins[i])
		}
		if len(spec.Renderers) == 0 {
			t.Errorf("%s lists no renderers", spec.Capability)
		}
		if !slices.IsSorted(spec.Renderers) || len(slices.Compact(slices.Clone(spec.Renderers))) != len(spec.Renderers) {
			t.Errorf("%s renderers not sorted/unique: %v", spec.Capability, spec.Renderers)
		}
		for _, r := range spec.Renderers {
			if !knownRenderer(r) {
				t.Errorf("%s lists unknown renderer %q", spec.Capability, r)
			}
		}
		switch spec.Verification {
		case VerifyUnit, VerifyEmulator:
			if spec.RealDeviceReason != "" {
				t.Errorf("%s has non-empty RealDeviceReason for tier %q", spec.Capability, spec.Verification)
			}
		case VerifyRealDevice:
			if spec.RealDeviceReason == "" {
				t.Errorf("%s requires real device without RealDeviceReason", spec.Capability)
			}
		default:
			t.Errorf("%s has invalid verification tier %q", spec.Capability, spec.Verification)
		}
	}
	keepAwake, ok := CapabilityInfo(CapabilityKeepAwake)
	if !ok || keepAwake.Verification != VerifyRealDevice || !slices.Contains(keepAwake.Renderers, "uikit") || slices.Contains(keepAwake.Renderers, "webview") {
		t.Fatalf("keep-awake spec mismatch: %+v ok=%v", keepAwake, ok)
	}
	motionSpec, ok := CapabilityInfo(CapabilityMotion)
	if !ok || motionSpec.Verification != VerifyRealDevice || !slices.Equal(motionSpec.Renderers, []string{"android", "uikit"}) {
		t.Fatalf("motion spec mismatch: %+v ok=%v", motionSpec, ok)
	}
	if len(RealDeviceCapabilities()) == 0 {
		t.Fatal("expected real-device capabilities")
	}
}
