package watch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/watch"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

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
	if def.Manifest.Name != watch.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.Android == nil || len(def.Manifest.Android.Permissions) != 0 {
		t.Fatalf("unexpected manifest: %+v", def.Manifest)
	}
}

func TestValidOperationsAndResults(t *testing.T) {
	registry, err := extension.New(watch.Definition())
	mustErr(t, err)
	for _, tc := range []struct {
		name      string
		req       watch.Request
		rawResult string
		check     func(*testing.T, watch.Result)
	}{
		{"status", watch.Request{Operation: watch.Status}, `{"paired":true,"companionInstalled":true,"reachable":true,"stateRevision":4,"pendingMessages":2}`, func(t *testing.T, r watch.Result) {
			mustErrIf(t, !r.Paired || !r.CompanionInstalled || !r.Reachable || r.StateRevision != 4 || r.PendingMessages != 2, "unexpected status: %+v", r)
		}},
		{"update-state-delivered", watch.Request{Operation: watch.UpdateState, Revision: 5, Entries: map[string]string{"workout": "running", "zone": "3"}}, `{"acceptedRevision":5,"delivered":true}`, func(t *testing.T, r watch.Result) {
			mustErrIf(t, r.AcceptedRevision != 5 || !r.Delivered, "unexpected update-state: %+v", r)
		}},
		{"update-state-queued-empty", watch.Request{Operation: watch.UpdateState, Revision: 6}, `{"acceptedRevision":6,"delivered":false}`, func(t *testing.T, r watch.Result) {
			mustErrIf(t, r.AcceptedRevision != 6 || r.Delivered, "unexpected queued update-state: %+v", r)
		}},
		{"send-message-default-timeout", watch.Request{Operation: watch.SendMessage, Topic: "workout.pause", Payload: `{"reason":"user"}`}, `{"messageId":"` + validMessageID + `","replyPayload":"{\"ok\":true}"}`, func(t *testing.T, r watch.Result) {
			mustErrIf(t, r.MessageID != validMessageID || r.ReplyPayload != `{"ok":true}`, "unexpected send-message: %+v", r)
		}},
		{"send-message-empty-reply", watch.Request{Operation: watch.SendMessage, Topic: "ping", TimeoutMillis: 2500}, `{"messageId":"` + validMessageID2 + `"}`, func(t *testing.T, r watch.Result) {
			mustErrIf(t, r.MessageID != validMessageID2 || r.ReplyPayload != "", "unexpected send-message empty reply: %+v", r)
		}},
		{"next-message-empty", watch.Request{Operation: watch.NextMessage}, `{"hasMessage":false}`, func(t *testing.T, r watch.Result) {
			mustErrIf(t, r.HasMessage || r.Message != nil, "unexpected empty next-message: %+v", r)
		}},
		{"next-message-present", watch.Request{Operation: watch.NextMessage}, `{"hasMessage":true,"message":{"id":"` + validMessageID + `","topic":"workout.lap","payload":"{\"lap\":2}","receivedAtMillis":1733875200000}}`, func(t *testing.T, r watch.Result) {
			mustErrIf(t, !r.HasMessage || r.Message == nil || r.Message.ID != validMessageID || r.Message.Topic != "workout.lap" || r.Message.ReceivedAtMillis != 1733875200000,
				"unexpected next-message: %+v", r)
		}},
		{"acknowledge", watch.Request{Operation: watch.Acknowledge, MessageID: validMessageID}, `{"messageId":"` + validMessageID + `","pendingMessages":1}`, func(t *testing.T, r watch.Result) {
			mustErrIf(t, r.MessageID != validMessageID || r.PendingMessages != 1, "unexpected acknowledge: %+v", r)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op, err := watch.Service(tc.req)
			if err != nil {
				t.Fatalf("Service(%+v): %v", tc.req, err)
			}
			if tc.req.Operation == watch.SendMessage && tc.req.TimeoutMillis == 0 && !strings.Contains(op.Payload, `"timeoutMillis":5000`) {
				t.Fatalf("expected default timeoutMillis 5000 in %s", op.Payload)
			}
			mustErrf(t, registry.ValidateService(*op), "ValidateService")
			mustErrf(t, registry.AcceptService(*op, tc.rawResult), "AcceptService")
			res, err := watch.DecodeResult(tc.rawResult)
			mustErrIf(t, err != nil || tc.req.Accept(res) != nil, "DecodeResult/Accept: %v", err)
			tc.check(t, res)
		})
	}
}

func TestRequestEnvelopeBoundary(t *testing.T) {
	state := watch.Request{Operation: watch.UpdateState, Revision: 9223372036854775807, Entries: map[string]string{"last": "<\n☃"}}
	for i := range 7 {
		state.Entries[fmt.Sprintf("key-%d", i)] = strings.Repeat("a", watch.MaxValueBytes)
	}
	for _, tc := range []struct {
		name    string
		request watch.Request
	}{
		{"state", state},
		{"send-default-timeout", watch.Request{Operation: watch.SendMessage, Topic: `a"<&`, Payload: "<\n☃"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := tc.request
			wire := req
			if req.Operation == watch.SendMessage {
				wire.TimeoutMillis = watch.DefaultTimeoutMillis
			}
			encoded, err := json.Marshal(wire)
			mustErr(t, err)

			add := func(s string) {
				if req.Operation == watch.UpdateState {
					req.Entries["last"] += s
				} else {
					req.Payload += s
				}
			}
			add(strings.Repeat("a", extension.MaxPayload-len(encoded)))
			mustErrf(t, req.Validate(), "Validate at limit")

			op, err := watch.Service(req)
			if err != nil || len(op.Payload) != extension.MaxPayload || watch.Definition().ValidateService(*op) != nil {
				t.Fatalf("at limit: err=%v len=%d", err, len(op.Payload))
			}
			add("a")
			mustErrLogIf(t, req.Validate() == nil,
				"Validate accepted one byte over limit")

			if _, err := watch.Service(req); err == nil {
				t.Error("Service accepted one byte over limit")
			}
		})
	}
}

func TestMessageResultsKeepFullPayloadLimit(t *testing.T) {
	registry, err := extension.New(watch.Definition())
	mustErr(t, err)
	for _, tc := range []struct {
		name    string
		request watch.Request
		result  watch.Result
	}{
		{"reply", watch.Request{Operation: watch.SendMessage, Topic: "ping"}, watch.Result{MessageID: validMessageID, ReplyPayload: strings.Repeat("<", watch.MaxReplyBytes)}},
		{"inbox", watch.Request{Operation: watch.NextMessage}, watch.Result{HasMessage: true, Message: &watch.Message{ID: validMessageID, Topic: "ping", Payload: strings.Repeat("<", watch.MaxInboxPayloadBytes), ReceivedAtMillis: 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op, err := watch.Service(tc.request)
			mustErr(t, err)
			encoded, err := json.Marshal(tc.result)
			mustErrIf(t, err != nil || len(encoded) <= extension.MaxPayload, "fixture encode err=%v len=%d", err, len(encoded))
			mustErrf(t, registry.AcceptService(*op, string(encoded)), "full-size payload should fit result envelope")
		})
	}
}

func TestRequestValidationAndBounds(t *testing.T) {
	makeEntries := func(n int, val string) map[string]string {
		m := make(map[string]string, n)
		for i := range n {
			m[fmt.Sprintf("k%02d", i)] = val
		}
		return m
	}
	for _, tc := range []struct {
		name string
		req  watch.Request
	}{
		{"unknown-operation", watch.Request{Operation: "pair"}},
		{"status-with-revision", watch.Request{Operation: watch.Status, Revision: 1}},
		{"status-with-entries", watch.Request{Operation: watch.Status, Entries: map[string]string{}}},
		{"status-with-topic", watch.Request{Operation: watch.Status, Topic: "a"}},
		{"status-with-message-id", watch.Request{Operation: watch.Status, MessageID: validMessageID}},
		{"update-state-zero-revision", watch.Request{Operation: watch.UpdateState}},
		{"update-state-negative-revision", watch.Request{Operation: watch.UpdateState, Revision: -2}},
		{"update-state-with-topic", watch.Request{Operation: watch.UpdateState, Revision: 1, Topic: "a"}},
		{"update-state-too-many-entries", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: makeEntries(watch.MaxStateEntries+1, "v")}},
		{"update-state-empty-key", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{"": "v"}}},
		{"update-state-long-key", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{strings.Repeat("k", watch.MaxKeyBytes+1): "v"}}},
		{"update-state-control-key", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{"bad\nkey": "v"}}},
		{"update-state-long-value", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{"k": strings.Repeat("v", watch.MaxValueBytes+1)}}},
		{"update-state-nul-value", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{"k": "a\x00b"}}},
		{"update-state-invalid-utf8-key", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: map[string]string{string([]byte{0xff}): "v"}}},
		{"update-state-oversized-json", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: makeEntries(20, strings.Repeat("a", 900))}},
		{"update-state-oversized-envelope", watch.Request{Operation: watch.UpdateState, Revision: 1, Entries: makeEntries(10, strings.Repeat("b", 900))}},
		{"send-message-empty-topic", watch.Request{Operation: watch.SendMessage}},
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.req.Validate() == nil {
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
	mustErr(t, err)
	for _, payload := range []string{
		``, `[]`, `null`, `{"operation":"status","unknown":true}`, `{"operation":"status","revision":0}`,
		`{"operation":"status","entries":{}}`, `{"operation":"next-message","timeoutMillis":0}`,
		`{"operation":"send-message","topic":"ping","timeoutMillis":0}`,
		`{"operation":"send-message","topic":"ping","timeoutMillis":5000,"messageId":"` + validMessageID + `"}`,
		`{"operation":"update-state","revision":1,"topic":""}`,
		`{"operation":"acknowledge","messageId":"` + validMessageID + `","payload":""}`, `{"operation":"status"}{}`,
	} {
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
	for _, tc := range []struct {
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := registry.AcceptService(tc.op, tc.raw); err == nil {
				t.Fatalf("AcceptService unexpectedly accepted %s", tc.raw)
			}
		})
	}
}

func TestNativeUIEndToEndWatchServiceAdmission(t *testing.T) {
	var settled []watch.Result
	handleReq := func(req watch.Request, commit bool) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			op, err := watch.Service(req)
			if err != nil {
				return nativeui.Result{}, err
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "watch", Extension: op, Commit: commit}}, nil
		}
	}
	route := nativeui.Route{
		Path: "/watch",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Watch Companion", Text: "Status", Actions: []nativeui.Action{
				{ID: "status", Label: "Check status"}, {ID: "sync", Label: "Sync state"},
				{ID: "send", Label: "Send ping"}, {ID: "next", Label: "Read inbox"}, {ID: "ack", Label: "Acknowledge"},
			}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"status": handleReq(watch.Request{Operation: watch.Status}, false),
			"sync":   handleReq(watch.Request{Operation: watch.UpdateState, Revision: 3, Entries: map[string]string{"mode": "active"}}, true),
			"send":   handleReq(watch.Request{Operation: watch.SendMessage, Topic: "ping", Payload: "hello"}, false),
			"next":   handleReq(watch.Request{Operation: watch.NextMessage}, false),
			"ack":    handleReq(watch.Request{Operation: watch.Acknowledge, MessageID: validMessageID}, true),
		},
		Services: map[string]nativeui.ServiceRespond{"watch": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
			if res.Status == nativeui.EffectCompleted {
				decoded, err := watch.DecodeResult(res.Extension)
				if err != nil {
					return nativeui.Result{}, err
				}
				settled = append(settled, decoded)
			}
			return nativeui.Result{Announcement: string(res.Status)}, nil
		}},
	}
	unregistered, err := nativeui.New("/watch", route)
	mustErr(t, err)
	if _, err := unregistered.Dispatch(context.Background(), "/watch", "status", nil); err == nil {
		t.Fatal("unregistered watch service operation was issued")
	}
	app, err := nativeui.NewWithExtensions("/watch", []extension.Definition{watch.Definition()}, route)
	mustErr(t, err)
	session := nativeuitest.Open(t, app, "/watch", "android", watch.Name)
	issued := session.Action("status", nil)
	mustErrIf(t, issued.Error != nil || issued.ServiceID == "", "status action failed: %+v", issued)
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"paired":false,"reachable":true}`}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("expected validation error for inconsistent reachability, got %+v", r)
	}
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"paired":true,"companionInstalled":true,"reachable":true,"stateRevision":2,"pendingMessages":1}`}); r.Error != nil || r.Response.Announcement != "completed" {
		t.Fatalf("status settlement failed: %+v", r)
	}
	issued = session.Action("sync", nil)
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"acceptedRevision":2,"delivered":true}`}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("expected validation error for stale acceptedRevision, got %+v", r)
	}
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"acceptedRevision":3,"delivered":false}`}); r.Error != nil || r.Response.Announcement != "completed" {
		t.Fatalf("sync settlement failed: %+v", r)
	}
	if r := session.ServiceResult(session.Action("send", nil), nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Watch companion is not reachable."}); r.Error != nil || r.Response.Announcement != "failed" {
		t.Fatalf("failed send settlement failed: %+v", r)
	}
	if r := session.ServiceResult(session.Action("next", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"hasMessage":true,"message":{"id":"` + validMessageID + `","topic":"lap","payload":"1","receivedAtMillis":1733875200000}}`}); r.Error != nil || r.Response.Announcement != "completed" {
		t.Fatalf("next-message settlement failed: %+v", r)
	}
	if r := session.ServiceResult(session.Action("ack", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"messageId":"` + validMessageID + `","pendingMessages":0}`}); r.Error != nil || r.Response.Announcement != "completed" {
		t.Fatalf("acknowledge settlement failed: %+v", r)
	}
	mustErrIf(t, len(settled) != 4, "expected 4 completed results, got %d", len(settled))
}

func TestWatchCompanionPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	compile := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes, "WatchCompanionPolicy.java", filepath.Join("testdata", "WatchCompanionPolicyTest.java"))
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile WatchCompanionPolicy and JVM tests: %v\n%s", err, output)
	}
	run := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.WatchCompanionPolicyTest")
	output, err := run.CombinedOutput()
	mustErrIf(t, err != nil, "run WatchCompanionPolicyTest: %v\n%s", err, output)
	t.Log(strings.TrimSpace(string(output)))
}

func TestAndroidWatchAdapterCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	pre := javacheck.RequireRenderer(t.Context(), t, 26)
	classes := pre.CompileExtras(t.Context(), t, nil, "WatchCompanionPolicy.java", "GofastrWatch.java")
	for _, className := range []string{"GofastrWatch", "WatchCompanionPolicy"} {
		classFile := filepath.Join(classes, "dev", "gofastr", "nativeui", className+".class")
		if _, err := os.Stat(classFile); err != nil {
			t.Fatalf("expected compiled class %s: %v", className, err)
		}
	}
	t.Logf("compiled GofastrWatch.java and WatchCompanionPolicy.java against android-%d", pre.API)
}

func TestAndroidWatchAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	dir := t.TempDir()
	fixture, err := os.ReadFile(filepath.Join("testdata", "android-stubs.txt"))
	mustErr(t, err)
	classes := filepath.Join(dir, "classes")
	sources := []string{"WatchCompanionPolicy.java", "GofastrWatch.java", filepath.Join("testdata", "WatchAdapterTest.java")}
	for _, stub := range strings.Split(string(fixture), "--- ")[1:] {
		name, source, _ := strings.Cut(stub, "\n")
		path := filepath.Join(dir, strings.TrimSpace(name))
		mustErr(t, os.MkdirAll(filepath.Dir(path), 0o700))
		mustErr(t, os.WriteFile(path, []byte(source), 0o600))
		sources = append(sources, path)
	}
	extensions, err := renderandroid.Sources.ReadFile("Extensions.java")
	mustErr(t, err)
	path := filepath.Join(dir, "Extensions.java")
	mustErr(t, os.WriteFile(path, extensions, 0o600))
	sources = append(sources, path)
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, sources...)
	if out, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile watch adapter fixture: %v\n%s", err, out)
	}
	for _, scenario := range []string{"stale-send", "owner-loss", "non-watch-association"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			if out, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.WatchAdapterTest", scenario)...).CombinedOutput(); err != nil {
				t.Fatalf("run watch adapter fixture: %v\n%s", err, out)
			}
		})
	}
}

func TestIOSWatchManifestAndAssets(t *testing.T) {
	t.Parallel()
	def := watch.Definition()
	ios := def.Manifest.IOS
	wantSources := []string{"GofastrWatch.swift", "WatchCompanionPolicy.swift"}
	mustErrIf(t, ios.Factory != "GofastrWatch" || !slices.Equal(ios.Sources, wantSources), "unexpected iOS watch manifest: %+v", ios)
	for _, name := range wantSources {
		embedded, err := def.Assets.ReadFile(name)
		mustErrf(t, err, "read embedded %s", name)
		disk, err := os.ReadFile(name)
		mustErrIf(t, err != nil || !bytes.Equal(embedded, disk), "embedded %s differs from disk: %v", name, err)
	}
}

func TestIOSWatchPolicyAndWireContract(t *testing.T) {
	t.Parallel()
	swiftc, err := exec.LookPath("swiftc")
	if err != nil || (runtime.GOOS != "darwin" && runtime.GOOS != "linux") {
		t.Skip("Swift policy checks require a macOS or Linux Swift toolchain")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "watch-policy")
	compile := exec.Command(swiftc, "WatchCompanionPolicy.swift", filepath.Join("testdata", "main.swift"), "-o", binary)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile Swift watch policy: %v\n%s", err, output)
	}
	slashHeavyEntries := map[string]string{
		"p0": strings.Repeat("/", 987),
		"p1": strings.Repeat("/", 987),
		"p2": strings.Repeat("/", 987),
		"p3": strings.Repeat("/", 987),
		"p4": strings.Repeat("/", 987),
		"p5": strings.Repeat("/", 987),
		"p6": strings.Repeat("/", 987),
		"p7": strings.Repeat("/", 991),
	}
	requests := []watch.Request{
		{Operation: watch.Status},
		{Operation: watch.UpdateState, Revision: 5, Entries: map[string]string{"workout": "running", "note": "<\n☃"}},
		{Operation: watch.UpdateState, Revision: 6, Entries: slashHeavyEntries},
		{Operation: watch.UpdateState, Revision: 9223372036854775807},
		{Operation: watch.SendMessage, Topic: "workout.pause", Payload: `{"reason":"user"}`},
		{Operation: watch.SendMessage, Topic: "ping", Payload: "", TimeoutMillis: 2500},
		{Operation: watch.NextMessage},
		{Operation: watch.NextMessage},
		{Operation: watch.Acknowledge, MessageID: validMessageID},
	}
	cmdArgs := []string{dir}
	ops := make([]*watch.Request, len(requests))
	for i := range requests {
		req := requests[i]
		ops[i] = &req
		op, err := watch.Service(req)
		mustErrf(t, err, "watch.Service(%+v)", req)
		if i == 2 && len(op.Payload) != 8017 {
			t.Fatalf("slash-heavy Go update-state payload length = %d, want 8017", len(op.Payload))
		}
		cmdArgs = append(cmdArgs, op.Payload)
	}
	output, err := exec.Command(binary, cmdArgs...).CombinedOutput()
	mustErrIf(t, err != nil, "run Swift watch policy: %v\n%s", err, output)
	var replies []string
	if err := json.Unmarshal(bytes.TrimSpace(output), &replies); err != nil {
		t.Fatalf("decode Swift replies: %v\n%s", err, output)
	}
	mustErrIf(t, len(replies) != len(requests), "got %d Swift replies, want %d", len(replies), len(requests))
	def := watch.Definition()
	for i, req := range requests {
		op, err := watch.Service(req)
		mustErr(t, err)
		if err := def.AcceptService(*op, replies[i]); err != nil {
			t.Fatalf("case %d (%s): AcceptService rejected Swift reply %s: %v", i, req.Operation, replies[i], err)
		}
		res, err := watch.DecodeResult(replies[i])
		if err != nil {
			t.Fatalf("case %d (%s): DecodeResult(%s): %v", i, req.Operation, replies[i], err)
		}
		if err := req.Accept(res); err != nil {
			t.Fatalf("case %d (%s): Request.Accept: %v", i, req.Operation, err)
		}
		switch i {
		case 0:
			if !res.Paired || !res.CompanionInstalled || !res.Reachable || res.StateRevision != 0 || res.PendingMessages != 0 {
				t.Fatalf("unexpected status result: %+v", res)
			}
		case 1:
			if res.AcceptedRevision != 5 || !res.Delivered {
				t.Fatalf("unexpected reachable update-state result: %+v", res)
			}
		case 2:
			if res.AcceptedRevision != 6 || !res.Delivered {
				t.Fatalf("unexpected slash-heavy update-state result: %+v", res)
			}
		case 3:
			if res.AcceptedRevision != 9223372036854775807 || res.Delivered {
				t.Fatalf("unexpected unreachable Int64.max update-state result: %+v", res)
			}
		case 4:
			if !watch.ValidMessageID(res.MessageID) || res.ReplyPayload != `{"ok":true}` {
				t.Fatalf("unexpected send-message with reply: %+v", res)
			}
		case 5:
			if !watch.ValidMessageID(res.MessageID) || res.ReplyPayload != "" || strings.Contains(replies[i], "replyPayload") {
				t.Fatalf("unexpected send-message empty reply: %s", replies[i])
			}
		case 6:
			if res.HasMessage || res.Message != nil || strings.Contains(replies[i], `"message"`) {
				t.Fatalf("unexpected empty next-message: %s", replies[i])
			}
		case 7:
			if !res.HasMessage || res.Message == nil || !watch.ValidMessageID(res.Message.ID) || res.Message.Topic != "workout.lap" || res.Message.Payload != `{"lap":2}` {
				t.Fatalf("unexpected populated next-message: %+v", res)
			}
		case 8:
			if res.MessageID != validMessageID || res.PendingMessages != 1 {
				t.Fatalf("unexpected acknowledge result: %+v", res)
			}
		}
	}
}

func TestIOSWatchCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("iOS SDK compilation requires Xcode on macOS")
	}
	if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	def := watch.Definition()
	catalog := filepath.Join(dir, "WatchCatalog.swift")
	mustErr(t, os.WriteFile(catalog, []byte("func installWatch() {\n"+
		"    MobileServiceExtensions.install(["+def.Manifest.IOS.Factory+".self])\n"+
		"    GofastrWatch.activate()\n"+
		"    _ = GofastrWatch.deliverInboundMessage(topic: \"ping\", payload: \"\")\n"+
		"    GofastrWatch.teardown()\n"+
		"}\n"), 0o600))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile WatchConnectivity adapter with UIKit host")
	extras := append([]string{catalog}, def.Manifest.IOS.Sources...)
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, extras...); err != nil {
		t.Fatalf("compile WatchConnectivity adapter with UIKit host: %v", err)
	}
}
