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
	if _, err := new(App).result(t.Context(), route, Result{Service: request}, nil, false); err == nil {
		t.Fatal("a continuation can initiate printing")
	}
}

func TestPrintActionPreservesDraft(t *testing.T) {
	print := &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: files.Document{
		Name: "fixture.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4"),
	}}}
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
				Path: "/", Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Document", Actions: []Action{{ID: "print", Label: "Print PDF", Commit: test.commit}},
						Form: &Form{Fields: []Field{{Key: "body", Kind: "text", Label: "Body"}}}}, nil
				},
				Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) {
					return Result{Service: print, Saved: test.saved, ClearDraft: test.clear}, nil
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
	print := &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: files.Document{
		Name: "fixture.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4"),
	}}}
	for _, test := range []struct {
		name   string
		result Result
	}{
		{"clear draft", Result{ClearDraft: true}},
		{"navigate", Result{Navigation: &Navigation{Kind: "push", Route: "/other"}}},
		{"request another service", Result{Service: &ServiceRequest{ID: "network", Network: &network.Request{Operation: network.Status}}}},
		{"request files", Result{Files: &FileRequest{ID: "files", Export: &print.Print.PDF}}},
		{"show a presentation", Result{Presentation: &Presentation{ID: "confirm", Kind: PresentationConfirmation,
			Title: "Continue?", Choices: []PresentationChoice{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}}}}},
		{"share text", Result{Share: "A new share"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			continuations := 0
			app, err := New("/", Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Document", Text: "Print a PDF.", Actions: []Action{{ID: "print", Label: "Print PDF"}}}, nil
			}, Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) {
				return Result{Service: print}, nil
			}},
				Files: map[string]FileRespond{"files": func(context.Context, Request, FileResult) (Result, error) {
					return Result{}, nil
				}},
				Presentations: map[string]Respond{"confirm": func(context.Context, Request, PresentationResult) (Result, error) {
					return Result{}, nil
				}},
				Services: map[string]ServiceRespond{
					"print": func(context.Context, Request, ServiceResult) (Result, error) {
						continuations++
						return test.result, nil
					},
					"network": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
				}}, Route{Path: "/other", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Other", Text: "Other screen."}, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			send := func(cmd Command) Reply { return serviceCommand(t, t.Context(), runtime, cmd) }
			hello := send(Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "gpu",
				Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityPrint: SupportAvailable},
				Operations:   map[Capability][]string{CapabilityPrint: {PrintPDFOperation}}}})
			opened := send(Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			action := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "print", Action: "print", Revision: 1}
			if got := send(action); got.Error != nil {
				t.Fatal(got.Error)
			}
			action.Kind = "complete"
			admitted := send(action)
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("print admission failed: %+v", admitted)
			}
			action.Kind, action.RequestID, action.ServiceID = "service-result", "settle", admitted.ServiceID
			action.ServiceResult = &ServiceResult{Status: EffectCompleted}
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
			route := Route{Path: "/print", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Document", Text: "Open the print dialog for this PDF.", Actions: []Action{{ID: "print", Label: "Print PDF"}}}, nil
			}, Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) {
				return Result{Service: request}, nil
			}}, Services: map[string]ServiceRespond{"print": func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
				settled++
				if result.Status != EffectCancelled {
					t.Errorf("print result: %+v", result)
				}
				return Result{}, nil
			}}}
			app, err := New(route.Path, route)
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{Minimum: 1, Maximum: 1, Renderer: "gpu", Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			}}
			if test.support != "" {
				hello.Capabilities[CapabilityPrint] = test.support
			}
			if len(test.operations) > 0 {
				hello.Operations = map[Capability][]string{CapabilityPrint: test.operations}
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: route.Path})
			if opened.Error != nil || opened.ServiceID != "" {
				t.Fatalf("open: %+v", opened)
			}
			command := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "print", Action: "print", Revision: 1}
			for range 2 {
				action := serviceCommand(t, ctx, runtime, command)
				if action.Error != nil || action.ServiceID != "" || action.Response == nil || action.Response.Service != nil {
					t.Fatalf("unadmitted print data: %+v", action)
				}
			}
			data[0] = '!'
			command.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, command)
			if test.name != "available" {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" || admitted.Response == nil || admitted.Response.Service != nil {
					t.Fatalf("print on unsupported provider: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || string(admitted.Response.Service.Print.PDF.Data) != "%PDF-1.4\n" {
				t.Fatalf("expected the admitted PDF snapshot: %+v", admitted)
			}
			if replay := serviceCommand(t, ctx, runtime, command); replay.ServiceID != admitted.ServiceID {
				t.Fatal("replayed completion issued a different print task")
			}
			result := command
			result.Kind, result.RequestID, result.ServiceID = "service-result", "result", admitted.ServiceID
			result.ServiceResult = &ServiceResult{Status: EffectCancelled}
			for range 2 {
				if reply := serviceCommand(t, ctx, runtime, result); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			result.Kind = "complete"
			if reply := serviceCommand(t, ctx, runtime, result); reply.Error != nil || settled != 1 {
				t.Fatalf("cancellation settlement: %+v, calls %d", reply, settled)
			}
			if replay := serviceCommand(t, ctx, runtime, command); replay.ServiceID != "" || replay.Response == nil || replay.Response.Service != nil {
				t.Fatal("settled print task was issued again")
			}
		})
	}
}

func TestUIKitPrintAndPDFPreviewAdmission(t *testing.T) {
	ctx := t.Context()
	pdfBytes := []byte("%PDF-1.4\n")
	doc := files.Document{Name: "sample.pdf", MediaType: "application/pdf", Data: pdfBytes}
	snapshot := doc
	var settled []ServiceResult
	route := Route{
		Path: "/doc",
		Screen: func(ctx context.Context, _ Request) (Screen, error) {
			contract, ok := RendererContract(ctx)
			if !ok || contract.Renderer != "uikit" {
				t.Errorf("unexpected renderer contract: %+v (%v)", contract, ok)
			}
			preview := &FilePreview{
				File: Attachment{ID: "pdf-1", Name: snapshot.Name, MediaType: snapshot.MediaType, Size: len(snapshot.Data), Destination: "/doc"},
			}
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
		Actions: map[string]Handle{
			"print": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: doc}}}, nil
			},
		},
		Services: map[string]ServiceRespond{
			"print": func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
				settled = append(settled, result)
				return Result{Announcement: result.Message}, nil
			},
		},
	}
	app, err := New(route.Path, route)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := serviceCommand(t, ctx, runtime, Command{
		Kind: "hello",
		Hello: &Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityPDFPreview: SupportAvailable,
				CapabilityPrint:      SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityPrint: {PrintPDFOperation},
			},
		},
	})
	if hello.Error != nil || hello.Connection == "" {
		t.Fatalf("uikit hello failed: %+v", hello)
	}
	opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: route.Path})
	if opened.Error != nil || opened.Screen == nil || opened.Screen.FilePreview == nil || opened.Screen.FilePreview.PDF == nil {
		t.Fatalf("uikit open missing PDF preview: %+v", opened)
	}
	if len(opened.Screen.Actions) != 1 || opened.Screen.Actions[0].ID != "print" {
		t.Fatalf("uikit open missing Print PDF action: %+v", opened.Screen.Actions)
	}
	snapshot.Data = []byte("%PDF-1.4\n% updated snapshot\n")
	media := serviceCommand(t, ctx, runtime, Command{Kind: "render-media", Connection: hello.Connection, Instance: opened.Instance})
	if media.Error != nil || media.Screen == nil || media.Screen.FilePreview == nil || media.Screen.FilePreview.PDF == nil {
		t.Fatalf("uikit media refresh lost the negotiated PDF preview: %+v", media)
	}
	if got := media.Screen.FilePreview; got.File.ID != "pdf-1" || got.File.Size != len(snapshot.Data) || string(got.PDF.Data) != string(snapshot.Data) {
		t.Fatalf("uikit media refresh did not return the latest document: %+v", got)
	}
	action := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "req-print", Action: "print", Revision: 1}
	if got := serviceCommand(t, ctx, runtime, action); got.Error != nil {
		t.Fatalf("uikit print action failed: %+v", got.Error)
	}
	action.Kind = "complete"
	admitted := serviceCommand(t, ctx, runtime, action)
	if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || admitted.Response.Service.Print == nil {
		t.Fatalf("uikit print admission failed: %+v", admitted)
	}
	result := Command{
		Kind:          "service-result",
		Connection:    hello.Connection,
		Instance:      opened.Instance,
		RequestID:     "req-settle",
		ServiceID:     admitted.ServiceID,
		Revision:      1,
		ServiceResult: &ServiceResult{Status: EffectCompleted, Message: "Print job sent to the system printer."},
	}
	if reply := serviceCommand(t, ctx, runtime, result); reply.Error != nil {
		t.Fatalf("uikit print service-result failed: %+v", reply.Error)
	}
	result.Kind = "complete"
	if reply := serviceCommand(t, ctx, runtime, result); reply.Error != nil || len(settled) != 1 || settled[0].Status != EffectCompleted {
		t.Fatalf("uikit print completion failed: %+v settled=%+v", reply, settled)
	}
}

func TestAndroidPrintAdmissionContinuationAndFileDrop(t *testing.T) {
	ctx := t.Context()
	data := []byte("%PDF-1.4\n")
	request := &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: data}}}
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
			app, err := New("/print", Route{
				Path: "/print",
				Screen: func(ctx context.Context, _ Request) (Screen, error) {
					contract, ok := RendererContract(ctx)
					if !ok || contract.Renderer != "android" {
						t.Errorf("renderer contract = %+v, ok=%t", contract, ok)
					}
					return Screen{Title: "Document", Text: "Print on Android.", Actions: []Action{{ID: "print", Label: "Print PDF"}}}, nil
				},
				Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) {
					return Result{Service: request}, nil
				}},
				Services: map[string]ServiceRespond{"print": func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
					settled++
					if result.Status != EffectCompleted {
						t.Errorf("print result: %+v", result)
					}
					return Result{Announcement: "Print job submitted."}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			}}
			if test.support != "" {
				hello.Capabilities[CapabilityPrint] = test.support
			}
			if len(test.operations) > 0 {
				hello.Operations = map[Capability][]string{CapabilityPrint: test.operations}
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			if connected.Error != nil {
				t.Fatalf("hello: %+v", connected.Error)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/print"})
			if opened.Error != nil {
				t.Fatalf("open: %+v", opened.Error)
			}
			action := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "print", Action: "print", Revision: 1}
			if got := serviceCommand(t, ctx, runtime, action); got.Error != nil || got.ServiceID != "" {
				t.Fatalf("unadmitted print action: %+v", got)
			}
			action.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, action)
			if !test.wantAdmit {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" {
					t.Fatalf("android print on unsupported capability: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil ||
				admitted.Response.Service.Print == nil || string(admitted.Response.Service.Print.PDF.Data) != "%PDF-1.4\n" {
				t.Fatalf("android print admission failed: %+v", admitted)
			}
			// Retained document bytes must be stripped from session.actions immediately on admission.
			session := runtime.sessions[opened.Instance]
			if session == nil || len(session.actions) == 0 {
				t.Fatalf("expected active session actions for %q", opened.Instance)
			}
			for id, rec := range session.actions {
				if rec.response.Service != nil {
					t.Fatalf("action %q retained print payload after admission: %+v", id, rec.response.Service)
				}
			}
			settle := action
			settle.Kind, settle.RequestID, settle.ServiceID = "service-result", "settle", admitted.ServiceID
			settle.ServiceResult = &ServiceResult{Status: EffectCompleted, Message: "Print job submitted."}
			if got := serviceCommand(t, ctx, runtime, settle); got.Error != nil {
				t.Fatalf("service-result: %+v", got.Error)
			}
			settle.Kind = "complete"
			if got := serviceCommand(t, ctx, runtime, settle); got.Error != nil || settled != 1 {
				t.Fatalf("settlement: %+v, calls=%d", got, settled)
			}
		})
	}

	// File-drop actions cannot open system printing.
	t.Run("rejects file-drop print admission", func(t *testing.T) {
		app, err := New("/", Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{
					Title:          "Document",
					Text:           "Drop zone.",
					FileDropAction: "print",
					Actions:        []Action{{ID: "print", Label: "Print PDF"}},
				}, nil
			},
			Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) {
				return Result{Service: request}, nil
			}},
			Services: map[string]ServiceRespond{"print": func(context.Context, Request, ServiceResult) (Result, error) {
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
		hello := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
			Minimum: 1, Maximum: 1, Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityFiles:      SupportAvailable,
				CapabilityPrint:      SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityFiles: {FileStreamOperation, FileDropOperation},
				CapabilityPrint: {PrintPDFOperation},
			},
		}})
		if hello.Error != nil {
			t.Fatalf("hello: %+v", hello.Error)
		}
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
		if opened.Error != nil {
			t.Fatalf("open: %+v", opened.Error)
		}
		drop := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "drop-print", Action: "print", Revision: 1, FileDrop: true}
		if got := serviceCommand(t, ctx, runtime, drop); got.Error == nil || got.Error.Code != "validation" || got.ServiceID != "" {
			t.Fatalf("file-drop action allowed print request: %+v", got)
		}
		drop.Kind = "complete"
		if got := serviceCommand(t, ctx, runtime, drop); got.Error == nil || got.ServiceID != "" {
			t.Fatalf("file-drop complete admitted print: %+v", got)
		}
		// Defense-in-depth: presentService itself refuses print from continuation or file-drop records.
		session := runtime.sessions[opened.Instance]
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
			runtime.presentService(ctx, session, tc.record, Command{Kind: "complete", Revision: 1}, &reply)
			session.mu.Unlock()
			if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" {
				t.Fatalf("%s admitted print: %+v", tc.name, reply)
			}
		}
	})

	// Continuation on Android still refuses screen changes and other effects.
	t.Run("continuation rejects navigation", func(t *testing.T) {
		app, err := New("/", Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Document", Text: "Print PDF.", Actions: []Action{{ID: "print", Label: "Print PDF"}}}, nil
			},
			Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) {
				return Result{Service: request}, nil
			}},
			Services: map[string]ServiceRespond{"print": func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Navigation: &Navigation{Kind: "push", Route: "/other"}}, nil
			}},
		}, Route{
			Path:   "/other",
			Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Other", Text: "Other"}, nil },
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
			Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityPrint: SupportAvailable},
			Operations:   map[Capability][]string{CapabilityPrint: {PrintPDFOperation}},
		}})
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
		action := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "print", Action: "print", Revision: 1}
		if got := serviceCommand(t, ctx, runtime, action); got.Error != nil {
			t.Fatal(got.Error)
		}
		action.Kind = "complete"
		admitted := serviceCommand(t, ctx, runtime, action)
		if admitted.Error != nil || admitted.ServiceID == "" {
			t.Fatalf("admission: %+v", admitted)
		}
		action.Kind, action.RequestID, action.ServiceID = "service-result", "settle", admitted.ServiceID
		action.ServiceResult = &ServiceResult{Status: EffectCompleted}
		if got := serviceCommand(t, ctx, runtime, action); got.Error == nil {
			t.Fatalf("android print continuation allowed navigation: %+v", got)
		}
	})
}

func TestAppKitPrintAdmissionAndSettlement(t *testing.T) {
	for _, tc := range []struct {
		name          string
		support       Support
		operations    []string
		status        EffectStatus
		live          string
		wantAdmitErr  string
		wantSettleErr string
		chainClear    bool
		chainNav      bool
		chainService  bool
	}{
		{name: "completed preserves live draft", support: SupportAvailable, operations: []string{PrintPDFOperation}, status: EffectCompleted, live: "updated draft"},
		{name: "cancelled preserves live draft", support: SupportAvailable, operations: []string{PrintPDFOperation}, status: EffectCancelled, live: "updated draft"},
		{name: "denied preserves live draft", support: SupportAvailable, operations: []string{PrintPDFOperation}, status: EffectDenied, live: "updated draft"},
		{name: "failed preserves live draft", support: SupportAvailable, operations: []string{PrintPDFOperation}, status: EffectFailed, live: "updated draft"},
		{name: "invalid live form fails validation instead of share fallback", support: SupportAvailable, operations: []string{PrintPDFOperation}, status: EffectCompleted, live: "", wantSettleErr: "validation"},
		{name: "continuation cannot clear draft", support: SupportAvailable, operations: []string{PrintPDFOperation}, status: EffectCompleted, live: "updated draft", chainClear: true, wantSettleErr: "internal"},
		{name: "continuation cannot navigate", support: SupportAvailable, operations: []string{PrintPDFOperation}, status: EffectCompleted, live: "updated draft", chainNav: true, wantSettleErr: "internal"},
		{name: "continuation cannot chain another print", support: SupportAvailable, operations: []string{PrintPDFOperation}, status: EffectCompleted, live: "updated draft", chainService: true, wantSettleErr: "internal"},
		{name: "refused when print capability missing", wantAdmitErr: "unsupported"},
		{name: "refused when pdf operation missing", support: SupportAvailable, wantAdmitErr: "unsupported"},
		{name: "refused when print capability is fallback", support: SupportFallback, operations: []string{PrintPDFOperation}, wantAdmitErr: "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			pdfBytes := []byte("%PDF-1.4\nappkit")
			request := &ServiceRequest{ID: "print", Print: &PrintRequest{PDF: files.Document{
				Name: "invoice.pdf", MediaType: "application/pdf", Data: pdfBytes,
			}}}
			outcomes := 0
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Invoice",
						Actions: []Action{{ID: "print", Label: "Print PDF"}},
						Form:    &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Notes", Required: true, Value: "saved"}}},
					}, nil
				},
				Actions: map[string]Handle{"print": func(context.Context, Request) (Result, error) {
					return Result{Service: request}, nil
				}},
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
					case tc.chainService:
						return Result{Service: request}, nil
					default:
						return Result{Announcement: "Print settled."}, nil
					}
				}},
			}, Route{Path: "/other", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Other", Text: "Other"}, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{
				Minimum: 1, Maximum: 1, Renderer: "appkit",
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
				},
			}
			if tc.support != "" {
				hello.Capabilities[CapabilityPrint] = tc.support
			}
			if len(tc.operations) != 0 {
				hello.Operations = map[Capability][]string{CapabilityPrint: tc.operations}
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
			start := Command{
				Kind: "action", Connection: connected.Connection, Instance: opened.Instance,
				RequestID: "start", Action: "print", Revision: 1,
				Values: map[string]string{"body": "draft at action"},
			}
			for range 2 {
				raw := serviceCommand(t, ctx, runtime, start)
				if raw.Error != nil || raw.ServiceID != "" || raw.Response == nil || raw.Response.Service != nil {
					t.Fatalf("raw action exposed unadmitted print snapshot: %+v", raw)
				}
			}
			// Mutating caller slice must not alter the admitted snapshot.
			pdfBytes[0] = 'X'
			start.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, start)
			if tc.wantAdmitErr != "" {
				if admitted.Error == nil || admitted.Error.Code != tc.wantAdmitErr || admitted.ServiceID != "" ||
					admitted.Response == nil || admitted.Response.Service != nil || outcomes != 0 {
					t.Fatalf("expected admit error %q, got %+v", tc.wantAdmitErr, admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil ||
				admitted.Response.Service == nil || admitted.Response.Service.Print == nil ||
				string(admitted.Response.Service.Print.PDF.Data) != "%PDF-1.4\nappkit" {
				t.Fatalf("expected admitted AppKit print snapshot: %+v", admitted)
			}
			// Retained document bytes must be cleared from session action records immediately on admission.
			session := runtime.sessions[opened.Instance]
			if session == nil || len(session.actions) == 0 {
				t.Fatalf("expected active session actions for %q", opened.Instance)
			}
			for id, rec := range session.actions {
				if rec.response.Service != nil {
					t.Fatalf("action %q retained service payload after print admission: %+v", id, rec.response.Service)
				}
			}
			// Replaying complete while in-flight returns the same admission ID.
			if again := serviceCommand(t, ctx, runtime, start); again.ServiceID != admitted.ServiceID {
				t.Fatalf("in-flight replay returned %q, want %q", again.ServiceID, admitted.ServiceID)
			}
			observed := start
			observed.Kind, observed.RequestID, observed.ServiceID = "service-result", "observed", admitted.ServiceID
			observed.Revision, observed.Values = 2, map[string]string{"body": tc.live}
			observed.ServiceResult = &ServiceResult{Status: tc.status}
			res := serviceCommand(t, ctx, runtime, observed)
			if tc.wantSettleErr != "" {
				if res.Error == nil || res.Error.Code != tc.wantSettleErr {
					t.Fatalf("expected settle error %q, got %+v", tc.wantSettleErr, res)
				}
				return
			}
			if res.Error != nil {
				t.Fatalf("service-result: %+v", res.Error)
			}
			// Duplicate byte-identical service-result is deduplicated.
			if dup := serviceCommand(t, ctx, runtime, observed); dup.Error != nil {
				t.Fatalf("duplicate service-result: %+v", dup.Error)
			}
			observed.Kind = "complete"
			settled := serviceCommand(t, ctx, runtime, observed)
			if settled.Error != nil || outcomes != 1 || settled.Response == nil ||
				settled.Response.Announcement != "Print settled." ||
				settled.Editor == nil || !settled.Editor.Dirty || settled.Editor.Values["body"] != tc.live {
				t.Fatalf("unexpected settled print reply: %+v (outcomes=%d)", settled, outcomes)
			}
			// Retained document bytes were cleared from record.response.Service.
			start.Revision, start.Values = observed.Revision, observed.Values
			if replay := serviceCommand(t, ctx, runtime, start); replay.ServiceID != "" || replay.Response == nil || replay.Response.Service != nil {
				t.Fatalf("settled print retained or reissued service bytes: %+v", replay)
			}
		})
	}
}
