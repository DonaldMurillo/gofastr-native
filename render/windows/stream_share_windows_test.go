package windows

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

func TestWindowStreamShareRoundTripAndCleanup(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "large-report.bin")
	payload := bytes.Repeat([]byte{0x41, 0x9c, 0x00, 0xfe, 0x73}, 300_000) // ~1.43 MiB (> 1 MiB)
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
				Title: "Stream Share",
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
					StreamPick: &files.StreamPick{Title: "Choose large file", Extensions: []string{".bin"}, MaxBytes: 4 << 20},
				}}, nil
			},
			"share": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID: "share",
					Share: &sharing.Request{
						Title:       "Win32 large share",
						Text:        "Attached binary",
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
	binding := App{
		Name:  "StreamShare",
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

	w := newStreamWindow(t, binding)
	// Confirm default platform services wire ShareStreamFiles when Windows file share is available.
	if w.services.ShareFiles != nil && w.services.ShareStreamFiles == nil {
		t.Fatal("Win32 platformServices omitted ShareStreamFiles while ShareFiles is available")
	}

	stageTemp := t.TempDir()
	var mu sync.Mutex
	var mode string
	var gotHash [32]byte
	var gotName string
	var presentedReady chan struct{}

	if w.cancelShare != nil {
		w.cancelShare()
		w.shareWorkers.Wait()
	}
	shareCtx, cancelShare := context.WithCancel(t.Context())
	w.cancelShare = cancelShare
	w.services.ShareStreamFiles = winhost.StreamFileSharer(
		shareCtx,
		func(use func(uintptr)) { use(w.dialogOwner()) },
		w.post,
		winhost.ShareStreamOptions{
			TempDir: stageTemp,
			Workers: &w.shareWorkers,
			Present: func(ctx context.Context, owner uintptr, title, text string, paths []string, answer func(nativeui.EffectStatus)) {
				if owner != w.hwnd || len(paths) != 1 || title != "Win32 large share" || text != "Attached binary" {
					t.Errorf("unexpected Win32 share presentation: owner=%#x paths=%v title=%q text=%q", owner, paths, title, text)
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
				currentMode := mode
				ready := presentedReady
				mu.Unlock()
				if ready != nil {
					close(ready)
				}
				switch currentMode {
				case "complete":
					answer(nativeui.EffectCompleted)
				case "fail":
					answer(nativeui.EffectFailed)
				case "cancel":
					go func() {
						<-ctx.Done()
						answer(nativeui.EffectCancelled)
					}()
				}
			},
		},
	)

	w.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return inputPath, nativeui.EffectCompleted
	}
	privateDir := t.TempDir()
	w.controller = nativeframe.NewController(renderer, binding, &fileWindow{window: w, dataDir: privateDir}, w.runner)
	w.update()
	w.controller.Start(privateDir)
	pump(t, w)

	if !slices.Contains(advertised, sharing.ShareStreamFiles) {
		t.Fatalf("Win32 hello did not advertise stream-files: %v", advertised)
	}

	// Edit draft, import >1 MiB snapshot, then delete source file so only private snapshot exists.
	body := control(t, w.panes[0], "body")
	setText(body, "unsaved win32 draft")
	w.act().Action(0, "import")
	pump(t, w)
	if snapshot == nil || snapshot.Info().Size != int64(len(payload)) {
		t.Fatalf("import failed: snapshot=%v", snapshot)
	}
	if err := os.Remove(inputPath); err != nil {
		t.Fatal(err)
	}

	waitOutcomes := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for len(outcomes) < want && time.Now().Before(deadline) {
			pump(t, w)
			time.Sleep(10 * time.Millisecond)
		}
		if len(outcomes) != want {
			t.Fatalf("outcomes = %d, want %d (%+v)", len(outcomes), want, outcomes)
		}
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

	// 1. Completed > 1 MiB share
	mu.Lock()
	mode, presentedReady = "complete", nil
	mu.Unlock()
	w.controller.Action(0, "share")
	waitOutcomes(1)
	if outcomes[0].Status != nativeui.EffectCompleted || gotName != "large-report.bin" || gotHash != sha256.Sum256(payload) {
		t.Fatalf("win32 stream share mismatch: outcome=%+v name=%q", outcomes[0], gotName)
	}
	assertStageEmpty("completed share")
	state, _ := w.controller.State(0)
	if !state.Dirty || state.Values["body"] != "unsaved win32 draft" {
		t.Fatalf("draft not preserved after win32 stream share: %+v", state)
	}

	// 2. Failed share cleans staging directory
	mu.Lock()
	mode, presentedReady = "fail", nil
	mu.Unlock()
	w.controller.Action(0, "share")
	waitOutcomes(2)
	if outcomes[1].Status != nativeui.EffectFailed {
		t.Fatalf("expected failed outcome, got %+v", outcomes[1])
	}
	assertStageEmpty("failed share")

	// 3. Cancelled share (via Controller.CancelStreamShare) cancels context and cleans staging directory
	ready := make(chan struct{})
	mu.Lock()
	mode, presentedReady = "cancel", ready
	mu.Unlock()
	w.controller.Action(0, "share")
	pumpUntil(t, w, func() bool {
		select {
		case <-ready:
			return true
		default:
			return false
		}
	})
	w.controller.CancelStreamShare()
	waitOutcomes(3)
	if outcomes[2].Status != nativeui.EffectCancelled {
		t.Fatalf("expected cancelled outcome, got %+v", outcomes[2])
	}
	assertStageEmpty("cancelled share")

	// 4. Secondary-window / multi-window close (busyForClose + checkClose) cancels active streamed share and cleans staged files
	closeReady := make(chan struct{})
	mu.Lock()
	mode, presentedReady = "cancel", closeReady
	mu.Unlock()
	w.controller.Action(0, "share")
	pumpUntil(t, w, func() bool {
		select {
		case <-closeReady:
			return true
		default:
			return false
		}
	})
	if !w.controller.Busy() || !w.controller.SharingStreamFiles() {
		t.Fatalf("expected active streamed share: busy=%t sharing=%t", w.controller.Busy(), w.controller.SharingStreamFiles())
	}
	if w.busyForClose() {
		t.Fatal("busyForClose returned true during active streamed share")
	}

	// Simulate secondary-window / multi-window quit path where checkClose consults busyForClose.
	w.appWindows = &appWindows{main: &window{}, secondary: w}
	t.Cleanup(func() { w.appWindows = nil })
	w.ask = func(nativeframe.LeavePrompt) string { return "discard" }
	proceeded, cancelledClose := false, false
	w.checkClose(func() { proceeded = true }, func() { cancelledClose = true })
	pumpUntil(t, w, func() bool { return proceeded || cancelledClose })
	if cancelledClose || !proceeded {
		t.Fatalf("checkClose during active streamed share: proceeded=%t cancelled=%t", proceeded, cancelledClose)
	}
	waitOutcomes(4)
	if outcomes[3].Status != nativeui.EffectCancelled || w.controller.SharingStreamFiles() {
		t.Fatalf("expected checkClose to cancel streamed share: outcome=%+v sharing=%t", outcomes[3], w.controller.SharingStreamFiles())
	}
	assertStageEmpty("checkClose cancelled share")
}
