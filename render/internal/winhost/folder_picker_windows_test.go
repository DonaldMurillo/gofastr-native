//go:build windows

package winhost

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

func TestFolderImportSourceDisallowsConcurrentWrites(t *testing.T) {
	root := t.TempDir()
	const name = "source.txt"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	dir, err := openFolderRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()

	source, err := dir.openSource(name)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := os.WriteFile(path, []byte("new"), 0600); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("same-size overwrite while the source is open: %v", err)
	}
	if data, err := io.ReadAll(source); err != nil || string(data) != "old" {
		t.Fatalf("source contents changed during the copy: %q, %v", data, err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}

	writer, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if opened, err := dir.openSource(name); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		if opened != nil {
			opened.Close()
		}
		t.Fatalf("open source with an existing writer: %v", err)
	}
}

func TestFolderChooserAvailabilityAndValidation(t *testing.T) {
	if !FolderChooserAvailable() {
		t.Fatal("ole32 CoCreateInstance is unexpectedly unavailable on Windows")
	}
	wantOptions := uint32(0x20 | 0x40 | 0x800 | 0x8)
	if folderDialogOptions != wantOptions {
		t.Fatalf("folderDialogOptions = %#x, want %#x", folderDialogOptions, wantOptions)
	}
	valid := &files.FolderPick{Title: "Choose folder", MaxFiles: 4, MaxBytes: 1024, MaxTotalBytes: 4096}
	for _, tc := range []struct {
		name    string
		owner   uintptr
		request nativeui.FileRequest
	}{
		{"zero owner", 0, nativeui.FileRequest{FolderPick: valid}},
		{"missing folderPick", 1, nativeui.FileRequest{}},
		{"invalid folderPick", 1, nativeui.FileRequest{FolderPick: &files.FolderPick{Title: ""}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, status := ChooseFolder(tc.owner, tc.request)
			if path != "" || status != nativeui.EffectFailed {
				t.Fatalf("ChooseFolder(%#x) = (%q, %q), want (\"\", failed)", tc.owner, path, status)
			}
		})
	}
}
