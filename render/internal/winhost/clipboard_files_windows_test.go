package winhost

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestClipboardFileRoundTrip(t *testing.T) {
	temp := t.TempDir()
	documents := []files.Document{
		{Name: "Résumé 🗂.txt", MediaType: "text/plain", Data: []byte("first")},
		{Name: "Résumé 🗂.txt", MediaType: "text/plain", Data: []byte("second")},
	}
	var block uintptr
	clipboard := binaryClipboard{
		checkOwner: func(uintptr) error { return nil },
		open:       func(uintptr) bool { return true },
		close:      func() {},
		empty:      func() bool { return true },
		set:        func(value uintptr) bool { block = value; return true },
		available:  func() bool { return block != 0 },
		get:        func() uintptr { return block },
	}
	write := clipboard.writeFiles(1, temp, documents)
	if write.Status != nativeui.EffectCompleted || write.Clipboard != nil || block == 0 {
		t.Fatalf("write failed: %+v", write)
	}
	defer globalFree.Call(block)
	// Ask the shell to parse the native block independently of our decoder.
	if count, _, _ := dragQueryFile.Call(block, 0xffffffff, 0, 0); int(count) != len(documents) {
		t.Fatalf("DragQueryFileW found %d files", count)
	}
	read := clipboard.readFiles(1)
	if read.Status != nativeui.EffectCompleted || read.Clipboard == nil || len(read.Clipboard.Files) != len(documents) {
		t.Fatalf("read failed: %+v", read)
	}
	for i, doc := range read.Clipboard.Files {
		if doc.Name != documents[i].Name || doc.MediaType == "" || !bytes.Equal(doc.Data, documents[i].Data) {
			t.Fatalf("document %d changed in transit", i)
		}
	}
}

func TestClipboardFileListValidation(t *testing.T) {
	path := "C:\\folder\\file.txt"
	valid := encodeDropFiles([]string{path})
	if paths, err := decodeDropFiles(append(bytes.Clone(valid), 3, 7)); err != nil || !slices.Equal(paths, []string{path}) {
		t.Fatal("allocation padding affected the file list")
	}
	many := bytes.Clone(valid[:dropFilesHeader])
	for range sharing.MaxFiles + 1 {
		many = append(many, valid[dropFilesHeader:len(valid)-2]...)
	}
	many = append(many, 0, 0)
	invalidUTF16 := bytes.Clone(valid)
	binary.LittleEndian.PutUint16(invalidUTF16[len(valid)-6:], 0xd800)
	for _, data := range [][]byte{nil, valid[:19], valid[:len(valid)-2], many, invalidUTF16, make([]byte, 32)} {
		if paths, err := decodeDropFiles(data); err == nil || paths != nil {
			t.Fatal("accepted a malformed or oversized file list")
		}
	}
	for _, offset := range []uint32{0, 18, 21, 0xffffffff} {
		data := bytes.Clone(valid)
		binary.LittleEndian.PutUint32(data, offset)
		if _, err := decodeDropFiles(data); err == nil {
			t.Fatalf("accepted invalid DROPFILES offset %d", offset)
		}
	}
	for _, path := range []string{"", "relative.txt", "C:relative", "C:\\", "\\\\host\\share\\name", "\\\\?\\C:\\name",
		"C:\\..\\name", "C:\\dir\\.\\name", "C:\\a\\b:stream", "C:\\con.txt", "C:\\trailing.", "C:\\a/b", "C:\\bad\x00name"} {
		if validDropPath(path) {
			t.Errorf("accepted unsafe path %q", path)
		}
	}
}

func TestClipboardFileReadRefusal(t *testing.T) {
	temp := t.TempDir()
	makeFile := func(name string, size int) string {
		path := filepath.Join(temp, name)
		if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	one := makeFile("private.txt", 1)
	for _, test := range []struct {
		name      string
		paths     []string
		loseOwner int
		want      nativeui.EffectStatus
	}{
		{"no format", nil, 0, nativeui.EffectUnsupported},
		{"background", nil, 1, nativeui.EffectDenied},
		{"lost before opening", []string{one}, 2, nativeui.EffectDenied},
		{"lost before delivery", []string{one}, 3, nativeui.EffectDenied},
		{"missing", []string{one, filepath.Join(temp, "missing.txt")}, 0, nativeui.EffectFailed},
		{"empty", []string{makeFile("empty.txt", 0)}, 0, nativeui.EffectFailed},
		{"oversize", []string{makeFile("big.txt", sharing.MaxBytes+1)}, 0, nativeui.EffectFailed},
		{"combined", []string{one, makeFile("full.txt", sharing.MaxBytes)}, 0, nativeui.EffectFailed},
		{"directory", []string{temp}, 0, nativeui.EffectFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			checks := 0
			clipboard := binaryClipboard{
				checkOwner: func(uintptr) error {
					checks++
					if checks == test.loseOwner {
						return errClipboardBackground
					}
					return nil
				},
				open: func(uintptr) bool {
					if test.loseOwner == 1 {
						t.Fatal("opened clipboard in background")
					}
					return true
				},
				close:     func() {},
				available: func() bool { return test.paths != nil },
				get: func() uintptr {
					block := allocClipboardBytes(encodeDropFiles(test.paths))
					t.Cleanup(func() { globalFree.Call(block) })
					return block
				},
			}
			got := clipboard.readFiles(1)
			if got.Status != test.want || got.Clipboard != nil || strings.Contains(got.Message, temp) || strings.Contains(got.Message, ".txt") {
				t.Fatalf("unexpected refusal: %+v", got)
			}
		})
	}
	denied := clipboardFileFailure(&os.PathError{Path: one, Err: os.ErrPermission}, errClipboardFilesRead)
	if denied.Status != nativeui.EffectDenied || denied.Clipboard != nil || strings.Contains(denied.Message, one) {
		t.Fatalf("permission failure: %+v", denied)
	}
}

func TestClipboardFilesRejectReparsePoints(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	source := filepath.Join(outside, "private.txt")
	if err := os.WriteFile(source, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{source, outside} {
		link := filepath.Join(root, filepath.Base(target))
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("OS symlinks unavailable: %v", err)
		}
		if target == outside {
			link = filepath.Join(link, "private.txt")
		}
		if doc, err := readDropFile(link, sharing.MaxBytes); err == nil || doc.Data != nil {
			t.Fatal("followed a clipboard symlink")
		}
	}
}

func TestClipboardFileWriteRejectsLinkedStaging(t *testing.T) {
	for _, component := range []string{"gofastr-native-outgoing", "temp"} {
		t.Run(component, func(t *testing.T) {
			temp, target := t.TempDir(), t.TempDir()
			link := filepath.Join(temp, component)
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("OS symlinks unavailable: %v", err)
			}
			if component == "temp" {
				temp = link
			}
			expired := filepath.Join(target, "share-expired")
			if err := os.Mkdir(expired, 0700); err != nil {
				t.Fatal(err)
			}
			sentinel := filepath.Join(expired, "keep.txt")
			if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			then := time.Now().Add(-2 * shareFileLifetime)
			if err := os.Chtimes(expired, then, then); err != nil {
				t.Fatal(err)
			}
			touched := false
			clipboard := binaryClipboard{
				checkOwner: func(uintptr) error { return nil },
				open:       func(uintptr) bool { touched = true; return true },
				close:      func() {},
				empty:      func() bool { touched = true; return true },
				set:        func(block uintptr) bool { touched = true; globalFree.Call(block); return true },
			}
			doc := files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("private")}
			got := clipboard.writeFiles(1, temp, []files.Document{doc})
			if got.Status != nativeui.EffectFailed && got.Status != nativeui.EffectDenied || got.Clipboard != nil || touched {
				t.Errorf("linked staging result %+v, clipboard touched = %t", got, touched)
			}
			if entries, err := os.ReadDir(target); err != nil || len(entries) != 1 || entries[0].Name() != "share-expired" {
				t.Errorf("linked target changed: %v, %v", entries, err)
			}
			if data, err := os.ReadFile(sentinel); err != nil || string(data) != "keep" {
				t.Errorf("expired file in linked target changed: %q, %v", data, err)
			}
		})
	}
}

func TestClipboardFileWriteRefusal(t *testing.T) {
	doc := files.Document{Name: "file.txt", MediaType: "text/plain", Data: []byte("private")}
	temp := t.TempDir()
	clipboard := binaryClipboard{checkOwner: func(uintptr) error { return errClipboardBackground }}
	for _, name := range []string{"NUL.txt", "..\\name", "file:stream", "bad?", ""} {
		bad := doc
		bad.Name = name
		if got := clipboard.writeFiles(1, temp, []files.Document{bad}); got.Status != nativeui.EffectFailed {
			t.Fatalf("invalid name reached owner check: %+v", got)
		}
	}
	if got := clipboard.writeFiles(1, temp, []files.Document{doc}); got.Status != nativeui.EffectDenied {
		t.Fatalf("background write: %+v", got)
	}
	if entries, err := os.ReadDir(temp); err != nil || len(entries) != 0 {
		t.Fatal("staged a rejected or background write")
	}
	clipboard.checkOwner = func(uintptr) error { return nil }
	clipboard.open = func(uintptr) bool { return false }
	if got := clipboard.writeFiles(1, temp, []files.Document{doc}); got.Status != nativeui.EffectFailed || got.Clipboard != nil {
		t.Fatalf("busy write: %+v", got)
	}
	if entries, err := os.ReadDir(filepath.Join(temp, "gofastr-native-outgoing")); err != nil || len(entries) != 0 {
		t.Fatal("failed write retained staged files")
	}
}
