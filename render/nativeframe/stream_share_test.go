package nativeframe

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestStreamShareAdvertisementAndLegacyDowngrade(t *testing.T) {
	services := DesktopServices{
		ShareText:        func(string, string, func(nativeui.EffectStatus)) {},
		ShareFiles:       func(sharing.Request, func(nativeui.EffectStatus)) {},
		ShareStreamFiles: func(context.Context, sharing.Request, func(nativeui.EffectStatus)) {},
	}
	for _, renderer := range []string{"win32", "gpu", "gtk", "appkit"} {
		hello := &nativeui.Hello{Renderer: renderer}
		services.advertise(hello)
		want := []string{sharing.ShareText, sharing.ShareFiles}
		if renderer == "win32" || renderer == "gpu" {
			want = append(want, sharing.ShareStreamFiles)
		}
		if got := hello.Operations[nativeui.CapabilitySharing]; !slices.Equal(got, want) {
			t.Fatalf("%s sharing operations = %v, want %v", renderer, got, want)
		}
	}

	// Legacy runtime rejection strips only stream-files while keeping text and files.
	hello := &nativeui.Hello{
		Renderer: "win32",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilitySharing: nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{
			nativeui.CapabilitySharing: {sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles},
		},
	}
	rejected := nativeui.Reply{
		Error: &nativeui.ActionError{
			Code:    "protocol",
			Message: `nativeui: invalid operation "stream-files" for capability "sharing/v1"`,
		},
	}
	if !omitLegacyOperation(hello, rejected) {
		t.Fatal("omitLegacyOperation did not strip stream-files")
	}
	if got := hello.Operations[nativeui.CapabilitySharing]; !slices.Equal(got, []string{sharing.ShareText, sharing.ShareFiles}) {
		t.Fatalf("after legacy downgrade: %v", got)
	}
}

func TestControllerStreamShareLifecycleAndCancellation(t *testing.T) {
	payload := bytes.Repeat([]byte{0x33, 0x77}, 768*1024) // 1.5 MiB
	var imported *files.Handle
	var outcomes []nativeui.ServiceResult

	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Stream Share",
				Form:  &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "draft"}}},
				Actions: []nativeui.Action{
					{ID: "pick", Label: "Pick"},
					{ID: "share", Label: "Share"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:         "pick",
					StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 4 << 20},
				}}, nil
			},
			"share": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID: "share",
					Share: &sharing.Request{
						Title:       "Large share",
						Text:        "Attached",
						StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(imported)},
					},
				}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"pick": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				imported = result.Handle
				return nativeui.Result{Announcement: "Imported"}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"share": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				return nativeui.Result{Announcement: outcome.Message}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var activeCtx context.Context
	var activeAnswer func(nativeui.EffectStatus)
	var receivedSize int64
	surf := &streamShareTestSurface{
		t:       t,
		payload: payload,
		services: DesktopServices{
			ShareStreamFiles: func(ctx context.Context, req sharing.Request, answer func(nativeui.EffectStatus)) {
				activeCtx = ctx
				activeAnswer = answer
				if len(req.StreamFiles) == 1 {
					receivedSize = req.StreamFiles[0].Size
				}
			},
		},
	}
	app := App{
		Name: "Test",
		Root: uiApp.Root,
		Start: func(string) error {
			return nil
		},
		Stop: func() error { return nil },
		Command: func(encoded string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(encoded), &cmd); err != nil {
				return "", err
			}
			return rt.CommandJSON(context.Background(), encoded)
		},
	}
	r := Renderer{
		Name: "gpu",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityFiles:      nativeui.SupportAvailable,
		},
	}
	ctrl := NewController(r, app, surf, func(work func() func()) { work()() })
	ctrl.Start(t.TempDir())
	defer ctrl.Shutdown()

	ctrl.Action(0, "pick")
	if imported == nil {
		t.Fatal("pick did not import handle")
	}
	t.Cleanup(func() { imported.Close() })

	// 1. Successful completion
	ctrl.Action(0, "share")
	if !ctrl.SharingStreamFiles() || activeAnswer == nil || receivedSize != int64(len(payload)) {
		t.Fatalf("stream share did not start: active=%t size=%d", ctrl.SharingStreamFiles(), receivedSize)
	}
	activeAnswer(nativeui.EffectCompleted)
	if ctrl.SharingStreamFiles() || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCompleted {
		t.Fatalf("stream share did not settle completed: active=%t outcomes=%+v", ctrl.SharingStreamFiles(), outcomes)
	}

	// 2. Cancellation via CancelStreamShare cancels ctx and settles once.
	activeCtx, activeAnswer = nil, nil
	ctrl.Action(0, "share")
	if !ctrl.SharingStreamFiles() || activeCtx == nil {
		t.Fatal("second stream share did not start")
	}
	ctrl.CancelStreamShare()
	if activeCtx.Err() == nil || ctrl.SharingStreamFiles() || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("cancel failed: ctxErr=%v active=%t outcomes=%+v", activeCtx.Err(), ctrl.SharingStreamFiles(), outcomes)
	}
	// Late callback from worker is ignored.
	activeAnswer(nativeui.EffectCompleted)
	if len(outcomes) != 2 {
		t.Fatalf("late callback settled twice: %+v", outcomes)
	}
}

type streamShareTestSurface struct {
	t        *testing.T
	payload  []byte
	services DesktopServices
}

func (s *streamShareTestSurface) Changed()                           {}
func (s *streamShareTestSurface) Alert(string)                       {}
func (s *streamShareTestSurface) Ask(LeavePrompt, func(string))      {}
func (s *streamShareTestSurface) After(time.Duration, func()) func() { return func() {} }
func (s *streamShareTestSurface) DesktopServices() DesktopServices   { return s.services }
func (s *streamShareTestSurface) Present(PresentView, func(string, []string)) {
}
func (s *streamShareTestSurface) StreamFile(id string, _ nativeui.FileRequest, answer func(nativeui.FileResult)) {
	if err := filebridge.BeginImport(id, s.t.TempDir(), "large.bin", "application/octet-stream"); err != nil {
		s.t.Fatal(err)
	}
	for offset := 0; offset < len(s.payload); offset += filebridge.ChunkSize {
		end := min(offset+filebridge.ChunkSize, len(s.payload))
		if err := filebridge.WriteImport(id, s.payload[offset:end]); err != nil {
			s.t.Fatal(err)
		}
	}
	if err := filebridge.FinishImport(id); err != nil {
		s.t.Fatal(err)
	}
	answer(nativeui.FileResult{Status: nativeui.EffectCompleted})
}
