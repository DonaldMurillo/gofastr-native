package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestStreamExportPreservesDestinationUntilComplete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "selected.bin")
	existing := []byte("existing file")
	if err := os.WriteFile(path, existing, 0600); err != nil {
		t.Fatal(err)
	}
	large := bytes.Repeat([]byte{0x12, 0x89, 0xef}, files.MaxBytes/2)
	for _, succeeds := range []bool{false, true} {
		id := t.Name()
		filebridge.ClaimExport(id, func(context.Context) (io.ReadCloser, error) {
			var source io.Reader = bytes.NewReader(large)
			if !succeeds {
				source = io.MultiReader(source, failedSource{})
			}
			return io.NopCloser(source), nil
		})
		status := transferStream(id, path, dir, nil)
		filebridge.Release(id)
		want, wantStatus := existing, nativeui.EffectFailed
		if succeeds {
			want, wantStatus = large, nativeui.EffectCompleted
		}
		if got, err := os.ReadFile(path); status != wantStatus || err != nil || !bytes.Equal(got, want) {
			t.Fatalf("export succeeded=%t returned %s, file length %d: %v", succeeds, status, len(got), err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
			t.Fatalf("partial export survived: %v, %v", entries, err)
		}
	}
}

type failedSource struct{}

func (failedSource) Read([]byte) (int, error) {
	return 0, errors.New("source disconnected")
}

func TestStreamImportRejectsUnsuitableInput(t *testing.T) {
	dir := t.TempDir()
	large := filepath.Join(dir, "large.bin")
	if err := os.WriteFile(large, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, limit := range map[string]int64{large: 4, t.TempDir(): 1 << 30} {
		id := t.Name()
		checked := 0
		filebridge.ClaimImport(id, limit, func(string, string) error { checked++; return nil })
		status := transferStream(id, path, dir, &files.StreamPick{Title: "Import", MaxBytes: limit})
		filebridge.Release(id)
		// The size and file type are checked before any metadata is
		// accepted or a scratch file is opened.
		if status != nativeui.EffectFailed || checked != 0 {
			t.Fatalf("%s: status %s, metadata checked %d times", filepath.Base(path), status, checked)
		}
	}
}

func TestStreamImportRejectsFileThatChangesSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.bin")
	for _, change := range []string{"grow", "shrink"} {
		if err := os.WriteFile(path, []byte("12345678"), 0o600); err != nil {
			t.Fatal(err)
		}
		id := t.Name()
		// Metadata is accepted after the size is read and before the copy
		// starts, so changing the file here stands in for another writer.
		task := filebridge.ClaimImport(id, 1<<20, func(string, string) error {
			if change == "shrink" {
				return os.Truncate(path, 3)
			}
			file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer file.Close()
			_, err = file.Write([]byte("more"))
			return err
		})
		status := transferStream(id, path, dir, &files.StreamPick{Title: "Import", MaxBytes: 1 << 20})
		handle := task.TakeImport()
		filebridge.Release(id)
		if status != nativeui.EffectFailed || handle != nil {
			handle.Close()
			t.Fatalf("%s: status %s, published %t", change, status, handle != nil)
		}
	}
}

// The window advertises files/v1 stream only through this interface.
var _ nativeframe.StreamFileSurface = (*screens)(nil)

type cancelOnClose struct {
	io.Reader
	id string
}

func (source cancelOnClose) Close() error {
	filebridge.Cancel(source.id)
	return nil
}

func TestStreamExportCancelledAtEOFKeepsDestination(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "selected.bin")
	if err := os.WriteFile(path, []byte("existing file"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := t.Name()
	// The person cancels after the last read, while the source closes.
	filebridge.ClaimExport(id, func(context.Context) (io.ReadCloser, error) {
		return cancelOnClose{Reader: bytes.NewReader([]byte("replacement")), id: id}, nil
	})
	status := transferStream(id, path, dir, nil)
	filebridge.Release(id)
	if got, err := os.ReadFile(path); status != nativeui.EffectCancelled || err != nil || string(got) != "existing file" {
		t.Fatalf("cancelled export returned %s and left %q: %v", status, got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("partial export survived: %v, %v", entries, err)
	}
}

type failedWriter struct{}

func (failedWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestCopyExportStopsOnWriteError(t *testing.T) {
	id := t.Name()
	task := filebridge.ClaimExport(id, func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(make([]byte, 3*filebridge.ChunkSize))), nil
	})
	defer filebridge.Release(id)
	if err := copyExport(id, failedWriter{}); err == nil || task.ExportReady() {
		t.Fatalf("export continued after a failed write: %v", err)
	}
}

func TestStreamFileReportsLateCancel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.bin")
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cancelled := range []bool{false, true} {
		id := t.Name()
		task := filebridge.ClaimImport(id, 16, func(string, string) error { return nil })
		// The copy finishes on the worker, then the person cancels before
		// the result reaches the window thread.
		run := func(work func() func()) {
			done := work()
			if cancelled {
				filebridge.Cancel(id)
			}
			done()
		}
		w := newScreens(nativeframe.App{}, dir, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return path, nativeui.EffectCompleted
		})
		var got []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{StreamPick: &files.StreamPick{Title: "Import", MaxBytes: 16}}, func(result nativeui.FileResult) {
			got = append(got, result.Status)
		})
		w.fileWorkers.Wait()
		if handle := task.TakeImport(); handle != nil {
			handle.Close()
		}
		filebridge.Release(id)
		want := nativeui.EffectCompleted
		if cancelled {
			want = nativeui.EffectCancelled
		}
		if len(got) != 1 || got[0] != want || w.presenting != nil {
			t.Fatalf("cancelled=%t: answered %v, progress shown %t", cancelled, got, w.presenting != nil)
		}
	}
}

func TestStreamFileProgressCancelStopsTransfer(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.bin")
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := t.Name()
	task := filebridge.ClaimImport(id, 16, func(string, string) error { return nil })
	defer filebridge.Release(id)
	var w *screens
	// The person presses Cancel in the progress dialog before the worker
	// starts copying.
	run := func(work func() func()) {
		if w.presenting == nil {
			t.Fatal("no progress dialog was shown")
		}
		w.presenting.answer("cancel", nil)
		work()()
	}
	w = newScreens(nativeframe.App{}, dir, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return path, nativeui.EffectCompleted
	})
	var got []nativeui.EffectStatus
	w.StreamFile(id, nativeui.FileRequest{StreamPick: &files.StreamPick{Title: "Import", MaxBytes: 16}}, func(result nativeui.FileResult) {
		got = append(got, result.Status)
	})
	w.fileWorkers.Wait()
	if handle := task.TakeImport(); handle != nil {
		handle.Close()
		t.Fatal("a cancelled import was published")
	}
	if len(got) != 1 || got[0] != nativeui.EffectCancelled {
		t.Fatalf("Cancel in the progress dialog answered %v", got)
	}
}

func TestStreamFileDismissedChooserCopiesNothing(t *testing.T) {
	for i, request := range []nativeui.FileRequest{
		{StreamPick: &files.StreamPick{Title: "Import", MaxBytes: 16}},
		{StreamExport: &files.StreamExport{Name: "out.txt", MediaType: "text/plain"}},
	} {
		dir := t.TempDir()
		id := fmt.Sprintf("%s-%d", t.Name(), i)
		opened := false
		if request.StreamPick != nil {
			filebridge.ClaimImport(id, 16, func(string, string) error { opened = true; return nil })
		} else {
			filebridge.ClaimExport(id, func(context.Context) (io.ReadCloser, error) {
				opened = true
				return io.NopCloser(bytes.NewReader([]byte("data"))), nil
			})
		}
		ran := false
		run := func(work func() func()) { ran = true; work()() }
		w := newScreens(nativeframe.App{}, dir, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return "", nativeui.EffectCancelled
		})
		var got []nativeui.EffectStatus
		w.StreamFile(id, request, func(result nativeui.FileResult) { got = append(got, result.Status) })
		w.fileWorkers.Wait()
		filebridge.Release(id)
		if len(got) != 1 || got[0] != nativeui.EffectCancelled || ran || opened || w.presenting != nil {
			t.Fatalf("dismissed chooser answered %v, worker ran %t, source opened %t, progress shown %t", got, ran, opened, w.presenting != nil)
		}
	}
}
