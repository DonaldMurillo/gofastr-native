package desktop

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestScreenFolderImport(t *testing.T) {
	scratch := t.TempDir()
	goodDir := t.TempDir()
	emptyDir := t.TempDir()
	for rel, body := range map[string]string{
		"zeta.txt":    "last",
		"alpha.txt":   "first",
		"sub/mid.txt": "middle",
		"ignored.bin": "should-not-import",
	} {
		full := filepath.Join(goodDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var snapshots []*files.Handle
	var calls int
	var draft string
	var advertised bool
	defer func() {
		for _, h := range snapshots {
			h.Close()
		}
	}()

	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			if contract, ok := nativeui.RendererContract(ctx); ok {
				advertised = contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileFolderImportOperation) == nativeui.SupportAvailable
			}
			return nativeui.Screen{
				Title: "Folder Import",
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
				}},
				Actions: []nativeui.Action{{ID: "folder", Label: "Import folder", Icon: nativeui.IconFile}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"folder": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID: "folder",
					FolderPick: &files.FolderPick{
						Title: "Choose folder", Extensions: []string{".txt"},
						MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 64, Recursive: true,
					},
				}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"folder": func(_ context.Context, request nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				calls++
				draft = request.Values["body"]
				snapshots = slices.Clone(result.Handles)
				return nativeui.Result{Announcement: "Imported folder"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var outcomes []nativeui.EffectStatus
	var runtime *nativeui.Runtime
	binding := nativeframe.App{
		Name: "Files", ID: "dev.example.files", Root: app.Root,
		Start: func(string) error {
			var err error
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				t.Fatal(err)
			}
			if cmd.Kind == "file-result" {
				outcomes = append(outcomes, cmd.FileResult.Status)
				if strings.Contains(payload, goodDir) || strings.Contains(payload, "alpha.txt") {
					t.Errorf("folder path or filename crossed JSON wire: %s", payload)
				}
			}
			return runtime.CommandJSON(context.Background(), payload)
		},
	}

	inline := func(work func() func()) { work()() }
	noTimer := func(time.Duration, func()) func() bool { return func() bool { return true } }
	h := &screensHarness{t: t}
	step := 0
	h.w = newScreens(binding, scratch, inline, noTimer, func(request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		if request.FolderPick == nil {
			t.Fatal("expected FolderPick request")
		}
		step++
		switch step {
		case 1:
			return "", nativeui.EffectCancelled
		case 2:
			return emptyDir, nativeui.EffectCompleted
		default:
			return goodDir, nativeui.EffectCompleted
		}
	}, nil)
	h.refresh()
	if !advertised {
		t.Fatal("GPU screen with chooser did not advertise folder-import")
	}

	h.typeInto("pane0-field-body", "unsaved draft")
	for range 3 {
		h.press("pane0-do-folder")
		state, _ := h.w.controller.State(0)
		if !state.Dirty || state.Values["body"] != "unsaved draft" {
			t.Fatalf("folder import disturbed draft: %+v", state)
		}
	}

	wantOutcomes := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCompleted}
	if !slices.Equal(outcomes, wantOutcomes) || calls != 1 || draft != "unsaved draft" {
		t.Fatalf("outcomes=%v, calls=%d, draft=%q", outcomes, calls, draft)
	}
	wantNames := []string{"alpha.txt", "sub/mid.txt", "zeta.txt"}
	wantBodies := []string{"first", "middle", "last"}
	if len(snapshots) != len(wantNames) {
		t.Fatalf("imported %d files, want %d", len(snapshots), len(wantNames))
	}
	for i, h := range snapshots {
		if h.Info().Name != wantNames[i] {
			t.Fatalf("file %d = %q, want %q", i, h.Info().Name, wantNames[i])
		}
		r, err := h.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(data) != wantBodies[i] {
			t.Fatalf("file %d content = %q, want %q (%v)", i, data, wantBodies[i], err)
		}
		h.Close()
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files survived Close: %v, %v", entries, err)
	}

	// Without a chooser, folder-import must not be advertised.
	advertised = false
	h.w = newScreens(binding, scratch, inline, noTimer, nil, nil)
	h.refresh()
	if advertised {
		t.Fatal("GPU screen without a chooser advertised folder-import")
	}
}

func TestStreamFolderCancelAndOwnerRelease(t *testing.T) {
	folder, scratch := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	pick := &files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}

	t.Run("progress dialog cancel stops import", func(t *testing.T) {
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		var w *screens
		run := func(work func() func()) {
			if w.presenting == nil {
				t.Fatal("expected Importing folder progress dialog")
			}
			w.presenting.answer("cancel", nil)
			work()()
		}
		w = newScreens(nativeframe.App{}, scratch, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return folder, nativeui.EffectCompleted
		}, nil)
		var got []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(res nativeui.FileResult) {
			got = append(got, res.Status)
		})
		w.fileWorkers.Wait()
		if !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectCancelled}) || transfer.BorrowMultiImport() != nil || w.presenting != nil {
			t.Fatalf("cancel result = %v, presenting = %v", got, w.presenting != nil)
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("scratch files survived cancel: %v, %v", entries, err)
		}
	})

	t.Run("owner release during chooser cancels without running worker", func(t *testing.T) {
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		workerRan := false
		run := func(work func() func()) {
			workerRan = true
			work()()
		}
		w := newScreens(nativeframe.App{}, scratch, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			filebridge.Release(id)
			return folder, nativeui.EffectCompleted
		}, nil)
		var got []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(res nativeui.FileResult) {
			got = append(got, res.Status)
		})
		w.fileWorkers.Wait()
		if !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectCancelled}) || workerRan || transfer.BorrowMultiImport() != nil {
			t.Fatalf("owner release during chooser: got=%v, workerRan=%t", got, workerRan)
		}
	})

	t.Run("late cancel after copy before answer reports cancelled", func(t *testing.T) {
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		run := func(work func() func()) {
			done := work()
			filebridge.Cancel(id)
			done()
		}
		w := newScreens(nativeframe.App{}, scratch, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return folder, nativeui.EffectCompleted
		}, nil)
		var got []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(res nativeui.FileResult) {
			got = append(got, res.Status)
		})
		w.fileWorkers.Wait()
		if !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectCancelled}) || transfer.BorrowMultiImport() != nil || filebridge.Check(id) == nil {
			t.Fatalf("late cancel result = %v", got)
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("scratch files survived late cancel: %v, %v", entries, err)
		}
	})
}
