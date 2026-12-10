package nativeui

import (
	"context"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func TestClipboardReadRequiresAdvertisedOperation(t *testing.T) {
	read := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}
	for _, test := range []struct {
		renderer   string
		operations []string
	}{
		{renderer: "android"},
		{renderer: "uikit"},
		{renderer: "webview", operations: []string{sharing.ClipboardWrite}},
		{renderer: "win32", operations: []string{sharing.ClipboardWrite}},
	} {
		t.Run(test.renderer, func(t *testing.T) {
			ctx := context.Background()
			runtime, command := serviceFixtureForRenderer(t, read, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Fatal("an unsupported read reached the service continuation")
				return Result{}, nil
			}, nil, test.renderer, test.operations...)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, ctx, runtime, command)
			if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || reply.Response.Service != nil {
				t.Fatalf("read escaped to a write-only host: %+v", reply)
			}
		})
	}
}

func TestClipboardResultValidation(t *testing.T) {
	ctx := context.Background()
	read := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}
	calls := 0
	runtime, command := serviceFixtureForRenderer(t, read, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
		calls++
		if outcome.Status != EffectCompleted || outcome.Clipboard == nil || outcome.Clipboard.Text != "" {
			t.Fatal("empty text did not reach the continuation")
		}
		return Result{}, nil
	}, nil, "gpu", sharing.ClipboardRead)
	issued := admitService(t, runtime, command)
	command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", issued.ServiceID
	for _, outcome := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: strings.Repeat("é", sharing.MaxTextBytes/2+1)}},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "bad\x00text"}},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "\xff"}},
		{Status: EffectDenied, Clipboard: &sharing.ClipboardResult{}},
		{Status: EffectFailed, Clipboard: &sharing.ClipboardResult{}},
	} {
		command.ServiceResult = &outcome
		command.Version = ProtocolVersion
		if reply := runtime.Handle(ctx, command); reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
			t.Fatal("invalid clipboard result was accepted")
		}
	}
	command.ServiceResult = &ServiceResult{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{}}
	stale := command
	stale.Revision = 0
	if reply := serviceCommand(t, ctx, runtime, stale); reply.Error == nil || reply.Error.Code != "stale" || calls != 0 {
		t.Fatalf("stale clipboard result was accepted: %+v", reply)
	}
	if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil || calls != 1 {
		t.Fatalf("empty clipboard result was rejected: %+v", reply)
	}

	write := ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{}}
	if err := write.accept(ServiceResult{Status: EffectCompleted}); err != nil || write.accept(*command.ServiceResult) == nil {
		t.Fatal("legacy writes must complete without clipboard content")
	}
	if (ServiceRequest{}).accept(*command.ServiceResult) == nil {
		t.Fatal("an unrelated service accepted clipboard content")
	}
}
