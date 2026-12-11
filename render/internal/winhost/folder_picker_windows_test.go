//go:build windows

package winhost

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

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
