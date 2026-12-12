package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

// adbListing is `adb devices` output covering the states a phone can be
// in, including a Linux host without udev rules and both wireless forms.
const adbListing = "* daemon not running; starting now at tcp:5037\n* daemon started successfully\nList of devices attached\n" +
	"emulator-5554\tdevice\n" +
	"R58M123\tunauthorized\n" +
	"ZY22\toffline\n" +
	"0123abcd\tno permissions (missing udev rules? user is in the plugdev group); see [http://developer.android.com/tools/device.html]\n" +
	"192.168.1.20:37099\tdevice\n" +
	"adb-R58M456-AbCd._adb-tls-connect._tcp\tdevice\n\n"

func TestParseADBDeviceStates(t *testing.T) {
	got := parseADBDeviceStates(adbListing)
	want := []adbDevice{
		{serial: "emulator-5554", state: "device"},
		{serial: "R58M123", state: "unauthorized"},
		{serial: "ZY22", state: "offline"},
		{serial: "0123abcd", state: "no permissions (missing udev rules? user is in the plugdev group); see [http://developer.android.com/tools/device.html]"},
		{serial: "192.168.1.20:37099", state: "device", network: true},
		{serial: "adb-R58M456-AbCd._adb-tls-connect._tcp", state: "device", network: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d devices, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("device %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if ready := strings.Join(parseADBDevices(adbListing), ","); ready != "emulator-5554,192.168.1.20:37099,adb-R58M456-AbCd._adb-tls-connect._tcp" {
		t.Errorf("parseADBDevices = %s", ready)
	}
}

func TestPickAndroidPhone(t *testing.T) {
	phone := adbDevice{serial: "R58M999", state: "device"}
	emulator := adbDevice{serial: "emulator-5554", state: "device"}
	unauthorized := adbDevice{serial: "R58M123", state: "unauthorized"}
	for _, tc := range []struct {
		name    string
		devices []adbDevice
		want    string
		serial  string // expected result; empty means an error
		errHas  []string
	}{
		{name: "the only phone, next to an emulator", devices: []adbDevice{emulator, phone}, serial: "R58M999"},
		{name: "a wireless phone", devices: []adbDevice{{serial: "192.168.1.20:37099", state: "device"}}, serial: "192.168.1.20:37099"},
		{name: "an exact serial", devices: []adbDevice{phone, {serial: "ZX1", state: "device"}}, want: "ZX1", serial: "ZX1"},
		{name: "nothing attached", errHas: []string{"no phone is attached", "USB debugging", "adb pair"}},
		{name: "only an emulator", devices: []adbDevice{emulator}, errHas: []string{"no phone is attached"}},
		{name: "two phones", devices: []adbDevice{phone, {serial: "ZX1", state: "device"}}, errHas: []string{"2 phones are attached (R58M999, ZX1)", "--device"}},
		{name: "unauthorized", devices: []adbDevice{unauthorized}, errHas: []string{"R58M123 is unauthorized", "Allow USB debugging"}},
		{name: "offline", devices: []adbDevice{{serial: "ZY22", state: "offline"}}, errHas: []string{"ZY22 is offline", "reconnect"}},
		{name: "udev", devices: []adbDevice{{serial: "0123abcd", state: "no permissions (missing udev rules?)"}}, errHas: []string{"udev rule", "plugdev"}},
		{name: "a ready phone wins over an unauthorized one", devices: []adbDevice{unauthorized, phone}, serial: "R58M999"},
		{name: "an emulator by serial", devices: []adbDevice{emulator}, want: "emulator-5554", errHas: []string{"is an emulator", "android-emu"}},
		{name: "an unauthorized serial", devices: []adbDevice{unauthorized}, want: "R58M123", errHas: []string{"Allow USB debugging"}},
		{name: "an unknown serial", devices: []adbDevice{phone}, want: "NOPE", errHas: []string{`"NOPE"`, "R58M999 (device)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pickAndroidPhone(tc.devices, tc.want)
			if tc.serial != "" {
				if err != nil || got != tc.serial {
					t.Fatalf("got %q, %v; want %q", got, err, tc.serial)
				}
				return
			}
			if err == nil {
				t.Fatalf("got %q, want an error", got)
			}
			for _, w := range tc.errHas {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error lacks %q: %v", w, err)
				}
			}
		})
	}
}

func TestAndroidInstallHint(t *testing.T) {
	if hint := androidInstallHint(map[string]bool{}, "dev.gofastr.notes", "R58M", "adb"); hint != "" {
		t.Errorf("an unrecognised failure got a hint: %q", hint)
	}
	hint := androidInstallHint(map[string]bool{signingMismatch: true}, "dev.gofastr.notes", "R58M", "/opt/android sdk/adb")
	for _, w := range []string{"different signing key", "different --id", "deletes its data", "'/opt/android sdk/adb' -s R58M uninstall dev.gofastr.notes"} {
		if !strings.Contains(hint, w) {
			t.Errorf("signing hint lacks %q: %s", w, hint)
		}
	}
	for code, w := range map[string]string{
		"INSTALL_FAILED_VERSION_DOWNGRADE":    "--build-number",
		"INSTALL_FAILED_NO_MATCHING_ABIS":     "--abi",
		"INSTALL_FAILED_OLDER_SDK":            "API 24",
		"INSTALL_FAILED_USER_RESTRICTED":      "Install via USB",
		"INSTALL_FAILED_INSUFFICIENT_STORAGE": "storage",
	} {
		if hint := androidInstallHint(map[string]bool{code: true}, "x.y", "s", "adb"); !strings.Contains(hint, w) {
			t.Errorf("%s hint lacks %q: %s", code, w, hint)
		}
	}
	// Every hinted code is one runAndroid watches for.
	for _, code := range androidInstallFailures {
		if androidInstallHint(map[string]bool{code: true}, "x.y", "s", "adb") == "" {
			t.Errorf("%s is watched but has no hint", code)
		}
	}
}

// The adb install output reaches the marker in arbitrary chunks.
func TestInstallFailureMarkerAcrossWrites(t *testing.T) {
	var sink bytes.Buffer
	m := &markerWriter{w: &sink, needles: androidInstallFailures}
	for _, chunk := range []string{"Performing Streamed Install\nadb: failed to install x.apk: Failure [INSTALL_FAILED_UPDA", "TE_INCOMPATIBLE: Existing package signatures do not match]\n"} {
		if _, err := m.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	if !m.found[signingMismatch] || !strings.Contains(sink.String(), "Streamed Install") {
		t.Fatalf("found %v, passed through %q", m.found, sink.String())
	}
}

func TestDoctorPhoneNeedsNoEmulator(t *testing.T) {
	sdk, _ := fakeAndroidSDK(t)
	if err := os.Remove(filepath.Join(sdk, "emulator", executableName("emulator"))); err != nil {
		t.Fatal(err)
	}
	// The emulator target still requires one.
	if code, out, _ := runDoctor(t, "javac 17.0.9", doctorOptions{platform: "android-emu", goos: "linux"}); code != 1 || !strings.Contains(out, "[MISS] emulator") || !strings.Contains(out, "--platform android-device") {
		t.Fatalf("android-emu without an emulator: code %d\n%s", code, out)
	}

	probe := &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nemulator-5556\tdevice\nR58M999\tdevice\nZY22\tunauthorized\n", getprop: map[string]string{devUSB: "\n\nqcom\n"}}
	code, out := runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", phone: true, goos: "linux"})
	for _, w := range []string{
		"[info] emulator: not installed (not needed for --platform android-device)",
		"[info] device emulator-5556: emulator (not used by --platform android-device)",
		"[info] phone R58M999: ready",
		"[warn] phone ZY22: unauthorized",
		"Allow USB debugging",
		"[ok  ] an attached phone with USB debugging allowed: 1 ready",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("doctor output lacks %q", w)
		}
	}
	if code != 0 || strings.Contains(out, "AVD") {
		t.Fatalf("a phone setup without an emulator must pass and not ask for an AVD: code %d\n%s", code, out)
	}

	probe = &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nZY22\tunauthorized\n"}
	if code, out = runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", phone: true, goos: "linux"}); code != 1 || !strings.Contains(out, "[MISS] an attached phone with USB debugging allowed: 0 ready") || !strings.Contains(out, "Developer options") {
		t.Fatalf("no ready phone must fail with the setup steps: code %d\n%s", code, out)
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
				t.Fatalf("got %q, %v, want advice containing %q", serial, err, tc.fix)
			}
			code, out := runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", phone: true})
			if (code == 0) != (tc.ready > 0) || !strings.Contains(out, fmt.Sprintf("%d ready", tc.ready)) || (tc.serial == "" && !strings.Contains(out, tc.fix)) {
				t.Fatalf("doctor exit %d\n%s", code, out)
			}
			for _, call := range probe.calls {
				if strings.HasPrefix(call, "emulator") {
					t.Fatalf("phone doctor ran %q", call)
				}
			}
		})
	}
}

func TestDoctorPhoneSDKAdvice(t *testing.T) {
	t.Setenv("ANDROID_HOME", t.TempDir())
	t.Setenv("ANDROID_SDK_ROOT", "")
	code, out, _ := runDoctor(t, "", doctorOptions{platform: "android-emu", phone: true})
	if code != 1 || !strings.Contains(out, "platform-tools") || strings.Contains(strings.ToLower(out), "emulator") || strings.Contains(out, "system-images") {
		t.Fatalf("phone SDK advice: exit %d\n%s", code, out)
	}
}

func TestDoctorDevicesWarnsAboutUnusableDevices(t *testing.T) {
	fakeAndroidSDK(t)
	probe := &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nR58M999\tdevice\nZY22\toffline\n", getprop: map[string]string{devUSB: "\n\nqcom\n"}}
	code, out := runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", devices: true, goos: "linux"})
	if code != 0 || !strings.Contains(out, "[info] device R58M999: attached") || !strings.Contains(out, "[warn] device ZY22: offline") {
		t.Fatalf("code %d\n%s", code, out)
	}
}

func TestAndroidDeviceReusesPreviousDebugKey(t *testing.T) {
	module, _, _ := fixtureModule(t, "module example.com/phone\n\ngo 1.27.4\n", `package fixture
func Start() {}
func Stop() {}
func Handle() {}
func Open() {}
func Bridge() {}
`)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	// First exercise the legacy fallback. Once the phone directory has
	// its own key, run and dev must both prefer it over the older key.
	for _, platform := range []string{"android-emu", "android-device"} {
		key := filepath.Join(module, "dist", "mobile", platform, "work", "debug.keystore")
		if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(key, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, sub := range []string{"build", "run", "dev"} {
			t.Run(platform+"/"+sub, func(t *testing.T) {
				code, out, stderr := runCLI(t, sub, "--platform", "android-device", "--pkg", "./fixture", "--dry-run")
				if code != 0 {
					t.Fatalf("exit %d: %s\n%s", code, stderr, out)
				}
				plan := planText(out)
				if !strings.Contains(plan, "--ks "+key+" ") || strings.Contains(plan, "-genkeypair") ||
					!strings.Contains(plan, filepath.Join("dist", "mobile", "android-device", "Fixture.apk")) {
					t.Errorf("expected the phone APK signed with the original key:\n%s", plan)
				}
				if data, err := os.ReadFile(key); err != nil || string(data) != "original" {
					t.Fatalf("original key changed: %v", err)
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
		if err != nil {
			t.Fatal(err)
		}
		report := newReleaseReport(a, o.androidPlatform())
		if filepath.Base(dir) != "android-device-release" || report.Platform != "android-device" || len(report.ABIs) != 2 {
			t.Fatalf("release directory %q, platform %q, ABIs %v", dir, report.Platform, report.ABIs)
		}
	})
	t.Run("run dry run never boots an emulator", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"run", "--platform", "android-device", "--pkg", notesPkg,
			"--id", "dev.gofastr.notes", "--name", "Notes", "--dry-run"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit %d\n%s\n%s", code, stdout.String(), stderr.String())
		}
		plan := planText(stdout.String())
		for _, w := range []string{"bind -target=android/arm64,android/amd64", "apksigner sign", "adb devices", filepath.Join("dist", "mobile", "android-device", "Notesmobile.apk"), "-s <phone-serial> install -r", "dev.gofastr.notes/.MainActivity", "stays installed"} {
			if !strings.Contains(plan, w) {
				t.Errorf("plan lacks %q:\n%s", w, plan)
			}
		}
		for _, w := range []string{filepath.Join("dist", "mobile", "android-emu", "Notesmobile.apk"), "-list-avds", "boot the emulator", "emulator-5554", "uninstall"} {
			if strings.Contains(plan, w) {
				t.Errorf("plan contains %q:\n%s", w, plan)
			}
		}
	})
	t.Run("dev dry run pins a phone", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"dev", "--platform", "android-device", "--device", "R58M999", "--pkg", starterPkg, "--renderer", "native",
			"--out", filepath.Join(t.TempDir(), "phone builds"), "--dry-run"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit %d\n%s\n%s", code, stdout.String(), stderr.String())
		}
		plan := planText(stdout.String())
		for _, w := range []string{"on android-device", "phone builds", "device pinned for this session: R58M999", "-s R58M999 install -r"} {
			if !strings.Contains(plan, w) {
				t.Errorf("plan lacks %q:\n%s", w, plan)
			}
		}
		if strings.Contains(plan, "-list-avds") {
			t.Errorf("dev on a phone listed AVDs:\n%s", plan)
		}
	})
	t.Run("help and errors name it", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		run(context.Background(), nil, &stdout, &stderr)
		if !strings.Contains(stdout.String(), "android-device (the same APK") {
			t.Errorf("help does not describe android-device:\n%s", stdout.String())
		}
		stdout.Reset()
		if code := run(context.Background(), []string{"run", "--platform", "android-phone", "--pkg", notesPkg}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "android-device") {
			t.Errorf("exit %d: %s", code, stderr.String())
		}
	})
}

func TestLooksLikeEmulator(t *testing.T) {
	for out, want := range map[string]bool{
		"1\n\nranchu\n":         true,
		"\r\n1\r\ngoldfish\r\n": true,
		"\n\nvbox86\n":          true,
		"\n\ncutf_cvm\n":        true,
		"\n\nqcom\n":            false,
		"1\n\nqcom\n":           true, // the qemu flag alone is enough
		"0\n0\nexynos\n":        false,
		"":                      false,
		"\n\n1\n":               false, // a hardware name of 1 is not the qemu flag
	} {
		if got := devicekit.LooksLikeEmulator(out); got != want {
			t.Errorf("LooksLikeEmulator(%q) = %v", out, got)
		}
	}
}

// An emulator attached with adb connect has no emulator- serial; the
// getprop answer keeps it from passing as a phone.
func TestTCPEmulatorIsNotAPhone(t *testing.T) {
	devices := parseADBDeviceStates("List of devices attached\nlocalhost:5555\tdevice\nR58M999\tdevice\nZY22\toffline\n")
	var asked []string
	markVirtualDevices(devices, "", "adb", func(name string, args ...string) (string, error) {
		asked = append(asked, args[1])
		if args[1] == "localhost:5555" {
			return "1\n\nranchu\n", nil
		}
		return "\n\nqcom\n", nil
	})
	if strings.Join(asked, ",") != "localhost:5555,R58M999" {
		t.Errorf("queried %v; only ready devices without an emulator- serial need asking", asked)
	}
	if !devices[0].emulator() || devices[1].emulator() {
		t.Fatalf("devices = %+v", devices)
	}
	if got, err := pickAndroidPhone(devices, ""); err != nil || got != "R58M999" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := pickAndroidPhone(devices, "localhost:5555"); err == nil || !strings.Contains(err.Error(), "is an emulator") {
		t.Fatalf("a TCP emulator by serial: %v", err)
	}
	if fix := androidStateFix(adbDevice{serial: "emulator-5554", state: "offline"}); !strings.Contains(fix, "booting") || strings.Contains(fix, "cable") {
		t.Errorf("an offline emulator got phone advice: %s", fix)
	}
}

func TestDoctorClassifiesDevices(t *testing.T) {
	fakeAndroidSDK(t)
	probe := &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nemulator-5554\toffline\n", getprop: map[string]string{}}
	code, out := runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", devices: true, goos: "linux"})
	if code != 0 || !strings.Contains(out, "[info] device emulator-5554: booting (offline)") || strings.Contains(out, "[warn] device") {
		t.Fatalf("a booting emulator must be info, not a warning: code %d\n%s", code, out)
	}
	probe = &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nlocalhost:5555\tdevice\n", getprop: map[string]string{"localhost:5555": "1\n\nranchu\n"}}
	code, out = runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", phone: true, goos: "linux"})
	if code != 1 || !strings.Contains(out, "[info] device localhost:5555: emulator") || !strings.Contains(out, "0 ready") {
		t.Fatalf("a TCP emulator must not satisfy the phone check: code %d\n%s", code, out)
	}
	probe = &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nlocalhost:5555\tdevice\n192.168.1.9:5555\toffline\n", getprop: map[string]string{"localhost:5555": "1\n\nranchu\n"}}
	code, out = runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", devices: true, goos: "linux"})
	if code != 0 || !strings.Contains(out, "[info] device localhost:5555: booting") || strings.Contains(out, "localhost:5555: attached") {
		t.Fatalf("--devices must classify a TCP emulator as an emulator: code %d\n%s", code, out)
	}
	if !strings.Contains(out, "[warn] device 192.168.1.9:5555: offline") || !strings.Contains(out, "an emulator, or a phone over Wi-Fi") {
		t.Fatalf("an offline adb connect serial needs advice for either kind: code %d\n%s", code, out)
	}
}

func TestOfflineTCPDeviceAdviceQuotesTheSerial(t *testing.T) {
	fix := androidStateFix(adbDevice{serial: "[fe80::1%wlan0]:5555", state: "offline"})
	if !strings.Contains(fix, "adb disconnect '[fe80::1%wlan0]:5555'") || !strings.Contains(fix, "adb connect '[fe80::1%wlan0]:5555'") {
		t.Fatalf("serial not quoted: %s", fix)
	}
}

func fakeScreenshot(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// fakeADB replaces the fake SDK's adb with a script: `devices` prints
// devices, the emulator probe prints getprop[serial], install prints
// install and exits with installExit, and anything else succeeds. It
// returns the file each call is logged to, one line per call.
func fakeADB(t *testing.T, sdk, devices string, getprop map[string]string, install string, installExit int) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake adb is a shell script")
	}
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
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
		"if [ \"$3\" = install ]; then cat '" + write("install", install) + "'; exit " + string(rune('0'+installExit)) + "; fi\n" +
		"exit 0\n"
	adb := filepath.Join(sdk, "platform-tools", "adb")
	if err := os.WriteFile(adb, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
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
	var out bytes.Buffer
	r := &runner{ctx: t.Context(), out: &out}
	shot := filepath.Join(t.TempDir(), "screen.png")
	previous := fakeScreenshot(t)
	if err := os.WriteFile(shot, []byte(previous), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"closed":    "error: closed",
		"truncated": previous[:len(previous)-1],
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(filepath.Dir(log), "capture"), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := screenshotAndroid(r, sdk, devUSB, shot, 0); err == nil || !strings.Contains(err.Error(), "PNG") {
				t.Errorf("expected PNG error, got %v", err)
			}
			if readLog(t, shot) != previous {
				t.Error("corrupt capture replaced the previous screenshot")
			}
		})
	}
}

func TestAndroidDeviceFailedProbe(t *testing.T) {
	for _, serial := range []string{devUSB, devIP, devMDNS} {
		listing := serial + "\tdevice\n"
		checkCalls := func(t *testing.T, calls string) {
			t.Helper()
			if !strings.Contains(calls, "-s "+serial+" shell "+devicekit.EmulatorProbe) ||
				strings.Contains(calls, " install ") || strings.Contains(calls, "am start") {
				t.Errorf("expected a probe without install or launch:\n%s", calls)
			}
		}
		t.Run(serial+"/doctor", func(t *testing.T) {
			fakeAndroidSDK(t)
			probe := &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\n" + listing}
			code, out := runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", phone: true})
			checkCalls(t, strings.Join(probe.calls, "\n"))
			if code != 1 || !strings.Contains(out, serial+": unverified") || !strings.Contains(out, "0 ready") {
				t.Errorf("doctor exit %d\n%s", code, out)
			}
		})
		t.Run(serial+"/run", func(t *testing.T) {
			sdk, _ := fakeAndroidSDK(t)
			log := fakeADB(t, sdk, listing, nil, "Success\n", 0)
			var out bytes.Buffer
			r := &runner{ctx: context.Background(), out: &out}
			err := runAndroid(r, app{ID: "dev.example.notes"}, "Notes.apk", runOpts{phone: true, device: serial})
			checkCalls(t, readLog(t, log))
			var lookup *deviceLookupError
			if !errors.As(err, &lookup) || !strings.Contains(err.Error(), serial+" is unverified") {
				t.Errorf("expected an unverified phone, got %v\n%s", err, &out)
			}
		})
	}
}

// runAndroid and androidDevice against a fake adb: the paths run and dev
// take, not only the helpers they call.
func TestRunAndroidWithAFakeADB(t *testing.T) {
	a := app{ID: "dev.example.notes", Renderer: "native"}
	apk := filepath.Join(t.TempDir(), "Notes.apk")
	phone := "\n\nqcom\n"
	newRunner := func() (*runner, *bytes.Buffer) {
		var out bytes.Buffer
		return &runner{ctx: context.Background(), out: &out}, &out
	}

	t.Run("a TCP emulator is not a phone", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		log := fakeADB(t, sdk, "localhost:5555\tdevice\nR58M\tdevice\n", map[string]string{"localhost:5555": "1\n\nranchu\n", "R58M": phone}, "Success\n", 0)
		r, out := newRunner()
		if err := runAndroid(r, a, apk, runOpts{phone: true}); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if calls := readLog(t, log); !strings.Contains(calls, "-s R58M install") || strings.Contains(calls, "-s localhost:5555 install") {
			t.Fatalf("installed on the wrong device:\n%s", calls)
		}
	})

	t.Run("an unusable phone is a lookup error and nothing is installed", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		log := fakeADB(t, sdk, "R58M\tunauthorized\n", nil, "", 0)
		r, out := newRunner()
		err := runAndroid(r, a, apk, runOpts{phone: true})
		var lookup *deviceLookupError
		if !errors.As(err, &lookup) || !strings.Contains(err.Error(), "Allow USB debugging") {
			t.Fatalf("err %v\n%s", err, out)
		}
		if strings.Contains(readLog(t, log), "install") {
			t.Fatal("install ran")
		}
	})

	t.Run("an install failure from adb gets its hint", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		fakeADB(t, sdk, "R58M\tdevice\n", map[string]string{"R58M": phone}, "Performing Streamed Install\nadb: failed to install Notes.apk: Failure [INSTALL_FAILED_VERSION_DOWNGRADE: Downgrade detected]\n", 1)
		r, out := newRunner()
		err := runAndroid(r, a, apk, runOpts{phone: true})
		if err == nil || !strings.Contains(err.Error(), "pass a higher --build-number") {
			t.Fatalf("err %v\n%s", err, out)
		}
	})

	t.Run("a signature conflict never removes the installed app", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		log := fakeADB(t, sdk, "R58M\tdevice\n", map[string]string{"R58M": phone}, "Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: signatures do not match]\n", 1)
		r, out := newRunner()
		err := runAndroid(r, a, apk, runOpts{phone: true})
		if err == nil {
			t.Fatalf("expected install failure\n%s", out)
		}
		for _, want := range []string{"different signing key", "different --id", "uninstall it yourself", "deletes its data", "-s R58M uninstall dev.example.notes"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error lacks %q: %v", want, err)
			}
		}
		calls := readLog(t, log)
		if strings.Count(calls, " install ") != 1 || strings.Contains(calls, "uninstall") || strings.Contains(calls, "am start") {
			t.Fatalf("unexpected adb calls:\n%s", calls)
		}
	})

	t.Run("a running AVD name beginning with emulator-", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		log := fakeADB(t, sdk, "emulator-5554\tdevice\n", nil, "", 0)
		r, _ := newRunner()
		serial, err := androidDevice(r, androidSDK{adb: filepath.Join(sdk, "platform-tools", "adb")}, "emulator-local", false)
		if err != nil || serial != "emulator-5554" || !strings.Contains(readLog(t, log), "-s emulator-5554 emu avd name") {
			t.Fatalf("serial %q, err %v\n%s", serial, err, readLog(t, log))
		}
	})

	t.Run("a named emulator that is not ready", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		fakeADB(t, sdk, "emulator-5554\toffline\n", nil, "", 0)
		r, out := newRunner()
		_, err := androidDevice(r, androidSDK{adb: filepath.Join(sdk, "platform-tools", "adb")}, "emulator-5554", false)
		if err == nil || !strings.Contains(err.Error(), "device emulator-5554 is offline: the emulator is still booting") {
			t.Fatalf("err %v\n%s", err, out)
		}
	})

	t.Run("an unusable phone is named when an emulator starts instead", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		fakeADB(t, sdk, "R58M\tunauthorized\n", nil, "", 0)
		r, out := newRunner()
		// The fake SDK's emulator cannot run, so listing AVDs fails after the note.
		_, _ = androidDevice(r, androidSDK{adb: filepath.Join(sdk, "platform-tools", "adb"), emulator: filepath.Join(sdk, "emulator", "emulator")}, "", false)
		if !strings.Contains(out.String(), "note: phone R58M is unauthorized and cannot be used, so an emulator starts instead") {
			t.Fatalf("no note:\n%s", out)
		}
	})

	t.Run("the chosen device is named when several are attached", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		fakeADB(t, sdk, "emulator-5554\tdevice\nR58M\tdevice\n", nil, "", 0)
		r, out := newRunner()
		serial, err := androidDevice(r, androidSDK{adb: filepath.Join(sdk, "platform-tools", "adb")}, "", false)
		if err != nil || serial != "emulator-5554" || !strings.Contains(out.String(), "using emulator-5554; also attached: R58M (choose with --device)") {
			t.Fatalf("serial %q, err %v\n%s", serial, err, out)
		}
	})
}

// dev reports what happened to the installed app after a failed install.
func TestDevInstallAndroidFailures(t *testing.T) {
	session := func(out *bytes.Buffer) *devSession {
		sdk, err := findAndroidSDK(false)
		if err != nil {
			t.Fatal(err)
		}
		return &devSession{ctx: context.Background(), out: out, a: app{ID: "dev.example.notes", Renderer: "native"}, platform: "android-emu", phone: true, serial: "R58M", sdk: sdk}
	}
	apk := filepath.Join(t.TempDir(), "Notes.apk")

	t.Run("lookup", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		fakeADB(t, sdk, "R58M\tunauthorized\n", nil, "", 0)
		var out bytes.Buffer
		err := session(&out).installAndroid(context.Background(), &runner{ctx: context.Background(), out: &out}, apk)
		if err == nil || !strings.Contains(err.Error(), "nothing was installed") || !strings.Contains(err.Error(), "Reconnect the device") {
			t.Fatalf("err %v\n%s", err, out.String())
		}
	})

	t.Run("signing mismatch", func(t *testing.T) {
		sdk, _ := fakeAndroidSDK(t)
		log := fakeADB(t, sdk, "R58M\tdevice\n", map[string]string{"R58M": "\n\nqcom\n"}, "Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: signatures do not match]\n", 1)
		var out bytes.Buffer
		s := session(&out)
		s.launched = true
		err := s.installAndroid(context.Background(), &runner{ctx: context.Background(), out: &out}, apk)
		if !errors.Is(err, errStopDev) {
			t.Fatalf("err %v\n%s", err, out.String())
		}
		for _, want := range []string{signingMismatch, "original signing key", "different --id", "deletes its data", "-s R58M uninstall dev.example.notes"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("missing %q in %v", want, err)
			}
		}
		if calls := readLog(t, log); strings.Contains(calls, "uninstall") || strings.Contains(calls, "am start") || strings.Count(calls, " install ") != 1 {
			t.Errorf("unexpected calls:\n%s", calls)
		}
	})
}

// A build for a phone without the SDK points at the phone's doctor run.
func TestAndroidDeviceBuildNamesItsDoctor(t *testing.T) {
	t.Setenv("ANDROID_HOME", t.TempDir())
	t.Setenv("ANDROID_SDK_ROOT", "")
	for platform, want := range map[string]string{"android-device": "doctor --platform android-device", "android-emu": "doctor --platform android-emu"} {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"build", "--platform", platform, "--pkg", notesPkg, "--out", t.TempDir()}, &stdout, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d\n%s\n%s", platform, code, stdout.String(), stderr.String())
		}
	}
}
