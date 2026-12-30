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

func bookmarkHello(renderer string, support Support, ops ...string) Hello {
	h := Hello{
		Minimum: 1, Maximum: 1, Renderer: renderer,
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: support,
		},
	}
	if len(ops) > 0 {
		h.Operations = map[Capability][]string{CapabilityFiles: ops}
	}
	return h
}

func runFileAction(t *testing.T, rt *Runtime, conn, inst, reqID, action string) Reply {
	t.Helper()
	cmd := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: reqID, Action: action}
	if r := presentationCommand(t, rt, cmd); r.Error != nil {
		t.Fatalf("action %s: %+v", action, r.Error)
	}
	cmd.Kind = "complete"
	r := presentationCommand(t, rt, cmd)
	if r.FileID != "" {
		t.Cleanup(func() { filebridge.Release(r.FileID) })
	}
	return r
}

func importBookmarkBytes(t *testing.T, fileID, name, payload string) {
	t.Helper()
	if err := filebridge.BeginImport(fileID, t.TempDir(), name, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.WriteImport(fileID, []byte(payload)); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.FinishImport(fileID); err != nil {
		t.Fatal(err)
	}
}

func readBookmarkHandle(h *files.Handle) (string, error) {
	defer h.Close()
	r, err := h.Open()
	if err != nil {
		return "", err
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	return string(data), err
}

func TestBookmarkProtocolRequiresStreamedFiles(t *testing.T) {
	if _, err := Negotiate(bookmarkHello("android", SupportAvailable, FileBookmarkOperation)); err == nil {
		t.Fatal("bookmarks without stream was accepted")
	}
	if _, err := Negotiate(bookmarkHello("android", SupportFallback, FileStreamOperation, FileBookmarkOperation)); err == nil {
		t.Fatal("bookmarks with fallback files capability was accepted")
	}
	contract, err := Negotiate(bookmarkHello("android", SupportAvailable, FileStreamOperation, FileBookmarkOperation))
	if err != nil {
		t.Fatalf("valid bookmarks contract rejected: %v", err)
	}
	if contract.OperationSupport(CapabilityFiles, FileBookmarkOperation) != SupportAvailable {
		t.Fatalf("OperationSupport(files/v1, bookmarks) = %q", contract.OperationSupport(CapabilityFiles, FileBookmarkOperation))
	}
}

func TestBookmarkAdmissionAndRendererGate(t *testing.T) {
	const id = "bm-0123456789abcdef0123456789abcdef"
	both := []string{FileStreamOperation, FileBookmarkOperation}
	streamOnly := []string{FileStreamOperation}
	for _, tc := range []struct {
		name, renderer string
		ops            []string
		want           bool
	}{
		{"android with bookmarks", "android", both, true},
		{"android stream only", "android", streamOnly, false},
		{"android no operations", "android", nil, false},
		{"win32 with bookmarks", "win32", both, true},
		{"win32 stream only", "win32", streamOnly, false},
		{"win32 no operations", "win32", nil, false},
		{"gpu with bookmarks", "gpu", both, true},
		{"gpu stream only", "gpu", streamOnly, false},
		{"gpu no operations", "gpu", nil, false},
		{"appkit with bookmarks", "appkit", both, true},
		{"appkit stream only", "appkit", streamOnly, false},
		{"appkit no operations", "appkit", nil, false},
		{"uikit with bookmarks", "uikit", both, true},
		{"uikit stream only", "uikit", streamOnly, false},
		{"uikit no operations", "uikit", nil, false},
		{"gtk with bookmarks", "gtk", both, false},
		{"webview with bookmarks", "webview", both, false},
		{"tui with bookmarks", "tui", both, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := bookmarkHello(tc.renderer, SupportAvailable, tc.ops...)
			rt, conn, inst := openClipApp(t, Route{
				Path: "/docs",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Docs", Text: "Bookmarks", Actions: []Action{{ID: "reopen", Label: "Reopen"}}}, nil
				},
				Actions: map[string]Handle{
					"reopen": func(context.Context, Request) (Result, error) {
						return Result{Files: &FileRequest{ID: "reopen", ReopenBookmark: &files.ReopenBookmark{BookmarkID: id, MaxBytes: 128}}}, nil
					},
				},
				Files: map[string]FileRespond{"reopen": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }},
			}, RuntimeOptions{}, &h)
			completed := runFileAction(t, rt, conn, inst, "reopen-1", "reopen")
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
				Actions: map[string]Handle{"list": func(context.Context, Request) (Result, error) {
					return Result{Files: request, ClearDraft: tc.clear}, nil
				}},
				Files: map[string]FileRespond{"list": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }},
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
			if _, err := app.commandResult(t.Context(), route, Result{Files: request}, nil, false); err == nil ||
				err.Error() != "nativeui: document bookmarks require an explicit action that preserves the editor" {
				t.Fatalf("non-explicit continuation bookmark was not refused: %v", err)
			}
		})
	}

	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Docs", Text: "Saved", Actions: []Action{{ID: "list", Label: "List"}}}, nil
		},
		Actions: map[string]Handle{"list": func(context.Context, Request) (Result, error) { return Result{Files: request}, nil }},
		Files:   map[string]FileRespond{"list": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }},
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
			Version: ProtocolVersion, Renderer: "android",
			Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable},
			Operations:   map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileBookmarkOperation}},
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

	savedBookmarkID := ""
	var reopenedData string
	var listed []files.Bookmark
	var forgotten bool

	openSession := func() (*Runtime, string, string) {
		h := bookmarkHello("android", SupportAvailable, FileStreamOperation, FileBookmarkOperation)
		return openClipApp(t, Route{
			Path: "/docs",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Docs", Text: "Bookmarks", Actions: []Action{
					{ID: "pick", Label: "Pick bookmark"}, {ID: "list", Label: "List bookmarks"},
					{ID: "reopen", Label: "Reopen bookmark"}, {ID: "forget", Label: "Forget bookmark"},
				}}, nil
			},
			Actions: map[string]Handle{
				"pick": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "pick", PickBookmark: &files.PickBookmark{Title: "Pin report", Extensions: []string{".txt"}, MaxBytes: 1024}}}, nil
				},
				"list": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "list", ListBookmarks: &files.ListBookmarks{}}}, nil
				},
				"reopen": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "reopen", ReopenBookmark: &files.ReopenBookmark{BookmarkID: savedBookmarkID, MaxBytes: 1024}}}, nil
				},
				"forget": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "forget", ForgetBookmark: &files.ForgetBookmark{BookmarkID: savedBookmarkID}}}, nil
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
					listed = result.Bookmarks
					return Result{Announcement: fmt.Sprintf("%d bookmarks", len(result.Bookmarks))}, nil
				},
				"reopen": func(_ context.Context, _ Request, result FileResult) (Result, error) {
					if result.Status != EffectCompleted || result.Handle == nil || result.GrantStatus != files.BookmarkActive {
						t.Fatalf("unexpected reopen result: %+v", result)
					}
					data, err := readBookmarkHandle(result.Handle)
					if err != nil {
						return Result{}, err
					}
					reopenedData = data
					return Result{Announcement: "Opened " + result.Handle.Info().Name}, nil
				},
				"forget": func(_ context.Context, _ Request, result FileResult) (Result, error) {
					if result.Status != EffectCompleted || result.GrantStatus != files.BookmarkRevoked {
						t.Fatalf("unexpected forget result: %+v", result)
					}
					forgotten = true
					return Result{Announcement: "Bookmark forgotten"}, nil
				},
			},
		}, RuntimeOptions{}, &h)
	}
	sendResult := func(rt *Runtime, conn, inst, reqID, fileID string, res FileResult) Reply {
		return presentationCommand(t, rt, Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: reqID, FileID: fileID, FileResult: &res})
	}
	mustComplete := func(rt *Runtime, conn, inst, reqID string) {
		if s := presentationCommand(t, rt, Command{Kind: "complete", Connection: conn, Instance: inst, RequestID: reqID}); s.Error != nil {
			t.Fatal(s.Error)
		}
	}

	rt1, conn1, inst1 := openSession()
	picked := runFileAction(t, rt1, conn1, inst1, "pick-1", "pick")
	if picked.Error != nil {
		t.Fatalf("complete pick: %+v", picked.Error)
	}
	if badExt := sendResult(rt1, conn1, inst1, "pick-bad", picked.FileID, FileResult{Status: EffectCompleted, Bookmark: &files.Bookmark{ID: bookmarkID, Name: "bad.bin", MediaType: "application/octet-stream", Size: 10}}); badExt.Error == nil || badExt.Error.Code != "validation" {
		t.Fatalf("wrong extension bookmark accepted: %+v", badExt)
	}
	bm := files.Bookmark{ID: bookmarkID, Name: "notes.txt", MediaType: "text/plain", Size: int64(len(payload)), Status: files.BookmarkActive}
	if pickDone := sendResult(rt1, conn1, inst1, "pick-ok", picked.FileID, FileResult{Status: EffectCompleted, Bookmark: &bm}); pickDone.Error != nil || savedBookmarkID != bookmarkID {
		t.Fatalf("pick failed: %+v", pickDone)
	}
	mustComplete(rt1, conn1, inst1, "pick-ok")

	listIssued := runFileAction(t, rt1, conn1, inst1, "list-1", "list")
	if listDone := sendResult(rt1, conn1, inst1, "list-ok", listIssued.FileID, FileResult{Status: EffectCompleted, Bookmarks: []files.Bookmark{bm}}); listDone.Error != nil || len(listed) != 1 || listed[0].ID != bookmarkID || listed[0].Status != files.BookmarkActive {
		t.Fatalf("list failed: %+v listed=%+v", listDone, listed)
	}
	mustComplete(rt1, conn1, inst1, "list-ok")

	// Simulate app restart reusing savedBookmarkID.
	rt2, conn2, inst2 := openSession()
	reopenIssued := runFileAction(t, rt2, conn2, inst2, "reopen-1", "reopen")
	if early := sendResult(rt2, conn2, inst2, "reopen-early", reopenIssued.FileID, FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive}); early.Error == nil || early.Error.Code != "validation" {
		t.Fatalf("reopen completed before EOF: %+v", early)
	}
	importBookmarkBytes(t, reopenIssued.FileID, "notes.txt", payload)
	if reopenDone := sendResult(rt2, conn2, inst2, "reopen-ok", reopenIssued.FileID, FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &bm}); reopenDone.Error != nil || reopenedData != payload {
		t.Fatalf("reopen after restart failed: %+v data=%q", reopenDone, reopenedData)
	}
	if filebridge.Check(reopenIssued.FileID) == nil {
		t.Fatal("filebridge transfer survived reopen settlement")
	}
	mustComplete(rt2, conn2, inst2, "reopen-ok")

	forgetIssued := runFileAction(t, rt2, conn2, inst2, "forget-1", "forget")
	if forgetDone := sendResult(rt2, conn2, inst2, "forget-ok", forgetIssued.FileID, FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkRevoked}); forgetDone.Error != nil || !forgotten {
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
			f, issued := openStreamFixture(t, false, FileRequest{ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 64}}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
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

	stream := newStreamFixture(t, false, FileRequest{StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 16}}, nil)
	if reply := stream.send(stream.result("polluted", FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive})); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("non-bookmark task accepted bookmark field: %+v", reply)
	}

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
	for _, tc := range []struct {
		id  string
		res FileResult
	}{
		{"inline", FileResult{Status: EffectCompleted, File: &files.Document{Name: "doc.txt", MediaType: "text/plain", Data: []byte("hi")}}},
		{"bad-grant", FileResult{Status: EffectFailed, GrantStatus: files.BookmarkActive}},
		{"bad-cancel", FileResult{Status: EffectCancelled, GrantStatus: files.BookmarkRevoked}},
	} {
		if reply := reopen.send(reopen.result(tc.id, tc.res)); reply.Error == nil || reply.Error.Code != "invalid_request" {
			t.Fatalf("%s accepted: %+v", tc.id, reply)
		}
	}

	list, listIssued := openStreamFixture(t, false, FileRequest{ListBookmarks: &files.ListBookmarks{}}, nil, FileBookmarkOperation)
	if listIssued.Error != nil {
		t.Fatal(listIssued.Error)
	}
	tooMany := make([]files.Bookmark, files.MaxBookmarks+1)
	for i := range tooMany {
		tooMany[i] = files.Bookmark{ID: fmt.Sprintf("bm-%032x", i), Name: "a.txt", MediaType: "text/plain", Size: 1}
	}
	for _, tc := range []struct {
		id  string
		bms []files.Bookmark
	}{
		{"dup", []files.Bookmark{
			{ID: bookmarkID, Name: "a.txt", MediaType: "text/plain", Size: 1, Status: files.BookmarkActive},
			{ID: bookmarkID, Name: "b.txt", MediaType: "text/plain", Size: 1, Status: files.BookmarkActive},
		}},
		{"too-many", tooMany},
		{"raw-uri", []files.Bookmark{{ID: "content://provider/doc/1", Name: "a.txt", MediaType: "text/plain", Size: 1}}},
	} {
		if reply := list.send(list.result(tc.id, FileResult{Status: EffectCompleted, Bookmarks: tc.bms})); reply.Error == nil || reply.Error.Code != "validation" {
			t.Fatalf("%s accepted: %+v", tc.id, reply)
		}
	}
	wire, err := json.Marshal(FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive, Handle: &files.Handle{}})
	if err != nil || strings.Contains(string(wire), "handle") || strings.Contains(string(wire), "Handle") {
		t.Fatalf("handle leaked into JSON: %s %v", wire, err)
	}
}

func TestBookmarkReopenHandleRevokedOnLockOrContinuationError(t *testing.T) {
	const bookmarkID = "bm-aaaa1111bbbb2222cccc3333dddd4444"
	entered, release := make(chan struct{}), make(chan struct{})
	var opened *files.Handle
	f, issued := openStreamFixture(t, true, FileRequest{ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 16}}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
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

	var errHandle *files.Handle
	f2, issued2 := openStreamFixture(t, false, FileRequest{ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 16}}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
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
	h := bookmarkHello("uikit", SupportAvailable, FileStreamOperation, FileMultiImportOperation, FileBookmarkOperation)
	rt, conn, inst := openClipApp(t, Route{
		Path: "/docs",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Docs", Text: "UIKit Bookmarks", Actions: []Action{
				{ID: "pick", Label: "Pick"}, {ID: "reopen", Label: "Reopen"}, {ID: "forget", Label: "Forget"},
			}}, nil
		},
		Actions: map[string]Handle{
			"pick": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "pick", PickBookmark: &files.PickBookmark{Title: "Choose document", Extensions: []string{".txt"}, MaxBytes: 1024}}}, nil
			},
			"reopen": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "reopen", ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 1024}}}, nil
			},
			"forget": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "forget", ForgetBookmark: &files.ForgetBookmark{BookmarkID: bookmarkID}}}, nil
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
				data, err := readBookmarkHandle(result.Handle)
				if err != nil {
					return Result{}, err
				}
				reopened = data
				return Result{Announcement: "Reopened"}, nil
			},
			"forget": func(_ context.Context, _ Request, result FileResult) (Result, error) {
				if result.GrantStatus == files.BookmarkRevoked {
					forgotten = true
				}
				return Result{Announcement: "Forgotten"}, nil
			},
		},
	}, RuntimeOptions{}, &h)

	uikitSession := &runtimeSession{
		connection: "conn-uikit",
		contract: Contract{
			Version: ProtocolVersion, Renderer: "uikit",
			Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable},
			Operations:   map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileMultiImportOperation, FileBookmarkOperation}},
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

	sendResult := func(reqID, fileID string, res FileResult) Reply {
		return presentationCommand(t, rt, Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: reqID, FileID: fileID, FileResult: &res})
	}
	mustRun := func(reqID, action string) Reply {
		r := runFileAction(t, rt, conn, inst, reqID, action)
		if r.Error != nil || r.FileID == "" {
			t.Fatalf("complete %s: %+v", action, r)
		}
		return r
	}

	pickIssued := mustRun("uikit-pick-1", "pick")
	for _, bad := range []struct {
		reqID  string
		result FileResult
		code   string
	}{
		{"forged-path", FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &files.Bookmark{ID: "/var/mobile/doc.txt", Name: "doc.txt", MediaType: "text/plain", Size: 5}}, "validation"},
		{"forged-list", FileResult{Status: EffectCompleted, Bookmarks: []files.Bookmark{{ID: bookmarkID, Name: "doc.txt", MediaType: "text/plain", Size: 5}}}, "invalid_request"},
		{"oversized", FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &files.Bookmark{ID: bookmarkID, Name: "doc.txt", MediaType: "text/plain", Size: 2048}}, "validation"},
	} {
		if r := sendResult(bad.reqID, pickIssued.FileID, bad.result); r.Error == nil || r.Error.Code != bad.code {
			t.Fatalf("uikit %s accepted: %+v", bad.reqID, r)
		}
	}
	bm := files.Bookmark{ID: bookmarkID, Name: "note.txt", MediaType: "text/plain", Size: int64(len(payload)), Status: files.BookmarkActive}
	if pickOK := sendResult("uikit-pick-ok", pickIssued.FileID, FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &bm}); pickOK.Error != nil || picked.ID != bookmarkID {
		t.Fatalf("uikit pick failed: %+v picked=%+v", pickOK, picked)
	}
	if s := presentationCommand(t, rt, Command{Kind: "complete", Connection: conn, Instance: inst, RequestID: "uikit-pick-ok"}); s.Error != nil {
		t.Fatal(s.Error)
	}

	reopenIssued := mustRun("uikit-reopen-1", "reopen")
	importBookmarkBytes(t, reopenIssued.FileID, "note.txt", payload)
	wrongBM := bm
	wrongBM.ID = "bm-00000000000000000000000000000000"
	if badID := sendResult("uikit-reopen-bad-id", reopenIssued.FileID, FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &wrongBM}); badID.Error == nil || badID.Error.Code != "validation" {
		t.Fatalf("mismatched reopen ID accepted: %+v", badID)
	}
	if reopenOK := sendResult("uikit-reopen-ok", reopenIssued.FileID, FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &bm}); reopenOK.Error != nil || reopened != payload {
		t.Fatalf("uikit reopen failed: %+v reopened=%q", reopenOK, reopened)
	}
	if s := presentationCommand(t, rt, Command{Kind: "complete", Connection: conn, Instance: inst, RequestID: "uikit-reopen-ok"}); s.Error != nil {
		t.Fatal(s.Error)
	}

	forgetIssued := mustRun("uikit-forget-1", "forget")
	if forgetOK := sendResult("uikit-forget-ok", forgetIssued.FileID, FileResult{Status: EffectCompleted, GrantStatus: files.BookmarkRevoked}); forgetOK.Error != nil || !forgotten {
		t.Fatalf("uikit forget failed: %+v", forgetOK)
	}
}
