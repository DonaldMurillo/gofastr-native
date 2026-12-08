package main

import (
	"bytes"
	"context"
	"flag"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopPlatformFlags(t *testing.T) {
	pkg := "../../examples/notes/notesnative"
	cases := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--platform", "macos", "--renderer", "native"}, 1, "--platform macos: not built yet"},
		{[]string{"--platform", "windows", "--renderer", "native"}, 1, "--platform windows: not built yet"},
		{[]string{"--platform", "linux", "--renderer", "native"}, 1, "--platform linux: not built yet"},
		{[]string{"--platform", "macos"}, 2, "supports only --renderer native"},
		{[]string{"--platform", "windows", "--renderer", "native", "--url-scheme", "notes"}, 2, "--url-scheme applies only to phone platforms"},
		{[]string{"--platform", "linux", "--renderer", "native", "--device", "x"}, 2, "--device applies only to phone platforms"},
		{[]string{"--platform", "macos", "--renderer", "native", "--profile", "release"}, 2, "release builds for --platform macos are not supported yet"},
		{[]string{"--platform", "beos", "--renderer", "native"}, 2, "macos, windows, or linux"},
	}
	for _, c := range cases {
		var stdout, stderr bytes.Buffer
		args := append([]string{"build", "--pkg", pkg, "--out", t.TempDir(), "--dry-run"}, c.args...)
		code := run(context.Background(), args, &stdout, &stderr)
		if code != c.code || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%v: exit %d, stderr %q; want %d and %q", c.args, code, stderr.String(), c.code, c.want)
		}
	}
}

func TestDesktopDefaultOutputDirectory(t *testing.T) {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	rel := addReleaseFlags(fs)
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	a := app{ID: "dev.example.notes", Name: "Notes"}
	_, dir, err := rel.resolve(releaseContext{sub: "build", platform: "windows"}, &a)
	if err != nil || !strings.HasSuffix(filepath.ToSlash(dir), "dist/desktop/windows") {
		t.Fatalf("dir %q, err %v", dir, err)
	}
}
