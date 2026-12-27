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
	return &passkeys.Request{Operation: passkeys.SignIn, RequestJSON: `{"challenge":"` + challenge + `","rpId":"example.com"}`}
}

func passkeyHello(renderer string, support Support, ops []string, extra ...Capability) *Hello {
	caps := map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityPasskeys: support}
	for _, c := range extra {
		caps[c] = SupportAvailable
	}
	h := &Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps}
	if len(ops) > 0 {
		h.Operations = map[Capability][]string{CapabilityPasskeys: ops}
	}
	return h
}

func TestPasskeyServiceValidationAndOutcomes(t *testing.T) {
	challenge := testPasskeyChallenge("validation-challenge")
	create := ServiceRequest{ID: "passkey", Passkey: testPasskeyCreateRequest(challenge)}
	signIn := ServiceRequest{ID: "passkey", Passkey: testPasskeySignInRequest(challenge)}
	for _, req := range []ServiceRequest{create, signIn} {
		if err := req.Validate(); err != nil || req.capability() != CapabilityPasskeys {
			t.Fatalf("valid %s request failed: %v", req.Passkey.Operation, err)
		}
	}
	committing := create
	committing.Commit = true
	competing := create
	competing.Clipboard = &sharing.Clipboard{Text: "copy"}
	if committing.Validate() == nil || competing.Validate() == nil {
		t.Fatal("accepted committing or competing passkey service request")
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
	if (ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Text: "hello"}}).accept(ServiceResult{Status: EffectCompleted, Passkey: validResponse}) == nil {
		t.Fatal("accepted passkey result for unrelated service")
	}

	for _, invalid := range []struct {
		name string
		req  *passkeys.Request
	}{
		{"short challenge", &passkeys.Request{Operation: passkeys.SignIn, RequestJSON: `{"challenge":"c2hvcnQ","rpId":"example.com"}`}},
		{"localhost rpId", &passkeys.Request{Operation: passkeys.SignIn, RequestJSON: `{"challenge":"` + challenge + `","rpId":"localhost"}`}},
		{"create bad rp.id", &passkeys.Request{Operation: passkeys.Create, RequestJSON: `{"challenge":"` + challenge + `","rp":{"id":"localhost"},"user":{"id":"dTE","name":"alice"}}`}},
	} {
		t.Run("validate "+invalid.name, func(t *testing.T) {
			if (ServiceRequest{ID: "passkey", Passkey: invalid.req}).Validate() == nil {
				t.Fatalf("ServiceRequest.Validate accepted invalid passkey request (%s)", invalid.name)
			}
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Auth", Text: "Sign in", Actions: []Action{{ID: "go", Label: "Go"}}}, nil
				},
				Actions: map[string]Handle{"go": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "passkey", Passkey: invalid.req}}, nil
				}},
				Services: map[string]ServiceRespond{"passkey": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Dispatch(context.Background(), "/", "go", nil); err == nil {
				t.Fatalf("app.Dispatch accepted invalid passkey request (%s)", invalid.name)
			}
		})
	}
}

func TestPasskeyDiscoveryAndOperationAdmission(t *testing.T) {
	ctx := context.Background()
	challenge := testPasskeyChallenge("admission-challenge")
	both := []string{"create", "sign-in"}
	createReq, signInReq := testPasskeyCreateRequest(challenge), testPasskeySignInRequest(challenge)
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
		request        *passkeys.Request
		admitted       bool
	}{
		{"android create", "android", SupportAvailable, both, createReq, true},
		{"android sign-in", "android", SupportAvailable, both, signInReq, true},
		{"android create only refuses sign-in", "android", SupportAvailable, []string{"create"}, signInReq, false},
		{"android sign-in only refuses create", "android", SupportAvailable, []string{"sign-in"}, createReq, false},
		{"android without operations", "android", SupportAvailable, nil, signInReq, false},
		{"android fallback refused", "android", SupportFallback, both, signInReq, false},
		{"android unavailable", "android", SupportUnavailable, nil, signInReq, false},
		{"uikit create", "uikit", SupportAvailable, both, createReq, true},
		{"uikit sign-in", "uikit", SupportAvailable, both, signInReq, true},
		{"uikit create only refuses sign-in", "uikit", SupportAvailable, []string{"create"}, signInReq, false},
		{"uikit sign-in only refuses create", "uikit", SupportAvailable, []string{"sign-in"}, createReq, false},
		{"uikit without operations", "uikit", SupportAvailable, nil, signInReq, false},
		{"uikit fallback refused", "uikit", SupportFallback, both, signInReq, false},
		{"uikit unavailable", "uikit", SupportUnavailable, nil, signInReq, false},
		{"webview unsupported", "webview", SupportAvailable, both, signInReq, false},
		{"appkit unsupported", "appkit", SupportAvailable, both, signInReq, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var continuations int
			rt, conn, inst := openClipApp(t, Route{
				Path: "/signin",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Sign in", Actions: []Action{{ID: "passkey", Label: "Use passkey"}}, Form: &Form{Fields: []Field{{Key: "email", Label: "Email", Kind: "text", Value: "alice@example.com"}}}}, nil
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
			}, RuntimeOptions{}, passkeyHello(tc.renderer, tc.support, tc.operations))

			action := Command{Kind: "action", Connection: conn, Instance: inst, Revision: 1, RequestID: "pk-1", Action: "passkey", Values: map[string]string{"email": "draft@example.com"}}
			if r := serviceCommand(t, ctx, rt, action); r.Error != nil || r.ServiceID != "" || r.Response.Service != nil {
				t.Fatalf("action exposed unadmitted passkey request: %+v", r)
			}
			action.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, action)
			if !tc.admitted {
				assertRefusedCode(t, admitted, "unsupported", "unsupported passkey")
				if continuations != 0 {
					t.Fatalf("unexpected continuations=%d", continuations)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil || admitted.Response.Service.Passkey == nil || admitted.Response.Service.Passkey.RequestJSON != tc.request.RequestJSON {
				t.Fatalf("admitted passkey reply invalid: %+v", admitted)
			}
			if recovered := serviceCommand(t, ctx, rt, action); recovered.ServiceID != admitted.ServiceID {
				t.Fatalf("active completion recovery changed service ID: %+v", recovered)
			}
			settle := Command{
				Kind: "service-result", Connection: conn, Instance: inst, Revision: 2, RequestID: "pk-result", ServiceID: admitted.ServiceID,
				Values:        map[string]string{"email": "newer@example.com"},
				ServiceResult: &ServiceResult{Status: EffectCompleted, Passkey: &passkeys.Result{ResponseJSON: `{"id":"cred-1","type":"public-key","response":{"clientDataJSON":"e30"}}`}},
			}
			if reply := serviceCommand(t, ctx, rt, settle); reply.Error != nil || reply.Response.Announcement != "Passkey completed" {
				t.Fatalf("service-result failed: %+v", reply)
			}
			settle.Kind = "complete"
			if done := serviceCommand(t, ctx, rt, settle); done.Error != nil || continuations != 1 || !done.Editor.Dirty || done.Editor.Values["email"] != "newer@example.com" {
				t.Fatalf("settlement failed: %+v, continuations=%d", done, continuations)
			}
		})
	}
}

func TestPasskeyRequiresExplicitNonCommittingActionAndRefusesContinuations(t *testing.T) {
	ctx := context.Background()
	challenge := testPasskeyChallenge("guard-challenge")
	req := &ServiceRequest{ID: "passkey", Passkey: testPasskeySignInRequest(challenge)}
	both := []string{string(passkeys.Create), string(passkeys.SignIn)}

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
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Auth", Text: "Passkeys", Actions: []Action{{ID: "go", Label: "Sign in", Commit: tc.commit}}}, nil
				},
				Actions:  map[string]Handle{"go": func(context.Context, Request) (Result, error) { return Result{Service: req, ClearDraft: tc.clear}, nil }},
				Services: map[string]ServiceRespond{"passkey": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
			})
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

	assertChainRefused := func(t *testing.T, rt *Runtime, cmd Command) {
		t.Helper()
		for _, label := range []string{"first", "replay"} {
			r := serviceCommand(t, ctx, rt, cmd)
			if r.Error != nil || r.Response == nil || r.Response.Service != nil {
				t.Fatalf("%s reply exposed chained passkey: %+v", label, r)
			}
			assertNoLeak(t, label+" chained reply", r, challenge)
		}
		cmd.Kind = "complete"
		assertRefusedCode(t, serviceCommand(t, ctx, rt, cmd), "invalid_request", "chained passkey complete")
	}

	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer+" refuses service continuation", func(t *testing.T) {
			h := passkeyHello(renderer, SupportAvailable, both, CapabilityClipboard)
			h.Operations[CapabilityClipboard] = []string{sharing.ClipboardWrite}
			rt, conn, inst := openClipApp(t, Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Auth", Text: "Chain", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
				},
				Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Text: "hi"}}}, nil
				}},
				Services: map[string]ServiceRespond{
					"clip":    func(context.Context, Request, ServiceResult) (Result, error) { return Result{Service: req}, nil },
					"passkey": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
				},
			}, RuntimeOptions{}, h)
			clip := runFileAction(t, rt, conn, inst, "start", "start")
			if clip.ServiceID == "" {
				t.Fatalf("clipboard task was not admitted: %+v", clip)
			}
			assertChainRefused(t, rt, Command{Kind: "service-result", Connection: conn, Instance: inst, Revision: 2, RequestID: "chain", ServiceID: clip.ServiceID, ServiceResult: &ServiceResult{Status: EffectCompleted}})
		})
	}

	t.Run("withholds chained passkey request on file-result first reply and replay", func(t *testing.T) {
		rt, conn, inst := openClipApp(t, Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Auth", Text: "File chain", Actions: []Action{{ID: "pick", Label: "Pick"}}}, nil
			},
			Actions: map[string]Handle{"pick": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "pick", Pick: &files.Pick{Title: "Choose", Extensions: []string{".txt"}, MaxBytes: 1024}}}, nil
			}},
			Files:    map[string]FileRespond{"pick": func(context.Context, Request, FileResult) (Result, error) { return Result{Service: req}, nil }},
			Services: map[string]ServiceRespond{"passkey": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
		}, RuntimeOptions{}, passkeyHello("android", SupportAvailable, both, CapabilityFiles))
		picked := runFileAction(t, rt, conn, inst, "pick-1", "pick")
		if picked.Error != nil || picked.FileID == "" {
			t.Fatalf("file task was not admitted: %+v", picked)
		}
		assertChainRefused(t, rt, Command{
			Kind: "file-result", Connection: conn, Instance: inst, Revision: 2, RequestID: "file-chain-1", FileID: picked.FileID,
			FileResult: &FileResult{Status: EffectCompleted, File: &files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("hi")}},
		})
	})

	t.Run("withholds chained passkey request on presentation respond first reply and replay", func(t *testing.T) {
		rt, conn, inst := openClipApp(t, Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Auth", Text: "Respond chain", Actions: []Action{{ID: "ask", Label: "Ask"}}}, nil
			},
			Actions: map[string]Handle{"ask": func(context.Context, Request) (Result, error) {
				return Result{Presentation: &Presentation{ID: "confirm", Kind: PresentationAlert, Title: "Confirm", Choices: []PresentationChoice{{ID: "ok", Label: "Continue"}}}}, nil
			}},
			Presentations: map[string]Respond{"confirm": func(context.Context, Request, PresentationResult) (Result, error) { return Result{Service: req}, nil }},
			Services:      map[string]ServiceRespond{"passkey": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
		}, RuntimeOptions{}, passkeyHello("android", SupportAvailable, both, CapabilityPresentation))
		presented := runFileAction(t, rt, conn, inst, "ask-1", "ask")
		if presented.Error != nil || presented.PresentationID == "" {
			t.Fatalf("presentation was not admitted: %+v", presented)
		}
		assertChainRefused(t, rt, Command{Kind: "respond", Connection: conn, Instance: inst, Revision: 2, RequestID: "respond-chain-1", PresentationID: presented.PresentationID, Choice: "ok"})
	})
}

func TestPasskeySensitivePayloadsAreStrippedFromTracesErrorsAndReplays(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			ctx := context.Background()
			const requestSecret = "SensitiveChallengeCanary123456"
			const responseSecret = "SensitiveAttestationCanary987654"
			challenge := base64.RawURLEncoding.EncodeToString([]byte(requestSecret))
			req := testPasskeyCreateRequest(challenge)
			responseJSON := `{"id":"cred-canary","type":"public-key","response":{"attestationObject":"` + responseSecret + `"}}`

			var traces []TraceEvent
			var inspected []string
			var rt *Runtime
			rt, conn, inst := openClipApp(t, Route{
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
			}, RuntimeOptions{Observer: func(event TraceEvent) {
				traces = append(traces, event)
				if rt != nil {
					raw, _ := json.Marshal(rt.Inspect())
					inspected = append(inspected, string(raw))
				}
			}}, passkeyHello(renderer, SupportAvailable, []string{string(passkeys.Create), string(passkeys.SignIn)}))

			actionCmd := Command{Kind: "action", Connection: conn, Instance: inst, Revision: 1, RequestID: "act-1", Action: "create"}
			assertNoLeak(t, "unadmitted action reply", serviceCommand(t, ctx, rt, actionCmd), challenge)

			completeActionCmd := actionCmd
			completeActionCmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, completeActionCmd)
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("admission failed: %+v", admitted)
			}

			badReply := serviceCommand(t, ctx, rt, Command{
				Kind: "service-result", Connection: conn, Instance: inst, Revision: 2, RequestID: "bad-1", ServiceID: admitted.ServiceID,
				ServiceResult: &ServiceResult{Status: EffectCancelled, Passkey: &passkeys.Result{ResponseJSON: responseJSON}},
			})
			if badReply.Error == nil || badReply.Error.Code != "validation" || strings.Contains(badReply.Error.Message, responseSecret) || strings.Contains(badReply.Error.Message, challenge) {
				t.Fatalf("bad validation reply: %+v", badReply)
			}

			goodResult := Command{
				Kind: "service-result", Connection: conn, Instance: inst, Revision: 2, RequestID: "ok-1", ServiceID: admitted.ServiceID,
				ServiceResult: &ServiceResult{Status: EffectCompleted, Passkey: &passkeys.Result{ResponseJSON: responseJSON}},
			}
			if r := serviceCommand(t, ctx, rt, goodResult); r.Error != nil {
				t.Fatalf("service-result failed: %+v", r)
			}
			completeResult := goodResult
			completeResult.Kind = "complete"
			if done := serviceCommand(t, ctx, rt, completeResult); done.Error != nil || done.Response.Announcement != "Passkey created." {
				t.Fatalf("complete settlement failed: %+v", done)
			}

			for name, replay := range map[string]Command{
				"action replay": actionCmd, "complete action replay": completeActionCmd,
				"service-result replay": goodResult, "complete result replay": completeResult,
			} {
				assertNoLeak(t, name, serviceCommand(t, ctx, rt, replay), challenge, requestSecret, responseSecret)
			}

			rt.mu.Lock()
			session := rt.sessions[inst]
			rt.mu.Unlock()
			session.mu.Lock()
			if session.service != nil {
				t.Errorf("session still holds active service after settlement")
			}
			for id, rec := range session.actions {
				if rec.response.Service != nil || strings.Contains(rec.action, responseSecret) || strings.Contains(rec.action, challenge) {
					t.Errorf("retained action record %q leaked service/secret", id)
				}
			}
			session.mu.Unlock()

			assertNoLeak(t, "traces", traces, challenge, requestSecret, responseSecret, "cred-canary")
			assertNoLeak(t, "inspect", inspected, challenge, requestSecret, responseSecret, "cred-canary")
		})
	}
}
