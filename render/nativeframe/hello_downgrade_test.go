package nativeframe

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestHelloDowngradesUnknownOptionalCapabilities(t *testing.T) {
	ui, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Home", Text: "OK"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	r := testRenderer
	r.Capabilities = maps.Clone(testRenderer.Capabilities)
	r.Capabilities[nativeui.CapabilityTable] = nativeui.SupportAvailable
	r.Capabilities[nativeui.CapabilityGrid] = nativeui.SupportAvailable
	r.Capabilities[nativeui.CapabilityRichText] = nativeui.SupportAvailable
	r.Capabilities[nativeui.CapabilitySecondaryWindows] = nativeui.SupportAvailable

	var helloCount int
	app := App{
		Name: "Legacy", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" && cmd.Hello != nil {
				helloCount++
				for _, cap := range []nativeui.Capability{nativeui.CapabilityTable, nativeui.CapabilityGrid, nativeui.CapabilityRichText, nativeui.CapabilitySecondaryWindows} {
					if _, present := cmd.Hello.Capabilities[cap]; present {
						raw, _ := json.Marshal(nativeui.Reply{
							Version: nativeui.ProtocolVersion,
							Error:   &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", cap)},
						})
						return string(raw), nil
					}
				}
			}
			return rt.CommandJSON(t.Context(), payload)
		},
	}
	surface := &recorder{}
	c := NewController(r, app, surface, inline)
	c.Start(t.TempDir())
	if !c.Started() || len(surface.alerts) != 0 || helloCount != 5 {
		t.Fatalf("started=%v alerts=%v helloCount=%d", c.Started(), surface.alerts, helloCount)
	}
	for _, cap := range []nativeui.Capability{nativeui.CapabilityTable, nativeui.CapabilityGrid, nativeui.CapabilityRichText, nativeui.CapabilitySecondaryWindows} {
		if _, present := c.renderer.Capabilities[cap]; present {
			t.Errorf("controller retained downgraded capability %s", cap)
		}
	}
}

func TestHelloDoesNotDowngradeCoreCapabilityRejection(t *testing.T) {
	var helloCount int
	app := App{
		Name: "Broken", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" },
		Command: func(payload string) (string, error) {
			helloCount++
			raw, _ := json.Marshal(nativeui.Reply{
				Version: nativeui.ProtocolVersion,
				Error:   &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid capability "navigation/v1"`},
			})
			return string(raw), nil
		},
	}
	surface := &recorder{}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	if c.Started() || helloCount != 1 || len(surface.alerts) != 1 {
		t.Fatalf("started=%v helloCount=%d alerts=%v", c.Started(), helloCount, surface.alerts)
	}
}
