package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/androidcfg"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/devwatch"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/redact"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/report"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/sharecmd"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

const adbListing = "* daemon not running; starting now at tcp:5037\n* daemon started successfully\nList of devices attached\n" +
	"emulator-5554\tdevice\nR58M123\tunauthorized\nZY22\toffline\n" +
	"0123abcd\tno permissions (missing udev rules? user is in the plugdev group); see [http://developer.android.com/tools/device.html]\n" +
	"192.168.1.20:37099\tdevice\nadb-R58M456-AbCd._adb-tls-connect._tcp\tdevice\n\n"

func TestParseADBDeviceStates(t *testing.T) {
	want := []adbDevice{
		{serial: "emulator-5554", state: "device"},
		{serial: "R58M123", state: "unauthorized"},
		{serial: "ZY22", state: "offline"},
		{serial: "0123abcd", state: "no permissions (missing udev rules? user is in the plugdev group); see [http://developer.android.com/tools/device.html]"},
		{serial: "192.168.1.20:37099", state: "device", network: true},
		{serial: "adb-R58M456-AbCd._adb-tls-connect._tcp", state: "device", network: true},
	}
	if got := parseADBDeviceStates(adbListing); !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if ready := strings.Join(parseADBDevices(adbListing), ","); ready != "emulator-5554,192.168.1.20:37099,adb-R58M456-AbCd._adb-tls-connect._tcp" {
		t.Errorf("parseADBDevices = %s", ready)
	}
}

func TestPickAndroidPhone(t *testing.T) {
	phone, emu, unauth := adbDevice{serial: "R58M999", state: "device"}, adbDevice{serial: "emulator-5554", state: "device"}, adbDevice{serial: "R58M123", state: "unauthorized"}
	for _, tc := range []struct {
		name, want, serial string
		devices            []adbDevice
		errHas             []string
	}{
		{"only phone next to emulator", "", "R58M999", []adbDevice{emu, phone}, nil},
		{"wireless phone", "", "192.168.1.20:37099", []adbDevice{{serial: "192.168.1.20:37099", state: "device"}}, nil},
		{"exact serial", "ZX1", "ZX1", []adbDevice{phone, {serial: "ZX1", state: "device"}}, nil},
		{"nothing attached", "", "", nil, []string{"no phone is attached", "USB debugging", "adb pair"}},
		{"only emulator", "", "", []adbDevice{emu}, []string{"no phone is attached"}},
		{"two phones", "", "", []adbDevice{phone, {serial: "ZX1", state: "device"}}, []string{"2 phones are attached (R58M999, ZX1)", "--device"}},
		{"unauthorized", "", "", []adbDevice{unauth}, []string{"R58M123 is unauthorized", "Allow USB debugging"}},
		{"offline", "", "", []adbDevice{{serial: "ZY22", state: "offline"}}, []string{"ZY22 is offline", "reconnect"}},
		{"udev", "", "", []adbDevice{{serial: "0123abcd", state: "no permissions (missing udev rules?)"}}, []string{"udev rule", "plugdev"}},
		{"ready over unauthorized", "", "R58M999", []adbDevice{unauth, phone}, nil},
		{"emulator by serial", "emulator-5554", "", []adbDevice{emu}, []string{"is an emulator", "android-emu"}},
		{"unauthorized serial", "R58M123", "", []adbDevice{unauth}, []string{"Allow USB debugging"}},
		{"unknown serial", "NOPE", "", []adbDevice{phone}, []string{`"NOPE"`, "R58M999 (device)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pickAndroidPhone(tc.devices, tc.want)
			if tc.serial != "" {
				if err != nil || got != tc.serial {
					t.Fatalf("got %q %v, want %q", got, err, tc.serial)
				}
				return
			}
			if err == nil {
				t.Fatalf("got %q, want error", got)
			}
			assertContainsAll(t, tc.name, err.Error(), tc.errHas...)
		})
	}
}

func TestAndroidInstallHint(t *testing.T) {
	if h := androidInstallHint(map[string]bool{}, "dev.gofastr.notes", "R58M", "adb"); h != "" {
		t.Errorf("unexpected hint: %q", h)
	}
	assertContainsAll(t, "signing hint", androidInstallHint(map[string]bool{signingMismatch: true}, "dev.gofastr.notes", "R58M", "/opt/android sdk/adb"),
		"different signing key", "different --id", "deletes its data", "'/opt/android sdk/adb' -s R58M uninstall dev.gofastr.notes")
	for code, w := range map[string]string{
		"INSTALL_FAILED_VERSION_DOWNGRADE": "--build-number", "INSTALL_FAILED_NO_MATCHING_ABIS": "--abi",
		"INSTALL_FAILED_OLDER_SDK": "API 24", "INSTALL_FAILED_USER_RESTRICTED": "Install via USB", "INSTALL_FAILED_INSUFFICIENT_STORAGE": "storage",
	} {
		assertContainsAll(t, code, androidInstallHint(map[string]bool{code: true}, "x.y", "s", "adb"), w)
	}
	for _, code := range androidInstallFailures {
		if androidInstallHint(map[string]bool{code: true}, "x.y", "s", "adb") == "" {
			t.Errorf("%s has no hint", code)
		}
	}
}

func TestInstallFailureMarkerAcrossWrites(t *testing.T) {
	var sink bytes.Buffer
	m := &markerWriter{w: &sink, needles: androidInstallFailures}
	for _, c := range []string{"Performing Streamed Install\nadb: failed to install x.apk: Failure [INSTALL_FAILED_UPDA", "TE_INCOMPATIBLE: Existing package signatures do not match]\n"} {
		mustVal(m.Write([]byte(c)))(t)
	}
	if !m.found[signingMismatch] || !strings.Contains(sink.String(), "Streamed Install") {
		t.Fatalf("found %v sink %q", m.found, sink.String())
	}
}

func TestDoctorPhoneNeedsNoEmulator(t *testing.T) {
	sdk, _ := fakeAndroidSDK(t)
	must(t, os.Remove(filepath.Join(sdk, "emulator", projectfs.ExecutableName("emulator"))))
	if code, out, _ := runDoctor(t, "javac 17.0.9", doctorOptions{platform: "android-emu", goos: "linux"}); code != 1 || !strings.Contains(out, "[MISS] emulator") || !strings.Contains(out, "--platform android-device") {
		t.Fatalf("android-emu: %d\n%s", code, out)
	}
	probe := &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nemulator-5556\tdevice\nR58M999\tdevice\nZY22\tunauthorized\n", getprop: map[string]string{devUSB: "\n\nqcom\n"}}
	code, out := runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", phone: true, goos: "linux"})
	assertContainsAll(t, "phone doctor", out,
		"[info] emulator: not installed (not needed for --platform android-device)",
		"[info] device emulator-5556: emulator (not used by --platform android-device)",
		"[info] phone R58M999: ready", "[warn] phone ZY22: unauthorized", "Allow USB debugging",
		"[ok  ] an attached phone with USB debugging allowed: 1 ready")
	if code != 0 || strings.Contains(out, "AVD") {
		t.Fatalf("code %d\n%s", code, out)
	}
	probe = &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nZY22\tunauthorized\n"}
	if code, out = runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", phone: true, goos: "linux"}); code != 1 || !strings.Contains(out, "[MISS] an attached phone with USB debugging allowed: 0 ready") || !strings.Contains(out, "Developer options") {
		t.Fatalf("no phone: %d\n%s", code, out)
	}
}

func TestAndroidPhoneDiagnostics(t *testing.T) {
	fakeAndroidSDK(t)
	for _, tc := range []struct {
		name, listing, serial, fix string
		ready                      int
	}{
		{"missing", "List of devices attached\r\n\r\n", "", "USB debugging", 0},
		{"unauthorized", "List of devices attached\nR58M123\tunauthorized\n", "", "Allow USB debugging", 0},
		{"offline", "List of devices attached\r\nZY22\toffline\r\n", "", "reconnect the cable", 0},
		{"multiple", "List of devices attached\nR58M123\tdevice\nZY22\tdevice\n", "", "--device <serial>", 2},
		{"unknown serial", "List of devices attached\nR58M123\tdevice\n", "ZY22", "--device <serial>", 1},
		{"unverified TCP device", "List of devices attached\nlocalhost:5555\tdevice\n", "", "adb connect localhost:5555", 0},
		{"unverified mDNS device", "List of devices attached\nadb-R58M456-AbCd._adb-tls-connect._tcp\tdevice\n", "", "Toggle Wireless debugging", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &doctorProbe{javac: "javac 17.0.9", adb: tc.listing, getprop: map[string]string{"R58M123": "\n\nqcom\n", "ZY22": "\n\nqcom\n"}}
			devices := parseADBDeviceStates(tc.listing)
			markVirtualDevices(devices, tc.serial, "adb", probe.run)
			if serial, err := pickAndroidPhone(devices, tc.serial); serial != "" || err == nil || !strings.Contains(err.Error(), tc.fix) {
				t.Fatalf("got %q %v, want %q", serial, err, tc.fix)
			}
			code, out := runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", phone: true})
			if (code == 0) != (tc.ready > 0) || !strings.Contains(out, fmt.Sprintf("%d ready", tc.ready)) || (tc.serial == "" && !strings.Contains(out, tc.fix)) {
				t.Fatalf("exit %d\n%s", code, out)
			}
			for _, c := range probe.calls {
				if strings.HasPrefix(c, "emulator") {
					t.Fatalf("ran %q", c)
				}
			}
		})
	}
}

func TestDoctorPhoneSDKAdvice(t *testing.T) {
	t.Setenv("ANDROID_HOME", t.TempDir())
	t.Setenv("ANDROID_SDK_ROOT", "")
	if code, out, _ := runDoctor(t, "", doctorOptions{platform: "android-emu", phone: true}); code != 1 || !strings.Contains(out, "platform-tools") || strings.Contains(strings.ToLower(out), "emulator") || strings.Contains(out, "system-images") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestDoctorDevicesWarnsAboutUnusableDevices(t *testing.T) {
	fakeAndroidSDK(t)
	probe := &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nR58M999\tdevice\nZY22\toffline\n", getprop: map[string]string{devUSB: "\n\nqcom\n"}}
	if code, out := runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", devices: true, goos: "linux"}); code != 0 || !strings.Contains(out, "[info] device R58M999: attached") || !strings.Contains(out, "[warn] device ZY22: offline") {
		t.Fatalf("code %d\n%s", code, out)
	}
}

func TestAndroidDeviceReusesPreviousDebugKey(t *testing.T) {
	module, _, _ := fixtureModule(t, "module example.com/phone\n\ngo 1.27.4\n", "package fixture\nfunc Start() {}\nfunc Stop() {}\nfunc Handle() {}\nfunc Open() {}\nfunc Bridge() {}\n")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, platform := range []string{"android-emu", "android-device"} {
		key := filepath.Join(module, "dist", "mobile", platform, "work", "debug.keystore")
		mustWrite(t, key, "original")
		for _, sub := range []string{"build", "run", "dev"} {
			t.Run(platform+"/"+sub, func(t *testing.T) {
				out, _ := assertCLI(t, 0, "", sub, "--platform", "android-device", "--pkg", "./fixture", "--dry-run")
				plan := planText(out)
				assertContainsAll(t, "plan", plan, "--ks "+key+" ", filepath.Join("dist", "mobile", "android-device", "Fixture.apk"))
				assertNotContainsAny(t, "plan", plan, "-genkeypair")
				if mustReadStr(t, key) != "original" {
					t.Fatal("key changed")
				}
			})
		}
	}
}

func TestAndroidDevicePlatform(t *testing.T) {
	t.Run("release output and report", func(t *testing.T) {
		a := notesApp(t)
		f := addReleaseFlagsForTest(t, "--profile", "release", "--build-number", "9", "--keystore", "k.jks", "--key-alias", "upload", "--keystore-pass-env", "X_PASS")
		o, dir, err := f.resolve(releaseContext{sub: "build", platform: "android-device", dryRun: true}, &a)
		must(t, err)
		if rep := newReleaseReport(a, o.androidPlatform()); filepath.Base(dir) != "android-device-release" || rep.Platform != "android-device" || len(rep.ABIs) != 2 {
			t.Fatalf("%q %q %v", dir, rep.Platform, rep.ABIs)
		}
	})
	t.Run("run dry run never boots an emulator", func(t *testing.T) {
		stdout, _ := assertCLI(t, 0, "", "run", "--platform", "android-device", "--pkg", notesPkg, "--id", "dev.gofastr.notes", "--name", "Notes", "--dry-run")
		plan := planText(stdout)
		assertContainsAll(t, "run plan", plan, "bind -target=android/arm64,android/amd64", "apksigner sign", "adb devices", filepath.Join("dist", "mobile", "android-device", "Notesmobile.apk"), "-s <phone-serial> install -r", "dev.gofastr.notes/.MainActivity", "stays installed")
		assertNotContainsAny(t, "run plan", plan, filepath.Join("dist", "mobile", "android-emu", "Notesmobile.apk"), "-list-avds", "boot the emulator", "emulator-5554", "uninstall")
	})
	t.Run("dev dry run pins a phone", func(t *testing.T) {
		stdout, _ := assertCLI(t, 0, "", "dev", "--platform", "android-device", "--device", "R58M999", "--pkg", starterPkg, "--renderer", "native", "--out", filepath.Join(t.TempDir(), "phone builds"), "--dry-run")
		plan := planText(stdout)
		assertContainsAll(t, "dev plan", plan, "on android-device", "phone builds", "device pinned for this session: R58M999", "-s R58M999 install -r")
		assertNotContainsAny(t, "dev plan", plan, "-list-avds")
	})
	t.Run("help and errors name it", func(t *testing.T) {
		_, stdout, _ := runCLI(t)
		assertContainsAll(t, "help", stdout, "android-device (the same APK")
		assertCLI(t, 2, "android-device", "run", "--platform", "android-phone", "--pkg", notesPkg)
	})
}

func TestLooksLikeEmulator(t *testing.T) {
	for out, want := range map[string]bool{
		"1\n\nranchu\n": true, "\r\n1\r\ngoldfish\r\n": true, "\n\nvbox86\n": true, "\n\ncutf_cvm\n": true,
		"\n\nqcom\n": false, "1\n\nqcom\n": true, "0\n0\nexynos\n": false, "": false, "\n\n1\n": false,
	} {
		if got := devicekit.LooksLikeEmulator(out); got != want {
			t.Errorf("LooksLikeEmulator(%q) = %v", out, got)
		}
	}
}

func TestTCPEmulatorIsNotAPhone(t *testing.T) {
	devices := parseADBDeviceStates("List of devices attached\nlocalhost:5555\tdevice\nR58M999\tdevice\nZY22\toffline\n")
	var asked []string
	markVirtualDevices(devices, "", "adb", func(_ string, args ...string) (string, error) {
		asked = append(asked, args[1])
		if args[1] == "localhost:5555" {
			return "1\n\nranchu\n", nil
		}
		return "\n\nqcom\n", nil
	})
	if strings.Join(asked, ",") != "localhost:5555,R58M999" || !devices[0].emulator() || devices[1].emulator() {
		t.Fatalf("asked=%v devices=%+v", asked, devices)
	}
	if got, err := pickAndroidPhone(devices, ""); err != nil || got != "R58M999" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := pickAndroidPhone(devices, "localhost:5555"); err == nil || !strings.Contains(err.Error(), "is an emulator") {
		t.Fatalf("TCP emu: %v", err)
	}
	if fix := androidStateFix(adbDevice{serial: "emulator-5554", state: "offline"}); !strings.Contains(fix, "booting") || strings.Contains(fix, "cable") {
		t.Errorf("fix: %s", fix)
	}
}

func TestDoctorClassifiesDevices(t *testing.T) {
	fakeAndroidSDK(t)
	check := func(adb string, gp map[string]string, opts doctorOptions, wantCode int, has, lacks []string) {
		t.Helper()
		code, out := runDoctorProbe(t, &doctorProbe{javac: "javac 17.0.9", adb: adb, getprop: gp}, opts)
		if code != wantCode {
			t.Fatalf("code %d want %d\n%s", code, wantCode, out)
		}
		assertContainsAll(t, "doctor", out, has...)
		assertNotContainsAny(t, "doctor", out, lacks...)
	}
	check("List of devices attached\nemulator-5554\toffline\n", map[string]string{}, doctorOptions{platform: "android-emu", devices: true, goos: "linux"}, 0,
		[]string{"[info] device emulator-5554: booting (offline)"}, []string{"[warn] device"})
	check("List of devices attached\nlocalhost:5555\tdevice\n", map[string]string{"localhost:5555": "1\n\nranchu\n"}, doctorOptions{platform: "android-emu", phone: true, goos: "linux"}, 1,
		[]string{"[info] device localhost:5555: emulator", "0 ready"}, nil)
	check("List of devices attached\nlocalhost:5555\tdevice\n192.168.1.9:5555\toffline\n", map[string]string{"localhost:5555": "1\n\nranchu\n"}, doctorOptions{platform: "android-emu", devices: true, goos: "linux"}, 0,
		[]string{"[info] device localhost:5555: booting", "[warn] device 192.168.1.9:5555: offline", "an emulator, or a phone over Wi-Fi"}, []string{"localhost:5555: attached"})
}

func TestOfflineTCPDeviceAdviceQuotesTheSerial(t *testing.T) {
	assertContainsAll(t, "fix", androidStateFix(adbDevice{serial: "[fe80::1%wlan0]:5555", state: "offline"}),
		"adb disconnect '[fe80::1%wlan0]:5555'", "adb connect '[fe80::1%wlan0]:5555'")
}

func fakeScreenshot(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	must(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 2))))
	return buf.String()
}

func fakeADB(t *testing.T, sdk, devices string, getprop map[string]string, install string, installExit int) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake adb is a shell script")
	}
	dir := t.TempDir()
	write := func(name, body string) string { p := filepath.Join(dir, name); mustWrite(t, p, body); return p }
	log := filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\n" +
		"if [ \"$1\" = devices ]; then cat '" + write("devices", "List of devices attached\n"+devices) + "'; exit 0; fi\n" +
		"if [ \"$3\" = emu ]; then printf 'emulator-local\\r\\nOK\\r\\n'; exit 0; fi\n" +
		"if [ \"$3\" = shell ] && [ \"$4\" = '" + devicekit.EmulatorProbe + "' ]; then\n" +
		"  if [ \"$2\" = \"$FAKE_ADB_STALL_SERIAL\" ]; then exec sleep 30; fi\n  case \"$2\" in\n"
	i := 0
	for serial, out := range getprop {
		i++
		script += "  '" + serial + "') cat '" + write("getprop"+string(rune('0'+i)), out) + "'; exit 0;;\n"
	}
	script += "  esac\n  exit 1\nfi\n" +
		"if [ \"$4\" = getprop ] && [ \"$5\" = ro.product.model ]; then echo 'Example Phone'; exit 0; fi\n" +
		"if [ \"$3\" = exec-out ]; then cat '" + write("capture", fakeScreenshot(t)) + "'; exit 0; fi\n" +
		"if [ \"$3\" = logcat ]; then echo 'GoLog: started'; exit 0; fi\n" +
		"if [ \"$3\" = install ]; then cat '" + write("install", install) + "'; exit " + string(rune('0'+installExit)) + "; fi\nexit 0\n"
	testWriteFile(t, filepath.Join(sdk, "platform-tools", "adb"), []byte(script), 0o700)
	return log
}

func readLog(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestAndroidDeviceCorruptScreenshot(t *testing.T) {
	root, _ := fakeAndroidSDK(t)
	log := fakeADB(t, root, "", nil, "", 0)
	sdk := androidSDK{adb: filepath.Join(root, "platform-tools", "adb")}
	r, shot, prev := &runner{ctx: t.Context(), out: &bytes.Buffer{}}, filepath.Join(t.TempDir(), "screen.png"), fakeScreenshot(t)
	mustWrite(t, shot, prev)
	for name, data := range map[string]string{"closed": "error: closed", "truncated": prev[:len(prev)-1]} {
		t.Run(name, func(t *testing.T) {
			mustWrite(t, filepath.Join(filepath.Dir(log), "capture"), data)
			if err := screenshotAndroid(r, sdk, devUSB, shot, 0); err == nil || !strings.Contains(err.Error(), "PNG") {
				t.Errorf("want PNG error, got %v", err)
			}
			if readLog(t, shot) != prev {
				t.Error("corrupt capture replaced previous")
			}
		})
	}
}

func TestAndroidDeviceFailedProbe(t *testing.T) {
	for _, serial := range []string{devUSB, devIP, devMDNS} {
		listing := serial + "\tdevice\n"
		checkCalls := func(t *testing.T, calls string) {
			t.Helper()
			if !strings.Contains(calls, "-s "+serial+" shell "+devicekit.EmulatorProbe) || strings.Contains(calls, " install ") || strings.Contains(calls, "am start") {
				t.Errorf("unexpected calls:\n%s", calls)
			}
		}
		t.Run(serial+"/doctor", func(t *testing.T) {
			fakeAndroidSDK(t)
			probe := &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\n" + listing}
			code, out := runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", phone: true})
			checkCalls(t, strings.Join(probe.calls, "\n"))
			if code != 1 || !strings.Contains(out, serial+": unverified") || !strings.Contains(out, "0 ready") {
				t.Errorf("exit %d\n%s", code, out)
			}
		})
		t.Run(serial+"/run", func(t *testing.T) {
			sdk, _ := fakeAndroidSDK(t)
			log := fakeADB(t, sdk, listing, nil, "Success\n", 0)
			err := runAndroid(&runner{ctx: context.Background(), out: &bytes.Buffer{}}, app{ID: "dev.example.notes"}, "Notes.apk", runOpts{phone: true, device: serial})
			checkCalls(t, readLog(t, log))
			var lookup *deviceLookupError
			if !errors.As(err, &lookup) || !strings.Contains(err.Error(), serial+" is unverified") {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestRunAndroidWithAFakeADB(t *testing.T) {
	a, apk, phone := app{ID: "dev.example.notes", Renderer: "native"}, filepath.Join(t.TempDir(), "Notes.apk"), "\n\nqcom\n"
	setup := func(t *testing.T, devs string, gp map[string]string, inst string, exit int) (string, string, *runner, *bytes.Buffer) {
		sdk, _ := fakeAndroidSDK(t)
		var out bytes.Buffer
		return sdk, fakeADB(t, sdk, devs, gp, inst, exit), &runner{ctx: context.Background(), out: &out}, &out
	}

	t.Run("a TCP emulator is not a phone", func(t *testing.T) {
		_, log, r, out := setup(t, "localhost:5555\tdevice\nR58M\tdevice\n", map[string]string{"localhost:5555": "1\n\nranchu\n", "R58M": phone}, "Success\n", 0)
		if err := runAndroid(r, a, apk, runOpts{phone: true}); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if calls := readLog(t, log); !strings.Contains(calls, "-s R58M install") || strings.Contains(calls, "-s localhost:5555 install") {
			t.Fatalf("calls:\n%s", calls)
		}
	})
	t.Run("an unusable phone is a lookup error and nothing is installed", func(t *testing.T) {
		_, log, r, _ := setup(t, "R58M\tunauthorized\n", nil, "", 0)
		err := runAndroid(r, a, apk, runOpts{phone: true})
		var lookup *deviceLookupError
		if !errors.As(err, &lookup) || !strings.Contains(err.Error(), "Allow USB debugging") || strings.Contains(readLog(t, log), "install") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("an install failure from adb gets its hint", func(t *testing.T) {
		_, _, r, _ := setup(t, "R58M\tdevice\n", map[string]string{"R58M": phone}, "Performing Streamed Install\nadb: failed to install Notes.apk: Failure [INSTALL_FAILED_VERSION_DOWNGRADE: Downgrade detected]\n", 1)
		if err := runAndroid(r, a, apk, runOpts{phone: true}); err == nil || !strings.Contains(err.Error(), "pass a higher --build-number") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("a signature conflict never removes the installed app", func(t *testing.T) {
		_, log, r, _ := setup(t, "R58M\tdevice\n", map[string]string{"R58M": phone}, "Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: signatures do not match]\n", 1)
		err := runAndroid(r, a, apk, runOpts{phone: true})
		if err == nil {
			t.Fatal("want error")
		}
		assertContainsAll(t, "sig err", err.Error(), "different signing key", "different --id", "uninstall it yourself", "deletes its data", "-s R58M uninstall dev.example.notes")
		if calls := readLog(t, log); strings.Count(calls, " install ") != 1 || strings.Contains(calls, "uninstall") || strings.Contains(calls, "am start") {
			t.Fatalf("calls:\n%s", calls)
		}
	})
	t.Run("a running AVD name beginning with emulator-", func(t *testing.T) {
		sdk, log, r, _ := setup(t, "emulator-5554\tdevice\n", nil, "", 0)
		if s, err := androidDevice(r, androidSDK{adb: filepath.Join(sdk, "platform-tools", "adb")}, "emulator-local", false); err != nil || s != "emulator-5554" || !strings.Contains(readLog(t, log), "-s emulator-5554 emu avd name") {
			t.Fatalf("%q %v", s, err)
		}
	})
	t.Run("a named emulator that is not ready", func(t *testing.T) {
		sdk, _, r, _ := setup(t, "emulator-5554\toffline\n", nil, "", 0)
		if _, err := androidDevice(r, androidSDK{adb: filepath.Join(sdk, "platform-tools", "adb")}, "emulator-5554", false); err == nil || !strings.Contains(err.Error(), "device emulator-5554 is offline: the emulator is still booting") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("an unusable phone is named when an emulator starts instead", func(t *testing.T) {
		sdk, _, r, out := setup(t, "R58M\tunauthorized\n", nil, "", 0)
		_, _ = androidDevice(r, androidSDK{adb: filepath.Join(sdk, "platform-tools", "adb"), emulator: filepath.Join(sdk, "emulator", "emulator")}, "", false)
		assertContainsAll(t, "note", out.String(), "note: phone R58M is unauthorized and cannot be used, so an emulator starts instead")
	})
	t.Run("the chosen device is named when several are attached", func(t *testing.T) {
		sdk, _, r, out := setup(t, "emulator-5554\tdevice\nR58M\tdevice\n", nil, "", 0)
		if s, err := androidDevice(r, androidSDK{adb: filepath.Join(sdk, "platform-tools", "adb")}, "", false); err != nil || s != "emulator-5554" || !strings.Contains(out.String(), "using emulator-5554; also attached: R58M (choose with --device)") {
			t.Fatalf("%q %v\n%s", s, err, out)
		}
	})
}

func TestDevInstallAndroidFailures(t *testing.T) {
	session := func(out *bytes.Buffer) *devSession {
		return &devSession{ctx: context.Background(), out: out, a: app{ID: "dev.example.notes", Renderer: "native"}, platform: "android-emu", phone: true, serial: "R58M", sdk: mustVal(findAndroidSDK(false))(t)}
	}
	apk := filepath.Join(t.TempDir(), "Notes.apk")
	t.Run("lookup", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		fakeADB(t, sdk, "R58M\tunauthorized\n", nil, "", 0)
		var out bytes.Buffer
		err := session(&out).installAndroid(context.Background(), &runner{ctx: context.Background(), out: &out}, apk)
		if err == nil {
			t.Fatal("want err")
		}
		assertContainsAll(t, "lookup", err.Error(), "nothing was installed", "Reconnect the device")
	})
	t.Run("signing mismatch", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		log := fakeADB(t, sdk, "R58M\tdevice\n", map[string]string{"R58M": "\n\nqcom\n"}, "Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: signatures do not match]\n", 1)
		var out bytes.Buffer
		s := session(&out)
		s.launched = true
		err := s.installAndroid(context.Background(), &runner{ctx: context.Background(), out: &out}, apk)
		if !errors.Is(err, devwatch.ErrStopDev) {
			t.Fatalf("err %v", err)
		}
		assertContainsAll(t, "sig", err.Error(), signingMismatch, "original signing key", "different --id", "deletes its data", "-s R58M uninstall dev.example.notes")
		if calls := readLog(t, log); strings.Contains(calls, "uninstall") || strings.Contains(calls, "am start") || strings.Count(calls, " install ") != 1 {
			t.Errorf("calls:\n%s", calls)
		}
	})
}

func TestAndroidDeviceBuildNamesItsDoctor(t *testing.T) {
	t.Setenv("ANDROID_HOME", t.TempDir())
	t.Setenv("ANDROID_SDK_ROOT", "")
	for platform, want := range map[string]string{"android-device": "doctor --platform android-device", "android-emu": "doctor --platform android-emu"} {
		assertCLI(t, 1, want, "build", "--platform", platform, "--pkg", notesPkg, "--out", t.TempDir())
	}
}

func TestAndroidUSBReceiverPermissionManifest(t *testing.T) {
	t.Parallel()
	a := nativeApp(t).forAndroid(34)
	perm := a.ID + ".GOFASTR_USB_PERMISSION"
	for _, tc := range []struct {
		name, renderer string
		usb, want      bool
	}{{"native with USB", "native", true, true}, {"native without USB", "native", false, false}, {"WebView with USB", "webview", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			a.Renderer, a.Extensions = tc.renderer, nil
			if tc.usb {
				a.Extensions = []compiledExtension{{manifest: extension.Manifest{Name: "gofastr.usb/v1", Android: &extension.Android{Factory: "GofastrUSB"}}}}
			}
			manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
			wellFormed(t, "Android manifest", manifest)
			decl, use := `<permission android:name="`+perm+`" android:protectionLevel="signature" />`, `<uses-permission android:name="`+perm+`" />`
			if tc.want {
				if bytes.Count(manifest, []byte(decl)) != 1 || bytes.Count(manifest, []byte(use)) != 1 {
					t.Fatalf("expected 1 decl+use for %s", perm)
				}
			} else if bytes.Contains(manifest, []byte(perm)) {
				t.Fatalf("unexpected %s", perm)
			}
		})
	}
}

func writeGoStubs(t *testing.T, dir string, sources []string) []string {
	t.Helper()
	for _, chunk := range strings.Split(strings.ReplaceAll(readTestdata(t, "androidstubs.txt"), "\r\n", "\n"), "\n--- ")[1:] {
		if name, body, _ := strings.Cut(chunk, "\n"); strings.HasPrefix(name, "go/") {
			p := filepath.Join(dir, filepath.FromSlash(name))
			must(t, writeSource(p, []byte(body)))
			sources = append(sources, p)
		}
	}
	return sources
}

func androidHostSources(t *testing.T, a *app) (string, []string) {
	t.Helper()
	r, dir := &runner{ctx: context.Background(), out: io.Discard}, t.TempDir()
	a.Extensions = mustVal(discoverPlatformExtensions(r, a.PkgPath, "android"))(t)
	a.androidMapConfig = mustVal(configureAndroidMaps(*a))(t)
	sources := writeGoStubs(t, dir, mustVal(prepareAndroidHost(r, *a, dir))(t))
	return dir, append(sources, mustVal(listFiles(filepath.Join(gobindPackageOut(t, a.androidRuntimeBindPackages()...), "java"), ".java"))(t)...)
}

func TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
	t.Parallel()
	sdk, _ := findAndroidSDK(true)
	if _, err := exec.LookPath(sdk.javac); err != nil || sdk.api < 33 {
		t.Skip("requires javac and Android API 33+")
	}
	a := nativeApp(t).forAndroid(sdk.api)
	a.Calendar, a.Contacts, a.AndroidDocumentScan, a.AndroidBackgroundAudio, a.PictureInPicture, a.BluetoothLE, a.AndroidNFC, a.AndroidSteps = true, true, true, true, true, true, true, true
	a.OAuthRedirect = mustVal(parseAndroidOAuthRedirect(testAndroidOAuthRedirect, a.URLScheme))(t)
	a.AndroidPasskeysRPIDs = mustVal(androidcfg.ParseAndroidPasskeysRPIDs("example.com"))(t)
	dir, sources := androidHostSources(t, &a)
	for _, kind := range []string{"file", "component", "service"} {
		for name, content := range mustVal(scaffoldFiles("example.android-"+kind+"/v1", kind, "adapter"))(t) {
			if strings.HasSuffix(name, ".java") {
				p := filepath.Join(dir, "scaffold-"+kind, name)
				must(t, writeSource(p, content))
				sources = append(sources, p)
			}
		}
	}
	classes := filepath.Join(dir, "classes")
	compileAndroidSDKJava(t, sdk, classes, nil, sources, "native Android SDK compile")
	for _, c := range []string{"AudioObserver", "AudioObserver$Api26", "AudioObserver$Api33", "AudioObserver$Api34", "BackgroundLocation", "BackgroundLocation$EventRelay", "BackgroundLocationService", "BackgroundLocationService$Api26", "BackgroundLocationService$Api29", "DeviceLocation", "DeviceLocation$Api28", "DeviceLocation$Api31", "DeviceLocale", "Geofences", "Geofences$Api28", "Geofences$Api31", "Geofences$Relay", "GeofenceReceiver", "CalendarEvents", "MotionSensors", "MotionEventRelay", "WindowBrightness", "BluetoothLE", "NfcReader", "BluetoothLEGatt", "AppSettings", "Contacts", "ThermalStatus", "ThermalStatus$Api29", "KeepAwake", "ReminderReceiver", "OAuthLogin", "OAuthCallbackActivity", "Passkeys", "Passkeys$Api34", "ScreenOrientation", "StatusBar", "StoreReview", "DocumentScan", "DocumentScanPdf", "MediaControls", "MediaControls$EventRelay", "MediaPlaybackService", "PhotoLibrary", "MediaPicker", "MediaPicker$Api33", "Tables", "Grids", "VideoPlayer", "VideoPlayer$Api26", "RichText", "RichText$Span", "FormControls", "SectionedLists", "SectionedLists$Api28", "DocumentBookmarks", "MultiImport", "PdfPreview", "PdfPreview$Coordinator", "PdfPrint", "StreamShare"} {
		mustVal(os.Stat(filepath.Join(classes, "dev", "gofastr", "nativeui", c+".class")))(t)
	}
	entries, _ := renderandroid.Sources.ReadDir(".")
	for _, e := range entries {
		want, _ := renderandroid.Sources.ReadFile(e.Name())
		if !bytes.Equal(want, mustRead(t, filepath.Join(dir, "renderer", e.Name()))) {
			t.Fatalf("renderer changed: %s", e.Name())
		}
	}
	if boot := mustRead(t, sources[0]); len(boot) > 4096 || bytes.Contains(boot, []byte("EditText")) || bytes.Contains(boot, []byte("WebView")) {
		t.Fatal("bootstrap has rendering logic")
	}
	manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
	wellFormed(t, "native Android manifest", manifest)
	assertContainsAll(t, "manifest", string(manifest), "TransferProvider", "ReminderReceiver", "POST_NOTIFICATIONS", "OAuthCallbackActivity", `|locale|layoutDirection"`, "FOREGROUND_SERVICE_MEDIA_PLAYBACK", "dev.gofastr.nativeui.MediaPlaybackService", `android:supportsPictureInPicture="true"`, "android.permission.ACTIVITY_RECOGNITION", "android.hardware.sensor.stepcounter")
}

func TestAndroidContactsPickerManifest(t *testing.T) {
	t.Parallel()
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
			wellFormed(t, renderer+" manifest", manifest)
			assertNotContainsAny(t, renderer, string(manifest), "READ_CONTACTS", "WRITE_CONTACTS", "GET_ACCOUNTS")
			assertContainsAll(t, renderer, string(manifest), "vnd.android.cursor.dir/phone_v2", "android.provider.action.PICK_CONTACTS")
			for _, q := range []string{"vnd.android.cursor.dir/email_v2", "vnd.android.cursor.dir/postal-address_v2"} {
				if bytes.Contains(manifest, []byte(q)) != (renderer == "native") {
					t.Errorf("unexpected %s", q)
				}
			}
		})
	}
}

func TestCaptureExtensionCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
	t.Parallel()
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	a := mustVal(newApp("github.com/DonaldMurillo/gofastr-native/examples/capture/capturenative", "capturenative", "dev.gofastr.capturenative", "Capture", ""))(t)
	a.Renderer = "native"
	a = a.forAndroid(sdk.api)
	dir, sources := androidHostSources(t, &a)
	if got := a.androidBindPackages(); len(got) != 2 || got[1] != "github.com/DonaldMurillo/gofastr-native/extension/capture/capturebind" {
		t.Fatalf("bind packages = %v", got)
	}
	if !slices.ContainsFunc(sources, func(s string) bool { return filepath.Base(s) == "GofastrCaptureEngine.java" }) {
		t.Fatal("capture sources not copied")
	}
	compileAndroidSDKJava(t, sdk, filepath.Join(dir, "classes"), nil, sources, "capture Android SDK compile")
	manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
	wellFormed(t, "capture manifest", manifest)
	assertContainsAll(t, "manifest", string(manifest), `"android.permission.CAMERA"`, `"android.permission.ACCESS_FINE_LOCATION"`, `"android.permission.FOREGROUND_SERVICE_CAMERA"`, `android:name="dev.gofastr.nativeui.GofastrCaptureService"`, `android:foregroundServiceType="camera|location|microphone"`)
	if n := bytes.Count(manifest, []byte(`"android.permission.CAMERA"`)); n != 1 {
		t.Errorf("CAMERA count = %d", n)
	}
}

func TestBarcodeExtensionCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
	t.Parallel()
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	a := mustVal(newApp(featuresPkg, "featuresnative", "dev.gofastr.featuresnative", "Device features", ""))(t)
	a.Renderer = "native"
	a = a.forAndroid(sdk.api)
	dir, sources := androidHostSources(t, &a)
	if got := a.androidBindPackages(); len(got) != 2 || got[1] != "github.com/DonaldMurillo/gofastr-native/extension/barcode/barcodebind" {
		t.Fatalf("bind packages = %v", got)
	}
	compileAndroidSDKJava(t, sdk, filepath.Join(dir, "classes"), nil, sources, "barcode Android SDK compile")
	manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
	wellFormed(t, "barcode manifest", manifest)
	if bytes.Count(manifest, []byte(`<uses-permission android:name="android.permission.CAMERA" />`)) != 1 {
		t.Error("expected 1 CAMERA")
	}
	assertContainsAll(t, "manifest", string(manifest), `<uses-feature android:name="android.hardware.camera" android:required="false" />`, `<uses-feature android:name="android.hardware.camera.autofocus" android:required="false" />`, `<intent><action android:name="android.media.action.IMAGE_CAPTURE" /></intent>`)
}

func TestCaptureWebViewShellGrantsDeclaredFeatures(t *testing.T) {
	t.Parallel()
	const pkg = "github.com/DonaldMurillo/gofastr-native/examples/capture/capturewebview"
	a := mustVal(newApp(pkg, "capturewebview", "dev.gofastr.capturewebview", "Capture", ""))(t)
	a.Renderer, a.MicrophoneUsage = "webview", "Record sound with your video."
	a = a.forAndroid(34)
	r := &runner{ctx: context.Background(), out: io.Discard}
	if a.WebViewFeatures = mustVal(discoverWebViewFeatures(r, pkg))(t); strings.Join(a.WebViewFeatures, ",") != "camera,geolocation" {
		t.Fatalf("features = %v", a.WebViewFeatures)
	}
	manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
	wellFormed(t, "capture WebView manifest", manifest)
	assertContainsAll(t, "manifest", string(manifest), `"android.permission.CAMERA"`, `"android.permission.ACCESS_FINE_LOCATION"`, `"android.permission.ACCESS_COARSE_LOCATION"`, `"android.permission.RECORD_AUDIO"`)
	assertNotContainsAny(t, "manifest", string(manifest), "FOREGROUND_SERVICE", "GofastrCaptureService")
	assertContainsAll(t, "MainActivity", string(renderAndroidTemplate(t, "templates/android/MainActivity.java.tmpl", a)), "onPermissionRequest", "RESOURCE_VIDEO_CAPTURE", "RESOURCE_AUDIO_CAPTURE", "onGeolocationPermissionsShowPrompt", "setMediaPlaybackRequiresUserGesture(false)")

	plain := a
	plain.WebViewFeatures, plain.MicrophoneUsage = nil, ""
	assertNotContainsAny(t, "plain MainActivity", string(renderAndroidTemplate(t, "templates/android/MainActivity.java.tmpl", plain)), "PermissionRequest")
	pm := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", plain)
	assertNotContainsAny(t, "plain manifest", string(pm), "CAMERA", "RECORD_AUDIO", "SCHEDULE_EXACT_ALARM", "USE_EXACT_ALARM", "TransferProvider", "BackgroundService")
	for _, e := range []string{`"android.permission.POST_NOTIFICATIONS"`, `"android.permission.RECEIVE_BOOT_COMPLETED"`, `android:name="dev.gofastr.nativeui.ReminderReceiver" android:exported="false"`, `"android.intent.action.BOOT_COMPLETED"`, `"android.intent.action.MY_PACKAGE_REPLACED"`} {
		if bytes.Count(pm, []byte(e)) != 1 {
			t.Errorf("expected 1 %s", e)
		}
	}
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	dir := t.TempDir()
	sources := writeGoStubs(t, dir, mustVal(prepareAndroidHost(r, a, dir))(t))
	libs := mustVal(prepareAndroidWebViewLibraries(r, dir))(t)
	java := mustVal(listFiles(filepath.Join(gobindPackageOut(t, pkg), "java"), ".java"))(t)
	compileAndroidSDKJava(t, sdk, filepath.Join(dir, "classes"), libs, append(sources, java...), "WebView shell SDK compile")
}

func TestNativeAndroidDryRunAndPermissionPackaging(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "unwritten")
	stdout, _ := assertCLI(t, 0, "", "build", "--platform", "android-emu", "--renderer", "native", "--pkg", "../../examples/notes/notesnative", "--url-scheme", "notes-test", "--microphone-usage", "Record private audio.", "--out", dir, "--dry-run")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("dry run wrote output")
	}
	assertContainsAll(t, "dry-run", stdout, "GofastrActivity.java", "Android SQLite")
	a := nativeApp(t).forAndroid(36)
	a.MicrophoneUsage, a.URLScheme = "Record audio.", "notes-test"
	assertContainsAll(t, "manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)), "android.permission.RECORD_AUDIO", `android:scheme="notes-test"`)
	a.MicrophoneUsage, a.URLScheme = "", ""
	assertNotContainsAny(t, "plain manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)), "RECORD_AUDIO", "BROWSABLE")
}

func TestAndroidSpeechServiceVisibility(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, renderer, mic string }{
		{"native with microphone", "native", "Transcribe speech."}, {"native without microphone", "native", ""},
		{"WebView with microphone", "webview", "Record audio."}, {"WebView without microphone", "webview", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := nativeApp(t).forAndroid(36)
			a.Renderer, a.MicrophoneUsage = tc.renderer, tc.mic
			m := string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a))
			for action, want := range map[string]bool{
				"android.intent.action.TTS_SERVICE": tc.renderer == "native",
				"android.speech.RecognitionService": tc.renderer == "native",
				"android.permission.RECORD_AUDIO":   tc.mic != "",
			} {
				if strings.Contains(m, action) != want {
					t.Errorf("%s: want %t", action, want)
				}
			}
		})
	}
}

func TestDefaultAndroidAVDPrefersPhoneToTV(t *testing.T) {
	t.Parallel()
	if got := preferredAndroidAVD([]string{"Homi_TV_API34", "Pixel_5_API_34"}); got != "Pixel_5_API_34" {
		t.Fatal(got)
	}
	if got := preferredAndroidAVD([]string{"custom_avd"}); got != "custom_avd" {
		t.Fatal(got)
	}
}

func TestWebViewShellRoutesReminderLifecycle(t *testing.T) {
	t.Parallel()
	plain := notesApp(t).forAndroid(34)
	plain.Renderer = "webview"
	featured := plain
	featured.WebViewFeatures, featured.MicrophoneUsage = []string{"camera", "geolocation"}, "Record sound with your video."
	for name, a := range map[string]app{"plain": plain, "featured": featured} {
		src := string(renderAndroidTemplate(t, "templates/android/MainActivity.java.tmpl", a))
		method := func(sig string) string {
			if strings.Count(src, sig) != 1 {
				t.Fatalf("%s: want 1 %q", name, sig)
			}
			_, tail, _ := strings.Cut(src, sig)
			for i, depth := 0, 0; i < len(tail); i++ {
				if tail[i] == '{' {
					depth++
				} else if tail[i] == '}' {
					if depth--; depth == 0 {
						return tail[:i]
					}
				}
			}
			t.Fatalf("%s: unbalanced %q", name, sig)
			return ""
		}
		perms := method("public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] results)")
		at := strings.Index(perms, "if (services != null && services.permissionResult(requestCode, permissions, results)) return;")
		if at < 0 {
			t.Errorf("%s: missing route", name)
		} else if media := strings.Index(perms, "MEDIA_PERMISSIONS"); media >= 0 && media < at {
			t.Errorf("%s: media before services", name)
		}
		assertContainsAll(t, name+" onStop", method("protected void onStop()"), "if (services != null) services.stop();")
		assertContainsAll(t, name+" focus", method("public void onWindowFocusChanged(boolean hasFocus)"), "if (services != null) services.windowFocusChanged(hasFocus);")
	}
}

func releaseSDK(t *testing.T) androidSDK {
	t.Helper()
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skip(err)
	}
	if jdkTool("java") == "" || jdkTool("jarsigner") == "" {
		t.Skip("no java/jarsigner")
	}
	return sdk
}

func testKeystore(t *testing.T, sdk androidSDK, env, alias, dname string) (string, string) {
	t.Helper()
	raw := make([]byte, 12)
	mustVal(rand.Read(raw))(t)
	pw := "gf-test-" + hex.EncodeToString(raw)
	t.Setenv(env, pw)
	path := filepath.Join(t.TempDir(), "fixture.p12")
	if out, err := exec.Command(sdk.keytool, "-genkeypair", "-keystore", path, "-storetype", "PKCS12", "-alias", alias,
		"-keyalg", "RSA", "-keysize", "2048", "-validity", "2", "-dname", dname, "-storepass:env", env, "-keypass:env", env).CombinedOutput(); err != nil {
		t.Fatalf("keytool: %v\n%s", err, out)
	}
	return path, pw
}

func minimalReleaseInputs(t *testing.T, sdk androidSDK, a app, abis []string) androidReleaseInputs {
	t.Helper()
	work := t.TempDir()
	dir, jni := filepath.Join(work, "android"), filepath.Join(work, "aar", "jni")
	manifest, dex := filepath.Join(dir, "AndroidManifest.xml"), filepath.Join(dir, "classes.dex")
	must(t, writeRendered("templates/android/AndroidManifest.xml.tmpl", manifest, a))
	mustWrite(t, dex, "dex\n035\x00stand-in")
	for _, abi := range abis {
		mustWrite(t, filepath.Join(jni, abi, "libgojni.so"), "\x7fELF stand-in "+abi)
	}
	return androidReleaseInputs{work: work, manifest: manifest, dexFile: dex, jniDir: jni}
}

func releaseApp(t *testing.T, sdk androidSDK, abis []string) app {
	t.Helper()
	a := nativeApp(t)
	a.ID, a.Version = "dev.gofastr.releasetest", "1.2.3"
	a.applyProfile(releaseOptions{profile: report.ProfileRelease, buildNumber: 77, abis: abis, apk: true}, "android-emu")
	return a.forAndroid(sdk.api)
}

func TestAndroidReleaseSignsAndVerifiesWithOwnerKey(t *testing.T) {
	t.Parallel()
	sdk, abis := releaseSDK(t), []string{"arm64-v8a", "x86_64"}
	a := releaseApp(t, sdk, abis)
	ks, pw := testKeystore(t, sdk, "GOFASTR_TEST_RELEASE_PASS", "upload", "CN=gofastr test")
	var log bytes.Buffer
	redact := redact.NewRedactWriter(&log, []string{pw})
	r := &runner{ctx: context.Background(), out: redact}
	signing := androidSigning{keystore: ks, alias: "upload", storePassEnv: "GOFASTR_TEST_RELEASE_PASS", keyPassEnv: "GOFASTR_TEST_RELEASE_PASS"}
	cert, err := preflightKeystore(r, sdk, signing, time.Now())
	if err != nil || len(cert.sha256) != 64 {
		t.Fatalf("preflight: %v %q\n%s", err, cert.sha256, &log)
	}
	in, out := minimalReleaseInputs(t, sdk, a, abis), t.TempDir()
	apk, err := releaseAndroid(r, sdk, a, releaseOptions{profile: report.ProfileRelease, buildNumber: 77, abis: abis, apk: true, android: signing}, out, in, cert)
	if err != nil || apk != filepath.Join(out, a.Exe+".apk") || !projectfs.FileExists(apk) {
		t.Fatalf("release: %q %v\n%s", apk, err, &log)
	}
	if err := redact.Flush(); err != nil || strings.Contains(log.String(), pw) {
		t.Fatalf("redact: %v", err)
	}
	verify := mustVal(exec.Command(jdkTool("java"), "-jar", filepath.Join(sdk.buildTools, "lib", "apksigner.jar"), "verify", "--print-certs", apk).CombinedOutput())(t)
	if d := parseSignerDigests(string(verify)); len(d) != 1 || d[0] != cert.sha256 {
		t.Fatalf("signer %v want %s", d, cert.sha256)
	}
	badgingOut := mustVal(exec.Command(sdk.tool("aapt2"), "dump", "badging", apk).CombinedOutput())(t)
	if b := parseBadging(string(badgingOut)); b.debuggable || b.versionCode != "77" || !sameSet(b.nativeCode, abis) {
		t.Fatalf("badging %+v", b)
	}
	content := mustRead(t, filepath.Join(out, report.ReportName))
	if info, _ := os.Stat(filepath.Join(out, report.ReportName)); info != nil && info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("report mode %v", info.Mode())
	}
	var rep report.ReleaseReport
	if err := json.Unmarshal(content, &rep); err != nil || rep.Android == nil || rep.Android.SignerCertificateSHA256 != cert.sha256 || rep.BuildNumber != 77 || len(rep.Artifacts) != 1 {
		t.Fatalf("report %+v %v", rep, err)
	}
	share := mustPrepareShare(t, sharecmd.ShareOptions{Platform: "android", Out: out, Host: "127.0.0.1"})
	if m := share.Meta; share.File != apk || m.ID != a.ID || m.Version != a.Version || m.BuildNumber != "77" || m.SHA256 != rep.Artifacts[0].SHA256 {
		t.Fatalf("share %s %+v", share.File, m)
	}
	assertNotContainsAny(t, "report", string(content), pw, "GOFASTR_TEST_RELEASE_PASS", ks, filepath.Base(ks))
	notRun := 0
	for _, c := range rep.Checks {
		if c.Status == "FAIL" {
			t.Fatalf("failed check: %+v", c)
		}
		if c.Status == "NOT RUN" {
			notRun++
		}
	}
	if notRun == 0 || projectfs.FileExists(filepath.Join(in.work, "android", "signed.apk")) {
		t.Fatalf("notRun=%d signed left over", notRun)
	}
}

func TestAndroidReleaseRefusesDebugKeyAndBadSecrets(t *testing.T) {
	sdk := releaseSDK(t)
	debugKS, _ := testKeystore(t, sdk, "GOFASTR_TEST_DEBUG_PASS", "androiddebugkey", "CN=Android Debug,O=Android,C=US")
	var log bytes.Buffer
	r := &runner{ctx: context.Background(), out: &log}
	if _, err := preflightKeystore(r, sdk, androidSigning{keystore: debugKS, alias: "androiddebugkey", storePassEnv: "GOFASTR_TEST_DEBUG_PASS"}, time.Now()); err == nil || !strings.Contains(err.Error(), "debug key") {
		t.Fatalf("debug accepted: %v", err)
	}
	ks, pw := testKeystore(t, sdk, "GOFASTR_TEST_GOOD_PASS", "upload", "CN=gofastr test")
	t.Setenv("GOFASTR_TEST_WRONG_PASS", "wrong-"+pw)
	_, err := preflightKeystore(r, sdk, androidSigning{keystore: ks, alias: "upload", storePassEnv: "GOFASTR_TEST_WRONG_PASS"}, time.Now())
	_, errAlias := preflightKeystore(r, sdk, androidSigning{keystore: ks, alias: "missing", storePassEnv: "GOFASTR_TEST_GOOD_PASS"}, time.Now())
	if err == nil || errAlias == nil {
		t.Fatalf("expected failures: %v %v", err, errAlias)
	}
	assertNotContainsAny(t, "output", log.String()+err.Error()+errAlias.Error(), pw)
	listing := mustVal(exec.Command(sdk.keytool, "-list", "-rfc", "-keystore", ks, "-alias", "upload", "-storepass:env", "GOFASTR_TEST_GOOD_PASS").Output())(t)
	if _, err := parseKeystoreListing(listing, time.Now().AddDate(0, 0, 10)); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired accepted: %v", err)
	}
	if _, err := parseKeystoreListing([]byte("Entry type: trustedCertEntry\n"), time.Now()); err == nil {
		t.Fatal("trustedCertEntry accepted")
	}
}

func TestAndroidReleaseCLIStopsBeforeBindOnBadKey(t *testing.T) {
	sdk := releaseSDK(t)
	ks, pw := testKeystore(t, sdk, "GOFASTR_TEST_CLI_PASS", "upload", "CN=gofastr test")
	t.Setenv("GOFASTR_TEST_CLI_WRONG", pw+"-nope")
	out := t.TempDir()
	code, stdout, stderr := runCLI(t, "build", "--platform", "android", "--pkg", nativePkg, "--renderer", "native", "--profile", "release", "--build-number", "2", "--out", out, "--keystore", ks, "--key-alias", "upload", "--keystore-pass-env", "GOFASTR_TEST_CLI_WRONG")
	if code != 1 || strings.Contains(stdout+stderr, pw) || strings.Contains(stdout, "gomobile") || projectfs.FileExists(filepath.Join(out, "Notesnative.apk")) || projectfs.FileExists(filepath.Join(out, report.ReportName)) {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
}

func TestBadgingParserAndMismatch(t *testing.T) {
	text := "package: name='dev.gofastr.x' versionCode='7' versionName='1.0.0' platformBuildVersionName='16'\ntargetSdkVersion:'36'\nnative-code: 'arm64-v8a' 'x86_64'\n"
	b, a := parseBadging(text), app{ID: "dev.gofastr.x", VersionCode: 7, Version: "1.0.0", ABIs: []string{"x86_64", "arm64-v8a"}}
	if err := checkBadging(b, a); err != nil || b.targetSDK != "36" {
		t.Fatal(err, b)
	}
	a.ABIs = []string{"x86_64"}
	if err := checkBadging(b, a); err == nil || !strings.Contains(err.Error(), "native-code") {
		t.Fatal("ABI mismatch missed")
	}
	a.ABIs = []string{"arm64-v8a", "x86_64"}
	if err := checkBadging(parseBadging(text+"application-debuggable\n"), a); err == nil || !strings.Contains(err.Error(), "debuggable") {
		t.Fatal("debuggable missed")
	}
	if d := parseSignerDigests("Signer #1 certificate DN: CN=x\nSigner #1 certificate SHA-256 digest: ABCD\n"); len(d) != 1 || d[0] != "abcd" {
		t.Fatal(d)
	}
}

func TestParseSignerDigestsAcrossBuildTools(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		want []string
	}{
		"35":                        {"Signer #1 certificate DN: CN=x\nSigner #1 certificate SHA-256 digest: AB12\nSigner #1 certificate SHA-1 digest: ff\n", []string{"ab12"}},
		"37":                        {"V3.0 Signer: certificate DN: CN=x\nV3.0 Signer: certificate SHA-256 digest: ab12\nV3.0 Signer: certificate SHA-1 digest: ff\n", []string{"ab12"}},
		"v3.1 rotation":             {"Signer (minSdkVersion=33, maxSdkVersion=2147483647) certificate SHA-256 digest: cd34\nSigner (minSdkVersion=24, maxSdkVersion=32) certificate SHA-256 digest: ab12\n", []string{"cd34", "ab12"}},
		"one key, two schemes":      {"V3.1 Signer: certificate SHA-256 digest: ab12\nV3.0 Signer: certificate SHA-256 digest: AB12\n", []string{"ab12"}},
		"stamp and lineage ignored": {"Signer #1 certificate SHA-256 digest: ab12\nSource Stamp Signer certificate SHA-256 digest: 9999\nSigner #1 in lineage certificate SHA-256 digest: 8888\n", []string{"ab12"}},
		"none":                      {"Verifies\n", nil},
	} {
		if got := parseSignerDigests(tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v want %v", name, got, tc.want)
		}
	}
}

func TestAARABICheck(t *testing.T) {
	dir := t.TempDir()
	for _, abi := range []string{"arm64-v8a", "x86_64"} {
		mustMkdir(t, filepath.Join(dir, abi))
	}
	must(t, checkAARABIs(dir, []string{"x86_64", "arm64-v8a"}))
	if checkAARABIs(dir, []string{"x86_64"}) == nil {
		t.Fatal("extra ABI accepted")
	}
}

func TestBundleModuleFromRealProtoLink(t *testing.T) {
	sdk, abis := releaseSDK(t), []string{"x86_64"}
	a := releaseApp(t, sdk, abis)
	in := minimalReleaseInputs(t, sdk, a, abis)
	proto, module := filepath.Join(in.work, "android", "proto.apk"), filepath.Join(in.work, "base.zip")
	must(t, (&runner{ctx: context.Background(), out: &bytes.Buffer{}}).run("proto link", sdk.tool("aapt2"), aapt2LinkArgs(sdk, a, in.manifest, proto, nil, true)...))
	must(t, buildBundleModule(proto, in.dexFile, in.jniDir, abis, module))
	zr := mustVal(zip.OpenReader(module))(t)
	defer zr.Close()
	names := map[string]*zip.File{}
	for _, f := range zr.File {
		names[f.Name] = f
		if !(f.Name == "manifest/AndroidManifest.xml" || f.Name == "resources.pb" || f.Name == "dex/classes.dex" || strings.HasPrefix(f.Name, "res/") || strings.HasPrefix(f.Name, "lib/x86_64/")) {
			t.Errorf("unexpected %s", f.Name)
		}
	}
	for _, w := range []string{"manifest/AndroidManifest.xml", "resources.pb", "dex/classes.dex", "lib/x86_64/libgojni.so"} {
		if names[w] == nil {
			t.Errorf("missing %s", w)
		}
	}
	rc := mustVal(names["manifest/AndroidManifest.xml"].Open())(t)
	head := make([]byte, 4)
	_, _ = rc.Read(head)
	rc.Close()
	if bytes.Equal(head, []byte{0x03, 0x00, 0x08, 0x00}) {
		t.Fatal("binary XML instead of protobuf")
	}
	if buildBundleModule(proto, in.dexFile, in.jniDir, []string{"arm64-v8a"}, module) == nil {
		t.Fatal("wrong ABI accepted")
	}
	bad := filepath.Join(in.work, "bad.apk")
	writeZip(t, bad, map[string]string{"AndroidManifest.xml": "m", "resources.pb": "r", "assets/secret.txt": "x"})
	if err := buildBundleModule(bad, in.dexFile, in.jniDir, abis, module); err == nil || !strings.Contains(err.Error(), "unexpected proto APK entry") {
		t.Fatalf("bad entry: %v", err)
	}
	esc := filepath.Join(in.work, "escape.apk")
	writeZip(t, esc, map[string]string{"AndroidManifest.xml": "m", "resources.pb": "r", "res/../../x": "x"})
	if buildBundleModule(esc, in.dexFile, in.jniDir, abis, module) == nil {
		t.Fatal("escape accepted")
	}
}

func TestAndroidBundleWithOwnerBundletool(t *testing.T) {
	sdk, bt := releaseSDK(t), os.Getenv(report.BundletoolEnv)
	if bt == "" || !projectfs.FileExists(bt) {
		t.Skip("set " + report.BundletoolEnv + " to an owner-supplied bundletool.jar to run the bundle path (never downloaded)")
	}
	abis := []string{"arm64-v8a", "x86_64"}
	a := releaseApp(t, sdk, abis)
	ks, _ := testKeystore(t, sdk, "GOFASTR_TEST_AAB_PASS", "upload", "CN=gofastr test")
	signing := androidSigning{keystore: ks, alias: "upload", storePassEnv: "GOFASTR_TEST_AAB_PASS", keyPassEnv: "GOFASTR_TEST_AAB_PASS"}
	var log bytes.Buffer
	r := &runner{ctx: context.Background(), out: &log}
	cert := mustVal(preflightKeystore(r, sdk, signing, time.Now()))(t)
	aab, err := releaseAndroid(r, sdk, a, releaseOptions{profile: report.ProfileRelease, buildNumber: 77, abis: abis, aab: true, bundletool: bt, android: signing}, t.TempDir(), minimalReleaseInputs(t, sdk, a, abis), cert)
	if err != nil || !strings.HasSuffix(aab, ".aab") || !projectfs.FileExists(aab) {
		t.Fatalf("%q %v\n%s", aab, err, &log)
	}
}

func TestAndroidSQLiteOverlayIsLocalAndRejectsSourceDrift(t *testing.T) {
	if _, err := patchAndroidLibc([]byte("package libc\n")); err == nil {
		t.Fatal("accepted unsupported source")
	}
	dir := t.TempDir()
	path := mustVal(androidLibcOverlay(&runner{ctx: context.Background(), out: io.Discard}, dir))(t)
	if !strings.HasPrefix(path, dir) {
		t.Fatalf("%q", path)
	}
	mods := mustVal(filepath.Glob(filepath.Join(dir, "android-libc", "module-*")))(t)
	if len(mods) != 1 {
		t.Fatal(mods)
	}
	if n := strings.Count(mustReadStr(t, filepath.Join(mods[0], "syscall_musl.go")), "gofastrAndroidSyscall("); n != 10 {
		t.Fatalf("count=%d", n)
	}
}

func TestAndroidLegacySyscallsUseEquivalentAtArguments(t *testing.T) {
	t.Parallel()
	helper := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(androidLibcSyscall,
		`runtime.GOOS == "android" && runtime.GOARCH == "amd64"`, `true`), "unix.Errno", "syscall.Errno"), "unix.Syscall6", "record")
	prog := `package main
import("fmt";"syscall")
var got [7]uintptr
func record(n,a,b,c,d,e,f uintptr)(uintptr,uintptr,syscall.Errno){got=[7]uintptr{n,a,b,c,d,e,f};return 0,0,0}
func main(){
cwd:=^uintptr(99)
for _,tc:=range []struct{in,want [7]uintptr}{
{[7]uintptr{6,11,22},[7]uintptr{262,cwd,11,22,256}},{[7]uintptr{4,11,22},[7]uintptr{262,cwd,11,22,0}},
{[7]uintptr{2,11,22,33},[7]uintptr{257,cwd,11,22,33}},{[7]uintptr{82,11,22},[7]uintptr{264,cwd,11,cwd,22}},
{[7]uintptr{87,11},[7]uintptr{263,cwd,11,0}},{[7]uintptr{84,11},[7]uintptr{263,cwd,11,512}},
{[7]uintptr{90,11,22},[7]uintptr{268,cwd,11,22}},{[7]uintptr{89,11,22,33},[7]uintptr{267,cwd,11,22,33}},
{[7]uintptr{1,11,22,33},[7]uintptr{1,11,22,33}},
}{a:=tc.in;gofastrAndroidSyscall(a[0],a[1],a[2],a[3],a[4],a[5],a[6]);if got!=tc.want{panic(fmt.Sprintf("%v: got %v want %v",a,got,tc.want))}}
}
` + helper
	p := filepath.Join(t.TempDir(), "main.go")
	mustWrite(t, p, prog)
	if out, err := exec.Command("go", "run", p).CombinedOutput(); err != nil {
		t.Fatalf("syscall mapping: %v %s", err, out)
	}
}
