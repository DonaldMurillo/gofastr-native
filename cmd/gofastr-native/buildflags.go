package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/androidcfg"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/report"
)

// buildFlags is the one parser for the flags doctor, build, run, and dev
// share. Build, run, and dev use the same app and feature validation.
type buildFlags struct {
	fs                        *flag.FlagSet
	networkStatus             *bool
	bluetoothLE               *bool
	bluetoothUsage            *string
	androidLocalNetwork       *bool
	androidTargetAPI          *int
	androidNFC                *bool
	iosNFC                    *bool
	iosNFCUsage               *string
	androidSteps              *bool
	location                  *bool
	locationUsage             *string
	calendar                  *bool
	calendarUsage             *string
	androidGeofences          *bool
	androidBackgroundLocation *bool
	contacts                  *bool

	platform, pkg, id, name, version, out, hostTemplate, renderer                   *string
	cameraUsage, microphoneUsage, urlScheme, biometricUsage                         *string
	photoLibraryUsage, speechUsage                                                  *string
	iosLocalNetworkUsage, iosMotionUsage, iosBonjourServices                        *string
	iosPrivacyManifest                                                              *string
	iosAppIntents                                                                   *string
	iosNonExemptEncryption                                                          *bool
	appGroup, device, shot, existingApp, require, icon                              *string
	pushConfig, pushLibraries                                                       *string
	playBillingConfig, playBillingLibs                                              *string
	arcoreAAR                                                                       *string
	androidMapConfig                                                                *string
	healthRationale                                                                 *string
	androidDocumentScan                                                             *bool
	androidBackgroundAudio                                                          *bool
	pictureInPicture                                                                *bool
	androidScreenShare                                                              *bool
	androidJobNames, iosJobNames                                                    *string
	appLinkHosts                                                                    *string
	oauthRedirect                                                                   *string
	passkeysRPID                                                                    *string
	iosPasskeysRPID                                                                 *iosPasskeysRPIDFlag
	receiveShares, secureStorage, widgets, liveActivities, dry, devices, debugTrace *bool
	signInWithApple, backgroundRefresh, push                                        *bool
	notifyIcon                                                                      *bool
	wait                                                                            *time.Duration

	// phone is set by validate for --platform android-device, which then
	// builds exactly like android-emu but installs only on a physical phone.
	phone bool
}

func registerBuildFlags(fs *flag.FlagSet) *buildFlags {
	iosPasskeys := &iosPasskeysRPIDFlag{}
	fs.Var(iosPasskeys, "ios-passkeys-rp-id", "comma-separated or repeated WebAuthn relying party domain(s) (native iOS)")
	return &buildFlags{
		fs:                        fs,
		iosPasskeysRPID:           iosPasskeys,
		networkStatus:             fs.Bool("network-status", false, "enable Android network status queries"),
		bluetoothLE:               fs.Bool("bluetooth-le", false, "enable foreground Bluetooth LE discovery and GATT on native iOS and Android 12+"),
		bluetoothUsage:            fs.String("bluetooth-usage", "", "Bluetooth purpose text (NSBluetoothAlwaysUsageDescription); required with --bluetooth-le on iOS"),
		androidLocalNetwork:       fs.Bool("android-local-network", false, "enable local network permission requests on native Android"),
		androidTargetAPI:          fs.Int("android-target-api", defaultAndroidTargetAPI, "Android target SDK version"),
		androidNFC:                fs.Bool("android-nfc", false, "enable foreground NFC NDEF tag reading and writing on native Android"),
		iosNFC:                    fs.Bool("ios-nfc", false, "enable foreground CoreNFC NDEF tag reading and writing on native iOS"),
		iosNFCUsage:               fs.String("ios-nfc-usage", "", "NFCReaderUsageDescription purpose text; required with --ios-nfc on native iOS"),
		androidSteps:              fs.Bool("android-steps", false, "enable opt-in foreground step counter sensor on native Android"),
		location:                  fs.Bool("location", false, "enable foreground location services (native iOS and Android)"),
		locationUsage:             fs.String("location-usage", "", "location purpose text; required on iOS, with --android-geofences, and with --android-background-location; optional on Android"),
		androidGeofences:          fs.Bool("android-geofences", false, "enable opt-in Android geofence monitoring (requires --location and --location-usage)"),
		androidBackgroundLocation: fs.Bool("android-background-location", false, "enable opt-in Android background location updates (requires --location and --location-usage)"),
		calendar:                  fs.Bool("calendar", false, "enable iOS calendar events and Android calendar provider access"),
		calendarUsage:             fs.String("calendar-usage", "Read and manage calendar events when you use calendar features.", "calendar permission purpose text"),
		platform:                  fs.String("platform", "", "ios-sim, android-emu (or android), android-device, ios-device, macos, windows, linux; dev also accepts go"),
		pkg:                       fs.String("pkg", "", "bind package"),
		id:                        fs.String("id", "", "bundle / application id"),
		name:                      fs.String("name", "", "home-screen name"),
		version:                   fs.String("version", "", "app version"),
		out:                       fs.String("out", "", "output directory"),
		hostTemplate:              fs.String("host-template", "", "caller-owned native host template"),
		renderer:                  fs.String("renderer", "webview", "webview or native (iOS/Android); native, webview or gpu on desktop"),
		cameraUsage:               fs.String("camera-usage", defaultCameraUsage, "iOS camera purpose string; empty disables native camera"),
		photoLibraryUsage:         fs.String("photo-library-usage", "", "iOS purpose text for browsing photo albums and items"),
		iosLocalNetworkUsage:      fs.String("ios-local-network-usage", "", "iOS local network purpose text for peer-to-peer and LAN hosting"),
		iosMotionUsage:            fs.String("ios-motion-usage", "", "iOS Motion & Fitness purpose text (NSMotionUsageDescription) for barometer and step-counter sensors"),
		iosBonjourServices:        fs.String("ios-bonjour-services", "", "comma-separated Bonjour service types for iOS NSBonjourServices (e.g. _app._tcp,_app._udp)"),
		iosPrivacyManifest:        fs.String("ios-privacy-manifest", "", "optional iOS PrivacyInfo.xcprivacy XML plist override"),
		iosAppIntents:             fs.String("ios-app-intents", "", "run a Go command package declaring App Shortcuts (native iOS)"),
		iosNonExemptEncryption:    fs.Bool("ios-non-exempt-encryption", false, "set ITSAppUsesNonExemptEncryption=true in iOS Info.plist (default false)"),
		microphoneUsage:           fs.String("microphone-usage", "", "iOS microphone purpose string; empty disables recording"),
		speechUsage:               fs.String("speech-usage", "", "iOS native speech recognition purpose text; requires --microphone-usage"),
		urlScheme:                 fs.String("url-scheme", "", "application-specific deep-link scheme (native renderer)"),
		appLinkHosts:              fs.String("app-link-hosts", "", "comma-separated Universal Link or App Link hosts (native iOS and Android)"),
		oauthRedirect:             fs.String("android-oauth-redirect-uri", "", "exact custom-scheme OAuth callback URI (native Android)"),
		passkeysRPID:              fs.String("android-passkeys-rp-id", "", "comma-separated WebAuthn relying party domain(s) (native Android)"),
		receiveShares:             fs.Bool("receive-shares", false, "enable the private incoming-share inbox"),
		secureStorage:             fs.Bool("secure-storage", false, "enable secure storage and authentication"),
		biometricUsage:            fs.String("biometric-usage", "", "Face ID purpose text"),
		widgets:                   fs.Bool("widgets", false, "package a home-screen widget"),
		liveActivities:            fs.Bool("live-activities", false, "enable iOS Live Activities and Dynamic Island (requires --url-scheme)"),
		signInWithApple:           fs.Bool("sign-in-with-apple", false, "enable Sign in with Apple (native iOS)"),
		backgroundRefresh:         fs.Bool("background-refresh", false, "enable periodic background refresh (iOS, Android)"),
		androidJobNames:           fs.String("android-background-jobs", "", "comma-separated background job names (native Android)"),
		iosJobNames:               fs.String("ios-background-jobs", "", "comma-separated background job names (native iOS)"),
		push:                      fs.Bool("push", false, "enable iOS APNs registration"),
		appGroup:                  fs.String("app-group", "", "iOS app-group identifier"),
		pushConfig:                fs.String("push-config", "", "Firebase google-services.json enabling Android push notifications"),
		pushLibraries:             fs.String("push-libraries", "", "directory filled by gofastr-native push-libraries"),
		playBillingConfig:         fs.String("play-billing-config", "", "Play Billing public key and product catalog JSON"),
		playBillingLibs:           fs.String("play-billing-libraries", "", "directory filled by gofastr-native play-billing-libraries"),
		arcoreAAR:                 fs.String("arcore-aar", "", "local pinned ARCore AAR (enables AR on native Android)"),
		androidMapConfig:          fs.String("android-map-config", "", "HTTPS raster tile provider JSON (enables maps on native Android)"),
		healthRationale:           fs.String("android-health-rationale", "", "Java activity source that displays the app's Health Connect privacy policy"),
		androidDocumentScan:       fs.Bool("android-document-scan", false, "enable multi-page camera scans on native Android"),
		dry:                       fs.Bool("dry-run", false, "print the steps only"),
		debugTrace:                fs.Bool("debug-trace", false, "enable redacted tracing in instrumented debug native apps"),
		device:                    fs.String("device", "", "simulator / device / AVD"),
		shot:                      fs.String("screenshot", "", "screenshot path"),
		existingApp:               fs.String("app", "", "existing signed iOS device app (doctor only)"),
		icon:                      fs.String("icon", "", "app icon: a square PNG (512 to 4096px for Android, at least 512px for macOS, 1024px opaque for iOS)"),
		notifyIcon:                fs.Bool("notification-area-icon", false, "show a notification-area icon on Windows (native or gpu) or Linux (native)"),
		require:                   fs.String("require", "", "required iOS device features (doctor only)"),
		devices:                   fs.Bool("devices", false, "list attached devices (doctor only; starts the adb server)"),
		wait:                      fs.Duration("wait", 8*time.Second, "wait before the screenshot"),
		androidBackgroundAudio:    fs.Bool("android-background-audio", false, "enable background audio playback and lock-screen media controls on native Android"),
		pictureInPicture:          fs.Bool("picture-in-picture", false, "enable Picture-in-Picture video playback on native Android"),
		androidScreenShare:        fs.Bool("android-screen-share", false, "let calls of the gofastr.rtc/v1 extension share the whole screen on native Android"),
		contacts:                  fs.Bool("contacts", false, "enable opt-in READ_CONTACTS provider access for multi-field and multi-contact selection on native Android"),
	}
}

func (f *buildFlags) given(name string) bool {
	set := false
	f.fs.Visit(func(fl *flag.Flag) { set = set || fl.Name == name })
	return set
}

var doctorRejectedBuildRunDevFlags = []string{
	"ios-app-intents",
	"android-local-network", "android-target-api", "arcore-aar", "android-document-scan", "android-background-audio", "android-screen-share", "picture-in-picture", "contacts",
	"android-health-rationale", "app-link-hosts", "android-oauth-redirect-uri", "android-passkeys-rp-id",
	"ios-passkeys-rp-id", "ios-nfc", "ios-nfc-usage", "android-background-jobs", "ios-background-jobs", "android-geofences", "android-background-location", "android-steps",
}

func notificationAreaAllowed(sub, platform, renderer string) bool {
	if sub != "build" && sub != "run" {
		return false
	}
	return (platform == "windows" && (renderer == "native" || renderer == "gpu")) ||
		(platform == "linux" && renderer == "native")
}

// validate runs the checks that need no go tool or file system beyond
// --host-template. It returns 0 when the flags are usable, else the exit
// code after printing the reason. sub is doctor, build, run, or dev. It
// rewrites the android and android-device names to android-emu, recording
// android-device in f.phone.
func (f *buildFlags) validate(sub string, stderr io.Writer) int {
	fail := func(msg string) int { fmt.Fprintln(stderr, msg); return 2 }
	failf := func(format string, a ...any) int { fmt.Fprintf(stderr, format+"\n", a...); return 2 }
	f.phone = *f.platform == "android-device"
	*f.platform = report.NormalizePlatform(*f.platform)
	p, r := *f.platform, *f.renderer
	isIOS := p == "ios-sim" || p == "ios-device"
	if (*f.existingApp != "" || *f.require != "") && (sub != "doctor" || p != "ios-device") {
		return fail("--app and --require are only supported by doctor --platform ios-device")
	}
	if *f.devices && sub != "doctor" {
		return fail("--devices is only supported by doctor")
	}
	if f.given("notification-area-icon") && !notificationAreaAllowed(sub, p, r) {
		return fail("--notification-area-icon requires build or run with --platform windows (--renderer native or gpu) or --platform linux (--renderer native)")
	}
	if (sub != "build" && sub != "run") && (f.given("ios-privacy-manifest") || f.given("ios-non-exempt-encryption")) {
		return fail("--ios-privacy-manifest and --ios-non-exempt-encryption apply only to build and run")
	}
	if sub == "doctor" {
		return f.validateDoctor(fail)
	}
	if f.given("android-target-api") && p != "android-emu" {
		return fail("--android-target-api requires an Android platform")
	}
	if *f.androidTargetAPI < minSDK {
		return failf("--android-target-api must be at least %d", minSDK)
	}
	switch {
	case sub == "dev":
		if p != "ios-sim" && p != "android-emu" && p != "go" {
			return fail("dev --platform must be android-emu, android-device, ios-sim, or go")
		}
		for _, name := range []string{"screenshot", "wait", "logs"} {
			if !f.phone && f.given(name) {
				return failf("dev --%s requires --platform android-device", name)
			}
		}
		if f.given("wait") && *f.shot == "" {
			return fail("dev --wait requires --screenshot")
		}
	case desktopPlatform(p):
		if r != "native" && r != "webview" && r != "gpu" {
			return failf("--platform %s supports only --renderer native, webview or gpu", p)
		}
		if name := f.phoneOnlyFlag(); name != "" {
			return failf("--%s applies only to phone platforms, not --platform %s", name, p)
		}
	case p != "ios-sim" && p != "android-emu" && p != "ios-device":
		return fail("--platform must be ios-sim, android-emu (or android), android-device, ios-device, macos, windows, or linux")
	}
	if err := cmdflags.FirstCheckErr(
		cmdflags.CheckRule{Bad: *f.pkg == "", Msg: "--pkg is required (for this module: --pkg ./examples/notes/notesmobile)"},
		cmdflags.CheckRule{Bad: r != "webview" && r != "native" && r != "gpu", Msg: "--renderer must be webview, native or gpu"},
		cmdflags.CheckRule{Bad: r == "gpu" && !desktopPlatform(p), Msg: "--renderer gpu is for --platform macos, windows and linux"},
		cmdflags.CheckRule{Bad: r == "native" && *f.hostTemplate != "", Msg: "--renderer native cannot use --host-template"},
	); err != nil {
		return fail(err.Error())
	}
	if _, err := debugTraceBindFlags(*f.debugTrace, false, r); err != nil {
		return fail(err.Error())
	}
	if err := f.validateEntryPoints(isIOS); err != nil {
		return fail(err.Error())
	}
	if *f.oauthRedirect != "" && (p != "android-emu" || r != "native") {
		return fail("--android-oauth-redirect-uri requires the native Android renderer")
	}
	if _, err := parseAndroidOAuthRedirect(*f.oauthRedirect, *f.urlScheme); err != nil {
		return fail(err.Error())
	}
	if f.given("android-passkeys-rp-id") || *f.passkeysRPID != "" {
		if p != "android-emu" || r != "native" {
			return fail("--android-passkeys-rp-id requires the native Android renderer")
		}
		if strings.TrimSpace(*f.passkeysRPID) == "" {
			return fail("--android-passkeys-rp-id expects one or more lowercase registrable domains")
		}
		if _, err := androidcfg.ParseAndroidPasskeysRPIDs(*f.passkeysRPID); err != nil {
			return fail(err.Error())
		}
	}
	if f.given("ios-passkeys-rp-id") || len(f.iosPasskeysRPID.values) > 0 {
		if !isIOS || r != "native" {
			return fail("--ios-passkeys-rp-id requires the native iOS renderer")
		}
		if _, err := parseIOSPasskeysRPIDValues(f.iosPasskeysRPID.values); err != nil {
			return fail(err.Error())
		}
	}
	if *f.wait < 0 {
		return fail("--wait must not be negative")
	}
	for _, u := range []struct {
		name, val, empty string
		iosNativeOnly    bool
	}{
		{"camera-usage", *f.cameraUsage, "disables native camera access", false},
		{"photo-library-usage", *f.photoLibraryUsage, "omits the photo library purpose", false},
		{"microphone-usage", *f.microphoneUsage, "disables microphone access", false},
		{"speech-usage", *f.speechUsage, "disables speech recognition", false},
		{"ios-motion-usage", *f.iosMotionUsage, "disables barometer and step-counter access", true},
	} {
		if err := validateUsageFlag(u.name, u.val, u.empty, u.iosNativeOnly, isIOS, r); err != nil {
			return fail(err.Error())
		}
	}
	if strings.TrimSpace(*f.photoLibraryUsage) != "" && !isIOS {
		return fail("--photo-library-usage requires iOS")
	}
	if strings.TrimSpace(*f.speechUsage) != "" {
		if r != "native" || !isIOS {
			return fail("--speech-usage requires iOS and --renderer native")
		}
		if strings.TrimSpace(*f.microphoneUsage) == "" {
			return fail("--speech-usage requires nonempty --microphone-usage")
		}
	}
	if *f.icon != "" {
		var resolved string
		var err error
		switch {
		case p == "android-emu":
			resolved, _, err = readAndroidIcon(*f.icon)
		case p == "macos":
			resolved, err = checkIcon(*f.icon)
		case isIOS:
			resolved, err = checkIOSIcon(*f.icon)
		default:
			return fail("--icon applies only to --platform macos, ios-sim, ios-device, android-emu, or android-device")
		}
		if err != nil {
			return fail(err.Error())
		}
		*f.icon = resolved
	}
	for _, flagName := range []string{"ios-privacy-manifest", "ios-non-exempt-encryption"} {
		if f.given(flagName) && !isIOS {
			return failf("--%s applies only to --platform ios-sim or ios-device", flagName)
		}
	}
	if *f.iosPrivacyManifest != "" {
		resolved, err := checkIOSPrivacyManifest(*f.iosPrivacyManifest)
		if err != nil {
			return fail(err.Error())
		}
		*f.iosPrivacyManifest = resolved
	}
	if *f.hostTemplate != "" {
		resolved, err := filepath.Abs(*f.hostTemplate)
		if err != nil {
			return fail(err.Error())
		}
		if info, err := os.Stat(resolved); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return fail("--host-template must be a readable regular file under 1 MB")
		}
		*f.hostTemplate = resolved
	}
	return 0
}

func (f *buildFlags) validateEntryPoints(isIOS bool) error {
	native := *f.renderer == "native"
	if f.given("ios-app-intents") {
		if !isIOS || !native {
			return fmt.Errorf("--ios-app-intents requires an iOS platform and --renderer native")
		}
		if pkg := *f.iosAppIntents; !strings.HasPrefix(pkg, "./") || len(pkg) == 2 || strings.ContainsAny(pkg, "@\r\n") {
			return fmt.Errorf("--ios-app-intents expects a local Go command package such as ./cmd/shortcuts")
		}
	}
	if err := validateURLScheme(*f.urlScheme); err != nil {
		return err
	}
	if *f.urlScheme != "" && !native {
		return fmt.Errorf("--url-scheme requires --renderer native")
	}
	if *f.appLinkHosts != "" && (!native || (*f.platform != "android-emu" && !isIOS)) {
		return fmt.Errorf("--app-link-hosts requires an iOS or Android --platform and --renderer native")
	}
	_, err := androidcfg.ParseAppLinkHosts(*f.appLinkHosts)
	return err
}

func (f *buildFlags) validateDoctor(fail func(string) int) int {
	if f.given("icon") {
		return fail("--icon applies only to build and run")
	}
	if f.given("play-billing-config") || f.given("play-billing-libraries") {
		return fail("Play Billing flags apply only to build, run, and dev")
	}
	for _, name := range doctorRejectedBuildRunDevFlags {
		if f.given(name) {
			return fail("--" + name + " applies only to build, run, and dev")
		}
	}
	if *f.debugTrace {
		return fail("--debug-trace applies only to build, run, and dev")
	}
	return 0
}

// resolveApp asks the go tool for the bind package (read-only, also in a
// dry run) and builds the validated app identity. It returns the exit code
// main.go uses for each failure: 1 for go list, 2 for bad identity flags.
func (f *buildFlags) resolveApp(r *runner, stderr io.Writer) (app, int) {
	fail := func(code int, err error) (app, int) { fmt.Fprintln(stderr, err); return app{}, code }
	pkgPath, pkgName, err := resolvePkg(r, *f.pkg)
	if err != nil {
		return fail(1, err)
	}
	a, err := newApp(pkgPath, pkgName, *f.id, *f.name, *f.version)
	if err != nil {
		return fail(2, err)
	}
	if a.Calendar = *f.calendar; a.Calendar {
		a.CalendarUsage = strings.TrimSpace(*f.calendarUsage)
	}
	a.Contacts, a.HostTemplate, a.Icon = *f.contacts, *f.hostTemplate, *f.icon
	a.IOSPrivacyManifest, a.IOSNonExemptEncryption, a.NotificationAreaIcon = *f.iosPrivacyManifest, *f.iosNonExemptEncryption, *f.notifyIcon
	a.AndroidLocalNetwork = *f.androidLocalNetwork
	a.TargetSDK = *f.androidTargetAPI
	a.Renderer, a.DebugTrace = *f.renderer, *f.debugTrace
	a.CameraUsage, a.PhotoLibraryUsage = strings.TrimSpace(*f.cameraUsage), strings.TrimSpace(*f.photoLibraryUsage)
	a.IOSLocalNetworkUsage, a.IOSMotionUsage = strings.TrimSpace(*f.iosLocalNetworkUsage), strings.TrimSpace(*f.iosMotionUsage)
	a.MicrophoneUsage, a.SpeechUsage = strings.TrimSpace(*f.microphoneUsage), strings.TrimSpace(*f.speechUsage)
	if a.IOSBonjourServices, err = parseIOSBonjourServices(*f.iosBonjourServices); err != nil {
		return fail(2, err)
	}
	a.URLScheme = *f.urlScheme
	a.IOSAppIntents = *f.iosAppIntents
	a.AppLinkHosts, _ = androidcfg.ParseAppLinkHosts(*f.appLinkHosts)
	a.OAuthRedirect, _ = parseAndroidOAuthRedirect(*f.oauthRedirect, a.URLScheme)
	a.AndroidPasskeysRPIDs, _ = androidcfg.ParseAndroidPasskeysRPIDs(*f.passkeysRPID)
	a.IOSPasskeysRPIDs, _ = parseIOSPasskeysRPIDValues(f.iosPasskeysRPID.values)
	a.ReceiveShares, a.SecureStorage, a.Widgets, a.LiveActivities = *f.receiveShares, *f.secureStorage, *f.widgets, *f.liveActivities
	a.NetworkStatus, a.SignInWithApple, a.BackgroundRefresh, a.Push = *f.networkStatus, *f.signInWithApple, *f.backgroundRefresh, *f.push
	if a.AndroidBackgroundJobs, err = androidcfg.ParseAndroidBackgroundJobs(*f.androidJobNames); err != nil {
		return fail(2, err)
	}
	if a.IOSBackgroundJobs, err = parseIOSBackgroundJobs(a.ID, *f.iosJobNames); err != nil {
		return fail(2, err)
	}
	a.BiometricUsage, a.AppGroup = strings.TrimSpace(*f.biometricUsage), *f.appGroup
	for _, value := range []struct{ flag, dst *string }{
		{f.pushConfig, &a.PushConfig}, {f.pushLibraries, &a.PushLibraries}, {f.arcoreAAR, &a.ARCoreAAR},
		{f.androidMapConfig, &a.AndroidMapConfig}, {f.healthRationale, &a.HealthRationale},
		{f.playBillingConfig, &a.PlayBillingConfig}, {f.playBillingLibs, &a.PlayBillingLibs},
	} {
		if *value.flag != "" {
			if *value.dst, err = filepath.Abs(*value.flag); err != nil {
				return fail(2, err)
			}
		}
	}
	a.Location, a.LocationUsage = *f.location, strings.TrimSpace(*f.locationUsage)
	a.AndroidDocumentScan, a.AndroidGeofences, a.AndroidBackgroundLocation = *f.androidDocumentScan, *f.androidGeofences, *f.androidBackgroundLocation
	a.AndroidBackgroundAudio, a.PictureInPicture = *f.androidBackgroundAudio, *f.pictureInPicture
	a.AndroidScreenShare = *f.androidScreenShare
	a.BluetoothLE, a.BluetoothUsage, a.AndroidNFC, a.AndroidSteps = *f.bluetoothLE, strings.TrimSpace(*f.bluetoothUsage), *f.androidNFC, *f.androidSteps
	a.IOSNFC, a.IOSNFCUsage = *f.iosNFC, strings.TrimSpace(*f.iosNFCUsage)
	if err := validateDeviceFeatures(a, *f.platform); err != nil {
		return fail(2, err)
	}
	return a, 0
}

// targetPlatform keeps phone output and history distinct from the shared
// Android build implementation. The android alias still uses android-emu.
func (f *buildFlags) targetPlatform() string {
	if f.phone {
		return "android-device"
	}
	return *f.platform
}

// outputDir is --out made absolute, defaulting to dist/mobile/<platform>.
// dev uses it; build and run take the directory from releaseFlags.resolve.
func (f *buildFlags) outputDir() (string, error) {
	dir := *f.out
	if dir == "" {
		dir = filepath.Join("dist", "mobile", f.targetPlatform())
	}
	return filepath.Abs(dir)
}
