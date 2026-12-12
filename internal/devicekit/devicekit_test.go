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
)

const (
	phoneID = "00000000-0000-4000-8000-000000000001"
	simID   = "00000000-0000-4000-8000-000000000002"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

// rewrite decodes the devicectl fixture, lets edit change every device
// entry, and encodes it again.
func rewrite(t *testing.T, edit func(device map[string]any)) []byte {
	t.Helper()
	var report map[string]any
	if err := json.Unmarshal(fixture(t, "devicectl-devices-xcode27.json"), &report); err != nil {
		t.Fatal(err)
	}
	for _, d := range report["result"].(map[string]any)["devices"].([]any) {
		edit(d.(map[string]any))
	}
	content, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

var wantPhone = Device{
	Platform: IOS, Kind: Physical, ID: phoneID, UDID: "00008160-000000000000000A",
	Name: "Test iPhone", Type: "iPhone", Model: "iPhone 18 Pro Max", OSVersion: "27.2.1",
	Transport: Network, State: "disconnected", Paired: true, DeveloperMode: "enabled", Available: true,
}

func TestParseCoreDevicesXcode27(t *testing.T) {
	devices, err := ParseCoreDevices(fixture(t, "devicectl-devices-xcode27.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 {
		t.Fatalf("got %d devices", len(devices))
	}
	if !reflect.DeepEqual(devices[0], wantPhone) {
		t.Fatalf("phone:\n got %+v\nwant %+v", devices[0], wantPhone)
	}
	sim := devices[1]
	if sim.ID != simID || sim.Kind != Simulator || sim.UDID != simID || sim.Name != "iPhone 17 Pro" || sim.OSVersion != "26.5" || sim.Transport != "" {
		t.Fatalf("simulator: %+v", sim)
	}
}

// Xcode 15 to 26 write only the *Properties blocks, and a later Xcode is
// to drop them; both shapes must read the same.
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
			if err != nil {
				t.Fatal(err)
			}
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
	if err != nil {
		t.Fatal(err)
	}
	phone := devices[0]
	if !phone.DDI || phone.Transport != USB || phone.State != "connected" || phone.DeveloperMode != "disabled" || phone.Ready() {
		t.Fatalf("%+v", phone)
	}
}

func TestPhoneReadiness(t *testing.T) {
	if !wantPhone.Ready() {
		t.Fatal("a paired phone on the local network with Developer Mode on is ready, tunnel open or not")
	}
	devices, err := ParseCoreDevices(rewrite(t, func(d map[string]any) {
		delete(d["connectionProperties"].(map[string]any), "transportType")
		delete(d["properties"].(map[string]any)["connection"].(map[string]any), "transportType")
	}))
	if err != nil {
		t.Fatal(err)
	}
	if devices[0].Transport != "" || devices[0].Ready() {
		t.Fatalf("a phone devicectl cannot reach is not ready: %+v", devices[0])
	}
}

func TestParseCoreDevicesUnknownReality(t *testing.T) {
	devices, err := ParseCoreDevices(rewrite(t, func(d map[string]any) {
		delete(d["hardwareProperties"].(map[string]any), "reality")
		delete(d["properties"].(map[string]any)["hardware"].(map[string]any), "reality")
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range devices {
		if d.Kind != "" {
			t.Errorf("%s: kind %q from a report without reality", d.ID, d.Kind)
		}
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
	if err != nil {
		t.Fatal(err)
	}
	want := []App{{ID: "dev.gofastr.chordharp", Name: "Chord Harp", Version: "0.1.0", Build: "1",
		Path: "/private/var/containers/Bundle/Application/00000000-0000-4000-8000-0000000000AA/Chordharp.app"}}
	if !reflect.DeepEqual(apps, want) {
		t.Fatalf("\n got %+v\nwant %+v", apps, want)
	}
	notOurs := `{"info":{"outcome":"success"},"result":{"apps":[{"bundleIdentifier":"com.example.store","builtByDeveloper":false}]}}`
	if apps, err := ParseCoreDeviceApps([]byte(notOurs)); err != nil || len(apps) != 0 {
		t.Fatalf("store app listed: %v %v", apps, err)
	}
}

func TestParseSimulators(t *testing.T) {
	devices, err := ParseSimulators(fixture(t, "simctl-devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Device{{Platform: IOS, Kind: Simulator, ID: simID, UDID: simID, Name: "iPhone 17 Pro", Type: "iPhone",
		Model: "iPhone 17 Pro", OSVersion: "26.5", State: "Booted", Available: true}}
	if !reflect.DeepEqual(devices, want) {
		t.Fatalf("\n got %+v\nwant %+v", devices, want)
	}
	if !devices[0].Ready() {
		t.Error("a booted simulator is ready")
	}
	mixed := `{"devices":{
	  "com.apple.CoreSimulator.SimRuntime.watchOS-11-0":[{"udid":"W","name":"Watch","state":"Shutdown","isAvailable":true}],
	  "com.apple.CoreSimulator.SimRuntime.iOS-18-2":[{"udid":"B","name":"iPad Air","state":"Shutdown","isAvailable":false,"deviceTypeIdentifier":"com.apple.CoreSimulator.SimDeviceType.iPad-Air-11-inch-M2"}]}}`
	devices, err = ParseSimulators([]byte(mixed))
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].ID != "B" || devices[0].Type != "iPad" || devices[0].OSVersion != "18.2" || devices[0].Available || devices[0].Ready() {
		t.Fatalf("%+v", devices)
	}
	if _, err := ParseSimulators([]byte(`{}`)); err == nil {
		t.Error("accepted a report with no devices")
	}
}

func TestParseSimulatorApps(t *testing.T) {
	apps, err := ParseSimulatorApps(fixture(t, "simctl-listapps.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range apps {
		ids = append(ids, a.ID)
		if a.Version != "0.1.0" || a.Build != "1" || !strings.HasSuffix(a.Path, ".app") || a.Executable == "" {
			t.Errorf("%+v", a)
		}
	}
	if strings.Join(slices.Sorted(slices.Values(ids)), ",") != "dev.gofastr.chordharp,dev.gofastr.notesmobile" {
		t.Fatalf("user apps: %v", ids)
	}
}

func TestParseADBDevices(t *testing.T) {
	// The first line is recorded `adb devices -l` output from an API 35
	// emulator; the others cover phones in each state adb reports.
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
	if len(devices) != len(want) {
		t.Fatalf("got %d devices: %+v", len(devices), devices)
	}
	for i, w := range want {
		d := devices[i]
		if (row{d.ID, d.State, d.Model, d.Kind, d.Transport}) != w {
			t.Errorf("%d:\n got %+v\nwant %+v", i, row{d.ID, d.State, d.Model, d.Kind, d.Transport}, w)
		}
		if d.Ready() != (w.state == "device") {
			t.Errorf("%s: Ready() = %v", d.ID, d.Ready())
		}
	}
	// Plain `adb devices`, as the CLI runs it.
	plain := ParseADBDevices("List of devices attached\nemulator-5554\tdevice\nR5CT0000000\tunauthorized\n\n")
	if len(plain) != 2 || plain[0].State != "device" || plain[1].State != "unauthorized" {
		t.Fatalf("%+v", plain)
	}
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
		if CompleteEmulatorProbe(out) != want {
			t.Errorf("CompleteEmulatorProbe(%q) != %v", out, want)
		}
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
		if LooksLikeEmulator(out) != want {
			t.Errorf("LooksLikeEmulator(%q) != %v", out, want)
		}
	}
}

func TestParsePackages(t *testing.T) {
	// Recorded from `pm list packages -3 --show-versioncode` on an API 35
	// emulator.
	out := "package:dev.gofastr.chordharp versionCode:1\r\npackage:com.callstack.agentdevice.imehelper versionCode:21036\r\n\r\n"
	want := []App{{ID: "dev.gofastr.chordharp", Build: "1"}, {ID: "com.callstack.agentdevice.imehelper", Build: "21036"}}
	if got := ParsePackages(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
}

// fakeTools answers each command from a table keyed by the command line.
// A --json-output argument is filled from the table instead of stdout.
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
	if emulator.OSVersion != "15" || emulator.Model != "sdk_gphone64_arm64" || !emulator.Ready() {
		t.Fatalf("%+v", emulator)
	}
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
			if strings.Contains(line, verb) {
				t.Errorf("ran a command that changes a device: %s", line)
			}
		}
	}
}

// One source failing must not hide the others.
func TestToolsListKeepsOtherSources(t *testing.T) {
	tools, _ := fakeTools(t, map[string]call{
		"xcrun devicectl list devices --quiet --timeout 15": {err: errors.New("devicectl crashed")},
		"xcrun simctl list devices --json":                  {out: fixture(t, "simctl-devices.json")},
		"adb devices -l":                                    {out: []byte("List of devices attached\n\n")},
	})
	devices, errs := tools.List(context.Background())
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "devicectl crashed") {
		t.Fatalf("errs: %v", errs)
	}
	if len(devices) != 1 || devices[0].Kind != Simulator {
		t.Fatalf("devices: %+v", devices)
	}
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
	if err := os.MkdirAll(filepath.Dir(adb), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(adb, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANDROID_HOME", root)
	if got := FindADB(); got != adb {
		t.Fatalf("FindADB() = %q", got)
	}
}
