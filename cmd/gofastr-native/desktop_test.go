package main

import (
	"bytes"
	"context"
	"flag"
	"os"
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

func TestMacOSBuildPlan(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"build", "--pkg", "../../examples/notes/notesnative", "--out", t.TempDir(), "--dry-run", "--platform", "macos", "--renderer", "native"}
	if code := run(context.Background(), args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	for _, want := range []string{"bind -target=macos -macosversion=14.0", "-module-name GofastrHost", "GofastrMac.swift", "codesign --force --sign -"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("plan lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestMacOSHostTemplates(t *testing.T) {
	a, err := newApp("example.com/notes", "notes", "dev.example.notes", "Notes", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	host := filepath.Join(dir, "App.swift")
	plist := filepath.Join(dir, "Info.plist")
	if err := writeRendered("templates/macos/App.swift.tmpl", host, a); err != nil {
		t.Fatal(err)
	}
	if err := writeRendered("templates/macos/Info.plist.tmpl", plist, a); err != nil {
		t.Fatal(err)
	}
	swift, _ := os.ReadFile(host)
	for _, want := range []string{a.Prefix + "Start", a.Prefix + "Command", "shouldTerminate", "GofastrMacRenderer", "@main"} {
		if !strings.Contains(string(swift), want) {
			t.Errorf("App.swift lacks %q", want)
		}
	}
	info, _ := os.ReadFile(plist)
	for _, want := range []string{"<string>dev.example.notes</string>", "<string>14.0</string>", "<string>1.2.3</string>"} {
		if !strings.Contains(string(info), want) {
			t.Errorf("Info.plist lacks %q:\n%s", want, info)
		}
	}
}
