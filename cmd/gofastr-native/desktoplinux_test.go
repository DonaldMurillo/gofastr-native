package main

import (
	"bytes"
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxBuildDryRun(t *testing.T) {
	out := t.TempDir()
	saved := linuxHostOS
	linuxHostOS = "linux"
	defer func() { linuxHostOS = saved }()
	for _, sub := range []string{"build", "run"} {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{sub, "--pkg", "../../examples/notes/notesnative", "--out", out, "--dry-run",
			"--platform", "linux", "--renderer", "native", "--name", "Notes"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("%s: exit %d: %s", sub, code, stderr.String())
		}
		plan := stdout.String()
		for _, want := range []string{
			"generate the Linux host",
			"GOOS=linux CGO_ENABLED=0",
			"go build -overlay",
			filepath.Join(out, "Notesnative"),
			"examples/notes/notesnative/" + linuxMainDir,
			"(dry run: nothing was executed)",
		} {
			if !strings.Contains(plan, want) {
				t.Errorf("%s plan lacks %q:\n%s", sub, want, plan)
			}
		}
		if started := strings.Contains(plan, "start Notesnative"); started != (sub == "run") {
			t.Errorf("%s: start step present %v", sub, started)
		}
		if entries, _ := os.ReadDir(out); len(entries) != 0 {
			t.Errorf("%s --dry-run wrote %d entries", sub, len(entries))
		}
	}
}

func TestLinuxRunRefuses(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"run", "--pkg", "../../examples/notes/notesnative", "--out", t.TempDir(), "--dry-run",
		"--platform", "linux", "--renderer", "native", "--screenshot", filepath.Join(t.TempDir(), "shot.png")}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "--screenshot is not supported for --platform linux") {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	saved := linuxHostOS
	linuxHostOS = "darwin"
	defer func() { linuxHostOS = saved }()
	r := &runner{ctx: context.Background(), out: &bytes.Buffer{}}
	err := runLinux(r, app{Exe: "Notes"}, "/out/Notes", runOpts{})
	if err == nil || !strings.Contains(err.Error(), "run needs a Linux computer") {
		t.Fatalf("a non-Linux host was not refused: %v", err)
	}
	err = runLinux(r, app{Exe: "Notes", Renderer: "gpu"}, "/out/Notes", runOpts{})
	if err == nil || !strings.Contains(err.Error(), "X11 display (or XWayland) and OpenGL") {
		t.Fatalf("a non-Linux host was not refused for the GPU window: %v", err)
	}
}

func TestLinuxGPURunDryRun(t *testing.T) {
	saved := linuxHostOS
	linuxHostOS = "darwin"
	defer func() { linuxHostOS = saved }()
	var stdout, stderr bytes.Buffer
	out := t.TempDir()
	code := run(context.Background(), []string{"run", "--pkg", "../../examples/notes/notesnative", "--out", out, "--dry-run",
		"--platform", "linux", "--renderer", "gpu"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	plan := stdout.String()
	for _, want := range []string{"generate the GPU host", "GOOS=linux CGO_ENABLED=0", "start Notesnative"} {
		if !strings.Contains(plan, want) {
			t.Errorf("plan lacks %q:\n%s", want, plan)
		}
	}
	if strings.Contains(plan, "Linux host") || strings.Contains(plan, linuxMainDir) {
		t.Errorf("--renderer gpu used the GTK host:\n%s", plan)
	}
}

func TestLinuxHostSource(t *testing.T) {
	a := app{PkgPath: "example.com/notes/notesapp", Name: `Notes "Desk"`, ID: "com.example.notes", Exe: "Notesapp"}
	work := t.TempDir()
	pkgDir := filepath.Join(t.TempDir(), "notesapp")
	if err := writeLinuxHost(a, pkgDir, work); err != nil {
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
	for _, want := range []string{a.PkgPath, "github.com/DonaldMurillo/gofastr-native/render/linux"} {
		if !imports[want] {
			t.Errorf("generated main does not import %s", want)
		}
	}
	if !bytes.Contains(source, []byte(`Name:    "Notes \"Desk\""`)) || !bytes.Contains(source, []byte(`ID:      "com.example.notes"`)) {
		t.Errorf("app name and ID are not quoted Go strings:\n%s", source)
	}
	if !bytes.Contains(source, []byte("Command: app.Command")) || bytes.Contains(source, []byte("Render")) {
		t.Errorf("the generated main should pass Command, not Render:\n%s", source)
	}
	var overlay struct{ Replace map[string]string }
	encoded, err := os.ReadFile(filepath.Join(work, "overlay.json"))
	if err != nil || json.Unmarshal(encoded, &overlay) != nil {
		t.Fatalf("overlay: %v %s", err, encoded)
	}
	if got := overlay.Replace[filepath.Join(pkgDir, linuxMainDir, "main.go")]; got != filepath.Join(work, "main.go") || len(overlay.Replace) != 1 {
		t.Errorf("overlay %v", overlay.Replace)
	}
}

func TestLinuxWebViewBuildDryRun(t *testing.T) {
	out := t.TempDir()
	saved := linuxHostOS
	linuxHostOS = "linux"
	defer func() { linuxHostOS = saved }()
	for _, sub := range []string{"build", "run"} {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{sub, "--pkg", "../../examples/notes/notesmobile", "--out", out, "--dry-run",
			"--platform", "linux", "--renderer", "webview"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("%s: exit %d: %s", sub, code, stderr.String())
		}
		plan := stdout.String()
		for _, want := range []string{
			"generate the WebKitGTK host",
			"GOOS=linux CGO_ENABLED=0",
			"go build -overlay",
			filepath.Join(out, "Notesmobile"),
			"examples/notes/notesmobile/" + linuxMainDir,
			"(dry run: nothing was executed)",
		} {
			if !strings.Contains(plan, want) {
				t.Errorf("%s plan lacks %q:\n%s", sub, want, plan)
			}
		}
		if strings.Contains(plan, "gomobile") {
			t.Errorf("%s: the Linux web build binds with gomobile:\n%s", sub, plan)
		}
		if started := strings.Contains(plan, "start Notesmobile"); started != (sub == "run") {
			t.Errorf("%s: start step present %v", sub, started)
		}
		if entries, _ := os.ReadDir(out); len(entries) != 0 {
			t.Errorf("%s --dry-run wrote %d entries", sub, len(entries))
		}
	}

	linuxHostOS = "darwin"
	r := &runner{ctx: context.Background(), out: &bytes.Buffer{}}
	err := runLinux(r, app{Exe: "Notesmobile", Renderer: "webview"}, "/out/Notesmobile", runOpts{})
	if err == nil || !strings.Contains(err.Error(), "run needs a Linux computer with WebKitGTK 6.0") {
		t.Fatalf("a non-Linux host was not refused: %v", err)
	}
}

func TestLinuxWebViewHostSource(t *testing.T) {
	a := app{PkgPath: "example.com/notes/notesmobile", Name: `Notes "Desk"`, ID: "com.example.notes", Exe: "Notesmobile", Renderer: "webview", Debuggable: true}
	work := t.TempDir()
	pkgDir := filepath.Join(t.TempDir(), "notesmobile")
	if err := writeLinuxHost(a, pkgDir, work); err != nil {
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
	for _, want := range []string{a.PkgPath, "github.com/DonaldMurillo/gofastr-native/render/webkitgtk"} {
		if !imports[want] {
			t.Errorf("generated main does not import %s", want)
		}
	}
	if imports["github.com/DonaldMurillo/gofastr-native/render/linux"] {
		t.Error("the web host's main imports the GTK renderer")
	}
	text := string(source)
	for _, want := range []string{"webkitgtk.Main(", `"Notes \"Desk\""`, `"com.example.notes"`, "DevTools: true", "app.Handle(", "app.Open(", "Bridge: app.Bridge"} {
		if !strings.Contains(text, want) {
			t.Errorf("generated main lacks %q:\n%s", want, text)
		}
	}
	var overlay struct{ Replace map[string]string }
	encoded, err := os.ReadFile(filepath.Join(work, "overlay.json"))
	if err != nil || json.Unmarshal(encoded, &overlay) != nil {
		t.Fatalf("overlay: %v %s", err, encoded)
	}
	if got := overlay.Replace[filepath.Join(pkgDir, linuxMainDir, "main.go")]; got != filepath.Join(work, "main.go") || len(overlay.Replace) != 1 {
		t.Errorf("overlay %v", overlay.Replace)
	}

	// A build that is not for development has no developer tools.
	a.Debuggable = false
	release, err := linuxWebMainSource(a)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(release, []byte("DevTools: false")) || bytes.Contains(release, []byte("DevTools: true")) {
		t.Errorf("a non-development build turns DevTools on:\n%s", release)
	}
}
