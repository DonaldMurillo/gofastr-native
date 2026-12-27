package nativeui

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/extension"
	extphotos "github.com/DonaldMurillo/gofastr-native/extension/photos"
)

func testPhotoBytes(t *testing.T, asPNG bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 12, 8))
	var err error
	if asPNG {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func photosHello(renderer string, support Support, ops []string, extra ...Capability) *Hello {
	caps := map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}
	if support != "" {
		caps[CapabilityPhotos] = support
	}
	for _, c := range extra {
		caps[c] = SupportAvailable
	}
	h := &Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps}
	if len(ops) > 0 {
		h.Operations = map[Capability][]string{CapabilityPhotos: ops}
	}
	return h
}

func TestPhotosThroughCommandBoundary(t *testing.T) {
	var saved atomic.Int32
	rt, conn, inst := openClipApp(t, Route{
		Path: "/photos",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Photos", Text: "Choose a source", Actions: []Action{{ID: "library", Label: "Choose photo"}, {ID: "camera", Label: "Take photo"}}}, nil
		},
		Actions: map[string]Handle{
			"library": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "photo", Commit: true, Photo: &photos.Request{Title: "Choose", Source: photos.Library, MaxBytes: files.MaxBytes, MaxDimension: 16}}}, nil
			},
			"camera": func(context.Context, Request) (Result, error) {
				return Result{Files: &FileRequest{ID: "photo", Commit: true, Photo: &photos.Request{Title: "Capture", Source: photos.Camera, MaxBytes: files.MaxBytes, MaxDimension: 16}}}, nil
			},
		},
		Files: map[string]FileRespond{"photo": func(context.Context, Request, FileResult) (Result, error) {
			saved.Add(1)
			return Result{Announcement: "Photo attached"}, nil
		}},
	}, RuntimeOptions{}, photosHello("webview", SupportFallback, nil))

	if reply := runFileAction(t, rt, conn, inst, "camera", "camera"); reply.Error == nil || reply.Error.Code != "unsupported" || reply.FileID != "" {
		t.Fatalf("camera availability was inferred from library support: %+v", reply)
	}
	shown := runFileAction(t, rt, conn, inst, "library", "library")
	if shown.Error != nil || shown.FileID == "" || shown.Response.Files.Photo.Source != photos.Library {
		t.Fatalf("library fallback required unrelated files/camera capability: %+v", shown)
	}
	finish := Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: "result", FileID: shown.FileID,
		FileResult: &FileResult{Status: EffectCompleted, File: &files.Document{Name: "fake.jpg", MediaType: "image/jpeg", Data: []byte("not a JPEG")}}}
	if reply := presentationCommand(t, rt, finish); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatal("accepted an image label without real JPEG bytes")
	}
	finish.FileResult.File = &files.Document{Name: "photo.jpg", MediaType: "image/jpeg", Data: testPhotoBytes(t, false)}
	for range 2 {
		if reply := presentationCommand(t, rt, finish); reply.Error != nil {
			t.Fatal(reply.Error)
		}
	}
	finish.Kind = "complete"
	if reply := presentationCommand(t, rt, finish); reply.Error != nil || reply.Response.Announcement != "Photo attached" {
		t.Fatalf("photo did not settle: %+v", reply)
	}
	shown = runFileAction(t, rt, conn, inst, "another-library", "library")
	finish.Kind, finish.RequestID, finish.FileID, finish.FileResult = "file-result", "cancel", shown.FileID, &FileResult{Status: EffectCancelled}
	presentationCommand(t, rt, finish)
	finish.Kind = "complete"
	presentationCommand(t, rt, finish)
	if saved.Load() != 1 {
		t.Fatalf("duplicate or cancelled photo wrote %d times", saved.Load())
	}
}

func TestPhotoFileRequestValidation(t *testing.T) {
	photo := &photos.Request{Title: "Photo", Source: photos.Camera, MaxBytes: files.MaxBytes, MaxDimension: photos.MaxDimension}
	handlers := map[string]FileRespond{"photo": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }}
	if err := validateFiles(FileRequest{ID: "photo", Photo: photo}, handlers, nil); err != nil {
		t.Fatal(err)
	}
	for _, request := range []FileRequest{
		{ID: "photo", Photo: photo, Pick: &files.Pick{Title: "Files", MaxBytes: files.MaxBytes}},
		{ID: "photo", Photo: photo, Export: &files.Document{Name: "empty.txt", MediaType: "text/plain"}},
		{ID: "unregistered", Photo: photo},
		{ID: "photo", Photo: &photos.Request{Title: "Video", Source: "video", MaxBytes: files.MaxBytes, MaxDimension: photos.MaxDimension}},
	} {
		if validateFiles(request, handlers, nil) == nil {
			t.Fatalf("accepted invalid photo request: %+v", request)
		}
	}
}

func TestSavePhotoValidationAndResultAcceptance(t *testing.T) {
	jpegBytes, pngBytes := testPhotoBytes(t, false), testPhotoBytes(t, true)
	valid := ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "shot.jpg", MediaType: "image/jpeg", Data: jpegBytes}}
	validPNG := ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "shot.png", MediaType: "image/png", Data: pngBytes}}
	for _, req := range []ServiceRequest{valid, validPNG} {
		if err := req.Validate(); err != nil || req.capability() != CapabilityPhotos {
			t.Fatalf("valid save request rejected: %v", err)
		}
	}
	committing := valid
	committing.Commit = true
	competing := valid
	competing.Clipboard = &sharing.Clipboard{Text: "copy"}
	corrupt := ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "shot.jpg", MediaType: "image/jpeg", Data: []byte("corrupt")}}
	for _, bad := range []ServiceRequest{committing, competing, corrupt} {
		if bad.Validate() == nil {
			t.Fatalf("accepted invalid SavePhoto request: %+v", bad)
		}
	}

	if err := valid.accept(ServiceResult{Status: EffectCompleted, SavePhoto: &photos.SaveResult{Saved: true}}); err != nil {
		t.Fatalf("valid completed save outcome rejected: %v", err)
	}
	for _, status := range []EffectStatus{EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed} {
		if err := valid.accept(ServiceResult{Status: status}); err != nil {
			t.Fatalf("valid %s outcome rejected: %v", status, err)
		}
		if valid.accept(ServiceResult{Status: status, SavePhoto: &photos.SaveResult{Saved: true}}) == nil {
			t.Fatalf("accepted SavePhoto payload on %s outcome", status)
		}
	}
	for _, invalid := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, SavePhoto: &photos.SaveResult{Saved: false}},
		{Status: EffectCompleted, SavePhoto: &photos.SaveResult{Saved: true}, File: &files.Document{Name: "shot.jpg", MediaType: "image/jpeg", Data: jpegBytes}},
	} {
		if valid.accept(invalid) == nil {
			t.Fatalf("accepted invalid save settlement: %+v", invalid)
		}
	}
	if (ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Text: "hi"}}).accept(ServiceResult{Status: EffectCompleted, SavePhoto: &photos.SaveResult{Saved: true}}) == nil {
		t.Fatal("accepted unrelated SavePhoto result on non-photo service")
	}
}

func TestSavePhotoNegotiationAdmissionAndSettlement(t *testing.T) {
	ctx := t.Context()
	pngBytes := testPhotoBytes(t, true)
	encodedB64 := base64.StdEncoding.EncodeToString(pngBytes)
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
		wantAdmit      bool
	}{
		{"android api29+ with save", "android", SupportAvailable, []string{photos.Save}, true},
		{"android api28 without save", "android", SupportAvailable, nil, false},
		{"android unavailable", "android", SupportUnavailable, nil, false},
		{"uikit without save", "uikit", SupportAvailable, nil, false},
		{"webview fallback with save", "webview", SupportFallback, []string{photos.Save}, false},
		{"desktop without photos", "win32", "", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var traces []TraceEvent
			var continuations int
			app, err := New("/editor", Route{
				Path: "/editor",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Editor", Actions: []Action{{ID: "save-photo", Label: "Save to Photos"}}, Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "text", Value: "saved"}}}}, nil
				},
				Actions: map[string]Handle{"save-photo": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "export.png", MediaType: "image/png", Data: bytes.Clone(pngBytes)}}}, nil
				}},
				Services: map[string]ServiceRespond{"save-photo": func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
					continuations++
					if outcome.Status != EffectCompleted || outcome.SavePhoto == nil || !outcome.SavePhoto.Saved || req.Values["body"] != "live draft" {
						t.Errorf("unexpected save outcome/draft: %+v %v", outcome, req.Values)
					}
					return Result{Announcement: "Saved to photo library."}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{Observer: func(ev TraceEvent) { traces = append(traces, ev) }})
			if err != nil {
				t.Fatal(err)
			}
			connected := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: photosHello(tc.renderer, tc.support, tc.operations)})
			if connected.Error != nil {
				t.Fatalf("hello failed: %+v", connected.Error)
			}
			if got := connected.Contract.OperationSupport(CapabilityPhotos, photos.Save) == SupportAvailable; got != tc.wantAdmit {
				t.Fatalf("OperationSupport(photos/v1, save) available = %v, want %v", got, tc.wantAdmit)
			}
			opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: connected.Connection, Route: "/editor"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			cmd := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "save-1", Action: "save-photo", Revision: 1, Values: map[string]string{"body": "draft"}}
			if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil || r.ServiceID != "" || r.Response == nil || r.Response.Service != nil {
				t.Fatalf("raw action exposed unadmitted SavePhoto payload: %+v", r)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, cmd)
			session := rt.sessions[opened.Instance]
			checkNoRetained := func(phase string) {
				session.mu.Lock()
				retained := session.actions["save-1"].response.Service
				session.mu.Unlock()
				if retained != nil {
					t.Fatalf("%s save action record retained SavePhoto payload: %+v", phase, retained)
				}
			}
			if !tc.wantAdmit {
				assertRefusedCode(t, admitted, "unsupported", "unsupported save")
				if continuations != 0 {
					t.Fatalf("unexpected continuations=%d", continuations)
				}
				checkNoRetained("refused")
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || admitted.Response.Service.SavePhoto == nil || !bytes.Equal(admitted.Response.Service.SavePhoto.Data, pngBytes) {
				t.Fatalf("save was not admitted cleanly: %+v", admitted)
			}
			checkNoRetained("admitted")

			badSettle := Command{
				Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance, RequestID: "bad-settle",
				ServiceID: admitted.ServiceID, Revision: 2, Values: map[string]string{"body": "live draft"}, ServiceResult: &ServiceResult{Status: EffectCompleted},
			}
			badReply := serviceCommand(t, ctx, rt, badSettle)
			if badReply.Error == nil || badReply.Error.Code != "validation" {
				t.Fatalf("missing SavePhoto result was accepted: %+v", badReply)
			}
			assertNoLeak(t, "settlement error", badReply, encodedB64)

			goodSettle := badSettle
			goodSettle.RequestID, goodSettle.ServiceResult = "good-settle", &ServiceResult{Status: EffectCompleted, SavePhoto: &photos.SaveResult{Saved: true}}
			for range 2 {
				if reply := serviceCommand(t, ctx, rt, goodSettle); reply.Error != nil || reply.Response.Announcement != "Saved to photo library." {
					t.Fatalf("valid save settlement failed: %+v", reply)
				}
			}
			goodSettle.Kind = "complete"
			if settled := serviceCommand(t, ctx, rt, goodSettle); settled.Error != nil || continuations != 1 || !settled.Editor.Dirty || settled.Editor.Values["body"] != "live draft" {
				t.Fatalf("save settlement lost draft or replayed continuation: %+v, calls=%d", settled, continuations)
			}
			if replayed := serviceCommand(t, ctx, rt, cmd); replayed.ServiceID != "" || (replayed.Response != nil && replayed.Response.Service != nil) {
				t.Fatalf("settled photo save was reissued: %+v", replayed)
			}
			assertNoLeak(t, "traces", traces, encodedB64, "export.png")
		})
	}
}

func TestSavePhotoRefusedFromFileAndPresentationContinuations(t *testing.T) {
	save := &ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "private.png", MediaType: "image/png", Data: testPhotoBytes(t, true)}}
	for _, kind := range []string{"file-result", "respond"} {
		t.Run(kind, func(t *testing.T) {
			var calls int
			cont := func() (Result, error) { calls++; return Result{Service: save}, nil }
			rt, conn, inst := openClipApp(t, Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Photo", Text: "Choose a source", Actions: []Action{{ID: "open", Label: "Open"}}}, nil
				},
				Actions: map[string]Handle{"open": func(context.Context, Request) (Result, error) {
					if kind == "file-result" {
						return Result{Files: &FileRequest{ID: "pick", Pick: &files.Pick{Title: "Choose", MaxBytes: files.MaxBytes}}}, nil
					}
					return Result{Presentation: &Presentation{ID: "choose", Kind: PresentationSheet, Title: "Choose", Choices: []PresentationChoice{{ID: "apply", Label: "Apply"}}}}, nil
				}},
				Files:         map[string]FileRespond{"pick": func(context.Context, Request, FileResult) (Result, error) { return cont() }},
				Presentations: map[string]Respond{"choose": func(context.Context, Request, PresentationResult) (Result, error) { return cont() }},
				Services: map[string]ServiceRespond{"save-photo": func(context.Context, Request, ServiceResult) (Result, error) {
					t.Error("unadmitted photo save continued")
					return Result{}, nil
				}},
			}, RuntimeOptions{}, photosHello("android", SupportAvailable, []string{photos.Save}, CapabilityFiles, CapabilityPresentation))

			shown := runFileAction(t, rt, conn, inst, "open", "open")
			if shown.Error != nil {
				t.Fatal(shown.Error)
			}
			result := Command{Kind: kind, Connection: conn, Instance: inst, RequestID: "result"}
			if kind == "file-result" {
				result.FileID, result.FileResult = shown.FileID, &FileResult{Status: EffectCompleted, File: &files.Document{Name: "notes.txt", MediaType: "text/plain", Data: []byte("notes")}}
			} else {
				result.PresentationID, result.Choice = shown.PresentationID, "apply"
			}
			for _, attempt := range []string{"first reply", "duplicate reply"} {
				if reply := presentationCommand(t, rt, result); reply.Error != nil || reply.Response == nil || reply.ServiceID != "" || reply.Response.Service != nil {
					t.Fatalf("%s failed or leaked service: %+v", attempt, reply)
				}
			}
			result.Kind = "complete"
			assertRefusedCode(t, presentationCommand(t, rt, result), "invalid_request", "continuation SavePhoto")
			if calls != 1 {
				t.Fatalf("continuation called %d times, want 1", calls)
			}
		})
	}
}

func TestSavePhotoRequiresExplicitNonCommittingActionAndRefusesContinuations(t *testing.T) {
	ctx := t.Context()
	saveReq := &ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "pic.jpg", MediaType: "image/jpeg", Data: testPhotoBytes(t, false)}}

	for _, tc := range []struct {
		name          string
		commit, clear bool
		saved         *SavedState
		want          string
	}{
		{"committing action", true, false, nil, "non-committing action"},
		{"clear draft", false, true, nil, "preserves the screen and editor"},
		{"saved state", false, false, &SavedState{Route: "/", DraftKey: "k"}, "preserves the screen and editor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Photo", Actions: []Action{{ID: "save", Label: "Save", Commit: tc.commit}}, Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "text"}}}}, nil
				},
				Actions: map[string]Handle{"save": func(context.Context, Request) (Result, error) {
					return Result{Service: saveReq, ClearDraft: tc.clear, Saved: tc.saved}, nil
				}},
				Services: map[string]ServiceRespond{"save-photo": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Dispatch(ctx, "/", "save", nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Dispatch error = %v, want substring %q", err, tc.want)
			}
		})
	}

	t.Run("service continuation refused", func(t *testing.T) {
		rt, conn, inst := openClipApp(t, Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Photo", Text: "Chain check", Actions: []Action{{ID: "check", Label: "Check"}}}, nil
			},
			Actions: map[string]Handle{"check": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "net", Network: &network.Request{Operation: network.Status}}}, nil
			}},
			Services: map[string]ServiceRespond{
				"net": func(context.Context, Request, ServiceResult) (Result, error) { return Result{Service: saveReq}, nil },
				"save-photo": func(context.Context, Request, ServiceResult) (Result, error) {
					t.Error("continuation-initiated SavePhoto must not run")
					return Result{}, nil
				},
			},
		}, RuntimeOptions{}, photosHello("android", SupportAvailable, []string{photos.Save}, CapabilityNetwork))
		netAdmitted := runFileAction(t, rt, conn, inst, "net-act", "check")
		if netAdmitted.Error != nil || netAdmitted.ServiceID == "" {
			t.Fatalf("network service not admitted: %+v", netAdmitted)
		}
		settle := Command{
			Kind: "service-result", Connection: conn, Instance: inst, RequestID: "net-settle", ServiceID: netAdmitted.ServiceID, Revision: 1,
			ServiceResult: &ServiceResult{Status: EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi", Validated: true}},
		}
		if first := serviceCommand(t, ctx, rt, settle); first.Error != nil || (first.Response != nil && first.Response.Service != nil) {
			t.Fatalf("service-result leaked SavePhoto before complete: %+v", first)
		}
		settle.Kind = "complete"
		assertRefusedCode(t, serviceCommand(t, ctx, rt, settle), "invalid_request", "service continuation SavePhoto")
	})

	t.Run("continuation cannot change draft or open task", func(t *testing.T) {
		rt, conn, inst := openClipApp(t, Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Photo", Text: "Save photo", Actions: []Action{{ID: "save", Label: "Save"}}}, nil
			},
			Actions:  map[string]Handle{"save": func(context.Context, Request) (Result, error) { return Result{Service: saveReq}, nil }},
			Services: map[string]ServiceRespond{"save-photo": func(context.Context, Request, ServiceResult) (Result, error) { return Result{ClearDraft: true}, nil }},
		}, RuntimeOptions{}, photosHello("android", SupportAvailable, []string{photos.Save}))
		admitted := runFileAction(t, rt, conn, inst, "save-act", "save")
		if reply := serviceCommand(t, ctx, rt, Command{
			Kind: "service-result", Connection: conn, Instance: inst, RequestID: "save-settle", ServiceID: admitted.ServiceID, Revision: 1,
			ServiceResult: &ServiceResult{Status: EffectCompleted, SavePhoto: &photos.SaveResult{Saved: true}},
		}); reply.Error == nil {
			t.Fatalf("SavePhoto continuation was allowed to clear draft: %+v", reply)
		}
	})
}

func TestPhotoPickOperationGating(t *testing.T) {
	ctx := t.Context()
	jpegBytes := testPhotoBytes(t, false)
	for _, tc := range []struct {
		name, renderer     string
		support            Support
		operations         []string
		wantPick, wantSave bool
	}{
		{"android save-only refuses pick and admits save", "android", SupportAvailable, []string{photos.Save}, false, true},
		{"android library+save admits both", "android", SupportAvailable, []string{photos.PickLibrary, photos.Save}, true, true},
		{"android library-only admits pick and refuses save", "android", SupportAvailable, []string{photos.PickLibrary}, true, false},
		{"legacy available without operations admits pick only", "uikit", SupportAvailable, nil, true, false},
		{"legacy fallback without operations admits pick only", "webview", SupportFallback, nil, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := NewWithExtensions("/photos", []extension.Definition{extphotos.Definition()}, Route{
				Path: "/photos",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Photos", Text: "Pick or save", Actions: []Action{
						{ID: "pick-photo", Label: "Choose photo"}, {ID: "pick-ext", Label: "Choose photo via extension"}, {ID: "save-photo", Label: "Save photo"},
					}}, nil
				},
				Actions: map[string]Handle{
					"pick-photo": func(context.Context, Request) (Result, error) {
						return Result{Files: &FileRequest{ID: "photo", Photo: &photos.Request{Title: "Choose", Source: photos.Library, MaxBytes: files.MaxBytes, MaxDimension: 16}}}, nil
					},
					"pick-ext": func(context.Context, Request) (Result, error) {
						op, err := extphotos.Acquire(photos.Request{Title: "Choose", Source: photos.Library, MaxBytes: files.MaxBytes, MaxDimension: 16})
						if err != nil {
							return Result{}, err
						}
						return Result{Files: &FileRequest{ID: "photo", Extension: op}}, nil
					},
					"save-photo": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "shot.jpg", MediaType: "image/jpeg", Data: bytes.Clone(jpegBytes)}}}, nil
					},
				},
				Files: map[string]FileRespond{"photo": func(context.Context, Request, FileResult) (Result, error) {
					return Result{Announcement: "Attached"}, nil
				}},
				Services: map[string]ServiceRespond{"save-photo": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Announcement: "Saved"}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			conn := connectServiceFixture(t, rt, photosHello(tc.renderer, tc.support, tc.operations))
			opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: conn, Route: "/photos"})
			if opened.Error != nil {
				t.Fatalf("open failed: %+v", opened.Error)
			}
			for _, actionID := range []string{"pick-photo", "pick-ext"} {
				cmd := Command{Kind: "action", Connection: conn, Instance: opened.Instance, RequestID: actionID + "-1", Action: actionID, Revision: opened.Revision}
				if reply := serviceCommand(t, ctx, rt, cmd); reply.Error != nil {
					t.Fatalf("%s action failed: %+v", actionID, reply.Error)
				}
				cmd.Kind = "complete"
				completed := serviceCommand(t, ctx, rt, cmd)
				if !tc.wantPick {
					if completed.Error == nil || completed.Error.Code != "unsupported" || completed.FileID != "" || (completed.Response != nil && completed.Response.Files != nil) {
						t.Fatalf("%s was not refused up front as unsupported: %+v", actionID, completed)
					}
					continue
				}
				if completed.Error != nil || completed.FileID == "" || completed.Response == nil || completed.Response.Files == nil {
					t.Fatalf("%s was not admitted: %+v", actionID, completed)
				}
				cancel := Command{Kind: "file-result", Connection: conn, Instance: opened.Instance, RequestID: actionID + "-cancel", FileID: completed.FileID, Revision: completed.Revision, FileResult: &FileResult{Status: EffectCancelled}}
				if reply := serviceCommand(t, ctx, rt, cancel); reply.Error != nil {
					t.Fatalf("%s cancel failed: %+v", actionID, reply.Error)
				}
				cancel.Kind = "complete"
				if reply := serviceCommand(t, ctx, rt, cancel); reply.Error != nil {
					t.Fatalf("%s cancel complete failed: %+v", actionID, reply.Error)
				}
				opened.Revision = cancel.Revision
			}
			saveCmd := Command{Kind: "action", Connection: conn, Instance: opened.Instance, RequestID: "save-1", Action: "save-photo", Revision: opened.Revision}
			if reply := serviceCommand(t, ctx, rt, saveCmd); reply.Error != nil {
				t.Fatalf("save action failed: %+v", reply.Error)
			}
			saveCmd.Kind = "complete"
			saveCompleted := serviceCommand(t, ctx, rt, saveCmd)
			if !tc.wantSave {
				assertRefusedCode(t, saveCompleted, "unsupported", "save unsupported")
			} else if saveCompleted.Error != nil || saveCompleted.ServiceID == "" || saveCompleted.Response == nil || saveCompleted.Response.Service == nil || saveCompleted.Response.Service.SavePhoto == nil {
				t.Fatalf("save was not admitted: %+v", saveCompleted)
			}
		})
	}
}
