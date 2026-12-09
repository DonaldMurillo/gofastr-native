package nativeui

import (
	"context"
	"math"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/ar"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func TestARServiceIsNotAdmittedOnWebView(t *testing.T) {
	definition := &ServiceRequest{ID: "device", AR: &ar.Request{Operation: ar.Check}}
	runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
		t.Error("unsupported renderer invoked AR continuation")
		return Result{}, nil
	}, nil, "webview")
	command.Kind, command.RequestID, command.Action = "action", "start", "start"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	command.Kind = "complete"
	reply := serviceCommand(t, context.Background(), runtime, command)
	if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
		t.Fatalf("AR task was not refused: %+v", reply)
	}
}

func TestARService(t *testing.T) {
	check := ServiceRequest{ID: "check", AR: &ar.Request{Operation: ar.Check}}
	place := ServiceRequest{ID: "place", AR: &ar.Request{Operation: ar.Place}}
	for _, req := range []ServiceRequest{check, place} {
		if err := req.Validate(); err != nil || req.capability() != CapabilityAR {
			t.Fatalf("AR request %+v: %v", req, err)
		}
		if err := req.accept(ServiceResult{Status: EffectCancelled}); err != nil {
			t.Fatal(err)
		}
		if req.accept(ServiceResult{Status: EffectCompleted}) == nil {
			t.Fatal("accepted missing AR result")
		}
	}
	for _, availability := range []ar.Availability{ar.Ready, ar.InstallNeeded, ar.UpdateNeeded, ar.Unsupported, ar.Unknown} {
		if err := check.accept(ServiceResult{Status: EffectCompleted, AR: &ar.Result{Availability: availability}}); err != nil {
			t.Fatal(err)
		}
	}
	anchor := &ar.Result{Position: []float64{0, 1.25, -2}}
	if err := place.accept(ServiceResult{Status: EffectCompleted, AR: anchor}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		req ServiceRequest
		out ServiceResult
	}{
		{check, ServiceResult{Status: EffectCompleted, AR: anchor}},
		{check, ServiceResult{Status: EffectCompleted, AR: &ar.Result{Availability: "invalid"}}},
		{place, ServiceResult{Status: EffectCancelled, AR: anchor}},
		{place, ServiceResult{Status: EffectCompleted, AR: &ar.Result{Position: []float64{1, 2}}}},
		{place, ServiceResult{Status: EffectCompleted, AR: &ar.Result{Position: []float64{1, 2, math.Inf(1)}}}},
		{place, ServiceResult{Status: EffectCompleted, AR: &ar.Result{Position: []float64{1, 2, 3}, Availability: ar.Ready}}},
		{ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: "x"}}, ServiceResult{Status: EffectCompleted, AR: anchor}},
	} {
		if tc.req.accept(tc.out) == nil {
			t.Errorf("accepted invalid outcome %+v for %+v", tc.out, tc.req)
		}
	}
	check.Clipboard = &sharing.Clipboard{Text: "x"}
	if check.Validate() == nil || (&ar.Request{}).Validate() == nil {
		t.Fatal("accepted an invalid operation")
	}
}

func TestARServiceOnNativeRenderers(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		for _, tc := range []struct {
			name      string
			operation ar.Operation
			result    ServiceResult
		}{
			{"ready", ar.Check, ServiceResult{Status: EffectCompleted, AR: &ar.Result{Availability: ar.Ready}}},
			{"unsupported-device", ar.Check, ServiceResult{Status: EffectCompleted, AR: &ar.Result{Availability: ar.Unsupported}}},
			{"placed", ar.Place, ServiceResult{Status: EffectCompleted, AR: &ar.Result{Position: []float64{1, 2, 3}}}},
			{"cancelled", ar.Place, ServiceResult{Status: EffectCancelled}},
			{"denied", ar.Place, ServiceResult{Status: EffectDenied}},
			{"unsupported-placement", ar.Place, ServiceResult{Status: EffectUnsupported}},
			{"session-failed", ar.Place, ServiceResult{Status: EffectFailed}},
		} {
			t.Run(renderer+"/"+tc.name, func(t *testing.T) {
				definition := &ServiceRequest{ID: "device", AR: &ar.Request{Operation: tc.operation}}
				var calls atomic.Int32
				runtime, command := serviceFixtureForRenderer(t, definition, func(_ context.Context, _ Request, got ServiceResult) (Result, error) {
					calls.Add(1)
					if !reflect.DeepEqual(got, tc.result) {
						t.Errorf("AR continuation got %+v (AR: %+v), want %+v (AR: %+v)", got, got.AR, tc.result, tc.result.AR)
					}
					return Result{}, nil
				}, nil, renderer)
				shown := admitService(t, runtime, command)
				if got := shown.Response.Service.AR; got == nil || got.Operation != tc.operation {
					t.Fatalf("admitted AR request %+v, want %s", got, tc.operation)
				}
				command.Kind, command.RequestID, command.ServiceID, command.ServiceResult = "service-result", "observed", shown.ServiceID, &tc.result
				if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				if calls.Load() != 1 {
					t.Fatalf("AR continuation ran %d times, want 1", calls.Load())
				}
			})
		}
	}
}

func TestARServiceRejectsUnknownOperation(t *testing.T) {
	request := ServiceRequest{ID: "x", AR: &ar.Request{Operation: "bogus"}}
	if err := request.Validate(); err == nil {
		t.Fatal("accepted an unknown AR operation")
	}
}
