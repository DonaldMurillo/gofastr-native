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

	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

// The Android build never touches Gradle or Android Studio. It drives the
// SDK's command-line tools directly:
//
//	gomobile bind -> <pkg>.aar (Java bindings + libgojni.so per ABI)
//	javac         -> the generated MainActivity.java
//	d8            -> classes.dex
//	aapt2 link    -> a base APK from the generated AndroidManifest.xml
//	(in Go)       -> add classes.dex and lib/<abi>/libgojni.so
//	zipalign, apksigner (debug key) -> an installable APK
//	adb / emulator -> boot, install, launch, screenshot

// androidSDK is what the build needs from the Android SDK. In a dry run
// a missing piece becomes a placeholder so the plan still prints.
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
				if isDir(p) {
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
		s.api = minSDK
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
	s.adb = filepath.Join(s.root, "platform-tools", executableName("adb"))
	s.emulator = filepath.Join(s.root, "emulator", executableName("emulator"))
	s.javac = jdkTool("javac")
	s.keytool = jdkTool("keytool")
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

func executableName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// buildAndroid is the debug build: debug key, both ABIs, an APK.
func buildAndroid(r *runner, a app, out string) (string, error) {
	return buildAndroidProfile(r, a, out, debugOptions())
}

// buildAndroidProfile builds with the given profile. The debug profile
// runs exactly the steps buildAndroid always ran; release ones are in
// android_release.go.
func buildAndroidProfile(r *runner, a app, out string, o releaseOptions) (_ string, err error) {
	if o.release() {
		// Every line the tools print and every error returned from here on
		// passes redaction; r.out is restored when the build returns.
		defer redactOutput(r, secretValues(o.android.storePassEnv, o.android.keyPassEnv))(&err)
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
	a = a.forAndroid(sdk.api)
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
		a.Extensions, err = discoverPlatformExtensions(r, a.PkgPath, "android")
		if err != nil {
			return "", err
		}
		a.androidMapConfig, err = configureAndroidMaps(a)
		if err != nil {
			return "", err
		}
		a.healthRationaleJava, err = configureAndroidHealthRationale(a)
		if err != nil {
			return "", err
		}
		if len(a.healthRationaleJava) > 0 && !r.dryRun && sdk.api < 34 {
			return "", errors.New("Health Connect requires an Android SDK platform API 34 or newer")
		}
	} else {
		a.WebViewFeatures, err = discoverWebViewFeatures(r, a.PkgPath)
		if err != nil {
			return "", err
		}
	}
	work := filepath.Join(out, "work")
	androidWork := filepath.Join(work, "android")
	var libraries androidLibraryBuild
	if a.PushConfig != "" || a.PlayBillingConfig != "" {
		if libraries, err = prepareAndroidLibraries(r, &a, androidWork); err != nil {
			return "", err
		}
	}
	bin := filepath.Join(work, "bin")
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
	bindArgs := append([]string{"bind", gomobileAndroidTarget(a.ABIs)}, goLDFlags(o.release(), true, linkname...)...)
	bindArgs = append(bindArgs, traceFlags...)
	if o.release() {
		bindArgs = append(bindArgs, "-tags="+releaseTag)
	}
	if err := binder.run("bind the Go app as an Android library",
		filepath.Join(bin, executableName("gomobile")), append(bindArgs,
			append([]string{"-androidapi", strconv.Itoa(a.MinSDK), "-o", aar}, packages...)...)...); err != nil {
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
		arcoreJars, err = prepareARCore(r, &a, androidWork, filepath.Join(unpacked, "jni"))
		if err != nil {
			return "", err
		}
	}
	if err := r.do("verify 16 KiB Android native-library alignment", func() error {
		libraries, err := listFiles(filepath.Join(unpacked, "jni"), ".so")
		if err != nil {
			return err
		}
		for _, path := range libraries {
			library, err := elf.Open(path)
			if err != nil {
				return err
			}
			for _, segment := range library.Progs {
				if segment.Type == elf.PT_LOAD && segment.Align < 16384 {
					library.Close()
					return fmt.Errorf("%s is not aligned for Android 16 KiB pages; use an NDK supporting -z max-page-size=16384", path)
				}
			}
			library.Close()
		}
		return nil
	}); err != nil {
		return "", err
	}
	classesJar := filepath.Join(unpacked, "classes.jar")

	sources, err := prepareAndroidHost(r, a, androidWork)
	if err != nil {
		return "", err
	}
	// Unchanged copies keep their timestamps. Files a removed extension, an
	// earlier renderer or an earlier application ID left behind are
	// deleted, so the copied directories hold exactly what javac compiles.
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
		libraryResources, err := libraries.resourceArgs(r, sdk)
		if err != nil {
			return "", err
		}
		resourceArgs = append(resourceArgs, libraryResources...)
		packages := libraries.packages
		if a.ARCoreAAR != "" {
			arResources, err := compileARCoreResources(r, sdk, androidWork)
			if err != nil {
				return "", err
			}
			resourceArgs = append(resourceArgs, arResources...)
			packages = append(packages, "com.google.ar.core")
		}
		if a.PushConfig != "" {
			pushResources, err := compilePushResources(r, sdk, a, androidWork)
			if err != nil {
				return "", err
			}
			resourceArgs = append(resourceArgs, pushResources...)
		}
		if len(webViewJars) != 0 {
			webViewResources, err := compileAndroidWebViewResources(r, sdk, androidWork)
			if err != nil {
				return "", err
			}
			resourceArgs = append(resourceArgs, webViewResources...)
			packages = append(packages, "androidx.core")
		}
		rSources, stableIDs, err := linkAndroidLibraryResources(r, sdk, a, androidWork, manifest, resourceArgs, packages)
		if err != nil {
			return "", err
		}
		resourceArgs = append(resourceArgs, "--stable-ids", stableIDs)
		sources = append(sources, rSources...)
	}
	libraryJars := append(append(libraries.jars, arcoreJars...), webViewJars...)
	classpath := append([]string{sdk.androidJar, classesJar}, libraryJars...)
	classes := filepath.Join(work, "android", "classes")
	if err := r.do("clear old classes", func() error { return os.RemoveAll(classes) }); err != nil {
		return "", err
	}
	compileErr := func(err error) error {
		var origins []string
		for index, definition := range a.Extensions {
			if definition.manifest.Android != nil {
				origins = append(origins, fmt.Sprintf("  extension-%d/ holds %s from %s", index, definition.manifest.Name, definition.directory))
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
		classpath = append(classpath, classes)
		sources = javaSources(sources)
	}
	javaArgs := []string{"--release", "11", "-encoding", "UTF-8", "-nowarn", "-classpath", strings.Join(classpath, string(os.PathListSeparator)), "-d", classes}
	if err := r.run("compile the Java host", sdk.javac, append(javaArgs, sources...)...); err != nil {
		return "", compileErr(err)
	}
	classFiles := []string{filepath.Join(classes, "<class files>")}
	if !r.dryRun {
		if classFiles, err = listFiles(classes, ".class"); err != nil {
			return "", err
		}
		if class := a.AndroidHealthRationaleClass(); class != "" {
			path := filepath.Join(classes, filepath.FromSlash(strings.ReplaceAll(class, ".", "/")+".class"))
			if !slices.Contains(classFiles, path) {
				return "", fmt.Errorf("--android-health-rationale must define %s", class)
			}
		}
	}
	dex := filepath.Join(work, "android", "dex")
	if err := r.do("clear old dex output", func() error {
		if err := os.RemoveAll(dex); err != nil {
			return err
		}
		return os.MkdirAll(dex, 0o700)
	}); err != nil {
		return "", err
	}
	d8Args := append([]string{"--release", "--min-api", strconv.Itoa(a.MinSDK), "--lib", sdk.androidJar, "--output", dex}, classFiles...)
	d8Args = append(append(d8Args, classesJar), libraryJars...)
	if runtime.GOOS == "windows" && !r.dryRun {
		// D8 accepts one argument per line, including paths with spaces.
		argsFile := filepath.Join(androidWork, "d8.args")
		if err := writeOwnerOnly(argsFile, []byte(strings.Join(d8Args, "\n")+"\n")); err != nil {
			return "", err
		}
		d8Args = []string{"@" + argsFile}
	}
	if err := r.runFiltered("convert the Java classes to dex", d8KotlinMetadataNote, "d8 lines about Kotlin metadata newer than it reads, left out; those classes dex unchanged", sdk.tool("d8"), d8Args...); err != nil {
		return "", err
	}
	base := filepath.Join(work, "android", "base.apk")
	if o.release() {
		return releaseAndroid(r, sdk, a, o, out, androidReleaseInputs{work: work, manifest: manifest,
			dexFile: filepath.Join(dex, "classes.dex"), jniDir: filepath.Join(unpacked, "jni"), resourceArgs: resourceArgs}, cert)
	}
	if err := r.run("link the manifest into a base APK", sdk.tool("aapt2"), aapt2LinkArgs(sdk, a, manifest, base, resourceArgs, false)...); err != nil {
		return "", err
	}
	unsigned := filepath.Join(work, "android", "unsigned.apk")
	if err := r.do("add classes.dex and the native libraries", func() error {
		return addToAPK(base, unsigned, filepath.Join(dex, "classes.dex"), filepath.Join(unpacked, "jni"))
	}); err != nil {
		return "", err
	}
	aligned := filepath.Join(work, "android", "aligned.apk")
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

// Return the package manager's failure codes so dev can distinguish a
// rejected update from a lost connection with an unknown install outcome.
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

func screenshotAndroid(r *runner, sdk androidSDK, serial, path string, wait time.Duration) error {
	r.sleep(wait, "for the first page")
	data, err := r.outputBytes("take a screenshot", nil, sdk.adb, "-s", serial, "exec-out", "screencap", "-p")
	if err != nil {
		return err
	}
	return r.do("write "+path, func() error {
		src := bytes.NewReader(data)
		if _, err := png.Decode(src); err != nil {
			return fmt.Errorf("invalid PNG screenshot from %s: %w", serial, err)
		}
		if src.Len() != 0 {
			return fmt.Errorf("invalid PNG screenshot from %s: trailing data", serial)
		}
		f, err := os.CreateTemp(filepath.Dir(path), ".screenshot-*.tmp")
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
		return os.Rename(f.Name(), path)
	})
}

func androidLogArgs(serial string, options ...string) []string {
	args := append([]string{"-s", serial, "logcat"}, options...)
	return append(args, "-s", "gofastr-native", "GoLog", "chromium")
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

// Bound discovery separately from device probes and installation.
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

// androidDevice returns the serial of a running device or emulator,
// booting an AVD when none is attached. With phone set (--platform
// android-device) it returns only a physical device and never boots one.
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
			return firstNonEmpty(want, "<phone-serial>"), nil
		}
		devices := parseADBDeviceStates(listing)
		markVirtualDevices(devices, want, sdk.adb, r.adbProbe)
		return pickAndroidPhone(devices, want)
	}
	if !r.dryRun && want != "" {
		for _, d := range parseADBDeviceStates(listing) {
			if d.serial != want {
				continue
			}
			if !d.ready() {
				return "", fmt.Errorf("device %s is %s: %s", want, d.state, androidStateFix(d))
			}
			return want, nil
		}
	}
	serials := parseADBDevices(listing)
	if want == "" && len(serials) == 0 && !r.dryRun {
		// A phone adb cannot use is skipped for an emulator: say why.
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
		// Detached: the emulator outlives this command, like Simulator.app.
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
			// adb answers an error while the device is still coming up;
			// that is "not yet", not a verdict.
			done, err := waiter.quietOutput(sdk.adb, "-s", serial, "shell", "getprop", "sys.boot_completed")
			if err == nil && strings.TrimSpace(done) == "1" {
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
	for _, attached := range parseADBDevices(listing) {
		if attached == serial {
			return serial, nil
		}
	}
	return "", errors.New("the emulator booted but adb lists no device")
}

// Prefer a phone over a TV AVD. TV images are often 32-bit and cannot install
// the ARM64/x86-64 APK; preserve explicit --device choices.
func preferredAndroidAVD(names []string) string {
	best := ""
	score := -100
	for _, name := range names {
		candidate := 0
		lower := strings.ToLower(name)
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

// quietOutput runs a polling command without a step header.
func (r *runner) quietOutput(name string, args ...string) (string, error) {
	cmd := r.command(name, args...)
	b, err := cmd.Output()
	return string(b), err
}

// consoleAVDName reads the AVD name from `adb emu avd name`. The emulator
// console ends lines with CRLF and follows the name with an OK line.
func consoleAVDName(out string) string {
	first, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(first)
}

// parseADBDevices reads `adb devices`: the serials in state "device".
func parseADBDevices(out string) []string {
	var serials []string
	for _, d := range parseADBDeviceStates(out) {
		if d.ready() {
			serials = append(serials, d.serial)
		}
	}
	return serials
}

// debugKeystore prefers the SDK's ~/.android/debug.keystore, then the
// existing build key. New keys are created only in the current work dir.
func debugKeystore(r *runner, sdk androidSDK, work string, phone bool) (string, error) {
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".android", "debug.keystore")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	p := filepath.Join(work, "debug.keystore")
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	// Phone builds used to share the emulator output. Sign updates with
	// that key in place when switching to the new default directory.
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
		"-keyalg", "RSA", "-keysize", "2048", "-validity", "10000",
		"-dname", "CN=Android Debug,O=Android,C=US")
	return p, err
}

// unpackAAR extracts classes.jar and jni/<abi>/*.so from gomobile's aar.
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
	// A native library is tens of MB; the cap only refuses a runaway entry.
	if _, err := io.Copy(w, io.LimitReader(rc, 1<<30)); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// addToAPK copies base (aapt2's output) to dst and adds classes.dex and
// every lib/<abi>/*.so from jniDir.
func addToAPK(base, dst, dexFile, jniDir string) error {
	zr, err := zip.OpenReader(base)
	if err != nil {
		return err
	}
	defer zr.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	for _, f := range zr.File {
		if err := zw.Copy(f); err != nil {
			out.Close()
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
		out.Close()
		return err
	}
	for _, file := range dexFiles {
		if err := add(filepath.Base(file), file); err != nil {
			out.Close()
			return err
		}
	}
	libs, err := listFiles(jniDir, ".so")
	if err != nil {
		out.Close()
		return err
	}
	if len(libs) == 0 {
		out.Close()
		return fmt.Errorf("no native libraries under %s: gomobile bind wrote no jni/<abi>/*.so", jniDir)
	}
	for _, lib := range libs {
		rel, err := filepath.Rel(jniDir, lib)
		if err != nil {
			out.Close()
			return err
		}
		if err := add("lib/"+filepath.ToSlash(rel), lib); err != nil {
			out.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// dexOutputs is classes.dex followed by the classes2.dex, classes3.dex ...
// d8 writes beside it when the methods do not fit one dex file.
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
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, suffix) {
			files = append(files, p)
		}
		return nil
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
		n, err := strconv.Atoi(strings.TrimPrefix(e.Name(), "android-"))
		if err == nil && n > best && fileExists(filepath.Join(dir, e.Name(), "android.jar")) {
			best = n
		}
	}
	return best
}

// d8KotlinMetadataNote matches the two lines d8 prints for each class whose
// Kotlin metadata is newer than its own reader, as with kotlin-stdlib 2.1
// and build-tools 35. d8 keeps that metadata as it is and dexes the class.
func d8KotlinMetadataNote(line string) bool {
	return strings.HasPrefix(line, "Info: Unexpected error while reading ") && strings.Contains(line, "kotlin.Metadata") ||
		strings.HasPrefix(line, "Warning: An error occurred when parsing kotlin metadata.")
}

func jdkTool(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if jh := os.Getenv("JAVA_HOME"); jh != "" {
		if p := filepath.Join(jh, "bin", name); fileExists(p) {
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

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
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
