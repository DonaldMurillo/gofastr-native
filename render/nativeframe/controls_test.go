package nativeframe

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestMapFormPreservesNumberRange(t *testing.T) {
	bounds := nativeui.NumberRange{Min: -10.5, Max: 10.5}
	view := mapForm(nativeui.Form{Fields: []nativeui.Field{
		{Key: "offset", Label: "Offset", Kind: "number", Value: "-1.5", Number: &bounds},
		{Key: "plain", Label: "Plain", Kind: "text"},
	}})
	bounds.Min = 99
	offset := field(view, "offset")
	if offset.Number == nil || offset.Number.Min != -10.5 || offset.Number.Max != 10.5 {
		t.Fatalf("number bounds = %+v, want [-10.5, 10.5]", offset.Number)
	}
	if field(view, "plain").Number != nil {
		t.Fatalf("non-number field unexpectedly has Number bounds")
	}
}

func TestLegacyHelloDowngradesUnsupportedControlCapabilities(t *testing.T) {
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Home", Text: "Ready"}, nil
		}},
		nativeui.Route{Path: "/progress", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Progress", Progress: &nativeui.Progress{Label: "Work", Value: 1, Max: 4}}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rejected := map[nativeui.Capability]bool{
		nativeui.CapabilityNumberField:     true,
		nativeui.CapabilitySecureTextField: true,
		nativeui.CapabilitySlider:          true,
		nativeui.CapabilityProgress:        true,
	}
	hellos := 0
	var lastHello map[nativeui.Capability]nativeui.Support
	bound := App{
		Name:  "Legacy",
		ID:    "dev.example.legacy",
		Start: func(string) error { return nil },
		Stop:  func() error { return nil },
		Root:  func() string { return "/" },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "hello" && cmd.Hello != nil {
				hellos++
				lastHello = maps.Clone(cmd.Hello.Capabilities)
				for _, capability := range legacyDowngradableCapabilities {
					if rejected[capability] {
						if _, ok := cmd.Hello.Capabilities[capability]; ok {
							reply := nativeui.Reply{
								Version: nativeui.ProtocolVersion,
								Error:   &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", capability)},
							}
							encoded, _ := json.Marshal(reply)
							return string(encoded), nil
						}
					}
				}
			}
			return rt.CommandJSON(context.Background(), payload)
		},
	}

	origCaps := maps.Clone(testRenderer.Capabilities)
	origCaps[nativeui.CapabilityNumberField] = nativeui.SupportAvailable
	origCaps[nativeui.CapabilitySecureTextField] = nativeui.SupportAvailable
	origCaps[nativeui.CapabilitySlider] = nativeui.SupportAvailable
	origCaps[nativeui.CapabilityProgress] = nativeui.SupportAvailable
	snapshot := maps.Clone(origCaps)

	r := Renderer{Name: "gtk", Label: "GTK", Capabilities: origCaps}
	surface := &recorder{}
	c := NewController(r, bound, surface, inline)
	c.Start(t.TempDir())
	if !c.Started() || len(surface.alerts) != 0 {
		t.Fatalf("legacy hello failed: started=%v alerts=%v", c.Started(), surface.alerts)
	}
	if hellos != 5 {
		t.Fatalf("hello attempts = %d, want 5 (4 downgrades + final)", hellos)
	}
	for capability := range rejected {
		if _, ok := lastHello[capability]; ok {
			t.Errorf("final hello still advertised %s", capability)
		}
		if _, ok := c.renderer.Capabilities[capability]; ok {
			t.Errorf("controller renderer still advertises downgraded %s", capability)
		}
	}
	if !maps.Equal(origCaps, snapshot) {
		t.Fatalf("caller's capability map was mutated: got %v, want %v", origCaps, snapshot)
	}
	// A screen requiring a downgraded capability is reported as unavailable.
	blocked := c.renderer.MapScreen(nativeui.Screen{
		Title:    "Progress",
		Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityProgress}},
		Progress: &nativeui.Progress{Label: "Work", Value: 1, Max: 4},
	})
	if blocked.Text == "" || blocked.Progress != nil {
		t.Fatalf("downgraded capability was not blocked: %+v", blocked)
	}

	// A non-downgradable capability error still fails start cleanly.
	badApp := bound
	badApp.Command = func(payload string) (string, error) {
		reply := nativeui.Reply{
			Version: nativeui.ProtocolVersion,
			Error:   &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid capability "navigation/v1"`},
		}
		encoded, _ := json.Marshal(reply)
		return string(encoded), nil
	}
	badSurface := &recorder{}
	bad := NewController(r, badApp, badSurface, inline)
	bad.Start(t.TempDir())
	if bad.Started() || len(badSurface.alerts) != 1 {
		t.Fatalf("core capability rejection did not fail cleanly: started=%v alerts=%v", bad.Started(), badSurface.alerts)
	}
}
