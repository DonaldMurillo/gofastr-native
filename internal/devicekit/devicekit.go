// Package devicekit reads the phones, simulators and emulators a computer
// can reach, and the apps installed on them, from the platform tools:
// xcrun devicectl, xcrun simctl and adb. It holds no connection open
// between calls.
//
// List, Apps and the device functions only read. Launch, Install,
// Uninstall and Logs act on one device and run only when called; nothing
// here pairs, boots or erases a device.
//
// The Parse functions take one tool's output and are what the tests and
// the gofastr-native CLI use. Tools runs the commands.
package devicekit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Platform is the operating system a device runs.
type Platform string

const (
	IOS     Platform = "ios"
	Android Platform = "android"
)

// Kind says whether a device is hardware or a virtual one on this computer.
type Kind string

const (
	Physical  Kind = "physical"
	Simulator Kind = "simulator" // iOS Simulator
	Emulator  Kind = "emulator"  // Android Emulator
)

// Transport is how this computer reaches a physical device.
type Transport string

const (
	USB     Transport = "usb"
	Network Transport = "network"
)

// Device is one phone, tablet, simulator or emulator as its tool reports
// it. Fields a tool does not report stay empty.
type Device struct {
	Platform Platform
	Kind     Kind
	// ID is what the tool takes to address the device: the devicectl
	// identifier, the simulator UDID or the adb serial.
	ID string
	// UDID is the hardware UDID of an Apple device. For a simulator it
	// equals ID.
	UDID string
	Name string
	// Type is the device family: iPhone, iPad, or empty for Android.
	Type      string
	Model     string
	OSVersion string
	Transport Transport
	// State is the tool's own word for the device's state. devicectl:
	// connected or disconnected (its tunnel). simctl: Booted, Shutdown and
	// so on. adb: device, offline, unauthorized, "no permissions ...".
	State string
	// Paired, DeveloperMode and DDI are reported for Apple hardware only.
	Paired bool
	// DeveloperMode is enabled, disabled, or empty when not reported.
	DeveloperMode string
	// DDI is true while developer disk image services are mounted. devicectl
	// reports false whenever no tool holds a tunnel to the device.
	DDI bool
	// Available is false for a simulator whose runtime is missing.
	Available bool
}

// Ready reports whether apps can be installed and listed on the device
// now, without the person doing anything. An iPhone whose tunnel is closed
// still counts: devicectl opens it on demand. One devicectl cannot reach
// has no Transport: devicectl reports transportType only for a device it
// currently sees over USB or the local network (observed for reachable
// devices with Xcode 26 and 27; the unreachable case is inferred).
func (d Device) Ready() bool {
	switch {
	case d.Platform == IOS && d.Kind == Physical:
		return d.Paired && d.DeveloperMode == "enabled" && d.Transport != ""
	case d.Kind == Simulator:
		return d.Available && d.State == "Booted"
	default:
		return d.State == "device"
	}
}

// App is one installed app.
type App struct {
	// ID is the bundle identifier or Android package name.
	ID   string
	Name string
	// Version is CFBundleShortVersionString on Apple platforms. adb's
	// package list does not report versionName, so it is empty on Android.
	Version string
	// Build is CFBundleVersion, or the Android versionCode.
	Build string
	// Path is the app's location on the device or simulator, when reported.
	Path string
	// Executable is CFBundleExecutable, the process name, when reported
	// (simulators).
	Executable string
}

// Exec runs one command and returns its standard output.
type Exec func(ctx context.Context, name string, args ...string) ([]byte, error)

// Tools runs the platform tools. The zero value runs xcrun from PATH and
// adb from the Android SDK, found as FindADB finds it.
type Tools struct {
	// Exec replaces running commands, in tests. Nil runs them.
	Exec Exec
	// ADB is the adb executable. Empty means FindADB.
	ADB string
}

// ErrToolMissing marks a source skipped because its tool is not installed.
var ErrToolMissing = errors.New("tool not installed")

func (t Tools) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if t.Exec != nil {
		return t.Exec(ctx, name, args...)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, lastLines(msg, 3))
		}
		return nil, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out, nil
}

func (t Tools) adb() (string, error) {
	if t.ADB != "" {
		return t.ADB, nil
	}
	if t.Exec != nil {
		return "adb", nil
	}
	if path := FindADB(); path != "" {
		return path, nil
	}
	return "", fmt.Errorf("adb: %w", ErrToolMissing)
}

func (t Tools) xcrun() error {
	if t.Exec != nil {
		return nil
	}
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("xcrun: %w (macOS only)", ErrToolMissing)
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		return fmt.Errorf("xcrun: %w", ErrToolMissing)
	}
	return nil
}

// List returns every device from every source that answered, sorted by
// platform, kind and name. A source that failed is reported in errs and
// does not hide the others; a missing tool wraps ErrToolMissing.
func (t Tools) List(ctx context.Context) (devices []Device, errs []error) {
	for _, source := range []func(context.Context) ([]Device, error){t.AppleDevices, t.Simulators, t.AndroidDevices} {
		found, err := source(ctx)
		if err != nil {
			errs = append(errs, err)
		}
		devices = append(devices, found...)
	}
	SortDevices(devices)
	return devices, errs
}

// Apps lists the apps on d that a developer installed: on iPhone the apps
// devicectl reports as built by a developer, on a simulator the User apps,
// and on Android the third-party packages.
func (t Tools) Apps(ctx context.Context, d Device) ([]App, error) {
	var apps []App
	var err error
	switch {
	case d.Platform == IOS && d.Kind == Physical:
		apps, err = t.appleDeviceApps(ctx, d.ID)
	case d.Platform == IOS && d.Kind == Simulator:
		apps, err = t.simulatorApps(ctx, d.ID)
	case d.Platform == Android:
		apps, err = t.androidApps(ctx, d.ID)
	default:
		return nil, fmt.Errorf("no app list for %s %s", d.Platform, d.Kind)
	}
	if err != nil {
		return nil, err
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].ID < apps[j].ID })
	return apps, nil
}

// SortDevices orders devices by platform (iOS first), then hardware before
// virtual devices, then name and ID.
func SortDevices(devices []Device) {
	rank := func(d Device) int {
		r := 0
		if d.Platform != IOS {
			r += 2
		}
		if d.Kind != Physical {
			r++
		}
		return r
	}
	sort.SliceStable(devices, func(i, j int) bool {
		a, b := devices[i], devices[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
}

// FindADB returns adb from $ANDROID_HOME or $ANDROID_SDK_ROOT, the default
// Android Studio SDK location, PATH, or on macOS Homebrew's folders, in
// that order; empty if none.
func FindADB() string {
	name := "adb"
	if runtime.GOOS == "windows" {
		name = "adb.exe"
	}
	var roots []string
	for _, key := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := os.Getenv(key); v != "" {
			roots = append(roots, v)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
	}
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		roots = append(roots, filepath.Join(v, "Android", "Sdk"))
	}
	for _, root := range roots {
		path := filepath.Join(root, "platform-tools", name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	// An app opened from the Dock or Finder does not get the shell's PATH,
	// so look where Homebrew puts adb too.
	if runtime.GOOS == "darwin" {
		for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return path
			}
		}
	}
	return ""
}

// readJSONOutput runs a tool that writes its report to a file
// (--json-output) and returns the file's contents, at most limit bytes.
func (t Tools) readJSONOutput(ctx context.Context, limit int64, name string, args ...string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "devicekit-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "out.json")
	if _, err := t.run(ctx, name, append(args, "--json-output", path)...); err != nil {
		return nil, err
	}
	return readLimited(path, limit)
}

func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", filepath.Base(path), limit)
	}
	return content, nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}
