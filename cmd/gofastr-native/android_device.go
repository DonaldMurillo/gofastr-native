package main

import (
	"bufio"
	"errors"
	"fmt"
	"strings"
)

// adbDevice is one line of `adb devices`: a serial and its state.
type adbDevice struct {
	serial string
	state  string // device, unauthorized, offline, "no permissions ...", ...
}

func (d adbDevice) ready() bool    { return d.state == "device" }
func (d adbDevice) emulator() bool { return strings.HasPrefix(d.serial, "emulator-") }

// parseADBDeviceStates reads every device line of `adb devices`, whatever
// its state. A Linux host without udev rules reports "no permissions (...)",
// so the state is everything after the serial.
func parseADBDeviceStates(out string) []adbDevice {
	var devices []adbDevice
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
		devices = append(devices, adbDevice{serial: f[0], state: strings.Join(f[1:], " ")})
	}
	return devices
}

// androidStateFix says what to do on the phone or host for a device adb
// lists but cannot use. It is advice only: nothing here changes a device.
func androidStateFix(d adbDevice) string {
	switch {
	case d.state == "unauthorized":
		return "unlock the phone and accept \"Allow USB debugging?\" (tick \"Always allow from this computer\"). No prompt: unplug and reconnect, or use Developer options > Revoke USB debugging authorizations, then reconnect"
	case d.state == "offline":
		return "reconnect the cable (or toggle Wireless debugging), then try again; if it stays offline, restart the adb server with adb kill-server"
	case strings.HasPrefix(d.state, "no permissions"):
		return "this computer may not open the phone's USB device: add a udev rule for the phone's USB vendor and make sure your user is in the plugdev group (Android's \"Run apps on a hardware device\" guide), then reconnect"
	case d.state == "authorizing" || d.state == "connecting":
		return "the phone is still connecting; accept any prompt on it and try again"
	default:
		return "adb cannot install in state \"" + d.state + "\": boot the phone normally and reconnect"
	}
}

const androidPhoneSetup = "on the phone, turn on Developer options (tap Build number 7 times in Settings > About phone), then USB debugging, connect the cable and accept the prompt. For Wi-Fi: Developer options > Wireless debugging > Pair device with pairing code, then adb pair <ip:port> and adb connect <ip:port>"

// pickAndroidPhone chooses the physical device for --platform
// android-device. It never chooses an emulator and never boots one.
// want is --device: an exact adb serial, or empty for "the only phone".
func pickAndroidPhone(devices []adbDevice, want string) (string, error) {
	if want != "" {
		for _, d := range devices {
			if d.serial != want {
				continue
			}
			switch {
			case d.emulator():
				return "", fmt.Errorf("%s is an emulator; --platform android-device installs only on phones. Use --platform android-emu for emulators", want)
			case !d.ready():
				return "", fmt.Errorf("phone %s is %s: %s", want, d.state, androidStateFix(d))
			}
			return want, nil
		}
		return "", fmt.Errorf("no attached phone has the adb serial %q. %s", want, attachedSummary(devices))
	}
	var ready, waiting []adbDevice
	for _, d := range devices {
		if d.emulator() {
			continue
		}
		if d.ready() {
			ready = append(ready, d)
		} else {
			waiting = append(waiting, d)
		}
	}
	switch {
	case len(ready) == 1:
		return ready[0].serial, nil
	case len(ready) > 1:
		serials := make([]string, len(ready))
		for i, d := range ready {
			serials[i] = d.serial
		}
		return "", fmt.Errorf("%d phones are attached (%s); choose one with --device <serial>", len(ready), strings.Join(serials, ", "))
	case len(waiting) > 0:
		var lines []string
		for _, d := range waiting {
			lines = append(lines, fmt.Sprintf("phone %s is %s: %s", d.serial, d.state, androidStateFix(d)))
		}
		return "", errors.New(strings.Join(lines, "\n"))
	}
	return "", errors.New("no phone is attached. " + androidPhoneSetup)
}

// attachedSummary lists what adb does see, for a --device that matched
// nothing.
func attachedSummary(devices []adbDevice) string {
	if len(devices) == 0 {
		return "adb lists no devices"
	}
	var parts []string
	for _, d := range devices {
		parts = append(parts, d.serial+" ("+d.state+")")
	}
	return "adb lists: " + strings.Join(parts, ", ")
}

// Package manager failures that have a fix worth spelling out. adb prints
// them as "Failure [INSTALL_FAILED_...: detail]".
var androidInstallFailures = []string{
	signingMismatch,
	"INSTALL_FAILED_VERSION_DOWNGRADE",
	"INSTALL_FAILED_NO_MATCHING_ABIS",
	"INSTALL_FAILED_OLDER_SDK",
	"INSTALL_FAILED_USER_RESTRICTED",
	"INSTALL_FAILED_INSUFFICIENT_STORAGE",
}

// androidInstallHint explains the install failures adb reported. found
// holds the failure codes seen in adb's output. The CLI never uninstalls:
// that deletes the app's data, so the hint names the command instead.
func androidInstallHint(found map[string]bool, id, serial, adb string) string {
	var hints []string
	if found[signingMismatch] {
		hints = append(hints, fmt.Sprintf("%s is already installed with a different signing key (a debug build and a release build, or debug builds from two computers with different debug keys). Android will not replace it. Use a different --id, or uninstall it yourself, which deletes its data: %s -s %s uninstall %s", id, adb, serial, id))
	}
	if found["INSTALL_FAILED_VERSION_DOWNGRADE"] {
		hints = append(hints, "the installed copy has a higher build number; pass a higher --build-number")
	}
	if found["INSTALL_FAILED_NO_MATCHING_ABIS"] {
		hints = append(hints, "the device's CPU matches none of the APK's ABIs (--abi). 32-bit-only phones are not supported")
	}
	if found["INSTALL_FAILED_OLDER_SDK"] {
		hints = append(hints, fmt.Sprintf("the device runs an Android version older than the app's minimum (API %d, Android 7.0)", minSDK))
	}
	if found["INSTALL_FAILED_USER_RESTRICTED"] {
		hints = append(hints, "the phone refused an install over USB. Accept the prompt on the phone; some phones also need Developer options > Install via USB turned on")
	}
	if found["INSTALL_FAILED_INSUFFICIENT_STORAGE"] {
		hints = append(hints, "the device is out of storage; free some space and try again")
	}
	return strings.Join(hints, "\n    ")
}
