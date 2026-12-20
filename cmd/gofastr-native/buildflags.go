package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// buildFlags is the one parser for the flags doctor, build, run, and dev
// share. Build, run, and dev use the same app and feature validation.
type buildFlags struct {
	fs                        *flag.FlagSet
	networkStatus             *bool
	bluetoothLE               *bool
	androidNFC                *bool
	androidSteps              *bool
	location                  *bool
	locationUsage             *string
	calendar                  *bool
	calendarUsage             *string
	androidGeofences          *bool
	androidBackgroundLocation *bool
	contacts                  *bool

	platform, pkg, id, name, version, out, hostTemplate, renderer   *string
	cameraUsage, microphoneUsage, urlScheme, biometricUsage         *string
	photoLibraryUsage, speechUsage                                  *string
	iosLocalNetworkUsage, iosBonjourServices                        *string
	iosPrivacyManifest                                              *string
	iosNonExemptEncryption                                          *bool
	appGroup, device, shot, existingApp, require, icon              *string
	pushConfig, pushLibraries                                       *string
	playBillingConfig, playBillingLibs                              *string
	arcoreAAR                                                       *string
	androidMapConfig                                                *string
	healthRationale                                                 *string
	androidDocumentScan                                             *bool
	androidBackgroundAudio                                          *bool
	pictureInPicture                                                *bool
	androidJobNames                                                 *string
	appLinkHosts                                                    *string
	oauthRedirect                                                   *string
	passkeysRPID                                                    *string
	iosPasskeysRPID                                                 *iosPasskeysRPIDFlag
	receiveShares, secureStorage, widgets, dry, devices, debugTrace *bool
	signInWithApple, backgroundRefresh, push                        *bool
	notifyIcon                                                      *bool
	wait                                                            *time.Duration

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
		bluetoothLE:               fs.Bool("bluetooth-le", false, "enable foreground Bluetooth LE discovery and GATT on native Android 12+"),
		androidNFC:                fs.Bool("android-nfc", false, "enable foreground NFC NDEF tag reading and writing on native Android"),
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
		iosBonjourServices:        fs.String("ios-bonjour-services", "", "comma-separated Bonjour service types for iOS NSBonjourServices (e.g. _app._tcp,_app._udp)"),
		iosPrivacyManifest:        fs.String("ios-privacy-manifest", "", "optional iOS PrivacyInfo.xcprivacy XML plist override"),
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
		signInWithApple:           fs.Bool("sign-in-with-apple", false, "enable Sign in with Apple (native iOS)"),
		backgroundRefresh:         fs.Bool("background-refresh", false, "enable periodic background refresh (iOS, Android)"),
		androidJobNames:           fs.String("android-background-jobs", "", "comma-separated background job names (native Android)"),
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
		icon:                      fs.String("icon", "", "app icon: a square PNG (at least 512px for macOS, 1024px opaque for iOS)"),
		notifyIcon:                fs.Bool("notification-area-icon", false, "show a notification-area icon on Windows with the native or gpu renderer"),
		require:                   fs.String("require", "", "required iOS device features (doctor only)"),
		devices:                   fs.Bool("devices", false, "list attached devices (doctor only; starts the adb server)"),
		wait:                      fs.Duration("wait", 8*time.Second, "wait before the screenshot"),
		androidBackgroundAudio:    fs.Bool("android-background-audio", false, "enable background audio playback and lock-screen media controls on native Android"),
		pictureInPicture:          fs.Bool("picture-in-picture", false, "enable Picture-in-Picture video playback on native Android"),
		contacts:                  fs.Bool("contacts", false, "enable opt-in READ_CONTACTS provider access for multi-field and multi-contact selection on native Android"),
	}
}

func (f *buildFlags) given(name string) bool {
	set := false
	f.fs.Visit(func(fl *flag.Flag) { set = set || fl.Name == name })
	return set
}

// validate runs the checks that need no go tool or file system beyond
// --host-template. It returns 0 when the flags are usable, else the exit
// code after printing the reason. sub is doctor, build, run, or dev. It
// rewrites the android and android-device names to android-emu, recording
// android-device in f.phone.
func (f *buildFlags) validate(sub string, stderr io.Writer) int {
	f.phone = *f.platform == "android-device"
	*f.platform = normalizePlatform(*f.platform)
	if (*f.existingApp != "" || *f.require != "") && (sub != "doctor" || *f.platform != "ios-device") {
		fmt.Fprintln(stderr, "--app and --require are only supported by doctor --platform ios-device")
		return 2
	}
	if *f.devices && sub != "doctor" {
		fmt.Fprintln(stderr, "--devices is only supported by doctor")
		return 2
	}
	if f.given("notification-area-icon") && ((sub != "build" && sub != "run") || *f.platform != "windows" || (*f.renderer != "native" && *f.renderer != "gpu")) {
		fmt.Fprintln(stderr, "--notification-area-icon requires build or run with --platform windows and --renderer native or gpu")
		return 2
	}
	if (sub != "build" && sub != "run") && (f.given("ios-privacy-manifest") || f.given("ios-non-exempt-encryption")) {
		fmt.Fprintln(stderr, "--ios-privacy-manifest and --ios-non-exempt-encryption apply only to build and run")
		return 2
	}
	if sub == "doctor" {
		if f.given("icon") {
			fmt.Fprintln(stderr, "--icon applies only to build and run")
			return 2
		}
		if f.given("arcore-aar") {
			fmt.Fprintln(stderr, "--arcore-aar applies only to build, run, and dev")
			return 2
		}
		if f.given("android-document-scan") {
			fmt.Fprintln(stderr, "--android-document-scan applies only to build, run, and dev")
			return 2
		}
		if f.given("android-background-audio") {
			fmt.Fprintln(stderr, "--android-background-audio applies only to build, run, and dev")
			return 2
		}
		if f.given("picture-in-picture") {
			fmt.Fprintln(stderr, "--picture-in-picture applies only to build, run, and dev")
			return 2
		}
		if f.given("contacts") {
			fmt.Fprintln(stderr, "--contacts applies only to build, run, and dev")
			return 2
		}
		if f.given("android-health-rationale") {
			fmt.Fprintln(stderr, "--android-health-rationale applies only to build, run, and dev")
			return 2
		}
		if f.given("play-billing-config") || f.given("play-billing-libraries") {
			fmt.Fprintln(stderr, "Play Billing flags apply only to build, run, and dev")
			return 2
		}
		if f.given("app-link-hosts") {
			fmt.Fprintln(stderr, "--app-link-hosts applies only to build, run, and dev")
			return 2
		}
		if f.given("android-oauth-redirect-uri") {
			fmt.Fprintln(stderr, "--android-oauth-redirect-uri applies only to build, run, and dev")
			return 2
		}
		if f.given("android-passkeys-rp-id") {
			fmt.Fprintln(stderr, "--android-passkeys-rp-id applies only to build, run, and dev")
			return 2
		}
		if f.given("ios-passkeys-rp-id") {
			fmt.Fprintln(stderr, "--ios-passkeys-rp-id applies only to build, run, and dev")
			return 2
		}
		if f.given("android-background-jobs") {
			fmt.Fprintln(stderr, "--android-background-jobs applies only to build, run, and dev")
			return 2
		}
		if f.given("android-geofences") {
			fmt.Fprintln(stderr, "--android-geofences applies only to build, run, and dev")
			return 2
		}
		if f.given("android-background-location") {
			fmt.Fprintln(stderr, "--android-background-location applies only to build, run, and dev")
			return 2
		}
		if f.given("android-steps") {
			fmt.Fprintln(stderr, "--android-steps applies only to build, run, and dev")
			return 2
		}
		if *f.debugTrace {
			fmt.Fprintln(stderr, "--debug-trace applies only to build, run, and dev")
			return 2
		}
		return 0
	}
	switch {
	case sub == "dev":
		if *f.platform != "ios-sim" && *f.platform != "android-emu" && *f.platform != "go" {
			fmt.Fprintln(stderr, "dev --platform must be android-emu, android-device, ios-sim, or go")
			return 2
		}
		for _, name := range []string{"screenshot", "wait", "logs"} {
			if !f.phone && f.given(name) {
				fmt.Fprintf(stderr, "dev --%s requires --platform android-device\n", name)
				return 2
			}
		}
		if f.given("wait") && *f.shot == "" {
			fmt.Fprintln(stderr, "dev --wait requires --screenshot")
			return 2
		}
	case desktopPlatform(*f.platform):
		// Every desktop has a native renderer, a web host and the GPU
		// window.
		switch *f.renderer {
		case "native", "webview", "gpu":
		default:
			fmt.Fprintf(stderr, "--platform %s supports only --renderer native, webview or gpu\n", *f.platform)
			return 2
		}
		if name := f.phoneOnlyFlag(); name != "" {
			fmt.Fprintf(stderr, "--%s applies only to phone platforms, not --platform %s\n", name, *f.platform)
			return 2
		}
	case *f.platform != "ios-sim" && *f.platform != "android-emu" && *f.platform != "ios-device":
		fmt.Fprintln(stderr, "--platform must be ios-sim, android-emu (or android), android-device, ios-device, macos, windows, or linux")
		return 2
	}
	if *f.pkg == "" {
		fmt.Fprintln(stderr, "--pkg is required (for this module: --pkg ./examples/notes/notesmobile)")
		return 2
	}
	if *f.renderer != "webview" && *f.renderer != "native" && *f.renderer != "gpu" {
		fmt.Fprintln(stderr, "--renderer must be webview, native or gpu")
		return 2
	}
	if *f.renderer == "gpu" && !desktopPlatform(*f.platform) {
		fmt.Fprintln(stderr, "--renderer gpu is for --platform macos, windows and linux")
		return 2
	}
	if *f.renderer == "native" && *f.hostTemplate != "" {
		fmt.Fprintln(stderr, "--renderer native cannot use --host-template")
		return 2
	}
	if _, err := debugTraceBindFlags(*f.debugTrace, false, *f.renderer); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if err := validateURLScheme(*f.urlScheme); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if *f.urlScheme != "" && *f.renderer != "native" {
		fmt.Fprintln(stderr, "--url-scheme requires --renderer native")
		return 2
	}
	if *f.appLinkHosts != "" && (*f.renderer != "native" || (*f.platform != "android-emu" && *f.platform != "ios-sim" && *f.platform != "ios-device")) {
		fmt.Fprintln(stderr, "--app-link-hosts requires an iOS or Android --platform and --renderer native")
		return 2
	}
	if _, err := parseAppLinkHosts(*f.appLinkHosts); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if *f.oauthRedirect != "" && (*f.platform != "android-emu" || *f.renderer != "native") {
		fmt.Fprintln(stderr, "--android-oauth-redirect-uri requires the native Android renderer")
		return 2
	}
	if _, err := parseAndroidOAuthRedirect(*f.oauthRedirect, *f.urlScheme); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if f.given("android-passkeys-rp-id") || *f.passkeysRPID != "" {
		if *f.platform != "android-emu" || *f.renderer != "native" {
			fmt.Fprintln(stderr, "--android-passkeys-rp-id requires the native Android renderer")
			return 2
		}
		if strings.TrimSpace(*f.passkeysRPID) == "" {
			fmt.Fprintln(stderr, "--android-passkeys-rp-id expects one or more lowercase registrable domains")
			return 2
		}
		if _, err := parseAndroidPasskeysRPIDs(*f.passkeysRPID); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}
	if f.given("ios-passkeys-rp-id") || len(f.iosPasskeysRPID.values) > 0 {
		if (*f.platform != "ios-sim" && *f.platform != "ios-device") || *f.renderer != "native" {
			fmt.Fprintln(stderr, "--ios-passkeys-rp-id requires the native iOS renderer")
			return 2
		}
		if _, err := parseIOSPasskeysRPIDValues(f.iosPasskeysRPID.values); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}
	if *f.wait < 0 {
		fmt.Fprintln(stderr, "--wait must not be negative")
		return 2
	}
	if err := validateUsage("camera-usage", *f.cameraUsage, "disables native camera access"); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if err := validateUsage("photo-library-usage", *f.photoLibraryUsage, "omits the photo library purpose"); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if strings.TrimSpace(*f.photoLibraryUsage) != "" && *f.platform != "ios-sim" && *f.platform != "ios-device" {
		fmt.Fprintln(stderr, "--photo-library-usage requires iOS")
		return 2
	}
	if err := validateUsage("microphone-usage", *f.microphoneUsage, "disables microphone access"); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if err := validateUsage("speech-usage", *f.speechUsage, "disables speech recognition"); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if strings.TrimSpace(*f.speechUsage) != "" {
		if *f.renderer != "native" || (*f.platform != "ios-sim" && *f.platform != "ios-device") {
			fmt.Fprintln(stderr, "--speech-usage requires iOS and --renderer native")
			return 2
		}
		if strings.TrimSpace(*f.microphoneUsage) == "" {
			fmt.Fprintln(stderr, "--speech-usage requires nonempty --microphone-usage")
			return 2
		}
	}
	if *f.icon != "" {
		switch *f.platform {
		case "macos":
			resolved, err := checkIcon(*f.icon)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 2
			}
			*f.icon = resolved
		case "ios-sim", "ios-device":
			resolved, err := checkIOSIcon(*f.icon)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 2
			}
			*f.icon = resolved
		default:
			fmt.Fprintln(stderr, "--icon applies only to --platform macos, ios-sim, or ios-device")
			return 2
		}
	}
	if f.given("ios-privacy-manifest") && *f.platform != "ios-sim" && *f.platform != "ios-device" {
		fmt.Fprintln(stderr, "--ios-privacy-manifest applies only to --platform ios-sim or ios-device")
		return 2
	}
	if *f.iosPrivacyManifest != "" {
		resolved, err := checkIOSPrivacyManifest(*f.iosPrivacyManifest)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		*f.iosPrivacyManifest = resolved
	}
	if f.given("ios-non-exempt-encryption") && *f.platform != "ios-sim" && *f.platform != "ios-device" {
		fmt.Fprintln(stderr, "--ios-non-exempt-encryption applies only to --platform ios-sim or ios-device")
		return 2
	}
	if *f.hostTemplate != "" {
		resolved, err := filepath.Abs(*f.hostTemplate)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			fmt.Fprintln(stderr, "--host-template must be a readable regular file under 1 MB")
			return 2
		}
		*f.hostTemplate = resolved
	}
	return 0
}

// resolveApp asks the go tool for the bind package (read-only, also in a
// dry run) and builds the validated app identity. It returns the exit code
// main.go uses for each failure: 1 for go list, 2 for bad identity flags.
func (f *buildFlags) resolveApp(r *runner, stderr io.Writer) (app, int) {
	pkgPath, pkgName, err := resolvePkg(r, *f.pkg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return app{}, 1
	}
	a, err := newApp(pkgPath, pkgName, *f.id, *f.name, *f.version)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return app{}, 2
	}
	a.Calendar = *f.calendar
	if a.Calendar {
		a.CalendarUsage = strings.TrimSpace(*f.calendarUsage)
	}
	a.Contacts = *f.contacts
	a.HostTemplate = *f.hostTemplate
	a.Icon = *f.icon
	a.IOSPrivacyManifest = *f.iosPrivacyManifest
	a.IOSNonExemptEncryption = *f.iosNonExemptEncryption
	a.NotificationAreaIcon = *f.notifyIcon
	a.Renderer = *f.renderer
	a.DebugTrace = *f.debugTrace
	a.CameraUsage = strings.TrimSpace(*f.cameraUsage)
	a.PhotoLibraryUsage = strings.TrimSpace(*f.photoLibraryUsage)
	a.IOSLocalNetworkUsage = strings.TrimSpace(*f.iosLocalNetworkUsage)
	services, err := parseIOSBonjourServices(*f.iosBonjourServices)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return app{}, 2
	}
	a.IOSBonjourServices = services
	a.MicrophoneUsage = strings.TrimSpace(*f.microphoneUsage)
	a.SpeechUsage = strings.TrimSpace(*f.speechUsage)
	a.URLScheme = *f.urlScheme
	a.AppLinkHosts, _ = parseAppLinkHosts(*f.appLinkHosts)
	a.OAuthRedirect, _ = parseAndroidOAuthRedirect(*f.oauthRedirect, a.URLScheme)
	a.AndroidPasskeysRPIDs, _ = parseAndroidPasskeysRPIDs(*f.passkeysRPID)
	a.IOSPasskeysRPIDs, _ = parseIOSPasskeysRPIDValues(f.iosPasskeysRPID.values)
	a.ReceiveShares, a.SecureStorage, a.Widgets = *f.receiveShares, *f.secureStorage, *f.widgets
	a.NetworkStatus = *f.networkStatus
	a.SignInWithApple = *f.signInWithApple
	a.BackgroundRefresh = *f.backgroundRefresh
	a.AndroidBackgroundJobs, err = parseAndroidBackgroundJobs(*f.androidJobNames)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return app{}, 2
	}
	a.Push = *f.push
	a.BiometricUsage, a.AppGroup = strings.TrimSpace(*f.biometricUsage), *f.appGroup
	for _, value := range []struct{ flag, dst *string }{
		{f.pushConfig, &a.PushConfig}, {f.pushLibraries, &a.PushLibraries}, {f.arcoreAAR, &a.ARCoreAAR},
		{f.androidMapConfig, &a.AndroidMapConfig},
		{f.healthRationale, &a.HealthRationale},
		{f.playBillingConfig, &a.PlayBillingConfig}, {f.playBillingLibs, &a.PlayBillingLibs},
	} {
		if *value.flag != "" {
			absolute, err := filepath.Abs(*value.flag)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return app{}, 2
			}
			*value.dst = absolute
		}
	}
	a.Location, a.LocationUsage = *f.location, strings.TrimSpace(*f.locationUsage)
	a.AndroidDocumentScan = *f.androidDocumentScan
	a.AndroidGeofences = *f.androidGeofences
	a.AndroidBackgroundLocation = *f.androidBackgroundLocation
	a.AndroidBackgroundAudio = *f.androidBackgroundAudio
	a.PictureInPicture = *f.pictureInPicture
	a.BluetoothLE = *f.bluetoothLE
	a.AndroidNFC = *f.androidNFC
	a.AndroidSteps = *f.androidSteps
	if err := validateDeviceFeatures(a, *f.platform); err != nil {
		fmt.Fprintln(stderr, err)
		return app{}, 2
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
