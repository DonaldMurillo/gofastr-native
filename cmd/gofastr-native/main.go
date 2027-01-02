// Command gofastr-native builds a GoFastr app into a phone app and runs it
// on the iOS simulator or an Android emulator, from the command line: no
// Xcode project, no Gradle, no IDE. PROTOTYPE.
//
//	gofastr-native doctor [--platform ios-sim|android-emu|android-device|ios-device] [--devices]
//	gofastr-native init --out ../myapp
//	gofastr-native dev --platform android-emu|android-device|ios-sim|go|preview --pkg <bind package>
//	gofastr-native preview --pkg <bind package> [--port 0] [--frame iphone|pixel|responsive]
//	gofastr-native build  --platform ios-sim|android-emu|android-device|ios-device|macos|windows|linux --pkg ./examples/notes/notesmobile [--profile release ...]
//	gofastr-native run    --platform ios-sim|android-emu|android-device|ios-device|macos|windows|linux --pkg ./examples/notes/notesmobile [--screenshot shot.png]
//	gofastr-native share  --platform android-device --out dist/mobile/android-device
//
// Run it from the Go module that holds the bind package (the module must
// require golang.org/x/mobile; this one pins it with a tool directive).
// --dry-run prints every step without running any.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/inspectcmd"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/sharecmd"
)

const usage = `gofastr-native builds a GoFastr app into a phone app and runs it.

Usage:
  gofastr-native doctor [--platform ios-sim|android-emu|android-device|ios-device] [--devices]
  gofastr-native init   --out <new-directory> [--module <path>] [--package <name>]
                       [--id <id>] [--name <name>] [--native <checkout|version>] [--dry-run]
  gofastr-native dev    --platform android-emu|android-device|ios-sim|go --pkg <bind package> [app flags]
                       [--test] [--no-checkpoint] [--poll 500ms] [--settle 400ms] [--dry-run]
                       [--device <serial>] [--logs] [--screenshot <png> [--wait 8s]] (see dev --help)
  gofastr-native preview --pkg <bind package> [--port 0] [--frame iphone|pixel|responsive]
                       [--appearance system|light|dark] [--safe-top <px>] [--safe-bottom <px>]
                       (browser preview on 127.0.0.1 that reloads after each change;
                       also dev --platform preview; see preview --help)
  gofastr-native extension check --pkg <Go package> [--android] [--swift] [--dry-run]
  gofastr-native extension init --name <namespace/v1> --out <new-directory> [--kind file|component|service]
                                [--package <go-package>] [--android-lang java|kotlin] [--dry-run]
  gofastr-native kotlin-toolchain [--dir <cache>] [--check]
                       (fetch the pinned Kotlin compiler for .kt extension sources)
  gofastr-native plugin init --name <name> --out <new-directory> [--package <go-package>] [--dry-run]
  gofastr-native inspect --pkg <bind package> [--profile <name>]
                        [--route /path] [--depth 4] [--max-screens 200] [--json] [--dry-run]
  gofastr-native build  --platform ios-sim|android-emu|android-device|ios-device|macos|windows|linux --pkg <bind package> [flags]
  gofastr-native run    --platform ios-sim|android-emu|android-device|ios-device|macos|windows|linux --pkg <bind package> [flags]
  gofastr-native push-libraries --out <dir> --accept-licenses
  gofastr-native play-billing-libraries --out <dir> --accept-licenses
  gofastr-native share  --platform android|android-device|ios-device --out <dir> [--one-time]
  gofastr-native share  --file <app.apk|app.ipa> [--host <ip>] [--port 8787] [--for 30m]
                       (serve a built app to phones on the local network;
                       share --help for iOS HTTPS options)

Flags (build, run):
  --platform    ios-sim (iOS simulator, needs a Mac with Xcode installed)
                android-emu, or android (Android emulator or attached device,
                needs the Android SDK, NDK and a JDK)
                android-device (the same APK; run and dev install only on an
                attached phone and never boot an emulator)
                ios-device (signed iPhone build and IPA, needs a Mac, your
                signing identity and provisioning profiles)
                macos, windows, linux (desktop apps with --renderer native
                or --renderer webview, in WKWebView, WebView2 or
                WebKitGTK, or --renderer gpu, the GPU window; in progress,
                see docs/design/desktop-renderers.md)
  --pkg         the bind package: webview uses Start, Stop, Handle, Open,
                Bridge; native uses Start, Stop, Root, Render, Dispatch
                (see examples/notes/notesnative)
  --id          bundle / application id (default dev.gofastr.<package>)
  --name        name on the home screen (default: the package name)
  --version     app version (default 0.1.0)
  --out         output directory (default dist/mobile/<platform>, or
                dist/desktop/<platform> for a desktop platform)
  --host-template  caller-owned Swift/Java host template (default: WebView host)
  --renderer    webview (default) or native (Go screen definitions; iOS,
                Android and the desktops)
  --camera-usage  camera purpose text (default: user-initiated photo capture;
                empty disables native camera access)
  --photo-library-usage  optional iOS purpose text for browsing albums and items
  --microphone-usage  optional microphone purpose text; empty disables recording
                and Android speech recognition
  --speech-usage      optional native iOS dictation purpose text; requires --microphone-usage
  --ios-motion-usage  optional native iOS Motion & Fitness purpose text (NSMotionUsageDescription) for barometer and step-counter sensors
  --url-scheme  optional application-specific deep-link scheme (native renderer)
  --ios-app-intents ./cmd/shortcuts  run a Go command declaring Siri and Shortcuts
                actions for the native iOS host (skipped in dry runs)
  --app-link-hosts  comma-separated Universal Link or App Link hosts (native iOS and Android)
  --android-oauth-redirect-uri  exact custom-scheme OAuth callback URI (native Android)
  --android-passkeys-rp-id  comma-separated WebAuthn relying party domain(s) (native Android)
  --ios-passkeys-rp-id  comma-separated or repeated WebAuthn relying party domain(s) (native iOS)
  --receive-shares  accept shared text and files into the app's private inbox
  --calendar        enable iOS calendar events and Android calendar provider access
  --contacts        enable opt-in READ_CONTACTS provider access for multi-field and multi-contact selection (native Android)
  --secure-storage  enable Keychain/Keystore storage and authentication
  --network-status  enable Android one-shot network status
  --bluetooth-le    enable foreground Bluetooth LE discovery and GATT on native iOS and Android 12+
  --bluetooth-usage Bluetooth purpose text (NSBluetoothAlwaysUsageDescription); required with --bluetooth-le on iOS
  --android-local-network  enable foreground local network permission requests on native Android
  --android-target-api  Android target SDK (default 35, minimum 24)
  --android-nfc     enable foreground NFC NDEF tag reading and writing on native Android
  --ios-nfc         enable foreground CoreNFC NDEF tag reading and writing on native iOS (requires --ios-nfc-usage)
  --ios-nfc-usage   NFCReaderUsageDescription purpose text; required with --ios-nfc on native iOS
  --biometric-usage  Face ID purpose text; required for secure storage on iOS
  --location         Enable foreground location services (native iOS and Android)
  --location-usage   When-in-use purpose text; required with --location on iOS, --android-geofences, and --android-background-location
  --android-background-location  enable opt-in Android background location updates (requires --location and --location-usage)
  --android-map-config  HTTPS raster tile provider JSON for the native Android map adapter
  --android-health-rationale  Java activity source for the app's Health Connect privacy policy
  --android-document-scan  enable multi-page camera scans on native Android
  --android-background-audio  enable background audio playback and lock-screen media controls on native Android
  --android-screen-share  let gofastr.rtc/v1 calls share the whole screen on native Android
  --picture-in-picture  enable Picture-in-Picture video playback on native Android
  --widgets     package a home-screen widget; requires --url-scheme
  --live-activities  enable iOS Live Activities and Dynamic Island; requires --url-scheme
  --background-refresh  let Go schedule periodic work while the app is closed
                (iOS BGTaskScheduler, Android JobScheduler);
                the --pkg package must export BackgroundRefresh(int64) error
                and CancelBackgroundRefresh()
  --android-background-jobs  comma-separated job names for native Android
                the --pkg package must export PrepareBackgroundJob(string, int64) (*jobs.Run, error)
  --ios-background-jobs  comma-separated job names for native iOS (BGTaskScheduler)
                the --pkg package must export PrepareBackgroundJob(string, int64) (*jobs.Run, error)
  --push        enable APNs registration (iOS native only)
  --app-group   iOS app-group identifier for share and widget extensions
  --push-config  Firebase google-services.json; enables Android FCM push
                (native renderer; with --push-libraries)
  --push-libraries  directory filled by gofastr-native push-libraries
  --play-billing-config     Play Billing public key and product catalog JSON
                            (Android native; with --play-billing-libraries)
  --play-billing-libraries  directory filled by gofastr-native play-billing-libraries
  --icon        app icon PNG: square 512-4096px (android-emu, android-device), >=512px (macos), or >=1024px opaque (ios-sim, ios-device, required for App Store)
  --ios-privacy-manifest  optional PrivacyInfo.xcprivacy XML plist override (ios-sim, ios-device)
  --ios-non-exempt-encryption  set ITSAppUsesNonExemptEncryption=true in iOS Info.plist (default false)
  --dry-run     print every step without running it
  --debug-trace enable redacted Go runtime traces in instrumented native apps
                (debug builds only; see docs/debugging.md)
  --profile     debug (default) or release; see docs/release.md
  --build-number  Android versionCode / iOS CFBundleVersion, 1-2100000000
                (default 1; required with --profile release)
  --abi         Android ABIs: arm64-v8a,x86_64 (default both)
  --package     Android artifacts: apk (default), aab, or apk,aab (release)
  --bundletool  your bundletool.jar for --package aab (or $GOFASTR_BUNDLETOOL)

Flags (Android release signing; passwords stay in environment variables):
  --keystore    your release (upload) keystore; never the debug keystore
  --key-alias   the key's alias in that keystore
  --keystore-pass-env  name of the variable holding the keystore password
  --key-pass-env       name of the variable holding the key password
                (default: --keystore-pass-env)

Flags (ios-device signing):
  --team-id     your 10-character Apple team ID
  --sign-identity  codesigning identity: SHA-1 (recommended) or exact name
  --keychain    keychain holding the identity (optional; never unlocked)
  --provisioning-profile  app profile: development (debug), or ad hoc / App Store (release)
  --share-provisioning-profile   profile for <id>.Share (with --receive-shares)
  --widget-provisioning-profile  profile for <id>.Widget (with --widgets)

Flags (run, also dev with android-device):
  --device      ios-sim: simulator name or UDID
                android-emu: adb serial (emulator or attached device) or AVD name
                android-device: adb serial of a phone
                ios-device: exact CoreDevice identifier or UDID (required)
  --screenshot  write a screenshot here once the app is up
  --wait        how long to wait before the screenshot (default 8s)

Flags (doctor):
  --devices     list attached Android devices and boot state (starts the adb server;
                always on for --platform android-device)

Flags (doctor --platform ios-device only):
  --app         existing signed physical-device .app bundle (never modified)
  --pkg         consuming Go package; check compiled extension manifests/assets
  --device      optional exact CoreDevice identifier or UDID (otherwise iPhone)
  --require     comma-separated camera,microphone,notifications,extensions gates
  --url-scheme  expected application-specific reminder/deep-link scheme
  --dry-run     no commands, temporary reports, or writes; readiness NOT RUN
`

func main() {
	os.Exit(runWithSignals(os.Args[1:], os.Stdout, os.Stderr))
}

// runWithSignals runs a command the way main does: Ctrl-C, SIGTERM
// (timeout, kill, service managers) and SIGHUP (the terminal closed)
// cancel its context.
func runWithSignals(args []string, stdout, stderr io.Writer) int {
	sigs := stopSignals()
	if len(sigs) == 0 {
		// NotifyContext with no signals would relay every signal, even a
		// terminal resize. SIGTERM keeps the list non-empty today: Go
		// remembers an ignored disposition from startup only for SIGHUP
		// and SIGINT.
		return run(context.Background(), args, stdout, stderr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), sigs...)
	defer stop()
	return run(ctx, args, stdout, stderr)
}

// stopSignals leaves out signals the process was started ignoring:
// notifying on SIGHUP would undo nohup, and on SIGINT a background job's
// immunity to Ctrl-C.
func stopSignals() []os.Signal {
	var sigs []os.Signal
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(sig) {
			sigs = append(sigs, sig)
		}
	}
	return sigs
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || cmdflags.IsHelpArg(args) {
		fmt.Fprint(stdout, usage)
		return 0
	}
	sub, rest := args[0], args[1:]
	if sub == "dev" {
		if previewArgs, ok := devPreviewArgs(rest); ok {
			return previewCommand(ctx, previewArgs, stdout, stderr)
		}
		return devCommand(ctx, rest, stdout, stderr)
	}
	if fn, ok := map[string]func(context.Context, []string, io.Writer, io.Writer) int{
		"extension": extensionCommand, "plugin": pluginCommand, "init": initCommand,
		"push-libraries": pushLibrariesCommand, "kotlin-toolchain": kotlinToolchainCommand,
		"play-billing-libraries": playBillingLibrariesCommand,
		"preview":                previewCommand, "inspect": inspectcmd.Run, "share": sharecmd.Run,
	}[sub]; ok {
		return fn(ctx, rest, stdout, stderr)
	}
	fs := cmdflags.NewCmdFlagSet(sub, usage, stderr)
	f, rel := registerBuildFlags(fs), addReleaseFlags(fs)
	if err := fs.Parse(rest); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	r := &runner{ctx: ctx, out: stdout, dryRun: *f.dry}
	switch sub {
	case "doctor", "build", "run":
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", sub, usage)
		return 2
	}
	if name := rel.anyGiven(); name != "" && sub == "doctor" {
		fmt.Fprintf(stderr, "--%s applies only to build and run\n", name)
		return 2
	}
	if code := f.validate(sub, stderr); code != 0 {
		return code
	}
	if name := rel.anyGiven(); name != "" && desktopPlatform(*f.platform) {
		fmt.Fprintf(stderr, "--%s: release builds for --platform %s are not supported yet\n", name, *f.platform)
		return 2
	}
	if sub == "doctor" {
		if *f.platform == "ios-device" {
			return doctorIOSDevice(r, deviceDoctorOptions{app: *f.existingApp, pkg: *f.pkg, device: *f.device, scheme: *f.urlScheme, require: *f.require}, stderr)
		}
		if *f.platform != "" && *f.platform != "ios-sim" && *f.platform != "android-emu" {
			fmt.Fprintln(stderr, "doctor --platform must be ios-sim, android-emu, android-device, or ios-device")
			return 2
		}
		return doctorWithOptions(r, doctorOptions{platform: *f.platform, devices: *f.devices, phone: f.phone})
	}
	a, code := f.resolveApp(r, stderr)
	if code != 0 {
		return code
	}
	release, dir, err := rel.resolve(releaseContext{sub: sub, platform: f.targetPlatform(), out: *f.out, device: *f.device, screenshot: *f.shot, dryRun: r.dryRun}, &a)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if _, err := debugTraceBindFlags(a.DebugTrace, release.release(), a.Renderer); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if a.DebugTrace {
		fmt.Fprintln(stdout, "Debug trace enabled for instrumented native bind packages.")
	}
	if *f.shot != "" {
		if *f.shot, err = filepath.Abs(*f.shot); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if !r.dryRun {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	fmt.Fprintf(stdout, "gofastr-native %s: %s (%s) from %s\n", sub, a.Name, a.ID, a.PkgPath)
	opts := runOpts{device: *f.device, screenshot: *f.shot, wait: *f.wait, phone: f.phone}

	var artifact string
	switch *f.platform {
	case "ios-sim":
		if artifact, err = buildIOS(r, a, dir); err == nil && sub == "run" {
			err = runIOS(r, a.forIOS(), artifact, opts)
		}
	case "ios-device":
		if artifact, err = buildIOSDevice(r, a, dir, release); err == nil && sub == "run" {
			err = runIOSDevice(r, a, artifact, opts)
		}
	case "android-emu":
		if artifact, err = buildAndroidProfile(r, a, dir, release); err == nil && sub == "run" {
			err = runAndroidProfile(r, a, artifact, opts, release)
		}
	case "macos", "windows", "linux":
		if artifact, err = buildDesktop(r, a, *f.platform, dir); err == nil && sub == "run" {
			err = runDesktop(r, a, *f.platform, artifact, opts)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "\ngofastr-native: %v\n", err)
		if errors.Is(err, context.Canceled) {
			return 130
		}
		return 1
	}
	if r.dryRun {
		fmt.Fprintln(stdout, "\n(dry run: nothing was executed)")
	} else {
		recordBuild(sub, f.targetPlatform(), a, artifact, *f.device, stderr)
		fmt.Fprintf(stdout, "\nBuilt %s\n", artifact)
	}
	return 0
}
