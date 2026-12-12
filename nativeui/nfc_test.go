package nativeui

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/nfc"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func TestNFCCapabilityAndRequires(t *testing.T) {
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable,
		CapabilityEditor:     SupportAvailable,
		CapabilityNFC:        SupportUnavailable,
	}}
	contract, err := Negotiate(hello)
	if err != nil {
		t.Fatal(err)
	}
	if contract.OperationSupport(CapabilityNFC, nfc.ReadNDEF) != SupportUnavailable {
		t.Fatalf("unavailable nfc advertised read-ndef: %+v", contract)
	}
	if err := contract.Check([]Requirement{{Capability: CapabilityNFC}}); err == nil {
		t.Fatal("Check accepted unavailable nfc/v1 requirement")
	}

	hello.Capabilities[CapabilityNFC] = SupportAvailable
	hello.Operations = map[Capability][]string{CapabilityNFC: {nfc.ReadNDEF}}
	contract, err = Negotiate(hello)
	if err != nil {
		t.Fatal(err)
	}
	if contract.OperationSupport(CapabilityNFC, nfc.ReadNDEF) != SupportAvailable ||
		contract.OperationSupport(CapabilityNFC, "write-ndef") != SupportUnavailable {
		t.Fatalf("read-only nfc contract: %+v", contract)
	}
	if err := contract.Check([]Requirement{{Capability: CapabilityNFC}}); err != nil {
		t.Fatalf("Check rejected available nfc/v1 requirement: %v", err)
	}
}

func TestNFCServiceContent(t *testing.T) {
	request := ServiceRequest{ID: "tap", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000, MaxRecords: 4, MaxRecordBytes: 128}}
	if err := request.Validate(); err != nil || request.capability() != CapabilityNFC {
		t.Fatalf("NFC request: %v (%q)", err, request.capability())
	}
	committing := request
	committing.Commit = true
	if committing.Validate() == nil {
		t.Fatal("accepted committing NFC service request")
	}
	other := ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: "text"}}
	combined := request
	combined.Clipboard = other.Clipboard
	if combined.Validate() == nil {
		t.Fatal("accepted competing service operations")
	}
	valid := &nfc.Result{Records: []nfc.Record{{Kind: nfc.RecordText, Language: "en", Text: "badge"}}}
	for _, bad := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCancelled, NFC: valid},
		{Status: EffectFailed, NFC: valid},
		{Status: EffectCompleted, NFC: valid, Permission: "authorized"},
	} {
		if request.accept(bad) == nil {
			t.Fatalf("accepted invalid NFC outcome: %+v", bad)
		}
	}
	if other.accept(ServiceResult{Status: EffectCompleted, NFC: valid}) == nil {
		t.Fatal("unrelated service accepted NFC content")
	}
}

func TestNFCRequiresExplicitNonCommittingAction(t *testing.T) {
	request := &ServiceRequest{ID: "tap", NFC: &nfc.Request{Operation: nfc.ReadNDEF}}
	for _, tc := range []struct {
		name          string
		commit, clear bool
		saved         *SavedState
		want          string
	}{
		{name: "non-committing action"},
		{name: "commit action", commit: true, want: "nativeui: NFC tag reading requires a non-committing action"},
		{name: "clear draft", clear: true, want: "nativeui: NFC tag reading requires an explicit action that preserves the screen and editor"},
		{name: "saved result", saved: &SavedState{Route: "/"}, want: "nativeui: NFC tag reading requires an explicit action that preserves the screen and editor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "NFC",
						Text:    "Scan a tag.",
						Actions: []Action{{ID: "scan", Label: "Read NFC tag", Commit: tc.commit}},
					}, nil
				},
				Actions: map[string]Handle{"scan": func(context.Context, Request) (Result, error) {
					return Result{Service: request, ClearDraft: tc.clear, Saved: tc.saved}, nil
				}},
				Services: map[string]ServiceRespond{"tap": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				}},
			}
			app, err := New("/", route)
			if err != nil {
				t.Fatal(err)
			}
			response, err := app.Dispatch(t.Context(), "/", "scan", nil)
			if tc.want == "" {
				if err != nil || response.Service == nil || response.Service.NFC == nil {
					t.Fatalf("refused valid NFC action: %+v, %v", response, err)
				}
			} else if err == nil || err.Error() != tc.want {
				t.Fatalf("Dispatch error = %v, want %q", err, tc.want)
			}
			if _, err := app.result(t.Context(), route, Result{Service: request}, nil, false); err == nil ||
				err.Error() != "nativeui: NFC tag reading requires an explicit action that preserves the screen and editor" {
				t.Fatalf("continuation NFC request was not refused: %v", err)
			}
		})
	}
}

func nfcRuntimeConnection(t *testing.T, runtime *Runtime, renderer string, available bool, withOp bool) string {
	t.Helper()
	hello := &Hello{
		Minimum:  1,
		Maximum:  1,
		Renderer: renderer,
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityLive:       SupportAvailable,
			CapabilityNFC:        SupportUnavailable,
		},
	}
	if available {
		hello.Capabilities[CapabilityNFC] = SupportAvailable
		if withOp {
			hello.Operations = map[Capability][]string{CapabilityNFC: {nfc.ReadNDEF}}
		}
	}
	reply := serviceCommand(t, t.Context(), runtime, Command{Kind: "hello", Hello: hello})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	return reply.Connection
}

func TestNFCAdmissionAndRendererGating(t *testing.T) {
	request := &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000}}
	for _, tc := range []struct {
		name      string
		renderer  string
		available bool
		withOp    bool
		wantOK    bool
	}{
		{"webview rejected", "webview", true, true, false},
		{"uikit rejected", "uikit", true, true, false},
		{"android unavailable rejected", "android", false, false, false},
		{"android missing operation rejected", "android", true, false, false},
		{"android available with read-ndef admitted", "android", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime, command := serviceFixtureWithConnection(t, request, func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{}, nil
			}, nil, func(rt *Runtime) string {
				return nfcRuntimeConnection(t, rt, tc.renderer, tc.available, tc.withOp)
			})
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, t.Context(), runtime, command)
			if tc.wantOK {
				if reply.Error != nil || reply.ServiceID == "" || reply.Response.Service == nil || reply.Response.Service.NFC == nil {
					t.Fatalf("expected NFC admission, got %+v", reply)
				}
			} else {
				if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
					t.Fatalf("expected unsupported admission failure, got %+v", reply)
				}
			}
		})
	}
}

func TestNFCSettlementOutcomesAndReplayRejection(t *testing.T) {
	validTag := "nfc-0123456789abcdef0123456789abcdef"
	validResult := &nfc.Result{
		TagID: validTag,
		Records: []nfc.Record{
			{Kind: nfc.RecordText, Language: "en", Text: "Pass 42"},
			{Kind: nfc.RecordURI, URI: "https://example.com/p/42"},
		},
	}

	for _, status := range []EffectStatus{EffectCompleted, EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed} {
		t.Run(string(status), func(t *testing.T) {
			request := &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000, MaxRecords: 4, MaxRecordBytes: 128}}
			calls := 0
			runtime, command := serviceFixtureWithConnection(t, request, func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
				calls++
				if req.Values["body"] != "draft" || outcome.Status != status {
					t.Errorf("unexpected continuation state: values=%v status=%s", req.Values, outcome.Status)
				}
				if status == EffectCompleted {
					if outcome.NFC == nil || outcome.NFC.TagID != validTag || len(outcome.NFC.Records) != 2 {
						t.Errorf("continuation lost NFC result: %+v", outcome.NFC)
					}
				}
				return Result{Announcement: string(status)}, nil
			}, nil, func(rt *Runtime) string {
				return nfcRuntimeConnection(t, rt, "android", true, true)
			})
			shown := admitService(t, runtime, command)

			// Completion recovery returns the same ServiceID without launching a second task.
			replayComplete := command
			replayComplete.Kind, replayComplete.RequestID, replayComplete.Action = "complete", "start", "start"
			if recovered := serviceCommand(t, t.Context(), runtime, replayComplete); recovered.Error != nil || recovered.ServiceID != shown.ServiceID {
				t.Fatalf("completion recovery did not return the active NFC task: %+v", recovered)
			}

			// Concurrent second action cannot start while NFC is active.
			second := command
			second.Kind, second.RequestID, second.Action = "action", "start-2", "start"
			if blocked := serviceCommand(t, t.Context(), runtime, second); blocked.Error == nil || blocked.Error.Code != "pending" {
				t.Fatalf("expected pending error for concurrent NFC action, got %+v", blocked)
			}

			settle := command
			settle.Kind, settle.RequestID, settle.ServiceID = "service-result", "settle-1", shown.ServiceID
			settle.ServiceResult = &ServiceResult{Status: status}
			if status == EffectCompleted {
				settle.ServiceResult.NFC = validResult
			}
			firstReply := serviceCommand(t, t.Context(), runtime, settle)
			if firstReply.Error != nil || calls != 1 {
				t.Fatalf("NFC settlement failed: %+v calls=%d", firstReply, calls)
			}

			// Identical replay returns cached response without calling continuation again.
			sameReplay := serviceCommand(t, t.Context(), runtime, settle)
			if sameReplay.Error != nil || calls != 1 {
				t.Fatalf("identical replay failed or re-invoked continuation: %+v calls=%d", sameReplay, calls)
			}

			// Conflicting replay with same RequestID is rejected.
			conflict := settle
			conflict.ServiceResult = &ServiceResult{Status: EffectFailed, Message: "altered"}
			if conflictReply := serviceCommand(t, t.Context(), runtime, conflict); conflictReply.Error == nil || conflictReply.Error.Code != "conflict" {
				t.Fatalf("expected conflict on altered replay, got %+v", conflictReply)
			}

			// New RequestID against already-settled ServiceID is rejected.
			late := settle
			late.RequestID = "settle-2"
			if lateReply := serviceCommand(t, t.Context(), runtime, late); lateReply.Error == nil || calls != 1 {
				t.Fatalf("expected rejection on late settlement, got %+v calls=%d", lateReply, calls)
			}
		})
	}
}

func TestNFCContinuationRejectsInvalidAndOversizedResults(t *testing.T) {
	request := &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000, MaxRecords: 2, MaxRecordBytes: 32}}
	calls := 0
	runtime, command := serviceFixtureWithConnection(t, request, func(context.Context, Request, ServiceResult) (Result, error) {
		calls++
		return Result{}, nil
	}, nil, func(rt *Runtime) string {
		return nfcRuntimeConnection(t, rt, "android", true, true)
	})
	shown := admitService(t, runtime, command)
	command.Kind, command.ServiceID = "service-result", shown.ServiceID

	validText := nfc.Record{Kind: nfc.RecordText, Language: "en", Text: "ok"}
	for i, tc := range []struct {
		name   string
		result *ServiceResult
	}{
		{"missing nfc payload", &ServiceResult{Status: EffectCompleted}},
		{"raw hardware UID", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: "04:01:02:03", Records: []nfc.Record{validText}}}},
		{"too many records", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{Records: []nfc.Record{validText, validText, validText}}}},
		{"oversized record", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{Records: []nfc.Record{{Kind: nfc.RecordText, Text: strings.Repeat("a", 33)}}}}},
		{"invalid UTF-8 direct Handle", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{Records: []nfc.Record{{Kind: nfc.RecordText, Text: string([]byte{0xff, 0xfe})}}}}},
		{"oversized combined payload", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{Records: []nfc.Record{
			{Kind: nfc.RecordUnknown, Payload: bytes.Repeat([]byte("x"), 4097)},
		}}}},
		{"payload on cancelled", &ServiceResult{Status: EffectCancelled, NFC: &nfc.Result{Records: []nfc.Record{validText}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := command
			cmd.Version = ProtocolVersion
			cmd.RequestID = "bad-" + string(rune('a'+i))
			cmd.ServiceResult = tc.result
			// Use direct Handle so invalid UTF-8 is not scrubbed by json.Marshal.
			reply := runtime.Handle(t.Context(), cmd)
			if reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
				t.Fatalf("%s reached continuation or wrong error: %+v calls=%d", tc.name, reply, calls)
			}
		})
	}

	command.RequestID = "valid"
	command.ServiceResult = &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{
		TagID:   "nfc-0123456789abcdef0123456789abcdef",
		Records: []nfc.Record{validText},
	}}
	if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || calls != 1 {
		t.Fatalf("valid NFC result did not reach continuation: %+v calls=%d", reply, calls)
	}
}
