package watch_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/watch"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

const (
	validMessageID  = "wmsg-0123456789abcdef0123456789abcdef"
	validMessageID2 = "wmsg-fedcba9876543210fedcba9876543210"
)

func TestDefinitionContractAndStaticLint(t *testing.T) {
	def := watch.Definition()
	extensiontest.Check(t, def)
	if problems := extensionlint.Static(def.Manifest, def.Assets); len(problems) > 0 {
		t.Fatalf("unexpected static lint problems: %v", problems)
	}
	if def.Manifest.Name != watch.Name {
		t.Fatalf("manifest name = %q, want %q", def.Manifest.Name, watch.Name)
	}
	if def.Manifest.Kind != extension.ServiceKind {
		t.Fatalf("manifest kind = %q, want %q", def.Manifest.Kind, extension.ServiceKind)
	}
	if def.Manifest.Android == nil || len(def.Manifest.Android.Permissions) != 0 {
		t.Fatalf("expected Android adapter with zero broad permissions, got %+v", def.Manifest.Android)
	}
}

func TestValidOperationsAndResults(t *testing.T) {
	registry, err := extension.New(watch.Definition())
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		req       watch.Request
		rawResult string
		check     func(t *testing.T, res watch.Result)
	}{
		{
			name:      "status",
			req:       watch.Request{Operation: watch.Status},
			rawResult: `{"paired":true,"companionInstalled":true,"reachable":true,"stateRevision":4,"pendingMessages":2}`,
			check: func(t *testing.T, res watch.Result) {
				if !res.Paired || !res.CompanionInstalled || !res.Reachable || res.StateRevision != 4 || res.PendingMessages != 2 {
					t.Fatalf("unexpected status result: %+v", res)
				}
			},
		},
		{
			name:      "update-state-delivered",
			req:       watch.Request{Operation: watch.UpdateState, Revision: 5, Entries: map[string]string{"workout": "running", "zone": "3"}},
			rawResult: `{"acceptedRevision":5,"delivered":true}`,
			check: func(t *testing.T, res watch.Result) {
				if res.AcceptedRevision != 5 || !res.Delivered {
					t.Fatalf("unexpected update-state result: %+v", res)
				}
			},
		},
		{
			name:      "update-state-queued-empty",
			req:       watch.Request{Operation: watch.UpdateState, Revision: 6},
			rawResult: `{"acceptedRevision":6,"delivered":false}`,
			check: func(t *testing.T, res watch.Result) {
				if res.AcceptedRevision != 6 || res.Delivered {
					t.Fatalf("unexpected queued update-state result: %+v", res)
				}
			},
		},
		{
			name:      "send-message-default-timeout",
			req:       watch.Request{Operation: watch.SendMessage, Topic: "workout.pause", Payload: `{"reason":"user"}`},
			rawResult: `{"messageId":"` + validMessageID + `","replyPayload":"{\"ok\":true}"}`,
			check: func(t *testing.T, res watch.Result) {
				if res.MessageID != validMessageID || res.ReplyPayload != `{"ok":true}` {
					t.Fatalf("unexpected send-message result: %+v", res)
				}
			},
		},
		{
			name:      "send-message-empty-reply",
			req:       watch.Request{Operation: watch.SendMessage, Topic: "ping", Payload: "", TimeoutMillis: 2500},
			rawResult: `{"messageId":"` + validMessageID2 + `"}`,
			check: func(t *testing.T, res watch.Result) {
				if res.MessageID != validMessageID2 || res.ReplyPayload != "" {
					t.Fatalf("unexpected send-message empty reply: %+v", res)
				}
			},
		},
		{
			name:      "next-message-empty",
			req:       watch.Request{Operation: watch.NextMessage},
			rawResult: `{"hasMessage":false}`,
			check: func(t *testing.T, res watch.Result) {
				if res.HasMessage || res.Message != nil {
					t.Fatalf("unexpected empty next-message: %+v", res)
				}
			},
		},
		{
			name:      "next-message-present",
			req:       watch.Request{Operation: watch.NextMessage},
			rawResult: `{"hasMessage":true,"message":{"id":"` + validMessageID + `","topic":"workout.lap","payload":"{\"lap\":2}","receivedAtMillis":1733875200000}}`,
			check: func(t *testing.T, res watch.Result) {
				if !res.HasMessage || res.Message == nil || res.Message.ID != validMessageID || res.Message.Topic != "workout.lap" || res.Message.ReceivedAtMillis != 1733875200000 {
					t.Fatalf("unexpected next-message: %+v", res)
				}
			},
		},
		{
			name:      "acknowledge",
			req:       watch.Request{Operation: watch.Acknowledge, MessageID: validMessageID},
			rawResult: `{"messageId":"` + validMessageID + `","pendingMessages":1}`,
			check: func(t *testing.T, res watch.Result) {
				if res.MessageID != validMessageID || res.PendingMessages != 1 {
					t.Fatalf("unexpected acknowledge result: %+v", res)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			op, err := watch.Service(tc.req)
			if err != nil {
				t.Fatalf("Service(%+v): %v", tc.req, err)
			}
			if tc.req.Operation == watch.SendMessage && tc.req.TimeoutMillis == 0 {
				if !strings.Contains(op.Payload, `"timeoutMillis":5000`) {
					t.Fatalf("expected default timeoutMillis 5000 in %s", op.Payload)
				}
			}
			if err := registry.ValidateService(*op); err != nil {
				t.Fatalf("ValidateService: %v", err)
			}
			if err := registry.AcceptService(*op, tc.rawResult); err != nil {
				t.Fatalf("AcceptService: %v", err)
			}
			res, err := watch.DecodeResult(tc.rawResult)
			if err != nil {
				t.Fatalf("DecodeResult: %v", err)
			}
			if err := tc.req.Accept(res); err != nil {
				t.Fatalf("Request.Accept: %v", err)
			}
			tc.check(t, res)
		})
	}
}

func TestRequestEnvelopeBoundary(t *testing.T) {
	state := watch.Request{Operation: watch.UpdateState, Revision: 9223372036854775807, Entries: map[string]string{}}
	for i := 0; i < 7; i++ {
		state.Entries[fmt.Sprintf("key-%d", i)] = strings.Repeat("a", watch.MaxValueBytes)
	}
	state.Entries["last"] = "<\n☃"

	send := watch.Request{Operation: watch.SendMessage, Topic: `a"<&`, Payload: "<\n☃"}
	for _, tc := range []struct {
		name    string
		request watch.Request
	}{
		{"state", state},
		{"send-default-timeout", send},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := tc.request
			wireRequest := request
			if request.Operation == watch.SendMessage {
				wireRequest.TimeoutMillis = watch.DefaultTimeoutMillis
			}
			encoded, err := json.Marshal(wireRequest)
			if err != nil {
				t.Fatal(err)
			}
			padding := strings.Repeat("a", extension.MaxPayload-len(encoded))
			add := func(suffix string) {
				if request.Operation == watch.UpdateState {
					request.Entries["last"] += suffix
				} else {
					request.Payload += suffix
				}
			}
			add(padding)
			if err := request.Validate(); err != nil {
				t.Fatalf("Validate at the limit: %v", err)
			}
			op, err := watch.Service(request)
			if err != nil {
				t.Fatal(err)
			}
			if len(op.Payload) != extension.MaxPayload {
				t.Fatalf("encoded length = %d, want %d", len(op.Payload), extension.MaxPayload)
			}
			if err := watch.Definition().ValidateService(*op); err != nil {
				t.Fatalf("service admission at the limit: %v", err)
			}
			add("a")
			if err := request.Validate(); err == nil {
				t.Error("Validate accepted one byte over the limit")
			}
			if _, err := watch.Service(request); err == nil {
				t.Error("Service accepted one byte over the limit")
			}
		})
	}
}

func TestMessageResultsKeepFullPayloadLimit(t *testing.T) {
	registry, err := extension.New(watch.Definition())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		request watch.Request
		result  watch.Result
	}{
		{
			name:    "reply",
			request: watch.Request{Operation: watch.SendMessage, Topic: "ping"},
			result:  watch.Result{MessageID: validMessageID, ReplyPayload: strings.Repeat("<", watch.MaxReplyBytes)},
		},
		{
			name:    "inbox",
			request: watch.Request{Operation: watch.NextMessage},
			result: watch.Result{HasMessage: true, Message: &watch.Message{
				ID: validMessageID, Topic: "ping", Payload: strings.Repeat("<", watch.MaxInboxPayloadBytes), ReceivedAtMillis: 1,
			}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op, err := watch.Service(tc.request)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(tc.result)
			if err != nil {
				t.Fatal(err)
			}
			if len(encoded) <= extension.MaxPayload {
				t.Fatal("fixture must exercise the larger result envelope")
			}
			if err := registry.AcceptService(*op, string(encoded)); err != nil {
				t.Fatalf("full-size payload should fit the result envelope: %v", err)
			}
		})
	}
}

func TestRequestValidationAndBounds(t *testing.T) {
	tooManyEntries := make(map[string]string, watch.MaxStateEntries+1)
	for i := 0; i <= watch.MaxStateEntries; i++ {
		tooManyEntries[fmt.Sprintf("k%02d", i)] = "v"
	}

	oversizedState := make(map[string]string, 20)
	for i := 0; i < 20; i++ {
		oversizedState[fmt.Sprintf("k%02d", i)] = strings.Repeat("a", 900)
	}

	wireOversizedState := make(map[string]string, 10)
	for i := 0; i < 10; i++ {
		wireOversizedState[fmt.Sprintf("k%02d", i)] = strings.Repeat("b", 900)
	}

	invalidRequests := []struct {
		name string
		req  watch.Request
	}{
		{"unknown-operation", watch.Request{Operation: "pair"}},
		{"status-with-revision", watch.Request{Operation: watch.Status, Revision: 1}},
		{"status-with-entries", watch.Request{Operation: watch.Status, Entries: map[string]string{}}},
		{"status-with-topic", watch.Request{Operation: watch.Status, Topic: "a"}},
		{"status-with-message-id", watch.Request{Operation: watch.Status, MessageID: validMessageID}},
		{"update-state-zero-revision", watch.Request{Operation: watch.UpdateState, Revision: 0}},
		{"update-state-negative-revision", watch.Request{Operation: watch.UpdateState, Revision: -2}},
		{"update-state-with-topic", watch.Request{Operation: watch.UpdateState, Revision: 1, Topic: "a"}},
		{"update-state-too-many-entries", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: tooManyEntries}},
		{"update-state-empty-key", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{"": "v"}}},
		{"update-state-long-key", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{strings.Repeat("k", watch.MaxKeyBytes+1): "v"}}},
		{"update-state-control-key", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{"bad\nkey": "v"}}},
		{"update-state-long-value", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{"k": strings.Repeat("v", watch.MaxValueBytes+1)}}},
		{"update-state-nul-value", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{"k": "a\x00b"}}},
		{"update-state-invalid-utf8-key", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{string([]byte{0xff}): "v"}}},
		{"update-state-oversized-json", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: oversizedState}},
		{"update-state-oversized-envelope", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: wireOversizedState}},
		{"send-message-empty-topic", watch.Request{Operation: watch.SendMessage, Topic: ""}},
		{"send-message-long-topic", watch.Request{Operation: watch.SendMessage, Topic: strings.Repeat("t", watch.MaxMessageTopicBytes+1)}},
		{"send-message-control-topic", watch.Request{Operation: watch.SendMessage, Topic: "bad\ttopic"}},
		{"send-message-nul-payload", watch.Request{Operation: watch.SendMessage, Topic: "ping", Payload: "a\x00b"}},
		{"send-message-oversized-payload", watch.Request{Operation: watch.SendMessage, Topic: "ping", Payload: strings.Repeat("p", watch.MaxRequestBytes+1)}},
		{"send-message-negative-timeout", watch.Request{Operation: watch.SendMessage, Topic: "ping", TimeoutMillis: -1}},
		{"send-message-excessive-timeout", watch.Request{Operation: watch.SendMessage, Topic: "ping", TimeoutMillis: watch.MaxTimeoutMillis + 1}},
		{"send-message-with-revision", watch.Request{Operation: watch.SendMessage, Topic: "ping", Revision: 1}},
		{"next-message-with-message-id", watch.Request{Operation: watch.NextMessage, MessageID: validMessageID}},
		{"acknowledge-missing-id", watch.Request{Operation: watch.Acknowledge}},
		{"acknowledge-bad-prefix", watch.Request{Operation: watch.Acknowledge, MessageID: "msg-0123456789abcdef0123456789abcdef"}},
		{"acknowledge-uppercase-hex", watch.Request{Operation: watch.Acknowledge, MessageID: "wmsg-0123456789ABCDEF0123456789abcdef"}},
		{"acknowledge-short-id", watch.Request{Operation: watch.Acknowledge, MessageID: "wmsg-0123456789abcdef"}},
		{"acknowledge-with-topic", watch.Request{Operation: watch.Acknowledge, MessageID: validMessageID, Topic: "x"}},
	}

	for _, tc := range invalidRequests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.req.Validate(); err == nil {
				t.Fatalf("Request.Validate unexpectedly accepted %+v", tc.req)
			}
			if _, err := watch.Service(tc.req); err == nil {
				t.Fatalf("Service unexpectedly accepted %+v", tc.req)
			}
		})
	}
}

func TestStrictWirePayloadAndResultValidation(t *testing.T) {
	registry, err := extension.New(watch.Definition())
	if err != nil {
		t.Fatal(err)
	}

	invalidPayloads := []string{
		``,
		`[]`,
		`null`,
		`{"operation":"status","unknown":true}`,
		`{"operation":"status","revision":0}`,
		`{"operation":"status","entries":{}}`,
		`{"operation":"next-message","timeoutMillis":0}`,
		`{"operation":"send-message","topic":"ping","timeoutMillis":0}`,
		`{"operation":"send-message","topic":"ping","timeoutMillis":5000,"messageId":"` + validMessageID + `"}`,
		`{"operation":"update-state","revision":1,"topic":""}`,
		`{"operation":"acknowledge","messageId":"` + validMessageID + `","payload":""}`,
		`{"operation":"status"}{}`,
	}
	for _, payload := range invalidPayloads {
		if err := registry.ValidateService(extension.ServiceOperation{Name: watch.Name, Payload: payload}); err == nil {
			t.Errorf("ValidateService accepted invalid payload: %s", payload)
		}
	}

	statusOp, _ := watch.Service(watch.Request{Operation: watch.Status})
	updateOp, _ := watch.Service(watch.Request{Operation: watch.UpdateState, Revision: 7, Entries: map[string]string{"a": "b"}})
	sendOp, _ := watch.Service(watch.Request{Operation: watch.SendMessage, Topic: "ping", Payload: "hi", TimeoutMillis: 1000})
	nextOp, _ := watch.Service(watch.Request{Operation: watch.NextMessage})
	ackOp, _ := watch.Service(watch.Request{Operation: watch.Acknowledge, MessageID: validMessageID})

	oversizedReply := strings.Repeat("r", watch.MaxReplyBytes+1)
	invalidResults := []struct {
		name string
		op   extension.ServiceOperation
		raw  string
	}{
		{"status-unknown-field", *statusOp, `{"paired":false,"extra":1}`},
		{"status-forbidden-field-zero", *statusOp, `{"paired":false,"delivered":false}`},
		{"status-reachable-not-paired", *statusOp, `{"paired":false,"companionInstalled":true,"reachable":true}`},
		{"status-reachable-not-installed", *statusOp, `{"paired":true,"companionInstalled":false,"reachable":true}`},
		{"status-negative-revision", *statusOp, `{"stateRevision":-1}`},
		{"status-too-many-pending", *statusOp, `{"pendingMessages":33}`},
		{"update-stale-revision", *updateOp, `{"acceptedRevision":6,"delivered":true}`},
		{"update-zero-revision", *updateOp, `{"acceptedRevision":0,"delivered":false}`},
		{"update-cross-op-field", *updateOp, `{"acceptedRevision":7,"delivered":false,"paired":false}`},
		{"send-missing-id", *sendOp, `{}`},
		{"send-bad-id", *sendOp, `{"messageId":"bad-id"}`},
		{"send-oversized-reply", *sendOp, `{"messageId":"` + validMessageID + `","replyPayload":"` + oversizedReply + `"}`},
		{"send-nul-reply", *sendOp, `{"messageId":"` + validMessageID + `","replyPayload":"ok\u0000bad"}`},
		{"send-cross-op-field", *sendOp, `{"messageId":"` + validMessageID + `","delivered":true}`},
		{"next-has-message-missing-body", *nextOp, `{"hasMessage":true}`},
		{"next-false-with-null-body", *nextOp, `{"hasMessage":false,"message":null}`},
		{"next-false-with-body", *nextOp, `{"hasMessage":false,"message":{"id":"` + validMessageID + `","topic":"a","payload":"","receivedAtMillis":10}}`},
		{"next-bad-id", *nextOp, `{"hasMessage":true,"message":{"id":"wmsg-123","topic":"a","payload":"","receivedAtMillis":10}}`},
		{"next-bad-topic-control", *nextOp, `{"hasMessage":true,"message":{"id":"` + validMessageID + `","topic":"a\nb","payload":"","receivedAtMillis":10}}`},
		{"next-zero-timestamp", *nextOp, `{"hasMessage":true,"message":{"id":"` + validMessageID + `","topic":"a","payload":"","receivedAtMillis":0}}`},
		{"next-oversized-payload", *nextOp, `{"hasMessage":true,"message":{"id":"` + validMessageID + `","topic":"a","payload":"` + oversizedReply + `","receivedAtMillis":10}}`},
		{"ack-mismatched-id", *ackOp, `{"messageId":"` + validMessageID2 + `","pendingMessages":0}`},
		{"ack-pending-overflow", *ackOp, `{"messageId":"` + validMessageID + `","pendingMessages":33}`},
		{"ack-cross-op-field", *ackOp, `{"messageId":"` + validMessageID + `","pendingMessages":0,"hasMessage":false}`},
	}

	for _, tc := range invalidResults {
		t.Run(tc.name, func(t *testing.T) {
			if err := registry.AcceptService(tc.op, tc.raw); err == nil {
				t.Fatalf("AcceptService unexpectedly accepted %s", tc.raw)
			}
		})
	}
}

func TestNativeUIEndToEndWatchServiceAdmission(t *testing.T) {
	var settled []watch.Result
	route := nativeui.Route{
		Path: "/watch",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Watch Companion",
				Text:  "Status",
				Actions: []nativeui.Action{
					{ID: "status", Label: "Check status"},
					{ID: "sync", Label: "Sync state"},
					{ID: "send", Label: "Send ping"},
					{ID: "next", Label: "Read inbox"},
					{ID: "ack", Label: "Acknowledge"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"status": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := watch.Service(watch.Request{Operation: watch.Status})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "watch", Extension: op}}, nil
			},
			"sync": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := watch.Service(watch.Request{Operation: watch.UpdateState, Revision: 3, Entries: map[string]string{"mode": "active"}})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "watch", Extension: op, Commit: true}}, nil
			},
			"send": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := watch.Service(watch.Request{Operation: watch.SendMessage, Topic: "ping", Payload: "hello"})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "watch", Extension: op}}, nil
			},
			"next": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := watch.Service(watch.Request{Operation: watch.NextMessage})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "watch", Extension: op}}, nil
			},
			"ack": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := watch.Service(watch.Request{Operation: watch.Acknowledge, MessageID: validMessageID})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "watch", Extension: op, Commit: true}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"watch": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
				if res.Status == nativeui.EffectCompleted {
					decoded, err := watch.DecodeResult(res.Extension)
					if err != nil {
						return nativeui.Result{}, err
					}
					settled = append(settled, decoded)
				}
				return nativeui.Result{Announcement: string(res.Status)}, nil
			},
		},
	}

	// Unregistered app must refuse issuing watch operations.
	unregistered, err := nativeui.New("/watch", route)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unregistered.Dispatch(context.Background(), "/watch", "status", nil); err == nil {
		t.Fatal("unregistered watch service operation was issued")
	}

	app, err := nativeui.NewWithExtensions("/watch", []extension.Definition{watch.Definition()}, route)
	if err != nil {
		t.Fatal(err)
	}
	session := nativeuitest.Open(t, app, "/watch", "android", watch.Name)

	// 1. Status with bad result rejected by AcceptService, valid result accepted.
	issued := session.Action("status", nil)
	if issued.Error != nil || issued.ServiceID == "" {
		t.Fatalf("status action failed: %+v", issued)
	}
	if bad := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"paired":false,"reachable":true}`,
	}); bad.Error == nil || bad.Error.Code != "validation" {
		t.Fatalf("expected validation error for inconsistent reachability, got %+v", bad)
	}
	done := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"paired":true,"companionInstalled":true,"reachable":true,"stateRevision":2,"pendingMessages":1}`,
	})
	if done.Error != nil || done.Response.Announcement != "completed" {
		t.Fatalf("status settlement failed: %+v", done)
	}

	// 2. UpdateState with stale acceptedRevision rejected; matching revision accepted.
	issued = session.Action("sync", nil)
	if bad := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"acceptedRevision":2,"delivered":true}`,
	}); bad.Error == nil || bad.Error.Code != "validation" {
		t.Fatalf("expected validation error for stale acceptedRevision, got %+v", bad)
	}
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"acceptedRevision":3,"delivered":false}`,
	})
	if done.Error != nil || done.Response.Announcement != "completed" {
		t.Fatalf("sync settlement failed: %+v", done)
	}

	// 3. SendMessage failed outcome (unreachable) settles cleanly with no Extension JSON.
	issued = session.Action("send", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:  nativeui.EffectFailed,
		Message: "Watch companion is not reachable.",
	})
	if done.Error != nil || done.Response.Announcement != "failed" {
		t.Fatalf("failed send settlement failed: %+v", done)
	}

	// 4. NextMessage + Acknowledge flow.
	issued = session.Action("next", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"hasMessage":true,"message":{"id":"` + validMessageID + `","topic":"lap","payload":"1","receivedAtMillis":1733875200000}}`,
	})
	if done.Error != nil || done.Response.Announcement != "completed" {
		t.Fatalf("next-message settlement failed: %+v", done)
	}

	issued = session.Action("ack", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"messageId":"` + validMessageID + `","pendingMessages":0}`,
	})
	if done.Error != nil || done.Response.Announcement != "completed" {
		t.Fatalf("acknowledge settlement failed: %+v", done)
	}

	if len(settled) != 4 {
		t.Fatalf("expected 4 completed results, got %d", len(settled))
	}
}
