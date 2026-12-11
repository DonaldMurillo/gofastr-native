package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/network"
)

func TestNetworkServiceValidation(t *testing.T) {
	r := ServiceRequest{ID: "device", Network: &network.Request{Operation: network.Status}}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if r.capability() != CapabilityNetwork {
		t.Fatal("wrong capability")
	}
	for _, result := range []ServiceResult{{Status: EffectCompleted}, {Status: EffectCompleted, Network: &network.Result{}}, {Status: EffectFailed, Network: &network.Result{Transport: "none"}}} {
		if r.accept(result) == nil {
			t.Fatalf("accepted %#v", result)
		}
	}
	if err := r.accept(ServiceResult{Status: EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi", Validated: true}}); err != nil {
		t.Fatal(err)
	}
	if (ServiceRequest{}).accept(ServiceResult{Status: EffectCompleted, Network: &network.Result{Transport: "none"}}) == nil {
		t.Fatal("accepted unrelated content")
	}
	r.Network.Operation = "subscribe"
	if r.Validate() == nil {
		t.Fatal("accepted invalid operation")
	}
}

func TestNetworkStatusAdmittedForWindowsRenderers(t *testing.T) {
	for _, renderer := range []string{"win32", "gpu"} {
		t.Run(renderer, func(t *testing.T) {
			app, err := New("/network", Route{
				Path: "/network",
				Screen: func(ctx context.Context, _ Request) (Screen, error) {
					contract, ok := RendererContract(ctx)
					if !ok || contract.OperationSupport(CapabilityNetwork, network.Status) != SupportAvailable ||
						contract.OperationSupport(CapabilityNetwork, network.Observe) != SupportUnavailable {
						t.Errorf("unexpected contract for %s: %+v", renderer, contract)
					}
					return Screen{
						Title:    "Network",
						Text:     "Check network status",
						Requires: []Requirement{{Capability: CapabilityNetwork}},
						Actions:  []Action{{ID: "start", Label: "Check"}},
					}, nil
				},
				Actions: map[string]Handle{
					"start": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{ID: "device", Network: &network.Request{Operation: network.Status}}}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"device": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
						if outcome.Status != EffectCompleted || outcome.Network == nil || !outcome.Network.Connected || outcome.Network.Transport != "ethernet" || !outcome.Network.Validated {
							t.Errorf("unexpected outcome: %+v", outcome)
						}
						return Result{Announcement: "Checked"}, nil
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			events := new(AppEvents)
			t.Cleanup(events.Close)
			runtime, err := NewRuntime(app, RuntimeOptions{Events: events})
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			hello := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
				Minimum:  1,
				Maximum:  1,
				Renderer: renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable,
					CapabilityEditor:     SupportAvailable,
					CapabilityNetwork:    SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilityNetwork: {network.Status},
				},
			}})
			if hello.Error != nil || hello.AppEvents ||
				hello.Contract.OperationSupport(CapabilityNetwork, network.Status) != SupportAvailable ||
				hello.Contract.OperationSupport(CapabilityNetwork, network.Observe) != SupportUnavailable {
				t.Fatalf("unexpected hello reply: %+v", hello)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/network"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			base := Command{Connection: hello.Connection, Instance: opened.Instance, Revision: opened.Revision}
			admitted := admitService(t, runtime, base)
			bad := base
			bad.Kind, bad.RequestID, bad.ServiceID = "service-result", "bad", admitted.ServiceID
			bad.ServiceResult = &ServiceResult{Status: EffectCompleted, Network: &network.Result{Connected: true, Transport: "none"}}
			if reply := serviceCommand(t, ctx, runtime, bad); reply.Error == nil || reply.Error.Code != "validation" {
				t.Fatalf("accepted invalid network snapshot: %+v", reply)
			}
			good := base
			good.Kind, good.RequestID, good.ServiceID = "service-result", "good", admitted.ServiceID
			good.ServiceResult = &ServiceResult{Status: EffectCompleted, Network: &network.Result{Connected: true, Transport: "ethernet", Validated: true}}
			if reply := serviceCommand(t, ctx, runtime, good); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "Checked" {
				t.Fatalf("unexpected settle reply: %+v", reply)
			}
			// A duplicate settlement with different content must be rejected.
			good.ServiceResult = &ServiceResult{Status: EffectFailed}
			if reply := serviceCommand(t, ctx, runtime, good); reply.Error == nil || reply.Error.Code != "conflict" {
				t.Fatalf("accepted conflicting replay: %+v", reply)
			}
		})
	}
}
