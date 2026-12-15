package nearby_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/nearby"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

const (
	validPeerID1 = "peer-0123456789abcdef0123456789abcdef"
	validPeerID2 = "peer-fedcba9876543210fedcba9876543210"
	validAdvID1  = "adv-0123456789abcdef0123456789abcdef"
	validAdvID2  = "adv-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func TestLibraryContract(t *testing.T) {
	def := nearby.Definition()
	extensiontest.Check(t, def)

	problems := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets))
	if len(problems) != 0 {
		t.Fatalf("extensionlint errors: %v", problems)
	}
	if def.Manifest.Name != nearby.Name {
		t.Fatalf("manifest name = %q, want %q", def.Manifest.Name, nearby.Name)
	}
	if def.Manifest.Kind != extension.ServiceKind || def.Manifest.API != extension.APIVersion {
		t.Fatalf("manifest kind=%q api=%d", def.Manifest.Kind, def.Manifest.API)
	}
	if def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrNearby" {
		t.Fatalf("unexpected android manifest: %+v", def.Manifest.Android)
	}
	if !def.Manifest.HasIOS() || def.Manifest.IOS.Factory != "GofastrNearbyService" ||
		len(def.Manifest.IOS.Sources) != 1 || def.Manifest.IOS.Sources[0] != "GofastrNearby.swift" {
		t.Fatalf("unexpected ios manifest: %+v", def.Manifest.IOS)
	}
	if def.Manifest.HasWebView() {
		t.Fatalf("nearby has no WebView adapter, got %+v", def.Manifest.WebView)
	}
	for _, source := range append(append([]string{}, def.Manifest.IOS.Sources...), def.Manifest.Android.Sources...) {
		if content, err := def.Assets.ReadFile(source); err != nil || len(content) == 0 {
			t.Fatalf("adapter source %s is not embedded: %v", source, err)
		}
	}
}

// TestIOSAdapterMirrorsPolicy checks that the Swift adapter carries the same
// bounds, ID formats and Info.plist keys as the Go validators.
func TestIOSAdapterMirrorsPolicy(t *testing.T) {
	content, err := nearby.Definition().Assets.ReadFile("GofastrNearby.swift")
	if err != nil {
		t.Fatal(err)
	}
	swift := string(content)
	for _, want := range []string{
		`static let name = "gofastr.nearby/v1"`,
		fmt.Sprintf("static let defaultDurationMillis = %d", nearby.DefaultDurationMillis),
		fmt.Sprintf("static let maxDurationMillis = %d", nearby.MaxDurationMillis),
		fmt.Sprintf("static let defaultMaxPeers = %d", nearby.DefaultMaxPeers),
		fmt.Sprintf("static let maxPeers = %d", nearby.MaxPeers),
		fmt.Sprintf("static let maxNameBytes = %d", nearby.MaxNameBytes),
		fmt.Sprintf("static let maxAttributes = %d", nearby.MaxAttributes),
		fmt.Sprintf("static let maxAttributeKeyBytes = %d", nearby.MaxAttributeKeyBytes),
		fmt.Sprintf("static let maxAttributeValueBytes = %d", nearby.MaxAttributeValueBytes),
		fmt.Sprintf("static let maxPort = %d", nearby.MaxPort),
		`#"^_[a-z0-9][a-z0-9-]{0,14}\._(tcp|udp)\.$"#`,
		`#"^adv-[0-9a-f]{32}$"#`,
		`"peer-" + hex(Array(code).prefix(16))`,
		`"NSBonjourServices"`,
		`"NSLocalNetworkUsageDescription"`,
		"NetServiceBrowser()",
		"guard context.canPresent else",
		`case "discover":`, `case "advertise":`, `case "stop-advertise":`,
	} {
		if !strings.Contains(swift, want) {
			t.Errorf("GofastrNearby.swift is missing %q", want)
		}
	}
}

func TestServiceDefaultsAndValidRequests(t *testing.T) {
	// Discover defaults when DurationMillis and MaxPeers are zero.
	op, err := nearby.Service(nearby.Request{
		Operation:   nearby.Discover,
		ServiceType: "_gofastr._tcp.",
	})
	if err != nil {
		t.Fatalf("discover default: %v", err)
	}
	if op.Name != nearby.Name {
		t.Fatalf("op.Name = %q, want %q", op.Name, nearby.Name)
	}
	var decoded nearby.Request
	if err := json.Unmarshal([]byte(op.Payload), &decoded); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if decoded.DurationMillis != nearby.DefaultDurationMillis || decoded.MaxPeers != nearby.DefaultMaxPeers {
		t.Fatalf("defaults = (%d, %d), want (%d, %d)",
			decoded.DurationMillis, decoded.MaxPeers, nearby.DefaultDurationMillis, nearby.DefaultMaxPeers)
	}

	// Explicit discover bounds (max and min).
	for _, req := range []nearby.Request{
		{Operation: nearby.Discover, ServiceType: "_a._udp.", DurationMillis: 1, MaxPeers: 1},
		{Operation: nearby.Discover, ServiceType: "_my-app-1234567._tcp.", DurationMillis: nearby.MaxDurationMillis, MaxPeers: nearby.MaxPeers},
	} {
		if _, err := nearby.Service(req); err != nil {
			t.Fatalf("valid discover %+v rejected: %v", req, err)
		}
	}

	// Valid advertise with bounded UTF-8 name and 8 TXT attributes.
	attrs := map[string]string{
		"v": "1", "role": "host", "flag": "", "k4": "a",
		"k5": "b", "k6": "c", "k7": "d", strings.Repeat("k", nearby.MaxAttributeKeyBytes): strings.Repeat("v", nearby.MaxAttributeValueBytes),
	}
	advOp, err := nearby.Service(nearby.Request{
		Operation:   nearby.Advertise,
		ServiceType: "_gofastr._tcp.",
		Name:        strings.Repeat("a", nearby.MaxNameBytes),
		Port:        nearby.MaxPort,
		Attributes:  attrs,
	})
	if err != nil {
		t.Fatalf("valid advertise rejected: %v", err)
	}
	registry, err := extension.New(nearby.Definition())
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.ValidateService(*advOp); err != nil {
		t.Fatalf("registry rejected valid advertise: %v", err)
	}

	// Valid stop-advertise with and without RegistrationID.
	for _, id := range []string{"", validAdvID1} {
		stopOp, err := nearby.Service(nearby.Request{Operation: nearby.StopAdvertise, RegistrationID: id})
		if err != nil {
			t.Fatalf("valid stop-advertise (%q) rejected: %v", id, err)
		}
		if err := registry.ValidateService(*stopOp); err != nil {
			t.Fatalf("registry rejected valid stop-advertise (%q): %v", id, err)
		}
	}
}

func TestInvalidRequestsRejected(t *testing.T) {
	registry, err := extension.New(nearby.Definition())
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		req  nearby.Request
	}{
		{"unknown-operation", nearby.Request{Operation: "ping"}},
		{"discover-missing-service-type", nearby.Request{Operation: nearby.Discover, DurationMillis: 1000, MaxPeers: 4}},
		{"discover-uppercase-service-type", nearby.Request{Operation: nearby.Discover, ServiceType: "_GoFastr._tcp.", DurationMillis: 1000, MaxPeers: 4}},
		{"discover-missing-trailing-dot", nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp", DurationMillis: 1000, MaxPeers: 4}},
		{"discover-leading-dot", nearby.Request{Operation: nearby.Discover, ServiceType: "._gofastr._tcp.", DurationMillis: 1000, MaxPeers: 4}},
		{"discover-hyphen-start", nearby.Request{Operation: nearby.Discover, ServiceType: "_-gofastr._tcp.", DurationMillis: 1000, MaxPeers: 4}},
		{"discover-service-too-long", nearby.Request{Operation: nearby.Discover, ServiceType: "_abcdefghijklmnop._tcp.", DurationMillis: 1000, MaxPeers: 4}},
		{"discover-invalid-proto", nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._sctp.", DurationMillis: 1000, MaxPeers: 4}},
		{"discover-duration-negative", nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp.", DurationMillis: -1, MaxPeers: 4}},
		{"discover-duration-too-large", nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp.", DurationMillis: nearby.MaxDurationMillis + 1, MaxPeers: 4}},
		{"discover-max-peers-negative", nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp.", DurationMillis: 1000, MaxPeers: -1}},
		{"discover-max-peers-too-large", nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp.", DurationMillis: 1000, MaxPeers: nearby.MaxPeers + 1}},
		{"discover-forbidden-name", nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp.", DurationMillis: 1000, MaxPeers: 4, Name: "Peer"}},
		{"discover-forbidden-port", nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp.", DurationMillis: 1000, MaxPeers: 4, Port: 8080}},
		{"discover-forbidden-attrs", nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp.", DurationMillis: 1000, MaxPeers: 4, Attributes: map[string]string{"k": "v"}}},
		{"discover-forbidden-reg-id", nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp.", DurationMillis: 1000, MaxPeers: 4, RegistrationID: validAdvID1}},

		{"advertise-invalid-service-type", nearby.Request{Operation: nearby.Advertise, ServiceType: "http._tcp.", Name: "Studio", Port: 8080}},
		{"advertise-empty-name", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "", Port: 8080}},
		{"advertise-blank-name", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "   ", Port: 8080}},
		{"advertise-control-name", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio\nOne", Port: 8080}},
		{"advertise-oversized-name", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: strings.Repeat("a", nearby.MaxNameBytes+1), Port: 8080}},
		{"advertise-oversized-utf8-name", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: strings.Repeat("é", 32), Port: 8080}},
		{"advertise-port-zero", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 0}},
		{"advertise-port-negative", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: -5}},
		{"advertise-port-too-high", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 65536}},
		{"advertise-too-many-attrs", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, Attributes: map[string]string{
			"k1": "1", "k2": "2", "k3": "3", "k4": "4", "k5": "5", "k6": "6", "k7": "7", "k8": "8", "k9": "9",
		}}},
		{"advertise-empty-attr-key", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, Attributes: map[string]string{"": "v"}}},
		{"advertise-equals-attr-key", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, Attributes: map[string]string{"a=b": "v"}}},
		{"advertise-space-attr-key", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, Attributes: map[string]string{"a b": "v"}}},
		{"advertise-oversized-attr-key", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, Attributes: map[string]string{strings.Repeat("k", nearby.MaxAttributeKeyBytes+1): "v"}}},
		{"advertise-oversized-attr-val", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, Attributes: map[string]string{"k": strings.Repeat("v", nearby.MaxAttributeValueBytes+1)}}},
		{"advertise-control-attr-val", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, Attributes: map[string]string{"k": "v\x00"}}},
		{"advertise-forbidden-duration", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, DurationMillis: 1000}},
		{"advertise-forbidden-max-peers", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, MaxPeers: 4}},
		{"advertise-forbidden-reg-id", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, RegistrationID: validAdvID1}},

		{"stop-bad-reg-id-prefix", nearby.Request{Operation: nearby.StopAdvertise, RegistrationID: validPeerID1}},
		{"stop-bad-reg-id-len", nearby.Request{Operation: nearby.StopAdvertise, RegistrationID: "adv-1234"}},
		{"stop-bad-reg-id-upper", nearby.Request{Operation: nearby.StopAdvertise, RegistrationID: "adv-0123456789ABCDEF0123456789ABCDEF"}},
		{"stop-forbidden-service-type", nearby.Request{Operation: nearby.StopAdvertise, ServiceType: "_gofastr._tcp."}},
		{"stop-forbidden-name", nearby.Request{Operation: nearby.StopAdvertise, Name: "Studio"}},
		{"stop-forbidden-port", nearby.Request{Operation: nearby.StopAdvertise, Port: 8080}},
		{"stop-forbidden-duration", nearby.Request{Operation: nearby.StopAdvertise, DurationMillis: 100}},
		{"stop-forbidden-max-peers", nearby.Request{Operation: nearby.StopAdvertise, MaxPeers: 2}},
		{"stop-forbidden-attrs", nearby.Request{Operation: nearby.StopAdvertise, Attributes: map[string]string{"k": "v"}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := nearby.Service(tc.req); err == nil {
				t.Fatalf("Service accepted invalid request %+v", tc.req)
			}
			raw, _ := json.Marshal(tc.req)
			if err := registry.ValidateService(extension.ServiceOperation{Name: nearby.Name, Payload: string(raw)}); err == nil {
				t.Fatalf("ValidateService accepted invalid payload %s", raw)
			}
		})
	}

	// Raw wire JSON checks: unknown fields, trailing JSON, zero discover limits, empty attributes map on discover.
	rawInvalid := []string{
		`{"operation":"discover","serviceType":"_gofastr._tcp.","durationMillis":1000,"maxPeers":4,"extra":true}`,
		`{"operation":"discover","serviceType":"_gofastr._tcp.","durationMillis":1000,"maxPeers":4} {}`,
		`{"operation":"discover","serviceType":"_gofastr._tcp."}`,
		`{"operation":"discover","serviceType":"_gofastr._tcp.","durationMillis":0,"maxPeers":4}`,
		`{"operation":"discover","serviceType":"_gofastr._tcp.","durationMillis":1000,"maxPeers":0}`,
		`{"operation":"discover","serviceType":"_gofastr._tcp.","durationMillis":1000,"maxPeers":4,"attributes":{}}`,
		`{"operation":"stop-advertise","attributes":{}}`,
	}
	for _, payload := range rawInvalid {
		if err := registry.ValidateService(extension.ServiceOperation{Name: nearby.Name, Payload: payload}); err == nil {
			t.Fatalf("ValidateService accepted invalid raw payload: %s", payload)
		}
	}
	if err := registry.ValidateService(extension.ServiceOperation{Name: "other.nearby/v1", Payload: `{"operation":"stop-advertise"}`}); err == nil {
		t.Fatal("ValidateService accepted wrong extension name")
	}
}

func TestResultValidationAndAcceptance(t *testing.T) {
	registry, err := extension.New(nearby.Definition())
	if err != nil {
		t.Fatal(err)
	}

	discoverOp, err := nearby.Service(nearby.Request{
		Operation:      nearby.Discover,
		ServiceType:    "_gofastr._tcp.",
		DurationMillis: 3000,
		MaxPeers:       2,
	})
	if err != nil {
		t.Fatal(err)
	}
	advertiseOp, err := nearby.Service(nearby.Request{
		Operation:   nearby.Advertise,
		ServiceType: "_gofastr._tcp.",
		Name:        "Desk",
		Port:        4242,
	})
	if err != nil {
		t.Fatal(err)
	}
	stopOp, err := nearby.Service(nearby.Request{
		Operation:      nearby.StopAdvertise,
		RegistrationID: validAdvID1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Valid zero-peer discover result.
	emptyDiscover := `{"operation":"discover","peers":[]}`
	if err := registry.AcceptService(*discoverOp, emptyDiscover); err != nil {
		t.Fatalf("empty discover result rejected: %v", err)
	}
	decoded, err := nearby.DecodeResult(emptyDiscover)
	if err != nil || decoded.Operation != nearby.Discover || len(decoded.Peers) != 0 {
		t.Fatalf("DecodeResult empty discover = (%+v, %v)", decoded, err)
	}

	// Valid discover result with 2 peers (port 0 permitted on discovered peers, bounded TXT).
	twoPeers := fmt.Sprintf(
		`{"operation":"discover","peers":[{"id":%q,"name":"Desk","serviceType":"_gofastr._tcp.","port":0},{"id":%q,"name":"Synth","serviceType":"_gofastr._tcp.","port":8080,"attributes":{"v":"2","role":"peer"}}]}`,
		validPeerID1, validPeerID2,
	)
	if err := registry.AcceptService(*discoverOp, twoPeers); err != nil {
		t.Fatalf("two-peer discover result rejected: %v", err)
	}
	decoded, err = nearby.DecodeResult(twoPeers)
	if err != nil || len(decoded.Peers) != 2 || decoded.Peers[1].Attributes["role"] != "peer" {
		t.Fatalf("DecodeResult two peers = (%+v, %v)", decoded, err)
	}

	// Valid advertise result (OS-deduplicated name).
	validAdv := fmt.Sprintf(`{"operation":"advertise","registrationId":%q,"name":"Desk (2)"}`, validAdvID1)
	if err := registry.AcceptService(*advertiseOp, validAdv); err != nil {
		t.Fatalf("valid advertise result rejected: %v", err)
	}

	// Valid stop-advertise results (stopped true and false).
	for _, raw := range []string{
		fmt.Sprintf(`{"operation":"stop-advertise","stopped":true,"registrationId":%q}`, validAdvID1),
		fmt.Sprintf(`{"operation":"stop-advertise","stopped":false,"registrationId":%q}`, validAdvID1),
		`{"operation":"stop-advertise","stopped":false}`,
	} {
		if err := registry.AcceptService(*stopOp, raw); err != nil {
			t.Fatalf("valid stop-advertise result %s rejected: %v", raw, err)
		}
	}

	// Invalid results must be rejected.
	invalidResults := []struct {
		name string
		op   *extension.ServiceOperation
		raw  string
	}{
		{"unknown-field", discoverOp, `{"operation":"discover","peers":[],"extra":1}`},
		{"trailing-json", discoverOp, `{"operation":"discover","peers":[]} {}`},
		{"missing-peers-array", discoverOp, `{"operation":"discover"}`},
		{"null-peers-array", discoverOp, `{"operation":"discover","peers":null}`},
		{"wrong-operation", discoverOp, validAdv},
		{"exceeds-request-max-peers", discoverOp, fmt.Sprintf(
			`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_gofastr._tcp.","port":1},{"id":%q,"name":"B","serviceType":"_gofastr._tcp.","port":2},{"id":"peer-11111111111111111111111111111111","name":"C","serviceType":"_gofastr._tcp.","port":3}]}`,
			validPeerID1, validPeerID2,
		)},
		{"duplicate-peer-id", discoverOp, fmt.Sprintf(
			`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_gofastr._tcp.","port":1},{"id":%q,"name":"B","serviceType":"_gofastr._tcp.","port":2}]}`,
			validPeerID1, validPeerID1,
		)},
		{"raw-mac-peer-id", discoverOp, `{"operation":"discover","peers":[{"id":"aa:bb:cc:dd:ee:ff","name":"A","serviceType":"_gofastr._tcp.","port":1}]}`},
		{"mismatched-peer-service-type", discoverOp, fmt.Sprintf(
			`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_other._tcp.","port":1}]}`,
			validPeerID1,
		)},
		{"peer-negative-port", discoverOp, fmt.Sprintf(
			`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_gofastr._tcp.","port":-1}]}`,
			validPeerID1,
		)},
		{"peer-port-too-high", discoverOp, fmt.Sprintf(
			`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_gofastr._tcp.","port":65536}]}`,
			validPeerID1,
		)},
		{"peer-control-char-name", discoverOp, fmt.Sprintf(
			`{"operation":"discover","peers":[{"id":%q,"name":"Bad\r\nName","serviceType":"_gofastr._tcp.","port":1}]}`,
			validPeerID1,
		)},
		{"peer-oversized-txt-value", discoverOp, fmt.Sprintf(
			`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_gofastr._tcp.","port":1,"attributes":{"k":%q}}]}`,
			validPeerID1, strings.Repeat("x", nearby.MaxAttributeValueBytes+1),
		)},
		{"discover-with-adv-fields", discoverOp, fmt.Sprintf(`{"operation":"discover","peers":[],"registrationId":%q}`, validAdvID1)},
		{"advertise-missing-id", advertiseOp, `{"operation":"advertise","name":"Desk"}`},
		{"advertise-bad-id", advertiseOp, fmt.Sprintf(`{"operation":"advertise","registrationId":%q,"name":"Desk"}`, validPeerID1)},
		{"advertise-empty-name", advertiseOp, fmt.Sprintf(`{"operation":"advertise","registrationId":%q,"name":""}`, validAdvID1)},
		{"advertise-with-peers", advertiseOp, fmt.Sprintf(`{"operation":"advertise","registrationId":%q,"name":"Desk","peers":[]}`, validAdvID1)},
		{"advertise-with-stopped", advertiseOp, fmt.Sprintf(`{"operation":"advertise","registrationId":%q,"name":"Desk","stopped":true}`, validAdvID1)},
		{"stop-mismatched-id", stopOp, fmt.Sprintf(`{"operation":"stop-advertise","stopped":true,"registrationId":%q}`, validAdvID2)},
		{"stop-bad-id", stopOp, `{"operation":"stop-advertise","stopped":true,"registrationId":"bad"}`},
		{"stop-with-name", stopOp, fmt.Sprintf(`{"operation":"stop-advertise","stopped":true,"registrationId":%q,"name":"Desk"}`, validAdvID1)},
		{"stop-with-peers", stopOp, `{"operation":"stop-advertise","stopped":false,"peers":[]}`},
	}

	for _, tc := range invalidResults {
		t.Run(tc.name, func(t *testing.T) {
			if err := registry.AcceptService(*tc.op, tc.raw); err == nil {
				t.Fatalf("AcceptService accepted invalid result %s", tc.raw)
			}
		})
	}
}

func TestNativeUIServiceExtensionAdmission(t *testing.T) {
	var lastOutcome nativeui.ServiceResult
	var lastDecoded nearby.Result

	app, err := nativeui.NewWithExtensions(
		"/peers",
		[]extension.Definition{nearby.Definition()},
		nativeui.Route{
			Path: "/peers",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Nearby peers",
					Text:  "Discover or share local-network peers.",
					Actions: []nativeui.Action{
						{ID: "discover", Label: "Find peers"},
						{ID: "advertise", Label: "Share session"},
						{ID: "stop", Label: "Stop sharing"},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"discover": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					op, err := nearby.Service(nearby.Request{
						Operation:      nearby.Discover,
						ServiceType:    "_gofastr._tcp.",
						DurationMillis: 4000,
						MaxPeers:       4,
					})
					if err != nil {
						return nativeui.Result{}, err
					}
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "nearby", Extension: op}}, nil
				},
				"advertise": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					op, err := nearby.Service(nearby.Request{
						Operation:   nearby.Advertise,
						ServiceType: "_gofastr._tcp.",
						Name:        "ChordHarp Studio",
						Port:        5150,
						Attributes:  map[string]string{"v": "1"},
					})
					if err != nil {
						return nativeui.Result{}, err
					}
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "nearby", Extension: op}}, nil
				},
				"stop": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					op, err := nearby.Service(nearby.Request{
						Operation:      nearby.StopAdvertise,
						RegistrationID: validAdvID1,
					})
					if err != nil {
						return nativeui.Result{}, err
					}
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "nearby", Extension: op}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{
				"nearby": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
					lastOutcome = res
					if res.Status == nativeui.EffectCompleted {
						decoded, err := nearby.DecodeResult(res.Extension)
						if err != nil {
							return nativeui.Result{}, err
						}
						lastDecoded = decoded
						return nativeui.Result{Announcement: fmt.Sprintf("completed %s", decoded.Operation)}, nil
					}
					return nativeui.Result{Announcement: string(res.Status)}, nil
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	// Connected Android renderer advertising gofastr.nearby/v1.
	session := nativeuitest.Open(t, app, "/peers", "android", nearby.Name)

	// 1. Discover flow: invalid peer payload rejected, then valid peer payload accepted.
	issued := session.Action("discover", nil)
	if issued.Error != nil || issued.ServiceID == "" || issued.Response == nil || issued.Response.Service == nil || issued.Response.Service.Extension == nil {
		t.Fatalf("discover did not issue service extension request: %+v", issued)
	}
	rejected := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"discover","peers":[{"id":"aa:bb:cc:dd:ee:ff","name":"Leak","serviceType":"_gofastr._tcp.","port":8080}]}`,
	})
	if rejected.Error == nil || rejected.Error.Code != "validation" {
		t.Fatalf("expected validation error for raw MAC peer ID, got %+v", rejected)
	}
	done := session.ServiceResult(issued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted,
		Extension: fmt.Sprintf(
			`{"operation":"discover","peers":[{"id":%q,"name":"Desk","serviceType":"_gofastr._tcp.","port":5150,"attributes":{"v":"1"}}]}`,
			validPeerID1,
		),
	})
	if done.Error != nil || done.Response == nil || done.Response.Announcement != "completed discover" {
		t.Fatalf("discover completion failed: %+v", done)
	}
	if len(lastDecoded.Peers) != 1 || lastDecoded.Peers[0].ID != validPeerID1 {
		t.Fatalf("unexpected decoded discover result: %+v", lastDecoded)
	}

	// 2. Advertise flow.
	advIssued := session.Action("advertise", nil)
	if advIssued.Error != nil || advIssued.ServiceID == "" {
		t.Fatalf("advertise did not issue service request: %+v", advIssued)
	}
	advDone := session.ServiceResult(advIssued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: fmt.Sprintf(`{"operation":"advertise","registrationId":%q,"name":"ChordHarp Studio (2)"}`, validAdvID1),
	})
	if advDone.Error != nil || lastDecoded.RegistrationID != validAdvID1 || lastDecoded.Name != "ChordHarp Studio (2)" {
		t.Fatalf("advertise completion failed: %+v decoded=%+v", advDone, lastDecoded)
	}

	// 3. Stop-advertise flow.
	stopIssued := session.Action("stop", nil)
	if stopIssued.Error != nil || stopIssued.ServiceID == "" {
		t.Fatalf("stop did not issue service request: %+v", stopIssued)
	}
	stopDone := session.ServiceResult(stopIssued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: fmt.Sprintf(`{"operation":"stop-advertise","stopped":true,"registrationId":%q}`, validAdvID1),
	})
	if stopDone.Error != nil || !lastDecoded.Stopped || lastDecoded.RegistrationID != validAdvID1 {
		t.Fatalf("stop completion failed: %+v decoded=%+v", stopDone, lastDecoded)
	}

	// 4. Non-completed status (cancelled) must not carry extension payload and reaches continuation.
	cancelIssued := session.Action("discover", nil)
	badCancel := session.ServiceResult(cancelIssued, nativeui.ServiceResult{
		Status:    nativeui.EffectCancelled,
		Extension: `{"operation":"discover","peers":[]}`,
	})
	if badCancel.Error == nil || badCancel.Error.Code != "validation" {
		t.Fatalf("expected validation error for cancelled result with payload, got %+v", badCancel)
	}
	cancelDone := session.ServiceResult(cancelIssued, nativeui.ServiceResult{
		Status:  nativeui.EffectCancelled,
		Message: "Nearby discovery cancelled.",
	})
	if cancelDone.Error != nil || lastOutcome.Status != nativeui.EffectCancelled {
		t.Fatalf("cancelled settlement failed: %+v outcome=%+v", cancelDone, lastOutcome)
	}

	// 5. A UIKit renderer that reports gofastr.nearby/v1 runs the same flow.
	iosSession := nativeuitest.Open(t, app, "/peers", "uikit", nearby.Name)
	iosIssued := iosSession.Action("discover", nil)
	if iosIssued.Error != nil || iosIssued.ServiceID == "" || iosIssued.Response == nil || iosIssued.Response.Service == nil ||
		iosIssued.Response.Service.Extension == nil || iosIssued.Response.Service.Extension.Name != nearby.Name {
		t.Fatalf("uikit discover did not issue service extension request: %+v", iosIssued)
	}
	iosDone := iosSession.ServiceResult(iosIssued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted,
		Extension: fmt.Sprintf(
			`{"operation":"discover","peers":[{"attributes":{"v":"1"},"id":%q,"name":"Pixel Studio","port":5150,"serviceType":"_gofastr._tcp."}]}`,
			validPeerID2,
		),
	})
	if iosDone.Error != nil || len(lastDecoded.Peers) != 1 || lastDecoded.Peers[0].ID != validPeerID2 {
		t.Fatalf("uikit discover completion failed: %+v decoded=%+v", iosDone, lastDecoded)
	}
	iosAdv := iosSession.Action("advertise", nil)
	iosAdvDone := iosSession.ServiceResult(iosAdv, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: fmt.Sprintf(`{"name":"ChordHarp Studio","operation":"advertise","registrationId":%q}`, validAdvID2),
	})
	if iosAdvDone.Error != nil || lastDecoded.RegistrationID != validAdvID2 {
		t.Fatalf("uikit advertise completion failed: %+v decoded=%+v", iosAdvDone, lastDecoded)
	}
	iosStop := iosSession.Action("stop", nil)
	iosStopDone := iosSession.ServiceResult(iosStop, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: fmt.Sprintf(`{"operation":"stop-advertise","registrationId":%q,"stopped":false}`, validAdvID1),
	})
	if iosStopDone.Error != nil || lastDecoded.Stopped {
		t.Fatalf("uikit stop completion failed: %+v decoded=%+v", iosStopDone, lastDecoded)
	}

	// 6. Renderer without gofastr.nearby/v1 settles as unsupported without payload.
	unsupportedSession := nativeuitest.Open(t, app, "/peers", "uikit")
	unsupportedIssued := unsupportedSession.Action("discover", nil)
	if unsupportedIssued.Error != nil || unsupportedIssued.ServiceID == "" {
		t.Fatalf("expected service task for renderer-side unsupported settlement: %+v", unsupportedIssued)
	}
	badUnsupported := unsupportedSession.ServiceResult(unsupportedIssued, nativeui.ServiceResult{
		Status:    nativeui.EffectUnsupported,
		Extension: `{"operation":"discover","peers":[]}`,
	})
	if badUnsupported.Error == nil || badUnsupported.Error.Code != "validation" {
		t.Fatalf("expected validation error for unsupported result with payload, got %+v", badUnsupported)
	}
	unsupportedDone := unsupportedSession.ServiceResult(unsupportedIssued, nativeui.ServiceResult{
		Status:  nativeui.EffectUnsupported,
		Message: "Nearby peer discovery is unavailable on this device.",
	})
	if unsupportedDone.Error != nil || lastOutcome.Status != nativeui.EffectUnsupported {
		t.Fatalf("unsupported settlement failed: %+v outcome=%+v", unsupportedDone, lastOutcome)
	}

	// 7. An app that did not register nearby.Definition() rejects nearby service operations.
	unregisteredApp, err := nativeui.New("/peers", nativeui.Route{
		Path: "/peers",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Peers", Text: "Peers", Actions: []nativeui.Action{{ID: "discover", Label: "Find"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"discover": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := nearby.Service(nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp."})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "nearby", Extension: op}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"nearby": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	unregisteredSession := nativeuitest.Open(t, unregisteredApp, "/peers", "android")
	unregisteredReply := unregisteredSession.Action("discover", nil)
	if unregisteredReply.Error == nil {
		t.Fatalf("expected unregistered extension request to fail, got %+v", unregisteredReply)
	}
}
