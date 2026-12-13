package nativeui

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func testMediaMP4Bytes() []byte {
	buf := make([]byte, 24)
	binary.BigEndian.PutUint32(buf[0:4], 24)
	copy(buf[4:8], "ftyp")
	copy(buf[8:12], "isom")
	copy(buf[16:20], "isom")
	copy(buf[20:24], "mp42")
	return buf
}

func testMediaJPEGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMediaPickNegotiationAndAdmission(t *testing.T) {
	ctx := t.Context()

	// 1. Negotiate rejects pick-media without files/v1 stream (on android and uikit) and unknown photos/v1 operations.
	for _, renderer := range []string{"android", "uikit"} {
		if _, err := Negotiate(Hello{
			Minimum: 1, Maximum: 1, Renderer: renderer,
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
				CapabilityPhotos: SupportAvailable, CapabilityFiles: SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityPhotos: {photos.Save, photos.PickMedia},
			},
		}); err == nil {
			t.Fatalf("%s negotiated pick-media without files/v1 stream", renderer)
		}
		if _, err := Negotiate(Hello{
			Minimum: 1, Maximum: 1, Renderer: renderer,
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
				CapabilityPhotos: SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityPhotos: {"bogus-op"},
			},
		}); err == nil {
			t.Fatalf("%s negotiated unknown photos/v1 operation", renderer)
		}
	}

	pickReq := &photos.MediaPickRequest{
		Title:             "Choose photos and videos",
		Kinds:             []photos.MediaKind{photos.MediaPhoto, photos.MediaVideo},
		MaxItems:          4,
		MaxItemBytes:      1 << 20,
		MaxTotalBytes:     4 << 20,
		MaxImageDimension: 512,
	}

	for _, tc := range []struct {
		name       string
		renderer   string
		photoOps   []string
		fileOps    []string
		wantAdmit  bool
		wantLibErr bool
	}{
		{
			name:       "android save+pick-media with stream admits media pick and refuses library",
			renderer:   "android",
			photoOps:   []string{photos.Save, photos.PickMedia},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  true,
			wantLibErr: true,
		},
		{
			name:       "android library+save+pick-media admits both",
			renderer:   "android",
			photoOps:   []string{photos.PickLibrary, photos.Save, photos.PickMedia},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  true,
			wantLibErr: false,
		},
		{
			name:       "android save-only refuses media pick",
			renderer:   "android",
			photoOps:   []string{photos.Save},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  false,
			wantLibErr: true,
		},
		{
			name:       "uikit pick-media alone with stream admits media pick and refuses library",
			renderer:   "uikit",
			photoOps:   []string{photos.PickMedia},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  true,
			wantLibErr: true,
		},
		{
			name:       "uikit library+pick-media with stream admits both",
			renderer:   "uikit",
			photoOps:   []string{photos.PickLibrary, photos.PickMedia},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  true,
			wantLibErr: false,
		},
		{
			name:       "uikit library+save+pick-media with stream admits both",
			renderer:   "uikit",
			photoOps:   []string{photos.PickLibrary, photos.Save, photos.PickMedia},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  true,
			wantLibErr: false,
		},
		{
			name:       "uikit library-only with stream refuses media pick and admits library",
			renderer:   "uikit",
			photoOps:   []string{photos.PickLibrary},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  false,
			wantLibErr: false,
		},
		{
			name:       "uikit without photos operations refuses media pick and admits legacy library",
			renderer:   "uikit",
			photoOps:   nil,
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  false,
			wantLibErr: false,
		},
		{
			name:       "webview refuses media pick even if advertised",
			renderer:   "webview",
			photoOps:   []string{photos.PickMedia},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  false,
			wantLibErr: true,
		},
		{
			name:       "appkit refuses media pick even if advertised",
			renderer:   "appkit",
			photoOps:   []string{photos.PickMedia},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  false,
			wantLibErr: true,
		},
		{
			name:       "win32 refuses media pick even if advertised",
			renderer:   "win32",
			photoOps:   []string{photos.PickMedia},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  false,
			wantLibErr: true,
		},
		{
			name:       "gtk refuses media pick even if advertised",
			renderer:   "gtk",
			photoOps:   []string{photos.PickMedia},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  false,
			wantLibErr: true,
		},
		{
			name:       "gpu refuses media pick even if advertised",
			renderer:   "gpu",
			photoOps:   []string{photos.PickMedia},
			fileOps:    []string{FileStreamOperation},
			wantAdmit:  false,
			wantLibErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/media", Route{
				Path: "/media",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title: "Media", Text: "Pick media",
						Actions: []Action{
							{ID: "pick-media", Label: "Pick media"},
							{ID: "pick-library", Label: "Pick photo"},
						},
					}, nil
				},
				Actions: map[string]Handle{
					"pick-media": func(context.Context, Request) (Result, error) {
						return Result{Files: &FileRequest{ID: "media", MediaPick: pickReq}}, nil
					},
					"pick-library": func(context.Context, Request) (Result, error) {
						return Result{Files: &FileRequest{ID: "photo", Photo: &photos.Request{Title: "Choose", Source: photos.Library, MaxBytes: files.MaxBytes, MaxDimension: 16}}}, nil
					},
				},
				Files: map[string]FileRespond{
					"media": func(context.Context, Request, FileResult) (Result, error) {
						return Result{Announcement: "Imported"}, nil
					},
					"photo": func(context.Context, Request, FileResult) (Result, error) { return Result{Announcement: "Photo"}, nil },
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			ops := map[Capability][]string{}
			if len(tc.photoOps) > 0 {
				ops[CapabilityPhotos] = tc.photoOps
			}
			if len(tc.fileOps) > 0 {
				ops[CapabilityFiles] = tc.fileOps
			}
			hello := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: tc.renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
					CapabilityPhotos: SupportAvailable, CapabilityFiles: SupportAvailable,
				},
				Operations: ops,
			}})
			if hello.Error != nil {
				t.Fatalf("hello failed: %+v", hello.Error)
			}
			opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/media"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}

			cmd := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "media-1", Action: "pick-media", Revision: opened.Revision}
			if reply := serviceCommand(t, ctx, rt, cmd); reply.Error != nil {
				t.Fatalf("action failed: %+v", reply.Error)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, cmd)
			if !tc.wantAdmit {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.FileID != "" {
					t.Fatalf("media pick should have been refused as unsupported: %+v", admitted)
				}
			} else {
				if admitted.Error != nil || admitted.FileID == "" || admitted.Response == nil || admitted.Response.Files == nil || admitted.Response.Files.MediaPick == nil {
					t.Fatalf("media pick was not admitted: %+v", admitted)
				}
				// Cancel it cleanly so we can test pick-library next.
				cancel := Command{Kind: "file-result", Connection: hello.Connection, Instance: opened.Instance, RequestID: "cancel-media", FileID: admitted.FileID, Revision: admitted.Revision, FileResult: &FileResult{Status: EffectCancelled}}
				serviceCommand(t, ctx, rt, cancel)
				cancel.Kind = "complete"
				serviceCommand(t, ctx, rt, cancel)
			}

			libCmd := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "lib-1", Action: "pick-library", Revision: opened.Revision}
			if reply := serviceCommand(t, ctx, rt, libCmd); reply.Error != nil {
				t.Fatalf("library action failed: %+v", reply.Error)
			}
			libCmd.Kind = "complete"
			libAdmitted := serviceCommand(t, ctx, rt, libCmd)
			if tc.wantLibErr {
				if libAdmitted.Error == nil || libAdmitted.Error.Code != "unsupported" {
					t.Fatalf("library pick should have been refused as unsupported: %+v", libAdmitted)
				}
			} else if libAdmitted.Error != nil || libAdmitted.FileID == "" {
				t.Fatalf("library pick should have been admitted: %+v", libAdmitted)
			}
		})
	}
}

func TestMediaPickRequiresExplicitNonCommittingActionAndRefusesContinuationAndDrop(t *testing.T) {
	ctx := t.Context()
	pickReq := &photos.MediaPickRequest{
		Title: "Pick media", Kinds: []photos.MediaKind{photos.MediaPhoto},
		MaxItems: 2, MaxItemBytes: 1024, MaxTotalBytes: 2048,
	}

	// FileRequest.Commit = true is refused.
	handlers := map[string]FileRespond{"media": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }}
	if err := validateFiles(FileRequest{ID: "media", Commit: true, MediaPick: pickReq}, handlers, nil); err == nil {
		t.Fatal("accepted committing FileRequest.MediaPick")
	}

	// Committing screen action, Saved, and ClearDraft are refused.
	for _, tc := range []struct {
		name   string
		commit bool
		clear  bool
		saved  *SavedState
	}{
		{"committing action", true, false, nil},
		{"clear draft", false, true, nil},
		{"saved state", false, false, &SavedState{Route: "/", DraftKey: "k"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Media",
						Actions: []Action{{ID: "pick", Label: "Pick", Commit: tc.commit}},
						Form:    &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "text"}}},
					}, nil
				},
				Actions: map[string]Handle{"pick": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "media", MediaPick: pickReq}, ClearDraft: tc.clear, Saved: tc.saved}, nil
				}},
				Files: handlers,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Dispatch(ctx, "/", "pick", nil); err == nil {
				t.Fatalf("Dispatch accepted %s for MediaPick", tc.name)
			}
		})
	}

	// Continuation and file-drop origins are refused in presentFiles.
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Media", Text: "Pick", Actions: []Action{{ID: "pick", Label: "Pick"}}}, nil
		},
		Actions: map[string]Handle{"pick": func(context.Context, Request) (Result, error) {
			return Result{Files: &FileRequest{ID: "media", MediaPick: pickReq}}, nil
		}},
		Files: handlers,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.result(ctx, Route{Files: handlers}, Result{Files: &FileRequest{ID: "media", MediaPick: pickReq}}, nil, false); err == nil {
		t.Fatal("app.result admitted MediaPick from non-explicit continuation")
	}
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			photoOps := []string{photos.PickMedia}
			if renderer == "android" {
				photoOps = []string{photos.Save, photos.PickMedia}
			}
			hello := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
					CapabilityPhotos: SupportAvailable, CapabilityFiles: SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilityPhotos: photoOps,
					CapabilityFiles:  {FileStreamOperation},
				},
			}})
			opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			session := rt.sessions[opened.Instance]

			rev := uint64(1)
			for _, tc := range []struct {
				name   string
				record *runtimeAction
			}{
				{"continuation", &runtimeAction{resolves: "prev-id"}},
				{"file drop", &runtimeAction{dropRevision: &rev}},
			} {
				session.mu.Lock()
				reply := Reply{Version: ProtocolVersion, Response: &Response{Version: 1, Result: Result{Files: &FileRequest{ID: "media", MediaPick: pickReq}}}}
				rt.presentFiles(session, tc.record, &reply)
				session.mu.Unlock()
				if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.FileID != "" || reply.Response.Files != nil {
					t.Fatalf("%s/%s admitted MediaPick: %+v", renderer, tc.name, reply)
				}
			}
		})
	}
}

func TestMediaPickRevokedExportRejectsMediaPayload(t *testing.T) {
	export := revokedExport{fileID: "file-export-1"}
	reply := export.settle(Command{
		Version:   ProtocolVersion,
		Kind:      "file-result",
		RequestID: "req-1",
		FileID:    "file-export-1",
		FileResult: &FileResult{
			Status: EffectCompleted,
			Media: &photos.MediaPickResult{Items: []photos.MediaItem{
				{Kind: photos.MediaPhoto, Name: "shot.jpg", MediaType: "image/jpeg", Size: 16},
			}},
		},
	}, Reply{Version: ProtocolVersion})
	if reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("revokedExport.settle accepted outcome.Media != nil: %+v", reply)
	}
}

func TestMediaPickSettlementCleanupAndReplayRejection(t *testing.T) {
	ctx := t.Context()
	jpgBytes := testMediaJPEGBytes(t, 16, 12)
	mp4Bytes := testMediaMP4Bytes()
	pickReq := &photos.MediaPickRequest{
		Title:             "Choose media",
		Kinds:             []photos.MediaKind{photos.MediaPhoto, photos.MediaVideo},
		MaxItems:          4,
		MaxItemBytes:      1 << 20,
		MaxTotalBytes:     4 << 20,
		MaxImageDimension: 64,
	}

	newFixtureFor := func(t *testing.T, renderer string, cont func(FileResult) (Result, error)) (*Runtime, string, string) {
		t.Helper()
		app, err := New("/media", Route{
			Path: "/media",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Media", Text: "Pick", Actions: []Action{{ID: "pick", Label: "Pick"}}}, nil
			},
			Actions: map[string]Handle{"pick": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "media", MediaPick: pickReq}}, nil
			}},
			Files: map[string]FileRespond{"media": func(_ context.Context, _ Request, res FileResult) (Result, error) {
				return cont(res)
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		rt, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		photoOps := []string{photos.PickMedia}
		if renderer == "android" {
			photoOps = []string{photos.Save, photos.PickMedia}
		}
		hello := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: &Hello{
			Minimum: 1, Maximum: 1, Renderer: renderer,
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
				CapabilityPhotos: SupportAvailable, CapabilityFiles: SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityPhotos: photoOps,
				CapabilityFiles:  {FileStreamOperation},
			},
		}})
		opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/media"})
		return rt, hello.Connection, opened.Instance
	}
	newFixture := func(t *testing.T, cont func(FileResult) (Result, error)) (*Runtime, string, string) {
		return newFixtureFor(t, "android", cont)
	}

	admit := func(t *testing.T, rt *Runtime, conn, inst, reqID string) string {
		t.Helper()
		cmd := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: reqID, Action: "pick", Revision: 1}
		if reply := serviceCommand(t, ctx, rt, cmd); reply.Error != nil {
			t.Fatalf("action failed: %+v", reply.Error)
		}
		cmd.Kind = "complete"
		reply := serviceCommand(t, ctx, rt, cmd)
		if reply.Error != nil || reply.FileID == "" {
			t.Fatalf("complete failed: %+v", reply)
		}
		return reply.FileID
	}

	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer+"/ordered mixed photo+video settlement and replay rejection", func(t *testing.T) {
			var calls int
			var gotItems []photos.MediaItem
			rt, conn, inst := newFixtureFor(t, renderer, func(res FileResult) (Result, error) {
				calls++
				if res.Handles != nil {
					t.Errorf("MediaPick continuation should receive handles via Media.Items, got Handles=%d", len(res.Handles))
				}
				if res.Media == nil {
					t.Fatal("missing Media result")
				}
				gotItems = slices.Clone(res.Media.Items)
				return Result{Announcement: "2 media items imported"}, nil
			})
			id := admit(t, rt, conn, inst, "pick-1")
			t.Cleanup(func() { filebridge.Release(id) })
			dir := t.TempDir()

			// Stream photo then video.
			for _, item := range []struct {
				name, mime string
				data       []byte
			}{
				{"shot.jpg", "image/jpeg", jpgBytes},
				{"clip.mp4", "video/mp4", mp4Bytes},
			} {
				if err := filebridge.BeginImport(id, dir, item.name, item.mime); err != nil {
					t.Fatal(err)
				}
				if err := filebridge.WriteImport(id, item.data); err != nil {
					t.Fatal(err)
				}
				if err := filebridge.FinishImport(id); err != nil {
					t.Fatal(err)
				}
			}
			if err := filebridge.FinishMultiImport(id); err != nil {
				t.Fatal(err)
			}

			// Forged handle (via in-process Handle), inline document, and invalid media item rejected before settlement.
			if reply := rt.Handle(ctx, Command{
				Version: ProtocolVersion, Kind: "file-result", Connection: conn, Instance: inst, RequestID: "forged", FileID: id, Revision: 1,
				FileResult: &FileResult{Status: EffectCompleted, Media: &photos.MediaPickResult{Items: []photos.MediaItem{
					{Kind: photos.MediaPhoto, Handle: &files.Handle{}, Name: "shot.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes))},
				}}},
			}); reply.Error == nil || reply.Error.Code != "invalid_request" {
				t.Fatalf("forged handle accepted: %+v", reply)
			}
			if reply := serviceCommand(t, ctx, rt, Command{
				Kind: "file-result", Connection: conn, Instance: inst, RequestID: "inline", FileID: id, Revision: 1,
				FileResult: &FileResult{Status: EffectCompleted, File: &files.Document{Name: "shot.jpg", MediaType: "image/jpeg", Data: jpgBytes}},
			}); reply.Error == nil || reply.Error.Code != "invalid_request" {
				t.Fatalf("inline document accepted: %+v", reply)
			}
			if reply := serviceCommand(t, ctx, rt, Command{
				Kind: "file-result", Connection: conn, Instance: inst, RequestID: "bad-item", FileID: id, Revision: 1,
				FileResult: &FileResult{Status: EffectCompleted, Media: &photos.MediaPickResult{Items: []photos.MediaItem{
					{Kind: photos.MediaPhoto, Name: "../escape.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes))},
				}}},
			}); reply.Error == nil || reply.Error.Code != "validation" {
				t.Fatalf("invalid traversal media item accepted: %+v", reply)
			}

			settle := Command{
				Kind: "file-result", Connection: conn, Instance: inst, RequestID: "settle-1", FileID: id, Revision: 1,
				FileResult: &FileResult{
					Status: EffectCompleted,
					Media: &photos.MediaPickResult{Items: []photos.MediaItem{
						{Kind: photos.MediaPhoto, Name: "shot.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes)), Width: 16, Height: 12},
						{Kind: photos.MediaVideo, Name: "clip.mp4", MediaType: "video/mp4", Size: int64(len(mp4Bytes)), Width: 1280, Height: 720, DurationMillis: 2500},
					}},
				},
			}
			// Duplicate requestID settles once (idempotent).
			for range 2 {
				reply := serviceCommand(t, ctx, rt, settle)
				if reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "2 media items imported" {
					t.Fatalf("settlement failed: %+v", reply)
				}
			}
			settle.Kind = "complete"
			if reply := serviceCommand(t, ctx, rt, settle); reply.Error != nil {
				t.Fatalf("complete failed: %+v", reply)
			}
			if calls != 1 || len(gotItems) != 2 {
				t.Fatalf("calls=%d items=%d", calls, len(gotItems))
			}
			if gotItems[0].Kind != photos.MediaPhoto || gotItems[0].Name != "shot.jpg" ||
				gotItems[1].Kind != photos.MediaVideo || gotItems[1].Name != "clip.mp4" || gotItems[1].DurationMillis != 2500 {
				t.Fatalf("unexpected settled items: %+v", gotItems)
			}
			// Verify both settled handles are readable and owned by the app until closed.
			for i, want := range [][]byte{jpgBytes, mp4Bytes} {
				rc, err := gotItems[i].Handle.Open()
				if err != nil {
					t.Fatalf("open item %d: %v", i, err)
				}
				got, err := io.ReadAll(rc)
				rc.Close()
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("item %d bytes mismatch", i)
				}
				gotItems[i].Handle.Close()
				if _, err := gotItems[i].Handle.Open(); !errors.Is(err, files.ErrRevoked) {
					t.Fatalf("closed handle %d still opened: %v", i, err)
				}
			}

			// Replaying with a new RequestID against the settled FileID is rejected.
			replay := settle
			replay.Kind, replay.RequestID = "file-result", "replay-2"
			if reply := serviceCommand(t, ctx, rt, replay); reply.Error == nil || reply.Error.Code != "invalid_request" {
				t.Fatalf("replayed settlement accepted: %+v", reply)
			}
		})
	}

	t.Run("spoofed magic bytes rejected and scratch cleaned up", func(t *testing.T) {
		var calls int
		rt, conn, inst := newFixture(t, func(FileResult) (Result, error) {
			calls++
			return Result{}, nil
		})
		id := admit(t, rt, conn, inst, "pick-spoof")
		t.Cleanup(func() { filebridge.Release(id) })
		dir := t.TempDir()
		fake := []byte("definitely not a jpeg")
		if err := filebridge.BeginImport(id, dir, "fake.jpg", "image/jpeg"); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(id, fake); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishImport(id); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishMultiImport(id); err != nil {
			t.Fatal(err)
		}
		reply := serviceCommand(t, ctx, rt, Command{
			Kind: "file-result", Connection: conn, Instance: inst, RequestID: "settle-spoof", FileID: id, Revision: 1,
			FileResult: &FileResult{
				Status: EffectCompleted,
				Media: &photos.MediaPickResult{Items: []photos.MediaItem{
					{Kind: photos.MediaPhoto, Name: "fake.jpg", MediaType: "image/jpeg", Size: int64(len(fake))},
				}},
			},
		})
		if reply.Error == nil || reply.Error.Code != "validation" {
			t.Fatalf("spoofed media accepted: %+v", reply)
		}
		if filebridge.Check(id) == nil {
			t.Fatal("failed validation did not release staged scratch transfer")
		}
		// Follow-up failed settlement resolves the task cleanly.
		failCmd := Command{
			Kind: "file-result", Connection: conn, Instance: inst, RequestID: "settle-failed", FileID: id, Revision: 1,
			FileResult: &FileResult{Status: EffectFailed},
		}
		if r := serviceCommand(t, ctx, rt, failCmd); r.Error != nil || !strings.Contains(r.Response.Announcement, "Could not import") {
			t.Fatalf("follow-up failed settlement error: %+v", r)
		}
		if calls != 0 {
			t.Fatalf("continuation invoked %d times on invalid media", calls)
		}
	})

	t.Run("continuation error revokes handles", func(t *testing.T) {
		var borrowed *files.Handle
		rt, conn, inst := newFixture(t, func(res FileResult) (Result, error) {
			borrowed = res.Media.Items[0].Handle
			return Result{}, errors.New("app refused batch")
		})
		id := admit(t, rt, conn, inst, "pick-err")
		t.Cleanup(func() { filebridge.Release(id) })
		dir := t.TempDir()
		if err := filebridge.BeginImport(id, dir, "shot.jpg", "image/jpeg"); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(id, jpgBytes); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishImport(id); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishMultiImport(id); err != nil {
			t.Fatal(err)
		}
		reply := serviceCommand(t, ctx, rt, Command{
			Kind: "file-result", Connection: conn, Instance: inst, RequestID: "settle-err", FileID: id, Revision: 1,
			FileResult: &FileResult{
				Status: EffectCompleted,
				Media: &photos.MediaPickResult{Items: []photos.MediaItem{
					{Kind: photos.MediaPhoto, Name: "shot.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes)), Width: 16, Height: 12},
				}},
			},
		})
		if reply.Error == nil {
			t.Fatalf("expected error from continuation: %+v", reply)
		}
		if borrowed == nil {
			t.Fatal("continuation did not receive handle")
		}
		if _, err := borrowed.Open(); !errors.Is(err, files.ErrRevoked) {
			t.Fatalf("continuation error did not revoke handle: %v", err)
		}
	})

	t.Run("unsuccessful outcomes reject media payload and invoke no continuation", func(t *testing.T) {
		for _, status := range []EffectStatus{EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed} {
			var calls int
			rt, conn, inst := newFixture(t, func(FileResult) (Result, error) {
				calls++
				return Result{}, nil
			})
			id := admit(t, rt, conn, inst, "pick-"+string(status))
			t.Cleanup(func() { filebridge.Release(id) })
			bad := serviceCommand(t, ctx, rt, Command{
				Kind: "file-result", Connection: conn, Instance: inst, RequestID: "bad-" + string(status), FileID: id, Revision: 1,
				FileResult: &FileResult{
					Status: status,
					Media: &photos.MediaPickResult{Items: []photos.MediaItem{
						{Kind: photos.MediaPhoto, Name: "shot.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes))},
					}},
				},
			})
			if bad.Error == nil || bad.Error.Code != "invalid_request" {
				t.Fatalf("%s with media payload accepted: %+v", status, bad)
			}
			ok := serviceCommand(t, ctx, rt, Command{
				Kind: "file-result", Connection: conn, Instance: inst, RequestID: "ok-" + string(status), FileID: id, Revision: 1,
				FileResult: &FileResult{Status: status},
			})
			if ok.Error != nil || calls != 0 {
				t.Fatalf("%s settlement failed or called continuation: %+v calls=%d", status, ok, calls)
			}
			if filebridge.Check(id) == nil {
				t.Fatalf("%s did not release filebridge transfer", status)
			}
		}
	})
}
