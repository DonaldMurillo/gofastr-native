package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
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
			log := fakeADB(t, sdk, tc.listing, nil, "", 0)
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
				if png := readLog(t, s.screenshot); png != "\x89PNG\r\n\x1a\n" {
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
	set := watchSet{dirs: []string{dir}, files: []string{shot}, exclude: []string{output}}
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
