package streambind

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/internal/sharebridge"
)

func newTestSnapshotHandle(t *testing.T, id, name, mediaType string, data []byte) *files.Handle {
	t.Helper()
	task := filebridge.ClaimImport(id, int64(max(len(data), 1)), func(string, string) error { return nil })
	defer filebridge.Release(id)
	if err := filebridge.BeginImport(id, t.TempDir(), name, mediaType); err != nil {
		t.Fatal(err)
	}
	for off := 0; off < len(data); off += ChunkSize {
		end := min(off+ChunkSize, len(data))
		if err := filebridge.WriteImport(id, data[off:end]); err != nil {
			t.Fatal(err)
		}
	}
	if err := filebridge.FinishImport(id); err != nil {
		t.Fatal(err)
	}
	h := task.TakeImport()
	if h == nil {
		t.Fatal("failed to import test snapshot handle")
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func TestStreamShareMultiMiBAndEmptyFiles(t *testing.T) {
	// > 1 MiB binary payload + 0-byte file + duplicate filename in same share.
	const largeSize = files.MaxBytes + 300*1024 // ~1.3 MiB
	large := bytes.Repeat([]byte{0x13, 0x37, 0x00, 0xfe}, largeSize/4)
	small := []byte("duplicate-name-second-file")

	h0 := newTestSnapshotHandle(t, t.Name()+"-h0", "report.bin", "application/octet-stream", large)
	h1 := newTestSnapshotHandle(t, t.Name()+"-h1", "empty.txt", "text/plain", nil)
	h2 := newTestSnapshotHandle(t, t.Name()+"-h2", "report.bin", "application/octet-stream", small)

	shareID := t.Name() + "/share"
	sharebridge.Claim(shareID, sharing.Request{
		Title: "Bundle",
		StreamFiles: []sharing.StreamFile{
			sharing.StreamFileFromHandle(h0),
			sharing.StreamFileFromHandle(h1),
			sharing.StreamFileFromHandle(h2),
		},
	})
	defer CloseShare(shareID)

	count, err := OpenShare(shareID)
	if err != nil || count != 3 {
		t.Fatalf("OpenShare = (%d, %v), want (3, nil)", count, err)
	}
	// Replay of OpenShare must fail (one-shot Take).
	if _, err := OpenShare(shareID); !errors.Is(err, sharebridge.ErrUnavailable) {
		t.Fatalf("replayed OpenShare err = %v, want %v", err, sharebridge.ErrUnavailable)
	}

	want := []struct {
		name      string
		mediaType string
		data      []byte
	}{
		{"report.bin", "application/octet-stream", large},
		{"empty.txt", "text/plain", nil},
		{"report.bin", "application/octet-stream", small},
	}

	buf := make([]byte, ChunkSize)
	for i, w := range want {
		name, err := ShareFileName(shareID, i)
		if err != nil || name != w.name {
			t.Fatalf("file[%d] name = (%q, %v), want %q", i, name, err, w.name)
		}
		mediaType, err := ShareFileMediaType(shareID, i)
		if err != nil || mediaType != w.mediaType {
			t.Fatalf("file[%d] mediaType = (%q, %v), want %q", i, mediaType, err, w.mediaType)
		}
		size, err := ShareFileSize(shareID, i)
		if err != nil || size != int64(len(w.data)) {
			t.Fatalf("file[%d] size = (%d, %v), want %d", i, size, err, len(w.data))
		}
		var out bytes.Buffer
		chunks := 0
		for {
			n, err := ReadShareChunk(shareID, i, buf)
			if err != nil {
				t.Fatalf("file[%d] ReadShareChunk: %v", i, err)
			}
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

	if err := CheckShareActive(shareID); err != nil {
		t.Fatalf("CheckShareActive failed on live share: %v", err)
	}
	// Re-reading an already completed index must fail.
	if _, err := ReadShareChunk(shareID, 0, buf); err == nil {
		t.Fatal("allowed second read after EOF")
	}
	CloseShare(shareID)
	// Idempotent close & subsequent calls fail cleanly.
	CloseShare(shareID)
	if err := CheckShareActive(shareID); !errors.Is(err, sharebridge.ErrUnavailable) {
		t.Fatalf("CheckShareActive after close = %v, want %v", err, sharebridge.ErrUnavailable)
	}
	if _, err := ReadShareChunk(shareID, 0, buf); !errors.Is(err, sharebridge.ErrUnavailable) {
		t.Fatalf("ReadShareChunk after close = %v, want %v", err, sharebridge.ErrUnavailable)
	}
}

func TestStreamShareUnknownAndInvalidInputs(t *testing.T) {
	if _, err := OpenShare(""); !errors.Is(err, sharebridge.ErrUnavailable) {
		t.Fatalf("empty OpenShare = %v", err)
	}
	if _, err := OpenShare("unknown-id"); !errors.Is(err, sharebridge.ErrUnavailable) {
		t.Fatalf("unknown OpenShare = %v", err)
	}
	if err := CheckShareActive("unknown-id"); !errors.Is(err, sharebridge.ErrUnavailable) {
		t.Fatalf("unknown CheckShareActive = %v", err)
	}

	h := newTestSnapshotHandle(t, t.Name()+"-h", "doc.txt", "text/plain", []byte("abcdef"))
	id := t.Name() + "/share"
	sharebridge.Claim(id, sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}})
	defer CloseShare(id)

	if _, err := OpenShare(id); err != nil {
		t.Fatal(err)
	}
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
		sharebridge.Claim(id, sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}})
		defer CloseShare(id)

		if _, err := OpenShare(id); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, ChunkSize)
		n, err := ReadShareChunk(id, 0, buf)
		if err != nil || n != ChunkSize {
			t.Fatalf("first chunk = (%d, %v)", n, err)
		}
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadShareChunk(id, 0, buf); !errors.Is(err, filebridge.ErrRevoked) {
			t.Fatalf("read after revoke = %v, want %v", err, filebridge.ErrRevoked)
		}
		if err := CheckShareActive(id); !errors.Is(err, filebridge.ErrRevoked) {
			t.Fatalf("CheckShareActive after revoke = %v, want %v", err, filebridge.ErrRevoked)
		}
	})

	t.Run("post-copy handle revoke before chooser handoff", func(t *testing.T) {
		h0 := newTestSnapshotHandle(t, t.Name()+"-h0", "one.bin", "application/octet-stream", []byte("one"))
		h1 := newTestSnapshotHandle(t, t.Name()+"-h1", "two.bin", "application/octet-stream", []byte("two"))
		id := t.Name() + "/share"
		sharebridge.Claim(id, sharing.Request{StreamFiles: []sharing.StreamFile{
			sharing.StreamFileFromHandle(h0),
			sharing.StreamFileFromHandle(h1),
		}})
		defer CloseShare(id)

		if _, err := OpenShare(id); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, ChunkSize)
		for i := range 2 {
			for {
				n, err := ReadShareChunk(id, i, buf)
				if err != nil {
					t.Fatalf("file %d read: %v", i, err)
				}
				if n == 0 {
					break
				}
			}
		}
		if err := CheckShareActive(id); err != nil {
			t.Fatalf("CheckShareActive before revoke: %v", err)
		}
		// Revoke first handle AFTER both files reached EOF.
		if err := h0.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckShareActive(id); !errors.Is(err, filebridge.ErrRevoked) {
			t.Fatalf("CheckShareActive after post-copy revoke = %v, want %v", err, filebridge.ErrRevoked)
		}
	})

	t.Run("sharebridge release revokes active session", func(t *testing.T) {
		h := newTestSnapshotHandle(t, t.Name()+"-h", "lock.bin", "application/octet-stream", payload)
		id := t.Name() + "/share"
		sharebridge.Claim(id, sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}})
		defer CloseShare(id)

		if _, err := OpenShare(id); err != nil {
			t.Fatal(err)
		}
		sharebridge.Release(id)
		buf := make([]byte, ChunkSize)
		if _, err := ReadShareChunk(id, 0, buf); !errors.Is(err, filebridge.ErrRevoked) {
			t.Fatalf("read after sharebridge.Release = %v, want %v", err, filebridge.ErrRevoked)
		}
		if _, err := ShareFileName(id, 0); !errors.Is(err, filebridge.ErrRevoked) {
			t.Fatalf("ShareFileName after sharebridge.Release = %v, want %v", err, filebridge.ErrRevoked)
		}
		if _, err := ShareFileMediaType(id, 0); !errors.Is(err, filebridge.ErrRevoked) {
			t.Fatalf("ShareFileMediaType after sharebridge.Release = %v, want %v", err, filebridge.ErrRevoked)
		}
		if _, err := ShareFileSize(id, 0); !errors.Is(err, filebridge.ErrRevoked) {
			t.Fatalf("ShareFileSize after sharebridge.Release = %v, want %v", err, filebridge.ErrRevoked)
		}
		if err := CheckShareActive(id); !errors.Is(err, filebridge.ErrRevoked) {
			t.Fatalf("CheckShareActive after sharebridge.Release = %v, want %v", err, filebridge.ErrRevoked)
		}
	})

	t.Run("open rejects already revoked handle", func(t *testing.T) {
		h := newTestSnapshotHandle(t, t.Name()+"-h", "gone.bin", "application/octet-stream", []byte("x"))
		id := t.Name() + "/share"
		sharebridge.Claim(id, sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}})
		defer CloseShare(id)
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenShare(id); !errors.Is(err, filebridge.ErrRevoked) {
			t.Fatalf("OpenShare on revoked handle = %v, want %v", err, filebridge.ErrRevoked)
		}
	})
}

func TestStreamShareCombinedMaxStreamBytesRejected(t *testing.T) {
	// Even if a caller forged a claim exceeding MaxStreamBytes, OpenShare rejects it.
	h0 := newTestSnapshotHandle(t, t.Name()+"-h0", "a.bin", "application/octet-stream", []byte("a"))
	h1 := newTestSnapshotHandle(t, t.Name()+"-h1", "b.bin", "application/octet-stream", []byte("b"))
	id := t.Name() + "/over"
	sf0 := sharing.StreamFileFromHandle(h0)
	sf1 := sharing.StreamFileFromHandle(h1)
	sf0.Size = files.MaxStreamBytes
	sf1.Size = 1
	sharebridge.Claim(id, sharing.Request{StreamFiles: []sharing.StreamFile{sf0, sf1}})
	defer CloseShare(id)
	if _, err := OpenShare(id); err == nil {
		t.Fatal("OpenShare accepted claim exceeding MaxStreamBytes")
	}
}

func TestStreamShareCheckActiveRejectsFailedSession(t *testing.T) {
	h := newTestSnapshotHandle(t, t.Name()+"-h", "doc.txt", "text/plain", []byte("hello"))
	id := t.Name() + "/failed"
	sharebridge.Claim(id, sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}})
	defer CloseShare(id)

	if _, err := OpenShare(id); err != nil {
		t.Fatal(err)
	}
	// Trigger a transfer failure (out-of-range index marks session failed).
	buf := make([]byte, ChunkSize)
	if _, err := ReadShareChunk(id, 1, buf); !errors.Is(err, errShareTransfer) {
		t.Fatalf("ReadShareChunk out-of-range = %v, want %v", err, errShareTransfer)
	}
	if err := CheckShareActive(id); !errors.Is(err, errShareTransfer) {
		t.Fatalf("CheckShareActive on failed session = %v, want %v", err, errShareTransfer)
	}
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
		go func() {
			defer wg.Done()
			<-start
			count, openErr = OpenShare(id)
		}()
		go func() {
			defer wg.Done()
			<-start
			CloseShare(id)
		}()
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
			t.Fatalf("iter %d: shareSessions leaked revoked/closed entry for %q", i, id)
		}
		if err := CheckShareActive(id); !errors.Is(err, sharebridge.ErrUnavailable) {
			t.Fatalf("iter %d: CheckShareActive after concurrent close = %v, want %v", i, err, sharebridge.ErrUnavailable)
		}
	}
}
