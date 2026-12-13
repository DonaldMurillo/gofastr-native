package nativeui

import (
	"bytes"
	"context"
	"encoding/json"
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
	if contract.OperationSupport(CapabilityNFC, nfc.ReadNDEF) != SupportUnavailable ||
		contract.OperationSupport(CapabilityNFC, nfc.WriteNDEF) != SupportUnavailable {
		t.Fatalf("unavailable nfc advertised operations: %+v", contract)
	}
	if err := contract.Check([]Requirement{{Capability: CapabilityNFC}}); err == nil {
		t.Fatal("Check accepted unavailable nfc/v1 requirement")
	}

	// Read-only advertisement keeps write-ndef unavailable.
	hello.Capabilities[CapabilityNFC] = SupportAvailable
	hello.Operations = map[Capability][]string{CapabilityNFC: {nfc.ReadNDEF}}
	contract, err = Negotiate(hello)
	if err != nil {
		t.Fatal(err)
	}
	if contract.OperationSupport(CapabilityNFC, nfc.ReadNDEF) != SupportAvailable ||
		contract.OperationSupport(CapabilityNFC, nfc.WriteNDEF) != SupportUnavailable {
		t.Fatalf("read-only nfc contract: %+v", contract)
	}
	if err := contract.Check([]Requirement{{Capability: CapabilityNFC}}); err != nil {
		t.Fatalf("Check rejected available nfc/v1 requirement: %v", err)
	}

	// Read + write advertisement negotiates both operations.
	hello.Operations = map[Capability][]string{CapabilityNFC: {nfc.ReadNDEF, nfc.WriteNDEF}}
	contract, err = Negotiate(hello)
	if err != nil {
		t.Fatal(err)
	}
	if contract.OperationSupport(CapabilityNFC, nfc.ReadNDEF) != SupportAvailable ||
		contract.OperationSupport(CapabilityNFC, nfc.WriteNDEF) != SupportAvailable {
		t.Fatalf("read+write nfc contract: %+v", contract)
	}

	// Unknown operation under nfc/v1 is rejected by Negotiate.
	hello.Operations = map[Capability][]string{CapabilityNFC: {nfc.ReadNDEF, "lock-ndef"}}
	if _, err := Negotiate(hello); err == nil || !strings.Contains(err.Error(), `invalid operation "lock-ndef" for capability "nfc/v1"`) {
		t.Fatalf("Negotiate error for unknown nfc op = %v", err)
	}
}

func TestNFCServiceContent(t *testing.T) {
	readReq := ServiceRequest{ID: "tap", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000, MaxRecords: 4, MaxRecordBytes: 128}}
	writeReq := ServiceRequest{ID: "write", NFC: &nfc.Request{
		Operation:     nfc.WriteNDEF,
		TimeoutMillis: 5000,
		Records:       []nfc.Record{{Kind: nfc.RecordText, Language: "en", Text: "badge"}},
	}}
	for _, request := range []ServiceRequest{readReq, writeReq} {
		if err := request.Validate(); err != nil || request.capability() != CapabilityNFC {
			t.Fatalf("NFC request %s: %v (%q)", request.ID, err, request.capability())
		}
		committing := request
		committing.Commit = true
		if committing.Validate() == nil {
			t.Fatalf("accepted committing NFC service request %s", request.ID)
		}
		combined := request
		combined.Clipboard = &sharing.Clipboard{Text: "text"}
		if combined.Validate() == nil {
			t.Fatalf("accepted competing service operations for %s", request.ID)
		}
	}

	other := ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: "text"}}
	validRead := &nfc.Result{Records: []nfc.Record{{Kind: nfc.RecordText, Language: "en", Text: "badge"}}}
	validWrite := &nfc.Result{TagID: "nfc-0123456789abcdef0123456789abcdef", RecordCount: 1, BytesWritten: 14}

	for _, bad := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCancelled, NFC: validRead},
		{Status: EffectFailed, NFC: validRead},
		{Status: EffectCompleted, NFC: validRead, Permission: "authorized"},
		{Status: EffectCompleted, NFC: validWrite},
	} {
		if readReq.accept(bad) == nil {
			t.Fatalf("readReq accepted invalid NFC outcome: %+v", bad)
		}
	}
	for _, bad := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCancelled, NFC: validWrite},
		{Status: EffectFailed, NFC: validWrite},
		{Status: EffectCompleted, NFC: validWrite, Permission: "authorized"},
		{Status: EffectCompleted, NFC: validRead},
		{Status: EffectCompleted, NFC: &nfc.Result{RecordCount: 2, BytesWritten: 14}},
	} {
		if writeReq.accept(bad) == nil {
			t.Fatalf("writeReq accepted invalid NFC outcome: %+v", bad)
		}
	}
	if err := writeReq.accept(ServiceResult{Status: EffectCompleted, NFC: validWrite}); err != nil {
		t.Fatalf("writeReq rejected valid write outcome: %v", err)
	}
	if other.accept(ServiceResult{Status: EffectCompleted, NFC: validRead}) == nil ||
		other.accept(ServiceResult{Status: EffectCompleted, NFC: validWrite}) == nil {
		t.Fatal("unrelated service accepted NFC content")
	}
}

func TestNFCRequiresExplicitNonCommittingAction(t *testing.T) {
	requests := []struct {
		name string
		req  *ServiceRequest
	}{
		{"read-ndef", &ServiceRequest{ID: "tap", NFC: &nfc.Request{Operation: nfc.ReadNDEF}}},
		{"write-ndef", &ServiceRequest{ID: "tap", NFC: &nfc.Request{
			Operation: nfc.WriteNDEF,
			Records:   []nfc.Record{{Kind: nfc.RecordURI, URI: "https://example.com/tag"}},
		}}},
	}
	for _, op := range requests {
		t.Run(op.name, func(t *testing.T) {
			for _, tc := range []struct {
				name          string
				commit, clear bool
				saved         *SavedState
				want          string
			}{
				{name: "non-committing action"},
				{name: "commit action", commit: true, want: "nativeui: NFC requires a non-committing action"},
				{name: "clear draft", clear: true, want: "nativeui: NFC requires an explicit action that preserves the screen and editor"},
				{name: "saved result", saved: &SavedState{Route: "/"}, want: "nativeui: NFC requires an explicit action that preserves the screen and editor"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					route := Route{
						Path: "/",
						Screen: func(context.Context, Request) (Screen, error) {
							return Screen{
								Title:   "NFC",
								Text:    "Tap a tag.",
								Actions: []Action{{ID: "tap", Label: "Tap NFC tag", Commit: tc.commit}},
							}, nil
						},
						Actions: map[string]Handle{"tap": func(context.Context, Request) (Result, error) {
							return Result{Service: op.req, ClearDraft: tc.clear, Saved: tc.saved}, nil
						}},
						Services: map[string]ServiceRespond{"tap": func(context.Context, Request, ServiceResult) (Result, error) {
							return Result{}, nil
						}},
					}
					app, err := New("/", route)
					if err != nil {
						t.Fatal(err)
					}
					response, err := app.Dispatch(t.Context(), "/", "tap", nil)
					if tc.want == "" {
						if err != nil || response.Service == nil || response.Service.NFC == nil {
							t.Fatalf("refused valid NFC action: %+v, %v", response, err)
						}
					} else if err == nil || err.Error() != tc.want {
						t.Fatalf("Dispatch error = %v, want %q", err, tc.want)
					}
					if _, err := app.result(t.Context(), route, Result{Service: op.req}, nil, false); err == nil ||
						err.Error() != "nativeui: NFC requires an explicit action that preserves the screen and editor" {
						t.Fatalf("continuation NFC request was not refused: %v", err)
					}
				})
			}
		})
	}
}

func nfcRuntimeConnection(t *testing.T, runtime *Runtime, renderer string, available bool, ops ...string) string {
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
		if len(ops) > 0 {
			hello.Operations = map[Capability][]string{CapabilityNFC: ops}
		}
	}
	reply := serviceCommand(t, t.Context(), runtime, Command{Kind: "hello", Hello: hello})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	return reply.Connection
}

func TestNFCAdmissionAndRendererGating(t *testing.T) {
	readReq := &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000}}
	writeReq := &ServiceRequest{ID: "device", NFC: &nfc.Request{
		Operation:     nfc.WriteNDEF,
		TimeoutMillis: 5000,
		Records:       []nfc.Record{{Kind: nfc.RecordText, Language: "en", Text: "Hello"}},
	}}
	for _, tc := range []struct {
		name      string
		req       *ServiceRequest
		renderer  string
		available bool
		ops       []string
		wantOK    bool
	}{
		{"read webview rejected", readReq, "webview", true, []string{nfc.ReadNDEF}, false},
		{"read uikit rejected", readReq, "uikit", true, []string{nfc.ReadNDEF}, false},
		{"read android unavailable rejected", readReq, "android", false, nil, false},
		{"read android missing operation rejected", readReq, "android", true, nil, false},
		{"read android read-only admitted", readReq, "android", true, []string{nfc.ReadNDEF}, true},
		{"read android read+write admitted", readReq, "android", true, []string{nfc.ReadNDEF, nfc.WriteNDEF}, true},
		{"write webview rejected", writeReq, "webview", true, []string{nfc.ReadNDEF, nfc.WriteNDEF}, false},
		{"write uikit rejected", writeReq, "uikit", true, []string{nfc.ReadNDEF, nfc.WriteNDEF}, false},
		{"write android unavailable rejected", writeReq, "android", false, nil, false},
		{"write android missing operation rejected", writeReq, "android", true, nil, false},
		{"write android read-only rejected", writeReq, "android", true, []string{nfc.ReadNDEF}, false},
		{"write android read+write admitted", writeReq, "android", true, []string{nfc.ReadNDEF, nfc.WriteNDEF}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime, command := serviceFixtureWithConnection(t, tc.req, func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{}, nil
			}, nil, func(rt *Runtime) string {
				return nfcRuntimeConnection(t, rt, tc.renderer, tc.available, tc.ops...)
			})
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			actionReply := serviceCommand(t, t.Context(), runtime, command)
			if actionReply.Error != nil {
				t.Fatal(actionReply.Error)
			}
			// Write payloads stay withheld from action replies until complete admits them.
			if tc.req.NFC.Operation == nfc.WriteNDEF && actionReply.Response != nil && actionReply.Response.Service != nil {
				t.Fatalf("write-ndef payload leaked in unadmitted action reply: %+v", actionReply.Response.Service)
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

func TestNFCPresentServiceRefusesContinuationAndFileDrop(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  *ServiceRequest
	}{
		{"read-ndef", &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF}}},
		{"write-ndef", &ServiceRequest{ID: "device", NFC: &nfc.Request{
			Operation: nfc.WriteNDEF,
			Records:   []nfc.Record{{Kind: nfc.RecordText, Text: "hi"}},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime, command := serviceFixtureWithConnection(t, tc.req, func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{}, nil
			}, nil, func(rt *Runtime) string {
				return nfcRuntimeConnection(t, rt, "android", true, nfc.ReadNDEF, nfc.WriteNDEF)
			})
			session := runtime.sessions[command.Instance]
			rev := uint64(1)
			for _, source := range []struct {
				name   string
				record *runtimeAction
			}{
				{"continuation", &runtimeAction{resolves: "prev-task", response: Response{Service: cloneService(tc.req)}}},
				{"file-drop", &runtimeAction{dropRevision: &rev, response: Response{Service: cloneService(tc.req)}}},
			} {
				t.Run(source.name, func(t *testing.T) {
					reply := Reply{Response: &Response{}}
					session.mu.Lock()
					runtime.presentService(t.Context(), session, source.record, command, &reply)
					session.mu.Unlock()
					if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" {
						t.Fatalf("presentService did not refuse %s record: %+v", source.name, reply)
					}
				})
			}
		})
	}
}

func TestNFCSettlementOutcomesAndReplayRejection(t *testing.T) {
	validTag := "nfc-0123456789abcdef0123456789abcdef"
	validReadResult := &nfc.Result{
		TagID: validTag,
		Records: []nfc.Record{
			{Kind: nfc.RecordText, Language: "en", Text: "Pass 42"},
			{Kind: nfc.RecordURI, URI: "https://example.com/p/42"},
		},
	}
	validWriteResult := &nfc.Result{
		TagID:        validTag,
		RecordCount:  2,
		BytesWritten: 44,
		Formatted:    true,
	}

	scenarios := []struct {
		name      string
		request   *ServiceRequest
		completed *nfc.Result
	}{
		{
			name:      "read-ndef",
			request:   &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000, MaxRecords: 4, MaxRecordBytes: 128}},
			completed: validReadResult,
		},
		{
			name: "write-ndef",
			request: &ServiceRequest{ID: "device", NFC: &nfc.Request{
				Operation:     nfc.WriteNDEF,
				TimeoutMillis: 5000,
				Records: []nfc.Record{
					{Kind: nfc.RecordText, Language: "en", Text: "Pass 42"},
					{Kind: nfc.RecordURI, URI: "https://example.com/p/42"},
				},
			}},
			completed: validWriteResult,
		},
	}

	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			for _, status := range []EffectStatus{EffectCompleted, EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed} {
				t.Run(string(status), func(t *testing.T) {
					calls := 0
					runtime, command := serviceFixtureWithConnection(t, scenario.request, func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
						calls++
						if req.Values["body"] != "draft" || outcome.Status != status {
							t.Errorf("unexpected continuation state: values=%v status=%s", req.Values, outcome.Status)
						}
						if status == EffectCompleted {
							if scenario.name == "read-ndef" {
								if outcome.NFC == nil || outcome.NFC.TagID != validTag || len(outcome.NFC.Records) != 2 {
									t.Errorf("continuation lost NFC read result: %+v", outcome.NFC)
								}
							} else {
								if outcome.NFC == nil || outcome.NFC.TagID != validTag ||
									outcome.NFC.RecordCount != 2 || outcome.NFC.BytesWritten != 44 || !outcome.NFC.Formatted {
									t.Errorf("continuation lost NFC write result: %+v", outcome.NFC)
								}
							}
						}
						return Result{Announcement: string(status)}, nil
					}, nil, func(rt *Runtime) string {
						return nfcRuntimeConnection(t, rt, "android", true, nfc.ReadNDEF, nfc.WriteNDEF)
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
						settle.ServiceResult.NFC = scenario.completed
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
		})
	}
}

func TestNFCContinuationRejectsInvalidAndOversizedResults(t *testing.T) {
	t.Run("read-ndef", func(t *testing.T) {
		request := &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000, MaxRecords: 2, MaxRecordBytes: 32}}
		calls := 0
		runtime, command := serviceFixtureWithConnection(t, request, func(context.Context, Request, ServiceResult) (Result, error) {
			calls++
			return Result{}, nil
		}, nil, func(rt *Runtime) string {
			return nfcRuntimeConnection(t, rt, "android", true, nfc.ReadNDEF, nfc.WriteNDEF)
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
			{"write metadata on read", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{RecordCount: 1, BytesWritten: 10}}},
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
	})

	t.Run("write-ndef", func(t *testing.T) {
		request := &ServiceRequest{ID: "device", NFC: &nfc.Request{
			Operation:     nfc.WriteNDEF,
			TimeoutMillis: 5000,
			Records: []nfc.Record{
				{Kind: nfc.RecordText, Language: "en", Text: "ok"},
				{Kind: nfc.RecordURI, URI: "https://example.com"},
			},
		}}
		calls := 0
		runtime, command := serviceFixtureWithConnection(t, request, func(context.Context, Request, ServiceResult) (Result, error) {
			calls++
			return Result{}, nil
		}, nil, func(rt *Runtime) string {
			return nfcRuntimeConnection(t, rt, "android", true, nfc.ReadNDEF, nfc.WriteNDEF)
		})
		shown := admitService(t, runtime, command)
		command.Kind, command.ServiceID = "service-result", shown.ServiceID
		validTag := "nfc-0123456789abcdef0123456789abcdef"

		for i, tc := range []struct {
			name   string
			result *ServiceResult
		}{
			{"missing nfc payload", &ServiceResult{Status: EffectCompleted}},
			{"raw hardware UID", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: "04:01:02:03", RecordCount: 2, BytesWritten: 32}}},
			{"mismatched recordCount", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: validTag, RecordCount: 1, BytesWritten: 32}}},
			{"zero bytesWritten", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: validTag, RecordCount: 2, BytesWritten: 0}}},
			{"excess bytesWritten", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: validTag, RecordCount: 2, BytesWritten: nfc.MaxEncodedMessageBytes + 1}}},
			{"read records on write", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: validTag, Records: []nfc.Record{{Kind: nfc.RecordText, Text: "ok"}}}}},
			{"mixed read and write fields", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: validTag, Records: []nfc.Record{}, RecordCount: 2, BytesWritten: 32}}},
			{"payload on cancelled", &ServiceResult{Status: EffectCancelled, NFC: &nfc.Result{TagID: validTag, RecordCount: 2, BytesWritten: 32}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cmd := command
				cmd.Version = ProtocolVersion
				cmd.RequestID = "badw-" + string(rune('a'+i))
				cmd.ServiceResult = tc.result
				reply := runtime.Handle(t.Context(), cmd)
				if reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
					t.Fatalf("%s reached continuation or wrong error: %+v calls=%d", tc.name, reply, calls)
				}
			})
		}

		// Unknown wire fields on the JSON command are rejected before reaching the continuation.
		rawPayload, err := json.Marshal(map[string]any{
			"version":    ProtocolVersion,
			"kind":       "service-result",
			"connection": command.Connection,
			"instance":   command.Instance,
			"revision":   command.Revision,
			"requestId":  "badw-unknown",
			"serviceId":  command.ServiceID,
			"values":     command.Values,
			"serviceResult": map[string]any{
				"status": "completed",
				"nfc": map[string]any{
					"tagId":        validTag,
					"recordCount":  2,
					"bytesWritten": 32,
					"locked":       true,
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runtime.HandleJSON(t.Context(), string(rawPayload)); err == nil || calls != 0 {
			t.Fatalf("HandleJSON accepted unknown field in NFC write result: err=%v calls=%d", err, calls)
		}

		command.RequestID = "valid-write"
		command.ServiceResult = &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{
			TagID:        validTag,
			RecordCount:  2,
			BytesWritten: 32,
			Formatted:    false,
		}}
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || calls != 1 {
			t.Fatalf("valid NFC write result did not reach continuation: %+v calls=%d", reply, calls)
		}
	})
}
