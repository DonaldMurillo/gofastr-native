package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsBuildDryRun(t *testing.T) {
	out := t.TempDir()
	for _, sub := range []string{"build", "run"} {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{sub, "--pkg", "../../examples/notes/notesnative", "--out", out, "--dry-run",
			"--platform", "windows", "--renderer", "native", "--name", "Notes"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("%s: exit %d: %s", sub, code, stderr.String())
		}
		plan := stdout.String()
		for _, want := range []string{
			"generate the Windows host",
			"GOOS=windows",
			"go build -overlay",
			"-ldflags=-H=windowsgui",
			"Notesnative.exe",
			"examples/notes/notesnative/" + windowsMainDir,
			"(dry run: nothing was executed)",
		} {
			if !strings.Contains(plan, want) {
				t.Errorf("%s plan lacks %q:\n%s", sub, want, plan)
			}
		}
		if started := strings.Contains(plan, "start Notesnative.exe"); started != (sub == "run") {
			t.Errorf("%s: start step present %v", sub, started)
		}
		if entries, _ := os.ReadDir(out); len(entries) != 0 {
			t.Errorf("%s --dry-run wrote %d entries", sub, len(entries))
		}
	}
}

func TestWindowsRunRefusesScreenshot(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"run", "--pkg", "../../examples/notes/notesnative", "--out", t.TempDir(), "--dry-run",
		"--platform", "windows", "--renderer", "native", "--screenshot", filepath.Join(t.TempDir(), "shot.png")}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "--screenshot is not supported for --platform windows") {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
}

func TestWindowsHostSource(t *testing.T) {
	a := app{PkgPath: "example.com/notes/notesapp", Name: `Notes "Desk"`, ID: "com.example.notes", Exe: "Notesapp"}
	work := t.TempDir()
	pkgDir := filepath.Join(t.TempDir(), "notesapp")
	if err := writeWindowsHost(a, pkgDir, work); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(work, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", source, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("generated main does not parse: %v\n%s", err, source)
	}
	imports := map[string]bool{}
	for _, spec := range file.Imports {
		imports[strings.Trim(spec.Path.Value, `"`)] = true
	}
	for _, want := range []string{a.PkgPath, "github.com/DonaldMurillo/gofastr-native/render/windows", "github.com/DonaldMurillo/gofastr-native/render/windows/manifest"} {
		if !imports[want] {
			t.Errorf("generated main does not import %s", want)
		}
	}
	if !bytes.Contains(source, []byte(`Name:    "Notes \"Desk\""`)) {
		t.Errorf("app name is not a quoted Go string:\n%s", source)
	}
	// Every screen opens through the runtime's command protocol.
	if !bytes.Contains(source, []byte("Command: app.Command")) || bytes.Contains(source, []byte("Render")) {
		t.Errorf("the generated main should pass Command, not Render:\n%s", source)
	}
	if bytes.Contains(source, []byte("NotificationAreaIcon")) {
		t.Errorf("default Windows host opts into a notification-area icon:\n%s", source)
	}
	var overlay struct{ Replace map[string]string }
	encoded, err := os.ReadFile(filepath.Join(work, "overlay.json"))
	if err != nil || json.Unmarshal(encoded, &overlay) != nil {
		t.Fatalf("overlay: %v %s", err, encoded)
	}
	if got := overlay.Replace[filepath.Join(pkgDir, windowsMainDir, "main.go")]; got != filepath.Join(work, "main.go") || len(overlay.Replace) != 1 {
		t.Errorf("overlay %v", overlay.Replace)
	}
}

func TestWindowsNotificationAreaIconFlag(t *testing.T) {
	for _, tc := range []struct {
		sub, platform, renderer string
		want                    int
	}{
		{"build", "windows", "native", 0},
		{"run", "windows", "native", 0},
		{"build", "windows", "webview", 2},
		{"build", "windows", "gpu", 0},
		{"run", "windows", "gpu", 0},
		{"build", "linux", "native", 2},
		{"build", "linux", "gpu", 2},
		{"build", "macos", "gpu", 2},
		{"build", "android-emu", "native", 2},
		{"doctor", "windows", "native", 2},
	} {
		t.Run(tc.sub+"/"+tc.platform+"/"+tc.renderer, func(t *testing.T) {
			code, _, stderr := runCLI(t, tc.sub, "--platform", tc.platform, "--renderer", tc.renderer,
				"--pkg", "../../examples/notes/notesnative", "--notification-area-icon", "--dry-run")
			if code != tc.want || (code != 0 && !strings.Contains(stderr, "--notification-area-icon requires")) {
				t.Fatalf("exit %d, want %d: %s", code, tc.want, stderr)
			}
		})
	}
	for _, enabled := range []bool{false, true} {
		fs := flag.NewFlagSet("build", flag.ContinueOnError)
		f := registerBuildFlags(fs)
		args := []string{"--platform", "windows", "--renderer", "native", "--pkg", "../../examples/notes/notesnative"}
		if enabled {
			args = append(args, "--notification-area-icon")
		}
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		a, code := f.resolveApp(&runner{ctx: t.Context(), out: io.Discard}, &stderr)
		if code != 0 {
			t.Fatalf("resolveApp: %d %s", code, &stderr)
		}
		source, err := windowsMainSource(a)
		if err != nil || bytes.Contains(source, []byte("NotificationAreaIcon: true,")) != enabled {
			t.Fatalf("generated host notification-area icon must be %t: %v\n%s", enabled, err, source)
		}
		for _, platform := range []string{"windows", "linux", "macos"} {
			want := enabled && platform == "windows"
			source, err := gpuMainSource(a, platform)
			if err != nil || bytes.Contains(source, []byte("NotificationAreaIcon: true,")) != want {
				t.Fatalf("generated %s GPU host notification-area icon must be %t: %v\n%s", platform, want, err, source)
			}
		}
	}
}

func TestWindowsWebViewBuildDryRun(t *testing.T) {
	out := t.TempDir()
	for _, sub := range []string{"build", "run"} {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{sub, "--pkg", "../../examples/notes/notesmobile", "--out", out, "--dry-run",
			"--platform", "windows", "--renderer", "webview"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("%s: exit %d: %s", sub, code, stderr.String())
		}
		plan := stdout.String()
		for _, want := range []string{
			"generate the WebView2 host",
			"GOOS=windows",
			"CGO_ENABLED=0",
			"go build -overlay",
			"-ldflags=-H=windowsgui",
			"Notesmobile.exe",
			"examples/notes/notesmobile/" + windowsMainDir,
			"(dry run: nothing was executed)",
		} {
			if !strings.Contains(plan, want) {
				t.Errorf("%s plan lacks %q:\n%s", sub, want, plan)
			}
		}
		if strings.Contains(plan, "gomobile") {
			t.Errorf("%s: the Windows web build binds with gomobile:\n%s", sub, plan)
		}
		if started := strings.Contains(plan, "start Notesmobile.exe"); started != (sub == "run") {
			t.Errorf("%s: start step present %v", sub, started)
		}
		if entries, _ := os.ReadDir(out); len(entries) != 0 {
			t.Errorf("%s --dry-run wrote %d entries", sub, len(entries))
		}
	}
}

func TestWindowsWebViewHostSource(t *testing.T) {
	a := app{PkgPath: "example.com/notes/notesmobile", Name: `Notes "Desk"`, ID: "com.example.notes", Exe: "Notesmobile", Renderer: "webview", Debuggable: true}
	work := t.TempDir()
	pkgDir := filepath.Join(t.TempDir(), "notesmobile")
	if err := writeWindowsHost(a, pkgDir, work); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(work, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", source, parser.AllErrors)
	if err != nil {
		t.Fatalf("generated main does not parse: %v\n%s", err, source)
	}
	imports := map[string]bool{}
	for _, spec := range file.Imports {
		imports[strings.Trim(spec.Path.Value, `"`)] = true
	}
	for _, want := range []string{a.PkgPath, "github.com/DonaldMurillo/gofastr-native/render/webview2", "github.com/DonaldMurillo/gofastr-native/render/windows/manifest"} {
		if !imports[want] {
			t.Errorf("generated main does not import %s", want)
		}
	}
	text := string(source)
	for _, want := range []string{"webview2.Main(", `"Notes \"Desk\""`, `"com.example.notes"`, "DevTools: true", "app.Handle(", "app.Open(", "Bridge: app.Bridge"} {
		if !strings.Contains(text, want) {
			t.Errorf("generated main lacks %q:\n%s", want, text)
		}
	}

	// A build that is not for development has no developer tools.
	a.Debuggable = false
	release, err := windowsWebMainSource(a)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(release, []byte("DevTools: false")) || bytes.Contains(release, []byte("DevTools: true")) {
		t.Errorf("a non-development build turns DevTools on:\n%s", release)
	}
}
