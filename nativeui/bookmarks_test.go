package nativeui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func TestBookmarkProtocolRequiresStreamedFiles(t *testing.T) {
	base := func(support Support, ops []string) Hello {
		hello := Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityFiles:      support,
			},
		}
		if ops != nil {
			hello.Operations = map[Capability][]string{CapabilityFiles: ops}
		}
		return hello
	}
	if _, err := Negotiate(base(SupportAvailable, []string{FileBookmarkOperation})); err == nil {
		t.Fatal("bookmarks without stream was accepted")
	}
	if _, err := Negotiate(base(SupportFallback, []string{FileStreamOperation, FileBookmarkOperation})); err == nil {
		t.Fatal("bookmarks with fallback files capability was accepted")
	}
	contract, err := Negotiate(base(SupportAvailable, []string{FileStreamOperation, FileBookmarkOperation}))
	if err != nil {
		t.Fatalf("valid bookmarks contract rejected: %v", err)
	}
	if contract.OperationSupport(CapabilityFiles, FileBookmarkOperation) != SupportAvailable {
		t.Fatalf("OperationSupport(files/v1, bookmarks) = %q", contract.OperationSupport(CapabilityFiles, FileBookmarkOperation))
	}
}

func TestBookmarkAdmissionAndRendererGate(t *testing.T) {
	const id = "bm-0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		name     string
		renderer string
		support  Support
		ops      []string
		want     bool
	}{
		{"android with bookmarks", "android", SupportAvailable, []string{FileStreamOperation, FileBookmarkOperation}, true},
		{"android stream only", "android", SupportAvailable, []string{FileStreamOperation}, false},
		{"android no operations", "android", SupportAvailable, nil, false},
		{"win32 with bookmarks", "win32", SupportAvailable, []string{FileStreamOperation, FileBookmarkOperation}, true},
		{"win32 stream only", "win32", SupportAvailable, []string{FileStreamOperation}, false},
		{"win32 no operations", "win32", SupportAvailable, nil, false},
		{"gpu with bookmarks", "gpu", SupportAvailable, []string{FileStreamOperation, FileBookmarkOperation}, true},
		{"gpu stream only", "gpu", SupportAvailable, []string{FileStreamOperation}, false},
		{"gpu no operations", "gpu", SupportAvailable, nil, false},
		{"appkit with bookmarks", "appkit", SupportAvailable, []string{FileStreamOperation, FileBookmarkOperation}, true},
		{"appkit stream only", "appkit", SupportAvailable, []string{FileStreamOperation}, false},
		{"appkit no operations", "appkit", SupportAvailable, nil, false},
		{"uikit with bookmarks", "uikit", SupportAvailable, []string{FileStreamOperation, FileBookmarkOperation}, true},
		{"uikit stream only", "uikit", SupportAvailable, []string{FileStreamOperation}, false},
		{"uikit no operations", "uikit", SupportAvailable, nil, false},
		{"gtk with bookmarks", "gtk", SupportAvailable, []string{FileStreamOperation, FileBookmarkOperation}, false},
		{"webview with bookmarks", "webview", SupportAvailable, []string{FileStreamOperation, FileBookmarkOperation}, false},
		{"tui with bookmarks", "tui", SupportAvailable, []string{FileStreamOperation, FileBookmarkOperation}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/docs", Route{
				Path: "/docs",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Docs", Text: "Bookmarks", Actions: []Action{{ID: "reopen", Label: "Reopen"}}}, nil
				},
				Actions: map[string]Handle{
					"reopen": func(context.Context, Request) (Result, error) {
						return Result{Files: &FileRequest{ID: "reopen", ReopenBookmark: &files.ReopenBookmark{BookmarkID: id, MaxBytes: 128}}}, nil
					},
				},
				Files: map[string]FileRespond{
					"reopen": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil },
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := Command{Kind: "hello", Hello: &Hello{
				Minimum:  1,
				Maximum:  1,
				Renderer: tc.renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable,
					CapabilityEditor:     SupportAvailable,
					CapabilityFiles:      tc.support,
				},
			}}
			if tc.ops != nil {
				hello.Hello.Operations = map[Capability][]string{CapabilityFiles: tc.ops}
			}
			connected := presentationCommand(t, rt, hello)
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			opened := presentationCommand(t, rt, Command{Kind: "open", Connection: connected.Connection, Route: "/docs"})
			action := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "reopen-1", Action: "reopen"}
			if reply := presentationCommand(t, rt, action); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			action.Kind = "complete"
			completed := presentationCommand(t, rt, action)
			if completed.FileID != "" {
				t.Cleanup(func() { filebridge.Release(completed.FileID) })
			}
			if !tc.want {
				if completed.Error == nil || completed.Error.Code != "unsupported" || completed.FileID != "" || completed.Response.Files != nil {
					t.Fatalf("unsupported bookmark request admitted: %+v", completed)
				}
				return
			}
			if completed.Error != nil || completed.FileID == "" || completed.Response == nil || completed.Response.Files == nil || completed.Response.Files.ReopenBookmark == nil {
				t.Fatalf("%s bookmark request refused: %+v", tc.renderer, completed)
			}
		})
	}
}

func TestBookmarkRequiresExplicitNonCommittingActionAndRefusesContinuation(t *testing.T) {
	request := &FileRequest{ID: "list", ListBookmarks: &files.ListBookmarks{}}
	for _, tc := range []struct {
		name          string
		commit, clear bool
		want          string
	}{
		{name: "non-committing action"},
		{name: "committing action", commit: true, want: "nativeui: document bookmarks require a non-committing action"},
		{name: "clear draft", clear: true, want: "nativeui: document bookmarks require an explicit action that preserves the editor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Docs", Text: "Saved", Actions: []Action{{ID: "list", Label: "List", Commit: tc.commit}}}, nil
				},
				Actions: map[string]Handle{
					"list": func(context.Context, Request) (Result, error) {
						return Result{Files: request, ClearDraft: tc.clear}, nil
					},
				},
				Files: map[string]FileRespond{
					"list": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil },
				},
			}
			app, err := New("/", route)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := app.Dispatch(t.Context(), "/", "list", nil)
			if tc.want == "" {
				if err != nil || resp.Files == nil || resp.Files.ListBookmarks == nil {
					t.Fatalf("refused valid bookmark action: %+v, %v", resp, err)
				}
			} else if err == nil || err.Error() != tc.want {
				t.Fatalf("Dispatch error = %v, want %q", err, tc.want)
			}
			if _, err := app.result(t.Context(), route, Result{Files: request}, nil, false); err == nil ||
				err.Error() != "nativeui: document bookmarks require an explicit action that preserves the editor" {
				t.Fatalf("non-explicit continuation bookmark was not refused: %v", err)
			}
		})
	}

	// Verify runtime presentFiles independently refuses continuations (record.resolves != "").
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Docs", Text: "Saved", Actions: []Action{{ID: "list", Label: "List"}}}, nil
		},
		Actions: map[string]Handle{
			"list": func(context.Context, Request) (Result, error) { return Result{Files: request}, nil },
		},
		Files: map[string]FileRespond{
			"list": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	session := &runtimeSession{
		connection: "conn-1",
		contract: Contract{
			Version:  ProtocolVersion,
			Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityFiles:      SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityFiles: {FileStreamOperation, FileBookmarkOperation},
			},
		},
	}
	reply := Reply{Version: ProtocolVersion, Response: &Response{Version: ProtocolVersion, Result: Result{Files: request}}}
	rt.presentFiles(session, &runtimeAction{resolves: "prior-task"}, &reply)
	if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.FileID != "" || reply.Response.Files != nil {
		t.Fatalf("presentFiles admitted continuation bookmark: %+v", reply)
	}
}

func TestBookmarkPickListReopenAcrossRestartAndForget(t *testing.T) {
	const bookmarkID = "bm-0123456789abcdef0123456789abcdef"
	const payload = "persisted SAF document payload"

	// Shared application-side persisted ID store surviving a runtime restart.
	savedBookmarkID := ""

	buildApp := func(gotHandle *string, gotList *[]files.Bookmark, forgotten *bool) *App {
		app, err := New("/docs", Route{
			Path: "/docs",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Docs", Text: "Bookmarks", Actions: []Action{
					{ID: "pick", Label: "Pick bookmark"},
					{ID: "list", Label: "List bookmarks"},
					{ID: "reopen", Label: "Reopen bookmark"},
					{ID: "forget", Label: "Forget bookmark"},
				}}, nil
			},
			Actions: map[string]Handle{
				"pick": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "pick", PickBookmark: &files.PickBookmark{
						Title: "Pin report", Extensions: []string{".txt"}, MaxBytes: 1024,
					}}}, nil
				},
				"list": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "list", ListBookmarks: &files.ListBookmarks{}}}, nil
				},
				"reopen": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "reopen", ReopenBookmark: &files.ReopenBookmark{
						BookmarkID: savedBookmarkID, MaxBytes: 1024,
					}}}, nil
				},
				"forget": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "forget", ForgetBookmark: &files.ForgetBookmark{
						BookmarkID: savedBookmarkID,
					}}}, nil
				},
			},
			Files: map[string]FileRespond{
				"pick": func(_ context.Context, _ Request, result FileResult) (Result, error) {
					if result.Bookmark == nil || result.GrantStatus != files.BookmarkActive {
						t.Fatalf("unexpected pick result: %+v", result)
					}
					savedBookmarkID = result.Bookmark.ID
					return Result{Announcement: "Pinned " + result.Bookmark.Name}, nil
				},
				"list": func(_ context.Context, _ Request, result FileResult) (Result, error) {
					*gotList = result.Bookmarks
					return Result{Announcement: fmt.Sprintf("%d bookmarks", len(result.Bookmarks))}, nil
				},
				"reopen": func(_ context.Context, _ Request, result FileResult) (Result, error) {
					if result.Status != EffectCompleted || result.Handle == nil || result.GrantStatus != files.BookmarkActive {
						t.Fatalf("unexpected reopen result: %+v", result)
					}
					defer result.Handle.Close()
					r, err := result.Handle.Open()
					if err != nil {
						return Result{}, err
					}
					defer r.Close()
					data, err := io.ReadAll(r)
					if err != nil {
						return Result{}, err
					}
					*gotHandle = string(data)
					return Result{Announcement: "Opened " + result.Handle.Info().Name}, nil
				},
				"forget": func(_ context.Context, _ Request, result FileResult) (Result, error) {
					if result.Status != EffectCompleted || result.GrantStatus != files.BookmarkRevoked {
						t.Fatalf("unexpected forget result: %+v", result)
					}
					*forgotten = true
					return Result{Announcement: "Bookmark forgotten"}, nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return app
	}

	openAndroid := func(rt *Runtime) (string, string) {
		hello := presentationCommand(t, rt, Command{Kind: "hello", Hello: &Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityFiles:      SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityFiles: {FileStreamOperation, FileBookmarkOperation},
			},
		}})
		if hello.Error != nil {
			t.Fatal(hello.Error)
		}
		opened := presentationCommand(t, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/docs"})
		if opened.Error != nil {
			t.Fatal(opened.Error)
		}
		return hello.Connection, opened.Instance
	}

	runAction := func(rt *Runtime, conn, inst, reqID, action string) Reply {
		cmd := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: reqID, Action: action}
		if reply := presentationCommand(t, rt, cmd); reply.Error != nil {
			t.Fatalf("action %s: %+v", action, reply.Error)
		}
		cmd.Kind = "complete"
		reply := presentationCommand(t, rt, cmd)
		if reply.Error != nil {
			t.Fatalf("complete %s: %+v", action, reply.Error)
		}
		if reply.FileID != "" {
			t.Cleanup(func() { filebridge.Release(reply.FileID) })
		}
		return reply
	}

	// Session 1: pick bookmark and list it.
	var reopenedData string
	var listed []files.Bookmark
	var forgotten bool
	rt1, err := NewRuntime(buildApp(&reopenedData, &listed, &forgotten), RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conn1, inst1 := openAndroid(rt1)

	picked := runAction(rt1, conn1, inst1, "pick-1", "pick")
	// Reject wrong extension first.
	badExt := presentationCommand(t, rt1, Command{
		Kind: "file-result", Connection: conn1, Instance: inst1, RequestID: "pick-bad", FileID: picked.FileID,
		FileResult: &FileResult{Status: EffectCompleted, Bookmark: &files.Bookmark{ID: bookmarkID, Name: "bad.bin", MediaType: "application/octet-stream", Size: 10}},
	})
	if badExt.Error == nil || badExt.Error.Code != "validation" {
		t.Fatalf("wrong extension bookmark accepted: %+v", badExt)
	}
	pickDone := presentationCommand(t, rt1, Command{
		Kind: "file-result", Connection: conn1, Instance: inst1, RequestID: "pick-ok", FileID: picked.FileID,
		FileResult: &FileResult{Status: EffectCompleted, Bookmark: &files.Bookmark{ID: bookmarkID, Name: "notes.txt", MediaType: "text/plain", Size: int64(len(payload)), Status: files.BookmarkActive}},
	})
	if pickDone.Error != nil || savedBookmarkID != bookmarkID {
		t.Fatalf("pick failed: %+v", pickDone)
	}
	if settled := presentationCommand(t, rt1, Command{Kind: "complete", Connection: conn1, Instance: inst1, RequestID: "pick-ok"}); settled.Error != nil {
		t.Fatal(settled.Error)
	}

	listIssued := runAction(rt1, conn1, inst1, "list-1", "list")
	listDone := presentationCommand(t, rt1, Command{
		Kind: "file-result", Connection: conn1, Instance: inst1, RequestID: "list-ok", FileID: listIssued.FileID,
		FileResult: &FileResult{Status: EffectCompleted, Bookmarks: []files.Bookmark{
			{ID: bookmarkID, Name: "notes.txt", MediaType: "text/plain", Size: int64(len(payload)), Status: files.BookmarkActive},
		}},
	})
	if listDone.Error != nil || len(listed) != 1 || listed[0].ID != bookmarkID || listed[0].Status != files.BookmarkActive {
		t.Fatalf("list failed: %+v listed=%+v", listDone, listed)
	}
	if settled := presentationCommand(t, rt1, Command{Kind: "complete", Connection: conn1, Instance: inst1, RequestID: "list-ok"}); settled.Error != nil {
		t.Fatal(settled.Error)
	}

	// Simulate app restart: brand new Runtime and connection reusing savedBookmarkID.
	rt2, err := NewRuntime(buildApp(&reopenedData, &listed, &forgotten), RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conn2, inst2 := openAndroid(rt2)

	reopenIssued := runAction(rt2, conn2, inst2, "reopen-1", "reopen")
	// Completing before EOF must fail validation.
	early := presentationCommand(t, rt2, Command{
		Kind: "file-result", Connection: conn2, Instance: inst2, RequestID: "reopen-early", FileID: reopenIssued.FileID,
		FileResult: &FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive},
	})
	if early.Error == nil || early.Error.Code != "validation" {
		t.Fatalf("reopen completed before EOF: %+v", early)
	}
	dir := t.TempDir()
	if err := filebridge.BeginImport(reopenIssued.FileID, dir, "notes.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.WriteImport(reopenIssued.FileID, []byte(payload)); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.FinishImport(reopenIssued.FileID); err != nil {
		t.Fatal(err)
	}
	reopenDone := presentationCommand(t, rt2, Command{
		Kind: "file-result", Connection: conn2, Instance: inst2, RequestID: "reopen-ok", FileID: reopenIssued.FileID,
		FileResult: &FileResult{
			Status:      EffectCompleted,
			GrantStatus: files.BookmarkActive,
			Bookmark:    &files.Bookmark{ID: bookmarkID, Name: "notes.txt", MediaType: "text/plain", Size: int64(len(payload)), Status: files.BookmarkActive},
		},
	})
	if reopenDone.Error != nil || reopenedData != payload {
		t.Fatalf("reopen after restart failed: %+v data=%q", reopenDone, reopenedData)
	}
	if filebridge.Check(reopenIssued.FileID) == nil {
		t.Fatal("filebridge transfer survived reopen settlement")
	}
	if settled := presentationCommand(t, rt2, Command{Kind: "complete", Connection: conn2, Instance: inst2, RequestID: "reopen-ok"}); settled.Error != nil {
		t.Fatal(settled.Error)
	}

	// Forget bookmark.
	forgetIssued := runAction(rt2, conn2, inst2, "forget-1", "forget")
	forgetDone := presentationCommand(t, rt2, Command{
		Kind: "file-result", Connection: conn2, Instance: inst2, RequestID: "forget-ok", FileID: forgetIssued.FileID,
		FileResult: &FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkRevoked},
	})
	if forgetDone.Error != nil || !forgotten {
		t.Fatalf("forget failed: %+v", forgetDone)
	}
}

func TestBookmarkReopenRevokedAndExpiredReporting(t *testing.T) {
	const bookmarkID = "bm-fedcba9876543210fedcba9876543210"
	for _, tc := range []struct {
		name        string
		status      EffectStatus
		grantStatus files.BookmarkStatus
		tryCommit   bool
	}{
		{"revoked grant", EffectDenied, files.BookmarkRevoked, false},
		{"expired document", EffectFailed, files.BookmarkExpired, false},
		{"revoked cannot commit editor", EffectDenied, files.BookmarkRevoked, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got FileResult
			called := 0
			f, issued := openStreamFixture(t, false, FileRequest{
				ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 64},
			}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
				called++
				got = result
				if tc.tryCommit {
					return Result{ClearDraft: true}, nil
				}
				return Result{Announcement: "Grant " + string(result.GrantStatus)}, nil
			}, FileBookmarkOperation)
			if issued.Error != nil || issued.FileID == "" {
				t.Fatalf("reopen not issued: %+v", issued)
			}
			reply := f.send(f.result("res", FileResult{Status: tc.status, GrantStatus: tc.grantStatus}))
			if tc.tryCommit {
				if reply.Error == nil {
					t.Fatal("unsuccessful bookmark reopen was allowed to clear draft")
				}
				return
			}
			if reply.Error != nil || called != 1 || got.Status != tc.status || got.GrantStatus != tc.grantStatus || got.Handle != nil {
				t.Fatalf("unexpected revoked/expired reopen: reply=%+v called=%d got=%+v", reply, called, got)
			}
			if filebridge.Check(f.transfer) == nil {
				t.Fatal("unused filebridge transfer survived revoked/expired reopen")
			}
		})
	}
}

func TestBookmarkValidationRejectsMalformedOutcomesAndOversizedStreams(t *testing.T) {
	const bookmarkID = "bm-11112222333344445555666677778888"

	// Non-bookmark stream pick must reject bookmark metadata.
	stream := newStreamFixture(t, false, FileRequest{StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 16}}, nil)
	if reply := stream.send(stream.result("polluted", FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive})); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("non-bookmark task accepted bookmark field: %+v", reply)
	}

	// Oversized reopen stream is rejected by filebridge.
	// Release the transfer before TempDir removes its scratch file.
	dir := t.TempDir()
	reopen, issued := openStreamFixture(t, false, FileRequest{ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 4}}, nil, FileBookmarkOperation)
	if issued.Error != nil {
		t.Fatal(issued.Error)
	}
	if err := filebridge.BeginImport(reopen.transfer, dir, "doc.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.WriteImport(reopen.transfer, bytes.Repeat([]byte("a"), 5)); err == nil {
		t.Fatal("filebridge accepted bytes over reopen MaxBytes")
	}
	// Inline document rejected on bookmark task.
	if reply := reopen.send(reopen.result("inline", FileResult{Status: EffectCompleted, File: &files.Document{Name: "doc.txt", MediaType: "text/plain", Data: []byte("hi")}})); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("bookmark task accepted inline file: %+v", reply)
	}
	// Active grant on failed status rejected.
	if reply := reopen.send(reopen.result("bad-grant", FileResult{Status: EffectFailed, GrantStatus: files.BookmarkActive})); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("failed task accepted active grant: %+v", reply)
	}
	// Cancelled status with grantStatus rejected.
	if reply := reopen.send(reopen.result("bad-cancel", FileResult{Status: EffectCancelled, GrantStatus: files.BookmarkRevoked})); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("cancelled task accepted grant status: %+v", reply)
	}
	// Duplicate IDs and >32 entries rejected on ListBookmarks.
	list, listIssued := openStreamFixture(t, false, FileRequest{ListBookmarks: &files.ListBookmarks{}}, nil, FileBookmarkOperation)
	if listIssued.Error != nil {
		t.Fatal(listIssued.Error)
	}
	dup := []files.Bookmark{
		{ID: bookmarkID, Name: "a.txt", MediaType: "text/plain", Size: 1, Status: files.BookmarkActive},
		{ID: bookmarkID, Name: "b.txt", MediaType: "text/plain", Size: 1, Status: files.BookmarkActive},
	}
	if reply := list.send(list.result("dup", FileResult{Status: EffectCompleted, Bookmarks: dup})); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("duplicate bookmark IDs accepted: %+v", reply)
	}
	tooMany := make([]files.Bookmark, files.MaxBookmarks+1)
	for i := range tooMany {
		tooMany[i] = files.Bookmark{ID: fmt.Sprintf("bm-%032x", i), Name: "a.txt", MediaType: "text/plain", Size: 1}
	}
	if reply := list.send(list.result("too-many", FileResult{Status: EffectCompleted, Bookmarks: tooMany})); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("more than MaxBookmarks accepted: %+v", reply)
	}
	// Raw URI in bookmark ID rejected.
	if reply := list.send(list.result("raw-uri", FileResult{Status: EffectCompleted, Bookmarks: []files.Bookmark{{ID: "content://provider/doc/1", Name: "a.txt", MediaType: "text/plain", Size: 1}}})); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("raw URI bookmark ID accepted: %+v", reply)
	}
	// Handle never serialized into FileResult JSON.
	wire, err := json.Marshal(FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive, Handle: &files.Handle{}})
	if err != nil || strings.Contains(string(wire), "handle") || strings.Contains(string(wire), "Handle") {
		t.Fatalf("handle leaked into JSON: %s %v", wire, err)
	}
}

func TestBookmarkReopenHandleRevokedOnLockOrContinuationError(t *testing.T) {
	const bookmarkID = "bm-aaaa1111bbbb2222cccc3333dddd4444"
	entered, release := make(chan struct{}), make(chan struct{})
	var opened *files.Handle
	f, issued := openStreamFixture(t, true, FileRequest{
		ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 16},
	}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
		opened = result.Handle
		close(entered)
		<-release
		return Result{}, nil
	}, FileBookmarkOperation)
	if issued.Error != nil {
		t.Fatal(issued.Error)
	}
	f.importData("secret")
	done := make(chan Reply, 1)
	go func() {
		done <- f.send(f.result("done", FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive}))
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("reopen continuation did not start")
	}
	if reply := f.send(Command{Kind: "lock", Connection: f.connection}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	close(release)
	select {
	case reply := <-done:
		if reply.Error == nil || reply.Error.Code != "expired" {
			t.Fatalf("locked reopen settled: %+v", reply)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("locked reopen did not settle")
	}
	if _, err := opened.Open(); !errors.Is(err, files.ErrRevoked) {
		t.Fatalf("reopen handle survived screen lock: %v", err)
	}

	// Continuation error also closes the handle.
	var errHandle *files.Handle
	f2, issued2 := openStreamFixture(t, false, FileRequest{
		ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 16},
	}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
		errHandle = result.Handle
		return Result{}, errors.New("import failed")
	}, FileBookmarkOperation)
	if issued2.Error != nil {
		t.Fatal(issued2.Error)
	}
	f2.importData("abc")
	if reply := f2.send(f2.result("fail", FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive})); reply.Error == nil {
		t.Fatal("failed continuation succeeded")
	}
	if _, err := errHandle.Open(); !errors.Is(err, files.ErrRevoked) {
		t.Fatalf("reopen handle survived continuation failure: %v", err)
	}
}

func TestUIKitBookmarkAdmissionRefusalsAndInvalidOutcomes(t *testing.T) {
	const bookmarkID = "bm-2468ace02468ace02468ace02468ace0"
	const payload = "uikit persisted document snapshot"

	var picked files.Bookmark
	var reopened string
	var forgotten bool
	app, err := New("/docs", Route{
		Path: "/docs",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Docs", Text: "UIKit Bookmarks", Actions: []Action{
				{ID: "pick", Label: "Pick"},
				{ID: "reopen", Label: "Reopen"},
				{ID: "forget", Label: "Forget"},
			}}, nil
		},
		Actions: map[string]Handle{
			"pick": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "pick", PickBookmark: &files.PickBookmark{
					Title: "Choose document", Extensions: []string{".txt"}, MaxBytes: 1024,
				}}}, nil
			},
			"reopen": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "reopen", ReopenBookmark: &files.ReopenBookmark{
					BookmarkID: bookmarkID, MaxBytes: 1024,
				}}}, nil
			},
			"forget": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "forget", ForgetBookmark: &files.ForgetBookmark{
					BookmarkID: bookmarkID,
				}}}, nil
			},
		},
		Files: map[string]FileRespond{
			"pick": func(_ context.Context, _ Request, result FileResult) (Result, error) {
				if result.Bookmark != nil {
					picked = *result.Bookmark
				}
				return Result{Announcement: "Picked"}, nil
			},
			"reopen": func(_ context.Context, _ Request, result FileResult) (Result, error) {
				if result.Handle == nil {
					return Result{}, errors.New("missing handle")
				}
				defer result.Handle.Close()
				r, err := result.Handle.Open()
				if err != nil {
					return Result{}, err
				}
				defer r.Close()
				data, err := io.ReadAll(r)
				if err != nil {
					return Result{}, err
				}
				reopened = string(data)
				return Result{Announcement: "Reopened"}, nil
			},
			"forget": func(_ context.Context, _ Request, result FileResult) (Result, error) {
				if result.GrantStatus == files.BookmarkRevoked {
					forgotten = true
				}
				return Result{Announcement: "Forgotten"}, nil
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

	// Present refuses continuation and file-drop bookmark admissions on uikit.
	uikitSession := &runtimeSession{
		connection: "conn-uikit",
		contract: Contract{
			Version:  ProtocolVersion,
			Renderer: "uikit",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityFiles:      SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityFiles: {FileStreamOperation, FileMultiImportOperation, FileBookmarkOperation},
			},
		},
	}
	dropRev := uint64(1)
	for _, tc := range []struct {
		name   string
		record *runtimeAction
	}{
		{"continuation", &runtimeAction{resolves: "prior-task"}},
		{"file-drop", &runtimeAction{dropRevision: &dropRev}},
	} {
		req := &FileRequest{ID: "pick", PickBookmark: &files.PickBookmark{Title: "Choose", MaxBytes: 64}}
		reply := Reply{Version: ProtocolVersion, Response: &Response{Version: ProtocolVersion, Result: Result{Files: req}}}
		rt.presentFiles(uikitSession, tc.record, &reply)
		if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.FileID != "" || reply.Response.Files != nil {
			t.Fatalf("uikit presentFiles admitted %s bookmark: %+v", tc.name, reply)
		}
	}

	hello := presentationCommand(t, rt, Command{Kind: "hello", Hello: &Hello{
		Minimum:  1,
		Maximum:  1,
		Renderer: "uikit",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityFiles:      SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityFiles: {FileStreamOperation, FileMultiImportOperation, FileBookmarkOperation},
		},
	}})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	opened := presentationCommand(t, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/docs"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	runAction := func(reqID, action string) Reply {
		cmd := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: reqID, Action: action}
		if r := presentationCommand(t, rt, cmd); r.Error != nil {
			t.Fatalf("action %s: %+v", action, r.Error)
		}
		cmd.Kind = "complete"
		r := presentationCommand(t, rt, cmd)
		if r.Error != nil || r.FileID == "" {
			t.Fatalf("complete %s: %+v", action, r)
		}
		t.Cleanup(func() { filebridge.Release(r.FileID) })
		return r
	}

	pickIssued := runAction("uikit-pick-1", "pick")
	// Reject forged OS path in bookmark ID and oversized bookmark before accepting valid result.
	for _, bad := range []struct {
		reqID  string
		result FileResult
		code   string
	}{
		{"forged-path", FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &files.Bookmark{ID: "/var/mobile/doc.txt", Name: "doc.txt", MediaType: "text/plain", Size: 5}}, "validation"},
		{"forged-list", FileResult{Status: EffectCompleted, Bookmarks: []files.Bookmark{{ID: bookmarkID, Name: "doc.txt", MediaType: "text/plain", Size: 5}}}, "invalid_request"},
		{"oversized", FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &files.Bookmark{ID: bookmarkID, Name: "doc.txt", MediaType: "text/plain", Size: 2048}}, "validation"},
	} {
		r := presentationCommand(t, rt, Command{
			Kind: "file-result", Connection: hello.Connection, Instance: opened.Instance,
			RequestID: bad.reqID, FileID: pickIssued.FileID, FileResult: &bad.result,
		})
		if r.Error == nil || r.Error.Code != bad.code {
			t.Fatalf("uikit %s accepted: %+v", bad.reqID, r)
		}
	}
	pickOK := presentationCommand(t, rt, Command{
		Kind: "file-result", Connection: hello.Connection, Instance: opened.Instance,
		RequestID: "uikit-pick-ok", FileID: pickIssued.FileID,
		FileResult: &FileResult{
			Status: EffectCompleted, GrantStatus: files.BookmarkActive,
			Bookmark: &files.Bookmark{ID: bookmarkID, Name: "note.txt", MediaType: "text/plain", Size: int64(len(payload)), Status: files.BookmarkActive},
		},
	})
	if pickOK.Error != nil || picked.ID != bookmarkID {
		t.Fatalf("uikit pick failed: %+v picked=%+v", pickOK, picked)
	}
	if s := presentationCommand(t, rt, Command{Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "uikit-pick-ok"}); s.Error != nil {
		t.Fatal(s.Error)
	}

	reopenIssued := runAction("uikit-reopen-1", "reopen")
	dir := t.TempDir()
	if err := filebridge.BeginImport(reopenIssued.FileID, dir, "note.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.WriteImport(reopenIssued.FileID, []byte(payload)); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.FinishImport(reopenIssued.FileID); err != nil {
		t.Fatal(err)
	}
	// Reject mismatched bookmark ID on reopen completion.
	badID := presentationCommand(t, rt, Command{
		Kind: "file-result", Connection: hello.Connection, Instance: opened.Instance,
		RequestID: "uikit-reopen-bad-id", FileID: reopenIssued.FileID,
		FileResult: &FileResult{
			Status: EffectCompleted, GrantStatus: files.BookmarkActive,
			Bookmark: &files.Bookmark{ID: "bm-00000000000000000000000000000000", Name: "note.txt", MediaType: "text/plain", Size: int64(len(payload)), Status: files.BookmarkActive},
		},
	})
	if badID.Error == nil || badID.Error.Code != "validation" {
		t.Fatalf("mismatched reopen ID accepted: %+v", badID)
	}
	reopenOK := presentationCommand(t, rt, Command{
		Kind: "file-result", Connection: hello.Connection, Instance: opened.Instance,
		RequestID: "uikit-reopen-ok", FileID: reopenIssued.FileID,
		FileResult: &FileResult{
			Status: EffectCompleted, GrantStatus: files.BookmarkActive,
			Bookmark: &files.Bookmark{ID: bookmarkID, Name: "note.txt", MediaType: "text/plain", Size: int64(len(payload)), Status: files.BookmarkActive},
		},
	})
	if reopenOK.Error != nil || reopened != payload {
		t.Fatalf("uikit reopen failed: %+v reopened=%q", reopenOK, reopened)
	}
	if s := presentationCommand(t, rt, Command{Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "uikit-reopen-ok"}); s.Error != nil {
		t.Fatal(s.Error)
	}

	forgetIssued := runAction("uikit-forget-1", "forget")
	forgetOK := presentationCommand(t, rt, Command{
		Kind: "file-result", Connection: hello.Connection, Instance: opened.Instance,
		RequestID: "uikit-forget-ok", FileID: forgetIssued.FileID,
		FileResult: &FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkRevoked},
	})
	if forgetOK.Error != nil || !forgotten {
		t.Fatalf("uikit forget failed: %+v", forgetOK)
	}
}
