package nativeui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/authentication"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/passkeys"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func testPasskeyChallenge(seed string) string {
	raw := []byte(seed)
	for len(raw) < passkeys.MinChallengeBytes {
		raw = append(raw, raw...)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func testPasskeyCreateRequest(challenge string) *passkeys.Request {
	userID := base64.RawURLEncoding.EncodeToString([]byte("user-1"))
	return &passkeys.Request{
		Operation:   passkeys.Create,
		RequestJSON: `{"challenge":"` + challenge + `","rp":{"id":"example.com","name":"Example"},"user":{"id":"` + userID + `","name":"alice@example.com"}}`,
	}
}

func testPasskeySignInRequest(challenge string) *passkeys.Request {
	return &passkeys.Request{
		Operation:   passkeys.SignIn,
		RequestJSON: `{"challenge":"` + challenge + `","rpId":"example.com"}`,
	}
}

func TestPasskeyServiceValidationAndOutcomes(t *testing.T) {
	challenge := testPasskeyChallenge("validation-challenge")
	create := ServiceRequest{ID: "passkey", Passkey: testPasskeyCreateRequest(challenge)}
	signIn := ServiceRequest{ID: "passkey", Passkey: testPasskeySignInRequest(challenge)}

	for _, request := range []ServiceRequest{create, signIn} {
		if err := request.Validate(); err != nil || request.capability() != CapabilityPasskeys {
			t.Fatalf("valid %s request failed: %v", request.Passkey.Operation, err)
		}
	}

	committing := create
	committing.Commit = true
	if committing.Validate() == nil {
		t.Fatal("accepted committing passkey service request")
	}

	competing := create
	competing.Clipboard = &sharing.Clipboard{Text: "copy"}
	if competing.Validate() == nil {
		t.Fatal("accepted competing device service")
	}

	validResponse := &passkeys.Result{ResponseJSON: `{"id":"cred-1","type":"public-key","response":{"clientDataJSON":"e30"}}`}
	if err := signIn.accept(ServiceResult{Status: EffectCompleted, Passkey: validResponse}); err != nil {
		t.Fatalf("rejected valid completed passkey outcome: %v", err)
	}
	for _, status := range []EffectStatus{EffectCancelled, EffectFailed, EffectUnsupported, EffectDenied} {
		if err := signIn.accept(ServiceResult{Status: status}); err != nil {
			t.Fatalf("rejected clean %s outcome: %v", status, err)
		}
		if signIn.accept(ServiceResult{Status: status, Passkey: validResponse}) == nil {
			t.Fatalf("accepted responseJSON on %s outcome", status)
		}
	}

	for _, invalid := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, Passkey: &passkeys.Result{ResponseJSON: ""}},
		{Status: EffectCompleted, Passkey: &passkeys.Result{ResponseJSON: "{}"}},
		{Status: EffectCompleted, Passkey: &passkeys.Result{ResponseJSON: "not-json"}},
		{Status: EffectCompleted, Passkey: validResponse, Permission: "granted"},
		{Status: EffectCompleted, Passkey: validResponse, Identifier: "reminder-1"},
		{Status: EffectCompleted, Passkey: validResponse, File: &files.Document{Name: "a.txt", MediaType: "text/plain", Data: []byte("x")}},
		{Status: EffectCompleted, Passkey: validResponse, DurationMillis: 100},
		{Status: EffectCompleted, Passkey: validResponse, Transcript: "spoken"},
		{Status: EffectCompleted, Passkey: validResponse, Extension: `{"ok":true}`},
		{Status: EffectCompleted, Passkey: validResponse, Authentication: &authentication.Result{AuthorizationCode: "c", State: "s"}},
	} {
		if signIn.accept(invalid) == nil {
			t.Errorf("accepted invalid passkey outcome: %+v", invalid)
		}
	}

	unrelated := ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Text: "hello"}}
	if unrelated.accept(ServiceResult{Status: EffectCompleted, Passkey: validResponse}) == nil {
		t.Fatal("accepted passkey result for unrelated service")
	}
}

func TestPasskeyDiscoveryAndOperationAdmission(t *testing.T) {
	ctx := context.Background()
	challenge := testPasskeyChallenge("admission-challenge")
	cases := []struct {
		name, renderer string
		support        Support
		operations     []string
		request        *passkeys.Request
		admitted       bool
	}{
		{"android create", "android", SupportAvailable, []string{"create", "sign-in"}, testPasskeyCreateRequest(challenge), true},
		{"android sign-in", "android", SupportAvailable, []string{"create", "sign-in"}, testPasskeySignInRequest(challenge), true},
		{"android create only refuses sign-in", "android", SupportAvailable, []string{"create"}, testPasskeySignInRequest(challenge), false},
		{"android sign-in only refuses create", "android", SupportAvailable, []string{"sign-in"}, testPasskeyCreateRequest(challenge), false},
		{"android without operations", "android", SupportAvailable, nil, testPasskeySignInRequest(challenge), false},
		{"android fallback refused", "android", SupportFallback, []string{"create", "sign-in"}, testPasskeySignInRequest(challenge), false},
		{"android unavailable", "android", SupportUnavailable, nil, testPasskeySignInRequest(challenge), false},
		{"uikit unsupported", "uikit", SupportAvailable, []string{"create", "sign-in"}, testPasskeySignInRequest(challenge), false},
		{"webview unsupported", "webview", SupportAvailable, []string{"create", "sign-in"}, testPasskeySignInRequest(challenge), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var continuations int
			app, err := New("/signin", Route{
				Path: "/signin",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Sign in",
						Actions: []Action{{ID: "passkey", Label: "Use passkey"}},
						Form:    &Form{Fields: []Field{{Key: "email", Label: "Email", Kind: "text", Value: "alice@example.com"}}},
					}, nil
				},
				Actions: map[string]Handle{"passkey": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "passkey", Passkey: tc.request}}, nil
				}},
				Services: map[string]ServiceRespond{"passkey": func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
					continuations++
					if req.Service == nil || req.Service.Passkey == nil || req.Service.Passkey.Operation != tc.request.Operation {
						t.Errorf("continuation received wrong request: %+v", req.Service)
					}
					if outcome.Status == EffectCompleted && (outcome.Passkey == nil || outcome.Passkey.ResponseJSON == "") {
						t.Errorf("completed outcome missing responseJSON: %+v", outcome)
					}
					return Result{Announcement: "Passkey " + string(outcome.Status)}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{
				Minimum: 1, Maximum: 1, Renderer: tc.renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable,
					CapabilityEditor:     SupportAvailable,
					CapabilityPasskeys:   tc.support,
				},
			}
			if len(tc.operations) != 0 {
				hello.Operations = map[Capability][]string{CapabilityPasskeys: tc.operations}
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/signin"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			action := Command{
				Kind: "action", Connection: connected.Connection, Instance: opened.Instance,
				Revision: 1, RequestID: "pk-1", Action: "passkey", Values: map[string]string{"email": "draft@example.com"},
			}
			actReply := serviceCommand(t, ctx, runtime, action)
			if actReply.Error != nil || actReply.ServiceID != "" || actReply.Response.Service != nil {
				t.Fatalf("action exposed unadmitted passkey request: %+v", actReply)
			}
			action.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, action)
			if !tc.admitted {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" || admitted.Response.Service != nil || continuations != 0 {
					t.Fatalf("unsupported passkey request was admitted: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil ||
				admitted.Response.Service.Passkey == nil || admitted.Response.Service.Passkey.RequestJSON != tc.request.RequestJSON {
				t.Fatalf("admitted passkey reply invalid: %+v", admitted)
			}
			if recovered := serviceCommand(t, ctx, runtime, action); recovered.ServiceID != admitted.ServiceID {
				t.Fatalf("active completion recovery changed service ID: %+v", recovered)
			}
			settle := Command{
				Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance,
				Revision: 2, RequestID: "pk-result", ServiceID: admitted.ServiceID,
				Values: map[string]string{"email": "newer@example.com"},
				ServiceResult: &ServiceResult{
					Status:  EffectCompleted,
					Passkey: &passkeys.Result{ResponseJSON: `{"id":"cred-1","type":"public-key","response":{"clientDataJSON":"e30"}}`},
				},
			}
			if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil || reply.Response.Announcement != "Passkey completed" {
				t.Fatalf("service-result failed: %+v", reply)
			}
			settle.Kind = "complete"
			if done := serviceCommand(t, ctx, runtime, settle); done.Error != nil || continuations != 1 || !done.Editor.Dirty || done.Editor.Values["email"] != "newer@example.com" {
				t.Fatalf("settlement failed: %+v, continuations=%d", done, continuations)
			}
		})
	}
}

func TestPasskeyRequiresExplicitNonCommittingActionAndRefusesContinuations(t *testing.T) {
	ctx := context.Background()
	challenge := testPasskeyChallenge("guard-challenge")
	req := &ServiceRequest{ID: "passkey", Passkey: testPasskeySignInRequest(challenge)}

	for _, tc := range []struct {
		name          string
		commit, clear bool
		want          string
	}{
		{name: "non-committing action"},
		{name: "commit action", commit: true, want: "nativeui: passkey requests require a non-committing action"},
		{name: "clear draft", clear: true, want: "nativeui: passkey requests cannot commit or clear editor state"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Auth",
						Text:    "Passkeys",
						Actions: []Action{{ID: "go", Label: "Sign in", Commit: tc.commit}},
					}, nil
				},
				Actions: map[string]Handle{"go": func(context.Context, Request) (Result, error) {
					return Result{Service: req, ClearDraft: tc.clear}, nil
				}},
				Services: map[string]ServiceRespond{"passkey": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				}},
			}
			app, err := New("/", route)
			if err != nil {
				t.Fatal(err)
			}
			response, err := app.Dispatch(ctx, "/", "go", nil)
			if tc.want == "" {
				if err != nil || response.Service == nil || response.Service.Passkey == nil {
					t.Fatalf("non-committing action failed: %+v, %v", response, err)
				}
			} else if err == nil || err.Error() != tc.want {
				t.Fatalf("Dispatch error = %v, want %q", err, tc.want)
			}
		})
	}

	t.Run("refuses service continuation", func(t *testing.T) {
		app, err := New("/", Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Auth", Text: "Chain", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
			},
			Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Text: "hi"}}}, nil
			}},
			Services: map[string]ServiceRespond{
				"clip": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Service: req}, nil
				},
				"passkey": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		runtime, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		hello := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
			Minimum: 1, Maximum: 1, Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityClipboard:  SupportAvailable,
				CapabilityPasskeys:   SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityClipboard: {sharing.ClipboardWrite},
				CapabilityPasskeys:  {string(passkeys.Create), string(passkeys.SignIn)},
			},
		}})
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
		start := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Revision: 1, RequestID: "start", Action: "start"}
		if reply := serviceCommand(t, ctx, runtime, start); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		start.Kind = "complete"
		clip := serviceCommand(t, ctx, runtime, start)
		if clip.ServiceID == "" {
			t.Fatalf("clipboard task was not admitted: %+v", clip)
		}
		chain := Command{
			Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance,
			Revision: 2, RequestID: "chain", ServiceID: clip.ServiceID,
			ServiceResult: &ServiceResult{Status: EffectCompleted},
		}
		chainReply := serviceCommand(t, ctx, runtime, chain)
		if chainReply.Error != nil || chainReply.Response == nil || chainReply.Response.Service != nil {
			t.Fatalf("service-result exposed chained passkey request: %+v", chainReply)
		}
		chain.Kind = "complete"
		refused := serviceCommand(t, ctx, runtime, chain)
		if refused.Error == nil || refused.Error.Code != "invalid_request" || refused.ServiceID != "" || refused.Response.Service != nil {
			t.Fatalf("chained passkey continuation was not refused with invalid_request: %+v", refused)
		}
	})
}

func TestPasskeySensitivePayloadsAreStrippedFromTracesErrorsAndReplays(t *testing.T) {
	ctx := context.Background()
	const requestSecret = "SensitiveChallengeCanary123456"
	const responseSecret = "SensitiveAttestationCanary987654"
	challenge := base64.RawURLEncoding.EncodeToString([]byte(requestSecret))
	req := testPasskeyCreateRequest(challenge)
	responseJSON := `{"id":"cred-canary","type":"public-key","response":{"attestationObject":"` + responseSecret + `"}}`

	var traces []TraceEvent
	var inspected []string
	var runtime *Runtime
	app, err := New("/passkey", Route{
		Path: "/passkey",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Passkeys", Text: "Create", Actions: []Action{{ID: "create", Label: "Create"}}}, nil
		},
		Actions: map[string]Handle{"create": func(context.Context, Request) (Result, error) {
			return Result{Service: &ServiceRequest{ID: "passkey", Passkey: req}}, nil
		}},
		Services: map[string]ServiceRespond{"passkey": func(context.Context, Request, ServiceResult) (Result, error) {
			return Result{Announcement: "Passkey created."}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err = NewRuntime(app, RuntimeOptions{Observer: func(event TraceEvent) {
		traces = append(traces, event)
		raw, _ := json.Marshal(runtime.Inspect())
		inspected = append(inspected, string(raw))
	}})
	if err != nil {
		t.Fatal(err)
	}
	hello := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityPasskeys:   SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityPasskeys: {string(passkeys.Create), string(passkeys.SignIn)},
		},
	}})
	opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/passkey"})

	actionCmd := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Revision: 1, RequestID: "act-1", Action: "create"}
	actRaw, _ := json.Marshal(serviceCommand(t, ctx, runtime, actionCmd))
	if strings.Contains(string(actRaw), challenge) {
		t.Fatalf("unadmitted action reply leaked challenge: %s", actRaw)
	}

	completeActionCmd := actionCmd
	completeActionCmd.Kind = "complete"
	admitted := serviceCommand(t, ctx, runtime, completeActionCmd)
	if admitted.Error != nil || admitted.ServiceID == "" {
		t.Fatalf("admission failed: %+v", admitted)
	}

	// Send an invalid result containing the response canary to confirm validation errors never echo it.
	badResult := Command{
		Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance,
		Revision: 2, RequestID: "bad-1", ServiceID: admitted.ServiceID,
		ServiceResult: &ServiceResult{
			Status:  EffectCancelled,
			Passkey: &passkeys.Result{ResponseJSON: responseJSON},
		},
	}
	badReply := serviceCommand(t, ctx, runtime, badResult)
	if badReply.Error == nil || badReply.Error.Code != "validation" {
		t.Fatalf("expected validation error, got %+v", badReply)
	}
	if strings.Contains(badReply.Error.Message, responseSecret) || strings.Contains(badReply.Error.Message, challenge) {
		t.Fatalf("error message leaked sensitive payload: %s", badReply.Error.Message)
	}

	// Settle with valid completed response.
	goodResult := Command{
		Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance,
		Revision: 2, RequestID: "ok-1", ServiceID: admitted.ServiceID,
		ServiceResult: &ServiceResult{
			Status:  EffectCompleted,
			Passkey: &passkeys.Result{ResponseJSON: responseJSON},
		},
	}
	settleReply := serviceCommand(t, ctx, runtime, goodResult)
	if settleReply.Error != nil {
		t.Fatalf("service-result failed: %+v", settleReply)
	}
	completeResult := goodResult
	completeResult.Kind = "complete"
	doneReply := serviceCommand(t, ctx, runtime, completeResult)
	if doneReply.Error != nil || doneReply.Response.Announcement != "Passkey created." {
		t.Fatalf("complete settlement failed: %+v", doneReply)
	}

	// Verify replays after settlement carry neither RequestJSON nor ResponseJSON.
	for name, replay := range map[string]Command{
		"action replay":          actionCmd,
		"complete action replay": completeActionCmd,
		"service-result replay":  goodResult,
		"complete result replay": completeResult,
	} {
		raw, _ := json.Marshal(serviceCommand(t, ctx, runtime, replay))
		text := string(raw)
		if strings.Contains(text, challenge) || strings.Contains(text, requestSecret) || strings.Contains(text, responseSecret) {
			t.Errorf("%s leaked sensitive passkey material: %s", name, text)
		}
	}

	// Verify session retained records hold neither RequestJSON nor ResponseJSON.
	runtime.mu.Lock()
	session := runtime.sessions[opened.Instance]
	runtime.mu.Unlock()
	session.mu.Lock()
	if session.service != nil {
		t.Errorf("session still holds active service after settlement")
	}
	for id, rec := range session.actions {
		if rec.response.Service != nil {
			t.Errorf("retained action record %q still holds service definition", id)
		}
		if strings.Contains(rec.action, responseSecret) || strings.Contains(rec.action, challenge) {
			t.Errorf("retained action record %q fingerprint holds raw secret", id)
		}
	}
	session.mu.Unlock()

	// Verify traces and Inspect snapshots never contain sensitive material.
	traceBytes, _ := json.Marshal(traces)
	for name, dump := range map[string]string{
		"traces":  string(traceBytes),
		"inspect": strings.Join(inspected, "\n"),
	} {
		for _, secret := range []string{challenge, requestSecret, responseSecret, "cred-canary"} {
			if strings.Contains(dump, secret) {
				t.Errorf("%s leaked %q", name, secret)
			}
		}
	}
}
