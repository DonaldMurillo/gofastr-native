package main

import (
	"archive/zip"
	"bytes"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/redact"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

type androidSDK struct {
	root, buildTools, androidJar, ndk, adb, emulator string
	api                                              int
	javac, keytool                                   string
}

func findAndroidSDK(dry bool) (androidSDK, error) {
	var s androidSDK
	var missing []string
	s.root = firstEnv("ANDROID_HOME", "ANDROID_SDK_ROOT")
	if s.root == "" {
		if home, err := os.UserHomeDir(); err == nil {
			for _, p := range []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Android", "Sdk"), filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk")} {
				if projectfs.IsDir(p) {
					s.root = p
					break
				}
			}
		}
	}
	if s.root == "" {
		missing = append(missing, "the Android SDK (set ANDROID_HOME)")
		s.root = "$ANDROID_HOME"
	}
	if v := highestVersionDir(filepath.Join(s.root, "build-tools")); v != "" {
		s.buildTools = filepath.Join(s.root, "build-tools", v)
	} else {
		missing = append(missing, "build-tools")
		s.buildTools = filepath.Join(s.root, "build-tools", "<version>")
	}
	if api := highestPlatform(filepath.Join(s.root, "platforms")); api > 0 {
		s.api = api
		if api < 33 {
			missing = append(missing, "an SDK platform API 33+ (runtime minimum remains API 24)")
		}
		s.androidJar = filepath.Join(s.root, "platforms", "android-"+strconv.Itoa(api), "android.jar")
	} else {
		missing = append(missing, "an SDK platform (platforms;android-NN)")
		s.androidJar = filepath.Join(s.root, "platforms", "android-<api>", "android.jar")
	}
	s.ndk = os.Getenv("ANDROID_NDK_HOME")
	if s.ndk == "" {
		if v := highestVersionDir(filepath.Join(s.root, "ndk")); v != "" {
			s.ndk = filepath.Join(s.root, "ndk", v)
		}
	}
	if s.ndk == "" {
		missing = append(missing, "the NDK (ndk;<version>)")
		s.ndk = filepath.Join(s.root, "ndk", "<version>")
	}
	s.adb = filepath.Join(s.root, "platform-tools", projectfs.ExecutableName("adb"))
	s.emulator = filepath.Join(s.root, "emulator", projectfs.ExecutableName("emulator"))
	s.javac, s.keytool = jdkTool("javac"), jdkTool("keytool")
	if s.javac == "" || s.keytool == "" {
		missing = append(missing, "a JDK (javac and keytool on PATH or under $JAVA_HOME)")
		s.javac, s.keytool = "javac", "keytool"
	}
	if len(missing) > 0 && !dry {
		return s, fmt.Errorf("missing %s", strings.Join(missing, ", "))
	}
	return s, nil
}

func (s androidSDK) tool(name string) string {
	if runtime.GOOS == "windows" {
		if name == "d8" || name == "apksigner" {
			name += ".bat"
		} else {
			name += ".exe"
		}
	}
	return filepath.Join(s.buildTools, name)
}

func buildAndroid(r *runner, a app, out string) (string, error) {
	return buildAndroidProfile(r, a, out, debugOptions())
}

func buildAndroidProfile(r *runner, a app, out string, o releaseOptions) (_ string, err error) {
	if o.release() {
		defer redactOutput(r, redact.SecretValues(o.android.storePassEnv, o.android.keyPassEnv))(&err)
	}
	if err := checkBindExports(r, a.PkgPath, a.Renderer, a.HostTemplate, "android"); err != nil {
		return "", err
	}
	traceFlags, err := debugTraceBindFlags(a.DebugTrace, o.release(), a.Renderer)
	if err != nil {
		return "", err
	}
	sdk, err := findAndroidSDK(r.dryRun)
	if err != nil {
		return "", fmt.Errorf("%w (run: gofastr-native doctor --platform %s)", err, o.androidPlatform())
	}
	if sdk.api > 0 && a.TargetSDK > sdk.api {
		return "", fmt.Errorf("Android target API %d exceeds compile API %d, install platforms;android-%d or lower --android-target-api", a.TargetSDK, sdk.api, a.TargetSDK)
	}
	a = a.forAndroid(a.TargetSDK)
	if a.PlayBillingConfig != "" && !r.dryRun && sdk.api < playBillingCompileSDK {
		return "", fmt.Errorf("Play Billing dependencies require an Android SDK platform API %d or newer", playBillingCompileSDK)
	}
	if len(a.ABIs) == 0 {
		a.ABIs = o.abis
	}
	var cert keystoreCert
	if o.release() {
		var names []string
		if o.apk {
			names = append(names, a.Exe+".apk")
		}
		if o.aab {
			names = append(names, a.Exe+".aab")
		}
		if err := removeStale(r, out, names...); err != nil {
			return "", err
		}
		if cert, err = preflightKeystore(r, sdk, o.android, time.Now()); err != nil {
			return "", err
		}
	}
	if a.Renderer == "native" {
		if a.Extensions, err = discoverPlatformExtensions(r, a.PkgPath, "android"); err != nil {
			return "", err
		}
		if a.androidMapConfig, err = configureAndroidMaps(a); err != nil {
			return "", err
		}
		if a.healthRationaleJava, err = configureAndroidHealthRationale(a); err != nil {
			return "", err
		}
		if len(a.healthRationaleJava) > 0 && !r.dryRun && sdk.api < 34 {
			return "", errors.New("Health Connect requires an Android SDK platform API 34 or newer")
		}
	} else if a.WebViewFeatures, err = discoverWebViewFeatures(r, a.PkgPath); err != nil {
		return "", err
	}
	work := filepath.Join(out, "work")
	androidWork, bin := filepath.Join(work, "android"), filepath.Join(work, "bin")
	var libraries androidLibraryBuild
	if a.PushConfig != "" || a.PlayBillingConfig != "" {
		if libraries, err = prepareAndroidLibraries(r, &a, androidWork); err != nil {
			return "", err
		}
	}
	if err := bootstrapGomobile(r, bin); err != nil {
		return "", err
	}
	r.env = append(r.env, "ANDROID_HOME="+sdk.root, "ANDROID_NDK_HOME="+sdk.ndk)
	compatibilityDir, err := androidLibcOverlay(r, work)
	if err != nil {
		return "", err
	}
	aar := filepath.Join(work, a.PkgName+".aar")
	binder := *r
	if compatibilityDir != "" {
		binder.dir = compatibilityDir
		binder.env = append(append([]string(nil), r.env...), "GOWORK=off")
	}
	packages := a.androidRuntimeBindPackages()
	linkname, err := androidLinknameFlags(&binder, packages)
	if err != nil {
		return "", err
	}
	bindArgs := append(append([]string{"bind", gomobileAndroidTarget(a.ABIs)}, goLDFlags(o.release(), true, linkname...)...), traceFlags...)
	if o.release() {
		bindArgs = append(bindArgs, "-tags="+releaseTag)
	}
	if err := binder.run("bind the Go app as an Android library", filepath.Join(bin, projectfs.ExecutableName("gomobile")),
		append(bindArgs, append([]string{"-androidapi", strconv.Itoa(a.MinSDK), "-o", aar}, packages...)...)...); err != nil {
		return "", err
	}
	r.step = binder.step
	unpacked := filepath.Join(work, "aar")
	if err := r.do("unpack the bindings and native libraries", func() error {
		if err := unpackAAR(aar, unpacked); err != nil {
			return err
		}
		return checkAARABIs(filepath.Join(unpacked, "jni"), a.ABIs)
	}); err != nil {
		return "", err
	}
	var arcoreJars []string
	if a.ARCoreAAR != "" {
		if arcoreJars, err = prepareARCore(r, &a, androidWork, filepath.Join(unpacked, "jni")); err != nil {
			return "", err
		}
	}
	if err := r.do("verify 16 KiB Android native-library alignment", func() error {
		return verifyELFAlignment16K(filepath.Join(unpacked, "jni"))
	}); err != nil {
		return "", err
	}
	classesJar := filepath.Join(unpacked, "classes.jar")
	sources, err := prepareAndroidHost(r, a, androidWork)
	if err != nil {
		return "", err
	}
	if err := pruneGeneratedSources(r, androidHostSourceRoots(androidWork), sources); err != nil {
		return "", err
	}
	var webViewJars []string
	if a.Renderer != "native" && a.HostTemplate == "" {
		if webViewJars, err = prepareAndroidWebViewLibraries(r, androidWork); err != nil {
			return "", err
		}
	}
	manifest := filepath.Join(androidWork, "AndroidManifest.xml")
	if err := r.do("generate AndroidManifest.xml", func() error {
		return writeRendered("templates/android/AndroidManifest.xml.tmpl", manifest, a)
	}); err != nil {
		return "", err
	}
	resourceArgs, err := prepareAndroidFeatureResources(r, sdk, a, androidWork)
	if err != nil {
		return "", err
	}
	if a.ARCoreAAR != "" || a.PushConfig != "" || a.PlayBillingConfig != "" || len(webViewJars) != 0 {
		resourceArgs = append(resourceArgs, "--auto-add-overlay")
		libRes, err := libraries.resourceArgs(r, sdk)
		if err != nil {
			return "", err
		}
		resourceArgs = append(resourceArgs, libRes...)
		pkgs := libraries.packages
		if a.ARCoreAAR != "" {
			arRes, err := compileARCoreResources(r, sdk, androidWork)
			if err != nil {
				return "", err
			}
			resourceArgs, pkgs = append(resourceArgs, arRes...), append(pkgs, "com.google.ar.core")
		}
		if a.PushConfig != "" {
			pushRes, err := compilePushResources(r, sdk, a, androidWork)
			if err != nil {
				return "", err
			}
			resourceArgs = append(resourceArgs, pushRes...)
		}
		if len(webViewJars) != 0 {
			wvRes, err := compileAndroidWebViewResources(r, sdk, androidWork)
			if err != nil {
				return "", err
			}
			resourceArgs, pkgs = append(resourceArgs, wvRes...), append(pkgs, "androidx.core")
		}
		rSources, stableIDs, err := linkAndroidLibraryResources(r, sdk, a, androidWork, manifest, resourceArgs, pkgs)
		if err != nil {
			return "", err
		}
		resourceArgs, sources = append(resourceArgs, "--stable-ids", stableIDs), append(sources, rSources...)
	}
	libraryJars := slices.Concat(libraries.jars, arcoreJars, webViewJars)
	classpath := append([]string{sdk.androidJar, classesJar}, libraryJars...)
	classes := filepath.Join(androidWork, "classes")
	if err := r.do("clear old classes", func() error { return os.RemoveAll(classes) }); err != nil {
		return "", err
	}
	compileErr := func(err error) error {
		var origins []string
		for index, d := range a.Extensions {
			if d.manifest.Android != nil {
				origins = append(origins, fmt.Sprintf("  extension-%d/ holds %s from %s", index, d.manifest.Name, d.directory))
			}
		}
		if len(origins) > 0 {
			return fmt.Errorf("%w\nIf an error is in a file under work/android/extension-N/, that file is a copy from one of these libraries; fix the original:\n%s\nRun gofastr-native extension check --android --pkg %s to compile them on their own.", err, strings.Join(origins, "\n"), a.PkgPath)
		}
		return err
	}
	if len(splitKotlinSources(sources)) > 0 {
		toolchain, err := resolveKotlin(r, "")
		if err != nil {
			return "", err
		}
		if libraries.assets == "" {
			libraries.assets = filepath.Join(androidWork, "libraries", "assets")
			resourceArgs = append(resourceArgs, "-A", libraries.assets)
		}
		if err := r.do("include Kotlin standard library license and copyright", func() error {
			return writeKotlinStdlibNotices(libraries.assets)
		}); err != nil {
			return "", err
		}
		libraryJars = withKotlinStdlib(libraryJars, toolchain.Stdlib)
		classpath = append([]string{sdk.androidJar, classesJar}, libraryJars...)
		if err := compileKotlin(r, toolchain, classes, sources, classpath[:len(classpath)-1], true); err != nil {
			return "", compileErr(err)
		}
		classpath, sources = append(classpath, classes), javaSources(sources)
	}
	javaArgs := []string{"--release", "11", "-encoding", "UTF-8", "-nowarn", "-classpath", strings.Join(classpath, string(os.PathListSeparator)), "-d", classes}
	if err := r.run("compile the Java host", sdk.javac, append(javaArgs, sources...)...); err != nil {
		return "", compileErr(err)
	}
	dex, err := compileDex(r, sdk, a, androidWork, classes, classesJar, libraryJars)
	if err != nil {
		return "", err
	}
	if o.release() {
		return releaseAndroid(r, sdk, a, o, out, androidReleaseInputs{work: work, manifest: manifest,
			dexFile: filepath.Join(dex, "classes.dex"), jniDir: filepath.Join(unpacked, "jni"), resourceArgs: resourceArgs}, cert)
	}
	base, unsigned, aligned := filepath.Join(androidWork, "base.apk"), filepath.Join(androidWork, "unsigned.apk"), filepath.Join(androidWork, "aligned.apk")
	if err := r.run("link the manifest into a base APK", sdk.tool("aapt2"), aapt2LinkArgs(sdk, a, manifest, base, resourceArgs, false)...); err != nil {
		return "", err
	}
	if err := r.do("add classes.dex and the native libraries", func() error {
		return addToAPK(base, unsigned, filepath.Join(dex, "classes.dex"), filepath.Join(unpacked, "jni"))
	}); err != nil {
		return "", err
	}
	if err := r.run("align the APK", sdk.tool("zipalign"), "-p", "-f", "4", unsigned, aligned); err != nil {
		return "", err
	}
	ks, err := debugKeystore(r, sdk, work, o.phone)
	if err != nil {
		return "", err
	}
	apk := filepath.Join(out, a.Exe+".apk")
	if err := r.run("sign the APK with the debug key", sdk.tool("apksigner"), "sign",
		"--ks", ks, "--ks-pass", "pass:android", "--key-pass", "pass:android", "--ks-key-alias", "androiddebugkey",
		"--out", apk, aligned); err != nil {
		return "", err
	}
	return apk, nil
}

func compileDex(r *runner, sdk androidSDK, a app, androidWork, classes, classesJar string, libraryJars []string) (string, error) {
	classFiles := []string{filepath.Join(classes, "<class files>")}
	if !r.dryRun {
		var err error
		if classFiles, err = listFiles(classes, ".class"); err != nil {
			return "", err
		}
		if class := a.AndroidHealthRationaleClass(); class != "" {
			if !slices.Contains(classFiles, filepath.Join(classes, filepath.FromSlash(strings.ReplaceAll(class, ".", "/")+".class"))) {
				return "", fmt.Errorf("--android-health-rationale must define %s", class)
			}
		}
	}
	dex := filepath.Join(androidWork, "dex")
	if err := r.do("clear old dex output", func() error { return projectfs.ResetDir(dex) }); err != nil {
		return "", err
	}
	d8Args := append(append(append([]string{"--release", "--min-api", strconv.Itoa(a.MinSDK), "--lib", sdk.androidJar, "--output", dex}, classFiles...), classesJar), libraryJars...)
	if runtime.GOOS == "windows" && !r.dryRun {
		argsFile := filepath.Join(androidWork, "d8.args")
		if err := projectfs.WriteOwnerOnly(argsFile, []byte(strings.Join(d8Args, "\n")+"\n")); err != nil {
			return "", err
		}
		d8Args = []string{"@" + argsFile}
	}
	if err := r.runFiltered("convert the Java classes to dex", d8KotlinMetadataNote, "d8 lines about Kotlin metadata newer than it reads, left out; those classes dex unchanged", sdk.tool("d8"), d8Args...); err != nil {
		return "", err
	}
	return dex, nil
}

func verifyELFAlignment16K(jniDir string) error {
	libs, err := listFiles(jniDir, ".so")
	if err != nil {
		return err
	}
	for _, p := range libs {
		lib, err := elf.Open(p)
		if err != nil {
			return err
		}
		for _, seg := range lib.Progs {
			if seg.Type == elf.PT_LOAD && seg.Align < 16384 {
				lib.Close()
				return fmt.Errorf("%s is not aligned for Android 16 KiB pages; use an NDK supporting -z max-page-size=16384", p)
			}
		}
		lib.Close()
	}
	return nil
}

func runAndroid(r *runner, a app, apk string, opts runOpts) error {
	sdk, err := findAndroidSDK(r.dryRun)
	if err != nil {
		return err
	}
	serial, err := androidDevice(r, sdk, opts.device, opts.phone)
	if err != nil {
		return &deviceLookupError{err}
	}
	if _, err := installAndroidAPK(r, sdk, serial, a.ID, apk); err != nil {
		return err
	}
	if err := launchAndroid(r, sdk, serial, a.ID); err != nil {
		return err
	}
	if opts.screenshot != "" {
		if err := screenshotAndroid(r, sdk, serial, opts.screenshot, opts.wait); err != nil {
			return err
		}
	}
	androidRunning(r, sdk, serial, a, opts.phone)
	return nil
}

func installAndroidAPK(r *runner, sdk androidSDK, serial, id, apk string) (map[string]bool, error) {
	out := r.out
	marker := &markerWriter{w: out, needles: slices.Concat(androidInstallFailures, []string{"INSTALL_FAILED", "INSTALL_PARSE_FAILED"})}
	r.out = marker
	err := r.run("install the app", sdk.adb, "-s", serial, "install", "-r", "--no-incremental", apk)
	r.out = out
	if err != nil {
		if hint := androidInstallHint(marker.found, id, serial, sdk.adb); hint != "" {
			err = fmt.Errorf("%w\n    %s", err, hint)
		}
	}
	return marker.found, err
}

func launchAndroid(r *runner, sdk androidSDK, serial, id string) error {
	return r.run("launch the app", sdk.adb, "-s", serial, "shell", "am", "start", "-W", "-n", id+"/.MainActivity")
}

func screenshotAndroid(r *runner, sdk androidSDK, serial, dst string, wait time.Duration) error {
	r.sleep(wait, "for the first page")
	data, err := r.outputBytes("take a screenshot", nil, sdk.adb, "-s", serial, "exec-out", "screencap", "-p")
	if err != nil {
		return err
	}
	return r.do("write "+dst, func() error {
		src := bytes.NewReader(data)
		if _, err := png.Decode(src); err != nil {
			return fmt.Errorf("invalid PNG screenshot from %s: %w", serial, err)
		}
		if src.Len() != 0 {
			return fmt.Errorf("invalid PNG screenshot from %s: trailing data", serial)
		}
		f, err := os.CreateTemp(filepath.Dir(dst), ".screenshot-*.tmp")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		if _, err := f.Write(data); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		return os.Rename(f.Name(), dst)
	})
}

func androidLogArgs(serial string, options ...string) []string {
	return append(append([]string{"-s", serial, "logcat"}, options...), "-s", "gofastr-native", "GoLog", "chromium")
}

func androidRunning(r *runner, sdk androidSDK, serial string, a app, phone bool) {
	fmt.Fprintf(r.out, "\nRunning on %s.\n  Logs:     %s\n", serial, shellJoin(sdk.adb, androidLogArgs(serial)))
	if phone {
		fmt.Fprintln(r.out, "  The app stays installed when the phone is disconnected.")
	}
	if a.HostTemplate == "" && a.Renderer != "native" {
		fmt.Fprintln(r.out, "  DevTools: chrome://inspect in desktop Chrome")
	}
}

func (r *runner) listAndroidDevices(adb, step, placeholder string, startServer bool) (string, error) {
	ctx, cancel := context.WithTimeout(r.ctx, adbProbeTimeout)
	defer cancel()
	list := *r
	list.ctx = ctx
	if startServer {
		list.tolerate("start the adb server", adb, "start-server")
	}
	out, err := list.output(step, placeholder, adb, "devices")
	r.step = list.step
	return out, err
}

func androidDevice(r *runner, sdk androidSDK, want string, phone bool) (string, error) {
	step := "list attached devices"
	if phone {
		step = "select an attached phone for android-device"
	}
	listing, err := r.listAndroidDevices(sdk.adb, step, "", true)
	if err != nil {
		return "", err
	}
	if phone {
		if r.dryRun {
			return cmdflags.FirstNonEmpty(want, "<phone-serial>"), nil
		}
		devices := parseADBDeviceStates(listing)
		markVirtualDevices(devices, want, sdk.adb, r.adbProbe)
		return pickAndroidPhone(devices, want)
	}
	if !r.dryRun && want != "" {
		for _, d := range parseADBDeviceStates(listing) {
			if d.serial == want {
				if !d.ready() {
					return "", fmt.Errorf("device %s is %s: %s", want, d.state, androidStateFix(d))
				}
				return want, nil
			}
		}
	}
	serials := parseADBDevices(listing)
	if want == "" && len(serials) == 0 && !r.dryRun {
		for _, d := range parseADBDeviceStates(listing) {
			if !d.emulator() {
				fmt.Fprintf(r.out, "    note: phone %s is %s and cannot be used, so an emulator starts instead. Fix: %s\n", d.serial, d.state, androidStateFix(d))
			}
		}
	}
	if len(serials) > 0 && !r.dryRun {
		if want == "" {
			if len(serials) > 1 {
				fmt.Fprintf(r.out, "    using %s; also attached: %s (choose with --device)\n", serials[0], strings.Join(serials[1:], ", "))
			}
			return serials[0], nil
		}
		for _, s := range serials {
			if strings.HasPrefix(s, "emulator-") {
				if name, err := r.adbProbe(sdk.adb, "-s", s, "emu", "avd", "name"); err == nil && consoleAVDName(name) == want {
					return s, nil
				}
			}
		}
	}
	if !r.dryRun && (strings.HasPrefix(want, "emulator-") || devicekit.AndroidNetworkSerial(want)) {
		return "", fmt.Errorf("requested adb device %q is not attached", want)
	}
	avd := want
	if avd == "" {
		avds, err := r.output("list emulator images (AVDs)", "<avd>", sdk.emulator, "-list-avds")
		if err != nil {
			return "", err
		}
		names := strings.Fields(avds)
		if len(names) == 0 {
			return "", errors.New("no device attached and no AVD to boot: create one in Android Studio's Device Manager or with avdmanager (see gofastr-native doctor), or connect a phone and use --platform android-device")
		}
		avd = preferredAndroidAVD(names)
	}
	port := 5554
	for strings.Contains(listing, fmt.Sprintf("emulator-%d", port)) {
		port += 2
	}
	serial := fmt.Sprintf("emulator-%d", port)
	if err := r.do("boot the emulator "+avd+" in the background", func() error {
		cmd := exec.Command(sdk.emulator, "-avd", avd, "-port", strconv.Itoa(port), "-netdelay", "none", "-netspeed", "full")
		cmd.Env = append(os.Environ(), r.env...)
		return cmd.Start()
	}); err != nil {
		return "", err
	}
	waitContext, cancel := context.WithTimeout(r.ctx, 4*time.Minute)
	defer cancel()
	waiter := *r
	waiter.ctx = waitContext
	if err := waiter.run("wait for the emulator to attach", sdk.adb, "-s", serial, "wait-for-device"); err != nil {
		return "", err
	}
	r.step = waiter.step
	if !r.dryRun {
		deadline := time.Now().Add(4 * time.Minute)
		for {
			if done, err := waiter.quietOutput(sdk.adb, "-s", serial, "shell", "getprop", "sys.boot_completed"); err == nil && strings.TrimSpace(done) == "1" {
				break
			}
			if time.Now().After(deadline) || waitContext.Err() != nil {
				return "", errors.New("the emulator did not finish booting within 4 minutes")
			}
			time.Sleep(2 * time.Second)
		}
	}
	listing, err = r.listAndroidDevices(sdk.adb, "find the emulator's serial", "emulator-5554", false)
	if err != nil {
		return "", err
	}
	if r.dryRun {
		return "emulator-5554", nil
	}
	if slices.Contains(parseADBDevices(listing), serial) {
		return serial, nil
	}
	return "", errors.New("the emulator booted but adb lists no device")
}

func preferredAndroidAVD(names []string) string {
	best, score := "", -100
	for _, name := range names {
		candidate, lower := 0, strings.ToLower(name)
		if strings.Contains(lower, "pixel") || strings.Contains(lower, "phone") {
			candidate += 10
		}
		if strings.Contains(lower, "tv") {
			candidate -= 20
		}
		if best == "" || candidate > score {
			best, score = name, candidate
		}
	}
	return best
}

func (r *runner) quietOutput(name string, args ...string) (string, error) {
	b, err := r.command(name, args...).Output()
	return string(b), err
}

func consoleAVDName(out string) string {
	first, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(first)
}

func parseADBDevices(out string) []string {
	var serials []string
	for _, d := range parseADBDeviceStates(out) {
		if d.ready() {
			serials = append(serials, d.serial)
		}
	}
	return serials
}

func debugKeystore(r *runner, sdk androidSDK, work string, phone bool) (string, error) {
	if home, err := os.UserHomeDir(); err == nil {
		if p := filepath.Join(home, ".android", "debug.keystore"); projectfs.FileExists(p) {
			return p, nil
		}
	}
	p := filepath.Join(work, "debug.keystore")
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	if phone {
		mobile, err := filepath.Abs(filepath.Join("dist", "mobile"))
		if err != nil {
			return "", err
		}
		if work == filepath.Join(mobile, "android-device", "work") {
			previous := filepath.Join(mobile, "android-emu", "work", "debug.keystore")
			if _, err := os.Stat(previous); err == nil {
				return previous, nil
			} else if !os.IsNotExist(err) {
				return "", err
			}
		}
	}
	err := r.run("create a debug signing key", sdk.keytool, "-genkeypair", "-keystore", p,
		"-storepass", "android", "-keypass", "android", "-alias", "androiddebugkey",
		"-keyalg", "RSA", "-keysize", "2048", "-validity", "10000", "-dname", "CN=Android Debug,O=Android,C=US")
	return p, err
}

func unpackAAR(aar, dst string) error {
	zr, err := zip.OpenReader(aar)
	if err != nil {
		return err
	}
	defer zr.Close()
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	root, err := mkRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range zr.File {
		name := path.Clean(f.Name)
		if name != "classes.jar" && !(strings.HasPrefix(name, "jni/") && strings.HasSuffix(name, ".so")) {
			continue
		}
		if err := copyZipEntry(root, f, name); err != nil {
			return err
		}
	}
	return nil
}

// mkRoot creates dst and opens it as an os.Root: entry names from the
// archive are written through it, so none can escape.
func mkRoot(dst string) (*os.Root, error) {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return nil, err
	}
	return os.OpenRoot(dst)
}

func copyZipEntry(root *os.Root, f *zip.File, name string) error {
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	w, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, io.LimitReader(rc, 1<<30)); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

func addToAPK(base, dst, dexFile, jniDir string) (err error) {
	zr, err := zip.OpenReader(base)
	if err != nil {
		return err
	}
	defer zr.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			out.Close()
		}
	}()
	zw := zip.NewWriter(out)
	for _, f := range zr.File {
		if err = zw.Copy(f); err != nil {
			return err
		}
	}
	add := func(name, src string) error {
		b, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	}
	dexFiles, err := dexOutputs(dexFile)
	if err != nil {
		return err
	}
	for _, file := range dexFiles {
		if err = add(filepath.Base(file), file); err != nil {
			return err
		}
	}
	libs, err := listFiles(jniDir, ".so")
	if err != nil {
		return err
	}
	if len(libs) == 0 {
		return fmt.Errorf("no native libraries under %s: gomobile bind wrote no jni/<abi>/*.so", jniDir)
	}
	for _, lib := range libs {
		rel, err := filepath.Rel(jniDir, lib)
		if err != nil {
			return err
		}
		if err = add("lib/"+filepath.ToSlash(rel), lib); err != nil {
			return err
		}
	}
	if err = zw.Close(); err != nil {
		return err
	}
	return out.Close()
}

func dexOutputs(dexFile string) ([]string, error) {
	files := []string{dexFile}
	for n := 2; ; n++ {
		next := filepath.Join(filepath.Dir(dexFile), fmt.Sprintf("classes%d.dex", n))
		if _, err := os.Stat(next); errors.Is(err, fs.ErrNotExist) {
			return files, nil
		} else if err != nil {
			return nil, err
		}
		files = append(files, next)
	}
}

func listFiles(dir, suffix string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, suffix) {
			files = append(files, p)
		}
		return err
	})
	sort.Strings(files)
	return files, err
}

func highestVersionDir(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best, bestVer := "", []int(nil)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var ver []int
		ok := true
		for _, p := range strings.Split(e.Name(), ".") {
			n, err := strconv.Atoi(p)
			if err != nil {
				ok = false
				break
			}
			ver = append(ver, n)
		}
		if ok && (best == "" || compareVersions(ver, bestVer) > 0) {
			best, bestVer = e.Name(), ver
		}
	}
	return best
}

func highestPlatform(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	best := 0
	for _, e := range entries {
		if n, err := strconv.Atoi(strings.TrimPrefix(e.Name(), "android-")); err == nil && n > best && projectfs.FileExists(filepath.Join(dir, e.Name(), "android.jar")) {
			best = n
		}
	}
	return best
}

func d8KotlinMetadataNote(line string) bool {
	return strings.HasPrefix(line, "Info: Unexpected error while reading ") && strings.Contains(line, "kotlin.Metadata") ||
		strings.HasPrefix(line, "Warning: An error occurred when parsing kotlin metadata.")
}

func jdkTool(name string) string {
	name = projectfs.ExecutableName(name)
	if jh := os.Getenv("JAVA_HOME"); jh != "" {
		if p := filepath.Join(jh, "bin", name); projectfs.FileExists(p) {
			return p
		}
	}
	p, _ := exec.LookPath(name)
	return p
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

// linknameExempt lists packages that must reach into the standard library
// with //go:linkname on Android. github.com/wlynxg/anet, which pion's
// WebRTC stack uses, replaces net.Interfaces: Android 11+ forbids the
// netlink socket the standard library opens. Go 1.23+ refuses such links
// unless the linker gets -checklinkname=0.
var linknameExempt = []string{"github.com/wlynxg/anet"}

// androidLinknameFlags returns -checklinkname=0 only when the bound
// packages depend on an exempt package, so other apps keep the check.
func androidLinknameFlags(r *runner, packages []string) ([]string, error) {
	probe := *r
	probe.env = append(append([]string(nil), r.env...), "GOOS=android", "GOARCH=arm64", "CGO_ENABLED=1")
	output, err := probe.outputBytes("check dependencies that need linker exemptions", nil, "go",
		append([]string{"list", "-deps", "-f", "{{.ImportPath}}"}, packages...)...)
	r.step = probe.step
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Fields(string(output)) {
		if slices.Contains(linknameExempt, strings.TrimSpace(line)) {
			return []string{"-checklinkname=0"}, nil
		}
	}
	return nil, nil
}
