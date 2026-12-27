package devicekit

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

const (
	phoneID = "00000000-0000-4000-8000-000000000001"
	simID   = "00000000-0000-4000-8000-000000000002"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	mustErr(t, err)
	return content
}

func rewrite(t *testing.T, edit func(device map[string]any)) []byte {
	t.Helper()
	var report map[string]any
	mustErr(t, json.Unmarshal(fixture(t, "devicectl-devices-xcode27.json"), &report))
	for _, d := range report["result"].(map[string]any)["devices"].([]any) {
		edit(d.(map[string]any))
	}
	content, err := json.Marshal(report)
	mustErr(t, err)
	return content
}

var wantPhone = Device{
	Platform: IOS, Kind: Physical, ID: phoneID, UDID: "00008160-000000000000000A",
	Name: "Test iPhone", Type: "iPhone", Model: "iPhone 18 Pro Max", OSVersion: "27.2.1",
	Transport: Network, State: "disconnected", Paired: true, DeveloperMode: "enabled", Available: true,
}

func TestParseCoreDevicesXcode27(t *testing.T) {
	devices, err := ParseCoreDevices(fixture(t, "devicectl-devices-xcode27.json"))
	mustErr(t, err)
	mustErrIf(t, len(devices) != 2, "got %d devices", len(devices))
	if !reflect.DeepEqual(devices[0], wantPhone) {
		t.Fatalf("phone:\n got %+v\nwant %+v", devices[0], wantPhone)
	}
	sim := devices[1]
	mustErrIf(t, sim.ID != simID || sim.Kind != Simulator || sim.UDID != simID || sim.Name != "iPhone 17 Pro" || sim.OSVersion != "26.5" || sim.Transport != "", "simulator: %+v", sim)
}

func TestParseCoreDevicesEitherShape(t *testing.T) {
	for name, edit := range map[string]func(map[string]any){
		"deprecated blocks only": func(d map[string]any) { delete(d, "properties") },
		"properties block only": func(d map[string]any) {
			delete(d, "connectionProperties")
			delete(d, "deviceProperties")
			delete(d, "hardwareProperties")
		},
	} {
		t.Run(name, func(t *testing.T) {
			devices, err := ParseCoreDevices(rewrite(t, edit))
			mustErr(t, err)
			if !reflect.DeepEqual(devices[0], wantPhone) {
				t.Fatalf("\n got %+v\nwant %+v", devices[0], wantPhone)
			}
		})
	}
}

func TestParseCoreDevicesConnectedOverUSB(t *testing.T) {
	devices, err := ParseCoreDevices(rewrite(t, func(d map[string]any) {
		d["deviceProperties"].(map[string]any)["ddiServicesAvailable"] = true
		d["connectionProperties"].(map[string]any)["transportType"] = "wired"
		p := d["properties"].(map[string]any)
		p["connection"].(map[string]any)["transportType"] = "wired"
		p["connection"].(map[string]any)["state"] = "connected"
		p["state"].(map[string]any)["developerModeStatus"] = map[string]any{"disabled": map[string]any{}}
	}))
	mustErr(t, err)
	phone := devices[0]
	mustErrIf(t, !phone.DDI || phone.Transport != USB || phone.State != "connected" || phone.DeveloperMode != "disabled" || phone.Ready(), "%+v", phone)
}

func TestPhoneReadiness(t *testing.T) {
	mustErrIf(t, !wantPhone.Ready(), "a paired phone on the local network with Developer Mode on is ready, tunnel open or not")
	devices, err := ParseCoreDevices(rewrite(t, func(d map[string]any) {
		delete(d["connectionProperties"].(map[string]any), "transportType")
		delete(d["properties"].(map[string]any)["connection"].(map[string]any), "transportType")
	}))
	mustErr(t, err)
	if devices[0].Transport != "" || devices[0].Ready() {
		t.Fatalf("a phone devicectl cannot reach is not ready: %+v", devices[0])
	}
}

func TestParseCoreDevicesUnknownReality(t *testing.T) {
	devices, err := ParseCoreDevices(rewrite(t, func(d map[string]any) {
		delete(d["hardwareProperties"].(map[string]any), "reality")
		delete(d["properties"].(map[string]any)["hardware"].(map[string]any), "reality")
	}))
	mustErr(t, err)
	for _, d := range devices {
		mustErrLogIf(t, d.Kind != "", "%s: kind %q from a report without reality", d.ID, d.Kind)
	}
}

func TestParseCoreDevicesRejectsBadReports(t *testing.T) {
	for _, bad := range []string{`{}`, `{"info":{"outcome":"failure"},"result":{"devices":[]}}`, `{"result":{"devices":[]}}`, "not JSON"} {
		if _, err := ParseCoreDevices([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, err := ParseCoreDevices(make([]byte, maxReport+1)); err == nil {
		t.Error("accepted an oversized report")
	}
}

func TestParseCoreDeviceApps(t *testing.T) {
	apps, err := ParseCoreDeviceApps(fixture(t, "devicectl-apps.json"))
	mustErr(t, err)
	want := []App{{ID: "dev.gofastr.chordharp", Name: "Chord Harp", Version: "0.1.0", Build: "1",
		Path: "/private/var/containers/Bundle/Application/00000000-0000-4000-8000-0000000000AA/Chordharp.app"}}
	mustErrIf(t, !reflect.DeepEqual(apps, want), "\n got %+v\nwant %+v", apps, want)
	notOurs := `{"info":{"outcome":"success"},"result":{"apps":[{"bundleIdentifier":"com.example.store","builtByDeveloper":false}]}}`
	if apps, err := ParseCoreDeviceApps([]byte(notOurs)); err != nil || len(apps) != 0 {
		t.Fatalf("store app listed: %v %v", apps, err)
	}
}

func TestParseSimulators(t *testing.T) {
	devices, err := ParseSimulators(fixture(t, "simctl-devices.json"))
	mustErr(t, err)
	want := []Device{{Platform: IOS, Kind: Simulator, ID: simID, UDID: simID, Name: "iPhone 17 Pro", Type: "iPhone",
		Model: "iPhone 17 Pro", OSVersion: "26.5", State: "Booted", Available: true}}
	mustErrIf(t, !reflect.DeepEqual(devices, want), "\n got %+v\nwant %+v", devices, want)
	mustErrLogIf(t, !devices[0].Ready(), "a booted simulator is ready")
	mixed := `{"devices":{
	  "com.apple.CoreSimulator.SimRuntime.watchOS-11-0":[{"udid":"W","name":"Watch","state":"Shutdown","isAvailable":true}],
	  "com.apple.CoreSimulator.SimRuntime.iOS-18-2":[{"udid":"B","name":"iPad Air","state":"Shutdown","isAvailable":false,"deviceTypeIdentifier":"com.apple.CoreSimulator.SimDeviceType.iPad-Air-11-inch-M2"}]}}`
	devices, err = ParseSimulators([]byte(mixed))
	mustErr(t, err)
	mustErrIf(t, len(devices) != 1 || devices[0].ID != "B" || devices[0].Type != "iPad" || devices[0].OSVersion != "18.2" || devices[0].Available || devices[0].Ready(),
		"%+v", devices)
	if _, err := ParseSimulators([]byte(`{}`)); err == nil {
		t.Error("accepted a report with no devices")
	}
}

func TestParseSimulatorApps(t *testing.T) {
	apps, err := ParseSimulatorApps(fixture(t, "simctl-listapps.json"))
	mustErr(t, err)
	var ids []string
	for _, a := range apps {
		ids = append(ids, a.ID)
		mustErrLogIf(t, a.Version != "0.1.0" || a.Build != "1" || !strings.HasSuffix(a.Path, ".app") || a.Executable == "", "%+v", a)
	}
	mustErrIf(t, strings.Join(slices.Sorted(slices.Values(ids)), ",") != "dev.gofastr.chordharp,dev.gofastr.notesmobile", "user apps: %v", ids)
}

func TestParseADBDevices(t *testing.T) {
	listing := `List of devices attached
emulator-5554          device product:sdk_gphone64_arm64 model:sdk_gphone64_arm64 device:emu64a transport_id:1
R5CT0000000            device usb:1-1 product:p3sxxx model:SM_S918B device:dm3q transport_id:2
192.168.1.20:5555      offline transport_id:3
adb-R5CT0000000-AbCdEf._adb-tls-connect._tcp device product:p3sxxx model:SM_S918B device:dm3q transport_id:4
0123456789ABCDEF       unauthorized usb:1-2 transport_id:5
FEDCBA9876543210       no permissions (missing udev rules? user is in the plugdev group); see [http://developer.android.com/tools/device.html] usb:1-3 transport_id:6
* daemon started successfully
`
	devices := ParseADBDevices(listing)
	type row struct {
		id, state, model string
		kind             Kind
		transport        Transport
	}
	want := []row{
		{"emulator-5554", "device", "sdk gphone64 arm64", Emulator, ""},
		{"R5CT0000000", "device", "SM S918B", Physical, USB},
		{"192.168.1.20:5555", "offline", "", Physical, Network},
		{"adb-R5CT0000000-AbCdEf._adb-tls-connect._tcp", "device", "SM S918B", Physical, Network},
		{"0123456789ABCDEF", "unauthorized", "", Physical, USB},
		{"FEDCBA9876543210", "no permissions (missing udev rules? user is in the plugdev group); see [http://developer.android.com/tools/device.html]", "", Physical, USB},
	}
	mustErrIf(t, len(devices) != len(want), "got %d devices: %+v", len(devices), devices)
	for i, w := range want {
		d := devices[i]
		if (row{d.ID, d.State, d.Model, d.Kind, d.Transport}) != w {
			t.Errorf("%d:\n got %+v\nwant %+v", i, row{d.ID, d.State, d.Model, d.Kind, d.Transport}, w)
		}
		if d.Ready() != (w.state == "device") {
			t.Errorf("%s: Ready() = %v", d.ID, d.Ready())
		}
	}
	plain := ParseADBDevices("List of devices attached\nemulator-5554\tdevice\nR5CT0000000\tunauthorized\n\n")
	mustErrIf(t, len(plain) != 2 || plain[0].State != "device" || plain[1].State != "unauthorized", "%+v", plain)
}

func TestCompleteEmulatorProbe(t *testing.T) {
	for out, want := range map[string]bool{
		"\n\nqcom\n":          true,
		"0\r\n\r\nexynos\r\n": true,
		"\n1\nranchu\n":       true,
		"":                    false,
		"ranchu\n":            false,
		"\n\n\n":              false,
		"\n\nran":             false,
		"error\n\nqcom\n":     false,
		"\n\nqcom\nextra\n":   false,
	} {
		mustErrLogIf(t, CompleteEmulatorProbe(out) != want, "CompleteEmulatorProbe(%q) != %v", out, want)
	}
}

func TestLooksLikeEmulator(t *testing.T) {
	for out, want := range map[string]bool{
		"1\n\nranchu\n":      true,
		"\n1\nqcom\n":        true,
		"\n\ngoldfish\n":     true,
		"\n\nqcom\n14\nP\n":  false,
		"\r\n\r\nvbox86\r\n": true,
		"":                   false,
	} {
		mustErrLogIf(t, LooksLikeEmulator(out) != want, "LooksLikeEmulator(%q) != %v", out, want)
	}
}

func TestParsePackages(t *testing.T) {
	out := "package:dev.gofastr.chordharp versionCode:1\r\npackage:com.callstack.agentdevice.imehelper versionCode:21036\r\n\r\n"
	want := []App{{ID: "dev.gofastr.chordharp", Build: "1"}, {ID: "com.callstack.agentdevice.imehelper", Build: "21036"}}
	if got := ParsePackages(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
}

type call struct {
	out []byte
	err error
}

func fakeTools(t *testing.T, table map[string]call) (Tools, *[]string) {
	var ran []string
	return Tools{ADB: "adb", Exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
		line := name + " " + strings.Join(args, " ")
		var jsonOut string
		for i, a := range args {
			if a == "--json-output" && i+1 < len(args) {
				jsonOut = args[i+1]
				line = name + " " + strings.Join(args[:i], " ")
			}
		}
		if strings.HasPrefix(line, "plutil ") {
			line = "plutil"
		}
		ran = append(ran, line)
		c, ok := table[line]
		if !ok {
			t.Errorf("unexpected command %q", line)
			return nil, errors.New("unexpected")
		}
		if jsonOut != "" && c.err == nil {
			return nil, os.WriteFile(jsonOut, c.out, 0o600)
		}
		return c.out, c.err
	}}, &ran
}

func TestToolsListAndApps(t *testing.T) {
	tools, ran := fakeTools(t, map[string]call{
		"xcrun devicectl list devices --quiet --timeout 15":                              {out: fixture(t, "devicectl-devices-xcode27.json")},
		"xcrun simctl list devices --json":                                               {out: fixture(t, "simctl-devices.json")},
		"adb devices -l":                                                                 {out: []byte("List of devices attached\nemulator-5554 device product:sdk_gphone64_arm64 model:sdk_gphone64_arm64 device:emu64a transport_id:1\nR5CT0000000 unauthorized usb:1-1 transport_id:2\n")},
		"adb -s emulator-5554 shell " + androidProbe:                                     {out: []byte("1\n\nranchu\n15\nsdk_gphone64_arm64\n")},
		"adb -s emulator-5554 emu avd name":                                              {out: []byte("chordharp_api35\r\nOK\r\n")},
		"xcrun devicectl device info apps --device " + phoneID + " --quiet --timeout 30": {out: fixture(t, "devicectl-apps.json")},
		"xcrun simctl listapps " + simID:                                                 {out: []byte("{ \"old-style\" = \"plist\"; }")},
		"plutil":                                                                         {out: fixture(t, "simctl-listapps.json")},
		"adb -s emulator-5554 shell pm list packages -3 --show-versioncode":              {out: []byte("package:dev.gofastr.chordharp versionCode:1\n")},
	})
	ctx := context.Background()
	devices, errs := tools.List(ctx)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	var got []string
	for _, d := range devices {
		got = append(got, string(d.Platform)+"/"+string(d.Kind)+"/"+d.Name)
	}
	want := "ios/physical/Test iPhone,ios/simulator/iPhone 17 Pro,android/physical/R5CT0000000,android/emulator/chordharp_api35"
	if strings.Join(got, ",") != want {
		t.Fatalf("order:\n got %s\nwant %s", strings.Join(got, ","), want)
	}
	emulator := devices[3]
	mustErrIf(t, emulator.OSVersion != "15" || emulator.Model != "sdk_gphone64_arm64" || !emulator.Ready(), "%+v", emulator)
	for _, d := range devices {
		if !d.Ready() {
			continue
		}
		apps, err := tools.Apps(ctx, d)
		if err != nil || len(apps) == 0 || apps[0].ID != "dev.gofastr.chordharp" {
			t.Errorf("%s: %+v %v", d.Name, apps, err)
		}
	}
	for _, line := range *ran {
		for _, verb := range []string{" install", " uninstall", " launch", " boot", " pair", " reboot"} {
			mustErrLogIf(t, strings.Contains(line, verb), "ran a command that changes a device: %s", line)
		}
	}
}

func TestToolsListKeepsOtherSources(t *testing.T) {
	tools, _ := fakeTools(t, map[string]call{
		"xcrun devicectl list devices --quiet --timeout 15": {err: errors.New("devicectl crashed")},
		"xcrun simctl list devices --json":                  {out: fixture(t, "simctl-devices.json")},
		"adb devices -l":                                    {out: []byte("List of devices attached\n\n")},
	})
	devices, errs := tools.List(context.Background())
	mustErrIf(t, len(errs) != 1 || !strings.Contains(errs[0].Error(), "devicectl crashed"), "errs: %v", errs)
	mustErrIf(t, len(devices) != 1 || devices[0].Kind != Simulator, "devices: %+v", devices)
}

func TestToolsWithoutADB(t *testing.T) {
	t.Setenv("ANDROID_HOME", t.TempDir())
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("PATH", t.TempDir())
	if _, err := (Tools{}).AndroidDevices(context.Background()); !errors.Is(err, ErrToolMissing) {
		t.Fatalf("err = %v", err)
	}
}

func TestFindADB(t *testing.T) {
	root := t.TempDir()
	name := "adb"
	if runtime.GOOS == "windows" {
		name = "adb.exe"
	}
	adb := filepath.Join(root, "platform-tools", name)
	mustErr(t, os.MkdirAll(filepath.Dir(adb), 0o755))
	mustErr(t, os.WriteFile(adb, nil, 0o755))
	t.Setenv("ANDROID_HOME", root)
	if got := FindADB(); got != adb {
		t.Fatalf("FindADB() = %q", got)
	}
}

var (
	testPhone = Device{Platform: IOS, Kind: Physical, ID: "PHONE", Name: "Phone"}
	testSim   = Device{Platform: IOS, Kind: Simulator, ID: "SIM", Name: "Sim"}
	testEmu   = Device{Platform: Android, Kind: Emulator, ID: "emulator-5554", Name: "Emu"}
)

func TestLaunch(t *testing.T) {
	tools, ran := fakeTools(t, map[string]call{
		"xcrun devicectl device process launch --device PHONE --terminate-existing dev.example.notes": {},
		"xcrun simctl launch --terminate-running-process SIM dev.example.notes":                       {},
		"adb -s emulator-5554 shell cmd package resolve-activity --brief -c android.intent.category.LAUNCHER dev.example.notes": {
			out: []byte("priority=0 preferredOrder=0\ndev.example.notes/.MainActivity\n")},
		"adb -s emulator-5554 shell am start -S -W -n dev.example.notes/.MainActivity": {out: []byte("Status: ok\n")},
	})
	ctx := context.Background()
	for _, d := range []Device{testPhone, testSim, testEmu} {
		if err := tools.Launch(ctx, d, "dev.example.notes"); err != nil {
			t.Errorf("%s: %v", d.Name, err)
		}
	}
	if len(*ran) != 4 {
		t.Fatalf("ran %q", *ran)
	}
}

func TestLaunchAndroidFailures(t *testing.T) {
	tools, _ := fakeTools(t, map[string]call{
		"adb -s emulator-5554 shell cmd package resolve-activity --brief -c android.intent.category.LAUNCHER dev.example.gone": {
			out: []byte("No activity found\n")},
		"adb -s emulator-5554 shell cmd package resolve-activity --brief -c android.intent.category.LAUNCHER dev.example.notes": {
			out: []byte("dev.example.notes/.MainActivity\n")},
		"adb -s emulator-5554 shell am start -S -W -n dev.example.notes/.MainActivity": {out: []byte("Starting: Intent\nError: Activity class does not exist.\n")}})
	ctx := context.Background()
	if err := tools.Launch(ctx, testEmu, "dev.example.gone"); err == nil || !strings.Contains(err.Error(), "no launcher activity") {
		t.Errorf("missing app: %v", err)
	}
	if err := tools.Launch(ctx, testEmu, "dev.example.notes"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("am error: %v", err)
	}
}

func TestInstall(t *testing.T) {
	tools, ran := fakeTools(t, map[string]call{
		"xcrun devicectl device install app --device PHONE dist/Notes.app": {},
		"xcrun simctl install SIM dist/Notes.app/":                         {},
		"adb -s emulator-5554 install -r --no-incremental dist/notes.apk":  {out: []byte("Performing Streamed Install\nSuccess\n")},
	})
	ctx := context.Background()
	for _, c := range []struct {
		d    Device
		path string
	}{{testPhone, "dist/Notes.app"}, {testSim, "dist/Notes.app/"}, {testEmu, "dist/notes.apk"}} {
		if err := tools.Install(ctx, c.d, c.path); err != nil {
			t.Errorf("%s: %v", c.d.Name, err)
		}
	}
	if len(*ran) != 3 {
		t.Fatalf("ran %q", *ran)
	}
	for _, c := range []struct {
		d    Device
		path string
	}{{testPhone, "dist/Notes.ipa"}, {testEmu, "dist/Notes.app"}, {testSim, "dist/notes.aab"}} {
		if err := tools.Install(ctx, c.d, c.path); err == nil {
			t.Errorf("%s accepted %s", c.d.Name, c.path)
		}
	}
}

func TestInstallAndroidFailure(t *testing.T) {
	tools, _ := fakeTools(t, map[string]call{
		"adb -s emulator-5554 install -r --no-incremental notes.apk": {out: []byte("Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: signatures do not match]\n")},
	})
	err := tools.Install(context.Background(), testEmu, "notes.apk")
	mustErrIf(t, err == nil || !strings.Contains(err.Error(), "UPDATE_INCOMPATIBLE"), "err = %v", err)
}

func TestUninstall(t *testing.T) {
	tools, ran := fakeTools(t, map[string]call{
		"xcrun devicectl device uninstall app --device PHONE dev.example.notes": {},
		"xcrun simctl uninstall SIM dev.example.notes":                          {},
		"adb -s emulator-5554 uninstall dev.example.notes":                      {out: []byte("Success\n")},
		"adb -s emulator-5554 uninstall dev.example.gone":                       {out: []byte("Failure [DELETE_FAILED_INTERNAL_ERROR]\n")},
	})
	ctx := context.Background()
	for _, d := range []Device{testPhone, testSim, testEmu} {
		if err := tools.Uninstall(ctx, d, "dev.example.notes"); err != nil {
			t.Errorf("%s: %v", d.Name, err)
		}
	}
	if err := tools.Uninstall(ctx, testEmu, "dev.example.gone"); err == nil {
		t.Error("adb Failure was not an error")
	}
	if len(*ran) != 4 {
		t.Fatalf("ran %q", *ran)
	}
}

func TestActionsRejectFlagLikeIDs(t *testing.T) {
	tools, ran := fakeTools(t, map[string]call{})
	ctx := context.Background()
	for _, id := range []string{"", "-rf", "a b", `x"y`, "a/b"} {
		mustErrLogIf(t, tools.Launch(ctx, testSim, id) == nil || tools.Uninstall(ctx, testSim, id) == nil,
			"accepted %q", id)

		if _, err := tools.Logs(ctx, testSim, App{ID: id}); err == nil {
			t.Errorf("logs accepted %q", id)
		}
	}
	if len(*ran) != 0 {
		t.Fatalf("ran %q", *ran)
	}
}

func TestLogs(t *testing.T) {
	var many strings.Builder
	for i := 0; i < LogLines+50; i++ {
		many.WriteString("line\n")
	}
	tools, _ := fakeTools(t, map[string]call{
		`xcrun simctl spawn SIM log show --last 10m --style compact --predicate process == "Notes"`: {out: []byte(many.String())},
		"adb -s emulator-5554 shell pidof dev.example.notes":                                        {out: []byte("4242\n")},
		"adb -s emulator-5554 logcat -d -t 400 --pid=4242":                                          {out: []byte("I GoLog: hello\n")},
		"adb -s emulator-5554 shell pidof dev.example.idle":                                         {err: errors.New("exit status 1")},
	})
	ctx := context.Background()
	out, err := tools.Logs(ctx, testSim, App{ID: "dev.example.notes", Path: "/sim/Notes.app"})
	if err != nil || strings.Count(out, "\n") != LogLines {
		t.Errorf("sim logs: %d lines, %v", strings.Count(out, "\n"), err)
	}
	if out, err := tools.Logs(ctx, testEmu, App{ID: "dev.example.notes"}); err != nil || out != "I GoLog: hello\n" {
		t.Errorf("android logs: %q %v", out, err)
	}
	if _, err := tools.Logs(ctx, testEmu, App{ID: "dev.example.idle"}); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("idle app: %v", err)
	}
	if _, err := tools.Logs(ctx, testPhone, App{ID: "dev.example.notes"}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("phone logs: %v", err)
	}
}

func TestPhoneAppsReadAgainWhenEmpty(t *testing.T) {
	full, err := os.ReadFile("testdata/devicectl-apps.json")
	mustErr(t, err)
	empty := []byte(`{"info":{"outcome":"success"},"result":{"apps":[]}}`)
	reads := 0
	tools := Tools{Exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
		reads++
		out := empty
		if reads > 1 {
			out = full
		}
		return nil, os.WriteFile(args[len(args)-1], out, 0o600)
	}}
	apps, err := tools.Apps(context.Background(), testPhone)
	mustErrIf(t, err != nil || len(apps) == 0 || reads != 2, "apps %d, reads %d, err %v", len(apps), reads, err)
	reads = 0
	tools.Exec = func(_ context.Context, name string, args ...string) ([]byte, error) {
		reads++
		return nil, os.WriteFile(args[len(args)-1], empty, 0o600)
	}
	if apps, err := tools.Apps(context.Background(), testPhone); err != nil || len(apps) != 0 || reads != 2 {
		t.Fatalf("empty phone: apps %d, reads %d, err %v", len(apps), reads, err)
	}
}

func TestIPhoneThatDoesNotAnswerIsTriedAgain(t *testing.T) {
	defer func(d time.Duration) { unreachableRetry = d }(unreachableRetry)
	unreachableRetry = time.Millisecond
	dropped := errors.New("xcrun devicectl device process launch: exit status 1: ERROR: A connection to a remote process could not be established. (com.apple.dt.CoreDeviceError error 4000 (0xFA0))")
	tries := 0
	answers := 1
	tools := Tools{Exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
		tries++
		if tries <= answers {
			return nil, dropped
		}
		return nil, nil
	}}
	if err := tools.Launch(context.Background(), testPhone, "dev.example.notes"); err != nil || tries != 2 {
		t.Fatalf("after one drop: err %v, tries %d", err, tries)
	}
	tries, answers = 0, 2
	err := tools.Uninstall(context.Background(), testPhone, "dev.example.notes")
	mustErrIf(t, !errors.Is(err, ErrUnreachable) || tries != 2 || strings.Contains(err.Error(), "CoreDeviceError") || !strings.Contains(err.Error(), "Phone did not answer. Unlock it"),
		"after two drops: err %v, tries %d", err, tries)
	tries = 0
	tools.Exec = func(context.Context, string, ...string) ([]byte, error) {
		tries++
		return nil, errors.New("exit status 1: ERROR: The application is not installed")
	}
	if err := tools.Launch(context.Background(), testPhone, "dev.example.notes"); err == nil || tries != 1 {
		t.Fatalf("other failure: err %v, tries %d", err, tries)
	}
}
