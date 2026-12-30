package nativeui

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func openFileImportEditor(t *testing.T, request FileRequest, unknown bool, calls *int) *streamFixture {
	t.Helper()
	app, err := New("/", Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Files", Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "text"}}},
			Actions: []Action{{ID: "pick", Label: "Pick"}, {ID: "save", Label: "Save", Commit: true}}}, nil
	}, Actions: map[string]Handle{
		"pick": func(context.Context, Request) (Result, error) { return Result{Files: &request}, nil },
		"save": func(context.Context, Request) (Result, error) {
			if unknown {
				return Result{}, errors.New("save failed")
			}
			return Result{Saved: &SavedState{Route: "/"}}, nil
		},
	}, Files: map[string]FileRespond{"pick": func(_ context.Context, _ Request, result FileResult) (Result, error) {
		(*calls)++
		for _, h := range result.Handles {
			h.Close()
		}
		return Result{}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	send := func(cmd Command) Reply { return presentationCommand(t, rt, cmd) }
	conn := send(Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "gpu",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileFolderImportOperation}}}}).Connection
	instance := send(Command{Kind: "open", Connection: conn, Route: "/"}).Instance
	if instance == "" {
		t.Fatal("could not open import form")
	}
	return &streamFixture{t: t, runtime: rt, connection: conn, instance: instance}
}

func TestFileImportSaveState(t *testing.T) {
	for _, picker := range []string{"file", "folder"} {
		for _, tc := range []struct {
			name, refusal       string
			readOnly, afterPick bool
		}{
			{"clean", "", false, false},
			{"dirty", "", false, false},
			{"lost save completion", "save_pending", false, false},
			{"unknown save", "save_unknown", false, false},
			{"read only during pending save", "save_pending", true, false},
			{"read only after unknown save", "save_unknown", true, false},
			{"pending before result", "save_pending", false, true},
			{"unknown before result", "save_unknown", false, true},
		} {
			t.Run(picker+"/"+tc.name, func(t *testing.T) {
				request := FileRequest{ID: "pick", Commit: !tc.readOnly}
				if picker == "folder" {
					request.FolderPick = &files.FolderPick{Title: "Choose", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
				} else {
					request.Pick = &files.Pick{Title: "Choose", MaxBytes: 16}
				}
				calls := 0
				f := openFileImportEditor(t, request, tc.refusal == "save_unknown", &calls)
				session := f.runtime.sessions[f.instance]
				cmd := Command{Kind: "action", Connection: f.connection, Instance: f.instance, Action: "pick", RequestID: "pick"}
				if tc.name != "clean" {
					cmd.Values = map[string]string{"body": "draft"}
				}
				if tc.refusal != "" && !tc.afterPick {
					save := cmd
					save.Action, save.RequestID = "save", "save"
					reply := f.send(save)
					if reply.Editor == nil || !reply.Editor.Pending || session.active {
						t.Fatalf("save did not finish pending completion: %+v", reply)
					}
					// Omit complete for a successful save to simulate lost delivery.
					if tc.refusal == "save_unknown" {
						save.Kind = "complete"
						if reply := f.send(save); reply.Editor == nil || !reply.Editor.Unknown || session.uncertain {
							t.Fatalf("unknown save: %+v", reply)
						}
					} else if reply.Error != nil {
						t.Fatal(reply.Error)
					}
				}
				assertRefused := func(reply Reply) {
					t.Helper()
					if reply.Error == nil || reply.Error.Code != tc.refusal || reply.Editor == nil ||
						reply.Editor.Pending != (tc.refusal == "save_pending") || reply.Editor.Unknown != (tc.refusal == "save_unknown") ||
						reply.FileID != "" || reply.Response != nil && reply.Response.Files != nil ||
						session.files != nil || f.runtime.presentationOwners[f.connection] != "" || calls != 0 {
						t.Fatalf("expected %s without an import, got %+v, editor=%+v, calls=%d", tc.refusal, reply, reply.Editor, calls)
					}
				}
				if reply := f.send(cmd); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				cmd.Kind = "complete"
				issued := f.send(cmd)
				if issued.FileID != "" {
					defer filebridge.Release(issued.FileID)
				}
				if tc.refusal != "" && request.Commit && !tc.afterPick {
					assertRefused(issued)
					if session.actions["pick"].fileID != "" {
						t.Fatal("refused action issued a ticket")
					}
					return
				}
				if issued.Error != nil || issued.FileID == "" {
					t.Fatalf("picker not issued: %+v", issued)
				}
				f.transfer = issued.FileID
				result := f.result("result", FileResult{Status: EffectCompleted})
				result.Values = cmd.Values
				transfer := session.files.transfer
				if picker == "folder" {
					dir := t.TempDir()
					for _, name := range []string{"a.txt", "b.txt"} {
						if err := filebridge.BeginImport(issued.FileID, dir, name, "text/plain"); err != nil {
							t.Fatal(err)
						}
						if err := filebridge.FinishImport(issued.FileID); err != nil {
							t.Fatal(err)
						}
					}
					if err := filebridge.FinishMultiImport(issued.FileID); err != nil {
						t.Fatal(err)
					}
				} else {
					result.FileResult.File = &files.Document{Name: "a.txt", MediaType: "text/plain"}
				}
				if tc.afterPick {
					// Change the editor directly while the picker owns the foreground.
					sub := session.editor.Begin(cmd.Values).Submission
					if tc.refusal == "save_unknown" {
						session.editor.Complete(behavior.Result{InstanceID: f.instance, Token: sub.Token, Revision: sub.Revision, Outcome: behavior.SaveUnknown}, cmd.Values)
					}
					assertRefused(f.send(result))
				} else {
					if reply := f.send(result); reply.Error != nil || calls != 1 {
						t.Fatalf("import: %+v, calls=%d", reply, calls)
					}
					result.Kind = "complete"
					if reply := f.send(result); reply.Error != nil || reply.Committed != request.Commit {
						t.Fatalf("file completion lost its commit status: %+v", reply)
					}
				}
				if filebridge.Check(issued.FileID) == nil || transfer != nil && transfer.BorrowMultiImport() != nil {
					t.Fatal("ticket or staged snapshots still available")
				}
			})
		}
	}
}

func TestFileCompletionOnlyReleasesMatchingUnclaimedTask(t *testing.T) {
	var f *streamFixture
	var complete Command
	checkPending := func(cmd Command) {
		t.Helper()
		if reply := f.send(cmd); reply.Error == nil || reply.Error.Code != "pending" || filebridge.Check(f.transfer) != nil {
			t.Fatalf("completion revoked the wrong task: %+v", reply)
		}
	}
	calls := 0
	f, issued := openStreamFixture(t, false, FileRequest{Commit: true,
		FolderPick: &files.FolderPick{Title: "Choose", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}},
		func(_ context.Context, _ Request, result FileResult) (Result, error) {
			calls++
			defer result.Handles[0].Close()
			// The receipt exists while the continuation is running. Even a
			// different request for this ticket must leave its handles alone.
			checkPending(complete)
			other := complete
			other.RequestID = "other"
			checkPending(other)
			return Result{Announcement: "Imported"}, nil
		}, FileFolderImportOperation)
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("picker not issued: %+v", issued)
	}
	f.importData("hello")
	if err := filebridge.FinishMultiImport(f.transfer); err != nil {
		t.Fatal(err)
	}
	complete = Command{Kind: "complete", Instance: f.instance, Connection: f.connection, RequestID: "result"}
	checkPending(complete)
	complete.FileID = "previous-ticket"
	checkPending(complete)
	complete.FileID = f.transfer
	if reply := f.send(f.result("result", FileResult{Status: EffectCompleted})); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	if reply := f.send(complete); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "Imported" || calls != 1 {
		t.Fatalf("completion: %+v, calls=%d", reply, calls)
	}
}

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
