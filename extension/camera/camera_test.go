package camera_test

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/camera"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestLibraryContract(t *testing.T) {
	def := camera.Definition()
	extensiontest.Check(t, def)

	problems := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets))
	if len(problems) != 0 {
		t.Fatalf("extensionlint errors: %v", problems)
	}
	if def.Manifest.Name != camera.Name || def.Manifest.Kind != extension.ComponentKind {
		t.Fatalf("unexpected manifest identity/kind: %+v", def.Manifest)
	}
	if def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrCamera" {
		t.Fatalf("unexpected Android manifest: %+v", def.Manifest.Android)
	}
	if len(def.Manifest.Android.Permissions) != 1 || def.Manifest.Android.Permissions[0] != "android.permission.CAMERA" {
		t.Fatalf("unexpected Android permissions: %+v", def.Manifest.Android.Permissions)
	}
}

func TestConfigValidation(t *testing.T) {
	registry, err := extension.New(camera.Definition())
	if err != nil {
		t.Fatal(err)
	}

	// Zero-value config normalizes defaults cleanly.
	zeroBlock, err := camera.Block("preview", camera.Config{})
	if err != nil {
		t.Fatalf("zero config rejected: %v", err)
	}
	if err := registry.ValidateComponent(zeroBlock); err != nil {
		t.Fatalf("normalized zero config failed ValidateComponent: %v", err)
	}
	if zeroBlock.Destinations != nil {
		t.Fatalf("expected nil destinations for config without actions, got %v", zeroBlock.Destinations)
	}

	// Full valid config with point focus, exposure, front lens, and keyed actions.
	full := camera.DefaultConfig()
	full.Lens = camera.LensFront
	full.Zoom = camera.MaxZoom
	full.Torch = camera.TorchAuto
	full.Focus = camera.PointFocus(0.25, 0.75)
	full.Exposure = camera.Exposure{Mode: camera.ExposureLocked, CompensationEV: -2.5}
	full.HeightDP = camera.MaxHeightDP
	full.Label = strings.Repeat("a", camera.MaxLabelBytes)
	full.Actions = []camera.Action{
		{ID: "library", Label: "Library", Destination: "/photos"},
		{ID: "done", Label: "Done", Destination: "/summary"},
	}
	fullBlock, err := camera.Block("cam-1", full)
	if err != nil {
		t.Fatalf("valid full config rejected: %v", err)
	}
	// Mutating caller pointers/slices after Block must not affect frozen snapshot.
	*full.Focus.PointX = 99
	full.Actions[0].Destination = "/mutated"
	if err := registry.ValidateComponent(fullBlock); err != nil {
		t.Fatalf("full config failed ValidateComponent: %v", err)
	}
	if got := fullBlock.Destinations["action.library"]; got != "/photos" {
		t.Fatalf("action.library destination = %q", got)
	}

	// Boundary values for point focus (0,0) and (1,1), zoom, exposure, and height.
	edge := camera.Config{
		Lens:     camera.LensBack,
		Zoom:     camera.MinZoom,
		Torch:    camera.TorchOn,
		Focus:    camera.PointFocus(0, 1),
		Exposure: camera.Exposure{Mode: camera.ExposureAuto, CompensationEV: camera.MinExposureEV},
		HeightDP: camera.MinHeightDP,
	}
	edgeBlock, err := camera.Block("edge", edge)
	if err != nil || registry.ValidateComponent(edgeBlock) != nil {
		t.Fatalf("boundary config rejected: %v", err)
	}

	// Invalid component IDs.
	for _, badID := range []string{"", "../bad", "has space", "a/b"} {
		if _, err := camera.Block(badID, camera.DefaultConfig()); err == nil {
			t.Errorf("accepted invalid component ID %q", badID)
		}
	}

	// Invalid Config mutations.
	for name, mutate := range map[string]func(*camera.Config){
		"unknown lens":       func(c *camera.Config) { c.Lens = "wide" },
		"zoom below min":     func(c *camera.Config) { c.Zoom = 0.5 },
		"zoom negative":      func(c *camera.Config) { c.Zoom = -1 },
		"zoom negative zero": func(c *camera.Config) { c.Zoom = math.Copysign(0, -1) },
		"zoom above max":     func(c *camera.Config) { c.Zoom = 10.01 },
		"zoom nan":           func(c *camera.Config) { c.Zoom = math.NaN() },
		"zoom inf":           func(c *camera.Config) { c.Zoom = math.Inf(1) },
		"unknown torch":      func(c *camera.Config) { c.Torch = "strobe" },
		"unknown focus":      func(c *camera.Config) { c.Focus.Mode = "manual" },
		"point missing x": func(c *camera.Config) {
			y := 0.5
			c.Focus = camera.Focus{Mode: camera.FocusPoint, PointY: &y}
		},
		"point missing y": func(c *camera.Config) {
			x := 0.5
			c.Focus = camera.Focus{Mode: camera.FocusPoint, PointX: &x}
		},
		"point x negative":  func(c *camera.Config) { c.Focus = camera.PointFocus(-0.01, 0.5) },
		"point x above one": func(c *camera.Config) { c.Focus = camera.PointFocus(1.01, 0.5) },
		"point y nan":       func(c *camera.Config) { c.Focus = camera.PointFocus(0.5, math.NaN()) },
		"point y inf":       func(c *camera.Config) { c.Focus = camera.PointFocus(0.5, math.Inf(-1)) },
		"coords with auto": func(c *camera.Config) {
			x, y := 0.5, 0.5
			c.Focus = camera.Focus{Mode: camera.FocusContinuousAuto, PointX: &x, PointY: &y}
		},
		"coords with locked": func(c *camera.Config) {
			x := 0.5
			c.Focus = camera.Focus{Mode: camera.FocusLocked, PointX: &x}
		},
		"unknown exposure": func(c *camera.Config) { c.Exposure.Mode = "manual" },
		"ev below min":     func(c *camera.Config) { c.Exposure.CompensationEV = -4.01 },
		"ev above max":     func(c *camera.Config) { c.Exposure.CompensationEV = 4.01 },
		"ev nan":           func(c *camera.Config) { c.Exposure.CompensationEV = math.NaN() },
		"ev inf":           func(c *camera.Config) { c.Exposure.CompensationEV = math.Inf(1) },
		"height too small": func(c *camera.Config) { c.HeightDP = camera.MinHeightDP - 1 },
		"height too large": func(c *camera.Config) { c.HeightDP = camera.MaxHeightDP + 1 },
		"label too long":   func(c *camera.Config) { c.Label = strings.Repeat("a", camera.MaxLabelBytes+1) },
		"label control":    func(c *camera.Config) { c.Label = "Camera\npreview" },
		"label invalid utf8": func(c *camera.Config) {
			c.Label = string([]byte{0xff, 0xfe})
		},
		"too many actions": func(c *camera.Config) {
			c.Actions = []camera.Action{
				{ID: "a1", Label: "1", Destination: "/1"},
				{ID: "a2", Label: "2", Destination: "/2"},
				{ID: "a3", Label: "3", Destination: "/3"},
				{ID: "a4", Label: "4", Destination: "/4"},
				{ID: "a5", Label: "5", Destination: "/5"},
			}
		},
		"duplicate action id": func(c *camera.Config) {
			c.Actions = []camera.Action{
				{ID: "dup", Label: "One", Destination: "/1"},
				{ID: "dup", Label: "Two", Destination: "/2"},
			}
		},
		"unsafe action id": func(c *camera.Config) {
			c.Actions = []camera.Action{{ID: "../bad", Label: "Bad", Destination: "/1"}}
		},
		"empty action label": func(c *camera.Config) {
			c.Actions = []camera.Action{{ID: "ok", Label: "", Destination: "/1"}}
		},
		"empty action dest": func(c *camera.Config) {
			c.Actions = []camera.Action{{ID: "ok", Label: "Ok", Destination: ""}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := camera.DefaultConfig()
			mutate(&cfg)
			if _, err := camera.Block("preview", cfg); err == nil {
				t.Fatalf("invalid config %q was accepted", name)
			}
		})
	}
}

func TestWirePayloadValidation(t *testing.T) {
	registry, err := extension.New(camera.Definition())
	if err != nil {
		t.Fatal(err)
	}

	validBlock, err := camera.Block("cam", camera.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}

	// Forged destination must be rejected.
	forged := validBlock
	forged.Destinations = map[string]string{"action.evil": "/secret"}
	if err := registry.ValidateComponent(forged); err == nil {
		t.Fatal("forged destination accepted")
	}

	// Wrong component name or invalid wire JSON payloads must be rejected.
	for name, payload := range map[string]string{
		"empty object":        `{}`,
		"missing zoom":        `{"lens":"back","torch":"off","focus":{"mode":"continuous-auto"},"exposure":{"mode":"auto","compensationEV":0},"heightDp":320}`,
		"zero zoom on wire":   `{"lens":"back","zoom":0,"torch":"off","focus":{"mode":"continuous-auto"},"exposure":{"mode":"auto","compensationEV":0},"heightDp":320}`,
		"missing exposure":    `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"continuous-auto"},"heightDp":320}`,
		"missing ev field":    `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"continuous-auto"},"exposure":{"mode":"auto"},"heightDp":320}`,
		"unknown field":       `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"continuous-auto"},"exposure":{"mode":"auto","compensationEV":0},"heightDp":320,"raw":true}`,
		"trailing json":       validBlock.Payload + `{}`,
		"oversized padding":   strings.Repeat(" ", extension.MaxComponentPayload+1),
		"point null x":        `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"point","pointX":null,"pointY":0.5},"exposure":{"mode":"auto","compensationEV":0},"heightDp":320}`,
		"unknown focus key":   `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"continuous-auto","extra":1},"exposure":{"mode":"auto","compensationEV":0},"heightDp":320}`,
		"zero height on wire": `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"continuous-auto"},"exposure":{"mode":"auto","compensationEV":0},"heightDp":0}`,
	} {
		t.Run(name, func(t *testing.T) {
			comp := extension.Component{ID: "cam", Name: camera.Name, Payload: payload}
			if err := registry.ValidateComponent(comp); err == nil {
				t.Fatalf("accepted invalid wire payload %q", name)
			}
		})
	}

	// Ensure normalized JSON contains all expected fields.
	var decoded map[string]any
	if err := json.Unmarshal([]byte(validBlock.Payload), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["lens"] != "back" || decoded["torch"] != "off" || decoded["zoom"] != float64(1) {
		t.Fatalf("unexpected normalized payload: %s", validBlock.Payload)
	}
}

func TestCameraNegotiation(t *testing.T) {
	cfg := camera.DefaultConfig()
	cfg.Zoom = 2.0
	cfg.Torch = camera.TorchOn
	cfg.Focus = camera.PointFocus(0.5, 0.5)
	cfg.Exposure = camera.Exposure{Mode: camera.ExposureAuto, CompensationEV: 1.0}
	cfg.Actions = []camera.Action{{ID: "library", Label: "Library", Destination: "/library"}}

	block, err := camera.Block("camera", cfg)
	if err != nil {
		t.Fatal(err)
	}

	app, err := nativeui.NewWithExtensions(
		"/",
		[]extension.Definition{camera.Definition()},
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:      "Camera",
					Components: []extension.Component{block},
				}, nil
			},
		},
		nativeui.Route{
			Path: "/library",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Library"}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	allOps := []string{
		camera.OperationZoom,
		camera.OperationTorch,
		camera.OperationFocus,
		camera.OperationExposure,
	}

	for _, tc := range []struct {
		name      string
		renderer  string
		available bool
		ops       []string
	}{
		{"android with controls", "android", true, allOps},
		{"android without camera hardware", "android", false, nil},
		{"uikit with controls", "uikit", true, allOps},
		{"uikit without camera hardware or purpose", "uikit", false, nil},
		{"webview without adapter", "webview", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caps := map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			}
			var operations map[nativeui.Capability][]string
			if tc.available {
				caps[camera.Name] = nativeui.SupportAvailable
				if len(tc.ops) > 0 {
					operations = map[nativeui.Capability][]string{camera.Name: tc.ops}
				}
			}
			hello := runtime.Handle(context.Background(), nativeui.Command{
				Version: 1,
				Kind:    "hello",
				Hello: &nativeui.Hello{
					Minimum:      1,
					Maximum:      1,
					Renderer:     tc.renderer,
					Capabilities: caps,
					Operations:   operations,
				},
			})
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			for _, op := range allOps {
				got := hello.Contract.OperationSupport(camera.Name, op)
				wantAvailable := tc.available && len(tc.ops) > 0
				if (got == nativeui.SupportAvailable) != wantAvailable {
					t.Fatalf("operation %q support = %q, want available=%t", op, got, wantAvailable)
				}
			}
			opened := runtime.Handle(context.Background(), nativeui.Command{
				Version:    1,
				Kind:       "open",
				Connection: hello.Connection,
				Route:      "/",
			})
			if !tc.available {
				if opened.Error == nil {
					t.Fatal("unsupported camera component opened")
				}
				return
			}
			if opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1 {
				t.Fatalf("camera screen failed to open: %+v", opened)
			}
			if got := opened.Screen.Components[0].Destinations["action.library"]; got != "/library" {
				t.Fatalf("action.library destination = %q", got)
			}
		})
	}
}
