package hostfiles

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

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

func TestTransferStreamCommitsOnlyThroughTheHook(t *testing.T) {
	for _, test := range []struct {
		name, contents string
		want           nativeui.EffectStatus
	}{
		{"success", "replacement", nativeui.EffectCompleted},
		{"commit error", "original", nativeui.EffectFailed},
		{"cancel before rename", "original", nativeui.EffectCancelled},
		{"cancel after rename", "replacement", nativeui.EffectCompleted},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			destination := filepath.Join(dir, "archive.txt")
			if err := os.WriteFile(destination, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			id := t.Name()
			transfer := filebridge.ClaimExport(id, func(context.Context) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("replacement")), nil
			})
			t.Cleanup(func() { filebridge.Release(id) })
			var commits int
			committed := false
			status := TransferStream(id, destination, dir, nil, func(rename func() error) error {
				commits++
				requireFileContent(t, destination, "original")
				if !transfer.ExportReady() {
					t.Fatal("commit ran before the source was copied")
				}
				if test.name == "commit error" {
					return errors.New("rename rejected")
				}
				if test.name == "cancel before rename" {
					filebridge.Cancel(id)
				}
				err := rename()
				committed = err == nil
				if test.name == "cancel after rename" && committed {
					requireFileContent(t, destination, "replacement")
					filebridge.Cancel(id)
				}
				return err
			})
			if commits != 1 || status != test.want {
				t.Fatalf("commit calls = %d, status = %q, want one call and %q", commits, status, test.want)
			}
			if final := (StreamCompletion{Committed: committed, Cancelled: filebridge.Check(id) != nil}).Status(status); final != test.want {
				t.Fatalf("final status = %q, want %q", final, test.want)
			}
			requireFileContent(t, destination, test.contents)
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].Name() != "archive.txt" {
				t.Fatalf("export left temporary files: %v, error %v", entries, err)
			}
		})
	}
}

func TestStreamCompletionStatus(t *testing.T) {
	for _, test := range []struct {
		name         string
		completion   StreamCompletion
		status, want nativeui.EffectStatus
	}{
		{"chooser cancellation", StreamCompletion{}, nativeui.EffectCancelled, nativeui.EffectCancelled},
		{"denied transfer", StreamCompletion{}, nativeui.EffectDenied, nativeui.EffectDenied},
		{"cancelled import after copy", StreamCompletion{Cancelled: true}, nativeui.EffectCompleted, nativeui.EffectCancelled},
		{"interrupted dialog", StreamCompletion{Interrupted: true, Cancelled: true}, nativeui.EffectCompleted, nativeui.EffectFailed},
		{"owner released while interrupted", StreamCompletion{OwnerReleased: true, Interrupted: true}, nativeui.EffectCompleted, nativeui.EffectCancelled},
		{"late cancellation after export commit", StreamCompletion{Committed: true, Cancelled: true}, nativeui.EffectCompleted, nativeui.EffectCompleted},
		{"dialog and owner gone after export commit", StreamCompletion{Committed: true, OwnerReleased: true, Interrupted: true}, nativeui.EffectCompleted, nativeui.EffectCompleted},
	} {
		t.Run(test.name, func(t *testing.T) {
			if status := test.completion.Status(test.status); status != test.want {
				t.Fatalf("final status = %q, want %q", status, test.want)
			}
		})
	}
}

func TestStreamImportRejectsDirectoryAndOversizeBeforeOpening(t *testing.T) {
	dir := t.TempDir()
	large := filepath.Join(dir, "large.txt")
	if err := os.WriteFile(large, []byte("oversized"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, large} {
		if err := importStream(t.Name(), path, dir, 4, func(string) (*os.File, error) {
			t.Fatal("an unsuitable input was opened")
			return nil, nil
		}); err == nil {
			t.Fatal("accepted an unsuitable input")
		}
	}
}

func TestStreamImportRejectsGrowthBeforeWritingTheChunk(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "growing.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := t.Name()
	filebridge.ClaimImport(id, 3, func(string, string) error {
		return os.Truncate(path, 4)
	})
	defer filebridge.Release(id)
	if err := importStream(id, path, dir, 3, os.Open); err == nil || err.Error() != "input file changed size" {
		t.Fatalf("unexpected result for a file that grew during import: %v", err)
	}
}

func TestMultiFileImportRejectsEntireSelection(t *testing.T) {
	input := t.TempDir()
	for name, body := range map[string]string{"first.txt": "1234", "second.txt": "123", "large.txt": "12345", "other.bin": "12"} {
		if err := os.WriteFile(filepath.Join(input, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pick := files.MultiPick{Title: "Open files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 6}
	for name, names := range map[string][]string{
		"empty selection": nil,
		"too many files":  {"first.txt", "second.txt", "large.txt"},
		"aggregate limit": {"first.txt", "second.txt"},
		"per-file limit":  {"first.txt", "large.txt"},
		"extension":       {"first.txt", "other.bin"},
		"missing input":   {"first.txt", "missing.txt"},
		"directory":       {"first.txt", "."},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			id := t.Name()
			transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
			defer filebridge.Release(id)
			paths := make([]string, 0, len(names))
			for _, name := range names {
				paths = append(paths, filepath.Join(input, name))
			}
			if status := TransferMultiImport(id, paths, dir, pick); status != nativeui.EffectFailed {
				t.Fatalf("invalid selection reported %s", status)
			}
			if handles := transfer.BorrowMultiImport(); handles != nil {
				for _, handle := range handles {
					handle.Close()
				}
				t.Fatal("a partial selection was made available")
			}
			filebridge.Release(id)
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Fatalf("private snapshots survived rejection: %v, %v", entries, err)
			}
		})
	}
}
