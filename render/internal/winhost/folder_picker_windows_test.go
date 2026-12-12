//go:build windows

package winhost

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

func TestFolderImportSourceDisallowsConcurrentWrites(t *testing.T) {
	pick := files.FolderPick{Title: "Import", MaxFiles: 2, MaxBytes: 3, MaxTotalBytes: 6}
	t.Run("overwrite after open", func(t *testing.T) {
		root, scratch := t.TempDir(), t.TempDir()
		const name = "source.txt"
		writeFolderFixture(t, root, map[string][]byte{name: []byte("old")})

		id := t.Name()
		var writeErr error
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
			// BeginImport validates the name after the source has been opened and checked.
			writer, err := os.OpenFile(filepath.Join(root, name), os.O_WRONLY, 0)
			writeErr = err
			if err == nil {
				defer writer.Close()
				if _, err := writer.WriteString("new"); err != nil {
					t.Fatal(err)
				}
			}
			return pick.Accept(name, mediaType)
		})
		defer filebridge.Release(id)

		if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectCompleted {
			t.Fatalf("folder import status = %q, want completed", status)
		}
		if !errors.Is(writeErr, windows.ERROR_SHARING_VIOLATION) {
			t.Errorf("same-size overwrite error = %v, want sharing violation", writeErr)
		}
		_, data := readHandles(t, transfer.BorrowMultiImport())
		if got := string(data[name]); got != "old" {
			t.Errorf("imported bytes = %q, want old", got)
		}
	})

	t.Run("existing writer rolls back earlier snapshot", func(t *testing.T) {
		root, scratch := t.TempDir(), t.TempDir()
		writeFolderFixture(t, root, map[string][]byte{"a.txt": []byte("one"), "b.txt": []byte("two")})
		writer, err := os.OpenFile(filepath.Join(root, "b.txt"), os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer writer.Close()

		id := t.Name()
		firstAccepted := false
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
			if name == "a.txt" {
				firstAccepted = true
			}
			return pick.Accept(name, mediaType)
		})
		defer filebridge.Release(id)

		if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectFailed || !firstAccepted {
			t.Errorf("folder import status = %q, first file accepted = %t, want failure after first file", status, firstAccepted)
		}
		if transfer.BorrowMultiImport() != nil || transfer.SettleMultiImport(id) {
			t.Error("folder import with an existing writer published handles")
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Errorf("scratch files survived rollback: %v, %v", entries, err)
		}
	})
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
