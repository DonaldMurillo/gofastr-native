package nativeui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func TestStreamImportUsesOneOwnedHandle(t *testing.T) {
	const size = files.MaxBytes + 17
	var imported *files.Handle
	var calls int
	app, err := New("/files", Route{Path: "/files", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Files", Text: "Choose one", Actions: []Action{{ID: "pick", Label: "Pick"}}}, nil
	}, Actions: map[string]Handle{"pick": func(context.Context, Request) (Result, error) {
		return Result{Files: &FileRequest{ID: "pick", StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: size}}}, nil
	}}, Files: map[string]FileRespond{"pick": func(_ context.Context, _ Request, result FileResult) (Result, error) {
		calls++
		imported = result.Handle
		if result.File != nil || imported == nil {
			t.Fatal("continuation must receive the owned snapshot")
		}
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
	hello := &Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable,
	}}
	start := func() (Command, Reply) {
		connection := send(Command{Kind: "hello", Hello: hello}).Connection
		screen := send(Command{Kind: "open", Connection: connection, Route: "/files"})
		action := Command{Kind: "action", Connection: connection, Instance: screen.Instance, RequestID: "pick", Action: "pick"}
		if reply := send(action); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		action.Kind = "complete"
		return action, send(action)
	}
	if _, reply := start(); reply.Error == nil || reply.Error.Code != "unsupported" {
		t.Fatalf("files/v1 without stream support: %+v", reply)
	}
	hello.Operations = map[Capability][]string{CapabilityFiles: {FileStreamOperation}}
	foreign, foreignTicket := start()
	t.Cleanup(func() { filebridge.Release(foreignTicket.FileID) })
	owner, issued := start()
	if issued.FileID == "" || issued.Error != nil {
		t.Fatalf("stream not issued: %+v", issued)
	}
	t.Cleanup(func() { filebridge.Release(issued.FileID) })
	outcome := Command{Kind: "file-result", Connection: owner.Connection, Instance: owner.Instance, RequestID: "result",
		FileID: issued.FileID, FileResult: &FileResult{Status: EffectCompleted}}
	if reply := send(outcome); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("import completed before EOF: %+v", reply)
	}
	dir := t.TempDir()
	if err := filebridge.BeginImport(issued.FileID, dir, "large.bin", "application/octet-stream"); err != nil {
		t.Fatal(err)
	}
	block := bytes.Repeat([]byte{0x91}, filebridge.ChunkSize)
	for left := size; left > 0; {
		n := min(left, len(block))
		if err := filebridge.WriteImport(issued.FileID, block[:n]); err != nil {
			t.Fatal(err)
		}
		left -= n
	}
	if err := filebridge.FinishImport(issued.FileID); err != nil {
		t.Fatal(err)
	}
	wrong := outcome
	wrong.Instance, wrong.Connection = foreign.Instance, foreign.Connection
	if reply := send(wrong); reply.Error == nil || calls != 0 {
		t.Fatal("another connection claimed the completed import")
	}
	if reply := send(outcome); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	t.Cleanup(func() { imported.Close() })
	// Settlement ends adapter access before the renderer acknowledges it.
	if filebridge.Check(issued.FileID) == nil {
		t.Fatal("adapter access survived the file result")
	}
	if reply := send(outcome); reply.Error != nil || calls != 1 {
		t.Fatalf("result ran %d times: %+v", calls, reply)
	}
	outcome.Kind = "complete"
	if reply := send(outcome); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	if filebridge.Check(issued.FileID) == nil {
		t.Fatal("adapter access survived settlement")
	}
	info := imported.Info()
	if info.Name != "large.bin" || info.Size != size {
		t.Fatalf("imported metadata: %+v", info)
	}
	reader, err := imported.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if got, err := io.Copy(io.Discard, reader); got != size || err != nil {
		t.Fatalf("read %d bytes: %v", got, err)
	}
	second, err := imported.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	var first [1]byte
	if _, err := io.ReadFull(second, first[:]); err != nil || first[0] != 0x91 {
		t.Fatalf("reopened at wrong position: %x %v", first, err)
	}
	wire, err := json.Marshal(FileResult{Status: EffectCompleted, Handle: imported})
	if err != nil || string(wire) != `{"status":"completed"}` {
		t.Fatalf("handle leaked into result JSON: %s %v", wire, err)
	}
	if err := imported.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Read(first[:]); !errors.Is(err, files.ErrRevoked) {
		t.Fatalf("reader survived revocation: %v", err)
	}
	if _, err := imported.Open(); !errors.Is(err, files.ErrRevoked) {
		t.Fatalf("handle survived revocation: %v", err)
	}
}

func TestGTKRendererAdmittedForStreamFiles(t *testing.T) {
	var imported *files.Handle
	app, err := New("/files", Route{
		Path: "/files",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title: "Files",
				Text:  "GTK stream",
				Actions: []Action{
					{ID: "pick", Label: "Open"},
					{ID: "save", Label: "Save"},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"pick": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{
					ID:         "pick",
					StreamPick: &files.StreamPick{Title: "Open", Extensions: []string{".txt"}, MaxBytes: 64},
				}}, nil
			},
			"save": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{
					ID: "save",
					StreamExport: &files.StreamExport{
						Name:      "out.txt",
						MediaType: "text/plain",
						Open: func(context.Context) (io.ReadCloser, error) {
							return io.NopCloser(bytes.NewReader([]byte("gtk-save"))), nil
						},
					},
				}}, nil
			},
		},
		Files: map[string]FileRespond{
			"pick": func(_ context.Context, _ Request, result FileResult) (Result, error) {
				imported = result.Handle
				return Result{Announcement: "Opened"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	send := func(command Command) Reply { return presentationCommand(t, rt, command) }

	// Without stream operation, gtk is refused.
	noStream := send(Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "gtk",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable,
		},
	}})
	screen := send(Command{Kind: "open", Connection: noStream.Connection, Route: "/files"})
	send(Command{Kind: "action", Connection: noStream.Connection, Instance: screen.Instance, RequestID: "pick-no-stream", Action: "pick"})
	if reply := send(Command{Kind: "complete", Connection: noStream.Connection, Instance: screen.Instance, RequestID: "pick-no-stream"}); reply.Error == nil || reply.Error.Code != "unsupported" {
		t.Fatalf("gtk without stream operation: %+v", reply)
	}

	// With files/v1 stream operation, gtk is admitted for both StreamPick and StreamExport.
	withStream := send(Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "gtk",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable,
		},
		Operations: map[Capability][]string{CapabilityFiles: {FileStreamOperation}},
	}})
	if withStream.Error != nil || withStream.Contract == nil || withStream.Contract.OperationSupport(CapabilityFiles, FileStreamOperation) != SupportAvailable {
		t.Fatalf("gtk hello with stream failed: %+v", withStream)
	}
	screen = send(Command{Kind: "open", Connection: withStream.Connection, Route: "/files"})

	// StreamPick
	send(Command{Kind: "action", Connection: withStream.Connection, Instance: screen.Instance, RequestID: "pick-1", Action: "pick"})
	issued := send(Command{Kind: "complete", Connection: withStream.Connection, Instance: screen.Instance, RequestID: "pick-1"})
	if issued.FileID == "" || issued.Error != nil {
		t.Fatalf("gtk stream pick not issued: %+v", issued)
	}
	t.Cleanup(func() { filebridge.Release(issued.FileID) })
	if err := filebridge.BeginImport(issued.FileID, t.TempDir(), "doc.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.WriteImport(issued.FileID, []byte("gtk-open")); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.FinishImport(issued.FileID); err != nil {
		t.Fatal(err)
	}
	res := send(Command{Kind: "file-result", Connection: withStream.Connection, Instance: screen.Instance, RequestID: "pick-res", FileID: issued.FileID, FileResult: &FileResult{Status: EffectCompleted}})
	if res.Error != nil || imported == nil {
		t.Fatalf("gtk stream pick settlement failed: %+v handle=%v", res, imported)
	}
	t.Cleanup(func() { imported.Close() })
	send(Command{Kind: "complete", Connection: withStream.Connection, Instance: screen.Instance, RequestID: "pick-res"})

	// StreamExport
	send(Command{Kind: "action", Connection: withStream.Connection, Instance: screen.Instance, RequestID: "save-1", Action: "save"})
	exportIssued := send(Command{Kind: "complete", Connection: withStream.Connection, Instance: screen.Instance, RequestID: "save-1"})
	if exportIssued.FileID == "" || exportIssued.Error != nil {
		t.Fatalf("gtk stream export not issued: %+v", exportIssued)
	}
	t.Cleanup(func() { filebridge.Release(exportIssued.FileID) })
	buf := make([]byte, 32)
	var exported []byte
	for {
		n, err := filebridge.ReadExport(exportIssued.FileID, buf)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		exported = append(exported, buf[:n]...)
	}
	if string(exported) != "gtk-save" {
		t.Fatalf("gtk export bytes = %q, want gtk-save", exported)
	}
	saveRes := send(Command{Kind: "file-result", Connection: withStream.Connection, Instance: screen.Instance, RequestID: "save-res", FileID: exportIssued.FileID, FileResult: &FileResult{Status: EffectCompleted}})
	if saveRes.Error != nil {
		t.Fatalf("gtk stream export settlement failed: %+v", saveRes)
	}
}
