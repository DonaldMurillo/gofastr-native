package main

import (
	"bytes"
	"context"
	"flag"
	"go/parser"
	"go/token"
	"image"
	"image/png"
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
		// webview is the default renderer, and Windows has a web host: the
		// native package is refused for lacking its API, not the flag.
		{[]string{"--platform", "windows"}, 1, "does not export Handle, Open, Bridge"},
		{[]string{"--platform", "linux", "--renderer", "webview"}, 1, "does not export Handle, Open, Bridge"},
		{[]string{"--platform", "windows", "--renderer", "native", "--url-scheme", "notes"}, 2, "--url-scheme applies only to phone platforms"},
		{[]string{"--platform", "linux", "--renderer", "native", "--device", "x"}, 2, "--device applies only to phone platforms"},
		{[]string{"--platform", "macos", "--renderer", "native", "--profile", "release"}, 2, "release builds for --platform macos are not supported yet"},
		{[]string{"--platform", "beos", "--renderer", "native"}, 2, "macos, windows, or linux"},
		{[]string{"--platform", "linux", "--renderer", "canvas"}, 2, "supports only --renderer native, webview or gpu"},
		{[]string{"--platform", "windows", "--renderer", "webview"}, 1, "does not export Handle, Open, Bridge"},
		{[]string{"--platform", "ios-sim", "--renderer", "gpu"}, 2, "--renderer gpu is for --platform macos, windows and linux"},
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
	for _, want := range []string{"bind -target=macos -macosversion=14.0", "/render/macos/macfilebind", "-module-name GofastrHost", "GofastrMac.swift", "codesign --force --sign -"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("plan lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestMacOSWebBuildPlan(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"build", "--pkg", "../../examples/notes/notesmobile", "--out", t.TempDir(), "--dry-run", "--platform", "macos", "--renderer", "webview"}
	if code := run(context.Background(), args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	plan := stdout.String()
	for _, want := range []string{"bind -target=macos", "generate the Swift web host", "-framework WebKit", "codesign --force --sign -"} {
		if !strings.Contains(plan, want) {
			t.Errorf("plan lacks %q:\n%s", want, plan)
		}
	}
	if strings.Contains(plan, "GofastrMac.swift") || strings.Contains(plan, "/render/macos/macfilebind") {
		t.Errorf("the web host compiles the AppKit renderer:\n%s", plan)
	}
}

func TestMacOSWebHostTemplate(t *testing.T) {
	a, err := newApp("example.com/notes", "notes", "dev.example.notes", "Notes", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	a.Renderer = "webview"
	host := filepath.Join(t.TempDir(), "App.swift")
	if err := writeRendered("templates/macos/WebApp.swift.tmpl", host, a.forIOS()); err != nil {
		t.Fatal(err)
	}
	swift, _ := os.ReadFile(host)
	for _, want := range []string{
		`appScheme = "gofastr"`, `appOrigin = "gofastr://app"`,
		a.Prefix + "Start(dataDir, appOrigin", a.Prefix + "Handle(", a.Prefix + "Open(", a.Prefix + "Bridge(", a.Prefix + "Stop(",
		"isInspectable = true", "runOpenPanelWith", "NSWorkspace.shared.open", "@main",
	} {
		if !strings.Contains(string(swift), want) {
			t.Errorf("App.swift lacks %q", want)
		}
	}
	a.Debuggable = false
	if err := writeRendered("templates/macos/WebApp.swift.tmpl", host, a.forIOS()); err != nil {
		t.Fatal(err)
	}
	swift, _ = os.ReadFile(host)
	if strings.Contains(string(swift), "isInspectable") || strings.Contains(string(swift), "GOFASTR_MOBILE_EVAL") {
		t.Error("a build that is not debuggable keeps the inspector or the check hook")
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
	for _, want := range []string{a.Prefix + "Start", a.Prefix + "Command", "MacfilebindFinishMultiImport", "shouldTerminate", "GofastrMacRenderer", "@main"} {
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

func TestMacOSBuildRefusesOtherHosts(t *testing.T) {
	saved := macHostOS
	macHostOS = "linux"
	defer func() { macHostOS = saved }()
	var out bytes.Buffer
	r := &runner{ctx: context.Background(), out: &out}
	_, err := buildMacOS(r, app{}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "builds only on macOS") {
		t.Fatalf("a Linux host was not refused: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("steps ran before the refusal:\n%s", out.String())
	}
}

func TestMacOSSlice(t *testing.T) {
	xcf := filepath.Join(t.TempDir(), "Notes.xcframework")
	if _, err := macOSSlice(xcf, "Notes"); err == nil {
		t.Fatal("an xcframework without a macOS slice was accepted")
	}
	first := filepath.Join(xcf, "macos-arm64_x86_64", "Notes.framework")
	if err := os.MkdirAll(first, 0o700); err != nil {
		t.Fatal(err)
	}
	if slice, err := macOSSlice(xcf, "Notes"); err != nil || slice != filepath.Dir(first) {
		t.Fatalf("slice = %q, %v; want %q", slice, err, filepath.Dir(first))
	}
	if err := os.MkdirAll(filepath.Join(xcf, "macos-arm64", "Notes.framework"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := macOSSlice(xcf, "Notes"); err == nil {
		t.Fatal("two macOS slices were accepted")
	}
}

func TestMacOSRunRefusesScreenshot(t *testing.T) {
	var out bytes.Buffer
	r := &runner{ctx: context.Background(), out: &out, dryRun: true}
	err := runMacOS(r, app{Name: "Notes", Exe: "Notes"}, "Notes.app", runOpts{screenshot: "shot.png"})
	if err == nil || !strings.Contains(err.Error(), "--screenshot") {
		t.Fatalf("--screenshot was not refused: %v", err)
	}
	if strings.Contains(out.String(), "open") {
		t.Errorf("the app was opened before the refusal:\n%s", out.String())
	}
	if err := runMacOS(r, app{Name: "Notes", Exe: "Notes"}, "Notes.app", runOpts{}); err != nil {
		t.Fatalf("run without --screenshot: %v", err)
	}
}

func TestGPUBuildPlan(t *testing.T) {
	for _, c := range []struct{ platform, artifact, env string }{
		{"macos", "Notesnative.app", "GOOS=darwin"},
		{"windows", "Notesnative.exe", "GOOS=windows"},
		{"linux", "Notesnative", "GOOS=linux CGO_ENABLED=0"},
	} {
		out := t.TempDir()
		var stdout, stderr bytes.Buffer
		args := []string{"build", "--pkg", "../../examples/notes/notesnative", "--out", out, "--dry-run", "--platform", c.platform, "--renderer", "gpu"}
		if code := run(context.Background(), args, &stdout, &stderr); code != 0 {
			t.Fatalf("%s: exit %d: %s", c.platform, code, stderr.String())
		}
		plan := stdout.String()
		for _, want := range []string{"generate the GPU host", c.env, "go build -overlay", "examples/notes/notesnative/" + gpuMainDir, c.artifact} {
			if !strings.Contains(plan, want) {
				t.Errorf("%s plan lacks %q:\n%s", c.platform, want, plan)
			}
		}
		if c.platform == "linux" && (strings.Contains(plan, "-ldflags") || strings.Contains(plan, "Notesnative.exe") || strings.Contains(plan, "Notesnative.app")) {
			t.Errorf("linux plan builds something other than a plain binary:\n%s", plan)
		}
		if signed := strings.Contains(plan, "codesign --force --sign -"); signed != (c.platform == "macos") {
			t.Errorf("%s: signed %v", c.platform, signed)
		}
		if strings.Contains(plan, "gomobile") || strings.Contains(plan, "swiftc") {
			t.Errorf("%s: the GPU build binds or compiles Swift:\n%s", c.platform, plan)
		}
		if entries, _ := os.ReadDir(out); len(entries) != 0 {
			t.Errorf("%s --dry-run wrote %d entries", c.platform, len(entries))
		}
	}
}

func TestGPUHostSource(t *testing.T) {
	a := app{PkgPath: "example.com/notes/notesapp", Name: `Notes "Desk"`, ID: "com.example.notes", Exe: "Notesapp"}
	for _, platform := range []string{"macos", "windows", "linux"} {
		source, err := gpuMainSource(a, platform)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parser.ParseFile(token.NewFileSet(), "main.go", source, parser.AllErrors); err != nil {
			t.Fatalf("%s: %v\n%s", platform, err, source)
		}
		text := string(source)
		if !strings.Contains(text, "desktop.MainScreens") || !strings.Contains(text, `"Notes \"Desk\""`) {
			t.Errorf("%s source:\n%s", platform, text)
		}
		if manifest := strings.Contains(text, "render/windows/manifest"); manifest != (platform == "windows") {
			t.Errorf("%s: manifest imported %v", platform, manifest)
		}
	}
}

func TestMacOSIcon(t *testing.T) {
	square := filepath.Join(t.TempDir(), "icon.png")
	wide := filepath.Join(t.TempDir(), "wide.png")
	for path, size := range map[string]image.Point{square: {512, 512}, wide: {1024, 512}} {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, image.NewNRGBA(image.Rectangle{Max: size})); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	cases := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--platform", "windows", "--renderer", "gpu", "--icon", square}, 2, "--icon applies only to --platform macos"},
		{[]string{"--platform", "macos", "--renderer", "gpu", "--icon", wide}, 2, "is 1024x512; want a square PNG"},
		{[]string{"--platform", "macos", "--renderer", "gpu", "--icon", filepath.Join(t.TempDir(), "missing.png")}, 2, "--icon"},
	}
	for _, c := range cases {
		var stdout, stderr bytes.Buffer
		args := append([]string{"build", "--pkg", "../../cmd/gofastr-devices/devicesnative", "--out", t.TempDir(), "--dry-run"}, c.args...)
		if code := run(context.Background(), args, &stdout, &stderr); code != c.code || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%v: exit %d, stderr %q; want %d and %q", c.args, code, stderr.String(), c.code, c.want)
		}
	}
	var stdout, stderr bytes.Buffer
	args := []string{"build", "--pkg", "../../cmd/gofastr-devices/devicesnative", "--out", t.TempDir(), "--dry-run", "--platform", "macos", "--renderer", "gpu", "--icon", square}
	if code := run(context.Background(), args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	plan := stdout.String()
	for _, want := range []string{"sips -z 1024 1024 " + shellQuote(square), "icon_16x16.png", "iconutil -c icns", filepath.Join("Resources", "AppIcon.icns")} {
		if !strings.Contains(plan, want) {
			t.Errorf("plan lacks %q:\n%s", want, plan)
		}
	}
	a, err := newApp("example.com/devices", "devices", "dev.example.devices", "Devices", "1.0")
	if err != nil {
		t.Fatal(err)
	}
	a.Icon = square
	plist := filepath.Join(t.TempDir(), "Info.plist")
	if err := writeRendered("templates/macos/Info.plist.tmpl", plist, a); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(plist); !strings.Contains(string(data), "<key>CFBundleIconFile</key>\n\t<string>AppIcon</string>") {
		t.Errorf("Info.plist names no icon:\n%s", data)
	}
}
