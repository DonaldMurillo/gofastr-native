package desktop

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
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
