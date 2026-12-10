package nativeui

import (
	"context"
	"os"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func TestFileDropRequiresDeclaredNonCommitAction(t *testing.T) {
	screen := Screen{Title: "Files", Text: "Drop a file", FileDropAction: "import"}
	actions := map[string]Handle{"import": func(context.Context, Request) (Result, error) { return Result{}, nil }}
	if err := validateScreen(screen, actions); err == nil {
		t.Fatal("accepted an action that is registered but absent from the screen")
	}
	screen.Actions = []Action{{ID: "import", Label: "Open", Commit: true}}
	if err := validateScreen(screen, actions); err == nil {
		t.Fatal("accepted a commit action as a drop target")
	}
	screen.Actions[0].Commit = false
	if err := validateScreen(screen, actions); err != nil {
		t.Fatal(err)
	}
}

func TestFileDropAdmissionAndRevision(t *testing.T) {
	var admitted, imported int
	ordinaryResult := false
	app, err := New("/", Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Files", Text: "Drop a file", FileDropAction: "import",
			Actions: []Action{{ID: "import", Label: "Open"}, {ID: "other", Label: "Other"}}}, nil
	}, Actions: map[string]Handle{
		"import": func(context.Context, Request) (Result, error) {
			admitted++
			if ordinaryResult {
				return Result{Announcement: "This is not a file import."}, nil
			}
			return Result{Files: &FileRequest{ID: "import", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16}}}, nil
		},
		"other": func(context.Context, Request) (Result, error) {
			t.Fatal("ran an action other than the drop target")
			return Result{}, nil
		},
	}, Files: map[string]FileRespond{"import": func(_ context.Context, _ Request, result FileResult) (Result, error) {
		imported++
		return Result{}, result.Handle.Close()
	}}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: "gpu", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable,
	}, Operations: map[Capability][]string{CapabilityFiles: {FileDropOperation}}}
	if _, err := Negotiate(hello); err == nil {
		t.Fatal("negotiated drop without the stream operation")
	}
	send := func(cmd Command) Reply { return presentationCommand(t, runtime, cmd) }
	open := func() Command {
		t.Helper()
		connection := send(Command{Kind: "hello", Hello: &hello}).Connection
		reply := send(Command{Kind: "open", Connection: connection, Route: "/"})
		if reply.Error != nil {
			t.Fatal(reply.Error)
		}
		return Command{Kind: "action", Connection: connection, Instance: reply.Instance, RequestID: "drop",
			Action: "import", FileDrop: true, Revision: 1}
	}
	hello.Operations[CapabilityFiles] = []string{FileStreamOperation}
	if reply := send(open()); reply.Error == nil || reply.Error.Code != "unsupported" {
		t.Fatalf("unsupported drop: %+v", reply)
	}
	hello.Operations[CapabilityFiles] = []string{FileStreamOperation, FileDropOperation}
	cmd := open()
	cmd.Action = "other"
	if reply := send(cmd); reply.Error == nil || reply.Error.Code != "invalid_request" || admitted != 0 {
		t.Fatalf("wrong drop action: %+v", reply)
	}
	cmd.Action = "import"
	if reply := send(cmd); reply.Error != nil || admitted != 1 {
		t.Fatalf("drop admission: %+v, ran %d times", reply, admitted)
	}
	cmd.Kind = "complete"
	issued := send(cmd)
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("drop did not issue a transfer: %+v", issued)
	}
	dir := t.TempDir()
	defer filebridge.Release(issued.FileID)
	if err := filebridge.BeginImport(issued.FileID, dir, "item.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.FinishImport(issued.FileID); err != nil {
		t.Fatal(err)
	}
	cmd.Kind, cmd.RequestID, cmd.FileID = "file-result", "result", issued.FileID
	cmd.Revision = 2
	cmd.FileResult = &FileResult{Status: EffectCompleted}
	if reply := send(cmd); reply.Error == nil || reply.Error.Code != "validation" || imported != 0 {
		t.Fatalf("stale drop returned %+v, imported %d times", reply, imported)
	}
	cmd.FileResult.Status = EffectCancelled
	if reply := send(cmd); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "File task cancelled" {
		t.Fatalf("stale drop could not settle: %+v", reply)
	}
	cmd.Kind = "complete"
	if reply := send(cmd); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch file survived cancelled drop: %v, %v", entries, err)
	}

	action := open()
	if reply := send(action); reply.Error != nil {
		t.Fatalf("drop admission for replay: %+v", reply)
	}
	admissions := admitted
	ordinary := action
	ordinary.FileDrop = false
	newer := action
	newer.Revision++
	for _, replay := range []Command{ordinary, newer} {
		if reply := send(replay); reply.Error == nil || reply.Error.Code != "conflict" || admitted != admissions {
			t.Fatalf("changed drop replay returned %+v, ran %d actions", reply, admitted-admissions)
		}
	}

	ordinaryResult = true
	if reply := send(open()); reply.Error == nil || reply.Error.Code != "validation" ||
		reply.Response == nil || reply.Response.Announcement != "" {
		t.Fatalf("a drop accepted a result without a stream pick: %+v", reply)
	}
}
