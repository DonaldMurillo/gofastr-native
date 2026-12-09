package filebridge

import (
	"context"
	"io"
	"os"
	"testing"
	"time"
)

func TestInterruptedImportDiscardsScratchFile(t *testing.T) {
	for _, stop := range []string{"over limit", "cancelled", "released"} {
		t.Run(stop, func(t *testing.T) {
			id, dir := t.Name(), t.TempDir()
			task := ClaimImport(id, 4, func(string, string) error { return nil })
			t.Cleanup(func() { Release(id) })
			if err := BeginImport(id, dir, "test.bin", "application/octet-stream"); err != nil {
				t.Fatal(err)
			}
			if err := WriteImport(id, []byte("123")); err != nil {
				t.Fatal(err)
			}
			switch stop {
			case "over limit":
				if err := WriteImport(id, []byte("45")); err == nil {
					t.Fatal("overflow was accepted")
				}
			case "cancelled":
				Cancel(id)
			case "released":
				Release(id)
			}
			if err := FinishImport(id); err == nil || task.TakeImport() != nil {
				t.Fatal("partial import was published")
			}
			Release(id)
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Fatalf("scratch file survived: %v, %v", entries, err)
			}
		})
	}
}

func TestStreamExportCancelUnblocksRead(t *testing.T) {
	id := t.Name()
	reader, writer := io.Pipe()
	defer writer.Close()
	opened := make(chan struct{})
	task := ClaimExport(id, func(context.Context) (io.ReadCloser, error) {
		close(opened)
		return reader, nil
	})
	defer Release(id)
	done := make(chan error, 1)
	go func() {
		_, err := ReadExport(id, make([]byte, ChunkSize))
		done <- err
	}()
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("source was not opened")
	}
	Cancel(id)
	select {
	case err := <-done:
		if err == nil || task.ExportReady() {
			t.Fatalf("cancelled export settled successfully: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not close the pending reader")
	}
}
