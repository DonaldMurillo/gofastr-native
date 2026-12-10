package hostfiles

import (
	"errors"
	"mime"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestTransferDocumentImport(t *testing.T) {
	dir := t.TempDir()
	text := filepath.Join(dir, "draft.txt")
	image := filepath.Join(dir, "draft.png")
	empty := filepath.Join(dir, "empty.txt")
	for path, content := range map[string]string{text: "note", image: "note", empty: ""} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pick := files.Pick{Title: "Import text", Extensions: []string{".txt"}, MaxBytes: 4}
	result := TransferDocument(text, nativeui.FileRequest{Pick: &pick})
	if result.Status != nativeui.EffectCompleted || result.File == nil || result.File.Name != "draft.txt" || string(result.File.Data) != "note" {
		t.Fatalf("valid import = %+v", result)
	}
	kind, _, err := mime.ParseMediaType(result.File.MediaType)
	if err != nil || kind != "text/plain" {
		t.Fatalf("import content type = %q, error = %v", result.File.MediaType, err)
	}
	for _, test := range []struct {
		name string
		path string
		pick files.Pick
	}{
		{"filter bypass", image, pick},
		{"directory", dir, pick},
		{"zero byte limit", empty, files.Pick{Title: "Import text"}},
		{"oversize", text, files.Pick{Title: "Import text", MaxBytes: 3}},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := TransferDocument(test.path, nativeui.FileRequest{Pick: &test.pick})
			if result.Status != nativeui.EffectFailed || result.File != nil {
				t.Fatalf("invalid import = %+v", result)
			}
		})
	}
	t.Run("device", func(t *testing.T) {
		if info, err := os.Stat(os.DevNull); err != nil || info.Mode().IsRegular() {
			t.Skip("the null device cannot be inspected as a special file")
		}
		request := nativeui.FileRequest{Pick: &files.Pick{Title: "Import", MaxBytes: 4}}
		if result := TransferDocument(os.DevNull, request); result.Status != nativeui.EffectFailed || result.File != nil {
			t.Fatalf("special-file import = %+v", result)
		}
	})
}

func TestOversizedDocumentImportUsesBoundedMemory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oversized.txt")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	truncateErr := file.Truncate(64 << 20)
	closeErr := file.Close()
	if truncateErr != nil || closeErr != nil {
		t.Fatalf("create oversized fixture: truncate %v, close %v", truncateErr, closeErr)
	}

	request := nativeui.FileRequest{Pick: &files.Pick{Title: "Import", MaxBytes: 4}}
	var start, end runtime.MemStats
	runtime.ReadMemStats(&start)
	result := TransferDocument(path, request)
	runtime.ReadMemStats(&end)

	if result.Status != nativeui.EffectFailed || result.File != nil {
		t.Fatalf("oversized import = %+v, want failure without file data", result)
	}
	if allocated := end.TotalAlloc - start.TotalAlloc; allocated >= 1<<20 {
		t.Fatalf("oversized import allocated %d bytes, want less than 1 MiB", allocated)
	}
}

func TestTransferDocumentExport(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "out.txt")
	if err := os.WriteFile(destination, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	document := files.Document{MediaType: "text/plain", Data: []byte("exported")}
	if result := TransferDocument(destination, nativeui.FileRequest{Export: &document}); result.Status != nativeui.EffectFailed {
		t.Fatalf("invalid export = %+v", result)
	}
	requireFileContent(t, destination, "existing")
	alias := filepath.Join(dir, "alias.txt")
	if err := os.Link(destination, alias); err != nil {
		t.Skipf("cannot make a hard link to verify replacement: %v", err)
	}
	document.Name = "out.txt"
	if result := TransferDocument(destination, nativeui.FileRequest{Export: &document}); result.Status != nativeui.EffectCompleted {
		t.Fatalf("valid export = %+v", result)
	}
	requireFileContent(t, destination, "exported")
	requireFileContent(t, alias, "existing")
}

func TestWriteFileKeepsExistingDestinationOnFailure(t *testing.T) {
	writeFailed := errors.New("write failed")
	for _, test := range []struct {
		name string
		fail func(*os.File) error
		want error
	}{
		{"write error", func(*os.File) error { return writeFailed }, writeFailed},
		{"closed file", func(file *os.File) error { return file.Close() }, os.ErrClosed},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			destination := filepath.Join(dir, "out.txt")
			if err := os.WriteFile(destination, []byte("existing"), 0o600); err != nil {
				t.Fatal(err)
			}
			err := WriteFile(destination, func(file *os.File) error {
				if filepath.Dir(file.Name()) != dir || file.Name() == destination {
					t.Errorf("save must write to a sibling temporary file, got %s", file.Name())
				}
				if _, err := file.WriteString("partial output"); err != nil {
					return err
				}
				return test.fail(file)
			}, nil)
			if !errors.Is(err, test.want) {
				t.Fatalf("save error = %v, want %v", err, test.want)
			}
			requireFileContent(t, destination, "existing")
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].Name() != "out.txt" {
				t.Fatalf("save left temporary files: %v, error = %v", entries, err)
			}
		})
	}
}

func requireFileContent(t *testing.T, path, want string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil || string(content) != want {
		t.Fatalf("content of %s = %q, error = %v, want %q", filepath.Base(path), content, err, want)
	}
}
