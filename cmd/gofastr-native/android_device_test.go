package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		{serial: "192.168.1.20:37099", state: "device"},
		{serial: "adb-R58M456-AbCd._adb-tls-connect._tcp", state: "device"},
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
	hint := androidInstallHint(map[string]bool{signingMismatch: true}, "dev.gofastr.notes", "R58M", "adb")
	for _, w := range []string{"different signing key", "different --id", "deletes its data", "adb -s R58M uninstall dev.gofastr.notes"} {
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

	probe := &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nemulator-5556\tdevice\nR58M999\tdevice\nZY22\tunauthorized\n"}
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

func TestDoctorDevicesWarnsAboutUnusableDevices(t *testing.T) {
	fakeAndroidSDK(t)
	probe := &doctorProbe{javac: "javac 17.0.9", adb: "List of devices attached\nR58M999\tdevice\nZY22\toffline\n"}
	code, out := runDoctorProbe(t, probe, doctorOptions{platform: "android-emu", devices: true, goos: "linux"})
	if code != 0 || !strings.Contains(out, "[info] device R58M999: attached") || !strings.Contains(out, "[warn] device ZY22: offline") {
		t.Fatalf("code %d\n%s", code, out)
	}
}

func TestAndroidDevicePlatform(t *testing.T) {
	t.Run("run dry run never boots an emulator", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		out := t.TempDir()
		code := run(context.Background(), []string{"run", "--platform", "android-device", "--pkg", notesPkg,
			"--id", "dev.gofastr.notes", "--name", "Notes", "--out", out, "--dry-run"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit %d\n%s\n%s", code, stdout.String(), stderr.String())
		}
		plan := strings.ReplaceAll(stdout.String(), "'", "")
		for _, w := range []string{"bind -target=android/arm64,android/amd64", "apksigner sign", "devices", "-s <phone-serial> install -r", "dev.gofastr.notes/.MainActivity", "stays installed"} {
			if !strings.Contains(plan, w) {
				t.Errorf("plan lacks %q:\n%s", w, plan)
			}
		}
		for _, w := range []string{"-list-avds", "boot the emulator", "emulator-5554"} {
			if strings.Contains(plan, w) {
				t.Errorf("plan contains %q:\n%s", w, plan)
			}
		}
	})
	t.Run("dev dry run pins a phone", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"dev", "--platform", "android-device", "--device", "R58M999", "--pkg", starterPkg, "--renderer", "native",
			"--out", t.TempDir(), "--dry-run"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit %d\n%s\n%s", code, stdout.String(), stderr.String())
		}
		plan := strings.ReplaceAll(stdout.String(), "'", "")
		for _, w := range []string{"on android-device", "device pinned for this session: R58M999", "-s R58M999 install -r"} {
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
		"0\n0\nexynos\n":        false,
		"":                      false,
		"\n\n1\n":               false, // a hardware name of 1 is not the qemu flag
	} {
		if got := looksLikeEmulator(out); got != want {
			t.Errorf("looksLikeEmulator(%q) = %v", out, got)
		}
	}
}

// An emulator attached with adb connect has no emulator- serial; the
// getprop answer keeps it from passing as a phone.
func TestTCPEmulatorIsNotAPhone(t *testing.T) {
	devices := parseADBDeviceStates("List of devices attached\nlocalhost:5555\tdevice\nR58M999\tdevice\nZY22\toffline\n")
	var asked []string
	markVirtualDevices(devices, "adb", func(name string, args ...string) (string, error) {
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
