package nativeui

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

func TestForegroundSettlementAtActionLimit(t *testing.T) {
	for _, outcome := range []string{"completed", "cancelled", "presentation"} {
		t.Run(outcome, func(t *testing.T) {
			calls := 0
			app, err := New("/limit", Route{Path: "/limit", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Limit", Text: "Choose", Actions: []Action{{ID: "choose", Label: "Choose"}}}, nil
			}, Actions: map[string]Handle{"choose": func(context.Context, Request) (Result, error) {
				if outcome == "presentation" {
					return Result{Presentation: &Presentation{ID: "choose", Kind: PresentationSheet, Title: "Choose", Choices: []PresentationChoice{{ID: "accept", Label: "Accept"}}}}, nil
				}
				return Result{Files: &FileRequest{ID: "choose", Pick: &files.Pick{Title: "Open", MaxBytes: 16}}}, nil
			}}, Files: map[string]FileRespond{"choose": func(context.Context, Request, FileResult) (Result, error) {
				calls++
				return Result{}, nil
			}}, Presentations: map[string]Respond{"choose": func(context.Context, Request, PresentationResult) (Result, error) {
				calls++
				return Result{}, nil
			}}})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			send := func(command Command) Reply { return presentationCommand(t, runtime, command) }
			connection := serviceConnection(t, runtime)
			instance := send(Command{Kind: "open", Connection: connection, Route: "/limit"}).Instance
			action := Command{Kind: "action", Action: "choose", Instance: instance, Connection: connection}
			for index := 1; index <= 64; index++ {
				action.RequestID = strconv.Itoa(index)
				if reply := send(action); reply.Error != nil {
					t.Fatalf("action %d: %v", index, reply.Error)
				}
			}
			action.Kind = "complete"
			issued := send(action)
			if issued.Error != nil || issued.FileID == "" && issued.PresentationID == "" {
				t.Fatalf("last action did not present: %+v", issued)
			}
			result := Command{Instance: instance, Connection: connection, RequestID: "result"}
			if outcome == "presentation" {
				result.Kind, result.PresentationID, result.Choice = "respond", issued.PresentationID, "accept"
			} else {
				result.Kind, result.FileID, result.FileResult = "file-result", issued.FileID, &FileResult{Status: EffectStatus(outcome)}
				if outcome == "completed" {
					result.FileResult.File = &files.Document{Name: "empty.txt", MediaType: "text/plain"}
				}
			}
			for _, kind := range []string{result.Kind, "complete", result.Kind} {
				result.Kind = kind
				if reply := send(result); reply.Error != nil {
					t.Fatalf("%s: %v", kind, reply.Error)
				}
			}
			wantCalls := 1
			if outcome == "cancelled" {
				wantCalls = 0
			}
			if runtime.sessions[instance].presented() || runtime.presentationOwners[connection] != "" || calls != wantCalls {
				t.Fatalf("foreground owner or continuation count after settlement: %q, %d", runtime.presentationOwners[connection], calls)
			}
			action.RequestID = "1"
			if reply := send(action); reply.Error == nil || reply.Error.Code != "pending" || reply.FileID != "" || reply.PresentationID != "" {
				t.Fatal("admitted another task without settlement capacity")
			}
			action.Kind, action.RequestID = "action", "overflow"
			if reply := send(action); reply.Error == nil || reply.Error.Code != "pending" || len(runtime.sessions[instance].actions) != 65 {
				t.Fatal("settlement must preserve the ledger without admitting more actions")
			}
		})
	}
}

func TestFilesCapabilityAndUnknownMutationThroughCommands(t *testing.T) {
	var calls atomic.Int32
	app, err := New("/files", Route{Path: "/files", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Files", Text: "Choose one", Actions: []Action{{ID: "pick", Label: "Pick"}}}, nil
	}, Actions: map[string]Handle{"pick": func(context.Context, Request) (Result, error) {
		return Result{Files: &FileRequest{ID: "pick", Commit: true, Pick: &files.Pick{Title: "Choose", MaxBytes: files.MaxBytes}}}, nil
	}}, Files: map[string]FileRespond{"pick": func(context.Context, Request, FileResult) (Result, error) {
		calls.Add(1)
		return Result{}, errors.New("write response lost")
	}}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}}}
	unavailable := presentationCommand(t, runtime, hello)
	opened := presentationCommand(t, runtime, Command{Kind: "open", Connection: unavailable.Connection, Route: "/files"})
	command := Command{Kind: "action", Connection: unavailable.Connection, Instance: opened.Instance, RequestID: "unsupported", Action: "pick"}
	presentationCommand(t, runtime, command)
	command.Kind = "complete"
	if reply := presentationCommand(t, runtime, command); reply.Error == nil || reply.Error.Code != "unsupported" || reply.Response.Files != nil {
		t.Fatalf("unsupported file task: %+v", reply)
	}
	hello.Hello.Capabilities[CapabilityFiles] = SupportFallback
	available := presentationCommand(t, runtime, hello)
	opened = presentationCommand(t, runtime, Command{Kind: "open", Connection: available.Connection, Route: "/files"})
	command = Command{Kind: "action", Connection: available.Connection, Instance: opened.Instance, RequestID: "start", Action: "pick"}
	presentationCommand(t, runtime, command)
	command.Kind = "complete"
	shown := presentationCommand(t, runtime, command)
	if shown.FileID == "" || shown.Error != nil {
		t.Fatalf("fallback did not issue task: %+v", shown)
	}
	command = Command{Kind: "file-result", Connection: available.Connection, Instance: opened.Instance, RequestID: "result", FileID: shown.FileID, FileResult: &FileResult{Status: EffectCompleted, File: &files.Document{Name: "empty.txt", MediaType: "text/plain"}}}
	for attempt := 0; attempt < 2; attempt++ {
		if reply := presentationCommand(t, runtime, command); reply.Error == nil || reply.Error.Code != "unknown" {
			t.Fatalf("uncertain file mutation: %+v", reply)
		}
	}
	command.Kind = "complete"
	if reply := presentationCommand(t, runtime, command); reply.Error == nil || reply.Error.Code != "unknown" {
		t.Fatal("settlement hid unknown file outcome")
	}
	command.Kind, command.RequestID, command.Action = "action", "blind-retry", "pick"
	if reply := presentationCommand(t, runtime, command); reply.Error == nil || reply.Error.Code != "pending" {
		t.Fatal("unknown mutation allowed blind retry")
	}
	if calls.Load() != 1 {
		t.Fatalf("file mutation ran %d times", calls.Load())
	}
}
