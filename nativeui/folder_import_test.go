package nativeui

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func importFolderFiles(t *testing.T, id, dir string, entries []struct{ name, body string }) {
	t.Helper()
	for _, e := range entries {
		if err := filebridge.BeginImport(id, dir, e.name, "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(id, []byte(e.body)); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishImport(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := filebridge.FinishMultiImport(id); err != nil {
		t.Fatal(err)
	}
}

func openFolderConn(t *testing.T, rt *Runtime, renderer string, support Support, ops ...string) (string, string) {
	t.Helper()
	h := bookmarkHello(renderer, support, ops...)
	hello := presentationCommand(t, rt, Command{Kind: "hello", Hello: &h})
	if hello.Error != nil {
		t.Fatalf("%s hello failed: %+v", renderer, hello)
	}
	opened := presentationCommand(t, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/files"})
	if opened.Error != nil {
		t.Fatalf("%s open failed: %+v", renderer, opened)
	}
	return hello.Connection, opened.Instance
}

func TestFolderImportAdmission(t *testing.T) {
	pick := files.FolderPick{Title: "Choose folder", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32}
	request := FileRequest{ID: "go", FolderPick: &pick}

	if _, reply := openStreamFixture(t, false, request, nil); reply.Error == nil || reply.Error.Code != "unsupported" || reply.FileID != "" {
		t.Fatalf("stream-only renderer admitted folder import: %+v", reply)
	}
	if _, err := Negotiate(bookmarkHello("win32", SupportAvailable, FileFolderImportOperation)); err == nil {
		t.Fatal("folder import was negotiated without stream support")
	}
	if _, err := Negotiate(bookmarkHello("win32", SupportUnavailable, FileStreamOperation, FileFolderImportOperation)); err == nil {
		t.Fatal("folder import was negotiated with files unavailable")
	}
	contract, err := Negotiate(bookmarkHello("win32", SupportAvailable, FileStreamOperation, FileFolderImportOperation))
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
	for _, tc := range []struct {
		name     string
		route    Route
		res      Result
		explicit bool
	}{
		{"continuation", route, Result{Files: &request}, false},
		{"Saved", route, Result{Files: &request, Saved: &SavedState{Route: "/"}}, true},
		{"ClearDraft", route, Result{Files: &request, ClearDraft: true}, true},
		{"Navigation", route, Result{Files: &request, Navigation: &Navigation{Kind: "pop"}}, true},
		{"Share", route, Result{Files: &request, Share: "text"}, true},
		{"unregistered", Route{}, Result{Files: &request}, true},
	} {
		if _, err := app.commandResult(t.Context(), tc.route, tc.res, nil, tc.explicit); err == nil {
			t.Fatalf("folder pick admitted for %s", tc.name)
		}
	}
}

func TestFolderImportRequiresNonCommittingActionAndRefusesContinuation(t *testing.T) {
	pick := &files.FolderPick{Title: "Choose folder", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
	app, err := New("/files", Route{
		Path: "/files",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Files", Text: "Import", Actions: []Action{{ID: "commit-import", Label: "Commit import", Commit: true}, {ID: "import", Label: "Import folder"}}}, nil
		},
		Actions: map[string]Handle{
			"commit-import": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "import", FolderPick: pick}}, nil
			},
			"import": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "import", FolderPick: pick}}, nil
			},
		},
		Files: map[string]FileRespond{"import": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conn, inst := openFolderConn(t, runtime, "win32", SupportAvailable, FileStreamOperation, FileFolderImportOperation)
	if r := presentationCommand(t, runtime, Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "req-commit", Action: "commit-import"}); r.Error == nil {
		t.Fatalf("committing action admitted folder import: %+v", r)
	}
	opened2 := presentationCommand(t, runtime, Command{Kind: "open", Connection: conn, Route: "/files"})
	completed := runFileAction(t, runtime, conn, opened2.Instance, "req-ok", "import")
	if completed.Error != nil || completed.FileID == "" {
		t.Fatalf("non-committing folder import was not admitted: %+v", completed)
	}
	filebridge.Release(completed.FileID)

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
			pick := &files.FolderPick{Title: "Choose folder", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 8, MaxTotalBytes: 12, Recursive: recursive}
			var calls int
			var snapshots []*files.Handle
			var id string
			var f *streamFixture
			f, issued := openStreamFixture(t, mode == "screen locked", FileRequest{FolderPick: pick, Commit: mode == "owner lost before continuation"}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
				calls++
				if result.Handle != nil {
					t.Error("folder import supplied a single-file handle")
				}
				snapshots = slices.Clone(result.Handles)
				clear(result.Handles)
				switch mode {
				case "owner lost":
					filebridge.Release(id)
					for _, s := range snapshots {
						if _, err := s.Open(); !errors.Is(err, files.ErrRevoked) {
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
				for _, s := range snapshots {
					s.Close()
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
					for _, s := range snapshots {
						data, err := readBookmarkHandle(s)
						if err != nil || data != "hello" {
							t.Fatalf("snapshot content = %q, %v", data, err)
						}
					}
				} else {
					if reply.Error == nil || (mode == "screen locked" && reply.Error.Code != "expired") {
						t.Fatalf("%s did not reject settlement: %+v", mode, reply)
					}
					for _, s := range snapshots {
						if _, err := s.Open(); !errors.Is(err, files.ErrRevoked) {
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
			pick := &files.FolderPick{Title: "Choose folder", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 8, MaxTotalBytes: 16, Recursive: tc.recursive}
			f, issued := openStreamFixture(t, false, FileRequest{FolderPick: pick}, nil, FileFolderImportOperation)
			if issued.Error != nil || f.transfer == "" {
				t.Fatalf("folder import was not issued: %+v", issued)
			}
			if err := filebridge.BeginImport(f.transfer, t.TempDir(), tc.file, "text/plain"); err == nil {
				t.Fatalf("unsafe filename %q was accepted", tc.file)
			}
		})
	}
}

func TestAppKitFolderImportAdmissionAndRefusal(t *testing.T) {
	pick := files.FolderPick{Title: "Import folder", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 64, MaxTotalBytes: 128, Recursive: true}
	if _, err := Negotiate(bookmarkHello("appkit", SupportAvailable, FileFolderImportOperation)); err == nil {
		t.Fatal("appkit negotiated folder-import without stream")
	}
	allOps := []string{FileStreamOperation, FileDropOperation, FileBookmarkOperation, FileMultiImportOperation, FileFolderImportOperation}
	contract, err := Negotiate(bookmarkHello("appkit", SupportAvailable, allOps...))
	if err != nil || contract.OperationSupport(CapabilityFiles, FileFolderImportOperation) != SupportAvailable {
		t.Fatalf("appkit folder-import negotiation failed: %+v, %v", contract, err)
	}
	app, err := New("/files", Route{
		Path: "/files",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Files", Text: "Import", Actions: []Action{{ID: "import-folder", Label: "Import folder"}}}, nil
		},
		Actions: map[string]Handle{"import-folder": func(context.Context, Request) (Result, error) {
			return Result{Files: &FileRequest{ID: "import-folder", FolderPick: &pick}}, nil
		}},
		Files: map[string]FileRespond{"import-folder": func(_ context.Context, _ Request, r FileResult) (Result, error) {
			for _, h := range r.Handles {
				h.Close()
			}
			return Result{Announcement: "Imported"}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	c1, i1 := openFolderConn(t, rt, "appkit", SupportAvailable, FileStreamOperation, FileDropOperation, FileBookmarkOperation, FileMultiImportOperation)
	if refused := runFileAction(t, rt, c1, i1, "act-no-folder", "import-folder"); refused.Error == nil || refused.Error.Code != "unsupported" || refused.FileID != "" {
		t.Fatalf("appkit without folder-import admitted FolderPick: %+v", refused)
	}

	c2, i2 := openFolderConn(t, rt, "appkit", SupportAvailable, allOps...)
	issued := runFileAction(t, rt, c2, i2, "act-folder", "import-folder")
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("appkit folder-import was not admitted: %+v", issued)
	}
	scratch := t.TempDir()
	importFolderFiles(t, issued.FileID, scratch, []struct{ name, body string }{{"a.txt", "alpha"}, {"sub/b.txt", "beta"}})
	if settled := presentationCommand(t, rt, Command{Kind: "file-result", Connection: c2, Instance: i2, RequestID: "res-folder", FileID: issued.FileID, FileResult: &FileResult{Status: EffectCompleted}}); settled.Error != nil {
		t.Fatalf("appkit folder-import settlement failed: %+v", settled)
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("appkit folder-import left scratch files: %v, %v", entries, err)
	}
}

func TestUIKitFolderImportAdmissionAndSettlement(t *testing.T) {
	pick := &files.FolderPick{Title: "Import notes", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 32, MaxTotalBytes: 64, Recursive: true}
	var received []struct{ name, body string }
	app, err := New("/files", Route{
		Path: "/files",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Files", Text: "Folder import", Actions: []Action{{ID: "import-folder", Label: "Import folder"}}}, nil
		},
		Actions: map[string]Handle{"import-folder": func(context.Context, Request) (Result, error) {
			return Result{Files: &FileRequest{ID: "folder", FolderPick: pick}}, nil
		}},
		Files: map[string]FileRespond{"folder": func(_ context.Context, _ Request, r FileResult) (Result, error) {
			for _, h := range r.Handles {
				data, err := readBookmarkHandle(h)
				if err != nil {
					return Result{}, err
				}
				received = append(received, struct{ name, body string }{h.Info().Name, data})
			}
			return Result{Announcement: "Imported UIKit folder"}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Negotiate(bookmarkHello("uikit", SupportAvailable, FileFolderImportOperation)); err == nil {
		t.Fatal("uikit negotiated folder-import without stream")
	}

	c1, i1 := openFolderConn(t, rt, "uikit", SupportAvailable, FileStreamOperation, FileMultiImportOperation, FileBookmarkOperation)
	if r := runFileAction(t, rt, c1, i1, "uikit-legacy-act", "import-folder"); r.Error == nil || r.Error.Code != "unsupported" || r.FileID != "" {
		t.Fatalf("uikit without folder-import admitted FolderPick: %+v", r)
	}
	c2, i2 := openFolderConn(t, rt, "webview", SupportFallback)
	if r := runFileAction(t, rt, c2, i2, "web-act", "import-folder"); r.Error == nil || r.Error.Code != "unsupported" || r.FileID != "" {
		t.Fatalf("webview admitted FolderPick: %+v", r)
	}

	c3, i3 := openFolderConn(t, rt, "uikit", SupportAvailable, FileStreamOperation, FileMultiImportOperation, FileBookmarkOperation, FileFolderImportOperation)
	dropRev := uint64(1)
	for _, tc := range []struct {
		name   string
		record *runtimeAction
	}{{"continuation", &runtimeAction{resolves: "prior-task"}}, {"file-drop", &runtimeAction{dropRevision: &dropRev}}} {
		session := rt.sessions[i3]
		session.mu.Lock()
		reply := Reply{Version: ProtocolVersion, Response: &Response{Version: 1, Result: Result{Files: &FileRequest{ID: "folder", FolderPick: pick}}}}
		rt.presentFiles(session, tc.record, &reply)
		session.mu.Unlock()
		if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.FileID != "" || reply.Response.Files != nil {
			t.Fatalf("uikit %s record admitted FolderPick: %+v", tc.name, reply)
		}
	}

	issued := runFileAction(t, rt, c3, i3, "uikit-act", "import-folder")
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("uikit folder-import was not admitted: %+v", issued)
	}
	for _, forged := range []struct {
		name   string
		result *FileResult
	}{
		{"forged handles", &FileResult{Status: EffectCompleted, Handles: []*files.Handle{{}}}},
		{"forged handle", &FileResult{Status: EffectCompleted, Handle: &files.Handle{}}},
		{"forged inline file", &FileResult{Status: EffectCompleted, File: &files.Document{Name: "a.txt", MediaType: "text/plain", Data: []byte("hi")}}},
		{"completed before FinishMultiImport", &FileResult{Status: EffectCompleted}},
	} {
		if reply := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "file-result", Connection: c3, Instance: i3, RequestID: "forged-" + forged.name, FileID: issued.FileID, FileResult: forged.result}); reply.Error == nil {
			t.Fatalf("uikit accepted forged file-result (%s): %+v", forged.name, reply)
		}
	}

	scratch := t.TempDir()
	importFolderFiles(t, issued.FileID, scratch, []struct{ name, body string }{{"a.txt", "alpha"}, {"sub/b.txt", "beta"}})
	if settled := presentationCommand(t, rt, Command{Kind: "file-result", Connection: c3, Instance: i3, RequestID: "uikit-res", FileID: issued.FileID, FileResult: &FileResult{Status: EffectCompleted}}); settled.Error != nil {
		t.Fatalf("uikit folder-import settlement failed: %+v", settled)
	}
	if len(received) != 2 || received[0].name != "a.txt" || received[0].body != "alpha" || received[1].name != "sub/b.txt" || received[1].body != "beta" {
		t.Fatalf("uikit continuation received %+v", received)
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("uikit folder-import left scratch files: %v, %v", entries, err)
	}
}
