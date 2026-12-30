package nativeui

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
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

func mediaPickHello(renderer string, photoOps, fileOps []string) *Hello {
	h := photosHello(renderer, SupportAvailable, photoOps, CapabilityFiles)
	if len(fileOps) > 0 {
		if h.Operations == nil {
			h.Operations = map[Capability][]string{}
		}
		h.Operations[CapabilityFiles] = fileOps
	}
	return h
}

func importMediaBatch(t *testing.T, id string, items []struct {
	name, mime string
	data       []byte
}) {
	t.Helper()
	dir := t.TempDir()
	for _, it := range items {
		if err := filebridge.BeginImport(id, dir, it.name, it.mime); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(id, it.data); err != nil {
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

func TestMediaPickNegotiationAndAdmission(t *testing.T) {
	ctx := t.Context()
	for _, renderer := range []string{"android", "uikit"} {
		if _, err := Negotiate(*mediaPickHello(renderer, []string{photos.Save, photos.PickMedia}, nil)); err == nil {
			t.Fatalf("%s negotiated pick-media without files/v1 stream", renderer)
		}
		if _, err := Negotiate(*photosHello(renderer, SupportAvailable, []string{"bogus-op"})); err == nil {
			t.Fatalf("%s negotiated unknown photos/v1 operation", renderer)
		}
	}

	pickReq := &photos.MediaPickRequest{
		Title: "Choose photos and videos", Kinds: []photos.MediaKind{photos.MediaPhoto, photos.MediaVideo},
		MaxItems: 4, MaxItemBytes: 1 << 20, MaxTotalBytes: 4 << 20, MaxImageDimension: 512,
	}
	stream := []string{FileStreamOperation}
	for _, tc := range []struct {
		name, renderer        string
		photoOps              []string
		wantAdmit, wantLibErr bool
	}{
		{"android save+pick-media with stream admits media pick and refuses library", "android", []string{photos.Save, photos.PickMedia}, true, true},
		{"android library+save+pick-media admits both", "android", []string{photos.PickLibrary, photos.Save, photos.PickMedia}, true, false},
		{"android save-only refuses media pick", "android", []string{photos.Save}, false, true},
		{"uikit pick-media alone with stream admits media pick and refuses library", "uikit", []string{photos.PickMedia}, true, true},
		{"uikit library+pick-media with stream admits both", "uikit", []string{photos.PickLibrary, photos.PickMedia}, true, false},
		{"uikit library+save+pick-media with stream admits both", "uikit", []string{photos.PickLibrary, photos.Save, photos.PickMedia}, true, false},
		{"uikit library-only with stream refuses media pick and admits library", "uikit", []string{photos.PickLibrary}, false, false},
		{"uikit without photos operations refuses media pick and admits legacy library", "uikit", nil, false, false},
		{"webview refuses media pick even if advertised", "webview", []string{photos.PickMedia}, false, true},
		{"appkit refuses media pick even if advertised", "appkit", []string{photos.PickMedia}, false, true},
		{"win32 refuses media pick even if advertised", "win32", []string{photos.PickMedia}, false, true},
		{"gtk refuses media pick even if advertised", "gtk", []string{photos.PickMedia}, false, true},
		{"gpu refuses media pick even if advertised", "gpu", []string{photos.PickMedia}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, conn, inst := openClipApp(t, Route{
				Path: "/media",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Media", Text: "Pick media", Actions: []Action{{ID: "pick-media", Label: "Pick media"}, {ID: "pick-library", Label: "Pick photo"}}}, nil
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
			}, RuntimeOptions{}, mediaPickHello(tc.renderer, tc.photoOps, stream))

			admitted := runFileAction(t, rt, conn, inst, "media-1", "pick-media")
			if !tc.wantAdmit {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.FileID != "" {
					t.Fatalf("media pick should have been refused as unsupported: %+v", admitted)
				}
			} else {
				if admitted.Error != nil || admitted.FileID == "" || admitted.Response == nil || admitted.Response.Files == nil || admitted.Response.Files.MediaPick == nil {
					t.Fatalf("media pick was not admitted: %+v", admitted)
				}
				cancel := Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: "cancel-media", FileID: admitted.FileID, Revision: admitted.Revision, FileResult: &FileResult{Status: EffectCancelled}}
				serviceCommand(t, ctx, rt, cancel)
				cancel.Kind = "complete"
				serviceCommand(t, ctx, rt, cancel)
			}
			libAdmitted := runFileAction(t, rt, conn, inst, "lib-1", "pick-library")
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
	pickReq := &photos.MediaPickRequest{Title: "Pick media", Kinds: []photos.MediaKind{photos.MediaPhoto}, MaxItems: 2, MaxItemBytes: 1024, MaxTotalBytes: 2048}
	handlers := map[string]FileRespond{"media": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }}
	if validateFiles(FileRequest{ID: "media", Commit: true, MediaPick: pickReq}, handlers, nil) == nil {
		t.Fatal("accepted committing FileRequest.MediaPick")
	}
	for _, tc := range []struct {
		name          string
		commit, clear bool
		saved         *SavedState
	}{
		{"committing action", true, false, nil},
		{"clear draft", false, true, nil},
		{"saved state", false, false, &SavedState{Route: "/", DraftKey: "k"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Media", Actions: []Action{{ID: "pick", Label: "Pick", Commit: tc.commit}}, Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "text"}}}}, nil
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

	route := Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Media", Text: "Pick", Actions: []Action{{ID: "pick", Label: "Pick"}}}, nil
		},
		Actions: map[string]Handle{"pick": func(context.Context, Request) (Result, error) {
			return Result{Files: &FileRequest{ID: "media", MediaPick: pickReq}}, nil
		}},
		Files: handlers,
	}
	app, err := New("/", route)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.commandResult(ctx, Route{Files: handlers}, Result{Files: &FileRequest{ID: "media", MediaPick: pickReq}}, nil, false); err == nil {
		t.Fatal("app.result admitted MediaPick from non-explicit continuation")
	}
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			photoOps := []string{photos.PickMedia}
			if renderer == "android" {
				photoOps = []string{photos.Save, photos.PickMedia}
			}
			rt, _, inst := openClipApp(t, route, RuntimeOptions{}, mediaPickHello(renderer, photoOps, []string{FileStreamOperation}))
			session := rt.sessions[inst]
			rev := uint64(1)
			for _, tc := range []struct {
				name   string
				record *runtimeAction
			}{{"continuation", &runtimeAction{resolves: "prev-id"}}, {"file drop", &runtimeAction{dropRevision: &rev}}} {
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
	reply := (&revokedExport{fileID: "file-export-1"}).settle(Command{
		Version: ProtocolVersion, Kind: "file-result", RequestID: "req-1", FileID: "file-export-1",
		FileResult: &FileResult{Status: EffectCompleted, Media: &photos.MediaPickResult{Items: []photos.MediaItem{{Kind: photos.MediaPhoto, Name: "shot.jpg", MediaType: "image/jpeg", Size: 16}}}},
	}, Reply{Version: ProtocolVersion})
	if reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("revokedExport.settle accepted outcome.Media != nil: %+v", reply)
	}
}

func TestMediaPickSettlementCleanupAndReplayRejection(t *testing.T) {
	ctx := t.Context()
	jpgBytes, mp4Bytes := testMediaJPEGBytes(t, 16, 12), testMediaMP4Bytes()
	pickReq := &photos.MediaPickRequest{
		Title: "Choose media", Kinds: []photos.MediaKind{photos.MediaPhoto, photos.MediaVideo},
		MaxItems: 4, MaxItemBytes: 1 << 20, MaxTotalBytes: 4 << 20, MaxImageDimension: 64,
	}
	newFixtureFor := func(t *testing.T, renderer string, cont func(FileResult) (Result, error)) (*Runtime, string, string) {
		t.Helper()
		photoOps := []string{photos.PickMedia}
		if renderer == "android" {
			photoOps = []string{photos.Save, photos.PickMedia}
		}
		return openClipApp(t, Route{
			Path: "/media",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Media", Text: "Pick", Actions: []Action{{ID: "pick", Label: "Pick"}}}, nil
			},
			Actions: map[string]Handle{"pick": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "media", MediaPick: pickReq}}, nil
			}},
			Files: map[string]FileRespond{"media": func(_ context.Context, _ Request, res FileResult) (Result, error) { return cont(res) }},
		}, RuntimeOptions{}, mediaPickHello(renderer, photoOps, []string{FileStreamOperation}))
	}
	admit := func(t *testing.T, rt *Runtime, conn, inst, reqID string) string {
		t.Helper()
		r := runFileAction(t, rt, conn, inst, reqID, "pick")
		if r.Error != nil || r.FileID == "" {
			t.Fatalf("complete failed: %+v", r)
		}
		return r.FileID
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
			importMediaBatch(t, id, []struct {
				name, mime string
				data       []byte
			}{{"shot.jpg", "image/jpeg", jpgBytes}, {"clip.mp4", "video/mp4", mp4Bytes}})

			for _, bad := range []struct {
				reqID, code string
				direct      bool
				res         *FileResult
			}{
				{"forged", "invalid_request", true, &FileResult{Status: EffectCompleted, Media: &photos.MediaPickResult{Items: []photos.MediaItem{{Kind: photos.MediaPhoto, Handle: &files.Handle{}, Name: "shot.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes))}}}}},
				{"inline", "invalid_request", false, &FileResult{Status: EffectCompleted, File: &files.Document{Name: "shot.jpg", MediaType: "image/jpeg", Data: jpgBytes}}},
				{"bad-item", "validation", false, &FileResult{Status: EffectCompleted, Media: &photos.MediaPickResult{Items: []photos.MediaItem{{Kind: photos.MediaPhoto, Name: "../escape.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes))}}}}},
			} {
				cmd := Command{Version: ProtocolVersion, Kind: "file-result", Connection: conn, Instance: inst, RequestID: bad.reqID, FileID: id, Revision: 1, FileResult: bad.res}
				var reply Reply
				if bad.direct {
					reply = rt.Handle(ctx, cmd)
				} else {
					reply = serviceCommand(t, ctx, rt, cmd)
				}
				if reply.Error == nil || reply.Error.Code != bad.code {
					t.Fatalf("%s accepted: %+v", bad.reqID, reply)
				}
			}

			settle := Command{
				Kind: "file-result", Connection: conn, Instance: inst, RequestID: "settle-1", FileID: id, Revision: 1,
				FileResult: &FileResult{Status: EffectCompleted, Media: &photos.MediaPickResult{Items: []photos.MediaItem{
					{Kind: photos.MediaPhoto, Name: "shot.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes)), Width: 16, Height: 12},
					{Kind: photos.MediaVideo, Name: "clip.mp4", MediaType: "video/mp4", Size: int64(len(mp4Bytes)), Width: 1280, Height: 720, DurationMillis: 2500},
				}}},
			}
			for range 2 {
				if reply := serviceCommand(t, ctx, rt, settle); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "2 media items imported" {
					t.Fatalf("settlement failed: %+v", reply)
				}
			}
			settle.Kind = "complete"
			if reply := serviceCommand(t, ctx, rt, settle); reply.Error != nil || calls != 1 || len(gotItems) != 2 ||
				gotItems[0].Kind != photos.MediaPhoto || gotItems[0].Name != "shot.jpg" ||
				gotItems[1].Kind != photos.MediaVideo || gotItems[1].Name != "clip.mp4" || gotItems[1].DurationMillis != 2500 {
				t.Fatalf("unexpected settlement: reply=%+v calls=%d items=%+v", reply, calls, gotItems)
			}
			for i, want := range [][]byte{jpgBytes, mp4Bytes} {
				got, err := readBookmarkHandle(gotItems[i].Handle)
				if err != nil || !bytes.Equal([]byte(got), want) {
					t.Fatalf("item %d bytes mismatch: %v", i, err)
				}
				if _, err := gotItems[i].Handle.Open(); !errors.Is(err, files.ErrRevoked) {
					t.Fatalf("closed handle %d still opened: %v", i, err)
				}
			}
			replay := settle
			replay.Kind, replay.RequestID = "file-result", "replay-2"
			if reply := serviceCommand(t, ctx, rt, replay); reply.Error == nil || reply.Error.Code != "invalid_request" {
				t.Fatalf("replayed settlement accepted: %+v", reply)
			}
		})
	}

	t.Run("spoofed magic bytes rejected and scratch cleaned up", func(t *testing.T) {
		var calls int
		rt, conn, inst := newFixtureFor(t, "android", func(FileResult) (Result, error) { calls++; return Result{}, nil })
		id := admit(t, rt, conn, inst, "pick-spoof")
		fake := []byte("definitely not a jpeg")
		importMediaBatch(t, id, []struct {
			name, mime string
			data       []byte
		}{{"fake.jpg", "image/jpeg", fake}})
		if reply := serviceCommand(t, ctx, rt, Command{
			Kind: "file-result", Connection: conn, Instance: inst, RequestID: "settle-spoof", FileID: id, Revision: 1,
			FileResult: &FileResult{Status: EffectCompleted, Media: &photos.MediaPickResult{Items: []photos.MediaItem{{Kind: photos.MediaPhoto, Name: "fake.jpg", MediaType: "image/jpeg", Size: int64(len(fake))}}}},
		}); reply.Error == nil || reply.Error.Code != "validation" {
			t.Fatalf("spoofed media accepted: %+v", reply)
		}
		if filebridge.Check(id) == nil {
			t.Fatal("failed validation did not release staged scratch transfer")
		}
		if r := serviceCommand(t, ctx, rt, Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: "settle-failed", FileID: id, Revision: 1, FileResult: &FileResult{Status: EffectFailed}}); r.Error != nil || !strings.Contains(r.Response.Announcement, "Could not import") || calls != 0 {
			t.Fatalf("follow-up failed settlement: %+v calls=%d", r, calls)
		}
	})

	t.Run("continuation error revokes handles", func(t *testing.T) {
		var borrowed *files.Handle
		rt, conn, inst := newFixtureFor(t, "android", func(res FileResult) (Result, error) {
			borrowed = res.Media.Items[0].Handle
			return Result{}, errors.New("app refused batch")
		})
		id := admit(t, rt, conn, inst, "pick-err")
		importMediaBatch(t, id, []struct {
			name, mime string
			data       []byte
		}{{"shot.jpg", "image/jpeg", jpgBytes}})
		if reply := serviceCommand(t, ctx, rt, Command{
			Kind: "file-result", Connection: conn, Instance: inst, RequestID: "settle-err", FileID: id, Revision: 1,
			FileResult: &FileResult{Status: EffectCompleted, Media: &photos.MediaPickResult{Items: []photos.MediaItem{{Kind: photos.MediaPhoto, Name: "shot.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes)), Width: 16, Height: 12}}}},
		}); reply.Error == nil || borrowed == nil {
			t.Fatalf("expected error from continuation: %+v borrowed=%v", reply, borrowed)
		}
		if _, err := borrowed.Open(); !errors.Is(err, files.ErrRevoked) {
			t.Fatalf("continuation error did not revoke handle: %v", err)
		}
	})

	t.Run("unsuccessful outcomes reject media payload and invoke no continuation", func(t *testing.T) {
		for _, status := range []EffectStatus{EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed} {
			var calls int
			rt, conn, inst := newFixtureFor(t, "android", func(FileResult) (Result, error) { calls++; return Result{}, nil })
			id := admit(t, rt, conn, inst, "pick-"+string(status))
			if bad := serviceCommand(t, ctx, rt, Command{
				Kind: "file-result", Connection: conn, Instance: inst, RequestID: "bad-" + string(status), FileID: id, Revision: 1,
				FileResult: &FileResult{Status: status, Media: &photos.MediaPickResult{Items: []photos.MediaItem{{Kind: photos.MediaPhoto, Name: "shot.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes))}}}},
			}); bad.Error == nil || bad.Error.Code != "invalid_request" {
				t.Fatalf("%s with media payload accepted: %+v", status, bad)
			}
			if ok := serviceCommand(t, ctx, rt, Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: "ok-" + string(status), FileID: id, Revision: 1, FileResult: &FileResult{Status: status}}); ok.Error != nil || calls != 0 || filebridge.Check(id) == nil {
				t.Fatalf("%s settlement failed: %+v calls=%d", status, ok, calls)
			}
		}
	})
}
