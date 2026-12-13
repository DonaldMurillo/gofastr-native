package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestDesktopGPUStreamShareRoundTripAndTeardownCleanup(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "gpu-export.bin")
	payload := bytes.Repeat([]byte{0x22, 0x88, 0xee, 0x11}, 350_000) // ~1.34 MiB (> 1 MiB)
	if err := os.WriteFile(inputPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	var snapshot *files.Handle
	defer func() { snapshot.Close() }()
	var outcomes []nativeui.ServiceResult

	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "GPU Share",
				Form:  &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"}}},
				Actions: []nativeui.Action{
					{ID: "import", Label: "Import"},
					{ID: "share", Label: "Share", Primary: true},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:         "import",
					StreamPick: &files.StreamPick{Title: "Choose file", Extensions: []string{".bin"}, MaxBytes: 4 << 20},
				}}, nil
			},
			"share": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID: "share",
					Share: &sharing.Request{
						Title:       "GPU large share",
						Text:        "Streamed attachment",
						StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(snapshot)},
					},
				}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"import": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				snapshot = result.Handle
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
	backend, err := nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var advertised []string
	app := nativeframe.App{
		Name:  "GPUStreamShare",
		ID:    "dev.example.gpushare",
		Root:  uiApp.Root,
		Start: func(string) error { return nil },
		Stop:  func() error { return nil },
		Command: func(encoded string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(encoded), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "hello" && cmd.Hello != nil {
				advertised = slices.Clone(cmd.Hello.Operations[nativeui.CapabilitySharing])
			}
			return backend.CommandJSON(context.Background(), encoded)
		},
	}

	stageTemp := t.TempDir()
	h := &screensHarness{t: t}
	h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return inputPath, nativeui.EffectCompleted
	}, nil)

	var mu sync.Mutex
	var mode string
	var gotHash [32]byte
	var gotName string
	var enteredPresenter chan struct{}

	serviceCtx, cancelServices := context.WithCancel(t.Context())
	h.w.cancelServices = cancelServices
	h.w.services = nativeframe.DesktopServices{
		ShareText:  func(string, string, func(nativeui.EffectStatus)) {},
		ShareFiles: func(sharing.Request, func(nativeui.EffectStatus)) {},
		ShareStreamFiles: winhost.StreamFileSharer(
			serviceCtx,
			func(use func(uintptr)) { use(0x4321) },
			h.w.post,
			winhost.ShareStreamOptions{
				TempDir: stageTemp,
				Workers: &h.w.serviceWorkers,
				Present: func(ctx context.Context, owner uintptr, title, text string, paths []string, answer func(nativeui.EffectStatus)) {
					if owner != 0x4321 || len(paths) != 1 || title != "GPU large share" || text != "Streamed attachment" {
						t.Errorf("unexpected GPU share presentation: owner=%#x paths=%v title=%q text=%q", owner, paths, title, text)
						answer(nativeui.EffectFailed)
						return
					}
					data, err := os.ReadFile(paths[0])
					if err != nil {
						t.Errorf("read staged file: %v", err)
						answer(nativeui.EffectFailed)
						return
					}
					mu.Lock()
					gotHash = sha256.Sum256(data)
					gotName = filepath.Base(paths[0])
					curMode := mode
					ready := enteredPresenter
					mu.Unlock()
					if ready != nil {
						close(ready)
					}
					switch curMode {
					case "complete":
						answer(nativeui.EffectCompleted)
					case "teardown":
						go func() {
							<-ctx.Done()
							answer(nativeui.EffectCancelled)
						}()
					}
				},
			},
		),
	}

	h.refresh()
	if !slices.Contains(advertised, sharing.ShareStreamFiles) {
		t.Fatalf("Windows GPU hello did not advertise stream-files: %v", advertised)
	}

	h.typeInto("pane0-field-body", "unsaved gpu draft")
	h.w.controller.Action(0, "import")
	h.w.drain()
	if snapshot == nil || snapshot.Info().Size != int64(len(payload)) {
		t.Fatalf("GPU import failed: snapshot=%v", snapshot)
	}
	if err := os.Remove(inputPath); err != nil {
		t.Fatal(err)
	}

	assertStageEmpty := func(label string) {
		t.Helper()
		outgoing := filepath.Join(stageTemp, "gofastr-native-outgoing")
		deadline := time.Now().Add(2 * time.Second)
		for {
			entries, err := os.ReadDir(outgoing)
			if os.IsNotExist(err) || (err == nil && len(entries) == 0) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s left staged files: %v, %v", label, entries, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// 1. Successful > 1 MiB streamed share with draft preservation
	mu.Lock()
	mode, enteredPresenter = "complete", nil
	mu.Unlock()
	h.press("pane0-do-share")
	deadline := time.Now().Add(5 * time.Second)
	for len(outcomes) < 1 && time.Now().Before(deadline) {
		h.w.drain()
		time.Sleep(10 * time.Millisecond)
	}
	if len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCompleted ||
		gotName != "gpu-export.bin" || gotHash != sha256.Sum256(payload) {
		t.Fatalf("GPU stream share failed: outcomes=%+v name=%q", outcomes, gotName)
	}
	assertStageEmpty("completed GPU share")
	state, _ := h.w.controller.State(0)
	if !state.Dirty || state.Values["body"] != "unsaved gpu draft" {
		t.Fatalf("GPU draft lost after stream share: %+v", state)
	}

	// 2. Window teardown while share is presented cancels context and cleans staging directory cleanly
	ready := make(chan struct{})
	mu.Lock()
	mode, enteredPresenter = "teardown", ready
	mu.Unlock()
	h.press("pane0-do-share")
	deadline = time.Now().Add(5 * time.Second)
	for {
		h.w.drain()
		select {
		case <-ready:
			goto teardown
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for GPU presenter")
		}
		time.Sleep(10 * time.Millisecond)
	}
teardown:
	if err := h.w.stopServices(); err != nil {
		t.Fatalf("stopServices: %v", err)
	}
	assertStageEmpty("window teardown")
}
