package filebridge

import (
	"context"
	"errors"
	"io"
	"os"
	"sync/atomic"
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
			// The scratch name is already unlinked on Linux and Android, so
			// the open descriptor is what holds the disk space.
			scratch := task.imported.blob.file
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
			if _, err := scratch.ReadAt(make([]byte, 1), 0); !errors.Is(err, os.ErrClosed) || task.imported != nil {
				t.Fatalf("scratch descriptor survived release: %v", err)
			}
		})
	}
}

func TestMultiFileImportBridgeEnforcesSelectionLimit(t *testing.T) {
	id, dir := t.Name(), t.TempDir()
	task := ClaimMultiImport(id, 1, 1, 1, func(string, string) error { return nil })
	defer Release(id)
	if err := BeginImport(id, dir, "empty.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}
	if err := BeginImport(id, dir, "extra.txt", "text/plain"); err == nil {
		t.Fatal("transfer accepted a file beyond the selection limit")
	}
	if err := FinishMultiImport(id); err == nil || task.BorrowMultiImport() != nil {
		t.Fatal("transfer published part of an over-limit selection")
	}
	scratch := task.multi.finished[0].blob.file
	Release(id)
	if _, err := scratch.ReadAt(make([]byte, 1), 0); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("scratch descriptor survived release: %v", err)
	}
}

func TestMultiFileImportBridgeRejectsUnfinishedFile(t *testing.T) {
	id, dir := t.Name(), t.TempDir()
	task := ClaimMultiImport(id, 2, 8, 16, func(string, string) error { return nil })
	defer Release(id)
	if err := BeginImport(id, dir, "a.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}
	firstScratch := task.multi.finished[0].blob.file

	if err := BeginImport(id, dir, "b.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("part")); err != nil {
		t.Fatal(err)
	}
	openScratch := task.imported.blob.file

	if err := FinishMultiImport(id); err == nil {
		t.Fatal("FinishMultiImport succeeded while a file was still open")
	}
	if handles := task.BorrowMultiImport(); handles != nil {
		t.Fatalf("unfinished multi-import published %d handles", len(handles))
	}

	Release(id)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files survived release: %v, %v", entries, err)
	}
	if _, err := firstScratch.ReadAt(make([]byte, 1), 0); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("finished scratch descriptor survived release: %v", err)
	}
	if _, err := openScratch.ReadAt(make([]byte, 1), 0); !errors.Is(err, os.ErrClosed) || task.imported != nil {
		t.Fatalf("open scratch descriptor survived release: %v", err)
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

// script is an export source that returns its reads in order, then EOF.
type script struct {
	reads    []scriptRead
	onRead   func()
	closeErr error
	closed   atomic.Bool
}

type scriptRead struct {
	data string
	err  error
}

func (s *script) Read(p []byte) (int, error) {
	if s.onRead != nil {
		s.onRead()
	}
	if len(s.reads) == 0 {
		return 0, io.EOF
	}
	next := s.reads[0]
	s.reads = s.reads[1:]
	return copy(p, next.data), next.err
}

func (s *script) Close() error {
	s.closed.Store(true)
	return s.closeErr
}

func TestStreamExportEndings(t *testing.T) {
	disconnected := errors.New("source disconnected")
	for _, test := range []struct {
		name     string
		source   *script
		complete bool
	}{
		{"data with EOF", &script{reads: []scriptRead{{"abc", io.EOF}}}, true},
		{"data then EOF", &script{reads: []scriptRead{{"abc", nil}}}, true},
		// A reader may return data with an error. The next call must report
		// that error, not read on and settle a shorter file as complete.
		{"data with error", &script{reads: []scriptRead{{"abc", disconnected}}}, false},
		{"close fails", &script{reads: []scriptRead{{"abc", nil}}, closeErr: disconnected}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := t.Name()
			task := ClaimExport(id, func(context.Context) (io.ReadCloser, error) { return test.source, nil })
			t.Cleanup(func() { Release(id) })
			buf := make([]byte, ChunkSize)
			if n, err := ReadExport(id, buf); n != 3 || err != nil {
				t.Fatalf("first read: %d, %v", n, err)
			}
			n, err := ReadExport(id, buf)
			if n != 0 || (err == nil) != test.complete || task.ExportReady() != test.complete || !test.source.closed.Load() {
				t.Fatalf("end of export: %d, %v, ready %t, closed %t", n, err, task.ExportReady(), test.source.closed.Load())
			}
		})
	}
}

func TestStreamExportRejectsFailedOpen(t *testing.T) {
	for _, test := range []struct {
		name string
		open func(id string, source *script) (io.ReadCloser, error)
	}{
		{"reader with error", func(_ string, source *script) (io.ReadCloser, error) {
			return source, errors.New("permission denied")
		}},
		{"cancelled while opening", func(id string, source *script) (io.ReadCloser, error) {
			Cancel(id)
			return source, nil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := t.Name()
			source := &script{reads: []scriptRead{{"abc", nil}}}
			task := ClaimExport(id, func(context.Context) (io.ReadCloser, error) { return test.open(id, source) })
			t.Cleanup(func() { Release(id) })
			if n, err := ReadExport(id, make([]byte, ChunkSize)); n != 0 || err == nil || task.ExportReady() || !source.closed.Load() {
				t.Fatalf("failed open was read: %d, %v, closed %t", n, err, source.closed.Load())
			}
		})
	}
}

func TestStreamExportCancelledDuringRead(t *testing.T) {
	id := t.Name()
	source := &script{reads: []scriptRead{{"abc", nil}}, onRead: func() { Cancel(id) }}
	task := ClaimExport(id, func(context.Context) (io.ReadCloser, error) { return source, nil })
	defer Release(id)
	if n, err := ReadExport(id, make([]byte, ChunkSize)); n != 0 || err == nil || task.ExportReady() {
		t.Fatalf("read after cancel returned %d, %v", n, err)
	}
}

type stalled struct{}

func (stalled) Read([]byte) (int, error) { return 0, nil }
func (stalled) Close() error             { return nil }

func TestStreamExportStopsWithoutProgress(t *testing.T) {
	id := t.Name()
	task := ClaimExport(id, func(context.Context) (io.ReadCloser, error) { return stalled{}, nil })
	defer Release(id)
	done := make(chan error, 1)
	go func() {
		_, err := ReadExport(id, make([]byte, ChunkSize))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || task.ExportReady() {
			t.Fatalf("stalled source settled: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a source that never progresses held the worker")
	}
}

func TestStreamImportChecksMetadataAndChunks(t *testing.T) {
	id, dir := t.Name(), t.TempDir()
	refused := errors.New("refused name")
	var checked []string
	task := ClaimImport(id, 1<<20, func(name, mediaType string) error {
		checked = append(checked, name)
		if name != "ok.bin" {
			return refused
		}
		return nil
	})
	defer Release(id)
	if err := BeginImport(id, dir, "../escape.bin", "application/octet-stream"); !errors.Is(err, refused) || task.imported != nil {
		t.Fatalf("refused metadata opened a scratch file: %v", err)
	}
	if err := BeginImport(id, dir, "ok.bin", "application/octet-stream"); err != nil || len(checked) != 2 {
		t.Fatalf("accepted metadata: %v, checked %v", err, checked)
	}
	if err := WriteImport(id, make([]byte, ChunkSize+1)); err == nil {
		t.Fatal("oversized chunk was accepted")
	}
	if err := WriteImport(id, []byte("1")); err == nil {
		t.Fatal("import resumed after a failed write")
	}
}

func TestStreamImportStopsOnDiskWriteError(t *testing.T) {
	id, dir := t.Name(), t.TempDir()
	task := ClaimImport(id, 1<<20, func(string, string) error { return nil })
	defer Release(id)
	if err := BeginImport(id, dir, "test.bin", "application/octet-stream"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("123")); err != nil {
		t.Fatal(err)
	}
	// A closed scratch descriptor stands in for a full disk.
	task.imported.blob.file.Close()
	if err := WriteImport(id, []byte("456")); err == nil {
		t.Fatal("a failed disk write was accepted")
	}
	if size := task.imported.info.Size; size != 3 {
		t.Fatalf("size after a failed write: %d", size)
	}
	if err := FinishImport(id); err == nil {
		t.Fatal("a short import was finished")
	}
	if handle := task.TakeImport(); handle != nil {
		handle.Close()
		t.Fatal("a short import was published")
	}
}

func TestStreamImportStopsAfterCancel(t *testing.T) {
	for _, finished := range []bool{false, true} {
		id, dir := t.Name(), t.TempDir()
		task := ClaimImport(id, 8, func(string, string) error { return nil })
		if err := BeginImport(id, dir, "test.bin", "application/octet-stream"); err != nil {
			t.Fatal(err)
		}
		if err := WriteImport(id, []byte("123")); err != nil {
			t.Fatal(err)
		}
		if finished {
			if err := FinishImport(id); err != nil {
				t.Fatal(err)
			}
		}
		Cancel(id)
		if !finished {
			if err := WriteImport(id, []byte("4")); err == nil {
				t.Fatal("write accepted after cancel")
			}
		} else if handle := task.TakeImport(); handle != nil {
			handle.Close()
			t.Fatal("cancelled import was published")
		}
		Release(id)
	}
}

func TestHandleReaderAfterClose(t *testing.T) {
	id, dir := t.Name(), t.TempDir()
	task := ClaimImport(id, 8, func(string, string) error { return nil })
	defer Release(id)
	for _, step := range []func() error{
		func() error { return BeginImport(id, dir, "test.bin", "application/octet-stream") },
		func() error { return WriteImport(id, []byte("123")) },
		func() error { return FinishImport(id) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	handle := task.TakeImport()
	defer handle.Close()
	reader, err := handle.Open()
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	if n, err := reader.Read(make([]byte, 3)); n != 0 || err == nil {
		t.Fatalf("closed reader returned %d, %v", n, err)
	}
}

func TestDoneClosesOnCancelAndRelease(t *testing.T) {
	select {
	case <-Done("missing-ticket"):
	default:
		t.Fatal("Done on unknown ticket was not already closed")
	}

	cancelID := t.Name() + "-cancel"
	ClaimImport(cancelID, 8, func(string, string) error { return nil })
	defer Release(cancelID)
	doneCancel := Done(cancelID)
	select {
	case <-doneCancel:
		t.Fatal("Done closed before Cancel")
	default:
	}
	Cancel(cancelID)
	select {
	case <-doneCancel:
	default:
		t.Fatal("Done did not close after Cancel")
	}

	releaseID := t.Name() + "-release"
	ClaimImport(releaseID, 8, func(string, string) error { return nil })
	doneRelease := Done(releaseID)
	Release(releaseID)
	select {
	case <-doneRelease:
	default:
		t.Fatal("Done did not close after Release")
	}
}

func TestAbortImportReleasesEarlierSnapshotsWithoutCancelling(t *testing.T) {
	id, dir := t.Name(), t.TempDir()
	task := ClaimMultiImport(id, 3, 16, 32, func(string, string) error { return nil })
	defer Release(id)
	if err := BeginImport(id, dir, "first.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}
	firstScratch := task.multi.finished[0].blob.file
	if err := BeginImport(id, dir, "second.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	secondScratch := task.imported.blob.file
	AbortImport(id)
	if Check(id) != nil {
		t.Fatalf("AbortImport cancelled transfer context: %v", Check(id))
	}
	if err := FinishMultiImport(id); err == nil || task.BorrowMultiImport() != nil {
		t.Fatalf("aborted transfer still settled: %v", err)
	}
	for i, f := range []*os.File{firstScratch, secondScratch} {
		if _, err := f.ReadAt(make([]byte, 1), 0); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("scratch descriptor %d survived AbortImport: %v", i, err)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files survived AbortImport: %v, %v", entries, err)
	}
}

func TestHandleOnRevokeNotifiesAndCleansUpWatchers(t *testing.T) {
	id, dir := t.Name(), t.TempDir()
	task := ClaimImport(id, 16, func(string, string) error { return nil })
	defer Release(id)
	for _, step := range []func() error{
		func() error { return BeginImport(id, dir, "watch.bin", "application/octet-stream") },
		func() error { return WriteImport(id, []byte("payload")) },
		func() error { return FinishImport(id) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	handle := task.TakeImport()
	if handle == nil {
		t.Fatal("missing imported handle")
	}
	handleCopy := *handle

	var firedA, firedB, firedStopped atomic.Int32
	stopA := HandleOnRevoke(handle, func() { firedA.Add(1) })
	stopB := HandleOnRevoke(&handleCopy, func() { firedB.Add(1) })
	stopRemoved := HandleOnRevoke(handle, func() { firedStopped.Add(1) })
	stopRemoved()
	stopRemoved() // idempotent

	if firedA.Load() != 0 || firedB.Load() != 0 || firedStopped.Load() != 0 {
		t.Fatal("revocation callback fired before Close")
	}

	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	if err := handleCopy.Close(); err != nil {
		t.Fatal(err)
	}
	stopA()
	stopB()

	if firedA.Load() != 1 || firedB.Load() != 1 || firedStopped.Load() != 0 {
		t.Fatalf("unexpected revoke counts: A=%d B=%d stopped=%d", firedA.Load(), firedB.Load(), firedStopped.Load())
	}
	handle.blob.mu.Lock()
	remaining := len(handle.blob.watchers)
	handle.blob.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("leaked %d revocation watchers after Close", remaining)
	}

	// Registering on an already-revoked or nil handle fires immediately without leaking.
	var lateFired, nilFired atomic.Int32
	HandleOnRevoke(handle, func() { lateFired.Add(1) })()
	HandleOnRevoke(nil, func() { nilFired.Add(1) })()
	if lateFired.Load() != 1 || nilFired.Load() != 1 {
		t.Fatalf("late/nil revoke counts: late=%d nil=%d", lateFired.Load(), nilFired.Load())
	}
}
