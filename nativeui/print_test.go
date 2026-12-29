package nativeui

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/network"
)

func printHello(renderer string, support Support, ops ...string) *Hello {
	h := &Hello{
		Minimum: 1, Maximum: 1, Renderer: renderer,
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable},
	}
	if support != "" {
		h.Capabilities[CapabilityPrint] = support
	}
	if len(ops) > 0 {
		h.Operations = map[Capability][]string{CapabilityPrint: ops}
	}
	return h
}

func assertNoRetainedPrintService(t *testing.T, rt *Runtime, inst string) {
	t.Helper()
	session := rt.sessions[inst]
	if session == nil || len(session.actions) == 0 {
		t.Fatalf("expected active session actions for %q", inst)
	}
	for id, rec := range session.actions {
		if rec.response.Service != nil {
			t.Fatalf("action %q retained print payload after admission: %+v", id, rec.response.Service)
		}
	}
}

func TestPrintRequestValidation(t *testing.T) {
	document := files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4\n")}
	for _, file := range []files.Document{
		{Name: "dir/fixture.pdf", MediaType: document.MediaType, Data: document.Data},
		{Name: document.Name, MediaType: "text/plain", Data: document.Data},
		{Name: document.Name, MediaType: document.MediaType, Data: []byte("not a PDF")},
		{Name: document.Name, MediaType: document.MediaType, Data: append(bytes.Clone(document.Data), make([]byte, files.MaxBytes)...)},
	} {
		if (PrintRequest{PDF: file}).Validate() == nil {
			t.Errorf("accepted invalid PDF %q (%s, %d bytes)", file.Name, file.MediaType, len(file.Data))
		}
		if (ServiceRequest{ID: "print", Print: &PrintRequest{PDF: file}}).Validate() == nil {
			t.Errorf("admitted invalid print service document %q (%s, %d bytes)", file.Name, file.MediaType, len(file.Data))
		}
	}
	request := &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: document}}
	if err := request.Validate(); err != nil || request.capability() != CapabilityPrint {
		t.Fatalf("valid print request: %v", err)
	}
	request.Commit = true
	if request.Validate() == nil {
		t.Fatal("accepted a print mutation")
	}
	decoder := json.NewDecoder(strings.NewReader(`{"pdf":{"path":"fixture.pdf"}}`))
	decoder.DisallowUnknownFields()
	if decoder.Decode(new(PrintRequest)) == nil {
		t.Fatal("accepted a filesystem path as a print source")
	}
	request.Commit = false
	if request.accept(ServiceResult{Status: EffectCompleted, File: &document}) == nil {
		t.Fatal("accepted PDF bytes in the print outcome")
	}
	route := Route{Services: map[string]ServiceRespond{"print": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }}}
	if _, err := new(App).commandResult(t.Context(), route, Result{Service: request}, nil, false); err == nil {
		t.Fatal("a continuation can initiate printing")
	}
}

func TestPrintActionPreservesDraft(t *testing.T) {
	printReq := &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4")}}}
	for _, test := range []struct {
		name, want string
		commit     bool
		saved      *SavedState
		clear      bool
	}{
		{name: "normal action"},
		{name: "commit action", want: "non-committing action", commit: true},
		{name: "saved draft", want: "preserves the screen and editor", saved: &SavedState{Route: "/", DraftKey: "draft"}},
		{name: "cleared draft", want: "preserves the screen and editor", clear: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Document", Actions: []Action{{ID: "print", Label: "Print PDF", Commit: test.commit}}, Form: &Form{Fields: []Field{{Key: "body", Kind: "text", Label: "Body"}}}}, nil
				},
				Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) {
					return Result{Service: printReq, Saved: test.saved, ClearDraft: test.clear}, nil
				}},
				Services: map[string]ServiceRespond{"print": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
			})
			if err != nil {
				t.Fatal(err)
			}
			response, err := app.Dispatch(t.Context(), "/", "print", nil)
			if test.want == "" {
				if err != nil || response.Service == nil {
					t.Fatalf("valid action did not request print: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want %q", err, test.want)
			}
		})
	}
}

func TestPrintContinuationRejectsScreenChangesAndOtherEffects(t *testing.T) {
	printReq := &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4")}}}
	for _, test := range []struct {
		name   string
		result Result
	}{
		{"clear draft", Result{ClearDraft: true}},
		{"navigate", Result{Navigation: &Navigation{Kind: "push", Route: "/other"}}},
		{"request another service", Result{Service: &ServiceRequest{ID: "network", Network: &network.Request{Operation: network.Status}}}},
		{"request files", Result{Files: &FileRequest{ID: "files", Export: &printReq.Print.PDF}}},
		{"show a presentation", Result{Presentation: &Presentation{ID: "confirm", Kind: PresentationConfirmation, Title: "Continue?", Choices: []PresentationChoice{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}}}}},
		{"share text", Result{Share: "A new share"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			continuations := 0
			app, err := New("/",
				Route{
					Path: "/",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Document", Text: "Print a PDF.", Actions: []Action{{ID: "print", Label: "Print PDF"}}}, nil
					},
					Actions:       map[string]Handle{"print": func(context.Context, Request) (Result, error) { return Result{Service: printReq}, nil }},
					Files:         map[string]FileRespond{"files": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }},
					Presentations: map[string]Respond{"confirm": func(context.Context, Request, PresentationResult) (Result, error) { return Result{}, nil }},
					Services: map[string]ServiceRespond{
						"print": func(context.Context, Request, ServiceResult) (Result, error) {
							continuations++
							return test.result, nil
						},
						"network": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
					},
				},
				Route{Path: "/other", Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Other", Text: "Other screen."}, nil
				}},
			)
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			send := func(cmd Command) Reply { return serviceCommand(t, t.Context(), rt, cmd) }
			conn := connectServiceFixture(t, rt, printHello("gpu", SupportAvailable, PrintPDFOperation))
			opened := send(Command{Kind: "open", Connection: conn, Route: "/"})
			action := Command{Kind: "action", Connection: conn, Instance: opened.Instance, RequestID: "print", Action: "print", Revision: 1}
			if got := send(action); got.Error != nil {
				t.Fatal(got.Error)
			}
			action.Kind = "complete"
			admitted := send(action)
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("print admission failed: %+v", admitted)
			}
			action.Kind, action.RequestID, action.ServiceID, action.ServiceResult = "service-result", "settle", admitted.ServiceID, &ServiceResult{Status: EffectCompleted}
			if got := send(action); got.Error == nil || continuations != 1 {
				t.Fatalf("print exposed a continuation effect: %+v, calls=%d", got, continuations)
			}
		})
	}
}

func TestPrintAdmission(t *testing.T) {
	for _, test := range []struct {
		name       string
		support    Support
		operations []string
	}{
		{name: "missing"},
		{name: "unlisted operation", support: SupportAvailable},
		{name: "fallback", support: SupportFallback, operations: []string{PrintPDFOperation}},
		{name: "available", support: SupportAvailable, operations: []string{PrintPDFOperation}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			data := []byte("%PDF-1.4\n")
			request := &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: data}}}
			var settled int
			rt, conn, inst := openClipApp(t, Route{
				Path: "/print",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Document", Text: "Open the print dialog for this PDF.", Actions: []Action{{ID: "print", Label: "Print PDF"}}}, nil
				},
				Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) { return Result{Service: request}, nil }},
				Services: map[string]ServiceRespond{"print": func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
					settled++
					if result.Status != EffectCancelled {
						t.Errorf("print result: %+v", result)
					}
					return Result{}, nil
				}},
			}, RuntimeOptions{}, printHello("gpu", test.support, test.operations...))
			cmd := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "print", Action: "print", Revision: 1}
			for range 2 {
				if action := serviceCommand(t, ctx, rt, cmd); action.Error != nil || action.ServiceID != "" || action.Response == nil || action.Response.Service != nil {
					t.Fatalf("unadmitted print data: %+v", action)
				}
			}
			data[0] = '!'
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, cmd)
			if test.name != "available" {
				assertRefusedCode(t, admitted, "unsupported", "print on unsupported provider")
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || string(admitted.Response.Service.Print.PDF.Data) != "%PDF-1.4\n" {
				t.Fatalf("expected the admitted PDF snapshot: %+v", admitted)
			}
			if replay := serviceCommand(t, ctx, rt, cmd); replay.ServiceID != admitted.ServiceID {
				t.Fatal("replayed completion issued a different print task")
			}
			result := cmd
			result.Kind, result.RequestID, result.ServiceID, result.ServiceResult = "service-result", "result", admitted.ServiceID, &ServiceResult{Status: EffectCancelled}
			for range 2 {
				if reply := serviceCommand(t, ctx, rt, result); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			result.Kind = "complete"
			if reply := serviceCommand(t, ctx, rt, result); reply.Error != nil || settled != 1 {
				t.Fatalf("cancellation settlement: %+v, calls %d", reply, settled)
			}
			if replay := serviceCommand(t, ctx, rt, cmd); replay.ServiceID != "" || replay.Response == nil || replay.Response.Service != nil {
				t.Fatal("settled print task was issued again")
			}
		})
	}
}

func TestUIKitPrintAndPDFPreviewAdmission(t *testing.T) {
	ctx := t.Context()
	doc := files.Document{Name: "sample.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4\n")}
	snapshot := doc
	var settled []ServiceResult
	h := printHello("uikit", SupportAvailable, PrintPDFOperation)
	h.Capabilities[CapabilityPDFPreview] = SupportAvailable
	rt, conn, inst := openClipApp(t, Route{
		Path: "/doc",
		Screen: func(ctx context.Context, _ Request) (Screen, error) {
			contract, ok := RendererContract(ctx)
			if !ok || contract.Renderer != "uikit" {
				t.Errorf("unexpected renderer contract: %+v (%v)", contract, ok)
			}
			preview := &FilePreview{File: Attachment{ID: "pdf-1", Name: snapshot.Name, MediaType: snapshot.MediaType, Size: len(snapshot.Data), Destination: "/doc"}}
			if contract.Capabilities[CapabilityPDFPreview] == SupportAvailable {
				document := snapshot
				preview.PDF = &document
			}
			var actions []Action
			if contract.OperationSupport(CapabilityPrint, PrintPDFOperation) == SupportAvailable {
				actions = append(actions, Action{ID: "print", Label: "Print PDF"})
			}
			return Screen{Title: "Document", FilePreview: preview, Actions: actions}, nil
		},
		Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) {
			return Result{Service: &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: doc}}}, nil
		}},
		Services: map[string]ServiceRespond{"print": func(_ context.Context, _ Request, r ServiceResult) (Result, error) {
			settled = append(settled, r)
			return Result{Announcement: r.Message}, nil
		}},
	}, RuntimeOptions{}, h)

	opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: conn, Route: "/doc"})
	if opened.Error != nil || opened.Screen == nil || opened.Screen.FilePreview == nil || opened.Screen.FilePreview.PDF == nil || len(opened.Screen.Actions) != 1 || opened.Screen.Actions[0].ID != "print" {
		t.Fatalf("uikit open missing PDF preview or Print PDF action: %+v", opened)
	}
	snapshot.Data = []byte("%PDF-1.4\n% updated snapshot\n")
	media := serviceCommand(t, ctx, rt, Command{Kind: "render-media", Connection: conn, Instance: inst})
	if media.Error != nil || media.Screen == nil || media.Screen.FilePreview == nil || media.Screen.FilePreview.PDF == nil {
		t.Fatalf("uikit media refresh lost the negotiated PDF preview: %+v", media)
	}
	if got := media.Screen.FilePreview; got.File.ID != "pdf-1" || got.File.Size != len(snapshot.Data) || string(got.PDF.Data) != string(snapshot.Data) {
		t.Fatalf("uikit media refresh did not return the latest document: %+v", got)
	}
	action := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "req-print", Action: "print", Revision: 1}
	if got := serviceCommand(t, ctx, rt, action); got.Error != nil {
		t.Fatalf("uikit print action failed: %+v", got)
	}
	action.Kind = "complete"
	admitted := serviceCommand(t, ctx, rt, action)
	if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || admitted.Response.Service.Print == nil {
		t.Fatalf("uikit print admission failed: %+v", admitted)
	}
	result := Command{
		Kind: "service-result", Connection: conn, Instance: inst, RequestID: "req-settle", ServiceID: admitted.ServiceID, Revision: 1,
		ServiceResult: &ServiceResult{Status: EffectCompleted, Message: "Print job sent to the system printer."},
	}
	if reply := serviceCommand(t, ctx, rt, result); reply.Error != nil {
		t.Fatalf("uikit print service-result failed: %+v", reply.Error)
	}
	result.Kind = "complete"
	if reply := serviceCommand(t, ctx, rt, result); reply.Error != nil || len(settled) != 1 || settled[0].Status != EffectCompleted {
		t.Fatalf("uikit print completion failed: %+v settled=%+v", reply, settled)
	}
}

func TestAndroidPrintAdmissionContinuationAndFileDrop(t *testing.T) {
	ctx := t.Context()
	request := &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4\n")}}}
	for _, test := range []struct {
		name       string
		support    Support
		operations []string
		wantAdmit  bool
	}{
		{name: "missing"},
		{name: "unlisted operation", support: SupportAvailable},
		{name: "fallback", support: SupportFallback, operations: []string{PrintPDFOperation}},
		{name: "available", support: SupportAvailable, operations: []string{PrintPDFOperation}, wantAdmit: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var settled int
			rt, conn, inst := openClipApp(t, Route{
				Path: "/print",
				Screen: func(ctx context.Context, _ Request) (Screen, error) {
					if c, ok := RendererContract(ctx); !ok || c.Renderer != "android" {
						t.Errorf("renderer contract = %+v, ok=%t", c, ok)
					}
					return Screen{Title: "Document", Text: "Print on Android.", Actions: []Action{{ID: "print", Label: "Print PDF"}}}, nil
				},
				Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) { return Result{Service: request}, nil }},
				Services: map[string]ServiceRespond{"print": func(_ context.Context, _ Request, r ServiceResult) (Result, error) {
					settled++
					if r.Status != EffectCompleted {
						t.Errorf("print result: %+v", r)
					}
					return Result{Announcement: "Print job submitted."}, nil
				}},
			}, RuntimeOptions{}, printHello("android", test.support, test.operations...))
			action := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "print", Action: "print", Revision: 1}
			if got := serviceCommand(t, ctx, rt, action); got.Error != nil || got.ServiceID != "" {
				t.Fatalf("unadmitted print action: %+v", got)
			}
			action.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, action)
			if !test.wantAdmit {
				assertRefusedCode(t, admitted, "unsupported", "android print unsupported")
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil ||
				admitted.Response.Service.Print == nil || string(admitted.Response.Service.Print.PDF.Data) != "%PDF-1.4\n" {
				t.Fatalf("android print admission failed: %+v", admitted)
			}
			assertNoRetainedPrintService(t, rt, inst)
			settle := action
			settle.Kind, settle.RequestID, settle.ServiceID, settle.ServiceResult = "service-result", "settle", admitted.ServiceID, &ServiceResult{Status: EffectCompleted, Message: "Print job submitted."}
			if got := serviceCommand(t, ctx, rt, settle); got.Error != nil {
				t.Fatalf("service-result: %+v", got.Error)
			}
			settle.Kind = "complete"
			if got := serviceCommand(t, ctx, rt, settle); got.Error != nil || settled != 1 {
				t.Fatalf("settlement: %+v, calls=%d", got, settled)
			}
		})
	}

	t.Run("rejects file-drop print admission", func(t *testing.T) {
		h := printHello("android", SupportAvailable, PrintPDFOperation)
		h.Capabilities[CapabilityFiles] = SupportAvailable
		h.Operations[CapabilityFiles] = []string{FileStreamOperation, FileDropOperation}
		rt, conn, inst := openClipApp(t, Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Document", Text: "Drop zone.", FileDropAction: "print", Actions: []Action{{ID: "print", Label: "Print PDF"}}}, nil
			},
			Actions:  map[string]Handle{"print": func(context.Context, Request) (Result, error) { return Result{Service: request}, nil }},
			Services: map[string]ServiceRespond{"print": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
		}, RuntimeOptions{}, h)
		drop := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "drop-print", Action: "print", Revision: 1, FileDrop: true}
		if got := serviceCommand(t, ctx, rt, drop); got.Error == nil || got.Error.Code != "validation" || got.ServiceID != "" {
			t.Fatalf("file-drop action allowed print request: %+v", got)
		}
		drop.Kind = "complete"
		if got := serviceCommand(t, ctx, rt, drop); got.Error == nil || got.ServiceID != "" {
			t.Fatalf("file-drop complete admitted print: %+v", got)
		}
		session := rt.sessions[inst]
		rev := uint64(1)
		for _, tc := range []struct {
			name   string
			record *runtimeAction
		}{
			{"continuation record", &runtimeAction{response: Response{Service: cloneService(request)}, resolves: "svc-1"}},
			{"file-drop record", &runtimeAction{response: Response{Service: cloneService(request)}, dropRevision: &rev}},
		} {
			reply := Reply{Version: 1, Response: &Response{Version: 1}}
			session.mu.Lock()
			rt.presentService(ctx, session, tc.record, Command{Kind: "complete", Revision: 1}, &reply)
			session.mu.Unlock()
			if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" {
				t.Fatalf("%s admitted print: %+v", tc.name, reply)
			}
		}
	})

	t.Run("continuation rejects navigation", func(t *testing.T) {
		app, err := New("/",
			Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Document", Text: "Print PDF.", Actions: []Action{{ID: "print", Label: "Print PDF"}}}, nil
				},
				Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) { return Result{Service: request}, nil }},
				Services: map[string]ServiceRespond{"print": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Navigation: &Navigation{Kind: "push", Route: "/other"}}, nil
				}},
			},
			Route{Path: "/other", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Other", Text: "Other"}, nil }},
		)
		if err != nil {
			t.Fatal(err)
		}
		rt, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		conn := connectServiceFixture(t, rt, printHello("android", SupportAvailable, PrintPDFOperation))
		opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: conn, Route: "/"})
		action := Command{Kind: "action", Connection: conn, Instance: opened.Instance, RequestID: "print", Action: "print", Revision: 1}
		if got := serviceCommand(t, ctx, rt, action); got.Error != nil {
			t.Fatal(got.Error)
		}
		action.Kind = "complete"
		admitted := serviceCommand(t, ctx, rt, action)
		if admitted.Error != nil || admitted.ServiceID == "" {
			t.Fatalf("admission: %+v", admitted)
		}
		action.Kind, action.RequestID, action.ServiceID, action.ServiceResult = "service-result", "settle", admitted.ServiceID, &ServiceResult{Status: EffectCompleted}
		if got := serviceCommand(t, ctx, rt, action); got.Error == nil {
			t.Fatalf("android print continuation allowed navigation: %+v", got)
		}
	})
}

func TestAppKitPrintAdmissionAndSettlement(t *testing.T) {
	pdfOps := []string{PrintPDFOperation}
	for _, tc := range []struct {
		name                         string
		support                      Support
		operations                   []string
		status                       EffectStatus
		live                         string
		wantAdmitErr, wantSettleErr  string
		chainClear, chainNav, chainS bool
	}{
		{name: "completed preserves live draft", support: SupportAvailable, operations: pdfOps, status: EffectCompleted, live: "updated draft"},
		{name: "cancelled preserves live draft", support: SupportAvailable, operations: pdfOps, status: EffectCancelled, live: "updated draft"},
		{name: "denied preserves live draft", support: SupportAvailable, operations: pdfOps, status: EffectDenied, live: "updated draft"},
		{name: "failed preserves live draft", support: SupportAvailable, operations: pdfOps, status: EffectFailed, live: "updated draft"},
		{name: "invalid live form fails validation instead of share fallback", support: SupportAvailable, operations: pdfOps, status: EffectCompleted, live: "", wantSettleErr: "validation"},
		{name: "continuation cannot clear draft", support: SupportAvailable, operations: pdfOps, status: EffectCompleted, live: "updated draft", chainClear: true, wantSettleErr: "internal"},
		{name: "continuation cannot navigate", support: SupportAvailable, operations: pdfOps, status: EffectCompleted, live: "updated draft", chainNav: true, wantSettleErr: "internal"},
		{name: "continuation cannot chain another print", support: SupportAvailable, operations: pdfOps, status: EffectCompleted, live: "updated draft", chainS: true, wantSettleErr: "internal"},
		{name: "refused when print capability missing", wantAdmitErr: "unsupported"},
		{name: "refused when pdf operation missing", support: SupportAvailable, wantAdmitErr: "unsupported"},
		{name: "refused when print capability is fallback", support: SupportFallback, operations: pdfOps, wantAdmitErr: "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			pdfBytes := []byte("%PDF-1.4\nappkit")
			request := &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: files.Document{Name: "invoice.pdf", MediaType: "application/pdf", Data: pdfBytes}}}
			outcomes := 0
			app, err := New("/",
				Route{
					Path: "/",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Invoice", Actions: []Action{{ID: "print", Label: "Print PDF"}}, Form: &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Notes", Required: true, Value: "saved"}}}}, nil
					},
					Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) { return Result{Service: request}, nil }},
					Services: map[string]ServiceRespond{"print": func(_ context.Context, req Request, res ServiceResult) (Result, error) {
						outcomes++
						if res.Status != tc.status || req.ServiceValues["body"] != "draft at action" || req.Values["body"] != tc.live {
							t.Fatalf("unexpected print continuation: %+v %+v", req, res)
						}
						switch {
						case tc.chainClear:
							return Result{ClearDraft: true}, nil
						case tc.chainNav:
							return Result{Navigation: &Navigation{Kind: "push", Route: "/other"}}, nil
						case tc.chainS:
							return Result{Service: request}, nil
						default:
							return Result{Announcement: "Print settled."}, nil
						}
					}},
				},
				Route{Path: "/other", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Other", Text: "Other"}, nil }},
			)
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			conn := connectServiceFixture(t, rt, printHello("appkit", tc.support, tc.operations...))
			opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: conn, Route: "/"})
			start := Command{Kind: "action", Connection: conn, Instance: opened.Instance, RequestID: "start", Action: "print", Revision: 1, Values: map[string]string{"body": "draft at action"}}
			for range 2 {
				if raw := serviceCommand(t, ctx, rt, start); raw.Error != nil || raw.ServiceID != "" || raw.Response == nil || raw.Response.Service != nil {
					t.Fatalf("raw action exposed unadmitted print snapshot: %+v", raw)
				}
			}
			pdfBytes[0] = 'X'
			start.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, start)
			if tc.wantAdmitErr != "" {
				assertRefusedCode(t, admitted, tc.wantAdmitErr, "appkit admit")
				if outcomes != 0 {
					t.Fatalf("unexpected outcomes=%d", outcomes)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil ||
				admitted.Response.Service.Print == nil || string(admitted.Response.Service.Print.PDF.Data) != "%PDF-1.4\nappkit" {
				t.Fatalf("expected admitted AppKit print snapshot: %+v", admitted)
			}
			assertNoRetainedPrintService(t, rt, opened.Instance)
			if again := serviceCommand(t, ctx, rt, start); again.ServiceID != admitted.ServiceID {
				t.Fatalf("in-flight replay returned %q, want %q", again.ServiceID, admitted.ServiceID)
			}
			observed := start
			observed.Kind, observed.RequestID, observed.ServiceID = "service-result", "observed", admitted.ServiceID
			observed.Revision, observed.Values, observed.ServiceResult = 2, map[string]string{"body": tc.live}, &ServiceResult{Status: tc.status}
			res := serviceCommand(t, ctx, rt, observed)
			if tc.wantSettleErr != "" {
				if res.Error == nil || res.Error.Code != tc.wantSettleErr {
					t.Fatalf("expected settle error %q, got %+v", tc.wantSettleErr, res)
				}
				return
			}
			if res.Error != nil {
				t.Fatalf("service-result: %+v", res.Error)
			}
			if dup := serviceCommand(t, ctx, rt, observed); dup.Error != nil {
				t.Fatalf("duplicate service-result: %+v", dup.Error)
			}
			observed.Kind = "complete"
			settled := serviceCommand(t, ctx, rt, observed)
			if settled.Error != nil || outcomes != 1 || settled.Response == nil || settled.Response.Announcement != "Print settled." ||
				settled.Editor == nil || !settled.Editor.Dirty || settled.Editor.Values["body"] != tc.live {
				t.Fatalf("unexpected settled print reply: %+v (outcomes=%d)", settled, outcomes)
			}
			start.Revision, start.Values = observed.Revision, observed.Values
			if replay := serviceCommand(t, ctx, rt, start); replay.ServiceID != "" || replay.Response == nil || replay.Response.Service != nil {
				t.Fatalf("settled print retained or reissued service bytes: %+v", replay)
			}
		})
	}
}
