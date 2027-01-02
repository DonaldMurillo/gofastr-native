package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/redact"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/report"
)

var supportedABIs = []struct{ abi, gomobile string }{
	{"arm64-v8a", "android/arm64"},
	{"x86_64", "android/amd64"},
}

var (
	envNameRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)
	teamIDRe  = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	sha1HexRe = regexp.MustCompile(`^[0-9A-Fa-f]{40}$`)
)

type releaseFlags struct {
	profile, buildNumber, abi, packages, bundletool string
	keystore, keyAlias, storePassEnv, keyPassEnv    string
	teamID, signIdentity, keychain                  string
	appProfile, shareProfile, widgetProfile         string
	set                                             map[string]bool
	fs                                              *flag.FlagSet
}

func addReleaseFlags(fs *flag.FlagSet) *releaseFlags {
	f := &releaseFlags{fs: fs}
	for _, spec := range []struct {
		dst              *string
		name, def, usage string
	}{
		{&f.profile, "profile", report.ProfileDebug, "debug or release"},
		{&f.buildNumber, "build-number", "", "Android versionCode / iOS CFBundleVersion (required for release)"},
		{&f.abi, "abi", "", "Android ABIs: arm64-v8a,x86_64"},
		{&f.packages, "package", "", "Android artifacts: apk, aab, or apk,aab"},
		{&f.bundletool, "bundletool", "", "owner-supplied bundletool.jar (or " + report.BundletoolEnv + ")"},
		{&f.keystore, "keystore", "", "Android release keystore"},
		{&f.keyAlias, "key-alias", "", "Android release key alias"},
		{&f.storePassEnv, "keystore-pass-env", "", "environment variable holding the keystore password"},
		{&f.keyPassEnv, "key-pass-env", "", "environment variable holding the key password"},
		{&f.teamID, "team-id", "", "Apple team identifier (ios-device)"},
		{&f.signIdentity, "sign-identity", "", "codesigning identity SHA-1 or exact name (ios-device)"},
		{&f.keychain, "keychain", "", "keychain holding the identity (ios-device)"},
		{&f.appProfile, "provisioning-profile", "", "app provisioning profile (ios-device)"},
		{&f.shareProfile, "share-provisioning-profile", "", "share extension provisioning profile (ios-device)"},
		{&f.widgetProfile, "widget-provisioning-profile", "", "widget extension provisioning profile (ios-device)"},
	} {
		fs.StringVar(spec.dst, spec.name, spec.def, spec.usage)
	}
	return f
}

func (f *releaseFlags) given() map[string]bool {
	if f.set == nil {
		f.set = map[string]bool{}
		f.fs.Visit(func(fl *flag.Flag) { f.set[fl.Name] = true })
	}
	return f.set
}

var (
	androidSigningFlags = []string{"keystore", "key-alias", "keystore-pass-env", "key-pass-env", "bundletool"}
	iosSigningFlags     = []string{"team-id", "sign-identity", "keychain", "provisioning-profile", "share-provisioning-profile", "widget-provisioning-profile"}
)

func (f *releaseFlags) anyGiven() string {
	var names []string
	for name := range f.given() {
		if name == "profile" || name == "build-number" || name == "abi" || name == "package" ||
			slices.Contains(androidSigningFlags, name) || slices.Contains(iosSigningFlags, name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

type releaseContext struct {
	sub, platform, out, device, screenshot string
	dryRun                                 bool
}

type androidSigning struct{ keystore, alias, storePassEnv, keyPassEnv string }

type iosSigning struct {
	teamID, identity, keychain              string
	appProfile, shareProfile, widgetProfile string
	forRun                                  bool
}

// releaseOptions is the validated profile and signing configuration.
type releaseOptions struct {
	profile     string
	buildNumber int
	abis        []string
	apk, aab    bool
	bundletool  string
	android     androidSigning
	ios         iosSigning
	// phone preserves --platform android-device for diagnostics and reports.
	phone bool
}

func (o releaseOptions) release() bool { return o.profile == report.ProfileRelease }

func debugOptions() releaseOptions {
	o := releaseOptions{profile: report.ProfileDebug, buildNumber: 1, apk: true}
	for _, s := range supportedABIs {
		o.abis = append(o.abis, s.abi)
	}
	return o
}

func (f *releaseFlags) resolve(c releaseContext, a *app) (releaseOptions, string, error) {
	given := f.given()
	o := debugOptions()
	if f.profile != report.ProfileDebug && f.profile != report.ProfileRelease {
		return o, "", errors.New("--profile must be debug or release")
	}
	o.profile, o.phone = f.profile, c.platform == "android-device"
	android := report.NormalizePlatform(c.platform) == "android-emu"
	if c.platform == "ios-sim" && o.release() {
		return o, "", errors.New("--profile release needs a signed device build: use --platform ios-device; a simulator build is never a release artifact")
	}
	if f.buildNumber != "" {
		n, err := strconv.Atoi(f.buildNumber)
		if err != nil || n < 1 || n > report.MaxBuildNumber || strconv.Itoa(n) != f.buildNumber {
			return o, "", fmt.Errorf("--build-number must be an integer from 1 to %d", report.MaxBuildNumber)
		}
		o.buildNumber = n
	} else if o.release() {
		return o, "", errors.New("--profile release requires --build-number (Android versionCode / iOS CFBundleVersion); each upload needs a higher number than the last")
	}
	if !android {
		for _, name := range []string{"abi", "package", "bundletool", "keystore", "key-alias", "keystore-pass-env", "key-pass-env"} {
			if given[name] {
				return o, "", fmt.Errorf("--%s applies only to --platform android-emu or android-device", name)
			}
		}
	}
	if c.platform != "ios-device" {
		for _, name := range iosSigningFlags {
			if given[name] {
				return o, "", fmt.Errorf("--%s applies only to --platform ios-device", name)
			}
		}
	}
	if android {
		if err := f.resolveAndroid(c, &o, given); err != nil {
			return o, "", err
		}
	}
	if c.platform == "ios-device" {
		if err := f.resolveIOS(c, &o, *a); err != nil {
			return o, "", err
		}
	}
	dir := c.out
	if dir == "" {
		dir = filepath.Join("dist", map[bool]string{true: "desktop", false: "mobile"}[desktopPlatform(c.platform)], c.platform)
		if o.release() {
			dir += "-release"
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return o, "", err
	}
	if android && o.release() && projectfs.Inside(dir, o.android.keystore) {
		return o, "", errors.New("--keystore must not live inside --out: output directories get cleaned and shared")
	}
	if c.platform == "ios-sim" || c.platform == "ios-device" {
		if a.Icon != "" && projectfs.Inside(dir, a.Icon) {
			return o, "", errors.New("--icon must not live inside --out: output directories get cleaned and shared")
		}
		if a.IOSPrivacyManifest != "" && projectfs.Inside(dir, a.IOSPrivacyManifest) {
			return o, "", errors.New("--ios-privacy-manifest must not live inside --out: output directories get cleaned and shared")
		}
	}
	if c.platform == "ios-device" {
		for _, p := range []string{o.ios.appProfile, o.ios.shareProfile, o.ios.widgetProfile, o.ios.keychain} {
			if p != "" && projectfs.Inside(dir, p) {
				return o, "", errors.New("signing inputs must not live inside --out: output directories get cleaned and shared")
			}
		}
	}
	a.applyProfile(o, c.platform)
	return o, dir, nil
}

func (f *releaseFlags) resolveAndroid(c releaseContext, o *releaseOptions, given map[string]bool) error {
	if f.abi != "" {
		seen := map[string]bool{}
		for _, name := range strings.Split(f.abi, ",") {
			name = strings.TrimSpace(name)
			if name == "armeabi-v7a" || name == "x86" {
				return fmt.Errorf("--abi %s is not supported: 32-bit Go and the SQLite syscall overlay have not been validated; use arm64-v8a and/or x86_64", name)
			}
			if gomobileABI(name) == "" {
				return fmt.Errorf("--abi %q: want arm64-v8a, x86_64, or both separated by a comma", name)
			}
			if seen[name] {
				return fmt.Errorf("--abi lists %s twice", name)
			}
			seen[name] = true
		}
		o.abis = nil
		for _, s := range supportedABIs {
			if seen[s.abi] {
				o.abis = append(o.abis, s.abi)
			}
		}
	}
	if f.packages != "" {
		o.apk, o.aab = false, false
		for _, kind := range strings.Split(f.packages, ",") {
			switch strings.TrimSpace(kind) {
			case "apk":
				o.apk = true
			case "aab":
				o.aab = true
			default:
				return errors.New("--package must be apk, aab, or apk,aab")
			}
		}
	}
	if !o.release() {
		for _, name := range androidSigningFlags {
			if given[name] {
				return fmt.Errorf("--%s requires --profile release (debug builds always use the debug key)", name)
			}
		}
		if o.aab {
			return errors.New("--package aab requires --profile release")
		}
		return nil
	}
	if o.aab {
		o.bundletool = cmdflags.FirstNonEmpty(f.bundletool, os.Getenv(report.BundletoolEnv))
		if o.bundletool == "" {
			return fmt.Errorf("--package aab needs bundletool: pass --bundletool <bundletool.jar> or set %s (gofastr-native never downloads it)", report.BundletoolEnv)
		}
		abs, err := filepath.Abs(o.bundletool)
		if err != nil {
			return err
		}
		o.bundletool = abs
		if !c.dryRun && !projectfs.FileExists(abs) {
			return fmt.Errorf("--bundletool %s does not exist", abs)
		}
	} else if given["bundletool"] {
		return errors.New("--bundletool applies only with --package aab")
	}
	s := androidSigning{keystore: f.keystore, alias: f.keyAlias, storePassEnv: f.storePassEnv, keyPassEnv: cmdflags.FirstNonEmpty(f.keyPassEnv, f.storePassEnv)}
	switch {
	case s.keystore == "":
		return errors.New("--profile release on Android requires --keystore <owner-created keystore>")
	case s.alias == "":
		return errors.New("--profile release on Android requires --key-alias")
	case s.storePassEnv == "":
		return errors.New("--profile release on Android requires --keystore-pass-env NAME (the password stays in that environment variable)")
	}
	for _, name := range []string{s.storePassEnv, s.keyPassEnv} {
		if !envNameRe.MatchString(name) {
			return fmt.Errorf("password variable %q: want an environment variable name such as GOFASTR_ANDROID_STORE_PASSWORD, not the password", name)
		}
	}
	if s.alias == "androiddebugkey" || strings.ContainsFunc(s.alias, unicode.IsControl) || len(s.alias) > 128 || strings.HasPrefix(s.alias, "-") {
		return errors.New("--key-alias must be your release key's alias, not androiddebugkey")
	}
	abs, err := filepath.Abs(s.keystore)
	if err != nil {
		return err
	}
	s.keystore = abs
	if isDebugKeystore(abs) {
		return errors.New("--keystore is the SDK debug keystore; a release needs your own upload key")
	}
	if !c.dryRun {
		if info, err := os.Stat(abs); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("--keystore %s is not a readable file", abs)
		}
		for _, name := range []string{s.storePassEnv, s.keyPassEnv} {
			if os.Getenv(name) == "" {
				return fmt.Errorf("environment variable %s is not set or empty", name)
			}
		}
	}
	o.android = s
	return nil
}

func (f *releaseFlags) resolveIOS(c releaseContext, o *releaseOptions, a app) error {
	s := iosSigning{teamID: f.teamID, identity: f.signIdentity, keychain: f.keychain,
		appProfile: f.appProfile, shareProfile: f.shareProfile, widgetProfile: f.widgetProfile, forRun: c.sub == "run"}
	if err := cmdflags.FirstCheckErr(
		cmdflags.CheckRule{Bad: !teamIDRe.MatchString(s.teamID), Msg: "--platform ios-device requires --team-id (10 uppercase letters and digits)"},
		cmdflags.CheckRule{Bad: s.identity == "", Msg: "--platform ios-device requires --sign-identity (the certificate SHA-1 from security find-identity, or its exact name)"},
		cmdflags.CheckRule{Bad: s.appProfile == "", Msg: "--platform ios-device requires --provisioning-profile <app .mobileprovision>"},
		cmdflags.CheckRule{Bad: !sha1HexRe.MatchString(s.identity) && (strings.ContainsFunc(s.identity, unicode.IsControl) || len(s.identity) > 200 || strings.HasPrefix(s.identity, "-")), Msg: "--sign-identity must be a 40-hex SHA-1 or an exact identity name"},
		cmdflags.CheckRule{Bad: (a.ReceiveShares || a.Widgets) && a.AppGroup == "", Msg: "iOS share and widget extensions require --app-group"},
		cmdflags.CheckRule{Bad: a.SecureStorage && a.BiometricUsage == "", Msg: "iOS secure storage requires --biometric-usage for Face ID authentication"},
		cmdflags.CheckRule{Bad: a.ReceiveShares && s.shareProfile == "", Msg: "--receive-shares on ios-device requires --share-provisioning-profile for " + a.ID + ".Share"},
		cmdflags.CheckRule{Bad: !a.ReceiveShares && s.shareProfile != "", Msg: "--share-provisioning-profile requires --receive-shares"},
		cmdflags.CheckRule{Bad: a.hasIOSWidgetExtension() && s.widgetProfile == "", Msg: "--widgets or --live-activities on ios-device requires --widget-provisioning-profile for " + a.ID + ".Widget"},
		cmdflags.CheckRule{Bad: !a.hasIOSWidgetExtension() && a.IOSAppIntents == "" && s.widgetProfile != "", Msg: "--widget-provisioning-profile requires --widgets or --live-activities"},
		cmdflags.CheckRule{Bad: c.sub == "run" && c.device == "", Msg: "run --platform ios-device requires --device <exact CoreDevice identifier or UDID>; there is no default pick"},
		cmdflags.CheckRule{Bad: c.screenshot != "", Msg: "--screenshot is not supported on ios-device"},
	); err != nil {
		return err
	}
	for _, p := range []*string{&s.appProfile, &s.shareProfile, &s.widgetProfile, &s.keychain} {
		if *p != "" {
			abs, err := filepath.Abs(*p)
			if err != nil {
				return err
			}
			*p = abs
		}
	}
	if !c.dryRun {
		for _, p := range []string{s.appProfile, s.shareProfile, s.widgetProfile} {
			if p != "" && !projectfs.FileExists(p) {
				return fmt.Errorf("provisioning profile %s does not exist", p)
			}
		}
	}
	if sha1HexRe.MatchString(s.identity) {
		s.identity = strings.ToUpper(s.identity)
	}
	o.ios = s
	return nil
}

func (a *app) applyProfile(o releaseOptions, platform string) {
	a.Profile, a.Debuggable, a.ABIs = o.profile, !o.release(), slices.Clone(o.abis)
	a.VersionCode, a.Build = o.buildNumber, strconv.Itoa(o.buildNumber)
	if platform == "ios-device" {
		a.IOSPlatform, a.IOSSupportedPlatform, a.IOSDevice = "iphoneos", "iPhoneOS", true
	}
}

func gomobileABI(abi string) string {
	for _, s := range supportedABIs {
		if s.abi == abi {
			return s.gomobile
		}
	}
	return ""
}

func gomobileAndroidTarget(abis []string) string {
	targets := make([]string, len(abis))
	for i, abi := range abis {
		targets[i] = gomobileABI(abi)
	}
	return "-target=" + strings.Join(targets, ",")
}

func goLDFlags(release, android bool, extra ...string) []string {
	var parts []string
	if release {
		parts = append(parts, "-s -w")
	}
	if android {
		parts = append(parts, "-extldflags=-Wl,-z,max-page-size=16384")
	}
	for _, f := range extra {
		if f = strings.TrimSpace(f); f != "" {
			parts = append(parts, f)
		}
	}
	var flags []string
	if len(parts) > 0 {
		flags = append(flags, "-ldflags="+strings.Join(parts, " "))
	}
	if release {
		flags = append(flags, "-trimpath")
	}
	return flags
}

func isDebugKeystore(path string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	debug := filepath.Join(home, ".android", "debug.keystore")
	if strings.EqualFold(filepath.Clean(path), filepath.Clean(debug)) {
		return true
	}
	a, errA := os.Stat(path)
	b, errB := os.Stat(debug)
	return errA == nil && errB == nil && os.SameFile(a, b)
}

func redactOutput(r *runner, secrets []string) func(*error) {
	orig := r.out
	rw := redact.NewRedactWriter(orig, secrets)
	r.out = rw
	return func(errp *error) {
		r.out = orig
		if ferr := rw.Flush(); ferr != nil {
			*errp = errors.Join(*errp, ferr)
		}
		*errp = redact.RedactError(*errp, rw.Secrets)
	}
}

func newReleaseReport(a app, platform string) *report.ReleaseReport {
	rep := &report.ReleaseReport{Schema: 1, Platform: platform, Profile: a.Profile, ID: a.ID, Name: a.Name,
		Version: a.Version, BuildNumber: a.VersionCode, Renderer: a.Renderer, HostTemplate: a.HostTemplate != "", Features: []string{}}
	if report.NormalizePlatform(platform) == "android-emu" {
		rep.ABIs = a.ABIs
	}
	for _, f := range []struct {
		on   bool
		name string
	}{
		{a.CameraUsage != "", "camera"}, {a.MicrophoneUsage != "", "microphone"}, {a.URLScheme != "", "url-scheme"},
		{a.PhotoLibraryUsage != "", "photo-library"}, {a.SpeechUsage != "", "speech-recognition"},
		{len(a.AppLinkHosts) != 0, "app-links"}, {a.OAuthRedirect.URI != "", "oauth-web-login"},
		{len(a.AndroidPasskeysRPIDs) != 0 || len(a.IOSPasskeysRPIDs) != 0, "passkeys"},
		{a.AndroidLocalNetwork, "android-local-network"}, {a.NetworkStatus, "network-status"}, {a.Push, "push"}, {a.ReceiveShares, "receive-shares"},
		{a.SecureStorage, "secure-storage"}, {a.Calendar, "calendar"}, {a.Location, "location"},
		{a.AndroidGeofences, "android-geofences"}, {a.AndroidBackgroundLocation, "android-background-location"},
		{a.Widgets, "widgets"}, {a.LiveActivities, "live-activities"}, {a.AppGroup != "", "app-group"}, {a.SignInWithApple, "sign-in-with-apple"},
		{a.IOSAppIntents != "", "ios-app-intents"},
		{a.BluetoothLE, "bluetooth-le"}, {a.AndroidNFC, "android-nfc"}, {a.IOSNFC, "ios-nfc"}, {a.AndroidSteps, "android-steps"}, {a.IOSMotionUsage != "", "ios-motion-usage"},
		{a.PlayBillingConfig != "", "play-billing"},
	} {
		if f.on {
			rep.Features = append(rep.Features, f.name)
		}
	}
	for _, e := range a.Extensions {
		rep.Features = append(rep.Features, "extension:"+e.manifest.Name)
	}
	return rep
}

func removeStale(r *runner, dir string, names ...string) error {
	return r.do("remove previous release artifacts and report", func() error {
		for _, name := range append(names, report.ReportName) {
			if err := removeIfExists(filepath.Join(dir, name)); err != nil {
				return err
			}
		}
		return nil
	})
}
