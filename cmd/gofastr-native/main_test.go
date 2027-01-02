//gofastr:test-reads render/ extension/ examples/ cmd/gofastr-devices/ nativeui/nativeuitest/ browsersim/ mobilehost/

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	hostios "github.com/DonaldMurillo/gofastr-native/mobilehost/ios"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

const (
	notesPkg  = "github.com/DonaldMurillo/gofastr-native/examples/notes/notesmobile"
	nativePkg = "github.com/DonaldMurillo/gofastr-native/examples/notes/notesnative"
)

func runCommand(t *testing.T, cmd func(context.Context, []string, io.Writer, io.Writer) int, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	return cmd(context.Background(), args, &stdout, &stderr), stdout.String(), stderr.String()
}

func runCLI(t *testing.T, args ...string) (int, string, string) { return runCommand(t, run, args...) }

func planText(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "'", ""), ".exe", ""), ".bat", "")
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mustVal[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	return mustVal(os.ReadFile(path))(t)
}

func mustReadStr(t *testing.T, path string) string {
	t.Helper()
	return string(mustRead(t, path))
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	testWriteFile(t, path, []byte(content), 0o600)
}

func mustMkdir(t *testing.T, path string) {
	t.Helper()
	must(t, os.MkdirAll(path, 0o700))
}

func assertNotExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected path exists: %s (%v)", path, err)
	}
}

func resolveBuildApp(t *testing.T, args ...string) app {
	t.Helper()
	f := registerBuildFlags(flag.NewFlagSet("build", flag.ContinueOnError))
	must(t, f.fs.Parse(args))
	var stderr bytes.Buffer
	if f.validate("build", &stderr) != 0 {
		t.Fatal(stderr.String())
	}
	a, code := f.resolveApp(&runner{ctx: context.Background(), out: io.Discard, dryRun: true}, &stderr)
	if code != 0 {
		t.Fatal(stderr.String())
	}
	return a
}

func assertCLI(t *testing.T, wantCode int, wantStderr string, args ...string) (string, string) {
	t.Helper()
	code, stdout, stderr := runCLI(t, args...)
	if code != wantCode || (wantStderr != "" && !strings.Contains(stderr, wantStderr)) {
		t.Fatalf("%v: exit %d, want %d (stderr want %q)\nstdout:\n%s\nstderr:\n%s", args, code, wantCode, wantStderr, stdout, stderr)
	}
	return stdout, stderr
}

func notesApp(t *testing.T) app {
	t.Helper()
	return mustVal(newApp(notesPkg, "notesmobile", "dev.gofastr.notes", "Notes", ""))(t)
}

func nativeApp(t *testing.T) app {
	t.Helper()
	a := mustVal(newApp(nativePkg, "notesnative", "dev.gofastr.notesnative", "Native Notes", ""))(t)
	a.Renderer = "native"
	return a.forIOS()
}

func testWriteFile(t *testing.T, path string, data []byte, perm fs.FileMode) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, data, perm))
}

var (
	testCacheRootOnce sync.Once
	testCacheRootDir  string
	testCacheRootErr  error
	gobindBinOnce     sync.Once
	gobindBinPath     string
	gobindBinOut      []byte
	gobindBinErr      error
	gobindCacheMu     sync.Mutex
	gobindCache       = map[string]*gobindCacheEntry{}
)

type gobindCacheEntry struct {
	once sync.Once
	dir  string
	out  []byte
	err  error
}

func sharedTestCacheRoot() (string, error) {
	testCacheRootOnce.Do(func() { testCacheRootDir, testCacheRootErr = os.MkdirTemp("", "gofastr-native-cli-test-cache-*") })
	return testCacheRootDir, testCacheRootErr
}

func cleanupSharedTestCaches() {
	if testCacheRootDir != "" {
		_ = os.RemoveAll(testCacheRootDir)
	}
}

func gobindOut(t *testing.T) string {
	t.Helper()
	return gobindPackageOut(t, notesPkg)
}

func gobindPackageOut(t *testing.T, packages ...string) string {
	t.Helper()
	root := mustVal(sharedTestCacheRoot())(t)
	gobindBinOnce.Do(func() {
		bin := filepath.Join(root, projectfs.ExecutableName("gobind"))
		out, err := exec.Command("go", "build", "-o", bin, "golang.org/x/mobile/cmd/gobind").CombinedOutput()
		gobindBinPath, gobindBinOut, gobindBinErr = bin, out, err
	})
	if gobindBinErr != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("cannot build gobind in CI: %v\n%s", gobindBinErr, gobindBinOut)
		}
		t.Skipf("cannot build gobind (offline module cache?): %v\n%s", gobindBinErr, gobindBinOut)
	}
	key := strings.Join(packages, "\x00")
	gobindCacheMu.Lock()
	entry, ok := gobindCache[key]
	if !ok {
		entry = &gobindCacheEntry{}
		gobindCache[key] = entry
	}
	gobindCacheMu.Unlock()
	entry.once.Do(func() {
		dir, err := os.MkdirTemp(root, "gobind-out-*")
		if err != nil {
			entry.err = err
			return
		}
		out := filepath.Join(dir, "out")
		b, err := exec.Command(gobindBinPath, append([]string{"-lang=java,objc", "-outdir", out}, packages...)...).CombinedOutput()
		entry.dir, entry.out, entry.err = out, b, err
	})
	if entry.err != nil {
		t.Fatalf("gobind: %v\n%s", entry.err, entry.out)
	}
	return entry.dir
}

func wellFormed(t *testing.T, name string, b []byte) {
	t.Helper()
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = true
	for {
		if _, err := d.Token(); err == io.EOF {
			return
		} else if err != nil {
			t.Fatalf("%s is not well-formed XML: %v\n%s", name, err, b)
		}
	}
}

func writeZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f := mustVal(os.Create(path))(t)
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w := mustVal(zw.Create(name))(t)
		_, _ = io.WriteString(w, body)
	}
	must(t, zw.Close())
	f.Close()
}

func TestSwiftTemplateMatchesGeneratedObjC(t *testing.T) {
	t.Parallel()
	h := mustReadStr(t, filepath.Join(gobindOut(t), "src", "gobind", "Notesmobile.objc.h"))
	s := string(mustVal(render("templates/ios/App.swift.tmpl", notesApp(t).forIOS()))(t))
	for _, fn := range []string{"Start", "Stop", "Handle", "Open"} {
		assertContainsAll(t, "objc header", h, " Notesmobile"+fn+"(")
		assertContainsAll(t, "Swift host", s, "Notesmobile"+fn+"(")
	}
	for _, want := range [][2]string{
		{"- (NSData* _Nullable)read:(long)max error:(NSError* _Nullable* _Nullable)error;", "try s.read("},
		{"- (BOOL)close:(NSError* _Nullable* _Nullable)error;", "try? s.close()"},
		{"@property (nonatomic) long status;", "statusCode: status"},
		{"@property (nonatomic) NSData* _Nullable body;", "resp.body ?? Data()"},
	} {
		assertContainsAll(t, "generated header", h, want[0])
		assertContainsAll(t, "Swift host", s, want[1])
	}
	assertNotContainsAny(t, "Swift host", s, "{{")
}

func TestJavaTemplateCompilesAgainstGeneratedBindings(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil || exec.Command(javac, "-version").Run() != nil {
		t.Skip("javac unavailable")
	}
	out, src := gobindOut(t), t.TempDir()
	var files []string
	for _, chunk := range strings.Split(mustReadStr(t, filepath.Join("testdata", "androidstubs.txt")), "\n--- ")[1:] {
		name, body, _ := strings.Cut(chunk, "\n")
		p := filepath.Join(src, filepath.FromSlash(strings.TrimSpace(name)))
		mustWrite(t, p, body)
		files = append(files, p)
	}
	bindings, err := listFiles(filepath.Join(out, "java"), ".java")
	if err != nil || len(bindings) == 0 {
		t.Fatalf("no generated Java bindings: %v", err)
	}
	activity := filepath.Join(src, "dev", "gofastr", "notes", "MainActivity.java")
	must(t, writeRendered("templates/android/MainActivity.java.tmpl", activity, notesApp(t).forAndroid(35)))
	files = append(append(files, bindings...), activity)
	if b, err := exec.Command(javac, append([]string{"--release", "11", "-Xlint:none", "-d", t.TempDir()}, files...)...).CombinedOutput(); err != nil {
		t.Fatalf("javac: %v\n%s", err, b)
	}
}

func TestPlistAndManifestRender(t *testing.T) {
	a := notesApp(t)
	plist := mustVal(render("templates/ios/Info.plist.tmpl", a.forIOS()))(t)
	wellFormed(t, "Info.plist", plist)
	assertContainsAll(t, "Info.plist", string(plist), "<string>dev.gofastr.notes</string>", "<string>Notesmobile</string>", "<string>16.0</string>", "UILaunchScreen")
	manifest := mustVal(render("templates/android/AndroidManifest.xml.tmpl", a.forAndroid(35)))(t)
	wellFormed(t, "AndroidManifest.xml", manifest)
	assertContainsAll(t, "AndroidManifest.xml", string(manifest), `package="dev.gofastr.notes"`, `android:name=".MainActivity"`, `android:targetSdkVersion="35"`, `android:minSdkVersion="24"`, `android:label="Notes"`)
}

func TestNewAppRefusesUnsafeValues(t *testing.T) {
	for _, tc := range []struct{ pkg, id, name, version string }{
		{"Notes", "", "", ""}, {"notes", "notes", "", ""}, {"notes", "dev.class.notes", "", ""},
		{"notes", "dev.gofastr.no-tes", "", ""}, {"notes", "", `My "Notes"`, ""}, {"notes", "", "Notes</string>", ""},
		{"notes", "", strings.Repeat("n", 31), ""}, {"notes", "", "", "1.0-beta"},
	} {
		if _, err := newApp("x/"+tc.pkg, tc.pkg, tc.id, tc.name, tc.version); err == nil {
			t.Errorf("newApp(%+v) accepted unsafe value", tc)
		}
	}
	if a, err := newApp("x/notes", "notes", "", "", ""); err != nil || a.ID != "dev.gofastr.notes" || a.Name != "Notes" || a.Prefix != "Notes" || a.Version != "0.1.0" {
		t.Fatalf("defaults = %+v, err=%v", a, err)
	}
}

func TestPickSimulator(t *testing.T) {
	listing := []byte(`{"devices":{
	  "com.apple.CoreSimulator.SimRuntime.iOS-17-5":[{"udid":"OLD","name":"iPhone 15","state":"Shutdown","isAvailable":true}],
	  "com.apple.CoreSimulator.SimRuntime.iOS-18-2":[
	    {"udid":"PAD","name":"iPad Air","state":"Shutdown","isAvailable":true},
	    {"udid":"NEW","name":"iPhone 16","state":"Shutdown","isAvailable":true}],
	  "com.apple.CoreSimulator.SimRuntime.watchOS-11-0":[{"udid":"WATCH","name":"Apple Watch","state":"Booted","isAvailable":true}]
	}}`)
	booted := bytes.Replace(listing, []byte(`"OLD","name":"iPhone 15","state":"Shutdown"`), []byte(`"OLD","name":"iPhone 15","state":"Booted"`), 1)
	if got, _ := pickSimulator(listing, ""); got != "NEW" {
		t.Errorf("default pick = %q", got)
	}
	if got, _ := pickSimulator(booted, ""); got != "OLD" {
		t.Errorf("booted pick = %q", got)
	}
	if got, _ := pickSimulator(listing, "iPad Air"); got != "PAD" {
		t.Errorf("--device pick = %q", got)
	}
	if _, err := pickSimulator(listing, "iPhone 99"); err == nil {
		t.Error("unknown --device accepted")
	}
	if _, err := pickSimulator([]byte(`{"devices":{}}`), ""); err == nil {
		t.Error("empty simulators accepted")
	}
}

func TestParseADBDevices(t *testing.T) {
	if got := parseADBDevices("List of devices attached\nemulator-5554\tdevice\nR58M\tunauthorized\nZX1\tdevice\n\n"); strings.Join(got, ",") != "emulator-5554,ZX1" {
		t.Fatalf("serials = %v", got)
	}
}

func TestConsoleAVDName(t *testing.T) {
	for _, out := range []string{"Pixel_9\r\nOK\r\n", "Pixel_9\nOK\n", "Pixel_9"} {
		if got := consoleAVDName(out); got != "Pixel_9" {
			t.Errorf("consoleAVDName(%q) = %q", out, got)
		}
	}
}

func TestUnpackAARAndAddToAPK(t *testing.T) {
	dir := t.TempDir()
	aar, unpacked := filepath.Join(dir, "x.aar"), filepath.Join(dir, "sub", "aar")
	writeZip(t, aar, map[string]string{
		"classes.jar": "jar", "jni/arm64-v8a/libgojni.so": "arm", "jni/x86_64/libgojni.so": "x86",
		"AndroidManifest.xml": "skip", "jni/../../escape.so": "no", "jni/arm64-v8a/../../../e.so": "no",
	})
	must(t, unpackAAR(aar, unpacked))
	var rel []string
	for _, g := range mustVal(listFiles(unpacked, ""))(t) {
		r, _ := filepath.Rel(unpacked, g)
		rel = append(rel, filepath.ToSlash(r))
	}
	if strings.Join(rel, ",") != "classes.jar,jni/arm64-v8a/libgojni.so,jni/x86_64/libgojni.so" {
		t.Fatalf("unpacked %v", rel)
	}
	for _, p := range []string{filepath.Join(dir, "escape.so"), filepath.Join(dir, "sub", "escape.so"), filepath.Join(dir, "e.so")} {
		if projectfs.FileExists(p) {
			t.Fatalf("escaped entry: %s", p)
		}
	}
	base, dex, apk := filepath.Join(dir, "base.apk"), filepath.Join(dir, "classes.dex"), filepath.Join(dir, "out.apk")
	writeZip(t, base, map[string]string{"AndroidManifest.xml": "binary manifest", "resources.arsc": "res"})
	mustWrite(t, dex, "dex")
	must(t, addToAPK(base, apk, dex, filepath.Join(unpacked, "jni")))
	zr := mustVal(zip.OpenReader(apk))(t)
	defer zr.Close()
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"AndroidManifest.xml", "resources.arsc", "classes.dex", "lib/arm64-v8a/libgojni.so", "lib/x86_64/libgojni.so"} {
		if !names[want] {
			t.Errorf("APK lacks %s (has %v)", want, names)
		}
	}
}

func TestHighestVersionDir(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"34.0.0", "35.0.1", "9.9.9", "35.0.0-rc1", "notaversion"} {
		mustMkdir(t, filepath.Join(dir, v))
	}
	if got := highestVersionDir(dir); got != "35.0.1" {
		t.Fatalf("highest = %q", got)
	}
}

func TestDryRunPlans(t *testing.T) {
	for _, tc := range []struct {
		platform string
		want     []string
	}{
		{"ios-sim", []string{"bind -target=iossimulator", "swiftc -parse-as-library", "-framework Notesmobile", "codesign --force --sign -", "simctl install", "simctl launch --terminate-running-process", "dev.gofastr.notes", "simctl io"}},
		{"android-emu", []string{"bind -target=android/arm64,android/amd64", "javac --release 11", "d8 --release --min-api 24", "aapt2 link", "zipalign -p -f 4", "apksigner sign", "install -r", "dev.gofastr.notes/.MainActivity", "screencap -p"}},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			out := t.TempDir()
			stdout, _ := assertCLI(t, 0, "", "run", "--platform", tc.platform, "--pkg", notesPkg,
				"--id", "dev.gofastr.notes", "--name", "Notes", "--out", out, "--screenshot", filepath.Join(out, "s.png"), "--dry-run")
			assertContainsAll(t, tc.platform+" plan", planText(stdout), tc.want...)
			if tc.platform == "ios-sim" {
				checkSwiftHostOptimization(t, planText(stdout), "-Onone")
			}
			if entries, _ := os.ReadDir(out); len(entries) != 0 {
				t.Errorf("dry run wrote %d entries into --out", len(entries))
			}
		})
	}
}

func checkSwiftHostOptimization(t *testing.T, plan, want string) {
	t.Helper()
	m := regexp.MustCompile(`swiftc -parse-as-library -j \d+ (-O\w*) `).FindStringSubmatch(plan)
	if m == nil || m[1] != want {
		t.Errorf("Swift host compile has %q, want %s", m, want)
	}
}

func TestSwiftCompileFlags(t *testing.T) {
	t.Setenv("GOFASTR_SWIFT_CACHE", "")
	dbg := swiftCompileFlags("iphonesimulator", false, true)
	if !slices.Contains(dbg, "-Onone") || slices.Contains(dbg, "-O") || !slices.Contains(dbg, "-j") {
		t.Fatalf("unexpected debug flags: %v", dbg)
	}
	rel := swiftCompileFlags("iphoneos", true, true)
	if !slices.Contains(rel, "-O") || slices.Contains(rel, "-Onone") || !slices.Contains(rel, "-j") {
		t.Fatalf("unexpected release flags: %v", rel)
	}
	cacheRoot := t.TempDir()
	t.Setenv("GOFASTR_SWIFT_CACHE", cacheRoot)
	cached := swiftCompileFlags("iphonesimulator", false, false)
	wantMod := filepath.Join(cacheRoot, "module-cache", "iphonesimulator")
	if !slices.Contains(cached, "-module-cache-path") || !slices.Contains(cached, wantMod) {
		t.Fatalf("expected module cache %q in %v", wantMod, cached)
	}
	if _, err := os.Stat(wantMod); err != nil {
		t.Fatalf("expected module cache dir to exist: %v", err)
	}
}

func TestCommandHelpUsesNativeIdentity(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"-h"}, {"--help"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, stderr := assertCLI(t, 0, "", args...)
			if stderr != "" {
				t.Fatalf("help stderr: %s", stderr)
			}
			assertContainsAll(t, "help", stdout, "gofastr-native doctor", "gofastr-native build", "gofastr-native run")
			assertNotContainsAny(t, "help", stdout, "gofastr-mobile")
		})
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"run"}, {"run", "--platform", "windows-phone", "--pkg", notesPkg},
		{"build", "--platform", "ios-sim"}, {"run", "--platform", "ios-sim", "--pkg", notesPkg, "--wait", "-1s"}, {"frobnicate"},
	} {
		assertCLI(t, 2, "", args...)
	}
}

func TestSimArch(t *testing.T) {
	if want := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[runtime.GOARCH]; want != "" && simArch() != want {
		t.Fatalf("simArch = %s on %s", simArch(), runtime.GOARCH)
	}
}

func TestBundledGoNativeRenderer(t *testing.T) {
	if _, err := templates.ReadFile("templates/ios/Native.swift.tmpl"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("full renderer must not be a template: %v", err)
	}
	entries := mustVal(renderios.Sources.ReadDir("."))(t)
	if len(entries) == 0 {
		t.Fatal("no bundled Swift sources")
	}
	var swift []byte
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".swift" {
			t.Fatalf("non-Swift renderer source: %s", entry.Name())
		}
		content := mustVal(renderios.Sources.ReadFile(entry.Name()))(t)
		if !bytes.Equal(content, mustRead(t, filepath.Join("..", "..", "render", "ios", entry.Name()))) {
			t.Fatalf("embedded source differs from library %s", entry.Name())
		}
		swift = append(swift, content...)
	}
	text := string(swift)
	assertContainsAll(t, "native renderer", text,
		"import UIKit", "public struct GofastrNativeBackend", "public final class GofastrNativeRenderer",
		"UINavigationController", "UITextView", "UIActivityViewController", "keyboardLayoutGuide", "adjustsFontForContentSizeCategory",
		"try self.backend.render(route, payload)", "try self.backend.dispatch(route, action, payload)",
		"backend.start(directory)", "host.backend.root()", "host.backend.stop()",
		"UserDefaults.standard.dictionary(forKey: draft.key)", "UserDefaults.standard.set(fieldValues, forKey: draft.key)",
		"UserDefaults.standard.removeObject(forKey: draft.key)", "current == self.revision", "pendingSearch?.cancel()",
		"interactivePopGestureRecognizer?.isEnabled = !preventPop", "baseline = fieldValues", "setBusy(true)",
		"private var bufferRevision = 0", `send("checkpoint")`, `send("complete"`, `self.screen.route = saved.route`,
		"button.accessibilityLabel = action.label", `"native.action.\(action.id)"`, `"native.row.\(row.id)"`,
		`"native.field.\(field.key)"`, `"native.search"`, `"native.status"`, "UIAccessibility.post(notification: .announcement", ".medium(), .large()")
	assertNotContainsAny(t, "native renderer", text,
		"WebKit", "WKWebView", "{{", "@main", "UIApplicationDelegate", "http://", "https://",
		"Notesnative", "NotesListController", "NoteEditorController", "New note", "/notes")
	plist := mustVal(render("templates/ios/Info.plist.tmpl", nativeApp(t).forIOS()))(t)
	wellFormed(t, "custom host Info.plist", plist)
	assertNotContainsAny(t, "Info.plist", string(plist), "import UIKit")
}

func TestNativeBindingBootstrap(t *testing.T) {
	for _, name := range []string{"notesnative", "inventory"} {
		t.Run(name, func(t *testing.T) {
			a := mustVal(newApp("example/"+name, name, "", "", ""))(t)
			a.Renderer = "native"
			swift := mustVal(render("templates/ios/App.swift.tmpl", a.forIOS()))(t)
			if bytes.Count(swift, []byte("\n")) > 75 || len(swift) > 4096 {
				t.Fatal("native bootstrap exceeds wiring size budget")
			}
			text := string(swift)
			assertContainsAll(t, "bootstrap", text,
				"import "+a.Prefix, "@main", "GofastrNativeRenderer(backend: GofastrNativeBackend(",
				"UIWindowSceneDelegate", "renderer.makeWindow(scene: scene)", "renderer.stop()", "throw error",
				a.Prefix+"Start(", a.Prefix+"Stop(", a.Prefix+"Root(", a.Prefix+"Render(", a.Prefix+"Dispatch(", a.Prefix+"Command(",
				"IosfilebindChunkSize", "IosfilebindBeginImport(", "IosfilebindWriteImport(", "IosfilebindFinishImport(",
				"IosfilebindFinishMultiImport(", "IosfilebindReadExport(", "IosfilebindCheck(", "IosfilebindCancel(", "IosfilebindRelease(")
			assertNotContainsAny(t, "bootstrap", text, "{{", "WebKit", "WKWebView", "UINavigationController", "UITextView", "Decodable", "JSONDecoder", "UserDefaults", "/notes")
		})
	}
}

func TestNativeBootstrapMatchesGeneratedObjC(t *testing.T) {
	t.Parallel()
	a := nativeApp(t)
	swift := string(mustVal(render("templates/ios/App.swift.tmpl", a))(t))
	check := func(pkg, headerName, prefix string, funcs []string) {
		header := mustReadStr(t, filepath.Join(gobindPackageOut(t, pkg), "src", "gobind", headerName))
		for _, fn := range funcs {
			assertContainsAll(t, headerName, header, " "+prefix+fn+"(")
			assertContainsAll(t, "bootstrap", swift, prefix+fn+"(")
		}
	}
	check(a.PkgPath, a.Prefix+".objc.h", a.Prefix, []string{"Start", "Stop", "Root", "Render", "Dispatch", "Command"})
	check(iosFileBinding, "Iosfilebind.objc.h", "Iosfilebind", []string{"BeginImport", "WriteImport", "FinishImport", "FinishMultiImport", "ReadExport", "Check", "Cancel", "Release"})
}

func TestPrepareIOSHostCopiesLibrarySourcesUnchanged(t *testing.T) {
	a, dir, r := nativeApp(t), filepath.Join(t.TempDir(), "ios"), &runner{ctx: context.Background(), out: io.Discard}
	sources := mustVal(prepareIOSHost(r, a, dir))(t)
	entries := mustVal(renderios.Sources.ReadDir("."))(t)
	if len(sources) != len(entries)+2 || sources[0] != filepath.Join(dir, "App.swift") {
		t.Fatalf("unexpected Swift inputs: %v", sources)
	}
	for i, entry := range entries {
		dst := filepath.Join(dir, "renderer", entry.Name())
		want, _ := renderios.Sources.ReadFile(entry.Name())
		if sources[i+1] != dst || !bytes.Equal(mustRead(t, dst), want) {
			t.Fatalf("renderer copy mismatch %s", dst)
		}
		must(t, os.Chmod(dst, 0o644))
	}
	mustVal(prepareIOSHost(r, a, dir))(t)
	for _, src := range sources {
		if info, err := os.Stat(src); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
			t.Errorf("source permissions %s: %v %v", src, info, err)
		}
	}
	for _, mode := range []string{"webview", "custom"} {
		t.Run(mode, func(t *testing.T) {
			a.Renderer, a.HostTemplate = "webview", ""
			if mode == "custom" {
				a.HostTemplate = filepath.Join(t.TempDir(), "custom.swift.tmpl")
				mustWrite(t, a.HostTemplate, "import {{.Prefix}}\n")
			}
			srcs := mustVal(prepareIOSHost(r, a, dir))(t)
			if len(srcs) == 0 || srcs[0] != filepath.Join(dir, "App.swift") {
				t.Fatalf("host inputs: %v", srcs)
			}
			if mode == "custom" {
				if len(srcs) != 1 {
					t.Fatalf("custom host compiled bundled sources: %v", srcs)
				}
				return
			}
			hostEntries := mustVal(hostios.Sources.ReadDir("."))(t)
			if len(srcs) != len(entries)+len(hostEntries)+2 {
				t.Fatalf("WebView host sources: %v", srcs)
			}
			for _, entry := range hostEntries {
				want, _ := hostios.Sources.ReadFile(entry.Name())
				if !bytes.Equal(mustRead(t, filepath.Join(dir, "host", entry.Name())), want) {
					t.Fatalf("WebView host source %s changed", entry.Name())
				}
			}
		})
	}
}

func TestNativeSwiftLibraryTypechecksWithoutBindings(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the UIKit SDK requires Xcode on macOS")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("no iOS simulator SDK: %v", err)
	}
	dir := t.TempDir()
	sources := mustVal(prepareIOSHost(&runner{ctx: context.Background(), out: io.Discard}, nativeApp(t), dir))(t)
	args := append([]string{"--sdk", "iphonesimulator", "swiftc", "-parse-as-library", "-typecheck", "-module-name", "GofastrNative",
		"-target", simArch() + "-apple-ios" + minIOS + "-simulator", "-sdk", strings.TrimSpace(string(sdk)),
		"-module-cache-path", filepath.Join(dir, "module-cache")}, sources[1:]...)
	if out, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("UIKit library does not typecheck independently: %v\n%s", err, out)
	}
}

func TestCallerOwnedNativeHostTemplate(t *testing.T) {
	a := mustVal(newApp("example/custom", "custom", "dev.gofastr.custom", "Custom", ""))(t)
	a.HostTemplate = filepath.Join(t.TempDir(), "App.swift.tmpl")
	mustWrite(t, a.HostTemplate, "import UIKit\nimport {{.Prefix}}\n")
	if got := string(mustVal(render("templates/ios/App.swift.tmpl", a.forIOS()))(t)); got != "import UIKit\nimport Custom\n" {
		t.Fatalf("custom host: %s", got)
	}
}

func TestNativeHostTemplateValidationAndDryRun(t *testing.T) {
	oversized := filepath.Join(t.TempDir(), "large.swift.tmpl")
	testWriteFile(t, oversized, bytes.Repeat([]byte("x"), 1<<20+1), 0o600)
	for _, src := range []string{filepath.Join(t.TempDir(), "missing.swift"), t.TempDir(), oversized} {
		assertCLI(t, 2, "--host-template", "build", "--platform", "ios-sim", "--pkg", notesPkg, "--host-template", src, "--dry-run")
	}
	custom := filepath.Join(t.TempDir(), "App.swift.tmpl")
	mustWrite(t, custom, "import UIKit\nimport {{.Prefix}}\n")
	entries := mustVal(renderios.Sources.ReadDir("."))(t)
	for _, tc := range []struct {
		name, pkg, prefix string
		flags             []string
		native            bool
	}{
		{"native", "../../examples/notes/notesnative", "Notesnative", []string{"--renderer", "native"}, true},
		{"default", notesPkg, "Notesmobile", nil, false},
		{"webview", notesPkg, "Notesmobile", []string{"--renderer", "webview"}, false},
		{"custom", notesPkg, "Notesmobile", []string{"--host-template", custom}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "unwritten")
			stdout, _ := assertCLI(t, 0, "", append([]string{"build", "--platform", "ios-sim", "--pkg", tc.pkg, "--out", out, "--dry-run"}, tc.flags...)...)
			assertContainsAll(t, "build plan", stdout, "-framework "+tc.prefix)
			var comp string
			for _, line := range strings.Split(stdout, "\n") {
				if strings.Contains(line, " swiftc ") {
					comp = line
				}
			}
			if !strings.Contains(comp, filepath.Join(out, "work", "ios", "App.swift")) {
				t.Fatalf("Swift compilation omits bootstrap: %s", comp)
			}
			for _, e := range entries {
				if strings.Contains(comp, filepath.Join(out, "work", "ios", "renderer", e.Name())) != (tc.name != "custom") {
					t.Errorf("mode=%s: wrong Swift inputs: %s", tc.name, comp)
				}
			}
			if strings.Contains(stdout, "copy bundled UIKit renderer") != (tc.name != "custom") ||
				strings.Contains(stdout, "copy bundled WebView service adapter") != (!tc.native && tc.name != "custom") {
				t.Fatalf("mode=%s: wrong copy plan:\n%s", tc.name, stdout)
			}
			if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("dry run touched output: %v", err)
			}
		})
	}
}

func TestNativeRendererRejectsUnsupportedConfigurations(t *testing.T) {
	for _, tc := range []struct {
		flags   []string
		message string
	}{
		{[]string{"--platform", "ios-sim", "--renderer", "canvas"}, "--renderer must be webview, native or gpu"},
		{[]string{"--platform", "ios-sim", "--renderer", "native", "--host-template", "custom.tmpl"}, "cannot use --host-template"},
	} {
		assertCLI(t, 2, tc.message, append([]string{"build", "--pkg", notesPkg, "--dry-run"}, tc.flags...)...)
	}
}

func TestNativeHostRunHints(t *testing.T) {
	a := mustVal(newApp("example/notesnative", "notesnative", "dev.gofastr.notesnative", "Native Notes", ""))(t)
	for _, p := range []struct {
		name   string
		launch func(*runner, app, string, runOpts) error
	}{{"ios", runIOS}, {"android", runAndroid}} {
		t.Run(p.name, func(t *testing.T) {
			for _, custom := range []bool{false, true} {
				a.HostTemplate = ""
				if custom {
					a.HostTemplate = "caller-owned.tmpl"
				}
				var out bytes.Buffer
				must(t, p.launch(&runner{ctx: context.Background(), out: &out, dryRun: true}, a, "artifact", runOpts{}))
				if (strings.Contains(out.String(), "Inspector:") || strings.Contains(out.String(), "DevTools:")) == custom {
					t.Fatalf("custom=%t: unexpected inspector hint: %s", custom, out.String())
				}
			}
		})
	}
	a.Renderer, a.HostTemplate = "native", ""
	var out bytes.Buffer
	if err := runIOS(&runner{ctx: context.Background(), out: &out, dryRun: true}, a, "artifact", runOpts{}); err != nil || strings.Contains(out.String(), "Inspector:") {
		t.Fatalf("native renderer advertised WebView inspector or erred: %v\n%s", err, out.String())
	}
}

func TestAndroidTargetAPI(t *testing.T) {
	sdk := t.TempDir()
	t.Setenv("ANDROID_HOME", sdk)
	for _, version := range []string{"35", "37.0", "37.1", "37.2-beta1", "37.2-ext25"} {
		must(t, os.MkdirAll(filepath.Join(sdk, "platforms", "android-"+version), 0755))
		must(t, os.WriteFile(filepath.Join(sdk, "platforms", "android-"+version, "android.jar"), nil, 0600))
	}
	platform, err := findAndroidSDK(true)
	must(t, err)
	if platform.api != 37 || filepath.Base(filepath.Dir(platform.androidJar)) != "android-37.1" {
		t.Fatal(platform.api)
	}
	for _, tc := range []struct{ platform, flag, target string }{
		{"android", "", "35"}, {"android-device", "--android-target-api=34", "34"}, {"android-emu", "--android-target-api=37", "37"},
	} {
		args := []string{"--platform", tc.platform, "--pkg", notesPkg}
		if tc.flag != "" {
			args = append(args, tc.flag)
		}
		a := resolveBuildApp(t, args...)
		assertContainsAll(t, "target", string(mustVal(render("templates/android/AndroidManifest.xml.tmpl", a.forAndroid(a.TargetSDK)))(t)), `android:targetSdkVersion="`+tc.target+`"`)
	}
	for _, tc := range []struct{ sub, platform, value, want string }{
		{"build", "android", "38", "exceeds compile API 37"}, {"run", "android", "23", "at least 24"}, {"dev", "ios-sim", "35", "requires an Android platform"}, {"doctor", "android", "35", "applies only"},
	} {
		code, _, stderr := runCLI(t, tc.sub, "--platform", tc.platform, "--pkg", notesPkg, "--android-target-api", tc.value, "--dry-run")
		if code == 0 || !strings.Contains(stderr, tc.want) {
			t.Errorf("%+v: %d %s", tc, code, stderr)
		}
	}
}
