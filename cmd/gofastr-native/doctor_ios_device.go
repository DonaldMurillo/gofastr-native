package main

import (
	"bytes"
	"debug/macho"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/provision"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

type deviceDoctorOptions struct {
	app, pkg, device, scheme, require string
	allowAppStore                     bool
}

func usableDevice(device devicekit.Device, selection string) bool {
	return installableDevice(device, selection) && device.State == "connected" && device.DDI
}

// installableDevice is what run needs before devicectl install: a paired
// physical device with Developer Mode on.
func installableDevice(device devicekit.Device, selection string) bool {
	selected := device.Type == "iPhone"
	if selection != "" {
		selected = selection == device.ID || selection == device.UDID
	}
	return selected && device.Platform == devicekit.IOS && device.Kind == devicekit.Physical &&
		device.UDID != "" && device.Paired && device.DeveloperMode == "enabled"
}

func doctorIOSDevice(r *runner, options deviceDoctorOptions, stderr io.Writer) int {
	required := map[string]bool{}
	if options.require != "" {
		for _, name := range strings.Split(options.require, ",") {
			switch name {
			case "camera", "microphone", "notifications", "extensions":
				required[name] = true
			default:
				fmt.Fprintf(stderr, "unknown --require feature %q; use camera,microphone,notifications,extensions\n", name)
				return 2
			}
		}
	}
	if err := validateURLScheme(options.scheme); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	switch {
	case required["notifications"] && options.scheme == "":
		fmt.Fprintln(stderr, "--require notifications needs --url-scheme <expected app scheme>")
		return 2
	case required["extensions"] && options.pkg == "":
		fmt.Fprintln(stderr, "--require extensions needs --pkg <consuming Go package>")
		return 2
	case strings.HasPrefix(options.pkg, "-"):
		fmt.Fprintln(stderr, "--pkg must name a Go package, not a go list flag")
		return 2
	}
	if options.app != "" {
		absolute, err := filepath.Abs(options.app)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		options.app = absolute
	}
	if r.dryRun {
		fmt.Fprint(r.out, "Plan: read selected Xcode, iphoneos SDK/swiftc, and devicectl JSON (temporary report outside the repository, removed afterward).\n"+
			"Plan: inspect existing .app Info.plist, arm64 executable, codesign verification/team, and embedded provisioning expiry/device allowlist; optionally inspect compiled extensions.\n"+
			"NOT RUN: readiness and physical acceptance (dry run; no commands, writes, installation, signing or device changes)\n")
		return 0
	}
	if runtime.GOOS != "darwin" {
		fmt.Fprintln(r.out, "FAIL: ios-device readiness requires macOS with Xcode; physical acceptance NOT RUN")
		return 1
	}
	execute := func(name string, args ...string) ([]byte, error) {
		r.header("read-only readiness: " + name)
		fmt.Fprintf(r.out, "    $ %s\n", shellJoin(name, args))
		return readinessOutput(r.command(name, args...), name, args)
	}
	var checks []check
	for _, tool := range []struct {
		name, label string
		args        []string
	}{
		{"xcode-select", "selected full Xcode", []string{"-p"}},
		{"xcodebuild", "Xcode version", []string{"-version"}},
		{"xcrun", "physical iOS SDK", []string{"--sdk", "iphoneos", "--show-sdk-path"}},
		{"xcrun", "physical iOS Swift compiler", []string{"--sdk", "iphoneos", "--find", "swiftc"}},
	} {
		content, err := execute(tool.name, tool.args...)
		ok := err == nil && (tool.name != "xcode-select" || strings.Contains(string(content), ".app/"))
		checks = append(checks, check{name: tool.label, ok: ok, got: strings.TrimSpace(string(content)), fix: "select an installed full Xcode and its iOS SDK manually; doctor never changes toolchains"})
	}
	devices, err := readDeviceReport(execute)
	if err != nil {
		checks = append(checks, check{name: "CoreDevice JSON report", got: err.Error(), fix: "run xcrun devicectl list devices; inspect Xcode/device availability manually"})
	}
	var usable []devicekit.Device
	for _, device := range devices {
		if usableDevice(device, options.device) {
			usable = append(usable, device)
		}
		fmt.Fprintf(r.out, "device %q kind=%s type=%s paired=%t tunnel=%s developerMode=%s ddi=%t\n", device.Name, device.Kind, device.Type, device.Paired, device.State, device.DeveloperMode, device.DDI)
	}
	checks = append(checks, check{name: "connected usable physical iPhone (or exact --device)", ok: len(usable) > 0,
		got: fmt.Sprintf("%d usable of %d known devices; cached/unavailable entries do not qualify", len(usable), len(devices)),
		fix: "owner must connect/unlock/trust an authorized test device and enable Developer Mode if desired; doctor does not pair, unlock, mount, or change it"})
	checks = append(checks, inspectDeviceApp(options, required, usable, execute, time.Now())...)
	if options.pkg != "" {
		definitions, err := discoverExtensions(r, options.pkg)
		checks = append(checks, check{name: "compiled extension manifests/assets/collisions", ok: err == nil && (!required["extensions"] || len(definitions) > 0),
			got: fmt.Sprintf("%d compiled definitions; %v", len(definitions), err), fix: "run extension check --pkg with the consuming package; import and explicitly select expected definitions"})
		if err == nil {
			printExtensionReport(r.out, definitions)
		}
	} else {
		fmt.Fprintln(r.out, "NOT CHECKED: compiled extension graph (supply --pkg; use --require extensions to make it mandatory)")
	}
	failed := 0
	for _, item := range checks {
		mark := "PASS"
		if !item.ok {
			mark = "FAIL"
			failed++
		}
		fmt.Fprintf(r.out, "%s: %s — %s\n", mark, item.name, item.got)
		if !item.ok {
			fmt.Fprintf(r.out, "  fix: %s\n", item.fix)
		}
	}
	fmt.Fprint(r.out, "NOT RUN: physical camera/microphone, permission UX, reminder tap, share provider, VoiceOver, Dynamic Type, keyboard/IME, restart/drafts. See docs/ios-device-acceptance.md.\n"+
		"Readiness is not hardware acceptance or App Store/distribution certification. No app/device/signing/permission/user-data changes made.\n")
	if failed != 0 {
		return 1
	}
	return 0
}

func readDeviceReport(execute func(string, ...string) ([]byte, error)) ([]devicekit.Device, error) {
	directory, err := os.MkdirTemp("", "gofastr-device-doctor-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(directory)
	path := filepath.Join(directory, "devices.json")
	if _, err := execute("xcrun", "devicectl", "list", "devices", "--quiet", "--timeout", "15", "--json-output", path); err != nil {
		return nil, err
	}
	content, err := extensionAsset(directory, "devices.json", 8<<20)
	if err != nil {
		return nil, err
	}
	return devicekit.ParseCoreDevices(content)
}

type deviceAppInfo struct {
	Identifier string   `json:"CFBundleIdentifier"`
	Executable string   `json:"CFBundleExecutable"`
	Platforms  []string `json:"CFBundleSupportedPlatforms"`
	Camera     string   `json:"NSCameraUsageDescription"`
	Microphone string   `json:"NSMicrophoneUsageDescription"`
	URLTypes   []struct {
		Schemes []string `json:"CFBundleURLSchemes"`
	} `json:"CFBundleURLTypes"`
}

func inspectDeviceApp(options deviceDoctorOptions, required map[string]bool, devices []devicekit.Device,
	execute func(string, ...string) ([]byte, error), now time.Time) []check {
	if options.app == "" {
		return []check{{name: "existing signed physical .app", got: "NOT CHECKED: --app is required for readiness", fix: "supply an existing owner-authorized signed device build; doctor does not build/sign/install"}}
	}
	var checks []check
	add := func(name string, ok bool, got, fix string) {
		checks = append(checks, check{name: name, ok: ok, got: got, fix: fix})
	}
	if _, err := extensionAsset(options.app, "Info.plist", 1<<20); err != nil {
		add("app Info.plist", false, err.Error(), "supply a complete existing .app bundle")
		return checks
	}
	content, err := execute("plutil", "-convert", "json", "-o", "-", filepath.Join(options.app, "Info.plist"))
	var info deviceAppInfo
	if err == nil {
		err = json.Unmarshal(content, &info)
	}
	if err != nil {
		add("app Info.plist", false, err.Error(), "supply a valid existing .app bundle")
		return checks
	}
	add("physical iOS bundle identity/platform", len(info.Platforms) == 1 && info.Platforms[0] == "iPhoneOS" && info.Identifier != "", fmt.Sprintf("%q %v", info.Identifier, info.Platforms), "use an iphoneos product, not an iphonesimulator build")
	executable := info.Executable
	validExecutable := executable != "" && filepath.Base(executable) == executable && !strings.ContainsAny(executable, `/\\`) && executable != "." && executable != ".."
	if validExecutable {
		path := filepath.Join(options.app, executable)
		metadata, err := os.Lstat(path)
		if validExecutable = err == nil && metadata.Mode().IsRegular(); validExecutable {
			binary, err := macho.Open(path)
			if validExecutable = err == nil; err == nil {
				validExecutable = binary.Cpu == macho.CpuArm64 && binary.Type == macho.TypeExec
				binary.Close()
			}
		}
	}
	add("arm64 Mach-O executable", validExecutable, executable, "supply the existing physical arm64 product; doctor will not compile or replace it")
	for _, purpose := range []struct{ name, value string }{{"camera", info.Camera}, {"microphone", info.Microphone}} {
		declared := strings.TrimSpace(purpose.value) != ""
		add(purpose.name+" purpose string", declared || !required[purpose.name], cmdflags.FirstNonEmpty(map[bool]string{true: purpose.value}[declared], "not declared; feature not checked unless --require includes it"), "add a specific purpose string in your normal build before enabling this feature; doctor does not edit bundles or request permission")
	}
	if options.scheme != "" {
		found := false
		for _, group := range info.URLTypes {
			found = found || slices.Contains(group.Schemes, options.scheme)
		}
		add("expected reminder/deep-link scheme", found, options.scheme, "build the app with the expected --url-scheme; notification authorization and tapping remain manual NOT RUN gates")
	}
	_, err = execute("codesign", "--verify", "--deep", "--strict", options.app)
	add("existing code signature verification", err == nil, fmt.Sprint(err), "provide an already signed, unmodified authorized development build; doctor never signs")
	signature, err := execute("codesign", "-d", "--verbose=4", options.app)
	team := provision.SignatureTeam(string(signature))
	add("non-ad-hoc team signature", err == nil && team != "" && !strings.Contains(string(signature), "Signature=adhoc"), team, "ad-hoc/simulator signing does not establish physical deployment readiness")
	if _, err := extensionAsset(options.app, "embedded.mobileprovision", 4<<20); err != nil {
		add("development provisioning profile", false, err.Error(), "supply an existing development/ad-hoc device-test build with embedded provisioning; distribution workflows are outside this gate")
		return checks
	}
	profile, err := execute("security", "cms", "-D", "-i", filepath.Join(options.app, "embedded.mobileprovision"))
	if err != nil {
		add("provisioning profile decode", false, err.Error(), "inspect the existing profile in Xcode; doctor never changes it")
		return checks
	}
	profileCheck, err := provision.InspectProvisioningMode(profile, info.Identifier, team, devices, now, options.allowAppStore)
	add("provisioning expiry/team/app/device match", err == nil, profileCheck, "use an unexpired matching existing profile allowing the selected device; provisioning/signing changes require the owner outside doctor")
	return checks
}

// codesign -d reports signature metadata on stderr. Other probes return
// machine-readable data on stdout and can emit unrelated warnings on stderr.
func readinessOutput(cmd *exec.Cmd, name string, args []string) ([]byte, error) {
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(diagnostics.String()))
	}
	if name == "codesign" && len(args) > 0 && args[0] == "-d" {
		return diagnostics.Bytes(), nil
	}
	return out, nil
}
