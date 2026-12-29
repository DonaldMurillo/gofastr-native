package nearby_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/nearby"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

const (
	validPeerID1 = "peer-0123456789abcdef0123456789abcdef"
	validPeerID2 = "peer-fedcba9876543210fedcba9876543210"
	validAdvID1  = "adv-0123456789abcdef0123456789abcdef"
	validAdvID2  = "adv-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func mustRegistry(t *testing.T) *extension.Registry {
	t.Helper()
	r, err := extension.New(nearby.Definition())
	mustErr(t, err)
	return r
}

func TestLibraryContract(t *testing.T) {
	def := nearby.Definition()
	extensiontest.Check(t, def)
	if problems := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets)); len(problems) != 0 {
		t.Fatalf("extensionlint errors: %v", problems)
	}
	if def.Manifest.Name != nearby.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.API != extension.APIVersion || def.Manifest.HasWebView() {
		t.Fatalf("unexpected manifest: %+v", def.Manifest)
	}
	if def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrNearby" || !def.Manifest.HasIOS() || def.Manifest.IOS.Factory != "GofastrNearbyService" ||
		len(def.Manifest.IOS.Sources) != 1 || def.Manifest.IOS.Sources[0] != "GofastrNearby.swift" {
		t.Fatalf("unexpected adapters: ios=%+v android=%+v", def.Manifest.IOS, def.Manifest.Android)
	}
	for _, source := range append(append([]string{}, def.Manifest.IOS.Sources...), def.Manifest.Android.Sources...) {
		if content, err := def.Assets.ReadFile(source); err != nil || len(content) == 0 {
			t.Fatalf("adapter source %s is not embedded: %v", source, err)
		}
	}
}

func TestIOSAdapterMirrorsPolicy(t *testing.T) {
	content, err := nearby.Definition().Assets.ReadFile("GofastrNearby.swift")
	mustErr(t, err)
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
		`"NSBonjourServices"`, `"NSLocalNetworkUsageDescription"`,
		"NetServiceBrowser()", "guard context.canPresent else",
		`case "discover":`, `case "advertise":`, `case "stop-advertise":`,
	} {
		mustErrLogIf(t, !strings.Contains(swift, want), "GofastrNearby.swift is missing %q", want)
	}
}

func TestServiceDefaultsAndValidRequests(t *testing.T) {
	op, err := nearby.Service(nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp."})
	mustErrIf(t, err != nil || op.Name != nearby.Name, "discover default: op=%+v err=%v", op, err)
	var decoded nearby.Request
	if err := json.Unmarshal([]byte(op.Payload), &decoded); err != nil || decoded.DurationMillis != nearby.DefaultDurationMillis || decoded.MaxPeers != nearby.DefaultMaxPeers {
		t.Fatalf("defaults = (%+v, %v)", decoded, err)
	}
	for _, req := range []nearby.Request{
		{Operation: nearby.Discover, ServiceType: "_a._udp.", DurationMillis: 1, MaxPeers: 1},
		{Operation: nearby.Discover, ServiceType: "_my-app-1234567._tcp.", DurationMillis: nearby.MaxDurationMillis, MaxPeers: nearby.MaxPeers},
	} {
		if _, err := nearby.Service(req); err != nil {
			t.Fatalf("valid discover %+v rejected: %v", req, err)
		}
	}
	registry := mustRegistry(t)
	advOp, err := nearby.Service(nearby.Request{
		Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: strings.Repeat("a", nearby.MaxNameBytes), Port: nearby.MaxPort,
		Attributes: map[string]string{
			"v": "1", "role": "host", "flag": "", "k4": "a", "k5": "b", "k6": "c", "k7": "d",
			strings.Repeat("k", nearby.MaxAttributeKeyBytes): strings.Repeat("v", nearby.MaxAttributeValueBytes),
		},
	})
	mustErrIf(t, err != nil || registry.ValidateService(*advOp) != nil, "valid advertise rejected: %v", err)
	for _, id := range []string{"", validAdvID1} {
		stopOp, err := nearby.Service(nearby.Request{Operation: nearby.StopAdvertise, RegistrationID: id})
		mustErrIf(t, err != nil || registry.ValidateService(*stopOp) != nil, "valid stop-advertise (%q) rejected: %v", id, err)
	}
}

func TestInvalidRequestsRejected(t *testing.T) {
	registry := mustRegistry(t)
	for _, tc := range []struct {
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
		{"advertise-empty-name", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Port: 8080}},
		{"advertise-blank-name", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "   ", Port: 8080}},
		{"advertise-control-name", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio\nOne", Port: 8080}},
		{"advertise-oversized-name", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: strings.Repeat("a", nearby.MaxNameBytes+1), Port: 8080}},
		{"advertise-oversized-utf8-name", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: strings.Repeat("é", 32), Port: 8080}},
		{"advertise-port-zero", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio"}},
		{"advertise-port-negative", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: -5}},
		{"advertise-port-too-high", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 65536}},
		{"advertise-too-many-attrs", nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Studio", Port: 8080, Attributes: map[string]string{"k1": "1", "k2": "2", "k3": "3", "k4": "4", "k5": "5", "k6": "6", "k7": "7", "k8": "8", "k9": "9"}}},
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
	} {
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
	for _, payload := range []string{
		`{"operation":"discover","serviceType":"_gofastr._tcp.","durationMillis":1000,"maxPeers":4,"extra":true}`,
		`{"operation":"discover","serviceType":"_gofastr._tcp.","durationMillis":1000,"maxPeers":4} {}`,
		`{"operation":"discover","serviceType":"_gofastr._tcp."}`,
		`{"operation":"discover","serviceType":"_gofastr._tcp.","durationMillis":0,"maxPeers":4}`,
		`{"operation":"discover","serviceType":"_gofastr._tcp.","durationMillis":1000,"maxPeers":0}`,
		`{"operation":"discover","serviceType":"_gofastr._tcp.","durationMillis":1000,"maxPeers":4,"attributes":{}}`,
		`{"operation":"stop-advertise","attributes":{}}`,
	} {
		if err := registry.ValidateService(extension.ServiceOperation{Name: nearby.Name, Payload: payload}); err == nil {
			t.Fatalf("ValidateService accepted invalid raw payload: %s", payload)
		}
	}
	if err := registry.ValidateService(extension.ServiceOperation{Name: "other.nearby/v1", Payload: `{"operation":"stop-advertise"}`}); err == nil {
		t.Fatal("ValidateService accepted wrong extension name")
	}
}

func TestResultValidationAndAcceptance(t *testing.T) {
	registry := mustRegistry(t)
	mustOp := func(req nearby.Request) *extension.ServiceOperation {
		t.Helper()
		op, err := nearby.Service(req)
		mustErr(t, err)
		return op
	}
	discoverOp := mustOp(nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp.", DurationMillis: 3000, MaxPeers: 2})
	advertiseOp := mustOp(nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "Desk", Port: 4242})
	stopOp := mustOp(nearby.Request{Operation: nearby.StopAdvertise, RegistrationID: validAdvID1})
	emptyDiscover := `{"operation":"discover","peers":[]}`
	mustErrf(t, registry.AcceptService(*discoverOp, emptyDiscover), "empty discover rejected")
	if d, err := nearby.DecodeResult(emptyDiscover); err != nil || d.Operation != nearby.Discover || len(d.Peers) != 0 {
		t.Fatalf("DecodeResult empty discover = (%+v, %v)", d, err)
	}
	twoPeers := fmt.Sprintf(`{"operation":"discover","peers":[{"id":%q,"name":"Desk","serviceType":"_gofastr._tcp.","port":0},{"id":%q,"name":"Synth","serviceType":"_gofastr._tcp.","port":8080,"attributes":{"v":"2","role":"peer"}}]}`, validPeerID1, validPeerID2)
	mustErrf(t, registry.AcceptService(*discoverOp, twoPeers), "two-peer discover rejected")
	if d, err := nearby.DecodeResult(twoPeers); err != nil || len(d.Peers) != 2 || d.Peers[1].Attributes["role"] != "peer" {
		t.Fatalf("DecodeResult two peers = (%+v, %v)", d, err)
	}
	validAdv := fmt.Sprintf(`{"operation":"advertise","registrationId":%q,"name":"Desk (2)"}`, validAdvID1)
	mustErrf(t, registry.AcceptService(*advertiseOp, validAdv), "valid advertise rejected")
	for _, raw := range []string{
		fmt.Sprintf(`{"operation":"stop-advertise","stopped":true,"registrationId":%q}`, validAdvID1),
		fmt.Sprintf(`{"operation":"stop-advertise","stopped":false,"registrationId":%q}`, validAdvID1),
		`{"operation":"stop-advertise","stopped":false}`,
	} {
		mustErrf(t, registry.AcceptService(*stopOp, raw), "valid stop-advertise %s rejected", raw)
	}
	for _, tc := range []struct {
		name string
		op   *extension.ServiceOperation
		raw  string
	}{
		{"unknown-field", discoverOp, `{"operation":"discover","peers":[],"extra":1}`},
		{"trailing-json", discoverOp, `{"operation":"discover","peers":[]} {}`},
		{"missing-peers-array", discoverOp, `{"operation":"discover"}`},
		{"null-peers-array", discoverOp, `{"operation":"discover","peers":null}`},
		{"wrong-operation", discoverOp, validAdv},
		{"exceeds-request-max-peers", discoverOp, fmt.Sprintf(`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_gofastr._tcp.","port":1},{"id":%q,"name":"B","serviceType":"_gofastr._tcp.","port":2},{"id":"peer-11111111111111111111111111111111","name":"C","serviceType":"_gofastr._tcp.","port":3}]}`, validPeerID1, validPeerID2)},
		{"duplicate-peer-id", discoverOp, fmt.Sprintf(`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_gofastr._tcp.","port":1},{"id":%q,"name":"B","serviceType":"_gofastr._tcp.","port":2}]}`, validPeerID1, validPeerID1)},
		{"raw-mac-peer-id", discoverOp, `{"operation":"discover","peers":[{"id":"aa:bb:cc:dd:ee:ff","name":"A","serviceType":"_gofastr._tcp.","port":1}]}`},
		{"mismatched-peer-service-type", discoverOp, fmt.Sprintf(`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_other._tcp.","port":1}]}`, validPeerID1)},
		{"peer-negative-port", discoverOp, fmt.Sprintf(`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_gofastr._tcp.","port":-1}]}`, validPeerID1)},
		{"peer-port-too-high", discoverOp, fmt.Sprintf(`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_gofastr._tcp.","port":65536}]}`, validPeerID1)},
		{"peer-control-char-name", discoverOp, fmt.Sprintf(`{"operation":"discover","peers":[{"id":%q,"name":"Bad\r\nName","serviceType":"_gofastr._tcp.","port":1}]}`, validPeerID1)},
		{"peer-oversized-txt-value", discoverOp, fmt.Sprintf(`{"operation":"discover","peers":[{"id":%q,"name":"A","serviceType":"_gofastr._tcp.","port":1,"attributes":{"k":%q}}]}`, validPeerID1, strings.Repeat("x", nearby.MaxAttributeValueBytes+1))},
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
	} {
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
	handleReq := func(req nearby.Request) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			op, err := nearby.Service(req)
			if err != nil {
				return nativeui.Result{}, err
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "nearby", Extension: op}}, nil
		}
	}
	app, err := nativeui.NewWithExtensions("/peers", []extension.Definition{nearby.Definition()}, nativeui.Route{
		Path: "/peers",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Nearby peers", Text: "Discover or share local-network peers.", Actions: []nativeui.Action{
				{ID: "discover", Label: "Find peers"}, {ID: "advertise", Label: "Share session"}, {ID: "stop", Label: "Stop sharing"},
			}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"discover":  handleReq(nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp.", DurationMillis: 4000, MaxPeers: 4}),
			"advertise": handleReq(nearby.Request{Operation: nearby.Advertise, ServiceType: "_gofastr._tcp.", Name: "ChordHarp Studio", Port: 5150, Attributes: map[string]string{"v": "1"}}),
			"stop":      handleReq(nearby.Request{Operation: nearby.StopAdvertise, RegistrationID: validAdvID1}),
		},
		Services: map[string]nativeui.ServiceRespond{"nearby": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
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
		}},
	})
	mustErr(t, err)
	session := nativeuitest.Open(t, app, "/peers", "android", nearby.Name)
	issued := session.Action("discover", nil)
	mustErrIf(t, issued.Error != nil || issued.ServiceID == "" || issued.Response == nil || issued.Response.Service == nil || issued.Response.Service.Extension == nil,
		"discover did not issue service extension request: %+v", issued)
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"discover","peers":[{"id":"aa:bb:cc:dd:ee:ff","name":"Leak","serviceType":"_gofastr._tcp.","port":8080}]}`}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("expected validation error for raw MAC peer ID, got %+v", r)
	}
	if done := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"operation":"discover","peers":[{"id":%q,"name":"Desk","serviceType":"_gofastr._tcp.","port":5150,"attributes":{"v":"1"}}]}`, validPeerID1)}); done.Error != nil || done.Response == nil || done.Response.Announcement != "completed discover" || len(lastDecoded.Peers) != 1 || lastDecoded.Peers[0].ID != validPeerID1 {
		t.Fatalf("discover completion failed: %+v %+v", done, lastDecoded)
	}
	advIssued := session.Action("advertise", nil)
	mustErrIf(t, advIssued.Error != nil || advIssued.ServiceID == "", "advertise failed: %+v", advIssued)
	if r := session.ServiceResult(advIssued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"operation":"advertise","registrationId":%q,"name":"ChordHarp Studio (2)"}`, validAdvID1)}); r.Error != nil || lastDecoded.RegistrationID != validAdvID1 || lastDecoded.Name != "ChordHarp Studio (2)" {
		t.Fatalf("advertise completion failed: %+v %+v", r, lastDecoded)
	}
	stopIssued := session.Action("stop", nil)
	mustErrIf(t, stopIssued.Error != nil || stopIssued.ServiceID == "", "stop failed: %+v", stopIssued)
	if r := session.ServiceResult(stopIssued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"operation":"stop-advertise","stopped":true,"registrationId":%q}`, validAdvID1)}); r.Error != nil || !lastDecoded.Stopped || lastDecoded.RegistrationID != validAdvID1 {
		t.Fatalf("stop completion failed: %+v %+v", r, lastDecoded)
	}
	cancelIssued := session.Action("discover", nil)
	if r := session.ServiceResult(cancelIssued, nativeui.ServiceResult{Status: nativeui.EffectCancelled, Extension: `{"operation":"discover","peers":[]}`}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("expected validation error for cancelled with payload: %+v", r)
	}
	if r := session.ServiceResult(cancelIssued, nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Nearby discovery cancelled."}); r.Error != nil || lastOutcome.Status != nativeui.EffectCancelled {
		t.Fatalf("cancelled settlement failed: %+v %+v", r, lastOutcome)
	}
	iosSession := nativeuitest.Open(t, app, "/peers", "uikit", nearby.Name)
	iosIssued := iosSession.Action("discover", nil)
	mustErrIf(t, iosIssued.Error != nil || iosIssued.ServiceID == "" || iosIssued.Response == nil || iosIssued.Response.Service == nil || iosIssued.Response.Service.Extension == nil || iosIssued.Response.Service.Extension.Name != nearby.Name,
		"uikit discover failed: %+v", iosIssued)
	if r := iosSession.ServiceResult(iosIssued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"operation":"discover","peers":[{"attributes":{"v":"1"},"id":%q,"name":"Pixel Studio","port":5150,"serviceType":"_gofastr._tcp."}]}`, validPeerID2)}); r.Error != nil || len(lastDecoded.Peers) != 1 || lastDecoded.Peers[0].ID != validPeerID2 {
		t.Fatalf("uikit discover completion failed: %+v %+v", r, lastDecoded)
	}
	if r := iosSession.ServiceResult(iosSession.Action("advertise", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"name":"ChordHarp Studio","operation":"advertise","registrationId":%q}`, validAdvID2)}); r.Error != nil || lastDecoded.RegistrationID != validAdvID2 {
		t.Fatalf("uikit advertise completion failed: %+v %+v", r, lastDecoded)
	}
	if r := iosSession.ServiceResult(iosSession.Action("stop", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"operation":"stop-advertise","registrationId":%q,"stopped":false}`, validAdvID1)}); r.Error != nil || lastDecoded.Stopped {
		t.Fatalf("uikit stop completion failed: %+v %+v", r, lastDecoded)
	}
	unsupportedSession := nativeuitest.Open(t, app, "/peers", "uikit")
	unsupportedIssued := unsupportedSession.Action("discover", nil)
	mustErrIf(t, unsupportedIssued.Error != nil || unsupportedIssued.ServiceID == "", "expected service task for renderer-side unsupported settlement: %+v", unsupportedIssued)
	if r := unsupportedSession.ServiceResult(unsupportedIssued, nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Extension: `{"operation":"discover","peers":[]}`}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("expected validation error for unsupported with payload: %+v", r)
	}
	if r := unsupportedSession.ServiceResult(unsupportedIssued, nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Nearby peer discovery is unavailable on this device."}); r.Error != nil || lastOutcome.Status != nativeui.EffectUnsupported {
		t.Fatalf("unsupported settlement failed: %+v %+v", r, lastOutcome)
	}
	unregisteredApp, err := nativeui.New("/peers", nativeui.Route{
		Path: "/peers",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Peers", Text: "Peers", Actions: []nativeui.Action{{ID: "discover", Label: "Find"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"discover": handleReq(nearby.Request{Operation: nearby.Discover, ServiceType: "_gofastr._tcp."})},
		Services: map[string]nativeui.ServiceRespond{"nearby": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
			return nativeui.Result{}, nil
		}},
	})
	mustErr(t, err)
	if r := nativeuitest.Open(t, unregisteredApp, "/peers", "android").Action("discover", nil); r.Error == nil {
		t.Fatalf("expected unregistered extension request to fail, got %+v", r)
	}
}

func TestAndroidNearbyPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes, "NearbyPolicy.java", filepath.Join("testdata", "NearbyPolicyTest.java")).CombinedOutput(); err != nil {
		t.Fatalf("compile NearbyPolicy.java and JVM fixture: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.NearbyPolicyTest").CombinedOutput()
	mustErrIf(t, err != nil, "run NearbyPolicyTest: %v\n%s", err, output)
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidNearbyAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	extensions, err := renderandroid.Sources.ReadFile("Extensions.java")
	mustErr(t, err)
	extensionsFile := filepath.Join(classes, "Extensions.java")
	mustErr(t, os.WriteFile(extensionsFile, extensions, 0o600))
	stubs, err := filepath.Glob(filepath.Join("testdata", "android", "*.java"))
	mustErr(t, err)
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", classes,
		"GofastrNearby.java", "NearbyPolicy.java", extensionsFile, filepath.Join("testdata", "GofastrNearbyTest.java")}
	if output, err := exec.Command(javac, append(args, stubs...)...).CombinedOutput(); err != nil {
		t.Fatalf("compile nearby adapter JVM fixture: %v\n%s", err, output)
	}
	for _, name := range []string{"queued-cancel", "stop-confirmation", "async-stop-failure", "discovery-stop-failure", "late-registration",
		"lost-service", "subscription-retry", "expired-action", "screen-departure", "local-access"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.GofastrNearbyTest", name)...).CombinedOutput(); err != nil {
				t.Fatalf("run nearby adapter JVM fixture: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidNearbyForegroundScopeWiring(t *testing.T) {
	t.Parallel()
	for source, checks := range map[string][]string{
		"Services.java": {
			"boolean admitted = admittedAction && foreground && !disposed;",
			"admitted ? host.foregroundExtensionScope(owner) : null",
			`((Extensions.ScopedServiceFactory)factory).perform(host, payload, extensionScope, completion);`,
		},
		"GofastrActivity.java": {
			"owner != current || current.retired || !orientationForeground(current)",
			"if(current != frame) endForegroundScreen();",
			"if (!topResumed) endForegroundScreen();",
			"foreground=false;\n        main.removeCallbacks(geofenceMaintenance);\n        endForegroundScreen();",
			"destroyed=true; stopWatch();\n        statusBar.clearOverride();\n        endExtensionScope();",
			"foregroundGeneration++;\n        statusBar.clearOverride();\n        endExtensionScope();",
			"if (previous != null) previous.end();",
			"apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE",
			"boolean admittedAction = f==current && actionGeneration==foregroundGeneration;",
		},
	} {
		body, err := renderandroid.Sources.ReadFile(source)
		mustErr(t, err)
		for _, check := range checks {
			mustErrLogIf(t, !strings.Contains(strings.ReplaceAll(string(body), "\r\n", "\n"), check), "%s missing foreground scope wiring %q", source, check)
		}
	}
}

func TestAndroidNearbyCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	pre := javacheck.RequireRenderer(t.Context(), t, 33)
	classes := pre.CompileExtras(t.Context(), t, nil, "NearbyPolicy.java", "GofastrNearby.java")
	for _, class := range []string{"GofastrNearby", "NearbyPolicy", "NearbyPolicy$Controller", "NearbyPolicy$IdGenerator"} {
		classFile := filepath.Join(classes, "dev", "gofastr", "nativeui", class+".class")
		if _, err := os.Stat(classFile); err != nil {
			t.Fatalf("expected compiled class %s: %v", class, err)
		}
	}
}
