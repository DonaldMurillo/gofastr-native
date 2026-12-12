package devicekit

import (
	"bufio"
	"context"
	"fmt"
	"regexp"
	"strings"
)

// EmulatorProbe is the adb shell command whose output LooksLikeEmulator
// reads. Its first three lines are the emulator markers; androidProbe adds
// the Android version and model after them.
const EmulatorProbe = "getprop ro.boot.qemu && getprop ro.kernel.qemu && getprop ro.hardware"

const androidProbe = EmulatorProbe + "; getprop ro.build.version.release; getprop ro.product.model"

// CompleteEmulatorProbe requires three newline-terminated property values.
// Either QEMU flag may be unset. A partial hardware name could hide an emulator.
func CompleteEmulatorProbe(out string) bool {
	lines := probeLines(out)
	if len(lines) != 4 || !strings.HasSuffix(out, "\n") || lines[2] == "" {
		return false
	}
	for _, flag := range lines[:2] {
		if flag != "" && flag != "0" && flag != "1" {
			return false
		}
	}
	return true
}

// LooksLikeEmulator reads EmulatorProbe's output: the Android emulator sets
// ro.boot.qemu or ro.kernel.qemu to 1, and emulators report a virtual
// ro.hardware (goldfish, ranchu, Genymotion's vbox86, Cuttlefish).
func LooksLikeEmulator(out string) bool {
	lines := probeLines(out)
	for i, line := range lines {
		switch {
		case i < 2 && line == "1":
			return true
		case i == 2:
			switch line {
			case "goldfish", "ranchu", "vbox86", "cutf_cvm":
				return true
			}
		}
	}
	return false
}

func probeLines(out string) []string {
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

// adbDetail matches the key:value fields `adb devices -l` appends.
var adbDetail = regexp.MustCompile(`^[a-z_]+:\S*$`)

// AndroidNetworkSerial identifies adb connect addresses and mDNS services.
func AndroidNetworkSerial(serial string) bool {
	return strings.Contains(serial, ":") || strings.Contains(serial, "._adb-tls-connect.")
}

// ParseADBDevices reads `adb devices` or `adb devices -l`, every device
// whatever its state. A Linux host without udev rules reports "no
// permissions (...)", so the state is every word up to the first
// key:value field. Kind is Emulator for an emulator- serial; an emulator
// attached with adb connect is only told apart by EmulatorProbe.
func ParseADBDevices(out string) []Device {
	var devices []Device
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "List of devices") || strings.HasPrefix(line, "*") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		d := Device{Platform: Android, Kind: Physical, ID: f[0], Available: true}
		var state []string
		for _, word := range f[1:] {
			if len(state) > 0 && adbDetail.MatchString(word) {
				key, value, _ := strings.Cut(word, ":")
				if key == "model" {
					d.Model = strings.ReplaceAll(value, "_", " ")
				}
				continue
			}
			state = append(state, word)
		}
		d.State = strings.Join(state, " ")
		switch {
		case strings.HasPrefix(d.ID, "emulator-"):
			d.Kind = Emulator
		case AndroidNetworkSerial(d.ID):
			d.Transport = Network
		default:
			d.Transport = USB
		}
		d.Name = first(d.Model, d.ID)
		devices = append(devices, d)
	}
	return devices
}

// ParsePackages reads `pm list packages --show-versioncode`.
func ParsePackages(out string) []App {
	var apps []App
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "package:")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		app := App{ID: f[0]}
		for _, word := range f[1:] {
			if code, ok := strings.CutPrefix(word, "versionCode:"); ok {
				app.Build = code
			}
		}
		apps = append(apps, app)
	}
	return apps
}

// AndroidDevices lists what adb sees. For each device in the device state
// it asks for the Android version and model, and whether it is an
// emulator; an emulator's name is its AVD name.
func (t Tools) AndroidDevices(ctx context.Context) ([]Device, error) {
	adb, err := t.adb()
	if err != nil {
		return nil, err
	}
	out, err := t.run(ctx, adb, "devices", "-l")
	if err != nil {
		return nil, fmt.Errorf("list Android devices: %w", err)
	}
	devices := ParseADBDevices(string(out))
	for i, d := range devices {
		if d.State != "device" {
			continue
		}
		if probe, err := t.run(ctx, adb, "-s", d.ID, "shell", androidProbe); err == nil {
			lines := probeLines(string(probe))
			if LooksLikeEmulator(string(probe)) && devices[i].Kind != Emulator {
				devices[i].Kind = Emulator
				devices[i].Transport = ""
			}
			if len(lines) > 3 {
				devices[i].OSVersion = lines[3]
			}
			if len(lines) > 4 && lines[4] != "" {
				devices[i].Model = lines[4]
				devices[i].Name = lines[4]
			}
		}
		if devices[i].Kind == Emulator {
			if name, err := t.run(ctx, adb, "-s", d.ID, "emu", "avd", "name"); err == nil {
				if avd := probeLines(string(name))[0]; avd != "" && avd != "OK" {
					devices[i].Name = avd
				}
			}
		}
	}
	return devices, nil
}

func (t Tools) androidApps(ctx context.Context, serial string) ([]App, error) {
	adb, err := t.adb()
	if err != nil {
		return nil, err
	}
	out, err := t.run(ctx, adb, "-s", serial, "shell", "pm", "list", "packages", "-3", "--show-versioncode")
	if err != nil {
		return nil, fmt.Errorf("list packages on %s: %w", serial, err)
	}
	return ParsePackages(string(out)), nil
}
