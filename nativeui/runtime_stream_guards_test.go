package nativeui

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

// streamFixture opens one screen whose "go" action asks for request.
type streamFixture struct {
	t                              *testing.T
	runtime                        *Runtime
	connection, instance, transfer string
}

func newStreamFixture(t *testing.T, protected bool, request FileRequest, respond FileRespond) *streamFixture {
	t.Helper()
	request.ID = "go"
	screen := Screen{Title: "Files", Text: "Stream", Actions: []Action{{ID: "go", Label: "Go"}}}
	if protected {
		screen.Protection = &ScreenProtection{LockRoute: "/locked"}
	}
	if respond == nil {
		respond = func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }
	}
	app, err := New("/files",
		Route{Path: "/locked", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Locked", Text: "Locked"}, nil }},
		Route{Path: "/files", Screen: func(context.Context, Request) (Screen, error) { return screen, nil },
			Actions: map[string]Handle{"go": func(context.Context, Request) (Result, error) { return Result{Files: &request}, nil }},
			Files:   map[string]FileRespond{"go": respond}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f := &streamFixture{t: t, runtime: runtime}
	hello := f.send(Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			CapabilityFiles: SupportAvailable, CapabilityPrivacy: SupportAvailable},
		Operations: map[Capability][]string{CapabilityFiles: {FileStreamOperation}}}})
	f.connection = hello.Connection
	opened := f.send(Command{Kind: "open", Connection: f.connection, Route: "/files"})
	f.instance = opened.Instance
	action := Command{Kind: "action", Connection: f.connection, Instance: f.instance, RequestID: "go", Action: "go"}
	if reply := f.send(action); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	action.Kind = "complete"
	issued := f.send(action)
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("stream not issued: %+v", issued)
	}
	f.transfer = issued.FileID
	t.Cleanup(func() { filebridge.Release(f.transfer) })
	return f
}

func (f *streamFixture) send(command Command) Reply {
	f.t.Helper()
	return presentationCommand(f.t, f.runtime, command)
}

func (f *streamFixture) result(requestID string, outcome FileResult) Command {
	return Command{Kind: "file-result", Connection: f.connection, Instance: f.instance, RequestID: requestID, FileID: f.transfer, FileResult: &outcome}
}

func (f *streamFixture) importData(data string) {
	f.t.Helper()
	if err := filebridge.BeginImport(f.transfer, f.t.TempDir(), "notes.txt", "text/plain"); err != nil {
		f.t.Fatal(err)
	}
	if err := filebridge.WriteImport(f.transfer, []byte(data)); err != nil {
		f.t.Fatal(err)
	}
	if err := filebridge.FinishImport(f.transfer); err != nil {
		f.t.Fatal(err)
	}
}

func TestStreamExportSettlesOnlyAfterCleanEOF(t *testing.T) {
	f := newStreamFixture(t, false, FileRequest{StreamExport: &files.StreamExport{Name: "out.txt", MediaType: "text/plain",
		Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("saved")), nil }}}, nil)
	if reply := f.send(f.result("early", FileResult{Status: EffectCompleted})); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("export completed before the source reached EOF: %+v", reply)
	}
	buf := make([]byte, filebridge.ChunkSize)
	for {
		n, err := filebridge.ReadExport(f.transfer, buf)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	document := &files.Document{Name: "out.txt", MediaType: "text/plain", Data: []byte("other")}
	if reply := f.send(f.result("document", FileResult{Status: EffectCompleted, File: document})); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("stream returned a document: %+v", reply)
	}
	// Handles are created in Go only. A renderer calling Handle directly
	// cannot hand one to the runtime either.
	forged := f.result("handle", FileResult{Status: EffectCompleted, Handle: &files.Handle{}})
	forged.Version = ProtocolVersion
	if reply := f.runtime.Handle(context.Background(), forged); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("renderer supplied a handle: %+v", reply)
	}
	if reply := f.send(f.result("done", FileResult{Status: EffectCompleted})); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "File saved" {
		t.Fatalf("clean export: %+v", reply)
	}
	if filebridge.Check(f.transfer) == nil {
		t.Fatal("adapter access survived settlement")
	}
}

func TestStreamImportHandleClosedWhenContinuationFails(t *testing.T) {
	var imported *files.Handle
	f := newStreamFixture(t, false, FileRequest{StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 16}},
		func(_ context.Context, _ Request, result FileResult) (Result, error) {
			imported = result.Handle
			return Result{}, errors.New("storage unavailable")
		})
	f.importData("abc")
	if reply := f.send(f.result("done", FileResult{Status: EffectCompleted})); reply.Error == nil {
		t.Fatal("failed continuation was reported as success")
	}
	if imported == nil {
		t.Fatal("continuation did not run")
	}
	if _, err := imported.Open(); !errors.Is(err, files.ErrRevoked) {
		t.Fatalf("handle stayed open after the continuation failed: %v", err)
	}
}

func TestStreamImportHandleClosedWhenScreenLocks(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var imported *files.Handle
	f := newStreamFixture(t, true, FileRequest{StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 16}},
		func(_ context.Context, _ Request, result FileResult) (Result, error) {
			imported = result.Handle
			close(entered)
			<-release
			return Result{}, nil
		})
	f.importData("abc")
	done := make(chan Reply, 1)
	go func() { done <- f.send(f.result("done", FileResult{Status: EffectCompleted})) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("continuation did not start")
	}
	if reply := f.send(Command{Kind: "lock", Connection: f.connection}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	close(release)
	select {
	case reply := <-done:
		if reply.Error == nil || reply.Error.Code != "expired" {
			t.Fatalf("locked import settled: %+v", reply)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("locked import did not settle")
	}
	if _, err := imported.Open(); !errors.Is(err, files.ErrRevoked) {
		t.Fatalf("handle stayed open after the screen locked: %v", err)
	}
}

func TestClosingScreenReleasesPendingStream(t *testing.T) {
	f := newStreamFixture(t, false, FileRequest{StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 16}}, nil)
	if filebridge.Check(f.transfer) != nil {
		t.Fatal("stream was not claimed")
	}
	if reply := f.send(Command{Kind: "close", Connection: f.connection, Instance: f.instance}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	if filebridge.Check(f.transfer) == nil {
		t.Fatal("adapter access survived closing the screen")
	}
}
