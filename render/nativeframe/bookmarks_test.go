package nativeframe

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func TestHelloAdvertisesBookmarksOnlyWhenWired(t *testing.T) {
	for _, tc := range []struct {
		name      string
		surface   Surface
		files     nativeui.Support
		bookmarks bool
		want      bool
	}{
		{"wired stream surface", &streamRecorder{}, nativeui.SupportAvailable, true, true},
		{"unwired flag", &streamRecorder{}, nativeui.SupportAvailable, false, false},
		{"files unavailable", &streamRecorder{}, nativeui.SupportUnavailable, true, false},
		{"files fallback", &streamRecorder{}, nativeui.SupportFallback, true, false},
		{"plain surface", &recorder{}, nativeui.SupportAvailable, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := framefixture.New(t)
			var hello *nativeui.Hello
			app := appOf(f)
			app.Command = func(payload string) (string, error) {
				var command nativeui.Command
				if err := json.Unmarshal([]byte(payload), &command); err != nil {
					t.Fatal(err)
				}
				if command.Kind == "hello" {
					hello = command.Hello
				}
				return f.Command(payload)
			}
			renderer := testRenderer
			renderer.Bookmarks = tc.bookmarks
			renderer.Capabilities = maps.Clone(renderer.Capabilities)
			if tc.files != nativeui.SupportUnavailable {
				renderer.Capabilities[nativeui.CapabilityFiles] = tc.files
			}
			NewController(renderer, app, tc.surface, inline).Start(t.TempDir())
			if hello == nil {
				t.Fatal("no hello was sent")
			}
			advertised := slices.Contains(hello.Operations[nativeui.CapabilityFiles], nativeui.FileBookmarkOperation)
			if advertised != tc.want {
				t.Fatalf("bookmarks advertised = %t, want %t: %+v", advertised, tc.want, hello.Operations)
			}
		})
	}
}

func TestHelloDowngradesLegacyBookmarkOperation(t *testing.T) {
	ui, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Home", Text: "OK"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var seenOps [][]string
	app := App{
		Name: "Legacy", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" && cmd.Hello != nil {
				ops := slices.Clone(cmd.Hello.Operations[nativeui.CapabilityFiles])
				seenOps = append(seenOps, ops)
				if slices.Contains(ops, nativeui.FileBookmarkOperation) {
					raw, _ := json.Marshal(nativeui.Reply{
						Version: nativeui.ProtocolVersion,
						Error:   &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid operation for capability "files/v1"`},
					})
					return string(raw), nil
				}
			}
			return rt.CommandJSON(t.Context(), payload)
		},
	}

	r := testRenderer
	r.Bookmarks = true
	r.MultiFilePick = true
	r.Capabilities = maps.Clone(testRenderer.Capabilities)
	r.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	surface := &streamRecorder{}
	c := NewController(r, app, surface, inline)
	c.Start(t.TempDir())
	if !c.Started() || len(surface.alerts) != 0 || len(seenOps) != 2 {
		t.Fatalf("started=%v alerts=%v seenOps=%v", c.Started(), surface.alerts, seenOps)
	}
	if !slices.Equal(seenOps[0], []string{nativeui.FileStreamOperation, nativeui.FileMultiImportOperation, nativeui.FileBookmarkOperation}) ||
		!slices.Equal(seenOps[1], []string{nativeui.FileStreamOperation, nativeui.FileMultiImportOperation}) {
		t.Fatalf("unexpected hello downgrade sequence: %v", seenOps)
	}
	if c.renderer.Bookmarks {
		t.Fatal("controller kept Bookmarks enabled after legacy downgrade")
	}
}

func TestControllerBookmarkLifecyclePreservesDraft(t *testing.T) {
	const bookmarkID = "bm-0123456789abcdef0123456789abcdef"
	scratch := t.TempDir()
	var pickedID, reopenedBody string
	var listed []files.Bookmark
	var revokedStatus files.BookmarkStatus
	var forgotten bool

	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Docs",
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
				}},
				Actions: []nativeui.Action{
					{ID: "pick", Label: "Pick"},
					{ID: "list", Label: "List"},
					{ID: "reopen", Label: "Reopen"},
					{ID: "reopen-revoked", Label: "Reopen revoked"},
					{ID: "forget", Label: "Forget"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick", PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64}}}, nil
			},
			"list": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "list", ListBookmarks: &files.ListBookmarks{}}}, nil
			},
			"reopen": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "reopen", ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 64}}}, nil
			},
			"reopen-revoked": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "reopen-revoked", ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 64}}}, nil
			},
			"forget": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "forget", ForgetBookmark: &files.ForgetBookmark{BookmarkID: bookmarkID}}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"pick": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				pickedID = result.Bookmark.ID
				return nativeui.Result{Announcement: "Pinned"}, nil
			},
			"list": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				listed = result.Bookmarks
				return nativeui.Result{Announcement: "Listed"}, nil
			},
			"reopen": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				defer result.Handle.Close()
				r, err := result.Handle.Open()
				if err != nil {
					return nativeui.Result{}, err
				}
				data, err := io.ReadAll(r)
				_ = r.Close()
				if err != nil {
					return nativeui.Result{}, err
				}
				reopenedBody = string(data)
				return nativeui.Result{Announcement: "Reopened"}, nil
			},
			"reopen-revoked": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				revokedStatus = result.GrantStatus
				return nativeui.Result{Announcement: "Revoked"}, nil
			},
			"forget": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				forgotten = result.GrantStatus == files.BookmarkRevoked
				return nativeui.Result{Announcement: "Forgotten"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	bound := bindFileTestApp(t, app)
	step := 0
	surface := &streamRecorder{outcome: func(id string) nativeui.FileResult {
		step++
		switch step {
		case 1:
			return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &files.Bookmark{ID: bookmarkID, Name: "note.txt", MediaType: "text/plain", Size: 5, Status: files.BookmarkActive}}
		case 2:
			return nativeui.FileResult{Status: nativeui.EffectCompleted, Bookmarks: []files.Bookmark{{ID: bookmarkID, Name: "note.txt", MediaType: "text/plain", Size: 5, Status: files.BookmarkActive}}}
		case 3:
			if err := filebridge.BeginImport(id, scratch, "note.txt", "text/plain"); err != nil {
				t.Fatal(err)
			}
			if err := filebridge.WriteImport(id, []byte("hello")); err != nil {
				t.Fatal(err)
			}
			if err := filebridge.FinishImport(id); err != nil {
				t.Fatal(err)
			}
			return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &files.Bookmark{ID: bookmarkID, Name: "note.txt", MediaType: "text/plain", Size: 5, Status: files.BookmarkActive}}
		case 4:
			return nativeui.FileResult{Status: nativeui.EffectDenied, GrantStatus: files.BookmarkRevoked}
		default:
			return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkRevoked}
		}
	}}

	renderer := testRenderer
	renderer.Bookmarks = true
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	c := NewController(renderer, bound.App, surface, inline)
	c.Start(t.TempDir())
	if !c.Started() {
		t.Fatal("controller did not start")
	}
	c.Edit(0, "body", "unsaved draft")
	for _, action := range []string{"pick", "list", "reopen", "reopen-revoked", "forget"} {
		c.Action(0, action)
		state, ok := c.State(0)
		if !ok || !state.Dirty || state.Values["body"] != "unsaved draft" {
			t.Fatalf("bookmark action %s disturbed draft: %+v", action, state)
		}
	}
	if pickedID != bookmarkID || len(listed) != 1 || reopenedBody != "hello" || revokedStatus != files.BookmarkRevoked || !forgotten {
		t.Fatalf("unexpected bookmark outcomes: picked=%q listed=%+v body=%q revoked=%q forgotten=%t", pickedID, listed, reopenedBody, revokedStatus, forgotten)
	}
}
