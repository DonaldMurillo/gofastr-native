package haptics_test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/haptics"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

func TestLibraryContract(t *testing.T) {
	def := haptics.Definition()
	extensiontest.Check(t, def)
	if problems := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets)); len(problems) != 0 {
		t.Fatalf("extensionlint errors: %v", problems)
	}
	m := def.Manifest
	if m.Name != haptics.Name || m.Kind != extension.ServiceKind || m.API != extension.APIVersion {
		t.Fatalf("manifest identity = %q kind=%q api=%d", m.Name, m.Kind, m.API)
	}
	if m.IOS.Factory != "GofastrHaptics" || m.Android == nil || m.Android.Factory != "GofastrHaptics" || m.WebView.Script != "haptics.js" {
		t.Fatalf("unexpected adapters: ios=%+v android=%+v webview=%+v", m.IOS, m.Android, m.WebView)
	}
	if !m.OffersService() {
		t.Fatal("haptics must offer its own service capability")
	}
}

func TestServiceValidRequests(t *testing.T) {
	registry, err := extension.New(haptics.Definition())
	if err != nil {
		t.Fatal(err)
	}
	var requests []haptics.Request
	for _, style := range haptics.Styles {
		requests = append(requests, haptics.Request{Style: style})
		if style.Impact() {
			requests = append(requests, haptics.Request{Style: style, Intensity: 1}, haptics.Request{Style: style, Intensity: 0.01})
		}
	}
	for _, req := range requests {
		op, err := haptics.Service(req)
		if err != nil {
			t.Fatalf("Service(%+v): %v", req, err)
		}
		if op.Name != haptics.Name {
			t.Fatalf("op.Name = %q", op.Name)
		}
		if err := registry.ValidateService(*op); err != nil {
			t.Fatalf("registry rejected %s: %v", op.Payload, err)
		}
		var decoded haptics.Request
		if err := json.Unmarshal([]byte(op.Payload), &decoded); err != nil || decoded != req {
			t.Fatalf("payload %s round-trips to %+v (%v)", op.Payload, decoded, err)
		}
	}
	op, _ := haptics.Service(haptics.Request{Style: haptics.Success})
	if op.Payload != `{"style":"success"}` {
		t.Fatalf("default intensity must be omitted on the wire, got %s", op.Payload)
	}
}

func TestInvalidRequestsRejected(t *testing.T) {
	registry, err := extension.New(haptics.Definition())
	if err != nil {
		t.Fatal(err)
	}
	for name, req := range map[string]haptics.Request{
		"empty-style":            {},
		"unknown-style":          {Style: "buzz"},
		"uppercase-style":        {Style: "Light"},
		"negative-intensity":     {Style: haptics.Light, Intensity: -0.1},
		"intensity-too-high":     {Style: haptics.Heavy, Intensity: 1.01},
		"nan-intensity":          {Style: haptics.Medium, Intensity: math.NaN()},
		"inf-intensity":          {Style: haptics.Medium, Intensity: math.Inf(1)},
		"selection-intensity":    {Style: haptics.Selection, Intensity: 0.5},
		"notification-intensity": {Style: haptics.Error, Intensity: 0.5},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := haptics.Service(req); err == nil {
				t.Fatalf("Service accepted %+v", req)
			}
		})
	}
	for _, payload := range []string{
		``,
		`null`,
		`[]`,
		`{}`,
		`{"style":"light","extra":1}`,
		`{"style":"light"} {}`,
		`{"style":"light","intensity":"0.5"}`,
		`{"style":"light","intensity":true}`,
		`{"style":"light","intensity":2}`,
		`{"style":"warning","intensity":0.3}`,
		`{"style":7}`,
	} {
		if err := registry.ValidateService(extension.ServiceOperation{Name: haptics.Name, Payload: payload}); err == nil {
			t.Fatalf("ValidateService accepted %q", payload)
		}
	}
	if err := registry.ValidateService(extension.ServiceOperation{Name: "other.haptics/v1", Payload: `{"style":"light"}`}); err == nil {
		t.Fatal("ValidateService accepted a foreign name")
	}
}

func TestResults(t *testing.T) {
	registry, err := extension.New(haptics.Definition())
	if err != nil {
		t.Fatal(err)
	}
	op, err := haptics.Service(haptics.Request{Style: haptics.Rigid, Intensity: 0.4})
	if err != nil {
		t.Fatal(err)
	}
	for raw, want := range map[string]bool{`{"played":true}`: true, `{"played":false}`: false} {
		if err := registry.AcceptService(*op, raw); err != nil {
			t.Fatalf("AcceptService(%s): %v", raw, err)
		}
		got, err := haptics.DecodeResult(raw)
		if err != nil || got.Played != want {
			t.Fatalf("DecodeResult(%s) = %+v, %v", raw, got, err)
		}
	}
	for _, raw := range []string{
		``, `{}`, `null`, `{"played":null}`, `{"played":"yes"}`, `{"played":1}`,
		`{"played":true,"extra":1}`, `{"played":true} {}`, `[true]`,
		`{"played":true,"pad":"` + strings.Repeat("x", extension.MaxServiceResult) + `"}`,
	} {
		if err := registry.AcceptService(*op, raw); err == nil {
			t.Fatalf("AcceptService accepted %q", raw)
		}
		if _, err := haptics.DecodeResult(raw); err == nil {
			t.Fatalf("DecodeResult accepted %q", raw)
		}
	}
}

func TestNativeUIServiceFlow(t *testing.T) {
	var last nativeui.ServiceResult
	var decoded haptics.Result
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{haptics.Definition()}, nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Feedback", Text: "Tap to feel a success pattern.", Actions: []nativeui.Action{{ID: "tap", Label: "Tap"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"tap": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := haptics.Service(haptics.Request{Style: haptics.Success})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "haptic", Extension: op}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"haptic": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
				last = res
				if res.Status == nativeui.EffectCompleted {
					value, err := haptics.DecodeResult(res.Extension)
					if err != nil {
						return nativeui.Result{}, err
					}
					decoded = value
				}
				return nativeui.Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, renderer := range []string{"uikit", "android", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			session := nativeuitest.Open(t, app, "/", renderer, haptics.Name)
			issued := session.Action("tap", nil)
			if issued.Error != nil || issued.ServiceID == "" {
				t.Fatalf("tap did not issue a service request: %+v", issued)
			}
			bad := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"played":"maybe"}`})
			if bad.Error == nil || bad.Error.Code != "validation" {
				t.Fatalf("invalid result was not rejected: %+v", bad)
			}
			done := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"played":true}`})
			if done.Error != nil || last.Status != nativeui.EffectCompleted || !decoded.Played {
				t.Fatalf("completion failed: %+v last=%+v decoded=%+v", done, last, decoded)
			}
		})
	}
}

// TestWebViewAdapter runs haptics.js in Node with a stub navigator.
func TestWebViewAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable: WebView adapter NOT RUN")
	}
	script, err := os.ReadFile("haptics.js")
	if err != nil {
		t.Fatal(err)
	}
	harness := `'use strict';
const vm = require('node:vm');
const assert = require('node:assert');
const calls = [];
const same = (actual, expected) => assert.strictEqual(JSON.stringify(actual), JSON.stringify(expected));
async function run(navigator) {
  const window = {};
  vm.runInNewContext(process.argv[2], { window, navigator, document: { visibilityState: 'visible' } });
  const [adapter] = window.__gofastr_service_extension_definitions;
  assert.strictEqual(adapter.name, 'gofastr.haptics/v1');
  return adapter;
}
(async () => {
  const absent = await run({});
  same(absent.capabilities(), { 'gofastr.haptics/v1': 'fallback' });
  same(await absent.perform({ style: 'light' }), { status: 'completed', result: { played: false } });
  const present = await run({ vibrate: pattern => { calls.push(pattern); return true; } });
  same(present.capabilities(), { 'gofastr.haptics/v1': 'available' });
  same(await present.perform({ style: 'heavy', intensity: 1 }), { status: 'completed', result: { played: true } });
  same(await present.perform({ style: 'error' }), { status: 'completed', result: { played: true } });
  same(calls, [[45], [40, 50, 40, 50, 40]]);
  for (const bad of [{ style: 'buzz' }, { style: 'success', intensity: 0.5 }, { style: 'light', extra: 1 }, { style: 'light', intensity: 2 }]) {
    await assert.rejects(present.perform(bad));
  }
})().catch(error => { console.error(error); process.exit(1); });
`
	path := filepath.Join(t.TempDir(), "harness.cjs")
	if err := os.WriteFile(path, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(node, path, string(script)).CombinedOutput(); err != nil {
		t.Fatalf("WebView adapter: %v\n%s", err, output)
	}
}
