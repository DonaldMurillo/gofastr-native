package nativeui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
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

func TestPhotosThroughCommandBoundary(t *testing.T) {
	var saved atomic.Int32
	app, err := New("/photos", Route{Path: "/photos", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Photos", Text: "Choose a source", Actions: []Action{{ID: "library", Label: "Choose photo"}, {ID: "camera", Label: "Take photo"}}}, nil
	}, Actions: map[string]Handle{
		"library": func(context.Context, Request) (Result, error) {
			return Result{Files: &FileRequest{ID: "photo", Commit: true, Photo: &photos.Request{Title: "Choose", Source: photos.Library, MaxBytes: files.MaxBytes, MaxDimension: 16}}}, nil
		},
		"camera": func(context.Context, Request) (Result, error) {
			return Result{Files: &FileRequest{ID: "photo", Commit: true, Photo: &photos.Request{Title: "Capture", Source: photos.Camera, MaxBytes: files.MaxBytes, MaxDimension: 16}}}, nil
		},
	}, Files: map[string]FileRespond{"photo": func(context.Context, Request, FileResult) (Result, error) {
		saved.Add(1)
		return Result{Announcement: "Photo attached"}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	connection := presentationCommand(t, runtime, Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityPhotos: SupportFallback,
	}}}).Connection
	opened := presentationCommand(t, runtime, Command{Kind: "open", Connection: connection, Route: "/photos"})
	start := Command{Kind: "action", Connection: connection, Instance: opened.Instance, RequestID: "camera", Action: "camera"}
	presentationCommand(t, runtime, start)
	start.Kind = "complete"
	if reply := presentationCommand(t, runtime, start); reply.Error == nil || reply.Error.Code != "unsupported" || reply.FileID != "" {
		t.Fatalf("camera availability was inferred from library support: %+v", reply)
	}
	start.Kind, start.RequestID, start.Action = "action", "library", "library"
	presentationCommand(t, runtime, start)
	start.Kind = "complete"
	shown := presentationCommand(t, runtime, start)
	if shown.Error != nil || shown.FileID == "" || shown.Response.Files.Photo.Source != photos.Library {
		t.Fatalf("library fallback required unrelated files/camera capability: %+v", shown)
	}
	finish := Command{Kind: "file-result", Connection: connection, Instance: opened.Instance, RequestID: "result", FileID: shown.FileID,
		FileResult: &FileResult{Status: EffectCompleted, File: &files.Document{Name: "fake.jpg", MediaType: "image/jpeg", Data: []byte("not a JPEG")}}}
	if reply := presentationCommand(t, runtime, finish); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatal("accepted an image label without real JPEG bytes")
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil); err != nil {
		t.Fatal(err)
	}
	finish.FileResult.File = &files.Document{Name: "photo.jpg", MediaType: "image/jpeg", Data: encoded.Bytes()}
	for attempt := 0; attempt < 2; attempt++ {
		if reply := presentationCommand(t, runtime, finish); reply.Error != nil {
			t.Fatal(reply.Error)
		}
	}
	finish.Kind = "complete"
	if reply := presentationCommand(t, runtime, finish); reply.Error != nil || reply.Response.Announcement != "Photo attached" {
		t.Fatalf("photo did not settle: %+v", reply)
	}
	start.Kind, start.RequestID = "action", "another-library"
	presentationCommand(t, runtime, start)
	start.Kind = "complete"
	shown = presentationCommand(t, runtime, start)
	finish.Kind, finish.RequestID, finish.FileID, finish.FileResult = "file-result", "cancel", shown.FileID, &FileResult{Status: EffectCancelled}
	presentationCommand(t, runtime, finish)
	finish.Kind = "complete"
	presentationCommand(t, runtime, finish)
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
		if err := validateFiles(request, handlers, nil); err == nil {
			t.Fatalf("accepted invalid photo request: %+v", request)
		}
	}
}

func testPhotoBytes(t *testing.T, asPNG bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 12, 8))
	if asPNG {
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := jpeg.Encode(&buf, img, nil); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

func TestSavePhotoValidationAndResultAcceptance(t *testing.T) {
	jpegBytes := testPhotoBytes(t, false)
	pngBytes := testPhotoBytes(t, true)
	valid := ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "shot.jpg", MediaType: "image/jpeg", Data: jpegBytes}}
	if err := valid.Validate(); err != nil || valid.capability() != CapabilityPhotos {
		t.Fatalf("valid JPEG save request rejected: %v", err)
	}
	validPNG := ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "shot.png", MediaType: "image/png", Data: pngBytes}}
	if err := validPNG.Validate(); err != nil || validPNG.capability() != CapabilityPhotos {
		t.Fatalf("valid PNG save request rejected: %v", err)
	}
	committing := valid
	committing.Commit = true
	if committing.Validate() == nil {
		t.Fatal("accepted committing photo save service")
	}
	competing := valid
	competing.Clipboard = &sharing.Clipboard{Text: "copy"}
	if competing.Validate() == nil {
		t.Fatal("accepted competing service with SavePhoto")
	}
	corrupt := ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "shot.jpg", MediaType: "image/jpeg", Data: []byte("corrupt")}}
	if corrupt.Validate() == nil {
		t.Fatal("accepted corrupt image in SavePhoto")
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
	other := ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Text: "hi"}}
	if other.accept(ServiceResult{Status: EffectCompleted, SavePhoto: &photos.SaveResult{Saved: true}}) == nil {
		t.Fatal("accepted unrelated SavePhoto result on non-photo service")
	}
}

func TestSavePhotoNegotiationAdmissionAndSettlement(t *testing.T) {
	ctx := t.Context()
	pngBytes := testPhotoBytes(t, true)
	encodedB64 := base64.StdEncoding.EncodeToString(pngBytes)

	for _, tc := range []struct {
		name       string
		renderer   string
		support    Support
		operations []string
		wantAdmit  bool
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
					return Screen{
						Title:   "Editor",
						Actions: []Action{{ID: "save-photo", Label: "Save to Photos"}},
						Form:    &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "text", Value: "saved"}}},
					}, nil
				},
				Actions: map[string]Handle{
					"save-photo": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{
							ID:        "save-photo",
							SavePhoto: &photos.SaveRequest{Name: "export.png", MediaType: "image/png", Data: bytes.Clone(pngBytes)},
						}}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"save-photo": func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
						continuations++
						if outcome.Status != EffectCompleted || outcome.SavePhoto == nil || !outcome.SavePhoto.Saved {
							t.Errorf("unexpected save outcome: %+v", outcome)
						}
						if req.Values["body"] != "live draft" {
							t.Errorf("continuation lost live draft: %v", req.Values)
						}
						return Result{Announcement: "Saved to photo library."}, nil
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{Observer: func(ev TraceEvent) {
				traces = append(traces, ev)
			}})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{
				Minimum: 1, Maximum: 1, Renderer: tc.renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable,
					CapabilityEditor:     SupportAvailable,
				},
			}
			if tc.support != "" {
				hello.Capabilities[CapabilityPhotos] = tc.support
			}
			if len(tc.operations) > 0 {
				hello.Operations = map[Capability][]string{CapabilityPhotos: tc.operations}
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			if connected.Error != nil {
				t.Fatalf("hello failed: %+v", connected.Error)
			}
			if got := connected.Contract.OperationSupport(CapabilityPhotos, photos.Save) == SupportAvailable; got != tc.wantAdmit {
				t.Fatalf("OperationSupport(photos/v1, save) available = %v, want %v", got, tc.wantAdmit)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/editor"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			cmd := Command{
				Kind: "action", Connection: connected.Connection, Instance: opened.Instance,
				RequestID: "save-1", Action: "save-photo", Revision: 1, Values: map[string]string{"body": "draft"},
			}
			actionReply := serviceCommand(t, ctx, runtime, cmd)
			if actionReply.Error != nil || actionReply.ServiceID != "" || actionReply.Response == nil || actionReply.Response.Service != nil {
				t.Fatalf("raw action exposed unadmitted SavePhoto payload: %+v", actionReply)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, cmd)
			if !tc.wantAdmit {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" || admitted.Response.Service != nil || continuations != 0 {
					t.Fatalf("unsupported save was admitted: %+v", admitted)
				}
				session := runtime.sessions[opened.Instance]
				session.mu.Lock()
				retained := session.actions["save-1"].response.Service
				session.mu.Unlock()
				if retained != nil {
					t.Fatalf("refused save action record retained SavePhoto payload: %+v", retained)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || admitted.Response.Service.SavePhoto == nil {
				t.Fatalf("save was not admitted: %+v", admitted)
			}
			session := runtime.sessions[opened.Instance]
			session.mu.Lock()
			retainedAfterAdmit := session.actions["save-1"].response.Service
			session.mu.Unlock()
			if retainedAfterAdmit != nil {
				t.Fatalf("admitted save action record retained SavePhoto payload: %+v", retainedAfterAdmit)
			}
			if !bytes.Equal(admitted.Response.Service.SavePhoto.Data, pngBytes) {
				t.Fatal("admitted SavePhoto data did not match")
			}

			// Invalid settlement (missing SavePhoto result) must fail validation without echoing raw bytes.
			badSettle := Command{
				Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance,
				RequestID: "bad-settle", ServiceID: admitted.ServiceID, Revision: 2,
				Values:        map[string]string{"body": "live draft"},
				ServiceResult: &ServiceResult{Status: EffectCompleted},
			}
			badReply := serviceCommand(t, ctx, runtime, badSettle)
			if badReply.Error == nil || badReply.Error.Code != "validation" {
				t.Fatalf("missing SavePhoto result was accepted: %+v", badReply)
			}
			badJSON, _ := json.Marshal(badReply)
			if strings.Contains(string(badJSON), encodedB64) {
				t.Fatal("settlement error echoed raw image payload")
			}

			// Valid settlement completes once and preserves live draft.
			goodSettle := badSettle
			goodSettle.RequestID = "good-settle"
			goodSettle.ServiceResult = &ServiceResult{Status: EffectCompleted, SavePhoto: &photos.SaveResult{Saved: true}}
			for range 2 {
				if reply := serviceCommand(t, ctx, runtime, goodSettle); reply.Error != nil || reply.Response.Announcement != "Saved to photo library." {
					t.Fatalf("valid save settlement failed: %+v", reply)
				}
			}
			goodSettle.Kind = "complete"
			settled := serviceCommand(t, ctx, runtime, goodSettle)
			if settled.Error != nil || continuations != 1 || !settled.Editor.Dirty || settled.Editor.Values["body"] != "live draft" {
				t.Fatalf("save settlement lost draft or replayed continuation: %+v, calls=%d", settled, continuations)
			}

			// Replaying the original action's complete must not reissue the settled photo bytes.
			replayed := serviceCommand(t, ctx, runtime, cmd)
			if replayed.ServiceID != "" || (replayed.Response != nil && replayed.Response.Service != nil) {
				t.Fatalf("settled photo save was reissued: %+v", replayed)
			}

			// Verify traces never contain raw image bytes or base64 payload.
			traceJSON, _ := json.Marshal(traces)
			if strings.Contains(string(traceJSON), encodedB64) || strings.Contains(string(traceJSON), "export.png") {
				t.Fatalf("trace leaked photo payload or filename: %s", traceJSON)
			}
		})
	}
}

func TestSavePhotoRefusedFromFileAndPresentationContinuations(t *testing.T) {
	save := &ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{
		Name: "private.png", MediaType: "image/png", Data: testPhotoBytes(t, true),
	}}
	for _, kind := range []string{"file-result", "respond"} {
		t.Run(kind, func(t *testing.T) {
			var calls int
			continuation := func() (Result, error) {
				calls++
				return Result{Service: save}, nil
			}
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Photo", Text: "Choose a source", Actions: []Action{{ID: "open", Label: "Open"}}}, nil
				},
				Actions: map[string]Handle{"open": func(context.Context, Request) (Result, error) {
					if kind == "file-result" {
						return Result{Files: &FileRequest{ID: "pick", Pick: &files.Pick{Title: "Choose", MaxBytes: files.MaxBytes}}}, nil
					}
					return Result{Presentation: &Presentation{ID: "choose", Kind: PresentationSheet, Title: "Choose",
						Choices: []PresentationChoice{{ID: "apply", Label: "Apply"}}}}, nil
				}},
				Files: map[string]FileRespond{"pick": func(context.Context, Request, FileResult) (Result, error) {
					return continuation()
				}},
				Presentations: map[string]Respond{"choose": func(context.Context, Request, PresentationResult) (Result, error) {
					return continuation()
				}},
				Services: map[string]ServiceRespond{"save-photo": func(context.Context, Request, ServiceResult) (Result, error) {
					t.Error("unadmitted photo save continued")
					return Result{}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			connected := presentationCommand(t, runtime, Command{Kind: "hello", Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: "android",
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
					CapabilityFiles: SupportAvailable, CapabilityPresentation: SupportAvailable, CapabilityPhotos: SupportAvailable,
				},
				Operations: map[Capability][]string{CapabilityPhotos: {photos.Save}},
			}})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			opened := presentationCommand(t, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			command := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "open", Action: "open"}
			if reply := presentationCommand(t, runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			shown := presentationCommand(t, runtime, command)
			if shown.Error != nil {
				t.Fatal(shown.Error)
			}
			result := Command{Kind: kind, Connection: connected.Connection, Instance: opened.Instance, RequestID: "result"}
			if kind == "file-result" {
				result.FileID = shown.FileID
				result.FileResult = &FileResult{Status: EffectCompleted, File: &files.Document{
					Name: "notes.txt", MediaType: "text/plain", Data: []byte("notes"),
				}}
			} else {
				result.PresentationID, result.Choice = shown.PresentationID, "apply"
			}
			for _, attempt := range []string{"first reply", "duplicate reply"} {
				reply := presentationCommand(t, runtime, result)
				if reply.Error != nil || reply.Response == nil {
					t.Fatalf("%s failed: %+v", attempt, reply)
				}
				if reply.ServiceID != "" || reply.Response.Service != nil {
					t.Errorf("%s exposed an unadmitted photo save", attempt)
				}
			}
			result.Kind = "complete"
			completed := presentationCommand(t, runtime, result)
			if completed.Error == nil || completed.Error.Code != "invalid_request" || completed.ServiceID != "" ||
				(completed.Response != nil && completed.Response.Service != nil) {
				t.Fatalf("completion did not refuse the photo save: %+v", completed)
			}
			if calls != 1 {
				t.Fatalf("continuation called %d times, want 1", calls)
			}
		})
	}
}

func TestSavePhotoRequiresExplicitNonCommittingActionAndRefusesContinuations(t *testing.T) {
	ctx := t.Context()
	jpegBytes := testPhotoBytes(t, false)
	saveReq := &ServiceRequest{ID: "save-photo", SavePhoto: &photos.SaveRequest{Name: "pic.jpg", MediaType: "image/jpeg", Data: jpegBytes}}

	// 1. Committing action and editor-mutating results are refused.
	for _, tc := range []struct {
		name   string
		commit bool
		clear  bool
		saved  *SavedState
		want   string
	}{
		{"committing action", true, false, nil, "non-committing action"},
		{"clear draft", false, true, nil, "preserves the screen and editor"},
		{"saved state", false, false, &SavedState{Route: "/", DraftKey: "k"}, "preserves the screen and editor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Photo", Actions: []Action{{ID: "save", Label: "Save", Commit: tc.commit}},
						Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "text"}}}}, nil
				},
				Actions: map[string]Handle{"save": func(context.Context, Request) (Result, error) {
					return Result{Service: saveReq, ClearDraft: tc.clear, Saved: tc.saved}, nil
				}},
				Services: map[string]ServiceRespond{"save-photo": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Dispatch(ctx, "/", "save", nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Dispatch error = %v, want substring %q", err, tc.want)
			}
		})
	}

	// 2. Service continuation attempting to start SavePhoto is refused with invalid_request.
	t.Run("service continuation refused", func(t *testing.T) {
		app, err := New("/", Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Photo", Text: "Chain check", Actions: []Action{{ID: "check", Label: "Check"}}}, nil
			},
			Actions: map[string]Handle{
				"check": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "net", Network: &network.Request{Operation: network.Status}}}, nil
				},
			},
			Services: map[string]ServiceRespond{
				"net": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Service: saveReq}, nil
				},
				"save-photo": func(context.Context, Request, ServiceResult) (Result, error) {
					t.Error("continuation-initiated SavePhoto must not run")
					return Result{}, nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		runtime, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
			Minimum: 1, Maximum: 1, Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
				CapabilityNetwork: SupportAvailable, CapabilityPhotos: SupportAvailable,
			},
			Operations: map[Capability][]string{CapabilityPhotos: {photos.Save}},
		}})
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
		start := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "net-act", Action: "check", Revision: 1}
		serviceCommand(t, ctx, runtime, start)
		start.Kind = "complete"
		netAdmitted := serviceCommand(t, ctx, runtime, start)
		if netAdmitted.Error != nil || netAdmitted.ServiceID == "" {
			t.Fatalf("network service not admitted: %+v", netAdmitted)
		}
		settle := Command{
			Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance,
			RequestID: "net-settle", ServiceID: netAdmitted.ServiceID, Revision: 1,
			ServiceResult: &ServiceResult{Status: EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi", Validated: true}},
		}
		first := serviceCommand(t, ctx, runtime, settle)
		if first.Error != nil || (first.Response != nil && first.Response.Service != nil) {
			t.Fatalf("service-result leaked SavePhoto before complete: %+v", first)
		}
		settle.Kind = "complete"
		completed := serviceCommand(t, ctx, runtime, settle)
		if completed.Error == nil || completed.Error.Code != "invalid_request" || completed.ServiceID != "" ||
			(completed.Response != nil && completed.Response.Service != nil) {
			t.Fatalf("service continuation SavePhoto was not refused with invalid_request: %+v", completed)
		}
	})

	// 3. SavePhoto continuation cannot mutate the draft or open another task.
	t.Run("continuation cannot change draft or open task", func(t *testing.T) {
		app, err := New("/", Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Photo", Text: "Save photo", Actions: []Action{{ID: "save", Label: "Save"}}}, nil
			},
			Actions: map[string]Handle{
				"save": func(context.Context, Request) (Result, error) { return Result{Service: saveReq}, nil },
			},
			Services: map[string]ServiceRespond{
				"save-photo": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{ClearDraft: true}, nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		runtime, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
			Minimum: 1, Maximum: 1, Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityPhotos: SupportAvailable,
			},
			Operations: map[Capability][]string{CapabilityPhotos: {photos.Save}},
		}})
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
		cmd := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "save-act", Action: "save", Revision: 1}
		serviceCommand(t, ctx, runtime, cmd)
		cmd.Kind = "complete"
		admitted := serviceCommand(t, ctx, runtime, cmd)
		settle := Command{
			Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance,
			RequestID: "save-settle", ServiceID: admitted.ServiceID, Revision: 1,
			ServiceResult: &ServiceResult{Status: EffectCompleted, SavePhoto: &photos.SaveResult{Saved: true}},
		}
		if reply := serviceCommand(t, ctx, runtime, settle); reply.Error == nil {
			t.Fatalf("SavePhoto continuation was allowed to clear draft: %+v", reply)
		}
	})
}

func TestPhotoPickOperationGating(t *testing.T) {
	ctx := t.Context()
	jpegBytes := testPhotoBytes(t, false)

	for _, tc := range []struct {
		name       string
		renderer   string
		support    Support
		operations []string
		wantPick   bool
		wantSave   bool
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
					return Screen{
						Title: "Photos",
						Text:  "Pick or save",
						Actions: []Action{
							{ID: "pick-photo", Label: "Choose photo"},
							{ID: "pick-ext", Label: "Choose photo via extension"},
							{ID: "save-photo", Label: "Save photo"},
						},
					}, nil
				},
				Actions: map[string]Handle{
					"pick-photo": func(context.Context, Request) (Result, error) {
						return Result{Files: &FileRequest{
							ID:    "photo",
							Photo: &photos.Request{Title: "Choose", Source: photos.Library, MaxBytes: files.MaxBytes, MaxDimension: 16},
						}}, nil
					},
					"pick-ext": func(context.Context, Request) (Result, error) {
						op, err := extphotos.Acquire(photos.Request{Title: "Choose", Source: photos.Library, MaxBytes: files.MaxBytes, MaxDimension: 16})
						if err != nil {
							return Result{}, err
						}
						return Result{Files: &FileRequest{ID: "photo", Extension: op}}, nil
					},
					"save-photo": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{
							ID:        "save-photo",
							SavePhoto: &photos.SaveRequest{Name: "shot.jpg", MediaType: "image/jpeg", Data: bytes.Clone(jpegBytes)},
						}}, nil
					},
				},
				Files: map[string]FileRespond{
					"photo": func(context.Context, Request, FileResult) (Result, error) {
						return Result{Announcement: "Attached"}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"save-photo": func(context.Context, Request, ServiceResult) (Result, error) {
						return Result{Announcement: "Saved"}, nil
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{
				Minimum: 1, Maximum: 1, Renderer: tc.renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable,
					CapabilityEditor:     SupportAvailable,
					CapabilityPhotos:     tc.support,
				},
			}
			if len(tc.operations) > 0 {
				hello.Operations = map[Capability][]string{CapabilityPhotos: tc.operations}
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			if connected.Error != nil {
				t.Fatalf("hello failed: %+v", connected.Error)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/photos"})
			if opened.Error != nil {
				t.Fatalf("open failed: %+v", opened.Error)
			}

			for _, actionID := range []string{"pick-photo", "pick-ext"} {
				reqID := actionID + "-1"
				cmd := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: reqID, Action: actionID, Revision: opened.Revision}
				if reply := serviceCommand(t, ctx, runtime, cmd); reply.Error != nil {
					t.Fatalf("%s action failed: %+v", actionID, reply.Error)
				}
				cmd.Kind = "complete"
				completed := serviceCommand(t, ctx, runtime, cmd)
				if !tc.wantPick {
					if completed.Error == nil || completed.Error.Code != "unsupported" || completed.FileID != "" ||
						(completed.Response != nil && completed.Response.Files != nil) {
						t.Fatalf("%s was not refused up front as unsupported: %+v", actionID, completed)
					}
					continue
				}
				if completed.Error != nil || completed.FileID == "" || completed.Response == nil || completed.Response.Files == nil {
					t.Fatalf("%s was not admitted: %+v", actionID, completed)
				}
				// Cancel the admitted file task so the next action can run.
				cancel := Command{
					Kind: "file-result", Connection: connected.Connection, Instance: opened.Instance,
					RequestID: actionID + "-cancel", FileID: completed.FileID, Revision: completed.Revision,
					FileResult: &FileResult{Status: EffectCancelled},
				}
				if reply := serviceCommand(t, ctx, runtime, cancel); reply.Error != nil {
					t.Fatalf("%s cancel failed: %+v", actionID, reply.Error)
				}
				cancel.Kind = "complete"
				if reply := serviceCommand(t, ctx, runtime, cancel); reply.Error != nil {
					t.Fatalf("%s cancel complete failed: %+v", actionID, reply.Error)
				}
				opened.Revision = cancel.Revision
			}

			saveCmd := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "save-1", Action: "save-photo", Revision: opened.Revision}
			if reply := serviceCommand(t, ctx, runtime, saveCmd); reply.Error != nil {
				t.Fatalf("save action failed: %+v", reply.Error)
			}
			saveCmd.Kind = "complete"
			saveCompleted := serviceCommand(t, ctx, runtime, saveCmd)
			if !tc.wantSave {
				if saveCompleted.Error == nil || saveCompleted.Error.Code != "unsupported" || saveCompleted.ServiceID != "" {
					t.Fatalf("save was not refused as unsupported: %+v", saveCompleted)
				}
			} else if saveCompleted.Error != nil || saveCompleted.ServiceID == "" || saveCompleted.Response == nil || saveCompleted.Response.Service == nil || saveCompleted.Response.Service.SavePhoto == nil {
				t.Fatalf("save was not admitted: %+v", saveCompleted)
			}
		})
	}
}
