package main

import (
	"bytes"
	"context"
	"debug/macho"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/devwatch"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/provision"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/report"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

const starterPkg = "../../examples/starter/starter"

var updateStarter = flag.Bool("update-starter", false, "rewrite examples/starter from the app scaffold")

func repoRoot(t *testing.T) string {
	t.Helper()
	return mustVal(filepath.Abs(filepath.Join("..", "..")))(t)
}

func runInit(t *testing.T, args ...string) (int, string, string) {
	return runCommand(t, initCommand, args...)
}

func runDev(t *testing.T, args ...string) (int, string, string) {
	return runCommand(t, devCommand, args...)
}

func fakeAndroidSDK(t *testing.T) (sdk, jdk string) {
	t.Helper()
	root := t.TempDir()
	sdk, jdk = filepath.Join(root, "sdk"), filepath.Join(root, "jdk")
	bat := func(name string) string {
		if runtime.GOOS == "windows" {
			return name + ".bat"
		}
		return name
	}
	for _, p := range []string{
		filepath.Join(sdk, "build-tools", "35.0.0", bat("d8")),
		filepath.Join(sdk, "build-tools", "35.0.0", projectfs.ExecutableName("aapt2")),
		filepath.Join(sdk, "build-tools", "35.0.0", projectfs.ExecutableName("zipalign")),
		filepath.Join(sdk, "build-tools", "35.0.0", bat("apksigner")),
		filepath.Join(sdk, "platforms", "android-35", "android.jar"),
		filepath.Join(sdk, "ndk", "27.2.12479018", "source.properties"),
		filepath.Join(sdk, "platform-tools", projectfs.ExecutableName("adb")),
		filepath.Join(sdk, "emulator", projectfs.ExecutableName("emulator")),
		filepath.Join(jdk, "bin", projectfs.ExecutableName("javac")),
		filepath.Join(jdk, "bin", projectfs.ExecutableName("keytool")),
	} {
		testWriteFile(t, p, nil, 0o700)
	}
	for k, v := range map[string]string{"ANDROID_HOME": sdk, "ANDROID_SDK_ROOT": "", "ANDROID_NDK_HOME": "", "JAVA_HOME": jdk, report.BundletoolEnv: ""} {
		t.Setenv(k, v)
	}
	return sdk, jdk
}

type doctorProbe struct {
	javac, adb string
	getprop    map[string]string
	calls      []string
}

func (p *doctorProbe) run(name string, args ...string) (string, error) {
	call := filepath.Base(name) + " " + strings.Join(args, " ")
	p.calls = append(p.calls, call)
	base := strings.TrimSuffix(filepath.Base(name), ".exe")
	switch {
	case base == "go" && len(args) > 0 && args[0] == "version":
		return "go version go1.27.0 windows/amd64\n", nil
	case base == "go" && len(args) > 0 && args[0] == "env":
		return "go1.27.0\nauto\n\n\n", nil
	case base == "emulator" && args[0] == "-list-avds":
		return "Pixel_9\n", nil
	case base == "emulator" && args[0] == "-accel-check":
		return "accel:\n0\nWHPX(10.0.19045) is installed and usable.\naccel\n", nil
	case base == "javac":
		return p.javac + "\n", nil
	case base == "adb" && p.adb != "" && len(args) == 1 && args[0] == "devices":
		return p.adb, nil
	case base == "adb" && len(args) == 4 && args[0] == "-s" && args[2] == "shell" && args[3] == devicekit.EmulatorProbe:
		if out, ok := p.getprop[args[1]]; ok {
			return out, nil
		}
	}
	return "", errors.New("unexpected probe: " + call)
}

func runDoctor(t *testing.T, javac string, o doctorOptions) (int, string, *doctorProbe) {
	t.Helper()
	probe := &doctorProbe{javac: javac}
	code, out := runDoctorProbe(t, probe, o)
	return code, out, probe
}

func runDoctorProbe(t *testing.T, probe *doctorProbe, o doctorOptions) (int, string) {
	t.Helper()
	var out bytes.Buffer
	return doctorWithOptions(&runner{ctx: context.Background(), out: &out, probe: probe.run}, o), out.String()
}

func readyDevice() devicekit.Device {
	return devicekit.Device{
		Platform: devicekit.IOS, Kind: devicekit.Physical, ID: "core-test-device", UDID: "test-udid",
		Name: "Authorized test iPhone", Type: "iPhone", State: "connected", Paired: true,
		DeveloperMode: "enabled", DDI: true, Available: true,
	}
}

func deviceReport(devices ...devicekit.Device) []byte {
	var entries []map[string]any
	for _, d := range devices {
		pairing, reality, platform := "unpaired", "", "iOS"
		if d.Paired {
			pairing = "paired"
		}
		if d.Kind == devicekit.Physical {
			reality = "physical"
		} else if d.Kind == devicekit.Simulator {
			reality = "simulated"
		}
		if d.Platform != devicekit.IOS {
			platform = string(d.Platform)
		}
		entries = append(entries, map[string]any{
			"identifier":           d.ID,
			"connectionProperties": map[string]any{"pairingState": pairing, "tunnelState": d.State},
			"deviceProperties":     map[string]any{"name": d.Name, "developerModeStatus": d.DeveloperMode, "ddiServicesAvailable": d.DDI},
			"hardwareProperties":   map[string]any{"udid": d.UDID, "platform": platform, "reality": reality, "deviceType": d.Type},
		})
	}
	b, _ := json.Marshal(map[string]any{"info": map[string]any{"outcome": "success"}, "result": map[string]any{"devices": entries}})
	return b
}

func provisioningFixture(expiry, application, team, device string) []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0"?><plist version="1.0"><dict>
<key>ExpirationDate</key><date>%s</date>
<key>Entitlements</key><dict><key>application-identifier</key><string>%s</string><key>com.apple.developer.team-identifier</key><string>%s</string></dict>
<key>ProvisionedDevices</key><array><string>%s</string></array>
</dict></plist>`, expiry, application, team, device))
}

type fakeTree struct {
	t       *testing.T
	clock   time.Time
	files   map[string]devwatch.Stamp
	tick    func(now time.Duration)
	start   time.Time
	cancel  context.CancelFunc
	limit   time.Duration
	builds  []time.Duration
	edits   int
	onBuild func(n int) error
}

func newFakeTree(t *testing.T) (*fakeTree, context.Context) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	start := time.Unix(1_000_000, 0)
	return &fakeTree{t: t, clock: start, start: start, files: map[string]devwatch.Stamp{"a.go": {Size: 1}}, cancel: cancel, limit: 10 * time.Second}, ctx
}

func (f *fakeTree) touch(path string) {
	f.edits++
	s := f.files[path]
	s.Size++
	s.Mod = f.clock.UnixNano()
	f.files[path] = s
}

func (f *fakeTree) loop(out *bytes.Buffer, poll, settle time.Duration) *devwatch.DevLoop {
	return &devwatch.DevLoop{
		Poll: poll, Settle: settle, MaxSettle: devMaxSettle, Out: out,
		Now: func() time.Time { return f.clock },
		Sleep: func(ctx context.Context, d time.Duration) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			f.clock = f.clock.Add(d)
			if f.clock.Sub(f.start) > f.limit {
				f.cancel()
				return context.Canceled
			}
			if f.tick != nil {
				f.tick(f.clock.Sub(f.start))
			}
			return nil
		},
		Scan: func() map[string]devwatch.Stamp {
			cp := make(map[string]devwatch.Stamp, len(f.files))
			for k, v := range f.files {
				cp[k] = v
			}
			return cp
		},
		Build: func(ctx context.Context) error {
			f.builds = append(f.builds, f.clock.Sub(f.start))
			if f.onBuild != nil {
				return f.onBuild(len(f.builds))
			}
			return nil
		},
	}
}

func TestDevLoopCoalescesABurstIntoOneBuild(t *testing.T) {
	f, ctx := newFakeTree(t)
	f.tick = func(time.Duration) {
		if f.edits < 50 {
			f.touch("a.go")
		}
	}
	var out bytes.Buffer
	if err := f.loop(&out, 10*time.Millisecond, 100*time.Millisecond).Run(ctx); !errors.Is(err, context.Canceled) || f.edits != 50 || len(f.builds) != 2 || !strings.Contains(out.String(), "changed: a.go") {
		t.Fatalf("err=%v edits=%d builds=%v out=%s", err, f.edits, f.builds, out.String())
	}
}

func TestDevLoopEditsDuringABuildCauseExactlyOneFollowUp(t *testing.T) {
	f, ctx := newFakeTree(t)
	f.tick = func(time.Duration) {
		if f.edits == 0 {
			f.touch("a.go")
		}
	}
	f.onBuild = func(n int) error {
		if n == 2 {
			f.touch("a.go")
			f.touch("b.go")
			f.touch("a.go")
		}
		return nil
	}
	if err := f.loop(&bytes.Buffer{}, 10*time.Millisecond, 50*time.Millisecond).Run(ctx); !errors.Is(err, context.Canceled) || len(f.builds) != 3 {
		t.Fatalf("err=%v builds=%v", err, f.builds)
	}
}

func TestDevLoopKeepsWatchingAfterAFailedBuild(t *testing.T) {
	f, ctx := newFakeTree(t)
	f.tick = func(now time.Duration) {
		if now == time.Second || now == 3*time.Second {
			f.touch("a.go")
		}
	}
	f.onBuild = func(n int) error {
		if n == 2 {
			return errors.New("build failed; the installed app was left as it is")
		}
		return nil
	}
	var out bytes.Buffer
	if err := f.loop(&out, 10*time.Millisecond, 50*time.Millisecond).Run(ctx); !errors.Is(err, context.Canceled) || len(f.builds) != 3 || !strings.Contains(out.String(), "build failed") || strings.Count(out.String(), "watching for changes") != 3 {
		t.Fatalf("err=%v builds=%v\n%s", err, f.builds, out.String())
	}
}

func TestDevLoopBuildsWithinTheSettleCapUnderConstantChanges(t *testing.T) {
	f, ctx := newFakeTree(t)
	f.limit = 5 * time.Second
	f.tick = func(now time.Duration) {
		if now%(100*time.Millisecond) == 0 {
			f.touch("a.go")
		}
	}
	if err := f.loop(&bytes.Buffer{}, 50*time.Millisecond, 400*time.Millisecond).Run(ctx); !errors.Is(err, context.Canceled) || len(f.builds) < 2 || f.builds[1] > 100*time.Millisecond+devMaxSettle+50*time.Millisecond {
		t.Fatalf("err=%v builds=%v", err, f.builds)
	}
}

func TestDevLoopStopsOnErrStopDevAndCancellation(t *testing.T) {
	f, ctx := newFakeTree(t)
	f.onBuild = func(int) error { return devwatch.ErrStopDev }
	if err := f.loop(&bytes.Buffer{}, 10*time.Millisecond, 0).Run(ctx); !errors.Is(err, devwatch.ErrStopDev) {
		t.Fatalf("want errStopDev, got %v", err)
	}
	f, ctx = newFakeTree(t)
	f.onBuild = func(int) error { f.cancel(); return errors.New("interrupted") }
	if err := f.loop(&bytes.Buffer{}, 10*time.Millisecond, 0).Run(ctx); !errors.Is(err, context.Canceled) || len(f.builds) != 1 {
		t.Fatalf("err=%v builds=%v", err, f.builds)
	}
}

func TestRebaseKeepsEditsMadeDuringTheBuild(t *testing.T) {
	dir, modDir := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(dir, "a.go"), "package a")
	old := devwatch.WatchSet{Dirs: []string{dir}}
	base := old.Fingerprint()
	mustWrite(t, filepath.Join(dir, "a.go"), "package a // edited")
	mustWrite(t, filepath.Join(dir, "b.go"), "package a")
	next := devwatch.WatchSet{Dirs: []string{dir}, Files: []string{filepath.Join(modDir, "go.mod")}}
	mustWrite(t, filepath.Join(modDir, "go.mod"), "module a")
	adjusted := devwatch.Rebase(base, old, next)
	changed := strings.Join(devwatch.ChangedPaths(adjusted, next.Fingerprint(), 10), " ")
	if devwatch.SameFingerprint(adjusted, next.Fingerprint()) || !strings.Contains(changed, "a.go") || !strings.Contains(changed, "b.go") || strings.Contains(changed, "go.mod") {
		t.Fatalf("changed after rebase: %s", changed)
	}
}

func TestMarkerWriterFindsNeedlesSplitAcrossWrites(t *testing.T) {
	var sink bytes.Buffer
	m := &markerWriter{w: &sink, needles: []string{signingMismatch, "INSTALL_FAILED"}}
	for _, chunk := range []string{"Failure [INSTALL_FAI", "LED_UPDATE_INCOMP", "ATIBLE: signatures do not match]\n"} {
		mustVal(m.Write([]byte(chunk)))(t)
	}
	if !m.found[signingMismatch] || !m.found["INSTALL_FAILED"] || !strings.Contains(sink.String(), "signatures do not match") {
		t.Fatalf("found=%v sink=%q", m.found, sink.String())
	}
}

func TestParseAndroidPackage(t *testing.T) {
	dumpsys := "Packages:\n  Package [dev.gofastr.other] (1):\n    lastUpdateTime=2026-01-01 00:00:00\n  Package [dev.gofastr.hello] (2):\n    versionCode=1\n    lastUpdateTime=2026-11-06 10:00:00\n"
	if got := parseAndroidPackage(dumpsys, "dev.gofastr.hello"); !got.present || got.lastUpdate != "2026-11-06 10:00:00" {
		t.Fatalf("parsed %+v", got)
	}
	if got := parseAndroidPackage("Unable to find package: dev.gofastr.hello\n", "dev.gofastr.hello"); got.present {
		t.Fatalf("missing package parsed %+v", got)
	}
}

func TestDevDryRunPlans(t *testing.T) {
	forbidden := []string{"uninstall", "pm clear", "force-stop", "simctl erase", "simctl uninstall"}
	for _, tc := range []struct {
		name               string
		args, want, avoids []string
	}{
		{"android", []string{"--platform", "android-emu", "--renderer", "native"},
			[]string{"device pinned for this session: emulator-5554", "android.intent.category.HOME", "install -r", "am start -W -n dev.gofastr.starter/.MainActivity", "best effort"}, nil},
		{"android without checkpoint", []string{"--platform", "android-emu", "--renderer", "native", "--no-checkpoint"},
			[]string{"install -r"}, []string{"android.intent.category.HOME"}},
		{"ios", []string{"--platform", "ios-sim", "--renderer", "native"},
			[]string{"simulator pinned for this session", "com.apple.Preferences", "simctl install", "launch --terminate-running-process"}, nil},
		{"go", []string{"--platform", "go", "--test"},
			[]string{"go vet", "go build", "go test ./..."}, []string{"install", "gomobile"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "dist")
			code, stdout, stderr := runDev(t, append(append([]string{}, tc.args...), "--pkg", starterPkg, "--out", out, "--dry-run")...)
			if code != 0 {
				t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
			}
			assertContainsAll(t, tc.name, stdout, tc.want...)
			assertNotContainsAny(t, tc.name, stdout, append(append([]string{}, forbidden...), tc.avoids...)...)
			assertNotExists(t, out)
		})
	}
}

func TestDevRejectsBadFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--platform", "ios-device", "--pkg", starterPkg}, "dev --platform"},
		{[]string{"--platform", "android-emu", "--pkg", starterPkg, "--screenshot", "x.png"}, "--screenshot"},
		{[]string{"--platform", "android-emu", "--pkg", starterPkg, "--wait", "1s"}, "--wait"},
		{[]string{"--platform", "android-device", "--pkg", starterPkg, "--wait", "1s"}, "--screenshot"},
		{[]string{"--platform", "go", "--pkg", starterPkg, "--logs"}, "--logs"},
		{[]string{"--platform", "android-emu", "--pkg", starterPkg, "--devices"}, "--devices"},
		{[]string{"--platform", "android-emu", "--pkg", starterPkg, "--poll", "1ms"}, "--poll"},
		{[]string{"--platform", "android-emu", "--pkg", starterPkg, "--settle", "1m"}, "--settle"},
		{[]string{"--platform", "android-emu"}, "--pkg"},
		{[]string{"--platform", "android-emu", "--pkg", starterPkg, "extra"}, "unexpected"},
	} {
		if code, _, stderr := runDev(t, tc.args...); code != 2 || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: code %d, stderr %q", tc.args, code, stderr)
		}
	}
}

func TestDeviceReadinessDoesNotTrustCachedDevices(t *testing.T) {
	for _, state := range []string{"ready", "unavailable", "disabled", "unpaired", "no-ddi", "simulator", "unknown-reality", "mac", "ipad", "unknown-tunnel"} {
		t.Run(state, func(t *testing.T) {
			d := readyDevice()
			switch state {
			case "unavailable":
				d.State = "unavailable"
			case "disabled":
				d.DeveloperMode = "disabled"
			case "unpaired":
				d.Paired = false
			case "no-ddi":
				d.DDI = false
			case "simulator":
				d.Kind = devicekit.Simulator
			case "unknown-reality":
				d.Kind = ""
			case "mac":
				d.Platform = "macos"
			case "ipad":
				d.Type = "iPad"
			case "unknown-tunnel":
				d.State = "future-state"
			}
			if usableDevice(d, "") != (state == "ready") || (state == "ipad" && !usableDevice(d, d.UDID)) {
				t.Fatalf("readiness mismatch for %s", state)
			}
			idle := state == "ready" || state == "unavailable" || state == "no-ddi" || state == "unknown-tunnel"
			if installableDevice(d, "") != idle {
				t.Fatalf("installability mismatch for %s", state)
			}
		})
	}
	d := readyDevice()
	second := d
	second.ID = "aaa"
	if devices, err := devicekit.ParseCoreDevices(deviceReport(d, second)); err != nil || len(devices) != 2 || devices[0].ID != "aaa" || !reflect.DeepEqual(devices[1], d) || usableDevice(d, "not-selected") {
		t.Fatal(devices, err)
	}
	var reportPath string
	devices, err := readDeviceReport(func(name string, args ...string) ([]byte, error) {
		if name != "xcrun" || strings.Join(args[:3], " ") != "devicectl list devices" {
			t.Fatal(name, args)
		}
		reportPath = args[len(args)-1]
		return nil, os.WriteFile(reportPath, deviceReport(d), 0o600)
	})
	if err != nil || len(devices) != 1 {
		t.Fatal(devices, err)
	}
	assertNotExists(t, filepath.Dir(reportPath))
}

func TestDeviceProvisioningGate(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	for _, sc := range []struct {
		name, exp, app, team, dev string
		devices                   []devicekit.Device
		ok                        bool
	}{
		{"valid", "2027-11-05T12:00:00Z", "TEAM.dev.example.test", "TEAM", "test-udid", []devicekit.Device{readyDevice()}, true},
		{"wildcard", "2027-11-05T12:00:00Z", "TEAM.dev.example.*", "TEAM", "test-udid", []devicekit.Device{readyDevice()}, true},
		{"expired", "2026-11-05T12:00:00Z", "TEAM.dev.example.test", "TEAM", "test-udid", []devicekit.Device{readyDevice()}, false},
		{"wrong-app", "2027-11-05T12:00:00Z", "TEAM.other.app", "TEAM", "test-udid", []devicekit.Device{readyDevice()}, false},
		{"wrong-team", "2027-11-05T12:00:00Z", "TEAM.dev.example.test", "OTHER", "test-udid", []devicekit.Device{readyDevice()}, false},
		{"wrong-device", "2027-11-05T12:00:00Z", "TEAM.dev.example.test", "TEAM", "another-udid", []devicekit.Device{readyDevice()}, false},
		{"no-usable-device", "2027-11-05T12:00:00Z", "TEAM.dev.example.test", "TEAM", "test-udid", nil, false},
	} {
		if _, err := provision.InspectProvisioning(provisioningFixture(sc.exp, sc.app, sc.team, sc.dev), "dev.example.test", "TEAM", sc.devices, now); (err == nil) != sc.ok {
			t.Fatalf("%s: %v", sc.name, err)
		}
	}
	if _, err := provision.InspectProvisioning([]byte(`<plist><array/></plist>`), "app", "TEAM", nil, now); err == nil {
		t.Fatal("invalid profile accepted")
	}
	if provision.SignatureTeam("TeamIdentifier=not set\n") != "" || provision.SignatureTeam("TeamIdentifier=TEAM\n") != "TEAM" {
		t.Fatal("signatureTeam failed")
	}
}

func TestDeviceDoctorCommandBoundaryAndDryRun(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("device doctor requires macOS")
	}
	dir := t.TempDir()
	appDir := filepath.Join(dir, "Existing.app")
	var exe bytes.Buffer
	for _, w := range []uint32{macho.Magic64, uint32(macho.CpuArm64), 0, uint32(macho.TypeExec), 0, 0, 0, 0} {
		_ = binary.Write(&exe, binary.LittleEndian, w)
	}
	info := `{"CFBundleIdentifier":"dev.example.test","CFBundleExecutable":"Existing","CFBundleSupportedPlatforms":["iPhoneOS"],"NSCameraUsageDescription":"Attach a photo","NSMicrophoneUsageDescription":"Attach a recording","CFBundleURLTypes":[{"CFBundleURLSchemes":["example-test"]}]}`
	for p, b := range map[string][]byte{
		filepath.Join(appDir, "Info.plist"): []byte(info), filepath.Join(appDir, "Existing"): exe.Bytes(),
		filepath.Join(appDir, "embedded.mobileprovision"): []byte("fixture only"),
		filepath.Join(dir, "devices.json"):                deviceReport(readyDevice()),
		filepath.Join(dir, "profile.xml"):                 provisioningFixture("2099-01-01T00:00:00Z", "TEAM.dev.example.test", "TEAM", "test-udid"),
	} {
		testWriteFile(t, p, b, 0o600)
	}
	bin := filepath.Join(dir, "bin")
	script := `#!/bin/sh
tool=$(basename "$0")
printf '%s %s\n' "$tool" "$*" >> "$DOCTOR_FIXTURE/commands.log"
case "$tool" in
  xcode-select) [ "$*" = '-p' ] || exit 21; echo /Applications/Xcode.app/Contents/Developer;;
  xcodebuild) [ "$*" = '-version' ] || exit 22; echo 'Xcode fixture';;
  xcrun) case "$*" in
      '--sdk iphoneos --show-sdk-path') echo /fixture/iphoneos.sdk;;
      '--sdk iphoneos --find swiftc') echo /fixture/swiftc;;
      'devicectl list devices --quiet --timeout 15 --json-output '*) for a in "$@"; do target="$a"; done; cp "$DOCTOR_FIXTURE/devices.json" "$target";;
      *) exit 23;;
    esac;;
  plutil) [ "$*" = "-convert json -o - $DOCTOR_APP/Info.plist" ] || exit 24; cat "$DOCTOR_APP/Info.plist";;
  codesign) case "$*" in
      "--verify --deep --strict $DOCTOR_APP") :;;
      "-d --verbose=4 $DOCTOR_APP") echo TeamIdentifier=TEAM; echo "Signature=${DOCTOR_SIGNATURE:-development}";;
      *) exit 25;;
    esac;;
  security) [ "$*" = "cms -D -i $DOCTOR_APP/embedded.mobileprovision" ] || exit 26; cat "$DOCTOR_FIXTURE/profile.xml";;
  *) exit 27;;
esac
`
	for _, tool := range []string{"xcode-select", "xcodebuild", "xcrun", "plutil", "codesign", "security"} {
		testWriteFile(t, filepath.Join(bin, tool), []byte(script), 0o700)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCTOR_FIXTURE", dir)
	t.Setenv("DOCTOR_APP", appDir)
	args := []string{"doctor", "--platform", "ios-device", "--app", appDir, "--require", "camera,microphone,notifications", "--url-scheme", "example-test"}
	assertCLI(t, 0, "", append(append([]string{}, args...), "--dry-run")...)
	assertNotExists(t, filepath.Join(dir, "commands.log"))
	if stdout, _ := assertCLI(t, 0, "", args...); strings.Contains(stdout, "FAIL:") || !strings.Contains(stdout, "NOT RUN: physical camera/microphone") {
		t.Fatalf("%s", stdout)
	}
	t.Setenv("DOCTOR_SIGNATURE", "adhoc")
	if code, _, _ := runCLI(t, args...); code == 0 {
		t.Fatal("ad-hoc signature passed readiness")
	}
	unavailable := readyDevice()
	unavailable.State = "unavailable"
	testWriteFile(t, filepath.Join(dir, "devices.json"), deviceReport(unavailable), 0o600)
	t.Setenv("DOCTOR_SIGNATURE", "development")
	if code, _, _ := runCLI(t, args...); code == 0 {
		t.Fatal("unavailable device passed readiness")
	}
	if mustReadStr(t, filepath.Join(appDir, "Info.plist")) != info {
		t.Fatal("doctor modified app")
	}
}

func TestDeviceDoctorUsageErrors(t *testing.T) {
	for _, extra := range [][]string{{"--require", "unknown"}, {"--require", "notifications"}, {"--require", "extensions"}, {"--url-scheme", "https"}, {"--pkg=-exec=oops"}} {
		assertCLI(t, 2, "", append([]string{"doctor", "--platform", "ios-device", "--dry-run"}, extra...)...)
	}
	assertCLI(t, 2, "", "doctor", "--platform", "unknown")
	if checks := inspectDeviceApp(deviceDoctorOptions{}, nil, nil, nil, time.Now()); len(checks) != 1 || checks[0].ok {
		t.Fatal("missing app treated as ready", checks)
	}
}

func TestDeviceAppRequiresDeclaredPurposesAndExactScheme(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "Info.plist"), "fixture")
	info := []byte(`{"CFBundleIdentifier":"dev.example.test","CFBundleExecutable":"../escape","CFBundleSupportedPlatforms":["iPhoneSimulator"],"NSCameraUsageDescription":" ","CFBundleURLTypes":[{"CFBundleURLSchemes":["other-app"]}]}`)
	checks := inspectDeviceApp(deviceDoctorOptions{app: dir, scheme: "example-test"}, map[string]bool{"camera": true, "microphone": true}, nil,
		func(name string, args ...string) ([]byte, error) {
			if name == "plutil" {
				return info, nil
			}
			return []byte("TeamIdentifier=not set\nSignature=adhoc\n"), nil
		}, time.Now())
	wanted := map[string]bool{"physical iOS bundle identity/platform": false, "arm64 Mach-O executable": false,
		"camera purpose string": false, "microphone purpose string": false, "expected reminder/deep-link scheme": false, "non-ad-hoc team signature": false}
	for _, item := range checks {
		if _, ok := wanted[item.name]; ok {
			if item.ok {
				t.Fatalf("invalid app passed %s", item.name)
			}
			wanted[item.name] = true
		}
	}
	for name, seen := range wanted {
		if !seen {
			t.Fatalf("missing gate %s", name)
		}
	}
}

func TestInitRejectsBadInputsAndCreatesNothing(t *testing.T) {
	parent := t.TempDir()
	existing := filepath.Join(parent, "taken")
	mustMkdir(t, existing)
	native, outA := "--native="+repoRoot(t), filepath.Join(parent, "a")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{native}, "--out"},
		{[]string{native, "--out", outA, "--module", "not a path"}, "--module"},
		{[]string{native, "--out", outA, "--module", nativeModulePath + "/x"}, "--module"},
		{[]string{native, "--out", filepath.Join(parent, "main")}, "--package"},
		{[]string{native, "--out", outA, "--package", "class"}, "--package"},
		{[]string{native, "--out", outA, "--package", "func"}, "--package"},
		{[]string{native, "--out", outA, "--package", "Hello"}, "--package"},
		{[]string{native, "--out", outA, "--package", "screens"}, "--package"},
		{[]string{native, "--out", filepath.Join(parent, "123")}, "--package"},
		{[]string{native, "--out", outA, "--id", "dev.gofastr.class"}, "--id"},
		{[]string{native, "--out", outA, "--id", "nodots"}, "--id"},
		{[]string{native, "--out", outA, "--name", "bad/name"}, "--name"},
		{[]string{native, "--out", existing}, "already exists"},
		{[]string{native, "--out", filepath.Join(parent, "missing", "app")}, "parent"},
		{[]string{"--native", filepath.Join(parent, "nope"), "--out", outA}, "--native"},
		{[]string{"--native", parent, "--out", outA}, "--native"},
	} {
		if code, _, stderr := runInit(t, tc.args...); code == 0 || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: code %d, stderr %q, want %q", tc.args, code, stderr, tc.want)
		}
	}
	if entries := mustVal(os.ReadDir(parent))(t); len(entries) != 1 {
		t.Fatalf("rejected inits created entries: %v", entries)
	}
}

func TestInitDryRunListsFilesAndWritesNothing(t *testing.T) {
	out := filepath.Join(t.TempDir(), "hello")
	code, stdout, stderr := runInit(t, "--out", out, "--native", repoRoot(t), "--dry-run")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	assertContainsAll(t, "init dry-run", stdout, ".gitignore", "README.md", "go.mod", filepath.Join("hello", "hello.go"), filepath.Join("screens", "screens_test.go"), "go mod tidy", "NOT RUN", "example.com/hello")
	assertNotExists(t, out)
}

func TestInitGoModPinsToolsAndReplace(t *testing.T) {
	nativeDir := filepath.Join(t.TempDir(), "gofastr-native")
	if runtime.GOOS == "windows" {
		nativeDir = `C:\src\gofastr-native`
	}
	s := appScaffold{Module: "example.com/hello", ImportBase: "example.com/hello", Package: "hello", ID: "dev.gofastr.hello", Name: "Hello",
		Native: nativeSource{dir: nativeDir}, GoVersion: "1.27.3"}
	files := mustVal(appScaffoldFiles(s))(t)
	assertContainsAll(t, "go.mod", string(files["go.mod"]), "module example.com/hello", "go 1.27.3", nativeModulePath+" "+placeholderVersion,
		"=> "+filepath.ToSlash(nativeDir), nativeModulePath+"/cmd/gofastr-native", "golang.org/x/mobile/cmd/gomobile", "golang.org/x/mobile/cmd/gobind")
	s.Native, s.CustomID, s.ID = nativeSource{version: "v0.2.0"}, true, "com.example.hello"
	files = mustVal(appScaffoldFiles(s))(t)
	if mod := string(files["go.mod"]); strings.Contains(mod, "replace") || !strings.Contains(mod, nativeModulePath+" v0.2.0") {
		t.Errorf("version mode go.mod:\n%s", mod)
	}
	assertContainsAll(t, "README.md", string(files["README.md"]), "--pkg ./hello --id com.example.hello")
}

func TestInitRollsBackOnWriteFailure(t *testing.T) {
	files := mustVal(appScaffoldFiles(appScaffold{Module: "example.com/hello", ImportBase: "example.com/hello", Package: "hello", ID: "dev.gofastr.hello", Name: "Hello",
		Native: nativeSource{version: "v0.1.0"}, GoVersion: "1.27"}))(t)
	parent := t.TempDir()
	dir, writes := filepath.Join(parent, "hello"), 0
	err := writeScaffold(dir, files, func(path string, content []byte) error {
		if writes++; writes == 5 {
			return errors.New("disk full")
		}
		return writeNewScaffoldFile(path, content)
	})
	if err == nil || writes != 5 {
		t.Fatalf("writes %d, err %v", writes, err)
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 0 {
		t.Fatalf("rollback left %v", entries)
	}
	if err := writeScaffold(dir, map[string][]byte{"../escape.go": nil}, writeNewScaffoldFile); err == nil {
		t.Fatal("escape path accepted")
	}
}

func TestStarterExampleMatchesScaffold(t *testing.T) {
	files := mustVal(appScaffoldSources(starterScaffold()))(t)
	dir := filepath.Join(repoRoot(t), "examples", "starter")
	for name, want := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if *updateStarter {
			mustMkdir(t, filepath.Dir(p))
			must(t, os.WriteFile(p, want, 0o644))
			continue
		}
		if got, err := os.ReadFile(p); err != nil || !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
			t.Errorf("%s differs from scaffold (run -update-starter): %v", p, err)
		}
	}
}

func TestInitScaffoldBuildsAndTests(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds a new module")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	out := filepath.Join(t.TempDir(), "gfnhello")
	code, stdout, stderr := runInit(t, "--out", out, "--native", repoRoot(t), "--name", "GFN Hello")
	goCmd := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = out
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, b)
		}
		return string(b)
	}
	if code != 0 {
		if !strings.Contains(stdout+stderr, "module lookup disabled") {
			t.Fatalf("init: %d\n%s\n%s", code, stdout, stderr)
		}
		goCmd("mod", "tidy", "-e")
	}
	goCmd("vet", "./...")
	goCmd("test", "./...")
	plan := goCmd("tool", "gofastr-native", "build", "--platform", "android-emu", "--renderer", "native", "--pkg", "./gfnhello", "--name", "GFN Hello", "--dry-run")
	assertContainsAll(t, "dry-run plan", plan, "gomobile", "dev.gofastr.gfnhello")
	set := mustVal(computeWatchSet(&runner{ctx: context.Background(), out: &bytes.Buffer{}, dir: out}, []watchQuery{{dir: out, pattern: "./gfnhello"}}, []string{filepath.Join(out, "dist")}, ""))(t)
	evaluated, _ := filepath.EvalSymlinks(out)
	has := func(list []string, want string) bool {
		for _, item := range list {
			if strings.EqualFold(item, want) {
				return true
			}
		}
		return false
	}
	for _, want := range []string{filepath.Join(evaluated, "screens"), filepath.Join(evaluated, "gfnhello"), filepath.Join(repoRoot(t), "nativeui")} {
		if !has(set.Dirs, want) {
			t.Errorf("watch set lacks %s: %v", want, set.Dirs)
		}
	}
	if !has(set.Files, filepath.Join(evaluated, "go.mod")) {
		t.Errorf("watch set lacks go.mod: %v", set.Files)
	}
	cache, _ := exec.Command("go", "env", "GOMODCACHE").Output()
	for _, dir := range set.Dirs {
		if devwatch.PathWithin(strings.TrimSpace(string(cache)), dir) || strings.Contains(dir, string(filepath.Separator)+"dist") {
			t.Errorf("watch set includes %s", dir)
		}
	}
}

func TestDoctorReleaseToolsNeverFailADebugSetup(t *testing.T) {
	_, jdk := fakeAndroidSDK(t)
	t.Setenv("PATH", t.TempDir())
	if code, out, _ := runDoctor(t, "javac 17.0.9", doctorOptions{platform: "android-emu", goos: "windows"}); code != 0 || !strings.Contains(out, "[warn] jarsigner") || !strings.Contains(out, "[info] bundletool: not configured") {
		t.Fatalf("code %d\n%s", code, out)
	}
	testWriteFile(t, filepath.Join(jdk, "bin", projectfs.ExecutableName("jarsigner")), nil, 0o700)
	t.Setenv(report.BundletoolEnv, filepath.Join(jdk, "missing-bundletool.jar"))
	if code, out, _ := runDoctor(t, "javac 17.0.9", doctorOptions{platform: "android-emu", goos: "windows"}); code != 1 || !strings.Contains(out, "[info] jarsigner") || !strings.Contains(out, "[MISS] "+report.BundletoolEnv+" names a file") {
		t.Fatalf("missing bundletool: code %d\n%s", code, out)
	}
}

func TestDoctorRequiresJavac17(t *testing.T) {
	fakeAndroidSDK(t)
	if code, out, _ := runDoctor(t, "javac 11.0.2", doctorOptions{platform: "android-emu", goos: "windows"}); code != 1 || !strings.Contains(out, "[MISS] javac 17 or newer: javac 11.0.2") || !strings.Contains(out, "from JAVA_HOME") {
		t.Fatalf("javac 11: code %d\n%s", code, out)
	}
	if code, out, _ := runDoctor(t, "javac 17.0.9", doctorOptions{platform: "android-emu", goos: "windows"}); code != 0 || !strings.Contains(out, "[ok  ] javac 17 or newer") || !strings.Contains(out, "next: gofastr-native init") {
		t.Fatalf("javac 17: code %d\n%s", code, out)
	}
	for _, tc := range []struct {
		in   string
		want int
	}{{"javac 1.8.0_292", 8}, {"javac 21", 21}, {"javac 17.0.9", 17}, {"no javac", 0}} {
		if got := javacMajor(tc.in); got != tc.want {
			t.Errorf("javacMajor(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestDoctorReportsTheSDKSourceAndConflicts(t *testing.T) {
	sdk, _ := fakeAndroidSDK(t)
	if code, out, _ := runDoctor(t, "javac 17.0.9", doctorOptions{platform: "android-emu", goos: "windows"}); code != 0 || !strings.Contains(out, "[info] Android SDK root: "+sdk+" (from ANDROID_HOME)") {
		t.Fatalf("code %d\n%s", code, out)
	}
	t.Setenv("ANDROID_SDK_ROOT", filepath.Join(sdk, "elsewhere"))
	if code, out, _ := runDoctor(t, "javac 17.0.9", doctorOptions{platform: "android-emu", goos: "windows"}); code != 0 || !strings.Contains(out, "[warn] ANDROID_HOME and ANDROID_SDK_ROOT differ") {
		t.Fatalf("warning failed doctor: code %d\n%s", code, out)
	}
	t.Setenv("ANDROID_NDK_HOME", filepath.Join(sdk, "no-such-ndk"))
	if code, out, _ := runDoctor(t, "javac 17.0.9", doctorOptions{platform: "android-emu", goos: "windows"}); code != 1 || !strings.Contains(out, "[MISS] ANDROID_NDK_HOME") {
		t.Fatalf("missing NDK: code %d\n%s", code, out)
	}
}

func TestDoctorStartsNoADBServerWithoutDevices(t *testing.T) {
	fakeAndroidSDK(t)
	_, out, probe := runDoctor(t, "javac 17.0.9", doctorOptions{platform: "android-emu", goos: "windows"})
	for _, call := range probe.calls {
		if strings.HasPrefix(call, projectfs.ExecutableName("adb")) {
			t.Errorf("doctor ran %q without --devices", call)
		}
	}
	assertContainsAll(t, "doctor output", out, "doctor --devices", "[info] emulator acceleration: WHPX")
}

func TestAndroidFixMatchesTheHostShell(t *testing.T) {
	assertContainsAll(t, "windows fix", androidFixFor("windows", false), "$env:ANDROID_HOME = ", "SetEnvironmentVariable")
	assertNotContainsAny(t, "windows fix", androidFixFor("windows", false), "export ")
	for _, goos := range []string{"darwin", "linux"} {
		fix := androidFixFor(goos, false)
		assertContainsAll(t, goos+" fix", fix, "export ANDROID_HOME=")
		assertNotContainsAny(t, goos+" fix", fix, "$env:")
	}
}

func TestDoctorModuleProbeDoesNotUpdateManifest(t *testing.T) {
	requireGo(t)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":           "module example.com/doctor-readonly\n\ngo 1.22\n\nreplace example.com/helper => ./helper\n",
		"app.go":           "package app\nimport _ \"example.com/helper\"\n",
		"helper/go.mod":    "module example.com/helper\n\ngo 1.22\n",
		"helper/helper.go": "package helper\n",
	}
	for name, content := range files {
		mustWrite(t, filepath.Join(dir, filepath.FromSlash(name)), content)
	}
	_, _ = (&runner{ctx: context.Background(), dir: dir}).query("go", "list", "./...")
	if mustReadStr(t, filepath.Join(dir, "go.mod")) != files["go.mod"] {
		t.Fatalf("doctor modified go.mod")
	}
	assertNotExists(t, filepath.Join(dir, "go.sum"))
}
