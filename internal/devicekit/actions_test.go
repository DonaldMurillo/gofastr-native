package devicekit

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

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
		"adb -s emulator-5554 shell am start -S -W -n dev.example.notes/.MainActivity": {
			out: []byte("Starting: Intent\nError: Activity class does not exist.\n")},
	})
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
	if err == nil || !strings.Contains(err.Error(), "UPDATE_INCOMPATIBLE") {
		t.Fatalf("err = %v", err)
	}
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
		if tools.Launch(ctx, testSim, id) == nil || tools.Uninstall(ctx, testSim, id) == nil {
			t.Errorf("accepted %q", id)
		}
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

// devicectl can answer the first read after the phone was idle with no
// apps; Apps reads once more.
func TestPhoneAppsReadAgainWhenEmpty(t *testing.T) {
	full, err := os.ReadFile("testdata/devicectl-apps.json")
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil || len(apps) == 0 || reads != 2 {
		t.Fatalf("apps %d, reads %d, err %v", len(apps), reads, err)
	}

	reads = 0
	tools.Exec = func(_ context.Context, name string, args ...string) ([]byte, error) {
		reads++
		return nil, os.WriteFile(args[len(args)-1], empty, 0o600)
	}
	if apps, err := tools.Apps(context.Background(), testPhone); err != nil || len(apps) != 0 || reads != 2 {
		t.Fatalf("empty phone: apps %d, reads %d, err %v", len(apps), reads, err)
	}
}

// An iPhone whose Wi-Fi connection dropped answers the second try; one
// that still does not answer gets a plain reason, not devicectl's output.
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
	if !errors.Is(err, ErrUnreachable) || tries != 2 || strings.Contains(err.Error(), "CoreDeviceError") || !strings.Contains(err.Error(), "Phone did not answer. Unlock it") {
		t.Fatalf("after two drops: err %v, tries %d", err, tries)
	}

	// Any other failure is not tried again.
	tries = 0
	tools.Exec = func(context.Context, string, ...string) ([]byte, error) {
		tries++
		return nil, errors.New("exit status 1: ERROR: The application is not installed")
	}
	if err := tools.Launch(context.Background(), testPhone, "dev.example.notes"); err == nil || tries != 1 {
		t.Fatalf("other failure: err %v, tries %d", err, tries)
	}
}
