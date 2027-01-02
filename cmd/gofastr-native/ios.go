package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	hostios "github.com/DonaldMurillo/gofastr-native/mobilehost/ios"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

type iosTarget struct {
	sdk, gomobile, triple string
	device                bool
}

func simulatorTarget(minOS string) iosTarget {
	return iosTarget{sdk: "iphonesimulator", gomobile: "iossimulator", triple: simArch() + "-apple-ios" + minOS + "-simulator"}
}

func deviceTarget(minOS string) iosTarget {
	return iosTarget{sdk: "iphoneos", gomobile: "ios", triple: "arm64-apple-ios" + minOS, device: true}
}

type iosSigner interface {
	sign(r *runner, label, bundleID, bundle string) error
}

func buildIOS(r *runner, a app, out string) (string, error) {
	return buildIOSFor(r, a, out, simulatorTarget(a.MinOS), nil, false)
}

func buildIOSFor(r *runner, a app, out string, t iosTarget, signer iosSigner, release bool) (string, error) {
	if err := checkBindExports(r, a.PkgPath, a.Renderer, a.HostTemplate, "ios"); err != nil {
		return "", err
	}
	traceFlags, err := debugTraceBindFlags(a.DebugTrace, release, a.Renderer)
	if err != nil {
		return "", err
	}
	a = a.forIOS()
	if a.HostTemplate == "" {
		if a.Extensions, err = discoverExtensions(r, a.PkgPath); err != nil {
			return "", err
		}
		if a.IOSAppIntents != "" && !r.dryRun {
			if _, err := loadIOSAppIntents(r, &a); err != nil {
				return "", err
			}
		}
	}
	return assembleIOSBundle(r, a, out, t, signer, release, traceFlags)
}

func assembleIOSBundle(r *runner, a app, out string, t iosTarget, signer iosSigner, release bool, traceFlags []string) (string, error) {
	work := filepath.Join(out, "work")
	bin := filepath.Join(work, "bin")
	if err := bootstrapGomobile(r, bin); err != nil {
		return "", err
	}
	sdkDesc, bindDesc, doctorPlatform := "find the iOS simulator SDK", "bind the Go app as an iOS simulator framework", "ios-sim"
	if t.device {
		sdkDesc, bindDesc, doctorPlatform = "find the iOS device SDK", "bind the Go app as an iOS device framework", "ios-device"
	}
	sdk, err := r.output(sdkDesc, "<"+t.sdk+"-sdk>", "xcrun", "--sdk", t.sdk, "--show-sdk-path")
	if err != nil {
		return "", fmt.Errorf("%w\n    (is Xcode installed and selected? run: gofastr-native doctor --platform %s)", err, doctorPlatform)
	}
	xcf := filepath.Join(work, a.Prefix+".xcframework")
	bindArgs := append(append([]string{"bind", "-target=" + t.gomobile, "-iosversion=" + a.MinOS}, goLDFlags(release, false)...), traceFlags...)
	if release {
		bindArgs = append(bindArgs, "-tags="+releaseTag)
	}
	bindArgs = append(append(bindArgs, "-o", xcf), a.iosBindPackages()...)
	if err := r.run(bindDesc, filepath.Join(bin, "gomobile"), bindArgs...); err != nil {
		return "", err
	}
	slice := filepath.Join(xcf, map[bool]string{true: "<ios-arm64-slice>", false: "<simulator-slice>"}[t.device])
	if !r.dryRun {
		if t.device {
			slice, err = deviceSlice(xcf, a.Prefix)
		} else {
			slice, err = simulatorSlice(xcf, a.Prefix)
		}
		if err != nil {
			return "", err
		}
	}
	iosWork := filepath.Join(work, "ios")
	sources, err := prepareIOSHost(r, a, iosWork)
	if err != nil {
		return "", err
	}
	if err := pruneGeneratedSources(r, []string{filepath.Join(iosWork, "renderer"), filepath.Join(iosWork, "host")}, sources); err != nil {
		return "", err
	}
	appDir := filepath.Join(out, a.Exe+".app")
	if err := r.do("create "+appDir, func() error { return projectfs.ResetDir(appDir) }); err != nil {
		return "", err
	}
	args := []string{"--sdk", t.sdk, "swiftc", "-parse-as-library"}
	args = append(args, swiftCompileFlags(t.sdk, release, r.dryRun)...)
	args = append(args, "-module-name", "GofastrHost",
		"-target", t.triple, "-sdk", sdk, "-F", slice, "-framework", a.Prefix,
		"-framework", "Contacts", "-framework", "ContactsUI", "-framework", "Foundation", "-framework", "Security", "-framework", "CoreFoundation", "-Xlinker", "-weak_framework", "-Xlinker", "ActivityKit", "-Xlinker", "-weak_framework", "-Xlinker", "CoreSpotlight", "-Xlinker", "-weak_framework", "-Xlinker", "CoreNFC", "-lresolv",
		"-o", filepath.Join(appDir, a.Exe))
	args = append(append(args, iosFrameworkArgs(a.Extensions)...), sources...)
	if a.IOSAppIntents != "" && !a.iosControlsOnly {
		args = append(args, intentCompilerFlags(iosWork)...)
	}
	// The simulator reads entitlements from this section. They stay out of the
	// ad hoc signature, because macOS refuses to start a process whose ad hoc
	// signature claims restricted ones such as keychain-access-groups.
	args, err = appendSimulatorEntitlements(r, a, iosWork, t, args)
	if err != nil {
		return "", err
	}
	if err := r.run("compile the Swift host and link the Go framework", "xcrun", args...); err != nil {
		return "", err
	}
	if err := addIOSResources(r, a, work, appDir, sdk, t); err != nil {
		return "", err
	}
	if err := buildIOSExtensions(r, a, work, appDir, sdk, t, signer); err != nil {
		return "", err
	}
	if signer != nil {
		return appDir, signer.sign(r, "app", a.ID, appDir)
	}
	if err := r.run("sign the bundle ad hoc", "codesign", "--force", "--sign", "-", "--timestamp=none", appDir); err != nil {
		return "", err
	}
	return appDir, nil
}

func swiftCompileFlags(sdk string, optimize, dryRun bool) []string {
	jobs := strconv.Itoa(max(runtime.NumCPU(), 1))
	flags := []string{"-j", jobs}
	if optimize {
		flags = append(flags, "-O")
	} else {
		flags = append(flags, "-Onone")
	}
	if cacheDir := strings.TrimSpace(os.Getenv("GOFASTR_SWIFT_CACHE")); cacheDir != "" {
		modCache := filepath.Join(cacheDir, "module-cache", sdk)
		if dryRun || os.MkdirAll(modCache, 0o700) == nil {
			flags = append(flags, "-module-cache-path", modCache)
		}
	}
	return flags
}

func appendSimulatorEntitlements(r *runner, a app, iosWork string, t iosTarget, args []string) ([]string, error) {
	if t.device || (!a.Push && a.AppGroup == "" && !a.SecureStorage && !a.IOSNFC && len(a.IOSAssociatedDomains()) == 0) {
		return args, nil
	}
	entitlements := filepath.Join(iosWork, "SimulatorLinked.entitlements")
	if err := r.do("embed simulator entitlements", func() error {
		return writeRendered("templates/ios/DeviceFeatures.entitlements.tmpl", entitlements, a)
	}); err != nil {
		return nil, err
	}
	return append(args, "-Xlinker", "-sectcreate", "-Xlinker", "__TEXT", "-Xlinker", "__entitlements", "-Xlinker", entitlements), nil
}

func addIOSResources(r *runner, a app, work, appDir, sdk string, t iosTarget) error {
	iosWork := filepath.Join(work, "ios")
	if err := r.do("copy Info.plist into the bundle", func() error {
		return projectfs.CopyFileOwnerOnly(filepath.Join(iosWork, "Info.plist"), filepath.Join(appDir, "Info.plist"))
	}); err != nil {
		return err
	}
	if err := addIOSIcon(r, a, work, appDir, t); err != nil {
		return err
	}
	if err := addIOSPrivacyManifest(r, a, appDir); err != nil {
		return err
	}
	if a.IOSAppIntents != "" && !a.iosControlsOnly {
		return extractIntentMetadata(r, a, iosWork, appDir, sdk, t)
	}
	return nil
}

func (a app) iosBindPackages() []string {
	packages := []string{a.PkgPath}
	if a.Renderer == "native" && a.HostTemplate == "" {
		packages = append(packages, "github.com/DonaldMurillo/gofastr-native/render/ios/iosfilebind")
		if a.IOSAppIntents != "" {
			packages = append(packages, "github.com/DonaldMurillo/gofastr-native/render/ios/iosintentbind")
		}
		if len(a.IOSBackgroundJobs) > 0 {
			packages = append(packages, "github.com/DonaldMurillo/gofastr-native/device/jobs")
		}
		for _, d := range a.Extensions {
			for _, bind := range d.manifest.IOS.Bind {
				packages = append(packages, d.importPath+"/"+bind)
			}
		}
	}
	return packages
}

func (a app) IOSCaptureBinding() bool {
	return slices.Contains(a.iosBindPackages(), "github.com/DonaldMurillo/gofastr-native/extension/capture/capturebind")
}

func (a app) IOSBlockEditorBinding() bool {
	return slices.Contains(a.iosBindPackages(), "github.com/DonaldMurillo/gofastr-native/extension/blockeditor/blockeditorbind")
}

func (a app) IOSRTCBinding() bool {
	return slices.Contains(a.iosBindPackages(), "github.com/DonaldMurillo/gofastr-native/extension/rtc/rtcbind")
}

func (a app) iosCameraUsage() string {
	if a.Renderer != "native" || a.HostTemplate != "" || a.CameraUsage != defaultCameraUsage {
		return a.CameraUsage
	}
	if a.IOSCaptureBinding() {
		return "Use the camera when you choose to take a photo, record video, scan a code, or place an AR anchor."
	}
	return "Use the camera when you choose to take a photo, scan a code, or place an AR anchor."
}

func prepareIOSHost(r *runner, a app, directory string) ([]string, error) {
	src := filepath.Join(directory, "App.swift")
	if err := r.do("generate the Swift host and Info.plist", func() error {
		if err := writeRendered("templates/ios/App.swift.tmpl", src, a); err != nil {
			return err
		}
		if a.IOSAppIntents == "" {
			if err := os.Remove(filepath.Join(directory, controlSource)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		a.CameraUsage = a.iosCameraUsage()
		merged, notes := mergeIOSExtensionPlist(a)
		printIOSPlistNotes(r.out, notes)
		return writeRendered("templates/ios/Info.plist.tmpl", filepath.Join(directory, "Info.plist"), merged)
	}); err != nil {
		return nil, err
	}
	sources := []string{src}
	if a.HostTemplate != "" {
		return sources, nil
	}
	rendererSources, err := copyIOSLibrary(r, renderios.Sources, filepath.Join(directory, "renderer"), "UIKit renderer")
	if err != nil {
		return nil, err
	}
	extensionSources, err := copyIOSExtensions(r, a.Extensions, filepath.Join(directory, "renderer"))
	if err != nil {
		return nil, err
	}
	sources = slices.Concat(sources, rendererSources, extensionSources)
	if a.IOSAppIntents != "" {
		path, err := generateIOSAppIntentsForApp(r, a, directory)
		if err != nil {
			return nil, err
		}
		if path != "" {
			sources = append(sources, path)
		}
	}
	if a.Renderer != "native" {
		hostSources, err := copyIOSLibrary(r, hostios.Sources, filepath.Join(directory, "host"), "WebView service adapter")
		if err != nil {
			return nil, err
		}
		sources = append(sources, hostSources...)
	}
	return sources, nil
}

func copyIOSLibrary(r *runner, library fs.ReadFileFS, directory, label string) ([]string, error) {
	return copyEmbeddedSources(r, library, directory, "copy bundled "+label+" ")
}

func runIOS(r *runner, a app, appDir string, opts runOpts) error {
	listing, err := r.outputBytes("list the available simulators", []byte(`{"devices":{}}`), "xcrun", "simctl", "list", "devices", "available", "--json")
	if err != nil {
		return err
	}
	udid := "<simulator-udid>"
	if !r.dryRun {
		if udid, err = pickSimulator(listing, opts.device); err != nil {
			return err
		}
	}
	r.tolerate("boot the simulator (an already-booted one is fine)", "xcrun", "simctl", "boot", udid)
	r.tolerate("show the Simulator window", "open", "-a", "Simulator")
	for _, step := range []struct {
		desc string
		args []string
	}{
		{"wait until the simulator has booted", []string{"simctl", "bootstatus", udid, "-b"}},
		{"install the app", []string{"simctl", "install", udid, appDir}},
		{"launch the app", []string{"simctl", "launch", "--terminate-running-process", udid, a.ID}},
	} {
		if err := r.run(step.desc, "xcrun", step.args...); err != nil {
			return err
		}
	}
	if opts.screenshot != "" {
		r.sleep(opts.wait, "for the first page")
		if err := r.run("take a screenshot", "xcrun", "simctl", "io", udid, "screenshot", opts.screenshot); err != nil {
			return err
		}
	}
	fmt.Fprintf(r.out, "\nRunning on simulator %s.\n  Logs:      xcrun simctl spawn %s log stream --predicate 'process == \"%s\"'\n", udid, udid, a.Exe)
	if a.HostTemplate == "" && a.Renderer != "native" {
		fmt.Fprintf(r.out, "  Inspector: Safari > Develop > Simulator > %s\n", a.Name)
	}
	return nil
}

func iosFrameworkArgs(definitions []compiledExtension) []string {
	strong, weak := map[string]bool{}, map[string]bool{}
	for _, d := range definitions {
		for _, f := range d.manifest.IOS.Frameworks {
			strong[f] = true
		}
		for _, f := range d.manifest.IOS.WeakFrameworks {
			weak[f] = true
		}
	}
	var args []string
	for _, f := range slices.Sorted(maps.Keys(strong)) {
		args = append(args, "-framework", f)
	}
	for _, f := range slices.Sorted(maps.Keys(weak)) {
		if !strong[f] {
			args = append(args, "-weak_framework", f)
		}
	}
	return args
}

func simArch() string {
	if runtime.GOARCH == "amd64" {
		return "x86_64"
	}
	return "arm64"
}

func simulatorSlice(xcf, prefix string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(xcf, "*simulator*", prefix+".framework"))
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no simulator slice in %s (gomobile bind -target=iossimulator should have written one)", xcf)
	}
	return filepath.Dir(matches[0]), nil
}

func deviceSlice(xcf, prefix string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(xcf, "ios-*", prefix+".framework"))
	if err != nil {
		return "", err
	}
	var device []string
	for _, m := range matches {
		slice := filepath.Base(filepath.Dir(m))
		if !strings.Contains(slice, "simulator") && !strings.Contains(slice, "maccatalyst") && strings.Contains(slice, "arm64") {
			device = append(device, m)
		}
	}
	if len(device) != 1 {
		return "", fmt.Errorf("want exactly one ios-arm64 device slice in %s, found %d (gomobile bind -target=ios should have written one)", xcf, len(device))
	}
	return filepath.Dir(device[0]), nil
}

type simDevice struct {
	UDID        string `json:"udid"`
	Name        string `json:"name"`
	State       string `json:"state"`
	IsAvailable bool   `json:"isAvailable"`
	runtime     []int
}

func pickSimulator(listing []byte, want string) (string, error) {
	var parsed struct {
		Devices map[string][]simDevice `json:"devices"`
	}
	if err := json.Unmarshal(listing, &parsed); err != nil {
		return "", fmt.Errorf("read simctl's device list: %w", err)
	}
	var all []simDevice
	for rt, devs := range parsed.Devices {
		ver, ok := iosRuntimeVersion(rt)
		if !ok {
			continue
		}
		for _, d := range devs {
			if d.IsAvailable || d.State != "" {
				d.runtime = ver
				all = append(all, d)
			}
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if c := compareVersions(all[i].runtime, all[j].runtime); c != 0 {
			return c > 0
		}
		return all[i].Name < all[j].Name
	})
	if want != "" {
		for _, d := range all {
			if d.UDID == want || d.Name == want {
				return d.UDID, nil
			}
		}
		return "", fmt.Errorf("no available iOS simulator named %q (list them: xcrun simctl list devices available)", want)
	}
	for _, bootedOnly := range []bool{true, false} {
		for _, d := range all {
			if strings.HasPrefix(d.Name, "iPhone") && (!bootedOnly || d.State == "Booted") {
				return d.UDID, nil
			}
		}
	}
	return "", fmt.Errorf("no iPhone simulator is installed: Xcode > Settings > Components adds an iOS runtime")
}

func iosRuntimeVersion(key string) ([]int, bool) {
	_, rest, ok := strings.Cut(key, ".SimRuntime.iOS-")
	if !ok {
		return nil, false
	}
	var ver []int
	for _, p := range strings.Split(rest, "-") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		ver = append(ver, n)
	}
	return ver, true
}

func compareVersions(a, b []int) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return 0
}

type runOpts struct {
	device, screenshot string
	wait               time.Duration
	phone              bool
}
