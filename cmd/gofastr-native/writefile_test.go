package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

// backdate sets path's modification time an hour back, so a rewrite in the
// same clock tick still shows as a change.
func backdate(t *testing.T, path string) time.Time {
	t.Helper()
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	return old
}

func modTime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}

func TestWriteFileIfChangedKeepsUnchangedFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "App.swift")
	changed, err := writeFileIfChanged(path, []byte("struct App {}\n"), 0o600)
	if err != nil || !changed {
		t.Fatalf("first write: changed=%v err=%v", changed, err)
	}
	old := backdate(t, path)

	changed, err = writeFileIfChanged(path, []byte("struct App {}\n"), 0o600)
	if err != nil || changed {
		t.Fatalf("identical write: changed=%v err=%v", changed, err)
	}
	if got := modTime(t, path); !got.Equal(old) {
		t.Fatalf("identical content changed the modification time: %v, want %v", got, old)
	}

	changed, err = writeFileIfChanged(path, []byte("struct App { var x = 1 }\n"), 0o600)
	if err != nil || !changed {
		t.Fatalf("changed write: changed=%v err=%v", changed, err)
	}
	if got := modTime(t, path); !got.After(old) {
		t.Fatalf("new content kept the old modification time %v", got)
	}
	if content, _ := os.ReadFile(path); string(content) != "struct App { var x = 1 }\n" {
		t.Fatalf("content = %q", content)
	}

	// Same length, different bytes: must still be rewritten.
	changed, err = writeFileIfChanged(path, []byte("struct App { var y = 1 }\n"), 0o600)
	if err != nil || !changed {
		t.Fatalf("same-size write: changed=%v err=%v", changed, err)
	}
}

func TestWriteOwnerOnlyNarrowsModeWithoutRewriting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permission bits")
	}
	path := filepath.Join(t.TempDir(), "Info.plist")
	if err := os.WriteFile(path, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	old := backdate(t, path)
	if err := writeOwnerOnly(path, []byte("<plist/>")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
	if !info.ModTime().Equal(old) {
		t.Fatalf("narrowing the mode rewrote the file: %v, want %v", info.ModTime(), old)
	}
}

func TestPruneGeneratedRemovesOnlyStaleFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string) string {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(rel), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	kept := []string{write("renderer/A.swift"), write("renderer/fcm/Push.java")}
	keptTime := backdate(t, kept[0])
	stale := []string{write("renderer/Removed.swift"), write("renderer/old/Gone.java"), write("extension-1/Adapter.java")}
	outside := write("Info.plist")

	removed, err := pruneGenerated([]string{filepath.Join(dir, "renderer"), filepath.Join(dir, "extension-1"), filepath.Join(dir, "missing")}, kept)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(stale)
	slices.Sort(want)
	if !slices.Equal(removed, want) {
		t.Fatalf("removed %v, want %v", removed, want)
	}
	for _, path := range append(kept, outside) {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s was removed: %v", path, err)
		}
	}
	if got := modTime(t, kept[0]); !got.Equal(keptTime) {
		t.Fatal("pruning touched a kept file")
	}
	for _, dir := range []string{filepath.Join(dir, "renderer", "old"), filepath.Join(dir, "extension-1")} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("empty directory %s was left: %v", dir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "renderer", "fcm")); err != nil {
		t.Fatal("a directory holding a kept file was removed")
	}
}

func TestPruneGeneratedSourcesLeavesDryRunsAlone(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "renderer", "Stale.swift")
	if err := os.MkdirAll(filepath.Dir(stale), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := pruneGeneratedSources(&runner{ctx: context.Background(), out: &out, dryRun: true}, []string{filepath.Join(dir, "renderer")}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err != nil || out.Len() != 0 {
		t.Fatalf("dry run touched the directory: %v %q", err, out.String())
	}
	if err := pruneGeneratedSources(&runner{ctx: context.Background(), out: &out}, []string{filepath.Join(dir, "renderer")}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) || !bytes.Contains(out.Bytes(), []byte("Stale.swift")) {
		t.Fatalf("stale file kept or not reported: %v %q", err, out.String())
	}
}

// A second iOS host preparation with the same inputs leaves every copied
// renderer source with its original timestamp.
func TestPrepareIOSHostTwiceKeepsTimestamps(t *testing.T) {
	directory := t.TempDir()
	r := &runner{ctx: context.Background(), out: io.Discard}
	a := nativeApp(t)
	sources, err := prepareIOSHost(r, a, directory)
	if err != nil {
		t.Fatal(err)
	}
	times := map[string]time.Time{}
	for _, source := range sources {
		times[source] = backdate(t, source)
	}
	again, err := prepareIOSHost(r, a, directory)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(again, sources) {
		t.Fatalf("source list changed:\n%v\n%v", sources, again)
	}
	for source, old := range times {
		if got := modTime(t, source); !got.Equal(old) {
			t.Errorf("%s was rewritten", filepath.Base(source))
		}
	}
}
