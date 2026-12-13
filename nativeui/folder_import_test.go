package nativeui

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func TestFolderImportAdmission(t *testing.T) {
	pick := files.FolderPick{Title: "Choose folder", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32}
	request := FileRequest{ID: "go", FolderPick: &pick}

	if _, reply := openStreamFixture(t, false, request, nil); reply.Error == nil || reply.Error.Code != "unsupported" || reply.FileID != "" {
		t.Fatalf("stream-only renderer admitted folder import: %+v", reply)
	}
	if _, err := Negotiate(Hello{
		Minimum: 1, Maximum: 1, Renderer: "win32",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityFiles: {FileFolderImportOperation}},
	}); err == nil {
		t.Fatal("folder import was negotiated without stream support")
	}
	if _, err := Negotiate(Hello{
		Minimum: 1, Maximum: 1, Renderer: "win32",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportUnavailable},
		Operations:   map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileFolderImportOperation}},
	}); err == nil {
		t.Fatal("folder import was negotiated with files unavailable")
	}
	contract, err := Negotiate(Hello{
		Minimum: 1, Maximum: 1, Renderer: "win32",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileFolderImportOperation}},
	})
	if err != nil || contract.OperationSupport(CapabilityFiles, FileFolderImportOperation) != SupportAvailable {
		t.Fatalf("valid folder import negotiation failed: %+v, %v", contract, err)
	}

	for _, invalid := range []FileRequest{
		{FolderPick: &pick, StreamPick: &files.StreamPick{Title: "Open file", MaxBytes: 16}},
		{FolderPick: &pick, MultiPick: &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}},
		{FolderPick: &files.FolderPick{Title: "", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}},
		{FolderPick: &files.FolderPick{Title: "Choose", MaxFiles: files.MaxFolderFiles + 1, MaxBytes: 16, MaxTotalBytes: 32}},
		{FolderPick: &files.FolderPick{Title: "Choose", MaxFiles: 2, MaxBytes: 0, MaxTotalBytes: 32}},
		{FolderPick: &files.FolderPick{Title: "Choose", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 8}},
		{FolderPick: &files.FolderPick{Title: "Choose", Extensions: []string{".TXT"}, MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}},
	} {
		if _, reply := openStreamFixture(t, false, invalid, nil, FileFolderImportOperation); reply.Error == nil || reply.FileID != "" {
			t.Fatalf("invalid folder pick reached the renderer: %+v", reply)
		}
	}

	app := &App{}
	route := Route{Files: map[string]FileRespond{"go": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }}}
	if _, err := app.result(t.Context(), route, Result{Files: &request}, nil, false); err == nil {
		t.Fatal("folder pick issued by a continuation instead of an explicit action")
	}
	if _, err := app.result(t.Context(), route, Result{Files: &request, Saved: &SavedState{Route: "/"}}, nil, true); err == nil {
		t.Fatal("folder pick issued alongside Saved")
	}
	if _, err := app.result(t.Context(), route, Result{Files: &request, ClearDraft: true}, nil, true); err == nil {
		t.Fatal("folder pick issued alongside ClearDraft")
	}
	if _, err := app.result(t.Context(), route, Result{Files: &request, Navigation: &Navigation{Kind: "pop"}}, nil, true); err == nil {
		t.Fatal("folder pick issued alongside Navigation")
	}
	if _, err := app.result(t.Context(), route, Result{Files: &request, Share: "text"}, nil, true); err == nil {
		t.Fatal("folder pick issued alongside Share")
	}
	if _, err := app.result(t.Context(), Route{}, Result{Files: &request}, nil, true); err == nil {
		t.Fatal("folder pick issued without a registered continuation")
	}
}

func TestFolderImportRequiresNonCommittingActionAndRefusesContinuation(t *testing.T) {
	pick := &files.FolderPick{Title: "Choose folder", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
	app, err := New("/files", Route{
		Path: "/files",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title: "Files", Text: "Import",
				Actions: []Action{
					{ID: "commit-import", Label: "Commit import", Commit: true},
					{ID: "import", Label: "Import folder"},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"commit-import": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "import", FolderPick: pick}}, nil
			},
			"import": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "import", FolderPick: pick}}, nil
			},
		},
		Files: map[string]FileRespond{
			"import": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := presentationCommand(t, runtime, Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "win32",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileFolderImportOperation}},
	}})
	opened := presentationCommand(t, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/files"})

	// Committing screen action is refused during dispatch.
	commitReply := presentationCommand(t, runtime, Command{
		Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "req-commit", Action: "commit-import",
	})
	if commitReply.Error == nil {
		t.Fatalf("committing action admitted folder import: %+v", commitReply)
	}

	// Open a fresh instance for the non-committing screen action check.
	opened2 := presentationCommand(t, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/files"})
	okReply := presentationCommand(t, runtime, Command{
		Kind: "action", Connection: hello.Connection, Instance: opened2.Instance, RequestID: "req-ok", Action: "import",
	})
	if okReply.Error != nil {
		t.Fatalf("non-committing action failed: %+v", okReply)
	}
	completed := presentationCommand(t, runtime, Command{
		Kind: "complete", Connection: hello.Connection, Instance: opened2.Instance, RequestID: "req-ok",
	})
	if completed.Error != nil || completed.FileID == "" {
		t.Fatalf("non-committing folder import was not admitted: %+v", completed)
	}
	filebridge.Release(completed.FileID)

	// Direct continuation refusal in presentFiles when record.resolves != "".
	session := runtime.sessions[opened2.Instance]
	session.mu.Lock()
	runtime.releaseFiles(session)
	reply := Reply{Version: ProtocolVersion, Response: &Response{Version: 1, Result: Result{Files: &FileRequest{ID: "import", FolderPick: pick}}}}
	runtime.presentFiles(session, &runtimeAction{resolves: "prev-task"}, &reply)
	session.mu.Unlock()
	if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.FileID != "" || reply.Response.Files != nil {
		t.Fatalf("continuation record admitted folder import: %+v", reply)
	}
}

func TestFolderImportSettlement(t *testing.T) {
	for _, mode := range []string{"success", "recursive", "cancel", "denied", "failed", "close", "continuation error", "owner lost", "owner lost before continuation", "screen locked"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			recursive := mode == "recursive"
			pick := &files.FolderPick{
				Title: "Choose folder", Extensions: []string{".txt"},
				MaxFiles: 2, MaxBytes: 8, MaxTotalBytes: 12, Recursive: recursive,
			}
			var calls int
			var snapshots []*files.Handle
			var id string
			var f *streamFixture
			f, issued := openStreamFixture(t, mode == "screen locked", FileRequest{
				FolderPick: pick, Commit: mode == "owner lost before continuation",
			}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
				calls++
				if result.Handle != nil {
					t.Error("folder import supplied a single-file handle")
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
				return Result{Announcement: "Imported folder"}, nil
			}, FileFolderImportOperation)
			id = issued.FileID
			if issued.Error != nil || id == "" {
				t.Fatalf("folder import request was not issued: %+v", issued)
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

			names := []string{"a.txt", "b.txt"}
			if recursive {
				names = []string{"a.txt", "sub/b.txt"}
			}
			cmd := f.result("done", FileResult{Status: EffectCompleted})
			for _, name := range names {
				if err := filebridge.BeginImport(id, dir, name, "text/plain"); err != nil {
					t.Fatal(err)
				}
				if err := filebridge.WriteImport(id, []byte("hello")); err != nil {
					t.Fatal(err)
				}
				if err := filebridge.FinishImport(id); err != nil {
					t.Fatal(err)
				}
				if reply := f.send(cmd); reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
					t.Fatalf("unfinished folder import settled: %+v", reply)
				}
			}
			if err := filebridge.FinishMultiImport(id); err != nil {
				t.Fatal(err)
			}

			switch mode {
			case "cancel":
				cmd.FileResult.Status = EffectCancelled
			case "denied":
				cmd.FileResult.Status = EffectDenied
			case "failed":
				cmd.FileResult.Status = EffectFailed
			case "close":
				cmd = Command{Kind: "close", Connection: f.connection, Instance: f.instance}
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
			case "close", "cancel", "denied", "failed":
				if reply.Error != nil || calls != 0 {
					t.Fatalf("%s ran the continuation: %+v, calls %d", mode, reply, calls)
				}
			default:
				if calls != 1 || len(snapshots) != 2 || snapshots[0].Info().Name != names[0] || snapshots[1].Info().Name != names[1] {
					t.Fatalf("continuation received unexpected handles: %v, calls %d", snapshots, calls)
				}
				if mode == "success" || mode == "recursive" {
					if reply.Error != nil || f.send(cmd).Error != nil || calls != 1 {
						t.Fatalf("import or replay failed: %+v, calls %d", reply, calls)
					}
					for _, snapshot := range snapshots {
						reader, err := snapshot.Open()
						if err != nil {
							t.Fatal(err)
						}
						data, err := io.ReadAll(reader)
						reader.Close()
						if err != nil || string(data) != "hello" {
							t.Fatalf("snapshot content = %q, %v", data, err)
						}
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
				t.Fatalf("settled folder import left resources: %v, %v", entries, err)
			}
		})
	}
}

func TestFolderImportBridgeRejectsUnsafeNames(t *testing.T) {
	for _, tc := range []struct {
		name      string
		recursive bool
		file      string
	}{
		{"flat rejects subdirectory", false, "sub/notes.txt"},
		{"flat rejects traversal", false, "../notes.txt"},
		{"recursive rejects traversal", true, "a/../notes.txt"},
		{"recursive rejects absolute", true, "/notes.txt"},
		{"recursive rejects deep path", true, "a/b/c/d/e/notes.txt"},
		{"recursive rejects wrong extension", true, "sub/notes.bin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pick := &files.FolderPick{
				Title: "Choose folder", Extensions: []string{".txt"},
				MaxFiles: 2, MaxBytes: 8, MaxTotalBytes: 16, Recursive: tc.recursive,
			}
			f, issued := openStreamFixture(t, false, FileRequest{FolderPick: pick}, nil, FileFolderImportOperation)
			if issued.Error != nil || f.transfer == "" {
				t.Fatalf("folder import was not issued: %+v", issued)
			}
			if err := filebridge.BeginImport(f.transfer, dir, tc.file, "text/plain"); err == nil {
				t.Fatalf("unsafe filename %q was accepted", tc.file)
			}
		})
	}
}

func TestAppKitFolderImportAdmissionAndRefusal(t *testing.T) {
	pick := files.FolderPick{
		Title: "Import folder", Extensions: []string{".txt"},
		MaxFiles: 4, MaxBytes: 64, MaxTotalBytes: 128, Recursive: true,
	}
	// Negotiation rejects appkit folder-import without stream.
	if _, err := Negotiate(Hello{
		Minimum: 1, Maximum: 1, Renderer: "appkit",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityFiles:      SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityFiles: {FileFolderImportOperation},
		},
	}); err == nil {
		t.Fatal("appkit negotiated folder-import without stream")
	}

	// Negotiation succeeds when appkit advertises stream + folder-import alongside other files/v1 ops.
	contract, err := Negotiate(Hello{
		Minimum: 1, Maximum: 1, Renderer: "appkit",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityFiles:      SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityFiles: {
				FileStreamOperation,
				FileDropOperation,
				FileBookmarkOperation,
				FileMultiImportOperation,
				FileFolderImportOperation,
			},
		},
	})
	if err != nil || contract.OperationSupport(CapabilityFiles, FileFolderImportOperation) != SupportAvailable {
		t.Fatalf("appkit folder-import negotiation failed: %+v, %v", contract, err)
	}

	app, err := New("/files", Route{
		Path: "/files",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title:   "Files",
				Text:    "Import",
				Actions: []Action{{ID: "import-folder", Label: "Import folder"}},
			}, nil
		},
		Actions: map[string]Handle{
			"import-folder": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "import-folder", FolderPick: &pick}}, nil
			},
		},
		Files: map[string]FileRespond{
			"import-folder": func(_ context.Context, _ Request, result FileResult) (Result, error) {
				for _, h := range result.Handles {
					h.Close()
				}
				return Result{Announcement: "Imported"}, nil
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

	// AppKit without folder-import (e.g. legacy host or stream-only) refuses FolderPick as unsupported.
	downgradedHello := presentationCommand(t, rt, Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "appkit",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityFiles:      SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityFiles: {FileStreamOperation, FileDropOperation, FileBookmarkOperation, FileMultiImportOperation},
		},
	}})
	if downgradedHello.Error != nil {
		t.Fatalf("downgraded appkit hello failed: %+v", downgradedHello)
	}
	downgradedOpen := presentationCommand(t, rt, Command{Kind: "open", Connection: downgradedHello.Connection, Route: "/files"})
	if reply := presentationCommand(t, rt, Command{Kind: "action", Connection: downgradedHello.Connection, Instance: downgradedOpen.Instance, RequestID: "act-no-folder", Action: "import-folder"}); reply.Error != nil {
		t.Fatalf("action failed: %+v", reply)
	}
	refused := presentationCommand(t, rt, Command{Kind: "complete", Connection: downgradedHello.Connection, Instance: downgradedOpen.Instance, RequestID: "act-no-folder"})
	if refused.Error == nil || refused.Error.Code != "unsupported" || refused.FileID != "" {
		t.Fatalf("appkit without folder-import admitted FolderPick: %+v", refused)
	}

	// AppKit negotiating stream + folder-import admits FolderPick and settles sorted handles.
	admittedHello := presentationCommand(t, rt, Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "appkit",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityFiles:      SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityFiles: {
				FileStreamOperation,
				FileDropOperation,
				FileBookmarkOperation,
				FileMultiImportOperation,
				FileFolderImportOperation,
			},
		},
	}})
	if admittedHello.Error != nil {
		t.Fatalf("admitted appkit hello failed: %+v", admittedHello)
	}
	admittedOpen := presentationCommand(t, rt, Command{Kind: "open", Connection: admittedHello.Connection, Route: "/files"})
	if reply := presentationCommand(t, rt, Command{Kind: "action", Connection: admittedHello.Connection, Instance: admittedOpen.Instance, RequestID: "act-folder", Action: "import-folder"}); reply.Error != nil {
		t.Fatalf("action failed: %+v", reply)
	}
	issued := presentationCommand(t, rt, Command{Kind: "complete", Connection: admittedHello.Connection, Instance: admittedOpen.Instance, RequestID: "act-folder"})
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("appkit folder-import was not admitted: %+v", issued)
	}
	defer filebridge.Release(issued.FileID)

	scratch := t.TempDir()
	for _, entry := range []struct{ name, body string }{
		{"a.txt", "alpha"},
		{"sub/b.txt", "beta"},
	} {
		if err := filebridge.BeginImport(issued.FileID, scratch, entry.name, "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(issued.FileID, []byte(entry.body)); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishImport(issued.FileID); err != nil {
			t.Fatal(err)
		}
	}
	if err := filebridge.FinishMultiImport(issued.FileID); err != nil {
		t.Fatal(err)
	}
	settled := presentationCommand(t, rt, Command{
		Kind:       "file-result",
		Connection: admittedHello.Connection,
		Instance:   admittedOpen.Instance,
		RequestID:  "res-folder",
		FileID:     issued.FileID,
		FileResult: &FileResult{Status: EffectCompleted},
	})
	if settled.Error != nil {
		t.Fatalf("appkit folder-import settlement failed: %+v", settled)
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("appkit folder-import left scratch files: %v, %v", entries, err)
	}
}

func TestUIKitFolderImportAdmissionAndSettlement(t *testing.T) {
	pick := &files.FolderPick{
		Title:         "Import notes",
		Extensions:    []string{".txt"},
		MaxFiles:      4,
		MaxBytes:      32,
		MaxTotalBytes: 64,
		Recursive:     true,
	}

	var received []struct {
		name string
		body string
	}
	app, err := New("/files", Route{
		Path: "/files",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title: "Files",
				Text:  "Folder import",
				Actions: []Action{
					{ID: "import-folder", Label: "Import folder"},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"import-folder": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "folder", FolderPick: pick}}, nil
			},
		},
		Files: map[string]FileRespond{
			"folder": func(_ context.Context, _ Request, result FileResult) (Result, error) {
				for _, handle := range result.Handles {
					rc, err := handle.Open()
					if err != nil {
						return Result{}, err
					}
					data, err := io.ReadAll(rc)
					rc.Close()
					if err != nil {
						return Result{}, err
					}
					received = append(received, struct{ name, body string }{handle.Info().Name, string(data)})
					handle.Close()
				}
				return Result{Announcement: "Imported UIKit folder"}, nil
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

	// 1. UIKit without "stream" cannot negotiate "folder-import".
	if _, err := Negotiate(Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityFiles:      SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityFiles: {FileFolderImportOperation},
		},
	}); err == nil {
		t.Fatal("uikit negotiated folder-import without stream")
	}

	// 2. UIKit without "folder-import" refuses FolderPick as unsupported.
	legacyHello := presentationCommand(t, rt, Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityFiles:      SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityFiles: {FileStreamOperation, FileMultiImportOperation, FileBookmarkOperation},
		},
	}})
	if legacyHello.Error != nil {
		t.Fatalf("legacy uikit hello failed: %+v", legacyHello)
	}
	legacyOpen := presentationCommand(t, rt, Command{Kind: "open", Connection: legacyHello.Connection, Route: "/files"})
	if reply := presentationCommand(t, rt, Command{
		Kind: "action", Connection: legacyHello.Connection, Instance: legacyOpen.Instance,
		RequestID: "uikit-legacy-act", Action: "import-folder",
	}); reply.Error != nil {
		t.Fatalf("legacy action failed: %+v", reply)
	}
	legacyComplete := presentationCommand(t, rt, Command{
		Kind: "complete", Connection: legacyHello.Connection, Instance: legacyOpen.Instance,
		RequestID: "uikit-legacy-act",
	})
	if legacyComplete.Error == nil || legacyComplete.Error.Code != "unsupported" || legacyComplete.FileID != "" {
		t.Fatalf("uikit without folder-import admitted FolderPick: %+v", legacyComplete)
	}

	// 3. WebView without "folder-import" refuses FolderPick as unsupported.
	webHello := presentationCommand(t, rt, Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityFiles:      SupportFallback,
		},
	}})
	if webHello.Error != nil {
		t.Fatalf("webview hello failed: %+v", webHello)
	}
	webOpen := presentationCommand(t, rt, Command{Kind: "open", Connection: webHello.Connection, Route: "/files"})
	if reply := presentationCommand(t, rt, Command{
		Kind: "action", Connection: webHello.Connection, Instance: webOpen.Instance,
		RequestID: "web-act", Action: "import-folder",
	}); reply.Error != nil {
		t.Fatalf("webview action failed: %+v", reply)
	}
	webComplete := presentationCommand(t, rt, Command{
		Kind: "complete", Connection: webHello.Connection, Instance: webOpen.Instance,
		RequestID: "web-act",
	})
	if webComplete.Error == nil || webComplete.Error.Code != "unsupported" || webComplete.FileID != "" {
		t.Fatalf("webview admitted FolderPick: %+v", webComplete)
	}

	// 4. UIKit with "stream" + "folder-import" admits, enforces continuation/file-drop
	//    refusal, rejects forged file-result payloads, and settles streamed snapshots.
	uikitHello := presentationCommand(t, rt, Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityFiles:      SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityFiles: {
				FileStreamOperation,
				FileMultiImportOperation,
				FileBookmarkOperation,
				FileFolderImportOperation,
			},
		},
	}})
	if uikitHello.Error != nil {
		t.Fatalf("uikit folder-import hello failed: %+v", uikitHello)
	}
	uikitOpen := presentationCommand(t, rt, Command{Kind: "open", Connection: uikitHello.Connection, Route: "/files"})

	// Continuation and file-drop defense-in-depth refusals in presentFiles.
	dropRev := uint64(1)
	for _, tc := range []struct {
		name   string
		record *runtimeAction
	}{
		{"continuation", &runtimeAction{resolves: "prior-task"}},
		{"file-drop", &runtimeAction{dropRevision: &dropRev}},
	} {
		session := rt.sessions[uikitOpen.Instance]
		session.mu.Lock()
		reply := Reply{Version: ProtocolVersion, Response: &Response{Version: 1, Result: Result{Files: &FileRequest{ID: "folder", FolderPick: pick}}}}
		rt.presentFiles(session, tc.record, &reply)
		session.mu.Unlock()
		if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.FileID != "" || reply.Response.Files != nil {
			t.Fatalf("uikit %s record admitted FolderPick: %+v", tc.name, reply)
		}
	}

	if reply := presentationCommand(t, rt, Command{
		Kind: "action", Connection: uikitHello.Connection, Instance: uikitOpen.Instance,
		RequestID: "uikit-act", Action: "import-folder",
	}); reply.Error != nil {
		t.Fatalf("uikit action failed: %+v", reply)
	}
	issued := presentationCommand(t, rt, Command{
		Kind: "complete", Connection: uikitHello.Connection, Instance: uikitOpen.Instance,
		RequestID: "uikit-act",
	})
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("uikit folder-import was not admitted: %+v", issued)
	}
	defer filebridge.Release(issued.FileID)

	// Forged outcomes must fail without settling or running the continuation.
	for _, forged := range []struct {
		name   string
		result *FileResult
	}{
		{"forged handles", &FileResult{Status: EffectCompleted, Handles: []*files.Handle{{}}}},
		{"forged handle", &FileResult{Status: EffectCompleted, Handle: &files.Handle{}}},
		{"forged inline file", &FileResult{Status: EffectCompleted, File: &files.Document{Name: "a.txt", MediaType: "text/plain", Data: []byte("hi")}}},
		{"completed before FinishMultiImport", &FileResult{Status: EffectCompleted}},
	} {
		cmd := Command{
			Version:    ProtocolVersion,
			Kind:       "file-result",
			Connection: uikitHello.Connection,
			Instance:   uikitOpen.Instance,
			RequestID:  "forged-" + forged.name,
			FileID:     issued.FileID,
			FileResult: forged.result,
		}
		reply := rt.Handle(t.Context(), cmd)
		if reply.Error == nil {
			t.Fatalf("uikit accepted forged file-result (%s): %+v", forged.name, reply)
		}
	}

	scratch := t.TempDir()
	for _, entry := range []struct{ name, body string }{
		{"a.txt", "alpha"},
		{"sub/b.txt", "beta"},
	} {
		if err := filebridge.BeginImport(issued.FileID, scratch, entry.name, "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(issued.FileID, []byte(entry.body)); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishImport(issued.FileID); err != nil {
			t.Fatal(err)
		}
	}
	if err := filebridge.FinishMultiImport(issued.FileID); err != nil {
		t.Fatal(err)
	}
	settled := presentationCommand(t, rt, Command{
		Kind:       "file-result",
		Connection: uikitHello.Connection,
		Instance:   uikitOpen.Instance,
		RequestID:  "uikit-res",
		FileID:     issued.FileID,
		FileResult: &FileResult{Status: EffectCompleted},
	})
	if settled.Error != nil {
		t.Fatalf("uikit folder-import settlement failed: %+v", settled)
	}
	if len(received) != 2 || received[0].name != "a.txt" || received[0].body != "alpha" || received[1].name != "sub/b.txt" || received[1].body != "beta" {
		t.Fatalf("uikit continuation received %+v", received)
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("uikit folder-import left scratch files: %v, %v", entries, err)
	}
}
