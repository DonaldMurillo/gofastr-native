package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"go/parser"
	"go/token"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/devwatch"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

const (
	devUSB  = "R58M999"
	devIP   = "192.168.1.20:37099"
	devMDNS = "adb-R58M456-AbCd._adb-tls-connect._tcp"
)

func wantDevSteps(t *testing.T, text string, steps ...string) {
	t.Helper()
	rest := text
	for _, step := range steps {
		var ok bool
		if _, rest, ok = strings.Cut(rest, step); !ok {
			t.Fatalf("missing or out of order %q in:\n%s", step, text)
		}
	}
}

func checkGeneratedHostMain(t *testing.T, writeFn func(app, string, string) error, a app, mainDir string, fullParse bool, wantImports, forbidImports, wants, avoids []string) {
	t.Helper()
	work, pkgDir := t.TempDir(), filepath.Join(t.TempDir(), "notesapp")
	must(t, writeFn(a, pkgDir, work))
	source := mustRead(t, filepath.Join(work, "main.go"))
	mode := parser.ImportsOnly
	if fullParse {
		mode = parser.AllErrors
	}
	file := mustVal(parser.ParseFile(token.NewFileSet(), "main.go", source, mode))(t)
	imports := map[string]bool{}
	for _, spec := range file.Imports {
		imports[strings.Trim(spec.Path.Value, `"`)] = true
	}
	for _, w := range wantImports {
		if !imports[w] {
			t.Errorf("generated main lacks import %s", w)
		}
	}
	for _, f := range forbidImports {
		if imports[f] {
			t.Errorf("generated main imports forbidden %s", f)
		}
	}
	assertContainsAll(t, "generated main", string(source), wants...)
	assertNotContainsAny(t, "generated main", string(source), avoids...)
	var overlay struct{ Replace map[string]string }
	if json.Unmarshal(mustRead(t, filepath.Join(work, "overlay.json")), &overlay) != nil ||
		overlay.Replace[filepath.Join(pkgDir, mainDir, "main.go")] != filepath.Join(work, "main.go") || len(overlay.Replace) != 1 {
		t.Fatalf("overlay: %v", overlay.Replace)
	}
}

func checkDesktopDryRunPair(t *testing.T, pkg, platform, renderer, exe string, extraArgs, wants, avoids []string) {
	t.Helper()
	out := t.TempDir()
	for _, sub := range []string{"build", "run"} {
		plan, _ := assertCLI(t, 0, "", append([]string{sub, "--pkg", pkg, "--out", out, "--dry-run", "--platform", platform, "--renderer", renderer}, extraArgs...)...)
		assertContainsAll(t, sub+" plan", plan, wants...)
		assertNotContainsAny(t, sub+" plan", plan, avoids...)
		if strings.Contains(plan, "start "+exe) != (sub == "run") {
			t.Errorf("%s: start %s mismatch", sub, exe)
		}
		if entries, _ := os.ReadDir(out); len(entries) != 0 {
			t.Errorf("%s --dry-run wrote %d entries", sub, len(entries))
		}
	}
}

func TestDevAndroidDeviceDryRun(t *testing.T) {
	sdk, _ := fakeAndroidSDK(t)
	if runtime.GOOS != "windows" {
		log := fakeADB(t, sdk, "", nil, "", 1)
		defer func() {
			if calls := readLog(t, log); calls != "" {
				t.Errorf("dry run invoked adb:\n%s", calls)
			}
		}()
	}
	shot := filepath.Join(t.TempDir(), "phone screen.png")
	for _, serial := range []string{"", devUSB, devIP, devMDNS} {
		t.Run(serial, func(t *testing.T) {
			code, stdout, stderr := runDev(t, "--platform", "android-device", "--pkg", starterPkg, "--renderer", "native",
				"--device", serial, "--dry-run", "--logs", "--screenshot", shot, "--wait", "750ms")
			if code != 0 {
				t.Fatalf("exit %d: %s\n%s", code, stderr, stdout)
			}
			target := cmdflags.FirstNonEmpty(serial, "<phone-serial>")
			prefix, plan := "-s "+target+" ", planText(stdout)
			wantDevSteps(t, plan, "on android-device", "device pinned for this session: "+target,
				"sign the APK", filepath.Join("dist", "mobile", "android-device", "Starter.apk"),
				prefix+"shell am start -W -a", "android.intent.category.HOME", "wait 1.5s",
				prefix+"install -r --no-incremental", prefix+"logcat", prefix+"shell am start -W -n dev.gofastr.starter/.MainActivity",
				"wait 750ms", prefix+"exec-out screencap -p", "write "+shot)
			assertNotContainsAny(t, "plan", plan, "emu avd", "-list-avds", "boot the emulator", "emulator-5554", "uninstall", "force-stop", "pm clear")
			assertNotExists(t, shot)
		})
	}
}

func TestDevAndroidDevicePinErrors(t *testing.T) {
	for _, tc := range []struct{ name, listing, want, diagnostic string }{
		{"missing", "emulator-5554\tdevice\n", "", "no phone is attached"},
		{"unknown", "OTHER\tdevice\n", devUSB, "no attached phone has the adb serial"},
		{"multiple", "OTHER\tdevice\n" + devUSB + "\tdevice\n", "", "--device <serial>"},
		{"unauthorized", devUSB + "\tunauthorized\n", "", "Allow USB debugging"},
		{"offline", devIP + "\toffline\n", devIP, "adb connect " + devIP},
		{"unverified IP", devIP + "\tdevice\n", devIP, "could not verify"},
		{"unverified mDNS", devMDNS + "\tdevice\n", "", "could not verify"},
		{"emulator", "emulator-5554\tdevice\n", "emulator-5554", "is an emulator"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sdk, _ := fakeAndroidSDK(t)
			log := fakeADB(t, sdk, tc.listing, map[string]string{devUSB: "\n\nqcom\n", "OTHER": "\n\nqcom\n"}, "", 0)
			var out bytes.Buffer
			s := devSession{platform: "android-emu", phone: true, device: tc.want, out: &out}
			if err := s.pinTarget(&runner{ctx: t.Context(), out: &out}); err == nil || !strings.Contains(err.Error(), tc.diagnostic) || s.serial != "" {
				t.Fatalf("pinned %q, err %v, want %q", s.serial, err, tc.diagnostic)
			}
			assertNotContainsAny(t, "adb calls", readLog(t, log), "emu avd", "ro.product.model", " install ", "am start")
		})
	}
}

func TestDevAndroidDeviceRejectsUnverifiedPhone(t *testing.T) {
	advice := map[string]string{devUSB: "USB debugging", devIP: "adb connect " + devIP, devMDNS: "Wireless debugging"}
	for _, serial := range []string{devUSB, devIP, devMDNS} {
		for _, tc := range []struct {
			name  string
			props map[string]string
		}{{"exit 1", nil}, {"empty", map[string]string{serial: ""}}, {"single line", map[string]string{serial: "ranchu\n"}}, {"truncated hardware", map[string]string{serial: "\n\nran"}}} {
			t.Run(serial+"/"+tc.name, func(t *testing.T) {
				root, _ := fakeAndroidSDK(t)
				log := fakeADB(t, root, "emulator-5554\tdevice\n"+serial+"\tdevice\n", tc.props, "Success\n", 0)
				var out bytes.Buffer
				r := &runner{ctx: t.Context(), out: &out}
				s := devSession{ctx: r.ctx, out: r.out, platform: "android-emu", phone: true, device: serial, checkpoint: true}
				check := func(stage string, err error) {
					t.Helper()
					if err == nil || !strings.Contains(err.Error(), "unverified") || errors.Is(err, devwatch.ErrStopDev) {
						t.Errorf("%s: got %v", stage, err)
					}
				}
				err := s.pinTarget(r)
				check("pin", err)
				if s.serial != "" || err == nil || !strings.Contains(err.Error(), advice[serial]) || (serial == devUSB && strings.Contains(err.Error(), "Wireless")) {
					t.Errorf("pin/advice mismatch for %s: serial=%q err=%v", serial, s.serial, err)
				}
				s.sdk.adb, s.serial = filepath.Join(root, "platform-tools", "adb"), serial
				check("initial install", s.installAndroid(r.ctx, r, "Notes.apk"))
				s.launched = true
				check("reload", s.installAndroid(r.ctx, r, "Notes.apk"))
				calls := readLog(t, log)
				if strings.Count(calls, "-s "+serial+" shell "+devicekit.EmulatorProbe) != 3 {
					t.Errorf("expected 3 probes:\n%s", calls)
				}
				assertNotContainsAny(t, "adb calls", calls, "am start", " install ", "emu avd")
			})
		}
	}
}

func TestDevAndroidDeviceStalledProbe(t *testing.T) {
	root, _ := fakeAndroidSDK(t)
	listing, ready := devIP+"\tdevice\n"+devUSB+"\tdevice\n", map[string]string{devUSB: "\r\n\r\nqcom\r\n"}
	var out bytes.Buffer
	s := devSession{ctx: t.Context(), out: &out, platform: "android-emu", phone: true, device: devUSB, launched: true, checkpoint: true}
	ctx, cancel := context.WithTimeout(s.ctx, 7*time.Second)
	defer cancel()
	r := &runner{ctx: ctx, out: &out, env: []string{"FAKE_ADB_STALL_SERIAL=" + devIP}}
	log := fakeADB(t, root, listing, ready, "Success\n", 0)
	must(t, s.pinTarget(r))
	must(t, s.installAndroid(ctx, r, "Notes.apk"))
	if calls := readLog(t, log); strings.Contains(calls, devIP) || !strings.Contains(calls, "-s "+devUSB+" install ") {
		t.Fatalf("expected only pinned USB commands:\n%s", calls)
	}
	ctx, stop := context.WithTimeout(s.ctx, 7*time.Second)
	defer stop()
	r.ctx, r.env = ctx, []string{"FAKE_ADB_STALL_SERIAL=" + devUSB}
	log = fakeADB(t, root, listing, ready, "Success\n", 0)
	if err := s.installAndroid(ctx, r, "Notes.apk"); ctx.Err() != nil || err == nil || !strings.Contains(err.Error(), "unverified") || errors.Is(err, devwatch.ErrStopDev) {
		t.Fatalf("expected probe timeout, got %v (caller %v)", err, ctx.Err())
	}
	if calls := readLog(t, log); !strings.Contains(calls, devicekit.EmulatorProbe) || strings.Contains(calls, "am start") || strings.Contains(calls, " install ") {
		t.Fatalf("unexpected calls on timeout:\n%s", calls)
	}
}

func TestDevAndroidEmuPinsAttachedPhoneBySerial(t *testing.T) {
	sdk, _ := fakeAndroidSDK(t)
	log := fakeADB(t, sdk, "emulator-5554\tdevice\n"+devUSB+"\tdevice\n", nil, "", 0)
	var out bytes.Buffer
	s := devSession{platform: "android-emu", device: devUSB, out: &out, launched: true, checkpoint: true}
	r := &runner{ctx: t.Context(), out: &out}
	if err := s.pinTarget(r); err != nil || s.serial != devUSB || strings.Contains(readLog(t, log), "emu avd") {
		t.Fatalf("pin %q: %v\n%s", s.serial, err, readLog(t, log))
	}
	log = fakeADB(t, sdk, "emulator-5554\tdevice\n", nil, "", 0)
	if err := s.installAndroid(t.Context(), r, "Notes.apk"); err == nil || !strings.Contains(err.Error(), "not attached") || strings.TrimSpace(readLog(t, log)) != "devices" {
		t.Fatalf("disconnect: %v\n%s", err, readLog(t, log))
	}
}

func TestDevAndroidDeviceReload(t *testing.T) {
	for _, serial := range []string{devUSB, devIP, devMDNS} {
		t.Run(serial, func(t *testing.T) {
			sdk, _ := fakeAndroidSDK(t)
			listing := "emulator-5554\tdevice\n" + serial + "\tdevice\n"
			var out syncBuffer
			s := devSession{ctx: t.Context(), out: &out, a: app{ID: "dev.example.notes", Renderer: "native"},
				platform: "android-emu", phone: true, checkpoint: true, logs: true, screenshot: filepath.Join(t.TempDir(), "shot.png")}
			defer s.stopLogs()
			if serial != devUSB {
				listing += "OTHER\tdevice\n"
				s.device = serial
			}
			ready := map[string]string{serial: "\n\nqcom\n", "OTHER": "\n\nqcom\n"}
			log := fakeADB(t, sdk, listing, ready, "Success\n", 0)
			r := &runner{ctx: s.ctx, out: &out}
			if err := s.pinTarget(r); err != nil || s.serial != serial || !strings.Contains(out.String(), serial+" (Example Phone)") {
				t.Fatalf("pin %q: %v\n%s", s.serial, err, out.String())
			}
			install := func() {
				t.Helper()
				prev := strings.Count(out.String(), "GoLog: started")
				must(t, s.installAndroid(s.ctx, r, "Notes.apk"))
				for deadline := time.Now().Add(5 * time.Second); strings.Count(out.String(), "GoLog: started") == prev && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				}
				s.stopLogs()
				if readLog(t, s.screenshot) != fakeScreenshot(t) {
					t.Fatalf("screenshot mismatch")
				}
				if calls := readLog(t, log); strings.Contains(calls, "emu avd") || !strings.Contains(calls, "-s "+serial+" logcat ") || strings.Count(out.String(), "GoLog: started") != prev+1 {
					t.Fatalf("unexpected adb calls:\n%s", calls)
				}
			}
			install()
			if strings.Contains(readLog(t, log), "category.HOME") {
				t.Fatalf("checkpoint on first launch")
			}
			broken, want := "OTHER\tdevice\n", "no attached phone"
			if serial != devUSB {
				broken, want = listing, "unverified"
			}
			log = fakeADB(t, sdk, broken, nil, "", 0)
			if err := s.installAndroid(s.ctx, r, "Notes.apk"); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "save a change") {
				t.Fatalf("disconnect: %v", err)
			}
			assertNotContainsAny(t, "disconnect", readLog(t, log), "am start", " install ", "logcat", "screencap", "emu avd")
			log = fakeADB(t, sdk, listing, ready, "Success\n", 0)
			install()
			prefix := "-s " + serial + " "
			probe := prefix + "shell " + devicekit.EmulatorProbe
			wantDevSteps(t, readLog(t, log), probe, prefix+"shell am start -W -a", "android.intent.category.HOME", probe,
				prefix+"shell dumpsys package dev.example.notes", prefix+"install -r --no-incremental Notes.apk",
				prefix+"shell am start -W -n dev.example.notes/.MainActivity", prefix+"exec-out screencap -p")
		})
	}
}

func TestDevAndroidDeviceScreenshotDoesNotTriggerReload(t *testing.T) {
	dir := t.TempDir()
	shot := filepath.Join(dir, "Shot.png")
	output := shot
	if runtime.GOOS == "windows" {
		output = filepath.Join(dir, "shot.png")
	}
	set := devwatch.WatchSet{Dirs: []string{dir}, Files: []string{shot}, Screenshot: output}
	before := set.Fingerprint()
	mustWrite(t, shot, "png")
	if !devwatch.SameFingerprint(before, set.Fingerprint()) {
		t.Fatal("screenshot triggered rebuild")
	}
	mustWrite(t, filepath.Join(dir, "Shot.png.txt"), "edit")
	if devwatch.SameFingerprint(before, set.Fingerprint()) {
		t.Fatal("sibling edit did not trigger rebuild")
	}
}

func TestDevAndroidDeviceScreenshotSymlinkedWatchRoot(t *testing.T) {
	f := newEmbedFixture(t)
	link := filepath.Join(t.TempDir(), "link")
	must(t, os.Symlink(f.dir, link))
	set := devwatch.WatchSet{Dirs: []string{link}, Screenshot: f.rel("phone.png")}
	if got := set.IsScreenshot(filepath.Join(link, "Phone.png")); got != (runtime.GOOS == "windows") {
		t.Fatalf("case variant excluded = %t on %s", got, runtime.GOOS)
	}
	checkScreenshotReload(t, set, func() { f.write("app.go", "package embedprobe\n") })
}

func TestDevAndroidDeviceScreenshotLateEmbedParent(t *testing.T) {
	f := newEmbedFixture(t)
	shots := filepath.Join(t.TempDir(), "shots")
	must(t, os.Symlink(f.rel("static"), shots))
	f.write("static/phone.png", "asset")
	f.screenshot = filepath.Join(shots, "nested", "phone.png")
	set := f.set()
	if set.Covers(f.rel("static/nested/phone.png")) {
		t.Fatal("watch includes screenshot before parent exists")
	}
	checkScreenshotReload(t, set, func() { f.write("static/phone.png", "edited asset") })
}

func checkScreenshotReload(t *testing.T, set devwatch.WatchSet, edit func()) {
	t.Helper()
	var output bytes.Buffer
	iterations, edited := 0, false
	loop := devwatch.DevLoop{
		Now: time.Now, Scan: set.Fingerprint, Out: &output,
		Build: func(context.Context) error {
			iterations++
			if iterations > 2 || (iterations == 2 && !edited) {
				t.Fatalf("screenshot triggered iteration %d:\n%s", iterations, output.String())
			}
			testWriteFile(t, set.Screenshot, bytes.Repeat([]byte("png"), iterations), 0o600)
			return nil
		},
		Sleep: func(context.Context, time.Duration) error {
			if edited {
				return devwatch.ErrStopDev
			}
			edited = true
			edit()
			return nil
		},
	}
	if err := loop.Run(t.Context()); !errors.Is(err, devwatch.ErrStopDev) || iterations != 2 {
		t.Fatalf("err=%v iterations=%d\n%s", err, iterations, output.String())
	}
}

func TestDevAndroidDeviceScreenshotThroughDirectoryAlias(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		watchAlias, lateParent bool
	}{{"screenshot directory alias", false, false}, {"watched package alias", true, false}, {"parent created after startup", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEmbedFixture(t)
			deviceRoot, _ := fakeAndroidSDK(t)
			fakeADB(t, deviceRoot, "", nil, "", 0)
			sdk := androidSDK{adb: filepath.Join(deviceRoot, "platform-tools", "adb")}
			alias, appDir := filepath.Join(t.TempDir(), "alias"), f.dir
			target := appDir
			if tc.lateParent {
				target = filepath.Join(appDir, "static")
			}
			must(t, os.Symlink(target, alias))
			name := filepath.Join(alias, "phone.png")
			if tc.lateParent {
				name = filepath.Join(alias, "nested", "phone.png")
			}
			if tc.watchAlias {
				name, f.dir = filepath.Join(appDir, "phone.png"), alias
				t.Setenv("PWD", alias)
			}
			f.screenshot = name
			set := f.set()
			if tc.watchAlias && !slices.Contains(set.Dirs, alias) {
				t.Fatalf("go list dropped alias: %v", set.Dirs)
			}
			var out bytes.Buffer
			iterations, stop := 0, errors.New("watch test finished")
			loop := &devwatch.DevLoop{
				Now: time.Now, Scan: set.Fingerprint, Out: &out,
				Sleep: func(context.Context, time.Duration) error { return stop },
				Build: func(ctx context.Context) error {
					if iterations++; iterations > 1 {
						t.Fatal("screenshot through alias triggered rebuild")
					}
					if tc.lateParent {
						mustMkdir(t, filepath.Dir(name))
					}
					return screenshotAndroid(&runner{ctx: ctx, out: &out}, sdk, devUSB, name, 0)
				},
			}
			if err := loop.Run(t.Context()); !errors.Is(err, stop) {
				t.Fatal(err)
			}
			mustVal(os.Stat(name))(t)
			if f.changes(set, func() { f.write("static/phone.png", "unrelated embed") }) == "" {
				t.Fatal("editing unrelated file with screenshot name did not trigger rebuild")
			}
		})
	}
}

func TestDesktopPlatformFlags(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--platform", "windows"}, 1, "does not export Handle, Open, Bridge"},
		{[]string{"--platform", "linux", "--renderer", "webview"}, 1, "does not export Handle, Open, Bridge"},
		{[]string{"--platform", "windows", "--renderer", "native", "--url-scheme", "notes"}, 2, "--url-scheme applies only to phone platforms"},
		{[]string{"--platform", "linux", "--renderer", "native", "--device", "x"}, 2, "--device applies only to phone platforms"},
		{[]string{"--platform", "macos", "--renderer", "native", "--profile", "release"}, 2, "release builds for --platform macos are not supported yet"},
		{[]string{"--platform", "beos", "--renderer", "native"}, 2, "macos, windows, or linux"},
		{[]string{"--platform", "linux", "--renderer", "canvas"}, 2, "supports only --renderer native, webview or gpu"},
		{[]string{"--platform", "windows", "--renderer", "webview"}, 1, "does not export Handle, Open, Bridge"},
		{[]string{"--platform", "ios-sim", "--renderer", "gpu"}, 2, "--renderer gpu is for --platform macos, windows and linux"},
	} {
		assertCLI(t, c.code, c.want, append([]string{"build", "--pkg", "../../examples/notes/notesnative", "--out", t.TempDir(), "--dry-run"}, c.args...)...)
	}
}

func TestDesktopDefaultOutputDirectory(t *testing.T) {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	rel := addReleaseFlags(fs)
	must(t, fs.Parse(nil))
	a := app{ID: "dev.example.notes", Name: "Notes"}
	if _, dir, err := rel.resolve(releaseContext{sub: "build", platform: "windows"}, &a); err != nil || !strings.HasSuffix(filepath.ToSlash(dir), "dist/desktop/windows") {
		t.Fatalf("dir %q, err %v", dir, err)
	}
}

func TestMacOSBuildPlan(t *testing.T) {
	stdout, _ := assertCLI(t, 0, "", "build", "--pkg", "../../examples/notes/notesnative", "--out", t.TempDir(), "--dry-run", "--platform", "macos", "--renderer", "native")
	assertContainsAll(t, "plan", stdout, "bind -target=macos -macosversion=14.0", "/render/macos/macfilebind", "-module-name GofastrHost", "GofastrMac.swift", "codesign --force --sign -")
	checkSwiftHostOptimization(t, planText(stdout), "-O")
}

func TestMacOSWebBuildPlan(t *testing.T) {
	plan, _ := assertCLI(t, 0, "", "build", "--pkg", "../../examples/notes/notesmobile", "--out", t.TempDir(), "--dry-run", "--platform", "macos", "--renderer", "webview")
	assertContainsAll(t, "plan", plan, "bind -target=macos", "generate the Swift web host", "-framework WebKit", "codesign --force --sign -")
	assertNotContainsAny(t, "plan", plan, "GofastrMac.swift", "/render/macos/macfilebind")
}

func TestMacOSWebHostTemplate(t *testing.T) {
	a := mustVal(newApp("example.com/notes", "notes", "dev.example.notes", "Notes", "1.2.3"))(t)
	a.Renderer = "webview"
	host := filepath.Join(t.TempDir(), "App.swift")
	must(t, writeRendered("templates/macos/WebApp.swift.tmpl", host, a.forIOS()))
	assertContainsAll(t, "App.swift", mustReadStr(t, host), `appScheme = "gofastr"`, `appOrigin = "gofastr://app"`,
		a.Prefix+"Start(dataDir, appOrigin", a.Prefix+"Handle(", a.Prefix+"Open(", a.Prefix+"Bridge(", a.Prefix+"Stop(",
		"isInspectable = true", "runOpenPanelWith", "NSWorkspace.shared.open", "@main",
		"gofastrChrome", "fullSizeContentView", "titlebarAppearsTransparent", "--gfw-titlebar-leading", "performDrag(with:", "[data-gfw-motion]", "[data-gfw-overlay][data-gfw-open]")
	a.Debuggable = false
	must(t, writeRendered("templates/macos/WebApp.swift.tmpl", host, a.forIOS()))
	assertNotContainsAny(t, "non-debug App.swift", mustReadStr(t, host), "isInspectable", "GOFASTR_MOBILE_EVAL")
	assertContainsAll(t, "non-debug App.swift", mustReadStr(t, host), "gofastrChrome", "publishTitlebarInsets")
}

func TestMacOSHostTemplates(t *testing.T) {
	a := mustVal(newApp("example.com/notes", "notes", "dev.example.notes", "Notes", "1.2.3"))(t)
	dir := t.TempDir()
	host, plist := filepath.Join(dir, "App.swift"), filepath.Join(dir, "Info.plist")
	must(t, writeRendered("templates/macos/App.swift.tmpl", host, a))
	must(t, writeRendered("templates/macos/Info.plist.tmpl", plist, a))
	assertContainsAll(t, "App.swift", mustReadStr(t, host), a.Prefix+"Start", a.Prefix+"Command", "MacfilebindFinishMultiImport", "shouldTerminate", "GofastrMacRenderer", "@main")
	assertContainsAll(t, "Info.plist", mustReadStr(t, plist), "<string>dev.example.notes</string>", "<string>14.0</string>", "<string>1.2.3</string>")
}

func TestMacOSBuildRefusesOtherHosts(t *testing.T) {
	saved := macHostOS
	macHostOS = "linux"
	t.Cleanup(func() { macHostOS = saved })
	var out bytes.Buffer
	if _, err := buildMacOS(&runner{ctx: context.Background(), out: &out}, app{}, t.TempDir()); err == nil || !strings.Contains(err.Error(), "builds only on macOS") || out.Len() != 0 {
		t.Fatalf("refusal failed: err=%v out=%s", err, out.String())
	}
}

func TestMacOSSlice(t *testing.T) {
	xcf := filepath.Join(t.TempDir(), "Notes.xcframework")
	if _, err := macOSSlice(xcf, "Notes"); err == nil {
		t.Fatal("missing slice accepted")
	}
	first := filepath.Join(xcf, "macos-arm64_x86_64", "Notes.framework")
	mustMkdir(t, first)
	if slice, err := macOSSlice(xcf, "Notes"); err != nil || slice != filepath.Dir(first) {
		t.Fatalf("slice = %q, %v", slice, err)
	}
	mustMkdir(t, filepath.Join(xcf, "macos-arm64", "Notes.framework"))
	if _, err := macOSSlice(xcf, "Notes"); err == nil {
		t.Fatal("two slices accepted")
	}
}

func TestMacOSRunRefusesScreenshot(t *testing.T) {
	var out bytes.Buffer
	r := &runner{ctx: context.Background(), out: &out, dryRun: true}
	if err := runMacOS(r, app{Name: "Notes", Exe: "Notes"}, "Notes.app", runOpts{screenshot: "shot.png"}); err == nil || !strings.Contains(err.Error(), "--screenshot") || strings.Contains(out.String(), "open") {
		t.Fatalf("screenshot refusal: err=%v out=%s", err, out.String())
	}
	must(t, runMacOS(r, app{Name: "Notes", Exe: "Notes"}, "Notes.app", runOpts{}))
}

func TestGPUBuildPlan(t *testing.T) {
	for _, c := range []struct{ platform, artifact, env string }{
		{"macos", "Notesnative.app", "GOOS=darwin"},
		{"windows", "Notesnative.exe", "GOOS=windows"},
		{"linux", "Notesnative", "GOOS=linux CGO_ENABLED=0"},
	} {
		out := t.TempDir()
		plan, _ := assertCLI(t, 0, "", "build", "--pkg", "../../examples/notes/notesnative", "--out", out, "--dry-run", "--platform", c.platform, "--renderer", "gpu")
		assertContainsAll(t, c.platform+" plan", plan, "generate the GPU host", c.env, "go build -overlay", "examples/notes/notesnative/"+gpuMainDir, c.artifact)
		assertNotContainsAny(t, c.platform+" plan", plan, "gomobile", "swiftc")
		if c.platform == "linux" {
			assertNotContainsAny(t, "linux plan", plan, "-ldflags", "Notesnative.exe", "Notesnative.app")
		}
		if strings.Contains(plan, "codesign --force --sign -") != (c.platform == "macos") {
			t.Errorf("%s signing mismatch", c.platform)
		}
		if entries, _ := os.ReadDir(out); len(entries) != 0 {
			t.Errorf("%s --dry-run wrote %d entries", c.platform, len(entries))
		}
	}
}

func TestGPUHostSource(t *testing.T) {
	a := app{PkgPath: "example.com/notes/notesapp", Name: `Notes "Desk"`, ID: "com.example.notes", Exe: "Notesapp"}
	for _, platform := range []string{"macos", "windows", "linux"} {
		source := mustVal(gpuMainSource(a, platform))(t)
		mustVal(parser.ParseFile(token.NewFileSet(), "main.go", source, parser.AllErrors))(t)
		text := string(source)
		if !strings.Contains(text, "desktop.MainScreens") || !strings.Contains(text, `"Notes \"Desk\""`) || strings.Contains(text, "render/windows/manifest") != (platform == "windows") {
			t.Errorf("%s source:\n%s", platform, text)
		}
	}
}

func TestMacOSIcon(t *testing.T) {
	square, wide := filepath.Join(t.TempDir(), "icon.png"), filepath.Join(t.TempDir(), "wide.png")
	for path, size := range map[string]image.Point{square: {512, 512}, wide: {1024, 512}} {
		f := mustVal(os.Create(path))(t)
		must(t, png.Encode(f, image.NewNRGBA(image.Rectangle{Max: size})))
		f.Close()
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--platform", "windows", "--renderer", "gpu", "--icon", square}, "--icon applies only to --platform macos"},
		{[]string{"--platform", "macos", "--renderer", "gpu", "--icon", wide}, "is 1024x512; want a square PNG"},
		{[]string{"--platform", "macos", "--renderer", "gpu", "--icon", filepath.Join(t.TempDir(), "missing.png")}, "--icon"},
	} {
		assertCLI(t, 2, c.want, append([]string{"build", "--pkg", "../../cmd/gofastr-devices/devicesnative", "--out", t.TempDir(), "--dry-run"}, c.args...)...)
	}
	plan, _ := assertCLI(t, 0, "", "build", "--pkg", "../../cmd/gofastr-devices/devicesnative", "--out", t.TempDir(), "--dry-run", "--platform", "macos", "--renderer", "gpu", "--icon", square)
	assertContainsAll(t, "icon plan", plan, "sips -z 1024 1024 "+shellQuote(square), "icon_16x16.png", "iconutil -c icns", filepath.Join("Resources", "AppIcon.icns"))
	a := mustVal(newApp("example.com/devices", "devices", "dev.example.devices", "Devices", "1.0"))(t)
	a.Icon = square
	plist := filepath.Join(t.TempDir(), "Info.plist")
	must(t, writeRendered("templates/macos/Info.plist.tmpl", plist, a))
	assertContainsAll(t, "Info.plist", mustReadStr(t, plist), "<key>CFBundleIconFile</key>\n\t<string>AppIcon</string>")
}

func TestWindowsBuildDryRun(t *testing.T) {
	checkDesktopDryRunPair(t, "../../examples/notes/notesnative", "windows", "native", "Notesnative.exe", []string{"--name", "Notes"},
		[]string{"generate the Windows host", "GOOS=windows", "go build -overlay", "-ldflags=-H=windowsgui", "Notesnative.exe", "examples/notes/notesnative/" + windowsMainDir, "(dry run: nothing was executed)"}, nil)
}

func TestWindowsRunRefusesScreenshot(t *testing.T) {
	assertCLI(t, 1, "--screenshot is not supported for --platform windows", "run", "--pkg", "../../examples/notes/notesnative", "--out", t.TempDir(), "--dry-run",
		"--platform", "windows", "--renderer", "native", "--screenshot", filepath.Join(t.TempDir(), "shot.png"))
}

func TestWindowsHostSource(t *testing.T) {
	a := app{PkgPath: "example.com/notes/notesapp", Name: `Notes "Desk"`, ID: "com.example.notes", Exe: "Notesapp"}
	checkGeneratedHostMain(t, writeWindowsHost, a, windowsMainDir, false,
		[]string{a.PkgPath, "github.com/DonaldMurillo/gofastr-native/render/windows", "github.com/DonaldMurillo/gofastr-native/render/windows/manifest"}, nil,
		[]string{`Name:    "Notes \"Desk\""`, "Command: app.Command"}, []string{"Render", "NotificationAreaIcon"})
}

func TestWindowsNotificationAreaIconFlag(t *testing.T) {
	for _, tc := range []struct {
		sub, platform, renderer string
		want                    int
	}{
		{"build", "windows", "native", 0}, {"run", "windows", "native", 0}, {"build", "windows", "webview", 2},
		{"build", "windows", "gpu", 0}, {"run", "windows", "gpu", 0}, {"build", "linux", "native", 0}, {"run", "linux", "native", 0},
		{"build", "linux", "webview", 2}, {"build", "linux", "gpu", 2}, {"build", "macos", "gpu", 2}, {"build", "android-emu", "native", 2}, {"doctor", "windows", "native", 2},
	} {
		t.Run(tc.sub+"/"+tc.platform+"/"+tc.renderer, func(t *testing.T) {
			wantErr := ""
			if tc.want != 0 {
				wantErr = "--notification-area-icon requires"
			}
			assertCLI(t, tc.want, wantErr, tc.sub, "--platform", tc.platform, "--renderer", tc.renderer,
				"--pkg", "../../examples/notes/notesnative", "--notification-area-icon", "--dry-run")
		})
	}
	for _, enabled := range []bool{false, true} {
		args := []string{"--platform", "windows", "--renderer", "native", "--pkg", "../../examples/notes/notesnative"}
		if enabled {
			args = append(args, "--notification-area-icon")
		}
		a := resolveBuildApp(t, args...)
		if src, err := windowsMainSource(a); err != nil || bytes.Contains(src, []byte("NotificationAreaIcon: true,")) != enabled {
			t.Fatalf("windows host icon=%t: %v", enabled, err)
		}
		if src, err := linuxMainSource(a); err != nil || bytes.Contains(src, []byte("NotificationAreaIcon: true,")) != enabled {
			t.Fatalf("linux host icon=%t: %v", enabled, err)
		}
		for _, p := range []string{"windows", "linux", "macos"} {
			if src, err := gpuMainSource(a, p); err != nil || bytes.Contains(src, []byte("NotificationAreaIcon: true,")) != (enabled && p == "windows") {
				t.Fatalf("%s GPU host icon mismatch: %v", p, err)
			}
		}
	}
}

func TestWindowsWebViewBuildDryRun(t *testing.T) {
	checkDesktopDryRunPair(t, "../../examples/notes/notesmobile", "windows", "webview", "Notesmobile.exe", nil,
		[]string{"generate the WebView2 host", "GOOS=windows", "CGO_ENABLED=0", "go build -overlay", "-ldflags=-H=windowsgui", "Notesmobile.exe", "examples/notes/notesmobile/" + windowsMainDir, "(dry run: nothing was executed)"},
		[]string{"gomobile"})
}

func TestWindowsWebViewHostSource(t *testing.T) {
	a := app{PkgPath: "example.com/notes/notesmobile", Name: `Notes "Desk"`, ID: "com.example.notes", Exe: "Notesmobile", Renderer: "webview", Debuggable: true}
	checkGeneratedHostMain(t, writeWindowsHost, a, windowsMainDir, true,
		[]string{a.PkgPath, "github.com/DonaldMurillo/gofastr-native/render/webview2", "github.com/DonaldMurillo/gofastr-native/render/windows/manifest"}, nil,
		[]string{"webview2.Main(", `"Notes \"Desk\""`, `"com.example.notes"`, "DevTools: true", "app.Handle(", "app.Open(", "Bridge: app.Bridge"}, nil)
	a.Debuggable = false
	if rel, err := windowsWebMainSource(a); err != nil || !bytes.Contains(rel, []byte("DevTools: false")) || bytes.Contains(rel, []byte("DevTools: true")) {
		t.Errorf("non-dev build DevTools: %v\n%s", err, rel)
	}
}

func TestLinuxBuildDryRun(t *testing.T) {
	saved := linuxHostOS
	linuxHostOS = "linux"
	t.Cleanup(func() { linuxHostOS = saved })
	checkDesktopDryRunPair(t, "../../examples/notes/notesnative", "linux", "native", "Notesnative", []string{"--name", "Notes"},
		[]string{"generate the Linux host", "GOOS=linux CGO_ENABLED=0", "go build -overlay", "Notesnative", "examples/notes/notesnative/" + linuxMainDir, "(dry run: nothing was executed)"}, nil)
}

func TestLinuxRunRefuses(t *testing.T) {
	assertCLI(t, 1, "--screenshot is not supported for --platform linux", "run", "--pkg", "../../examples/notes/notesnative", "--out", t.TempDir(), "--dry-run",
		"--platform", "linux", "--renderer", "native", "--screenshot", filepath.Join(t.TempDir(), "shot.png"))
	saved := linuxHostOS
	linuxHostOS = "darwin"
	t.Cleanup(func() { linuxHostOS = saved })
	r := &runner{ctx: context.Background(), out: &bytes.Buffer{}}
	if err := runLinux(r, app{Exe: "Notes"}, "/out/Notes", runOpts{}); err == nil || !strings.Contains(err.Error(), "run needs a Linux computer") {
		t.Fatalf("non-Linux refusal: %v", err)
	}
	if err := runLinux(r, app{Exe: "Notes", Renderer: "gpu"}, "/out/Notes", runOpts{}); err == nil || !strings.Contains(err.Error(), "X11 display (or XWayland) and OpenGL") {
		t.Fatalf("non-Linux GPU refusal: %v", err)
	}
}

func TestLinuxGPURunDryRun(t *testing.T) {
	saved := linuxHostOS
	linuxHostOS = "darwin"
	t.Cleanup(func() { linuxHostOS = saved })
	plan, _ := assertCLI(t, 0, "", "run", "--pkg", "../../examples/notes/notesnative", "--out", t.TempDir(), "--dry-run", "--platform", "linux", "--renderer", "gpu")
	assertContainsAll(t, "plan", plan, "generate the GPU host", "GOOS=linux CGO_ENABLED=0", "start Notesnative")
	assertNotContainsAny(t, "plan", plan, "Linux host", linuxMainDir)
}

func TestLinuxHostSource(t *testing.T) {
	a := app{PkgPath: "example.com/notes/notesapp", Name: `Notes "Desk"`, ID: "com.example.notes", Exe: "Notesapp"}
	checkGeneratedHostMain(t, writeLinuxHost, a, linuxMainDir, false,
		[]string{a.PkgPath, "github.com/DonaldMurillo/gofastr-native/render/linux"}, nil,
		[]string{`Name:    "Notes \"Desk\""`, `ID:      "com.example.notes"`, "Command: app.Command"}, []string{"Render"})
}

func TestLinuxWebViewBuildDryRun(t *testing.T) {
	saved := linuxHostOS
	linuxHostOS = "linux"
	t.Cleanup(func() { linuxHostOS = saved })
	checkDesktopDryRunPair(t, "../../examples/notes/notesmobile", "linux", "webview", "Notesmobile", nil,
		[]string{"generate the WebKitGTK host", "GOOS=linux CGO_ENABLED=0", "go build -overlay", "Notesmobile", "examples/notes/notesmobile/" + linuxMainDir, "(dry run: nothing was executed)"},
		[]string{"gomobile"})
	linuxHostOS = "darwin"
	if err := runLinux(&runner{ctx: context.Background(), out: &bytes.Buffer{}}, app{Exe: "Notesmobile", Renderer: "webview"}, "/out/Notesmobile", runOpts{}); err == nil || !strings.Contains(err.Error(), "run needs a Linux computer with WebKitGTK 6.0") {
		t.Fatalf("non-Linux webview refusal: %v", err)
	}
}

func TestLinuxWebViewHostSource(t *testing.T) {
	a := app{PkgPath: "example.com/notes/notesmobile", Name: `Notes "Desk"`, ID: "com.example.notes", Exe: "Notesmobile", Renderer: "webview", Debuggable: true}
	checkGeneratedHostMain(t, writeLinuxHost, a, linuxMainDir, true,
		[]string{a.PkgPath, "github.com/DonaldMurillo/gofastr-native/render/webkitgtk"}, []string{"github.com/DonaldMurillo/gofastr-native/render/linux"},
		[]string{"webkitgtk.Main(", `"Notes \"Desk\""`, `"com.example.notes"`, "DevTools: true", "app.Handle(", "app.Open(", "Bridge: app.Bridge"}, nil)
	a.Debuggable = false
	if rel, err := linuxWebMainSource(a); err != nil || !bytes.Contains(rel, []byte("DevTools: false")) || bytes.Contains(rel, []byte("DevTools: true")) {
		t.Errorf("non-dev build DevTools: %v\n%s", err, rel)
	}
}

type embedFixture struct {
	t          *testing.T
	dir        string
	exclude    []string
	screenshot string
}

func newEmbedFixture(t *testing.T) *embedFixture {
	t.Helper()
	dir := mustVal(filepath.EvalSymlinks(t.TempDir()))(t)
	f := &embedFixture{t: t, dir: dir, exclude: []string{filepath.Join(dir, "static", "out")}}
	f.write("go.mod", "module embedprobe\n\ngo 1.22\n")
	f.write("app.go", "package embedprobe\n\nimport \"embed\"\n\n//go:embed assets/*.txt static \"all:web\"\nvar Assets embed.FS\n")
	for name, body := range map[string]string{"assets/a.txt": "a", "assets/b.txt": "b", "static/s.css": "body{}", "web/index.html": "<p>"} {
		f.write(name, body)
	}
	return f
}

func (f *embedFixture) write(name, content string) {
	f.t.Helper()
	mustWrite(f.t, f.rel(name), content)
}

func (f *embedFixture) remove(name string) {
	f.t.Helper()
	must(f.t, os.Remove(f.rel(name)))
}

func (f *embedFixture) rel(name string) string { return filepath.Join(f.dir, filepath.FromSlash(name)) }

func (f *embedFixture) set() devwatch.WatchSet {
	f.t.Helper()
	return mustVal(computeWatchSet(&runner{ctx: context.Background(), out: &bytes.Buffer{}, dir: f.dir}, []watchQuery{{dir: f.dir, pattern: "."}}, f.exclude, f.screenshot))(f.t)
}

func (f *embedFixture) changes(set devwatch.WatchSet, step func()) string {
	f.t.Helper()
	before := set.Fingerprint()
	step()
	return strings.Join(devwatch.ChangedPaths(before, set.Fingerprint(), 20), " ")
}

func TestWatchEmbedSeesAssetChangesWithoutARecompute(t *testing.T) {
	f := newEmbedFixture(t)
	set := f.set()
	if len(set.Embeds) != 3 {
		t.Fatalf("embed trees: %+v", set.Embeds)
	}
	for _, c := range []struct {
		name string
		step func()
		want string
	}{
		{"new matching file", func() { f.write("assets/c.txt", "c") }, "assets/c.txt"},
		{"removed file", func() { f.remove("assets/a.txt") }, "assets/a.txt (removed)"},
		{"new nested directory", func() { f.write("static/img/icons/x.svg", "<svg/>") }, "static/img/icons/x.svg"},
		{"edit existing asset", func() { f.write("static/s.css", "body{color:red}") }, "static/s.css"},
		{"hidden file under all:", func() { f.write("web/.well-known/x", "1") }, "web/.well-known/x"},
		{"unmatched in embed dir", func() { f.write("assets/notes.md", "x") }, ""},
		{"unmatched nested", func() { f.write("assets/sub/d.txt", "d") }, ""},
		{"hidden without all:", func() { f.write("static/.cache", "x") }, ""},
		{"underscore without all:", func() { f.write("static/_draft.css", "x") }, ""},
		{"editor temp", func() { f.write("static/s.css~", "x") }, ""},
		{"output dir", func() { f.write("static/out/app.apk", "x") }, ""},
		{"dist dir", func() { f.write("static/dist/bundle.js", "x") }, ""},
		{"outside embed root", func() { f.write("docs/readme.txt", "x") }, ""},
	} {
		got := f.changes(set, c.step)
		if (c.want == "" && got != "") || (c.want != "" && !strings.Contains(got, f.rel(c.want))) {
			t.Errorf("%s: poll saw %q, want %q", c.name, got, c.want)
		}
	}
}

func TestWatchEmbedDoesNotFollowSymlinks(t *testing.T) {
	f := newEmbedFixture(t)
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "secret.txt"), "x")
	if err := os.Symlink(outside, f.rel("static/linked")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), f.rel("assets/link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	set := f.set()
	for path := range set.Fingerprint() {
		if devwatch.PathWithin(outside, path) || strings.Contains(path, "linked") || strings.HasSuffix(path, "link.txt") {
			t.Errorf("fingerprint followed symlink: %s", path)
		}
	}
	if got := f.changes(set, func() {
		mustWrite(t, filepath.Join(outside, "secret.txt"), "changed")
		mustWrite(t, filepath.Join(outside, "new.txt"), "new")
	}); got != "" {
		t.Errorf("change behind symlink triggered: %s", got)
	}
}

func TestWatchEmbedRefreshKeepsAssetsAddedDuringTheBuild(t *testing.T) {
	f := newEmbedFixture(t)
	old := f.set()
	base := old.Fingerprint()
	f.write("assets/during.txt", "added while building")
	next := f.set()
	if next.Equal(old) {
		t.Fatal("refreshed set does not list new embedded file")
	}
	if changed := strings.Join(devwatch.ChangedPaths(devwatch.Rebase(base, old, next), next.Fingerprint(), 10), " "); !strings.Contains(changed, f.rel("assets/during.txt")) {
		t.Fatalf("asset added during build absorbed: %q", changed)
	}
	base, again := next.Fingerprint(), f.set()
	if !again.Equal(next) || !devwatch.SameFingerprint(devwatch.Rebase(base, next, again), again.Fingerprint()) {
		t.Fatal("unchanged refresh read as change")
	}
}

func TestEmbedTreeCovers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pkg")
	exclude := []string{filepath.Join(dir, "static", "out")}
	glob, _ := devwatch.NewEmbedTree(dir, "assets/*.txt")
	whole, _ := devwatch.NewEmbedTree(dir, "static")
	all, _ := devwatch.NewEmbedTree(dir, "all:web")
	for _, c := range []struct {
		tree devwatch.EmbedTree
		path string
		want bool
	}{
		{glob, "assets/a.txt", true}, {glob, "assets/.a.txt", true}, {glob, "assets/a.md", false}, {glob, "assets/sub/a.txt", false},
		{whole, "static/a/b/c.css", true}, {whole, "static/.hidden", false}, {whole, "static/_x/c.css", false},
		{whole, "static/out/app.apk", false}, {whole, "static/node_modules/x.js", false}, {whole, "static/c.css.swp", false},
		{all, "web/.well-known/x", true}, {all, "web/_next/x.js", true}, {all, "web/a.swp", false}, {whole, "other/c.css", false},
	} {
		if got := c.tree.Covers(filepath.Join(dir, filepath.FromSlash(c.path)), exclude); got != c.want {
			t.Errorf("%s covers %s = %v, want %v", c.tree.Pattern, c.path, got, c.want)
		}
	}
	for _, bad := range []string{"", "all:", "../x", "a/../b", "/abs", "a/[", "./a"} {
		if _, ok := devwatch.NewEmbedTree(dir, bad); ok {
			t.Errorf("newEmbedTree accepted %q", bad)
		}
	}
}

func TestDXCommandsAreReachable(t *testing.T) {
	for _, cmd := range []string{"init", "dev", "inspect"} {
		t.Run(cmd, func(t *testing.T) {
			if out, errOut := assertCLI(t, 0, "", cmd, "--help"); !strings.Contains(out+errOut, "gofastr-native "+cmd) {
				t.Fatalf("%s%s", out, errOut)
			}
		})
	}
}

func TestInitCLIDryRunDoesNotWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hello")
	out, _ := assertCLI(t, 0, "", "init", "--out", dir, "--dry-run")
	assertContainsAll(t, "init", out, "go.mod")
	assertNotExists(t, dir)
}

func TestDevGoCLIDryRun(t *testing.T) {
	out, _ := assertCLI(t, 0, "", "dev", "--platform", "go", "--pkg", starterPkg, "--dry-run")
	assertContainsAll(t, "dev go", out, "go vet", "go build", "No device is used.")
}

func TestDoctorDevicesFlagIsReachable(t *testing.T) {
	assertCLI(t, 2, "doctor --platform must be", "doctor", "--platform", "invalid", "--devices")
}
