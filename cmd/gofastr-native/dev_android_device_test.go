package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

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
		_, rest, ok = strings.Cut(rest, step)
		if !ok {
			t.Fatalf("missing or out of order %q in:\n%s", step, text)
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
			target := firstNonEmpty(serial, "<phone-serial>")
			prefix := "-s " + target + " "
			plan := planText(stdout)
			wantDevSteps(t, plan, "on android-device", "device pinned for this session: "+target,
				"sign the APK", filepath.Join("dist", "mobile", "android-device", "Starter.apk"),
				prefix+"shell am start -W -a", "android.intent.category.HOME", "wait 1.5s",
				prefix+"install -r --no-incremental", prefix+"logcat", prefix+"shell am start -W -n dev.gofastr.starter/.MainActivity",
				"wait 750ms", prefix+"exec-out screencap -p", "write "+shot)
			for _, bad := range []string{"emu avd", "-list-avds", "boot the emulator", "emulator-5554", "uninstall", "force-stop", "pm clear"} {
				if strings.Contains(plan, bad) {
					t.Errorf("unexpected %q in plan:\n%s", bad, plan)
				}
			}
			if _, err := os.Stat(shot); !os.IsNotExist(err) {
				t.Fatalf("dry run wrote screenshot: %v", err)
			}
		})
	}
}

func TestDevAndroidDevicePinErrors(t *testing.T) {
	for _, tc := range []struct {
		name, listing, want, diagnostic string
	}{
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
			err := s.pinTarget(&runner{ctx: t.Context(), out: &out})
			if err == nil || !strings.Contains(err.Error(), tc.diagnostic) || s.serial != "" {
				t.Fatalf("pinned %q, error %v, want %q", s.serial, err, tc.diagnostic)
			}
			calls := readLog(t, log)
			for _, bad := range []string{"emu avd", "ro.product.model", " install ", "am start"} {
				if strings.Contains(calls, bad) {
					t.Fatalf("unexpected command %q:\n%s", bad, calls)
				}
			}
		})
	}
}

func TestDevAndroidDeviceRejectsUnverifiedPhone(t *testing.T) {
	for _, serial := range []string{devUSB, devIP, devMDNS} {
		for _, tc := range []struct {
			name  string
			props map[string]string
		}{
			{"exit 1", nil},
			{"empty", map[string]string{serial: ""}},
			{"single line", map[string]string{serial: "ranchu\n"}},
			{"truncated hardware", map[string]string{serial: "\n\nran"}},
		} {
			t.Run(serial+"/"+tc.name, func(t *testing.T) {
				root, _ := fakeAndroidSDK(t)
				log := fakeADB(t, root, "emulator-5554\tdevice\n"+serial+"\tdevice\n", tc.props, "Success\n", 0)
				var out bytes.Buffer
				r := &runner{ctx: t.Context(), out: &out}
				s := devSession{ctx: r.ctx, out: r.out, platform: "android-emu", phone: true, device: serial, checkpoint: true}
				check := func(stage string, err error) {
					t.Helper()
					if err == nil || !strings.Contains(err.Error(), "unverified") || errors.Is(err, errStopDev) {
						t.Errorf("%s: expected recoverable verification error, got %v", stage, err)
					}
				}
				err := s.pinTarget(r)
				check("pin", err)
				if s.serial != "" {
					t.Errorf("pinned %q", s.serial)
				}
				advice := map[string]string{devUSB: "USB debugging", devIP: "adb connect " + devIP, devMDNS: "Wireless debugging"}
				if err == nil || !strings.Contains(err.Error(), advice[serial]) || serial == devUSB && strings.Contains(err.Error(), "Wireless") {
					t.Errorf("unexpected recovery advice for %s: %v", serial, err)
				}
				// Simulate a previously verified serial losing its connection.
				s.sdk.adb, s.serial = filepath.Join(root, "platform-tools", "adb"), serial
				check("initial install", s.installAndroid(r.ctx, r, "Notes.apk"))
				s.launched = true
				check("reload", s.installAndroid(r.ctx, r, "Notes.apk"))
				calls := readLog(t, log)
				if strings.Count(calls, "-s "+serial+" shell "+devicekit.EmulatorProbe) != 3 ||
					strings.Contains(calls, "am start") || strings.Contains(calls, " install ") || strings.Contains(calls, "emu avd") {
					t.Errorf("expected only verification before HOME, install and launch:\n%s", calls)
				}
			})
		}
	}
}

func TestDevAndroidDeviceStalledProbe(t *testing.T) {
	root, _ := fakeAndroidSDK(t)
	listing := devIP + "\tdevice\n" + devUSB + "\tdevice\n"
	ready := map[string]string{devUSB: "\r\n\r\nqcom\r\n"}
	var out bytes.Buffer
	s := devSession{ctx: t.Context(), out: &out, platform: "android-emu", phone: true, device: devUSB, launched: true, checkpoint: true}
	ctx, cancel := context.WithTimeout(s.ctx, 7*time.Second)
	defer cancel()
	r := &runner{ctx: ctx, out: &out, env: []string{"FAKE_ADB_STALL_SERIAL=" + devIP}}
	log := fakeADB(t, root, listing, ready, "Success\n", 0)
	if err := s.pinTarget(r); err != nil {
		t.Fatalf("pin: %v\n%s", err, readLog(t, log))
	}
	if err := s.installAndroid(ctx, r, "Notes.apk"); err != nil {
		t.Fatalf("reload: %v\n%s", err, readLog(t, log))
	}
	if calls := readLog(t, log); strings.Contains(calls, devIP) || !strings.Contains(calls, "-s "+devUSB+" install ") {
		t.Fatalf("expected only pinned USB commands:\n%s", calls)
	}

	ctx, stop := context.WithTimeout(s.ctx, 7*time.Second)
	defer stop()
	r.ctx, r.env = ctx, []string{"FAKE_ADB_STALL_SERIAL=" + devUSB}
	log = fakeADB(t, root, listing, ready, "Success\n", 0)
	err := s.installAndroid(ctx, r, "Notes.apk")
	if ctx.Err() != nil || err == nil || !strings.Contains(err.Error(), "unverified") || errors.Is(err, errStopDev) {
		t.Fatalf("expected probe timeout before caller deadline, got %v (caller %v)", err, ctx.Err())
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
	err := s.installAndroid(t.Context(), r, "Notes.apk")
	if err == nil || !strings.Contains(err.Error(), "not attached") || strings.TrimSpace(readLog(t, log)) != "devices" {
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
				previous := strings.Count(out.String(), "GoLog: started")
				if err := s.installAndroid(s.ctx, r, "Notes.apk"); err != nil {
					t.Fatalf("install: %v\n%s", err, out.String())
				}
				deadline := time.Now().Add(5 * time.Second)
				for strings.Count(out.String(), "GoLog: started") == previous && time.Now().Before(deadline) {
					time.Sleep(10 * time.Millisecond)
				}
				s.stopLogs()
				if png := readLog(t, s.screenshot); png != fakeScreenshot(t) {
					t.Fatalf("screenshot %q", png)
				}
				calls := readLog(t, log)
				if strings.Contains(calls, "emu avd") || !strings.Contains(calls, "-s "+serial+" logcat ") || strings.Count(out.String(), "GoLog: started") != previous+1 {
					t.Fatalf("unexpected adb calls:\n%s", calls)
				}
			}
			install()
			if calls := readLog(t, log); strings.Contains(calls, "category.HOME") {
				t.Fatalf("checkpoint on first launch:\n%s", calls)
			}

			// The pinned target disappears or cannot be verified. A second
			// ready phone must never receive HOME or an install in its place.
			broken, want := "OTHER\tdevice\n", "no attached phone"
			if serial != devUSB {
				broken, want = listing, "unverified"
			}
			log = fakeADB(t, sdk, broken, nil, "", 0)
			err := s.installAndroid(s.ctx, r, "Notes.apk")
			if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "save a change") {
				t.Fatalf("disconnect: %v", err)
			}
			calls := readLog(t, log)
			for _, bad := range []string{"am start", " install ", "logcat", "screencap", "emu avd"} {
				if strings.Contains(calls, bad) {
					t.Fatalf("unexpected %q on disconnect:\n%s", bad, calls)
				}
			}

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
	set := watchSet{dirs: []string{dir}, files: []string{shot}, screenshot: output}
	before := set.fingerprint()
	if err := os.WriteFile(shot, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !sameFingerprint(before, set.fingerprint()) {
		t.Fatal("screenshot triggered a rebuild")
	}
	if err := os.WriteFile(filepath.Join(dir, "Shot.png.txt"), []byte("edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	if sameFingerprint(before, set.fingerprint()) {
		t.Fatal("a sibling file change did not trigger a rebuild")
	}
}

func TestDevAndroidDeviceScreenshotSymlinkedWatchRoot(t *testing.T) {
	f := newEmbedFixture(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(f.dir, link); err != nil {
		t.Fatal(err)
	}
	// Preserve the logical package path even on systems where go list
	// returns the physical directory.
	set := watchSet{dirs: []string{link}, screenshot: f.rel("phone.png")}
	if got := set.isScreenshot(filepath.Join(link, "Phone.png")); got != (runtime.GOOS == "windows") {
		t.Fatalf("case variant of screenshot through alias excluded = %t on %s", got, runtime.GOOS)
	}
	checkScreenshotReload(t, set, func() {
		f.write("app.go", "package embedprobe\n")
	})
}

func TestDevAndroidDeviceScreenshotLateEmbedParent(t *testing.T) {
	f := newEmbedFixture(t)
	shots := filepath.Join(t.TempDir(), "shots")
	if err := os.Symlink(f.rel("static"), shots); err != nil {
		t.Fatal(err)
	}
	// A different embedded file with the same name must stay watched.
	f.write("static/phone.png", "asset")
	f.screenshot = filepath.Join(shots, "nested", "phone.png")
	set := f.set()
	if set.covers(f.rel("static/nested/phone.png")) {
		t.Fatal("watch includes screenshot before its parent exists")
	}
	checkScreenshotReload(t, set, func() {
		f.write("static/phone.png", "edited asset")
	})
}

func checkScreenshotReload(t *testing.T, set watchSet, edit func()) {
	t.Helper()
	var output bytes.Buffer
	iterations := 0
	edited := false
	loop := devLoop{
		now: time.Now, scan: set.fingerprint, out: &output,
		build: func(context.Context) error {
			iterations++
			if iterations > 2 || iterations == 2 && !edited {
				t.Fatalf("screenshot triggered iteration %d:\n%s", iterations, output.String())
			}
			// The output parent may appear after the first watch snapshot.
			if err := os.MkdirAll(filepath.Dir(set.screenshot), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(set.screenshot, bytes.Repeat([]byte("png"), iterations), 0o600); err != nil {
				t.Fatal(err)
			}
			return nil
		},
		sleep: func(context.Context, time.Duration) error {
			if edited {
				return errStopDev
			}
			edited = true
			edit()
			return nil
		},
	}
	if err := loop.Run(t.Context()); !errors.Is(err, errStopDev) {
		t.Fatal(err)
	}
	if iterations != 2 {
		t.Fatalf("got %d iterations, want a second build after the edit:\n%s", iterations, output.String())
	}
}

func TestDevAndroidDeviceScreenshotThroughDirectoryAlias(t *testing.T) {
	for _, tc := range []struct {
		name       string
		watchAlias bool
		lateParent bool
	}{
		{name: "screenshot directory alias"},
		{name: "watched package alias", watchAlias: true},
		{name: "parent created after startup", lateParent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newEmbedFixture(t)
			deviceRoot, _ := fakeAndroidSDK(t)
			fakeADB(t, deviceRoot, "", nil, "", 0)
			sdk := androidSDK{adb: filepath.Join(deviceRoot, "platform-tools", "adb")}
			alias := filepath.Join(t.TempDir(), "alias")
			app := fixture.dir
			aliasTarget := app
			if tc.lateParent {
				aliasTarget = filepath.Join(app, "static")
			}
			if err := os.Symlink(aliasTarget, alias); err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(alias, "phone.png")
			if tc.lateParent {
				name = filepath.Join(alias, "nested", "phone.png")
			}
			if tc.watchAlias {
				name = filepath.Join(app, "phone.png")
				fixture.dir = alias
				t.Setenv("PWD", alias)
			}
			fixture.screenshot = name
			set := fixture.set()
			if tc.watchAlias && !slices.Contains(set.dirs, alias) {
				t.Fatalf("go list did not keep the watched alias: %v", set.dirs)
			}
			var output bytes.Buffer
			iterations := 0
			stop := errors.New("watch test finished")
			loop := &devLoop{
				now: time.Now, scan: set.fingerprint, out: &output,
				sleep: func(context.Context, time.Duration) error { return stop },
				build: func(ctx context.Context) error {
					iterations++
					if iterations > 1 {
						t.Fatal("screenshot through directory alias triggered a rebuild")
					}
					if tc.lateParent {
						if err := os.Mkdir(filepath.Dir(name), 0o700); err != nil {
							t.Fatal(err)
						}
					}
					r := &runner{ctx: ctx, out: &output}
					if err := screenshotAndroid(r, sdk, devUSB, name, 0); err != nil {
						t.Fatal(err)
					}
					return nil
				},
			}
			if err := loop.Run(t.Context()); !errors.Is(err, stop) {
				t.Fatal(err)
			}
			if _, err := os.Stat(name); err != nil {
				t.Fatal(err)
			}
			if got := fixture.changes(set, func() { fixture.write("static/phone.png", "unrelated embed") }); got == "" {
				t.Fatal("editing a different file with the screenshot name did not trigger a rebuild")
			}
		})
	}
}
