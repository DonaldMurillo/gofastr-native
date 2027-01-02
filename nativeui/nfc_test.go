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

func nfcRuntimeConnection(t *testing.T, runtime *Runtime, renderer string, available bool, ops ...string) string {
	t.Helper()
	hello := &Hello{
		Minimum: 1, Maximum: 1, Renderer: renderer,
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			CapabilityLive: SupportAvailable, CapabilityNFC: SupportUnavailable,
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

func TestNFCCapabilityAndRequires(t *testing.T) {
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityNFC: SupportUnavailable,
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

	hello.Operations = map[Capability][]string{CapabilityNFC: {nfc.ReadNDEF, nfc.WriteNDEF}}
	contract, err = Negotiate(hello)
	if err != nil {
		t.Fatal(err)
	}
	if contract.OperationSupport(CapabilityNFC, nfc.ReadNDEF) != SupportAvailable ||
		contract.OperationSupport(CapabilityNFC, nfc.WriteNDEF) != SupportAvailable {
		t.Fatalf("read+write nfc contract: %+v", contract)
	}

	hello.Operations = map[Capability][]string{CapabilityNFC: {nfc.ReadNDEF, "lock-ndef"}}
	if _, err := Negotiate(hello); err == nil || !strings.Contains(err.Error(), `invalid operation "lock-ndef" for capability "nfc/v1"`) {
		t.Fatalf("Negotiate error for unknown nfc op = %v", err)
	}
}

func TestNFCServiceContent(t *testing.T) {
	readReq := ServiceRequest{ID: "tap", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000, MaxRecords: 4, MaxRecordBytes: 128}}
	writeReq := ServiceRequest{ID: "write", NFC: &nfc.Request{
		Operation: nfc.WriteNDEF, TimeoutMillis: 5000,
		Records: []nfc.Record{{Kind: nfc.RecordText, Language: "en", Text: "badge"}},
	}}
	for _, req := range []ServiceRequest{readReq, writeReq} {
		if err := req.Validate(); err != nil || req.capability() != CapabilityNFC {
			t.Fatalf("NFC request %s: %v (%q)", req.ID, err, req.capability())
		}
		committing := req
		committing.Commit = true
		if committing.Validate() == nil {
			t.Fatalf("accepted committing NFC service request %s", req.ID)
		}
		combined := req
		combined.Clipboard = &sharing.Clipboard{Text: "text"}
		if combined.Validate() == nil {
			t.Fatalf("accepted competing service operations for %s", req.ID)
		}
	}

	other := ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: "text"}}
	validRead := &nfc.Result{Records: []nfc.Record{{Kind: nfc.RecordText, Language: "en", Text: "badge"}}}
	validWrite := &nfc.Result{TagID: "nfc-0123456789abcdef0123456789abcdef", RecordCount: 1, BytesWritten: 14}
	for _, bad := range []ServiceResult{
		{Status: EffectCompleted}, {Status: EffectCancelled, NFC: validRead}, {Status: EffectFailed, NFC: validRead},
		{Status: EffectCompleted, NFC: validRead, Permission: "authorized"}, {Status: EffectCompleted, NFC: validWrite},
	} {
		if readReq.accept(bad) == nil {
			t.Fatalf("readReq accepted invalid NFC outcome: %+v", bad)
		}
	}
	for _, bad := range []ServiceResult{
		{Status: EffectCompleted}, {Status: EffectCancelled, NFC: validWrite}, {Status: EffectFailed, NFC: validWrite},
		{Status: EffectCompleted, NFC: validWrite, Permission: "authorized"}, {Status: EffectCompleted, NFC: validRead},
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
	for _, op := range []struct {
		name string
		req  *ServiceRequest
	}{
		{"read-ndef", &ServiceRequest{ID: "tap", NFC: &nfc.Request{Operation: nfc.ReadNDEF}}},
		{"write-ndef", &ServiceRequest{ID: "tap", NFC: &nfc.Request{Operation: nfc.WriteNDEF, Records: []nfc.Record{{Kind: nfc.RecordURI, URI: "https://example.com/tag"}}}}},
	} {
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
							return Screen{Title: "NFC", Text: "Tap a tag.", Actions: []Action{{ID: "tap", Label: "Tap NFC tag", Commit: tc.commit}}}, nil
						},
						Actions: map[string]Handle{"tap": func(context.Context, Request) (Result, error) {
							return Result{Service: op.req, ClearDraft: tc.clear, Saved: tc.saved}, nil
						}},
						Services: map[string]ServiceRespond{"tap": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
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
					if _, err := app.commandResult(t.Context(), route, Result{Service: op.req}, nil, false); err == nil ||
						err.Error() != "nativeui: NFC requires an explicit action that preserves the screen and editor" {
						t.Fatalf("continuation NFC request was not refused: %v", err)
					}
				})
			}
		})
	}
}

func TestNFCAdmissionAndRendererGating(t *testing.T) {
	readReq := &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000}}
	writeReq := &ServiceRequest{ID: "device", NFC: &nfc.Request{
		Operation: nfc.WriteNDEF, TimeoutMillis: 5000,
		Records: []nfc.Record{{Kind: nfc.RecordText, Language: "en", Text: "Hello"}},
	}}
	both, readOnly := []string{nfc.ReadNDEF, nfc.WriteNDEF}, []string{nfc.ReadNDEF}
	for _, tc := range []struct {
		name      string
		req       *ServiceRequest
		renderer  string
		available bool
		ops       []string
		wantOK    bool
	}{
		{"read webview rejected", readReq, "webview", true, readOnly, false},
		{"read uikit unavailable rejected", readReq, "uikit", false, nil, false},
		{"read uikit missing operation rejected", readReq, "uikit", true, nil, false},
		{"read uikit read-only admitted", readReq, "uikit", true, readOnly, true},
		{"read uikit read+write admitted", readReq, "uikit", true, both, true},
		{"read android unavailable rejected", readReq, "android", false, nil, false},
		{"read android missing operation rejected", readReq, "android", true, nil, false},
		{"read android read-only admitted", readReq, "android", true, readOnly, true},
		{"read android read+write admitted", readReq, "android", true, both, true},
		{"write webview rejected", writeReq, "webview", true, both, false},
		{"write uikit unavailable rejected", writeReq, "uikit", false, nil, false},
		{"write uikit missing operation rejected", writeReq, "uikit", true, nil, false},
		{"write uikit read-only rejected", writeReq, "uikit", true, readOnly, false},
		{"write uikit read+write admitted", writeReq, "uikit", true, both, true},
		{"write android unavailable rejected", writeReq, "android", false, nil, false},
		{"write android missing operation rejected", writeReq, "android", true, nil, false},
		{"write android read-only rejected", writeReq, "android", true, readOnly, false},
		{"write android read+write admitted", writeReq, "android", true, both, true},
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
			if tc.req.NFC.Operation == nfc.WriteNDEF && actionReply.Response != nil && actionReply.Response.Service != nil {
				t.Fatalf("write-ndef payload leaked in unadmitted action reply: %+v", actionReply.Response.Service)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, t.Context(), runtime, command)
			if tc.wantOK {
				if reply.Error != nil || reply.ServiceID == "" || reply.Response.Service == nil || reply.Response.Service.NFC == nil {
					t.Fatalf("expected NFC admission, got %+v", reply)
				}
			} else if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
				t.Fatalf("expected unsupported admission failure, got %+v", reply)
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
		{"write-ndef", &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.WriteNDEF, Records: []nfc.Record{{Kind: nfc.RecordText, Text: "hi"}}}}},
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
	const validTag = "nfc-0123456789abcdef0123456789abcdef"
	recs := []nfc.Record{
		{Kind: nfc.RecordText, Language: "en", Text: "Pass 42"},
		{Kind: nfc.RecordURI, URI: "https://example.com/p/42"},
	}
	for _, scenario := range []struct {
		name      string
		request   *ServiceRequest
		completed *nfc.Result
	}{
		{"read-ndef", &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000, MaxRecords: 4, MaxRecordBytes: 128}}, &nfc.Result{TagID: validTag, Records: recs}},
		{"write-ndef", &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.WriteNDEF, TimeoutMillis: 5000, Records: recs}}, &nfc.Result{TagID: validTag, RecordCount: 2, BytesWritten: 44, Formatted: true}},
	} {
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
							} else if outcome.NFC == nil || outcome.NFC.TagID != validTag || outcome.NFC.RecordCount != 2 || outcome.NFC.BytesWritten != 44 || !outcome.NFC.Formatted {
								t.Errorf("continuation lost NFC write result: %+v", outcome.NFC)
							}
						}
						return Result{Announcement: string(status)}, nil
					}, nil, func(rt *Runtime) string {
						return nfcRuntimeConnection(t, rt, "android", true, nfc.ReadNDEF, nfc.WriteNDEF)
					})
					shown := admitService(t, runtime, command)

					replayComplete := command
					replayComplete.Kind, replayComplete.RequestID, replayComplete.Action = "complete", "start", "start"
					if recovered := serviceCommand(t, t.Context(), runtime, replayComplete); recovered.Error != nil || recovered.ServiceID != shown.ServiceID {
						t.Fatalf("completion recovery did not return the active NFC task: %+v", recovered)
					}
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
					if firstReply := serviceCommand(t, t.Context(), runtime, settle); firstReply.Error != nil || calls != 1 {
						t.Fatalf("NFC settlement failed: %+v calls=%d", firstReply, calls)
					}
					if sameReplay := serviceCommand(t, t.Context(), runtime, settle); sameReplay.Error != nil || calls != 1 {
						t.Fatalf("identical replay failed or re-invoked continuation: %+v calls=%d", sameReplay, calls)
					}
					conflict := settle
					conflict.ServiceResult = &ServiceResult{Status: EffectFailed, Message: "altered"}
					if conflictReply := serviceCommand(t, t.Context(), runtime, conflict); conflictReply.Error == nil || conflictReply.Error.Code != "conflict" {
						t.Fatalf("expected conflict on altered replay, got %+v", conflictReply)
					}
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
	const validTag = "nfc-0123456789abcdef0123456789abcdef"
	validText := nfc.Record{Kind: nfc.RecordText, Language: "en", Text: "ok"}
	runRejects := func(t *testing.T, rt *Runtime, cmd Command, prefix string, calls *int, cases []struct {
		name   string
		result *ServiceResult
	}) {
		for i, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				c := cmd
				c.Version, c.RequestID, c.ServiceResult = ProtocolVersion, prefix+string(rune('a'+i)), tc.result
				if reply := rt.Handle(t.Context(), c); reply.Error == nil || reply.Error.Code != "validation" || *calls != 0 {
					t.Fatalf("%s reached continuation or wrong error: %+v calls=%d", tc.name, reply, *calls)
				}
			})
		}
	}

	t.Run("read-ndef", func(t *testing.T) {
		calls := 0
		runtime, command := serviceFixtureWithConnection(t, &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000, MaxRecords: 2, MaxRecordBytes: 32}}, func(context.Context, Request, ServiceResult) (Result, error) {
			calls++
			return Result{}, nil
		}, nil, func(rt *Runtime) string {
			return nfcRuntimeConnection(t, rt, "android", true, nfc.ReadNDEF, nfc.WriteNDEF)
		})
		shown := admitService(t, runtime, command)
		command.Kind, command.ServiceID = "service-result", shown.ServiceID
		runRejects(t, runtime, command, "bad-", &calls, []struct {
			name   string
			result *ServiceResult
		}{
			{"missing nfc payload", &ServiceResult{Status: EffectCompleted}},
			{"raw hardware UID", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: "04:01:02:03", Records: []nfc.Record{validText}}}},
			{"too many records", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{Records: []nfc.Record{validText, validText, validText}}}},
			{"oversized record", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{Records: []nfc.Record{{Kind: nfc.RecordText, Text: strings.Repeat("a", 33)}}}}},
			{"invalid UTF-8 direct Handle", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{Records: []nfc.Record{{Kind: nfc.RecordText, Text: string([]byte{0xff, 0xfe})}}}}},
			{"oversized combined payload", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{Records: []nfc.Record{{Kind: nfc.RecordUnknown, Payload: bytes.Repeat([]byte("x"), 4097)}}}}},
			{"write metadata on read", &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{RecordCount: 1, BytesWritten: 10}}},
			{"payload on cancelled", &ServiceResult{Status: EffectCancelled, NFC: &nfc.Result{Records: []nfc.Record{validText}}}},
		})
		command.RequestID = "valid"
		command.ServiceResult = &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: validTag, Records: []nfc.Record{validText}}}
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || calls != 1 {
			t.Fatalf("valid NFC result did not reach continuation: %+v calls=%d", reply, calls)
		}
	})

	t.Run("write-ndef", func(t *testing.T) {
		calls := 0
		runtime, command := serviceFixtureWithConnection(t, &ServiceRequest{ID: "device", NFC: &nfc.Request{
			Operation: nfc.WriteNDEF, TimeoutMillis: 5000,
			Records: []nfc.Record{validText, {Kind: nfc.RecordURI, URI: "https://example.com"}},
		}}, func(context.Context, Request, ServiceResult) (Result, error) {
			calls++
			return Result{}, nil
		}, nil, func(rt *Runtime) string {
			return nfcRuntimeConnection(t, rt, "android", true, nfc.ReadNDEF, nfc.WriteNDEF)
		})
		shown := admitService(t, runtime, command)
		command.Kind, command.ServiceID = "service-result", shown.ServiceID
		runRejects(t, runtime, command, "badw-", &calls, []struct {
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
		})
		rawPayload, err := json.Marshal(map[string]any{
			"version": ProtocolVersion, "kind": "service-result", "connection": command.Connection,
			"instance": command.Instance, "revision": command.Revision, "requestId": "badw-unknown",
			"serviceId": command.ServiceID, "values": command.Values,
			"serviceResult": map[string]any{"status": "completed", "nfc": map[string]any{"tagId": validTag, "recordCount": 2, "bytesWritten": 32, "locked": true}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runtime.HandleJSON(t.Context(), string(rawPayload)); err == nil || calls != 0 {
			t.Fatalf("HandleJSON accepted unknown field in NFC write result: err=%v calls=%d", err, calls)
		}
		command.RequestID = "valid-write"
		command.ServiceResult = &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: validTag, RecordCount: 2, BytesWritten: 32}}
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || calls != 1 {
			t.Fatalf("valid NFC write result did not reach continuation: %+v calls=%d", reply, calls)
		}
	})
}

func TestNFCWriteCompleteReplayAndPendingInvariants(t *testing.T) {
	const secretText = "nfc-write-secret-payload-9421"
	writeReq := &nfc.Request{
		Operation: nfc.WriteNDEF, TimeoutMillis: 5000,
		Records: []nfc.Record{{Kind: nfc.RecordText, Language: "en", Text: secretText}},
	}

	t.Run("refused complete replays error and scrubs withheld payload", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			operations []string
			conflict   bool
			wantCode   string
		}{
			{"android omits write-ndef", []string{nfc.ReadNDEF}, false, "unsupported"},
			{"android input conflict before admission", []string{nfc.ReadNDEF, nfc.WriteNDEF}, true, "conflict"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := context.Background()
				app, err := New("/device", Route{
					Path: "/device",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Device", Form: &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Body", Value: "draft-1"}}}, Actions: []Action{{ID: "start", Label: "Write Tag"}}}, nil
					},
					Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{ID: "device", NFC: writeReq}}, nil
					}},
					Services: map[string]ServiceRespond{"device": func(context.Context, Request, ServiceResult) (Result, error) {
						t.Fatal("refused NFC write reached continuation")
						return Result{}, nil
					}},
				})
				if err != nil {
					t.Fatal(err)
				}
				runtime, err := NewRuntime(app, RuntimeOptions{})
				if err != nil {
					t.Fatal(err)
				}
				conn := nfcRuntimeConnection(t, runtime, "android", true, tc.operations...)
				opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn, Route: "/device"})
				if opened.Error != nil {
					t.Fatal(opened.Error)
				}
				cmd := Command{Kind: "action", Action: "start", RequestID: "start", Connection: conn, Instance: opened.Instance, Revision: opened.Revision, Values: map[string]string{"body": "draft-1"}}
				acted := serviceCommand(t, ctx, runtime, cmd)
				if acted.Error != nil {
					t.Fatal(acted.Error)
				}
				assertNoLeak(t, "pre-admission action reply", acted, secretText)

				cmd.Kind = "complete"
				if tc.conflict {
					cmd.Values = map[string]string{"body": "draft-2"}
				}
				refused := serviceCommand(t, ctx, runtime, cmd)
				assertRefusedCode(t, refused, tc.wantCode, "refused complete")
				assertNoLeak(t, "refused complete reply", refused, secretText)
				session := runtime.sessions[opened.Instance]
				if session.actions[cmd.RequestID].response.Service != nil || session.service != nil {
					t.Fatal("refused NFC write retained withheld service payload in session")
				}

				if tc.conflict {
					cmd.Values = map[string]string{"body": "draft-1"}
				}
				replay := serviceCommand(t, ctx, runtime, cmd)
				assertRefusedCode(t, replay, tc.wantCode, "replayed refused complete")
				if replay.Error.Message != refused.Error.Message {
					t.Fatalf("replayed refused complete changed: first=%+v replay=%+v", refused, replay)
				}
				assertNoLeak(t, "replayed refused complete reply", replay, secretText)
			})
		}
	})

	t.Run("transient pending foreground owner preserves withheld payload for replay", func(t *testing.T) {
		ctx := context.Background()
		settledCalls := 0
		hello := &Hello{
			Minimum: 1, Maximum: 1, Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
				CapabilityPresentation: SupportAvailable, CapabilityNFC: SupportAvailable,
			},
			Operations: map[Capability][]string{CapabilityNFC: {nfc.ReadNDEF, nfc.WriteNDEF}},
		}
		runtime, conn, holderInst := openClipApp(t, Route{
			Path: "/device",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Device", Text: "Tags", Actions: []Action{{ID: "hold", Label: "Hold"}, {ID: "write", Label: "Write"}}}, nil
			},
			Actions: map[string]Handle{
				"hold": func(context.Context, Request) (Result, error) {
					return Result{Presentation: &Presentation{ID: "alert", Kind: PresentationAlert, Title: "Busy", Choices: []PresentationChoice{{ID: "ok", Label: "OK"}}, Dismissible: true}}, nil
				},
				"write": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "device", NFC: writeReq}}, nil
				},
			},
			Presentations: map[string]Respond{"alert": func(context.Context, Request, PresentationResult) (Result, error) { return Result{}, nil }},
			Services: map[string]ServiceRespond{"device": func(context.Context, Request, ServiceResult) (Result, error) {
				settledCalls++
				return Result{Announcement: "Tag written."}, nil
			}},
		}, RuntimeOptions{}, hello)
		target := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn, Route: "/device"})
		if target.Error != nil {
			t.Fatalf("open failed: target=%+v", target)
		}

		holdCmd := Command{Kind: "action", Action: "hold", RequestID: "hold", Connection: conn, Instance: holderInst, Revision: 1}
		if reply := serviceCommand(t, ctx, runtime, holdCmd); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		holdCmd.Kind = "complete"
		if held := serviceCommand(t, ctx, runtime, holdCmd); held.Error != nil || held.PresentationID == "" {
			t.Fatalf("holder presentation not admitted: %+v", held)
		}

		writeCmd := Command{Kind: "action", Action: "write", RequestID: "write", Connection: conn, Instance: target.Instance, Revision: target.Revision}
		acted := serviceCommand(t, ctx, runtime, writeCmd)
		if acted.Error != nil {
			t.Fatal(acted.Error)
		}
		assertNoLeak(t, "pre-admission pending action reply", acted, secretText)

		writeCmd.Kind = "complete"
		pending := serviceCommand(t, ctx, runtime, writeCmd)
		if pending.Error == nil || pending.Error.Code != "pending" || pending.ServiceID != "" {
			t.Fatalf("expected pending while holder active, got: %+v", pending)
		}
		assertNoLeak(t, "pending complete reply", pending, secretText)
		targetSession := runtime.sessions[target.Instance]
		if targetSession.actions[writeCmd.RequestID].response.Service == nil {
			t.Fatal("transient pending cleared withheld NFC write service payload")
		}
		if targetSession.actions[writeCmd.RequestID].admittingService {
			t.Fatal("admittingService leaked true after pending complete")
		}

		targetSession.actions[writeCmd.RequestID].admittingService = true
		inFlight := serviceCommand(t, ctx, runtime, writeCmd)
		targetSession.actions[writeCmd.RequestID].admittingService = false
		if inFlight.Error == nil || inFlight.Error.Code != "pending" {
			t.Fatalf("expected fast pending while admittingService=true, got: %+v", inFlight)
		}

		if closed := serviceCommand(t, ctx, runtime, Command{Kind: "close", Connection: conn, Instance: holderInst}); closed.Error != nil {
			t.Fatal(closed.Error)
		}
		admitted := serviceCommand(t, ctx, runtime, writeCmd)
		if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || admitted.Response.Service.NFC == nil {
			t.Fatalf("expected NFC write admission after holder cleared, got: %+v", admitted)
		}
		if targetSession.actions[writeCmd.RequestID].response.Service != nil {
			t.Fatal("admitted NFC write retained withheld service payload in action record")
		}
		settled := serviceCommand(t, ctx, runtime, Command{
			Kind: "service-result", Connection: conn, Instance: target.Instance, Revision: target.Revision,
			RequestID: "write-done", ServiceID: admitted.ServiceID,
			ServiceResult: &ServiceResult{Status: EffectCompleted, NFC: &nfc.Result{TagID: "nfc-0123456789abcdef0123456789abcdef", RecordCount: 1, BytesWritten: 38}},
		})
		if settled.Error != nil || settledCalls != 1 {
			t.Fatalf("expected NFC write settlement, got: %+v calls=%d", settled, settledCalls)
		}
		afterSettle := serviceCommand(t, ctx, runtime, writeCmd)
		if afterSettle.Error != nil || afterSettle.ServiceID != "" || (afterSettle.Response != nil && afterSettle.Response.Service != nil) {
			t.Fatalf("post-settlement replay re-emitted NFC write payload: %+v", afterSettle)
		}
		assertNoLeak(t, "post-settlement replay", afterSettle, secretText)
	})

	t.Run("uikit read and write settle without hardware tagId", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			req  *ServiceRequest
			res  *nfc.Result
		}{
			{"read-ndef", &ServiceRequest{ID: "device", NFC: &nfc.Request{Operation: nfc.ReadNDEF, TimeoutMillis: 5000}}, &nfc.Result{Records: []nfc.Record{}}},
			{"write-ndef", &ServiceRequest{ID: "device", NFC: writeReq}, &nfc.Result{RecordCount: 1, BytesWritten: 38}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				calls := 0
				runtime, command := serviceFixtureWithConnection(t, tc.req, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
					calls++
					if outcome.Status != EffectCompleted || outcome.NFC == nil || outcome.NFC.TagID != "" || outcome.NFC.Formatted {
						t.Errorf("unexpected uikit NFC outcome: %+v", outcome)
					}
					return Result{Announcement: "ok"}, nil
				}, nil, func(rt *Runtime) string {
					return nfcRuntimeConnection(t, rt, "uikit", true, nfc.ReadNDEF, nfc.WriteNDEF)
				})
				shown := admitService(t, runtime, command)
				settle := command
				settle.Kind, settle.RequestID, settle.ServiceID = "service-result", "uikit-settle", shown.ServiceID
				settle.ServiceResult = &ServiceResult{Status: EffectCompleted, NFC: tc.res}
				if reply := serviceCommand(t, t.Context(), runtime, settle); reply.Error != nil || calls != 1 {
					t.Fatalf("uikit NFC settlement failed: %+v calls=%d", reply, calls)
				}
			})
		}
	})
}
