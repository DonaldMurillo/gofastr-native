package nativeui

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func TestMultiFileAdmission(t *testing.T) {
	pick := files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 6}
	request := FileRequest{MultiPick: &pick}
	if _, reply := openStreamFixture(t, false, request, nil); reply.Error == nil || reply.Error.Code != "unsupported" || reply.FileID != "" {
		t.Fatalf("single-stream renderer admitted multi-file import: %+v", reply)
	}
	for _, renderer := range []string{"win32", "appkit", "uikit"} {
		if _, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: renderer,
			Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable},
			Operations:   map[Capability][]string{CapabilityFiles: {FileMultiImportOperation}},
		}); err == nil {
			t.Fatalf("%s multi-file import was negotiated without stream support", renderer)
		}
		if contract, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: renderer,
			Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable},
			Operations:   map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileMultiImportOperation}},
		}); err != nil || contract.OperationSupport(CapabilityFiles, FileMultiImportOperation) != SupportAvailable {
			t.Fatalf("%s multi-file import negotiation failed: %+v, %v", renderer, contract, err)
		}
	}
	for _, invalid := range []FileRequest{
		{MultiPick: &pick, StreamPick: &files.StreamPick{Title: "Open file", MaxBytes: 4}},
		{MultiPick: &files.MultiPick{Title: pick.Title, MaxFiles: files.MaxPickedFiles + 1, MaxBytes: 4, MaxTotalBytes: 6}},
		{MultiPick: &files.MultiPick{Title: pick.Title, MaxFiles: 2, MaxBytes: 4}},
		{MultiPick: &files.MultiPick{Title: pick.Title, MaxBytes: 4, MaxTotalBytes: 6}},
		{MultiPick: &files.MultiPick{Title: pick.Title, MaxFiles: 2, MaxTotalBytes: 6}},
	} {
		if _, reply := openStreamFixture(t, false, invalid, nil, FileMultiImportOperation); reply.Error == nil || reply.FileID != "" {
			t.Fatalf("invalid multi-file request reached the renderer: %+v", reply)
		}
	}
}

func TestUIKitMultiFileAdmissionAndGuards(t *testing.T) {
	pick := files.MultiPick{Title: "Choose files", Extensions: []string{".txt"}, MaxFiles: 3, MaxBytes: 1024, MaxTotalBytes: 2048}
	var calls int
	var received []*files.Handle
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Files", Text: "Files", Actions: []Action{{ID: "multi", Label: "Import files"}}}, nil
		},
		Actions: map[string]Handle{
			"multi": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "multi", MultiPick: &pick}}, nil
			},
		},
		Files: map[string]FileRespond{
			"multi": func(_ context.Context, _ Request, result FileResult) (Result, error) {
				calls++
				received = slices.Clone(result.Handles)
				return Result{Announcement: "Imported"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	caps := map[Capability]Support{
		CapabilityNavigation: SupportAvailable,
		CapabilityEditor:     SupportAvailable,
		CapabilityFiles:      SupportAvailable,
	}
	t.Run("stream only refuses multi-pick", func(t *testing.T) {
		rt, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		hello := rt.Handle(t.Context(), Command{
			Version: ProtocolVersion, Kind: "hello",
			Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: caps,
				Operations: map[Capability][]string{CapabilityFiles: {FileStreamOperation}}},
		})
		if hello.Error != nil {
			t.Fatalf("hello failed: %+v", hello.Error)
		}
		opened := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/"})
		if opened.Error != nil {
			t.Fatalf("open failed: %+v", opened.Error)
		}
		if reply := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "req-1", Action: "multi"}); reply.Error != nil {
			t.Fatalf("action failed: %+v", reply.Error)
		}
		completed := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "req-1"})
		if completed.Error == nil || completed.Error.Code != "unsupported" || completed.FileID != "" {
			t.Fatalf("uikit without multi-import admitted MultiPick: %+v", completed)
		}
	})

	t.Run("admits multi-pick and rejects unfinished or forged results", func(t *testing.T) {
		calls = 0
		received = nil
		dir := t.TempDir()
		rt, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		hello := rt.Handle(t.Context(), Command{
			Version: ProtocolVersion, Kind: "hello",
			Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: caps,
				Operations: map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileMultiImportOperation}}},
		})
		if hello.Error != nil {
			t.Fatalf("hello failed: %+v", hello.Error)
		}
		opened := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/"})
		if opened.Error != nil {
			t.Fatalf("open failed: %+v", opened.Error)
		}
		if reply := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "req-1", Action: "multi"}); reply.Error != nil {
			t.Fatalf("action failed: %+v", reply.Error)
		}
		completed := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "req-1"})
		if completed.Error != nil || completed.FileID == "" || completed.Response == nil || completed.Response.Files == nil || completed.Response.Files.MultiPick == nil {
			t.Fatalf("uikit with multi-import did not admit MultiPick: %+v", completed)
		}
		id := completed.FileID
		defer filebridge.Release(id)

		// Reject forged handles and inline document payloads.
		if reply := rt.Handle(t.Context(), Command{
			Version: ProtocolVersion, Kind: "file-result", Connection: hello.Connection,
			Instance: opened.Instance, RequestID: "forged-handle", FileID: id,
			FileResult: &FileResult{Status: EffectCompleted, Handles: []*files.Handle{{}}},
		}); reply.Error == nil || reply.Error.Code != "invalid_request" {
			t.Fatalf("forged handles admitted: %+v", reply)
		}
		if reply := rt.Handle(t.Context(), Command{
			Version: ProtocolVersion, Kind: "file-result", Connection: hello.Connection,
			Instance: opened.Instance, RequestID: "inline-doc", FileID: id,
			FileResult: &FileResult{Status: EffectCompleted, File: &files.Document{Name: "a.txt", MediaType: "text/plain", Data: []byte("x")}},
		}); reply.Error == nil || reply.Error.Code != "invalid_request" {
			t.Fatalf("inline document admitted for MultiPick: %+v", reply)
		}

		// Leaving a file open causes FinishMultiImport to fail and settlement to reject with validation.
		if err := filebridge.BeginImport(id, dir, "first.txt", "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(id, []byte("one")); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
			t.Fatalf("FinishMultiImport with open file err = %v, want %v", err, filebridge.ErrUnavailable)
		}
		if reply := rt.Handle(t.Context(), Command{
			Version: ProtocolVersion, Kind: "file-result", Connection: hello.Connection,
			Instance: opened.Instance, RequestID: "unfinished", FileID: id,
			FileResult: &FileResult{Status: EffectCompleted},
		}); reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
			t.Fatalf("unfinished multi-import settled: %+v, calls %d", reply, calls)
		}

		// Finish first file, stream second file, call FinishMultiImport, and settle cleanly.
		if err := filebridge.FinishImport(id); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.BeginImport(id, dir, "second.txt", "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(id, []byte("two")); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishImport(id); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishMultiImport(id); err != nil {
			t.Fatal(err)
		}
		settled := rt.Handle(t.Context(), Command{
			Version: ProtocolVersion, Kind: "file-result", Connection: hello.Connection,
			Instance: opened.Instance, RequestID: "done", FileID: id,
			FileResult: &FileResult{Status: EffectCompleted},
		})
		if settled.Error != nil || calls != 1 || len(received) != 2 || received[0].Info().Name != "first.txt" || received[1].Info().Name != "second.txt" {
			t.Fatalf("uikit multi-import settlement failed: %+v, calls %d, handles %v", settled, calls, received)
		}
		for _, handle := range received {
			handle.Close()
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || filebridge.Check(id) == nil {
			t.Fatalf("settled uikit import left resources: %v, %v", entries, err)
		}
	})
}

func TestAndroidMultiFileAdmission(t *testing.T) {
	pick := files.MultiPick{Title: "Choose files", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 1024, MaxTotalBytes: 4096}
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Files", Text: "Files", Actions: []Action{{ID: "multi", Label: "Import files"}}}, nil
		},
		Actions: map[string]Handle{
			"multi": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "multi", MultiPick: &pick}}, nil
			},
		},
		Files: map[string]FileRespond{
			"multi": func(context.Context, Request, FileResult) (Result, error) {
				return Result{Announcement: "Imported"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	caps := map[Capability]Support{
		CapabilityNavigation: SupportAvailable,
		CapabilityEditor:     SupportAvailable,
		CapabilityFiles:      SupportAvailable,
	}
	if _, err := Negotiate(Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: caps,
		Operations:   map[Capability][]string{CapabilityFiles: {FileMultiImportOperation}},
	}); err == nil {
		t.Fatal("android negotiated multi-import without stream")
	}

	for _, tc := range []struct {
		name  string
		ops   []string
		admit bool
	}{
		{"stream only refuses multi-pick", []string{FileStreamOperation}, false},
		{"stream and multi-import admits multi-pick", []string{FileStreamOperation, FileMultiImportOperation}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := rt.Handle(t.Context(), Command{
				Version: ProtocolVersion, Kind: "hello",
				Hello: &Hello{
					Minimum: 1, Maximum: 1, Renderer: "android",
					Capabilities: caps,
					Operations:   map[Capability][]string{CapabilityFiles: tc.ops},
				},
			})
			if hello.Error != nil {
				t.Fatalf("hello failed: %+v", hello.Error)
			}
			opened := rt.Handle(t.Context(), Command{
				Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/",
			})
			if opened.Error != nil {
				t.Fatalf("open failed: %+v", opened.Error)
			}
			action := rt.Handle(t.Context(), Command{
				Version: ProtocolVersion, Kind: "action", Connection: hello.Connection,
				Instance: opened.Instance, RequestID: "req-1", Action: "multi",
			})
			if action.Error != nil {
				t.Fatalf("action failed: %+v", action.Error)
			}
			completed := rt.Handle(t.Context(), Command{
				Version: ProtocolVersion, Kind: "complete", Connection: hello.Connection,
				Instance: opened.Instance, RequestID: "req-1",
			})
			if tc.admit {
				if completed.Error != nil || completed.FileID == "" || completed.Response == nil || completed.Response.Files == nil || completed.Response.Files.MultiPick == nil {
					t.Fatalf("android with multi-import did not admit MultiPick: %+v", completed)
				}
				filebridge.Release(completed.FileID)
			} else {
				if completed.Error == nil || completed.Error.Code != "unsupported" || completed.FileID != "" {
					t.Fatalf("android without multi-import admitted MultiPick: %+v", completed)
				}
			}
		})
	}
}

func TestMultiFileSettlement(t *testing.T) {
	for _, mode := range []string{"success", "cancel", "close", "revoked before result", "continuation error", "owner lost", "owner lost before continuation", "screen locked"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 6}
			var calls int
			var snapshots []*files.Handle
			var id string
			var f *streamFixture
			f, issued := openStreamFixture(t, mode == "screen locked", FileRequest{
				MultiPick: pick, Commit: mode == "owner lost before continuation",
			},
				func(_ context.Context, _ Request, result FileResult) (Result, error) {
					calls++
					if result.Handle != nil {
						t.Error("multi-file import supplied a single-file handle")
					}
					snapshots = slices.Clone(result.Handles)
					clear(result.Handles)
					switch mode {
					case "owner lost":
						filebridge.Release(id)
						for _, snapshot := range snapshots {
							if _, err := snapshot.Open(); !errors.Is(err, files.ErrRevoked) {
								t.Errorf("owner loss left a borrowed snapshot open: %v", err)
							}
						}
					case "continuation error":
						return Result{}, errors.New("storage unavailable")
					case "screen locked":
						if reply := f.send(Command{Kind: "lock", Connection: f.connection}); reply.Error != nil {
							t.Fatal(reply.Error)
						}
					}
					return Result{Announcement: "Imported files"}, nil
				}, FileMultiImportOperation)
			id = issued.FileID
			if issued.Error != nil || id == "" {
				t.Fatalf("multi-file request was not issued: %+v", issued)
			}
			t.Cleanup(func() {
				for _, snapshot := range snapshots {
					snapshot.Close()
				}
			})
			forged := f.result("forged", FileResult{Status: EffectCompleted, Handles: []*files.Handle{{}}})
			forged.Version = ProtocolVersion
			if reply := f.runtime.Handle(t.Context(), forged); reply.Error == nil || reply.Error.Code != "invalid_request" {
				t.Fatalf("renderer supplied handles: %+v", reply)
			}
			cmd := f.result("done", FileResult{Status: EffectCompleted})
			for _, name := range []string{"second.txt", "first.txt"} {
				if err := filebridge.BeginImport(id, dir, name, "text/plain"); err != nil {
					t.Fatal(err)
				}
				if err := filebridge.WriteImport(id, []byte("abc")); err != nil {
					t.Fatal(err)
				}
				if err := filebridge.FinishImport(id); err != nil {
					t.Fatal(err)
				}
				if reply := f.send(cmd); reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
					t.Fatalf("an unfinished selection settled: %+v", reply)
				}
			}
			if err := filebridge.FinishMultiImport(id); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "cancel":
				cmd.FileResult.Status = EffectCancelled
			case "close":
				cmd = Command{Kind: "close", Connection: f.connection, Instance: f.instance}
			case "revoked before result":
				filebridge.Cancel(id)
				filebridge.Release(id)
			}
			var reply Reply
			if mode == "owner lost before continuation" {
				reply = settleMultiFileAfterOwnerLoss(t, f, cmd)
			} else {
				reply = f.send(cmd)
			}
			switch mode {
			case "owner lost before continuation":
				if reply.Error == nil || reply.Error.Code != "expired" || calls != 0 {
					t.Fatalf("owner loss ran the continuation or settled: %+v, calls %d", reply, calls)
				}
			case "close", "cancel", "revoked before result":
				if reply.Error != nil || calls != 0 {
					t.Fatalf("%s failed or ran the continuation: %+v, calls %d", mode, reply, calls)
				}
				if mode != "close" {
					if mode == "revoked before result" && f.send(cmd).Error != nil {
						t.Fatal("duplicate completion did not observe the recorded cancellation")
					}
					settled := f.send(Command{Kind: "complete", Connection: f.connection, Instance: f.instance, RequestID: cmd.RequestID})
					if settled.Error != nil || settled.Response == nil || settled.Response.Announcement != "File task cancelled" {
						t.Fatalf("cancelled batch did not settle: %+v", settled)
					}
				}
				// A second screen on the same connection must be able to issue
				// another foreground task after the first owner goes away.
				opened := f.send(Command{Kind: "open", Connection: f.connection, Route: "/files"})
				next := Command{Kind: "action", Connection: f.connection, Instance: opened.Instance, RequestID: "next", Action: "go"}
				if reply := f.send(next); reply.Error != nil {
					t.Fatalf("next file action: %+v", reply)
				}
				next.Kind = "complete"
				issued := f.send(next)
				if issued.Error != nil || issued.FileID == "" {
					t.Fatalf("cancelled file task retained the window foreground slot: %+v", issued)
				}
				filebridge.Release(issued.FileID)
			default:
				if calls != 1 || len(snapshots) != 2 || snapshots[0].Info().Name != "second.txt" || snapshots[1].Info().Name != "first.txt" {
					t.Fatalf("continuation received unordered handles: %v, calls %d", snapshots, calls)
				}
				if mode == "success" {
					if reply.Error != nil || f.send(cmd).Error != nil || calls != 1 {
						t.Fatalf("import or replay failed: %+v, calls %d", reply, calls)
					}
					for _, snapshot := range snapshots {
						reader, err := snapshot.Open()
						if err != nil {
							t.Fatal(err)
						}
						reader.Close()
						snapshot.Close()
					}
				} else {
					if reply.Error == nil || (mode == "screen locked" && reply.Error.Code != "expired") {
						t.Fatalf("%s did not reject settlement: %+v", mode, reply)
					}
					for _, snapshot := range snapshots {
						if _, err := snapshot.Open(); !errors.Is(err, files.ErrRevoked) {
							t.Fatalf("snapshot survived %s: %v", mode, err)
						}
					}
				}
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || filebridge.Check(id) == nil {
				t.Fatalf("settled import left resources: %v, %v", entries, err)
			}
		})
	}
}

// Hold the commit barrier until the runtime borrows the completed snapshots.
func settleMultiFileAfterOwnerLoss(t *testing.T, f *streamFixture, command Command) Reply {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	session := f.runtime.sessions[f.instance]
	f.runtime.mutations.Lock()
	locked := true
	defer func() {
		if locked {
			f.runtime.mutations.Unlock()
		}
	}()
	command.Version = ProtocolVersion
	done := make(chan Reply, 1)
	go func() { done <- f.runtime.Handle(ctx, command) }()
	check := time.NewTicker(time.Millisecond)
	defer check.Stop()
	for {
		session.mu.Lock()
		active := session.active
		session.mu.Unlock()
		if active {
			break
		}
		select {
		case reply := <-done:
			t.Fatalf("file result returned before the commit barrier: %+v", reply)
		case <-ctx.Done():
			t.Fatal("file result did not reach the commit barrier")
		case <-check.C:
		}
	}
	filebridge.Release(f.transfer)
	f.runtime.mutations.Unlock()
	locked = false
	select {
	case reply := <-done:
		return reply
	case <-ctx.Done():
		t.Fatal("file result did not settle after owner loss")
		return Reply{}
	}
}
