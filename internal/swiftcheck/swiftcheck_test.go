package swiftcheck

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPrepareAndLinkExecutable(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Swift toolchain checks require macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("xcrun unavailable")
	}
	t.Setenv(CacheDirEnv, t.TempDir())

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	spec := BaseSpec{
		SDK:        "macosx",
		Partition:  "macosx",
		ModuleName: "SwiftCheckUnit",
		Sources: []Source{
			{Name: "Helper.swift", Data: []byte("internal func swiftCheckGreeting(_ who: String) -> String { \"hi \" + who }\n")},
		},
	}

	pre, err := Prepare(ctx, t, spec)
	if err != nil {
		t.Fatal(err)
	}
	// Second Prepare with the same spec must hit the on-disk cache.
	pre2, err := Prepare(ctx, t, spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(pre2.ObjPaths) != 1 || pre2.ObjPaths[0] != pre.ObjPaths[0] {
		t.Fatalf("expected cache hit with identical object path, got %v vs %v", pre2.ObjPaths, pre.ObjPaths)
	}

	work := t.TempDir()
	mainPath := filepath.Join(work, "main.swift")
	if err := os.WriteFile(mainPath, []byte("print(swiftCheckGreeting(\"cache\"))\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(work, "check")
	if err := pre2.LinkExecutable(ctx, work, exe, false, nil, mainPath); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, exe).CombinedOutput()
	if err != nil {
		t.Fatalf("run linked executable: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "hi cache" {
		t.Fatalf("got %q, want %q", strings.TrimSpace(string(out)), "hi cache")
	}

	// Removing or truncating an object while leaving ready in place must
	// self-heal instead of returning a broken cache entry.
	if err := os.Remove(pre2.ObjPaths[0]); err != nil {
		t.Fatal(err)
	}
	pre3, err := Prepare(ctx, t, spec)
	if err != nil {
		t.Fatalf("self-heal after missing object: %v", err)
	}
	if info, err := os.Stat(pre3.ObjPaths[0]); err != nil || info.Size() == 0 {
		t.Fatalf("rebuilt object missing or empty: err=%v", err)
	}
	if err := os.WriteFile(pre3.ObjPaths[0], nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pre4, err := Prepare(ctx, t, spec)
	if err != nil {
		t.Fatalf("self-heal after truncated object: %v", err)
	}
	if info, err := os.Stat(pre4.ObjPaths[0]); err != nil || info.Size() == 0 {
		t.Fatalf("rebuilt object missing or empty after truncation: err=%v", err)
	}
}
