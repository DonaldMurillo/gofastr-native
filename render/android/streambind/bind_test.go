package streambind

import (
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
