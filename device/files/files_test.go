package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/privatefile"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func TestBookmarkIDValidation(t *testing.T) {
	for _, tc := range []struct {
		id string
		ok bool
	}{
		{"bm-0123456789abcdef0123456789abcdef", true},
		{"a", true},
		{"doc_1.2-3", true},
		{strings.Repeat("a", 64), true},
		{"", false},
		{strings.Repeat("a", 65), false},
		{"-leading-dash", false},
		{".leading-dot", false},
		{"_leading-underscore", false},
		{"UPPERCASE", false},
		{"content://com.android.providers.downloads.documents/document/1", false},
		{"/data/user/0/app/files/secret.pdf", false},
		{`C:\Windows\Temp\file.txt`, false},
		{"bm-123/456", false},
		{"bm-123\n456", false},
		{"bm-123 456", false},
	} {
		if err := ValidateBookmarkID(tc.id); (err == nil) != tc.ok {
			t.Errorf("ValidateBookmarkID(%q) = %v, want ok=%t", tc.id, err, tc.ok)
		}
	}
}

func TestBookmarkValidate(t *testing.T) {
	valid := Bookmark{ID: "bm-0123456789abcdef0123456789abcdef", Name: "report.pdf", MediaType: "application/pdf", Size: 4096, Status: BookmarkActive}
	mustErrf(t, valid.Validate(), "valid bookmark rejected")
	for name, mutate := range map[string]func(*Bookmark){
		"empty status allowed": func(b *Bookmark) { b.Status = "" },
		"revoked status":       func(b *Bookmark) { b.Status = BookmarkRevoked },
		"expired status":       func(b *Bookmark) { b.Status = BookmarkExpired },
		"zero size":            func(b *Bookmark) { b.Size = 0 },
	} {
		b := valid
		mutate(&b)
		if err := b.Validate(); err != nil {
			t.Errorf("%s rejected: %v", name, err)
		}
	}
	for name, mutate := range map[string]func(*Bookmark){
		"raw uri id":      func(b *Bookmark) { b.ID = "content://provider/doc/1" },
		"empty name":      func(b *Bookmark) { b.Name = "" },
		"path traversal":  func(b *Bookmark) { b.Name = "../secret.pdf" },
		"slash in name":   func(b *Bookmark) { b.Name = "dir/report.pdf" },
		"backslash name":  func(b *Bookmark) { b.Name = `dir\report.pdf` },
		"control in name": func(b *Bookmark) { b.Name = "report\x00.pdf" },
		"bad media type":  func(b *Bookmark) { b.MediaType = "invalid" },
		"negative size":   func(b *Bookmark) { b.Size = -1 },
		"unknown status":  func(b *Bookmark) { b.Status = "pending" },
	} {
		b := valid
		mutate(&b)
		if err := b.Validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestPickBookmarkValidateAndAccept(t *testing.T) {
	pick := PickBookmark{Title: "Pin document", Extensions: []string{".pdf", ".txt"}, MaxBytes: 1024}
	mustErrf(t, pick.Validate(), "valid PickBookmark rejected")
	for name, bad := range map[string]PickBookmark{
		"missing title":       {MaxBytes: 1024},
		"zero max bytes":      {Title: "Pin"},
		"negative max bytes":  {Title: "Pin", MaxBytes: -5},
		"extension no dot":    {Title: "Pin", Extensions: []string{"pdf"}, MaxBytes: 1024},
		"too many extensions": {Title: "Pin", Extensions: make([]string, 17), MaxBytes: 1024},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	good := Bookmark{ID: "bm-0123456789abcdef0123456789abcdef", Name: "notes.PDF", MediaType: "application/pdf", Size: 1024, Status: BookmarkActive}
	mustErrf(t, pick.Accept(good), "valid bookmark rejected")
	mustErrf(t, pick.Accept(Bookmark{ID: good.ID, Name: "notes.txt", MediaType: "text/plain", Size: 0}), "empty-status bookmark rejected")
	for name, bad := range map[string]Bookmark{
		"wrong extension": {ID: good.ID, Name: "notes.bin", MediaType: "application/octet-stream", Size: 10, Status: BookmarkActive},
		"oversized":       {ID: good.ID, Name: "notes.pdf", MediaType: "application/pdf", Size: 1025, Status: BookmarkActive},
		"revoked status":  {ID: good.ID, Name: "notes.pdf", MediaType: "application/pdf", Size: 10, Status: BookmarkRevoked},
		"expired status":  {ID: good.ID, Name: "notes.pdf", MediaType: "application/pdf", Size: 10, Status: BookmarkExpired},
		"bad name":        {ID: good.ID, Name: "../notes.pdf", MediaType: "application/pdf", Size: 10, Status: BookmarkActive},
		"bad id":          {ID: "content://doc/1", Name: "notes.pdf", MediaType: "application/pdf", Size: 10, Status: BookmarkActive},
	} {
		if err := pick.Accept(bad); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestReopenForgetAndListBookmarksValidate(t *testing.T) {
	reopen := ReopenBookmark{BookmarkID: "bm-0123456789abcdef0123456789abcdef", MaxBytes: 2048}
	mustErrf(t, reopen.Validate(), "valid ReopenBookmark rejected")
	mustErrf(t, reopen.Accept("report.pdf", "application/pdf"), "valid reopen metadata rejected")
	if err := reopen.Accept("../report.pdf", "application/pdf"); err == nil {
		t.Fatal("reopen accepted unsafe path")
	}
	if err := reopen.Accept("report.pdf", "not-a-mime"); err == nil {
		t.Fatal("reopen accepted invalid media type")
	}
	for name, bad := range map[string]ReopenBookmark{
		"empty id":      {MaxBytes: 10},
		"uri id":        {BookmarkID: "content://a/b", MaxBytes: 10},
		"zero limit":    {BookmarkID: reopen.BookmarkID},
		"negative size": {BookmarkID: reopen.BookmarkID, MaxBytes: -1},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	mustErrf(t, (ForgetBookmark{BookmarkID: reopen.BookmarkID}).Validate(), "valid ForgetBookmark rejected")
	if err := (ForgetBookmark{BookmarkID: "content://a/b"}).Validate(); err == nil {
		t.Fatal("ForgetBookmark accepted raw URI")
	}
	mustErrf(t, (ListBookmarks{}).Validate(), "ListBookmarks rejected")
	mustErrIf(t, MaxBookmarks != 32, "MaxBookmarks = %d, want 32", MaxBookmarks)
}

func TestFolderPickValidate(t *testing.T) {
	valid := FolderPick{Title: "Choose folder", Extensions: []string{".txt", ".md"}, MaxFiles: 8, MaxBytes: 1 << 20, MaxTotalBytes: 4 << 20}
	for _, tc := range []struct {
		name string
		pick FolderPick
		ok   bool
	}{
		{"valid flat", valid, true},
		{"valid recursive", FolderPick{Title: "Choose folder", MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1, Recursive: true}, true},
		{"valid max bounds", FolderPick{Title: strings.Repeat("a", 200), MaxFiles: MaxFolderFiles, MaxBytes: MaxFolderFileBytes, MaxTotalBytes: MaxFolderTotalBytes}, true},
		{"empty title", FolderPick{Title: "", MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"whitespace title", FolderPick{Title: "   ", MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"control char in title", FolderPick{Title: "Choose\nfolder", MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"invalid utf8 title", FolderPick{Title: "Choose \xff", MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"title too long", FolderPick{Title: strings.Repeat("a", 201), MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"zero maxFiles", FolderPick{Title: "Choose", MaxFiles: 0, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"negative maxFiles", FolderPick{Title: "Choose", MaxFiles: -1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"maxFiles above limit", FolderPick{Title: "Choose", MaxFiles: MaxFolderFiles + 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"zero maxBytes", FolderPick{Title: "Choose", MaxFiles: 1, MaxBytes: 0, MaxTotalBytes: 1}, false},
		{"negative maxBytes", FolderPick{Title: "Choose", MaxFiles: 1, MaxBytes: -1, MaxTotalBytes: 1}, false},
		{"maxBytes above limit", FolderPick{Title: "Choose", MaxFiles: 1, MaxBytes: MaxFolderFileBytes + 1, MaxTotalBytes: MaxFolderFileBytes + 1}, false},
		{"maxTotalBytes below maxBytes", FolderPick{Title: "Choose", MaxFiles: 2, MaxBytes: 10, MaxTotalBytes: 9}, false},
		{"maxTotalBytes above limit", FolderPick{Title: "Choose", MaxFiles: 2, MaxBytes: 10, MaxTotalBytes: MaxFolderTotalBytes + 1}, false},
		{"uppercase extension", FolderPick{Title: "Choose", Extensions: []string{".TXT"}, MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"missing dot extension", FolderPick{Title: "Choose", Extensions: []string{"txt"}, MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"too many extensions", FolderPick{Title: "Choose", Extensions: []string{".a", ".b", ".c", ".d", ".e", ".f", ".g", ".h", ".i", ".j", ".k", ".l", ".m", ".n", ".o", ".p", ".q"}, MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"extension with slash", FolderPick{Title: "Choose", Extensions: []string{".a/b"}, MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.pick.Validate(); (err == nil) != tc.ok {
				t.Errorf("%+v: Validate() = %v, want ok=%t", tc.pick, err, tc.ok)
			}
		})
	}
}

func TestFolderPickAccept(t *testing.T) {
	flat := FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32}
	for _, tc := range []struct {
		name, mediaType string
		ok              bool
	}{
		{"notes.txt", "text/plain", true},
		{"NOTES.TXT", "text/plain; charset=utf-8", true},
		{"notes.md", "text/plain", false},
		{"sub/notes.txt", "text/plain", false},
		{"../notes.txt", "text/plain", false},
		{"..", "text/plain", false},
		{".", "text/plain", false},
		{"C:notes.txt", "text/plain", false},
		{"notes\n.txt", "text/plain", false},
		{"notes\xff.txt", "text/plain", false},
		{strings.Repeat("a", 197) + ".txt", "text/plain", false},
		{"notes.txt", "invalid", false},
		{"notes.txt", "", false},
	} {
		t.Run("flat/"+tc.name, func(t *testing.T) {
			if err := flat.Accept(tc.name, tc.mediaType); (err == nil) != tc.ok {
				t.Errorf("flat.Accept(%q, %q) = %v, want ok=%t", tc.name, tc.mediaType, err, tc.ok)
			}
		})
	}
	recursive := FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32, Recursive: true}
	for _, tc := range []struct {
		name, mediaType string
		ok              bool
	}{
		{"notes.txt", "text/plain", true},
		{"a/notes.TXT", "text/plain", true},
		{"a/b/c/d/notes.txt", "text/plain", true},
		{"a/b/c/d/e/notes.txt", "text/plain", false},
		{"/a/notes.txt", "text/plain", false},
		{"a/notes.txt/", "text/plain", false},
		{"a//notes.txt", "text/plain", false},
		{"a/../notes.txt", "text/plain", false},
		{"../notes.txt", "text/plain", false},
		{"./notes.txt", "text/plain", false},
		{"a/./notes.txt", "text/plain", false},
		{"a\\notes.txt", "text/plain", false},
		{"C:/a/notes.txt", "text/plain", false},
		{"a/notes.txt:stream", "text/plain", false},
		{"a/notes.bin", "text/plain", false},
		{"a/notes\x00.txt", "text/plain", false},
		{strings.Repeat("a", 197) + ".txt", "text/plain", false},
		{"a/notes.txt", "bad", false},
	} {
		t.Run("recursive/"+tc.name, func(t *testing.T) {
			if err := recursive.Accept(tc.name, tc.mediaType); (err == nil) != tc.ok {
				t.Errorf("recursive.Accept(%q, %q) = %v, want ok=%t", tc.name, tc.mediaType, err, tc.ok)
			}
		})
	}
	unfiltered := FolderPick{Title: "Import", MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32, Recursive: true}
	if err := unfiltered.Accept("sub/data.bin", "application/octet-stream"); err != nil {
		t.Errorf("unfiltered recursive accept failed: %v", err)
	}
}

func TestImportIdentitySurvivesRestartAndFullQuota(t *testing.T) {
	directory := t.TempDir()
	store, err := NewStore(directory)
	mustErr(t, err)
	ctx := context.Background()
	document := Document{Name: "brief.txt", MediaType: "text/plain", Data: []byte("original")}
	first, err := store.PutOnce(ctx, "note-1", "share-1.file-0", document)
	mustErr(t, err)
	for i := 1; i < MaxStoredFiles; i++ {
		if _, err := store.Put(ctx, fmt.Sprint(i), document); err != nil {
			t.Fatal(err)
		}
	}
	store, err = NewStore(directory)
	mustErr(t, err)
	again, err := store.PutOnce(ctx, "note-1", "share-1.file-0", document)
	mustErrIf(t, err != nil || again.Handle != first.Handle, "repeated import used quota or changed identity: %v", err)
	document.Data = []byte("different")
	if _, err := store.PutOnce(ctx, "note-1", "share-1.file-0", document); err == nil {
		t.Fatal("import identity overwrote its original bytes")
	}
	if _, err := store.Read(ctx, "another-note", first.Handle); err == nil {
		t.Fatal("another collection read the imported bytes")
	}
}

func TestImportResumesAfterInterruptedTemporaryWrite(t *testing.T) {
	directory := t.TempDir()
	store, err := NewStore(directory)
	mustErr(t, err)
	document := Document{Name: "brief.txt", MediaType: "text/plain", Data: []byte("complete content")}
	first, err := store.PutOnce(context.Background(), "note", "share", document)
	mustErr(t, err)
	mustErr(t, os.Remove(filepath.Join(directory, first.Handle+".json")))
	mustErr(t, os.WriteFile(filepath.Join(directory, first.Handle+".tmp"), []byte("partial"), 0600))
	store, err = NewStore(directory)
	mustErr(t, err)
	again, err := store.PutOnce(context.Background(), "note", "share", document)
	mustErrIf(t, err != nil || again.Handle != first.Handle, "interrupted import could not resume: %v", err)
	read, err := store.Read(context.Background(), "note", again.Handle)
	mustErrIf(t, err != nil || string(read.Data) != string(document.Data), "resumed bytes differ: %v", err)
}

func TestDocumentScanValidate(t *testing.T) {
	for _, tc := range []struct {
		name string
		scan DocumentScan
		ok   bool
	}{
		{"minimum bounds", DocumentScan{MaxPages: 1, MaxBytes: 1}, true},
		{"typical scan", DocumentScan{MaxPages: 4, MaxBytes: 4 << 20}, true},
		{"maximum bounds", DocumentScan{MaxPages: MaxScanPages, MaxBytes: MaxScanBytes}, true},
		{"zero pages", DocumentScan{MaxPages: 0, MaxBytes: 1}, false},
		{"negative pages", DocumentScan{MaxPages: -1, MaxBytes: 1}, false},
		{"too many pages", DocumentScan{MaxPages: MaxScanPages + 1, MaxBytes: 1}, false},
		{"zero bytes", DocumentScan{MaxPages: 1, MaxBytes: 0}, false},
		{"negative bytes", DocumentScan{MaxPages: 1, MaxBytes: -1}, false},
		{"too many bytes", DocumentScan{MaxPages: 1, MaxBytes: MaxScanBytes + 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.scan.Validate(); (err == nil) != tc.ok {
				t.Errorf("%+v: Validate() = %v, want ok=%t", tc.scan, err, tc.ok)
			}
		})
	}
}

func TestDocumentScanAccept(t *testing.T) {
	scan := DocumentScan{MaxPages: 2, MaxBytes: 1024}
	for _, tc := range []struct {
		name, mediaType string
		ok              bool
	}{
		{"scan.pdf", "application/pdf", true},
		{"SCAN.PDF", "application/pdf", false},
		{"other.pdf", "application/pdf", false},
		{"../scan.pdf", "application/pdf", false},
		{"dir/scan.pdf", "application/pdf", false},
		{"", "application/pdf", false},
		{"scan.pdf", "application/pdf; charset=utf-8", false},
		{"scan.pdf", "image/jpeg", false},
		{"scan.pdf", "application/octet-stream", false},
		{"scan.pdf", "", false},
	} {
		if err := scan.Accept(tc.name, tc.mediaType); (err == nil) != tc.ok {
			t.Errorf("Accept(%q, %q) = %v, want ok=%t", tc.name, tc.mediaType, err, tc.ok)
		}
	}
}

func TestStoreOpaqueHandlesAndPrivateCollections(t *testing.T) {
	ctx, directory := context.Background(), t.TempDir()
	store, err := NewStore(directory)
	mustErr(t, err)
	document := Document{Name: "idea.md", MediaType: "text/markdown", Data: []byte("An idea")}
	item, err := store.Put(ctx, "note-one", document)
	mustErr(t, err)
	mustErrIf(t, item.Name != document.Name || item.Size != 7 || len(item.Handle) != 32 || strings.Contains(item.Handle, "/"), "invalid metadata: %+v", item)
	info, err := os.Stat(filepath.Join(directory, item.Handle+".json"))
	mustErrIf(t, err != nil || privatefile.Check(filepath.Join(directory, item.Handle+".json")) != nil, "private file permissions: %v %v", info, err)
	store, err = NewStore(directory)
	mustErr(t, err)
	restored, err := store.Read(ctx, "note-one", item.Handle)
	mustErrIf(t, err != nil || string(restored.Data) != "An idea", "read after reopen: %+v %v", restored, err)
	for _, handle := range []string{item.Handle, "../outside", strings.ToUpper(item.Handle)} {
		if _, err := store.Read(ctx, "other-note", handle); !errors.Is(err, ErrNotFound) {
			t.Fatalf("foreign/path handle accepted: %q %v", handle, err)
		}
	}
	if err := store.Delete(ctx, "other-note", item.Handle); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign delete: %v", err)
	}
	if items, err := store.List(ctx, "other-note"); err != nil || len(items) != 0 {
		t.Fatalf("foreign list: %+v %v", items, err)
	}
	mustErr(t, store.Delete(ctx, "note-one", item.Handle))
	if _, err := store.Read(ctx, "note-one", item.Handle); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted file remained: %v", err)
	}
}

func TestStoreRejectsUnsafeContentAndQuota(t *testing.T) {
	store, err := NewStore(t.TempDir())
	mustErr(t, err)
	ctx := context.Background()
	for _, document := range []Document{
		{Name: "../secret", MediaType: "text/plain"}, {Name: "folder\\secret", MediaType: "text/plain"},
		{Name: "bad\nname", MediaType: "text/plain"}, {Name: "ok.txt", MediaType: "invalid"},
		{Name: "big.txt", MediaType: "text/plain", Data: make([]byte, MaxBytes+1)},
	} {
		if _, err := store.Put(ctx, "note", document); err == nil {
			t.Fatalf("unsafe document accepted: %s", document.Name)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.Put(ctx, "note", Document{Name: "no.txt", MediaType: "text/plain"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled write: %v", err)
	}
	ctx = context.Background()
	document := Document{Name: "full.bin", MediaType: "application/octet-stream", Data: make([]byte, MaxBytes)}
	for index := 0; index < MaxStoredBytes/MaxBytes; index++ {
		if _, err := store.Put(ctx, "note", document); err != nil {
			t.Fatalf("fill %d: %v", index, err)
		}
	}
	if _, err := store.Put(ctx, "note", Document{Name: "extra.txt", MediaType: "text/plain", Data: []byte("x")}); err == nil {
		t.Fatal("aggregate quota was not enforced")
	}
}

func TestPickerPolicyRevalidatesRendererInput(t *testing.T) {
	encoded, err := json.Marshal(Document{Name: "empty.txt", MediaType: "text/plain"})
	mustErrIf(t, err != nil || !strings.Contains(string(encoded), `"data":""`), "empty file bytes must not be null: %s %v", encoded, err)
	pick := Pick{Title: "Import", Extensions: []string{".md"}, MaxBytes: 10}
	mustErr(t, pick.Validate())
	mustErr(t, pick.Accept(Document{Name: "OK.MD", MediaType: "text/markdown", Data: []byte("ok")}))
	for _, document := range []Document{{Name: "no.bin", MediaType: "text/plain"}, {Name: "big.md", MediaType: "text/plain", Data: make([]byte, 11)}} {
		if err := pick.Accept(document); err == nil {
			t.Fatal("picker filter accepted invalid input")
		}
	}
}

func TestStreamPickValidate(t *testing.T) {
	for _, test := range []struct {
		pick StreamPick
		ok   bool
	}{
		{StreamPick{Title: "Import", MaxBytes: 1}, true},
		{StreamPick{Title: "Import", Extensions: []string{".bin"}, MaxBytes: 64 << 30}, true},
		{StreamPick{Title: "Import"}, false},
		{StreamPick{Title: "Import", MaxBytes: -1}, false},
		{StreamPick{MaxBytes: 1}, false},
		{StreamPick{Title: "Import", Extensions: []string{"bin"}, MaxBytes: 1}, false},
	} {
		if err := test.pick.Validate(); (err == nil) != test.ok {
			t.Errorf("%+v: %v", test.pick, err)
		}
	}
}

func TestStreamPickAcceptsOnlyPlainMetadata(t *testing.T) {
	pick := StreamPick{Title: "Import", Extensions: []string{".txt"}, MaxBytes: 1}
	for _, test := range []struct {
		name, mediaType string
		ok              bool
	}{
		{"notes.TXT", "text/plain", true},
		{"notes.txt", "text/plain; charset=utf-8", true},
		{"notes.bin", "text/plain", false},
		{"../notes.txt", "text/plain", false},
		{"dir/notes.txt", "text/plain", false},
		{"notes\n.txt", "text/plain", false},
		{"..", "text/plain", false},
		{strings.Repeat("a", 201) + ".txt", "text/plain", false},
		{"notes.txt", "plain", false},
		{"notes.txt", "", false},
	} {
		if err := pick.Accept(test.name, test.mediaType); (err == nil) != test.ok {
			t.Errorf("Accept(%q, %q): %v", test.name, test.mediaType, err)
		}
	}
	if err := (StreamPick{Title: "Import", MaxBytes: 1}).Accept("any.bin", "application/octet-stream"); err != nil {
		t.Errorf("no extension filter: %v", err)
	}
}

func TestStreamExportValidate(t *testing.T) {
	open := func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("")), nil }
	for _, test := range []struct {
		export StreamExport
		ok     bool
	}{
		{StreamExport{Name: "out.bin", MediaType: "application/octet-stream", Open: open}, true},
		{StreamExport{Name: "out.bin", MediaType: "application/octet-stream"}, false},
		{StreamExport{Name: "../out.bin", MediaType: "application/octet-stream", Open: open}, false},
		{StreamExport{Name: "out.bin", MediaType: "bad", Open: open}, false},
	} {
		if err := test.export.Validate(); (err == nil) != test.ok {
			t.Errorf("%s %q: %v", test.export.Name, test.export.MediaType, err)
		}
	}
}

func TestNewHandleWrapsAFileWithoutCopyingIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "received.bin")
	if err := os.WriteFile(path, []byte("twelve bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	open := func() *os.File {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	handle, err := NewHandle(open(), "received.bin", "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	if info := handle.Info(); info.Name != "received.bin" || info.Size != 12 {
		t.Fatalf("info %+v", info)
	}
	for range 2 {
		reader, err := handle.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(reader)
		reader.Close()
		if string(data) != "twelve bytes" {
			t.Fatalf("read %q", data)
		}
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Open(); !errors.Is(err, ErrRevoked) {
		t.Fatalf("a closed handle opened: %v", err)
	}
	// A refused file is closed, so the caller can remove it on every system.
	for _, bad := range []struct{ name, kind string }{{"../up.bin", "text/plain"}, {"a.bin", "nonsense"}} {
		file := open()
		if _, err := NewHandle(file, bad.name, bad.kind); err == nil {
			t.Errorf("NewHandle(%q, %q) gave no error", bad.name, bad.kind)
		}
		if _, err := file.Stat(); err == nil {
			t.Errorf("NewHandle(%q, %q) left the file open", bad.name, bad.kind)
		}
	}
	if _, err := NewHandle(nil, "a.bin", "text/plain"); err == nil {
		t.Error("NewHandle(nil) gave no error")
	}
	directory, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewHandle(directory, "a.bin", "text/plain"); err == nil {
		t.Error("a folder became a handle")
	}
}
