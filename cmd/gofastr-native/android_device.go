package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

type adbDevice struct {
	serial  string
	state   string
	network bool
	virtual bool
}

func (d adbDevice) ready() bool    { return d.state == "device" }
func (d adbDevice) emulator() bool { return d.virtual || strings.HasPrefix(d.serial, "emulator-") }

const adbProbeTimeout = 3 * time.Second

func (r runner) adbProbe(adb string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(r.ctx, adbProbeTimeout)
	defer cancel()
	r.ctx = ctx
	if r.probe != nil {
		return r.probe(adb, args...)
	}
	cmd := r.command(adb, args...)
	cmd.WaitDelay = 250 * time.Millisecond
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return string(out), err
}

func markVirtualDevices(devices []adbDevice, want, adb string, query func(name string, args ...string) (string, error)) {
	for i, d := range devices {
		if (want != "" && d.serial != want) || !d.ready() || d.emulator() {
			continue
		}
		out, err := query(adb, "-s", d.serial, "shell", devicekit.EmulatorProbe)
		if err != nil || !devicekit.CompleteEmulatorProbe(out) {
			devices[i].state = "unverified"
		} else if devicekit.LooksLikeEmulator(out) {
			devices[i].virtual = true
		}
	}
}

type deviceLookupError struct{ err error }

func (e *deviceLookupError) Error() string { return e.err.Error() }
func (e *deviceLookupError) Unwrap() error { return e.err }

func parseADBDeviceStates(out string) []adbDevice {
	var devices []adbDevice
	for _, d := range devicekit.ParseADBDevices(out) {
		devices = append(devices, adbDevice{serial: d.ID, state: d.State, network: d.Transport == devicekit.Network})
	}
	return devices
}

func androidStateFix(d adbDevice) string {
	switch {
	case d.emulator():
		return "the emulator is still booting or has stopped responding: wait for it to finish booting, or close it and start it again"
	case d.state == "unauthorized":
		return "unlock the phone and accept \"Allow USB debugging?\" (tick \"Always allow from this computer\"). No prompt: unplug and reconnect, or use Developer options > Revoke USB debugging authorizations, then reconnect"
	case d.state == "unverified":
		if !d.network {
			return "could not verify that this is a phone. Reconnect the USB cable, unlock the phone and accept the USB debugging prompt"
		}
		if !strings.Contains(d.serial, ":") {
			return "could not verify that this is a phone. Toggle Wireless debugging and retry, or use USB debugging"
		}
		return "could not verify that this is a phone. Check Wireless debugging and reconnect with " + shellJoin("adb", []string{"connect", d.serial}) + " and retry, or use USB debugging"
	case d.state == "offline" && strings.Contains(d.serial, ":"):
		return "the device attached with adb connect (an emulator, or a phone over Wi-Fi) is not answering: an emulator may still be booting; on a phone, toggle Wireless debugging. Then run " + shellJoin("adb", []string{"disconnect", d.serial}) + " and " + shellJoin("adb", []string{"connect", d.serial}) + " again"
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

func pickAndroidPhone(devices []adbDevice, want string) (string, error) {
	if want != "" {
		for _, d := range devices {
			if d.serial != want {
				continue
			}
			if d.emulator() {
				return "", fmt.Errorf("%s is an emulator; --platform android-device installs only on phones. Use --platform android-emu for emulators", want)
			}
			if !d.ready() {
				return "", fmt.Errorf("phone %s is %s: %s", want, d.state, androidStateFix(d))
			}
			return want, nil
		}
		return "", fmt.Errorf("no attached phone has the adb serial %q. %s. Reconnect the phone with USB debugging enabled or choose a phone from adb devices with --device <serial>", want, attachedSummary(devices))
	}
	var ready []string
	var waiting []string
	for _, d := range devices {
		if d.emulator() {
			continue
		}
		if d.ready() {
			ready = append(ready, d.serial)
		} else {
			waiting = append(waiting, fmt.Sprintf("phone %s is %s: %s", d.serial, d.state, androidStateFix(d)))
		}
	}
	switch {
	case len(ready) == 1:
		return ready[0], nil
	case len(ready) > 1:
		return "", fmt.Errorf("%d phones are attached (%s); choose one with --device <serial>", len(ready), strings.Join(ready, ", "))
	case len(waiting) > 0:
		return "", errors.New(strings.Join(waiting, "\n"))
	}
	return "", errors.New("no phone is attached. " + androidPhoneSetup)
}

func attachedSummary(devices []adbDevice) string {
	if len(devices) == 0 {
		return "adb lists no devices"
	}
	parts := make([]string, len(devices))
	for i, d := range devices {
		parts[i] = d.serial + " (" + d.state + ")"
	}
	return "adb lists: " + strings.Join(parts, ", ")
}

var androidInstallFailures = []string{
	signingMismatch,
	"INSTALL_FAILED_VERSION_DOWNGRADE",
	"INSTALL_FAILED_NO_MATCHING_ABIS",
	"INSTALL_FAILED_OLDER_SDK",
	"INSTALL_FAILED_USER_RESTRICTED",
	"INSTALL_FAILED_INSUFFICIENT_STORAGE",
}

func androidInstallHint(found map[string]bool, id, serial, adb string) string {
	var hints []string
	for _, item := range []struct{ code, msg string }{
		{signingMismatch, fmt.Sprintf("%s is already installed with a different signing key (a debug build and a release build, or debug builds from two computers with different debug keys). Android will not replace it. Use a different --id, or uninstall it yourself, which deletes its data: %s", id, shellJoin(adb, []string{"-s", serial, "uninstall", id}))},
		{"INSTALL_FAILED_VERSION_DOWNGRADE", "the installed copy has a higher build number; pass a higher --build-number"},
		{"INSTALL_FAILED_NO_MATCHING_ABIS", "the device's CPU matches none of the APK's ABIs (arm64-v8a and x86_64, unless --abi narrowed them). 32-bit-only phones are not supported"},
		{"INSTALL_FAILED_OLDER_SDK", fmt.Sprintf("the device runs an Android version older than the app's minimum (API %d, Android 7.0)", minSDK)},
		{"INSTALL_FAILED_USER_RESTRICTED", "the phone refused an install over USB. Accept the prompt on the phone; some phones also need Developer options > Install via USB turned on"},
		{"INSTALL_FAILED_INSUFFICIENT_STORAGE", "the device is out of storage; free some space and try again"},
	} {
		if found[item.code] {
			hints = append(hints, item.msg)
		}
	}
	return strings.Join(hints, "\n    ")
}
