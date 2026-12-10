package nativeui

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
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
	if _, err := new(App).result(t.Context(), route, Result{Service: request}, false); err == nil {
		t.Fatal("a continuation can initiate printing")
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
