package streambind

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/internal/sharebridge"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErrIs(t *testing.T, got, want error, label string) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func newTestSnapshotHandle(t *testing.T, id, name, mediaType string, data []byte) *files.Handle {
	t.Helper()
	task := filebridge.ClaimImport(id, int64(max(len(data), 1)), func(string, string) error { return nil })
	defer filebridge.Release(id)
	must(t, filebridge.BeginImport(id, t.TempDir(), name, mediaType))
	for off := 0; off < len(data); off += ChunkSize {
		must(t, filebridge.WriteImport(id, data[off:min(off+ChunkSize, len(data))]))
	}
	must(t, filebridge.FinishImport(id))
	h := task.TakeImport()
	if h == nil {
		t.Fatal("failed to import test snapshot handle")
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func claimAndOpenShare(t *testing.T, id string, handles ...*files.Handle) int {
	t.Helper()
	sfs := make([]sharing.StreamFile, len(handles))
	for i, h := range handles {
		sfs[i] = sharing.StreamFileFromHandle(h)
	}
	sharebridge.Claim(id, sharing.Request{Title: "Bundle", StreamFiles: sfs})
	t.Cleanup(func() { CloseShare(id) })
	count, err := OpenShare(id)
	must(t, err)
	return count
}

func TestWriteImportChecksTheHostBuffer(t *testing.T) {
	id := t.Name()
	task := filebridge.ClaimImport(id, 1<<20, func(string, string) error { return nil })
	defer Release(id)
	must(t, BeginImport(id, t.TempDir(), "test.bin", "application/octet-stream"))
	for _, tc := range []struct{ size, count int }{{8, 0}, {8, -1}, {8, 9}, {ChunkSize + 1, 5}} {
		refused := id + "/refused"
		filebridge.ClaimImport(refused, 1<<20, func(string, string) error { return nil })
		must(t, BeginImport(refused, t.TempDir(), "test.bin", "application/octet-stream"))
		if WriteImport(refused, make([]byte, tc.size), tc.count) == nil {
			t.Errorf("accepted %d of a %d byte buffer", tc.count, tc.size)
		}
		Release(refused)
	}
	must(t, WriteImport(id, make([]byte, ChunkSize), 5))
	must(t, FinishImport(id))
	handle := task.TakeImport()
	if handle == nil {
		t.Fatal("import was not published")
	}
	defer handle.Close()
	if size := handle.Info().Size; size != 5 {
		t.Fatalf("imported %d bytes, want 5", size)
	}
}

func TestFinishMultiImportLifecycle(t *testing.T) {
	wantErrIs(t, FinishMultiImport(""), filebridge.ErrUnavailable, "empty id")
	wantErrIs(t, FinishMultiImport("unclaimed-multi-id"), filebridge.ErrUnavailable, "unclaimed id")

	id, dir := t.Name()+"/happy", t.TempDir()
	task := filebridge.ClaimMultiImport(id, 3, 8, 12, func(string, string) error { return nil })
	defer Release(id)
	wantErrIs(t, FinishMultiImport(id), filebridge.ErrUnavailable, "empty batch")

	must(t, BeginImport(id, dir, "second.txt", "text/plain"))
	must(t, WriteImport(id, []byte("hello"), 5))
	wantErrIs(t, FinishMultiImport(id), filebridge.ErrUnavailable, "open file")
	must(t, FinishImport(id))
	must(t, BeginImport(id, dir, "empty.txt", "text/plain"))
	must(t, FinishImport(id))
	must(t, BeginImport(id, dir, "first.txt", "text/plain"))
	must(t, WriteImport(id, []byte("world"), 5))
	must(t, FinishImport(id))
	must(t, FinishMultiImport(id))
	wantErrIs(t, FinishMultiImport(id), filebridge.ErrUnavailable, "second FinishMultiImport")

	handles := task.BorrowMultiImport()
	if len(handles) != 3 || !task.SettleMultiImport(id) {
		t.Fatalf("borrowed %d handles / settle failed", len(handles))
	}
	defer func() {
		for _, h := range handles {
			h.Close()
		}
	}()
	for i, w := range []struct{ name, data string }{{"second.txt", "hello"}, {"empty.txt", ""}, {"first.txt", "world"}} {
		if got := handles[i].Info().Name; got != w.name {
			t.Fatalf("handle[%d].Name = %q, want %q", i, got, w.name)
		}
		r, err := handles[i].Open()
		must(t, err)
		got, err := io.ReadAll(r)
		r.Close()
		must(t, err)
		if string(got) != w.data {
			t.Fatalf("handle[%d] data = %q, want %q", i, got, w.data)
		}
	}

	for _, tc := range []struct {
		suffix string
		data   string
		cancel bool
	}{{"/cancelled", "abc", true}, {"/revoked", "", false}} {
		cid := t.Name() + tc.suffix
		ctask := filebridge.ClaimMultiImport(cid, 2, 8, 12, func(string, string) error { return nil })
		must(t, BeginImport(cid, dir, "one.txt", "text/plain"))
		if tc.data != "" {
			must(t, WriteImport(cid, []byte(tc.data), len(tc.data)))
		}
		must(t, FinishImport(cid))
		if tc.cancel {
			Cancel(cid)
		} else {
			Release(cid)
		}
		wantErrIs(t, FinishMultiImport(cid), filebridge.ErrUnavailable, tc.suffix)
		if got := ctask.BorrowMultiImport(); got != nil {
			t.Fatalf("%s borrowed handles: %v", tc.suffix, got)
		}
		if tc.cancel {
			Release(cid)
		}
	}
}

func TestStreamShareMultiMiBAndEmptyFiles(t *testing.T) {
	const largeSize = files.MaxBytes + 300*1024
	large, small := bytes.Repeat([]byte{0x13, 0x37, 0x00, 0xfe}, largeSize/4), []byte("duplicate-name-second-file")
	h0 := newTestSnapshotHandle(t, t.Name()+"-h0", "report.bin", "application/octet-stream", large)
	h1 := newTestSnapshotHandle(t, t.Name()+"-h1", "empty.txt", "text/plain", nil)
	h2 := newTestSnapshotHandle(t, t.Name()+"-h2", "report.bin", "application/octet-stream", small)

	shareID := t.Name() + "/share"
	if count := claimAndOpenShare(t, shareID, h0, h1, h2); count != 3 {
		t.Fatalf("OpenShare = %d, want 3", count)
	}
	_, err := OpenShare(shareID)
	wantErrIs(t, err, sharebridge.ErrUnavailable, "replayed OpenShare")

	buf := make([]byte, ChunkSize)
	for i, w := range []struct {
		name, mediaType string
		data            []byte
	}{{"report.bin", "application/octet-stream", large}, {"empty.txt", "text/plain", nil}, {"report.bin", "application/octet-stream", small}} {
		if name, err := ShareFileName(shareID, i); err != nil || name != w.name {
			t.Fatalf("file[%d] name = (%q, %v), want %q", i, name, err, w.name)
		}
		if mt, err := ShareFileMediaType(shareID, i); err != nil || mt != w.mediaType {
			t.Fatalf("file[%d] mediaType = (%q, %v), want %q", i, mt, err, w.mediaType)
		}
		if sz, err := ShareFileSize(shareID, i); err != nil || sz != int64(len(w.data)) {
			t.Fatalf("file[%d] size = (%d, %v), want %d", i, sz, err, len(w.data))
		}
		var out bytes.Buffer
		chunks := 0
		for {
			n, err := ReadShareChunk(shareID, i, buf)
			must(t, err)
			if n == 0 {
				break
			}
			chunks++
			out.Write(buf[:n])
		}
		if i == 0 && chunks <= 32 {
			t.Fatalf("expected > 32 chunks for >1 MiB payload, got %d", chunks)
		}
		if !bytes.Equal(out.Bytes(), w.data) {
			t.Fatalf("file[%d] bytes mismatch: got %d, want %d", i, out.Len(), len(w.data))
		}
	}
	must(t, CheckShareActive(shareID))
	if _, err := ReadShareChunk(shareID, 0, buf); err == nil {
		t.Fatal("allowed second read after EOF")
	}
	CloseShare(shareID)
	CloseShare(shareID)
	wantErrIs(t, CheckShareActive(shareID), sharebridge.ErrUnavailable, "CheckShareActive after close")
	_, err = ReadShareChunk(shareID, 0, buf)
	wantErrIs(t, err, sharebridge.ErrUnavailable, "ReadShareChunk after close")
}

func TestStreamShareUnknownAndInvalidInputs(t *testing.T) {
	_, err := OpenShare("")
	wantErrIs(t, err, sharebridge.ErrUnavailable, "empty OpenShare")
	_, err = OpenShare("unknown-id")
	wantErrIs(t, err, sharebridge.ErrUnavailable, "unknown OpenShare")
	wantErrIs(t, CheckShareActive("unknown-id"), sharebridge.ErrUnavailable, "unknown CheckShareActive")

	h := newTestSnapshotHandle(t, t.Name()+"-h", "doc.txt", "text/plain", []byte("abcdef"))
	id := t.Name() + "/share"
	claimAndOpenShare(t, id, h)
	if _, err := ReadShareChunk(id, 0, nil); err == nil {
		t.Fatal("accepted empty buffer")
	}
	if _, err := ReadShareChunk(id, 0, make([]byte, ChunkSize+1)); err == nil {
		t.Fatal("accepted oversized buffer")
	}
	if _, err := ShareFileName(id, -1); err == nil {
		t.Fatal("accepted negative index")
	}
	if _, err := ShareFileSize(id, 1); err == nil {
		t.Fatal("accepted out-of-range index")
	}
}

func TestStreamShareMidCopyAndPostCopyRevocation(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), ChunkSize*4)
	t.Run("mid-copy handle revoke", func(t *testing.T) {
		h := newTestSnapshotHandle(t, t.Name()+"-h", "mid.bin", "application/octet-stream", payload)
		id := t.Name() + "/share"
		claimAndOpenShare(t, id, h)
		buf := make([]byte, ChunkSize)
		if n, err := ReadShareChunk(id, 0, buf); err != nil || n != ChunkSize {
			t.Fatalf("first chunk = (%d, %v)", n, err)
		}
		must(t, h.Close())
		_, err := ReadShareChunk(id, 0, buf)
		wantErrIs(t, err, filebridge.ErrRevoked, "read after revoke")
		wantErrIs(t, CheckShareActive(id), filebridge.ErrRevoked, "CheckShareActive after revoke")
	})

	t.Run("post-copy handle revoke before chooser handoff", func(t *testing.T) {
		h0 := newTestSnapshotHandle(t, t.Name()+"-h0", "one.bin", "application/octet-stream", []byte("one"))
		h1 := newTestSnapshotHandle(t, t.Name()+"-h1", "two.bin", "application/octet-stream", []byte("two"))
		id := t.Name() + "/share"
		claimAndOpenShare(t, id, h0, h1)
		buf := make([]byte, ChunkSize)
		for i := range 2 {
			for {
				n, err := ReadShareChunk(id, i, buf)
				must(t, err)
				if n == 0 {
					break
				}
			}
		}
		must(t, CheckShareActive(id))
		must(t, h0.Close())
		wantErrIs(t, CheckShareActive(id), filebridge.ErrRevoked, "CheckShareActive after post-copy revoke")
	})

	t.Run("sharebridge release revokes active session", func(t *testing.T) {
		h := newTestSnapshotHandle(t, t.Name()+"-h", "lock.bin", "application/octet-stream", payload)
		id := t.Name() + "/share"
		claimAndOpenShare(t, id, h)
		sharebridge.Release(id)
		buf := make([]byte, ChunkSize)
		_, err := ReadShareChunk(id, 0, buf)
		wantErrIs(t, err, filebridge.ErrRevoked, "ReadShareChunk")
		_, err = ShareFileName(id, 0)
		wantErrIs(t, err, filebridge.ErrRevoked, "ShareFileName")
		_, err = ShareFileMediaType(id, 0)
		wantErrIs(t, err, filebridge.ErrRevoked, "ShareFileMediaType")
		_, err = ShareFileSize(id, 0)
		wantErrIs(t, err, filebridge.ErrRevoked, "ShareFileSize")
		wantErrIs(t, CheckShareActive(id), filebridge.ErrRevoked, "CheckShareActive")
	})

	t.Run("open rejects already revoked handle", func(t *testing.T) {
		h := newTestSnapshotHandle(t, t.Name()+"-h", "gone.bin", "application/octet-stream", []byte("x"))
		id := t.Name() + "/share"
		sharebridge.Claim(id, sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}})
		defer CloseShare(id)
		must(t, h.Close())
		_, err := OpenShare(id)
		wantErrIs(t, err, filebridge.ErrRevoked, "OpenShare on revoked handle")
	})
}

func TestStreamShareCombinedMaxStreamBytesRejected(t *testing.T) {
	h0 := newTestSnapshotHandle(t, t.Name()+"-h0", "a.bin", "application/octet-stream", []byte("a"))
	h1 := newTestSnapshotHandle(t, t.Name()+"-h1", "b.bin", "application/octet-stream", []byte("b"))
	id := t.Name() + "/over"
	sf0, sf1 := sharing.StreamFileFromHandle(h0), sharing.StreamFileFromHandle(h1)
	sf0.Size, sf1.Size = files.MaxStreamBytes, 1
	sharebridge.Claim(id, sharing.Request{StreamFiles: []sharing.StreamFile{sf0, sf1}})
	defer CloseShare(id)
	if _, err := OpenShare(id); err == nil {
		t.Fatal("OpenShare accepted claim exceeding MaxStreamBytes")
	}
}

func TestStreamShareCheckActiveRejectsFailedSession(t *testing.T) {
	h := newTestSnapshotHandle(t, t.Name()+"-h", "doc.txt", "text/plain", []byte("hello"))
	id := t.Name() + "/failed"
	claimAndOpenShare(t, id, h)
	_, err := ReadShareChunk(id, 1, make([]byte, ChunkSize))
	wantErrIs(t, err, errShareTransfer, "ReadShareChunk out-of-range")
	wantErrIs(t, CheckShareActive(id), errShareTransfer, "CheckShareActive on failed session")
}

func TestStreamShareConcurrentOpenAndClose(t *testing.T) {
	h := newTestSnapshotHandle(t, t.Name()+"-h", "race.bin", "application/octet-stream", []byte("payload"))
	for i := range 200 {
		id := fmt.Sprintf("%s/race-%d", t.Name(), i)
		sharebridge.Claim(id, sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}})
		start := make(chan struct{})
		var wg sync.WaitGroup
		var openErr error
		var count int
		wg.Add(2)
		go func() { defer wg.Done(); <-start; count, openErr = OpenShare(id) }()
		go func() { defer wg.Done(); <-start; CloseShare(id) }()
		close(start)
		wg.Wait()
		if openErr != nil {
			if !errors.Is(openErr, sharebridge.ErrUnavailable) && !errors.Is(openErr, filebridge.ErrRevoked) {
				t.Fatalf("iter %d: unexpected OpenShare error %v", i, openErr)
			}
		} else if count != 1 {
			t.Fatalf("iter %d: OpenShare count = %d, want 1", i, count)
		}
		shareMu.Lock()
		_, leaked := shareSessions[id]
		shareMu.Unlock()
		if leaked {
			CloseShare(id)
			t.Fatalf("iter %d: shareSessions leaked entry for %q", i, id)
		}
		wantErrIs(t, CheckShareActive(id), sharebridge.ErrUnavailable, fmt.Sprintf("iter %d CheckShareActive", i))
	}
}
