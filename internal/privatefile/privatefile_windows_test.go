package privatefile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsACLRejectsOtherUsersAndInheritsToChildren(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Harden(dir, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "draft.json")
	if err := os.WriteFile(path, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Check(path); err != nil {
		t.Fatalf("private parent did not protect its child: %v", err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	if err := Check(path); err == nil {
		t.Fatal("Everyone access was accepted")
	}
	if err := Harden(path, false); err != nil {
		t.Fatal(err)
	}
	if err := Check(path); err != nil {
		t.Fatal(err)
	}
	newFile := filepath.Join(dir, "replacement")
	if err := os.WriteFile(newFile, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := replace(t.Context(), newFile, path); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "new" {
		t.Fatalf("replacement: %q %v", content, err)
	}
}

func TestReplaceWithOpenReader(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "new"), filepath.Join(dir, "old")
	if err := os.WriteFile(from, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := replace(t.Context(), from, to); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("persistent reader: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err := replace(ctx, from, to); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled replacement: %v", err)
	}
	if data, err := os.ReadFile(to); err != nil || string(data) != "old" {
		t.Fatalf("original file: %q, %v", data, err)
	}
	time.AfterFunc(10*time.Millisecond, func() { reader.Close() })
	if err := replace(t.Context(), from, to); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(to); err != nil || string(data) != "new" {
		t.Fatalf("replacement: %q, %v", data, err)
	}
}
