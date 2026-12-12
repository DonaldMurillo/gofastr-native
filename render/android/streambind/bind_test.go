package streambind

import (
	"errors"
	"io"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func TestWriteImportChecksTheHostBuffer(t *testing.T) {
	id := t.Name()
	task := filebridge.ClaimImport(id, 1<<20, func(string, string) error { return nil })
	defer Release(id)
	if err := BeginImport(id, t.TempDir(), "test.bin", "application/octet-stream"); err != nil {
		t.Fatal(err)
	}
	// Each refused buffer fails the import, so check them on fresh claims.
	for _, test := range []struct {
		size, count int
	}{
		{8, 0},
		{8, -1},
		{8, 9},
		{ChunkSize + 1, 5},
	} {
		refused := id + "/refused"
		filebridge.ClaimImport(refused, 1<<20, func(string, string) error { return nil })
		if err := BeginImport(refused, t.TempDir(), "test.bin", "application/octet-stream"); err != nil {
			t.Fatal(err)
		}
		if err := WriteImport(refused, make([]byte, test.size), test.count); err == nil {
			t.Errorf("accepted %d of a %d byte buffer", test.count, test.size)
		}
		Release(refused)
	}
	// Only the filled prefix of a reused buffer belongs to the file.
	buf := make([]byte, ChunkSize)
	if err := WriteImport(id, buf, 5); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}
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
	if err := FinishMultiImport(""); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("empty id err = %v, want %v", err, filebridge.ErrUnavailable)
	}
	if err := FinishMultiImport("unclaimed-multi-id"); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("unclaimed id err = %v, want %v", err, filebridge.ErrUnavailable)
	}

	// Happy path: ordered non-empty and 0-byte files within budget.
	id := t.Name() + "/happy"
	dir := t.TempDir()
	task := filebridge.ClaimMultiImport(id, 3, 8, 12, func(string, string) error { return nil })
	defer Release(id)

	// Finishing before any file is imported must fail.
	if err := FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("empty batch FinishMultiImport err = %v, want %v", err, filebridge.ErrUnavailable)
	}

	if err := BeginImport(id, dir, "second.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("hello"), 5); err != nil {
		t.Fatal(err)
	}
	// Finishing while a file is still open must fail.
	if err := FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("open file FinishMultiImport err = %v, want %v", err, filebridge.ErrUnavailable)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}

	// 0-byte file in the same batch.
	if err := BeginImport(id, dir, "empty.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}

	if err := BeginImport(id, dir, "first.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("world"), 5); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}

	if err := FinishMultiImport(id); err != nil {
		t.Fatalf("FinishMultiImport: %v", err)
	}
	// Calling FinishMultiImport twice must fail.
	if err := FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("second FinishMultiImport err = %v, want %v", err, filebridge.ErrUnavailable)
	}

	handles := task.BorrowMultiImport()
	if len(handles) != 3 {
		t.Fatalf("borrowed %d handles, want 3", len(handles))
	}
	if !task.SettleMultiImport(id) {
		t.Fatal("SettleMultiImport returned false")
	}
	defer func() {
		for _, h := range handles {
			h.Close()
		}
	}()

	want := []struct {
		name string
		data string
	}{
		{"second.txt", "hello"},
		{"empty.txt", ""},
		{"first.txt", "world"},
	}
	for i, w := range want {
		if got := handles[i].Info().Name; got != w.name {
			t.Fatalf("handle[%d].Name = %q, want %q", i, got, w.name)
		}
		r, err := handles[i].Open()
		if err != nil {
			t.Fatalf("handle[%d].Open: %v", i, err)
		}
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatalf("handle[%d] read: %v", i, err)
		}
		if string(got) != w.data {
			t.Fatalf("handle[%d] data = %q, want %q", i, got, w.data)
		}
	}

	// Cancellation rejects FinishMultiImport and Release discards earlier snapshots.
	cancelledID := t.Name() + "/cancelled"
	cancelledTask := filebridge.ClaimMultiImport(cancelledID, 2, 8, 12, func(string, string) error { return nil })
	if err := BeginImport(cancelledID, dir, "one.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(cancelledID, []byte("abc"), 3); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(cancelledID); err != nil {
		t.Fatal(err)
	}
	Cancel(cancelledID)
	if err := FinishMultiImport(cancelledID); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("cancelled FinishMultiImport err = %v, want %v", err, filebridge.ErrUnavailable)
	}
	if got := cancelledTask.BorrowMultiImport(); got != nil {
		t.Fatalf("cancelled task borrowed handles: %v", got)
	}
	Release(cancelledID)

	// Revocation via Release after FinishImport rejects FinishMultiImport.
	revokedID := t.Name() + "/revoked"
	revokedTask := filebridge.ClaimMultiImport(revokedID, 2, 8, 12, func(string, string) error { return nil })
	if err := BeginImport(revokedID, dir, "one.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(revokedID); err != nil {
		t.Fatal(err)
	}
	Release(revokedID)
	if err := FinishMultiImport(revokedID); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("revoked FinishMultiImport err = %v, want %v", err, filebridge.ErrUnavailable)
	}
	if got := revokedTask.BorrowMultiImport(); got != nil {
		t.Fatalf("revoked task borrowed handles: %v", got)
	}
}
