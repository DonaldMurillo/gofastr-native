package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	profileDebug   = "debug"
	profileRelease = "release"
	maxBuildNumber = 2100000000
	reportName     = "release-report.json"
	bundletoolEnv  = "GOFASTR_BUNDLETOOL"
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
		{&f.profile, "profile", profileDebug, "debug or release"},
		{&f.buildNumber, "build-number", "", "Android versionCode / iOS CFBundleVersion (required for release)"},
		{&f.abi, "abi", "", "Android ABIs: arm64-v8a,x86_64"},
		{&f.packages, "package", "", "Android artifacts: apk, aab, or apk,aab"},
		{&f.bundletool, "bundletool", "", "owner-supplied bundletool.jar (or " + bundletoolEnv + ")"},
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

func (o releaseOptions) release() bool { return o.profile == profileRelease }

func debugOptions() releaseOptions {
	o := releaseOptions{profile: profileDebug, buildNumber: 1, apk: true}
	for _, s := range supportedABIs {
		o.abis = append(o.abis, s.abi)
	}
	return o
}

func normalizePlatform(p string) string {
	if p == "android" || p == "android-device" {
		return "android-emu"
	}
	return p
}

func (f *releaseFlags) resolve(c releaseContext, a *app) (releaseOptions, string, error) {
	given := f.given()
	o := debugOptions()
	if f.profile != profileDebug && f.profile != profileRelease {
		return o, "", errors.New("--profile must be debug or release")
	}
	o.profile, o.phone = f.profile, c.platform == "android-device"
	android := normalizePlatform(c.platform) == "android-emu"
	if c.platform == "ios-sim" && o.release() {
		return o, "", errors.New("--profile release needs a signed device build: use --platform ios-device; a simulator build is never a release artifact")
	}
	if f.buildNumber != "" {
		n, err := strconv.Atoi(f.buildNumber)
		if err != nil || n < 1 || n > maxBuildNumber || strconv.Itoa(n) != f.buildNumber {
			return o, "", fmt.Errorf("--build-number must be an integer from 1 to %d", maxBuildNumber)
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
	if android && o.release() && inside(dir, o.android.keystore) {
		return o, "", errors.New("--keystore must not live inside --out: output directories get cleaned and shared")
	}
	if c.platform == "ios-sim" || c.platform == "ios-device" {
		if a.Icon != "" && inside(dir, a.Icon) {
			return o, "", errors.New("--icon must not live inside --out: output directories get cleaned and shared")
		}
		if a.IOSPrivacyManifest != "" && inside(dir, a.IOSPrivacyManifest) {
			return o, "", errors.New("--ios-privacy-manifest must not live inside --out: output directories get cleaned and shared")
		}
	}
	if c.platform == "ios-device" {
		for _, p := range []string{o.ios.appProfile, o.ios.shareProfile, o.ios.widgetProfile, o.ios.keychain} {
			if p != "" && inside(dir, p) {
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
		o.bundletool = firstNonEmpty(f.bundletool, os.Getenv(bundletoolEnv))
		if o.bundletool == "" {
			return fmt.Errorf("--package aab needs bundletool: pass --bundletool <bundletool.jar> or set %s (gofastr-native never downloads it)", bundletoolEnv)
		}
		abs, err := filepath.Abs(o.bundletool)
		if err != nil {
			return err
		}
		o.bundletool = abs
		if !c.dryRun && !fileExists(abs) {
			return fmt.Errorf("--bundletool %s does not exist", abs)
		}
	} else if given["bundletool"] {
		return errors.New("--bundletool applies only with --package aab")
	}
	s := androidSigning{keystore: f.keystore, alias: f.keyAlias, storePassEnv: f.storePassEnv, keyPassEnv: firstNonEmpty(f.keyPassEnv, f.storePassEnv)}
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
	if err := firstCheckErr(
		checkRule{!teamIDRe.MatchString(s.teamID), "--platform ios-device requires --team-id (10 uppercase letters and digits)"},
		checkRule{s.identity == "", "--platform ios-device requires --sign-identity (the certificate SHA-1 from security find-identity, or its exact name)"},
		checkRule{s.appProfile == "", "--platform ios-device requires --provisioning-profile <app .mobileprovision>"},
		checkRule{!sha1HexRe.MatchString(s.identity) && (strings.ContainsFunc(s.identity, unicode.IsControl) || len(s.identity) > 200 || strings.HasPrefix(s.identity, "-")), "--sign-identity must be a 40-hex SHA-1 or an exact identity name"},
		checkRule{(a.ReceiveShares || a.Widgets) && a.AppGroup == "", "iOS share and widget extensions require --app-group"},
		checkRule{a.SecureStorage && a.BiometricUsage == "", "iOS secure storage requires --biometric-usage for Face ID authentication"},
		checkRule{a.ReceiveShares && s.shareProfile == "", "--receive-shares on ios-device requires --share-provisioning-profile for " + a.ID + ".Share"},
		checkRule{!a.ReceiveShares && s.shareProfile != "", "--share-provisioning-profile requires --receive-shares"},
		checkRule{a.Widgets && s.widgetProfile == "", "--widgets on ios-device requires --widget-provisioning-profile for " + a.ID + ".Widget"},
		checkRule{!a.Widgets && s.widgetProfile != "", "--widget-provisioning-profile requires --widgets"},
		checkRule{c.sub == "run" && c.device == "", "run --platform ios-device requires --device <exact CoreDevice identifier or UDID>; there is no default pick"},
		checkRule{c.screenshot != "", "--screenshot is not supported on ios-device"},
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
			if p != "" && !fileExists(p) {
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

// inside reports whether path is dir or below it, lexically or after
// resolving symlinks. Missing suffixes must use the same resolved ancestors
// as existing paths (notably /var -> /private/var on macOS). Resolution errors
// fail closed because this guards signing inputs from output cleanup.
func inside(dir, path string) bool {
	within := func(dir, path string) bool {
		rel, err := filepath.Rel(dir, path)
		return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return true
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return true
	}
	if within(dir, path) {
		return true
	}
	if dir, err = resolveExistingPath(dir); err != nil {
		return true
	}
	path, err = resolveExistingPath(path)
	return err != nil || within(dir, path)
}

// resolveExistingPath resolves the deepest existing ancestor and preserves any
// missing suffix. A dangling link or inaccessible ancestor is an error, rather
// than evidence that an input is safely outside the output directory.
func resolveExistingPath(path string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	} else if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
		return "", err
	} else if parent := filepath.Dir(path); parent == path {
		return "", err
	} else if resolved, err := resolveExistingPath(parent); err != nil {
		return "", err
	} else {
		return filepath.Join(resolved, filepath.Base(path)), nil
	}
}

// redactWriter replaces secret values in everything a release build
// prints. The tools never echo passwords; this is the backstop.
//
// Child processes write in arbitrary chunks, so a secret can arrive split
// across Write calls. The writer holds back only the bytes that could still
// be the start of a secret, plus up to longest-1 bytes of already decided
// context so an occurrence that began in an earlier chunk is still found.
// Every byte covered by any occurrence of any secret, overlapping ones
// included, is replaced; each covered run prints as one "[redacted]".
// Call Flush when the output ends to release the held-back tail.
// It is safe for concurrent use by a command's stdout and stderr.
type redactWriter struct {
	mu      sync.Mutex
	w       io.Writer
	secrets []string // nonempty, distinct, longest first
	maxLen  int
	buf     []byte // context (already decided) followed by undecided bytes
	decided int    // buf[:decided] is context that was already written
	inRun   bool   // the last decided byte was redacted
}

const redactedMark = "[redacted]"

func newRedactWriter(w io.Writer, secrets []string) *redactWriter {
	rw := &redactWriter{w: w, secrets: normalizeSecrets(secrets)}
	for _, s := range rw.secrets {
		rw.maxLen = max(rw.maxLen, len(s))
	}
	return rw
}

func normalizeSecrets(secrets []string) []string {
	var out []string
	for _, s := range secrets {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

func (w *redactWriter) Write(p []byte) (int, error) {
	if len(w.secrets) == 0 {
		return w.w.Write(p)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	if err := w.emit(false); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *redactWriter) Flush() error {
	if len(w.secrets) == 0 {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.emit(true)
}

func (w *redactWriter) emit(final bool) error {
	hold := len(w.buf)
	if !final {
		hold = holdFrom(w.buf, w.decided, w.secrets)
	}
	var out []byte
	out, w.inRun = redactRange(nil, w.buf, w.decided, hold, w.secrets, w.inRun)
	// Keep longest-1 bytes of decided context before the undecided tail.
	start := max(0, hold-(w.maxLen-1))
	w.buf = append(w.buf[:0], w.buf[start:]...)
	w.decided = hold - start
	if len(out) == 0 {
		return nil
	}
	_, err := w.w.Write(out)
	return err
}

// holdFrom returns the first index at or after from where buf's remainder
// is a proper prefix of some secret: those bytes could still become one.
func holdFrom(buf []byte, from int, secrets []string) int {
	for j := max(from, len(buf)-len(secrets[0])+1); j < len(buf); j++ {
		rest := buf[j:]
		for _, s := range secrets {
			if len(rest) < len(s) && strings.HasPrefix(s, string(rest)) {
				return j
			}
		}
	}
	return len(buf)
}

// redactRange appends buf[from:to] to dst with every byte that any secret
// occurrence in buf covers replaced. inRun says whether the byte before
// from was redacted, so a run split across calls prints one marker.
func redactRange(dst, buf []byte, from, to int, secrets []string, inRun bool) ([]byte, bool) {
	if from >= to {
		return dst, inRun
	}
	covered := make([]bool, to-from)
	for _, s := range secrets {
		for i := 0; i+len(s) <= len(buf); {
			k := bytes.Index(buf[i:], []byte(s))
			if k < 0 {
				break
			}
			start := i + k
			for p := max(start, from); p < min(start+len(s), to); p++ {
				covered[p-from] = true
			}
			i = start + 1
		}
	}
	for p := from; p < to; p++ {
		if covered[p-from] {
			if !inRun {
				dst = append(dst, redactedMark...)
			}
			inRun = true
			continue
		}
		dst = append(dst, buf[p])
		inRun = false
	}
	return dst, inRun
}

func redactString(s string, secrets []string) (string, bool) {
	secrets = normalizeSecrets(secrets)
	if !slices.ContainsFunc(secrets, func(secret string) bool { return strings.Contains(s, secret) }) {
		return s, false
	}
	out, _ := redactRange(nil, []byte(s), 0, len(s), secrets, false)
	return string(out), true
}

func secretValues(names ...string) []string {
	var values []string
	for _, name := range names {
		if v := os.Getenv(name); v != "" && !slices.Contains(values, v) {
			values = append(values, v)
		}
	}
	return values
}

// redactedError is an error whose text had a secret removed. It answers
// errors.Is for the original chain (so context.Canceled still maps to
// exit 130) but has no Unwrap, so errors.As cannot reach the original text.
type redactedError struct {
	msg  string
	orig error
}

func (e *redactedError) Error() string        { return e.msg }
func (e *redactedError) Is(target error) bool { return errors.Is(e.orig, target) }

func redactError(err error, secrets []string) error {
	if err == nil {
		return nil
	}
	msg, changed := redactString(err.Error(), secrets)
	if !changed {
		return err
	}
	return &redactedError{msg: msg, orig: err}
}

func redactOutput(r *runner, secrets []string) func(*error) {
	orig := r.out
	rw := newRedactWriter(orig, secrets)
	r.out = rw
	return func(errp *error) {
		r.out = orig
		if ferr := rw.Flush(); ferr != nil {
			*errp = errors.Join(*errp, ferr)
		}
		*errp = redactError(*errp, rw.secrets)
	}
}

type reportCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // PASS, FAIL, NOT RUN
	Detail string `json:"detail,omitempty"`
}

type reportArtifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

type reportAndroid struct {
	SignerCertificateSHA256 string `json:"signerCertificateSha256"`
	MinSDK                  int    `json:"minSdk"`
	TargetSDK               int    `json:"targetSdk"`
}

type reportIOSProfile struct {
	Bundle string `json:"bundle"`
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Expiry string `json:"expiry"`
}

type reportIOS struct {
	TeamID          string                    `json:"teamId"`
	CertificateSHA1 string                    `json:"certificateSha1"`
	MinimumOS       string                    `json:"minimumOs"`
	Profiles        []reportIOSProfile        `json:"profiles"`
	Entitlements    map[string]map[string]any `json:"entitlements"`
}

type releaseReport struct {
	Schema       int              `json:"schema"`
	GeneratedAt  string           `json:"generatedAt"`
	Platform     string           `json:"platform"`
	Profile      string           `json:"profile"`
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Version      string           `json:"version"`
	BuildNumber  int              `json:"buildNumber"`
	Renderer     string           `json:"renderer"`
	HostTemplate bool             `json:"callerHostTemplate,omitempty"`
	ABIs         []string         `json:"abis,omitempty"`
	Features     []string         `json:"features"`
	Artifacts    []reportArtifact `json:"artifacts"`
	Android      *reportAndroid   `json:"android,omitempty"`
	IOS          *reportIOS       `json:"ios,omitempty"`
	Checks       []reportCheck    `json:"checks"`
}

func newReleaseReport(a app, platform string) *releaseReport {
	rep := &releaseReport{Schema: 1, Platform: platform, Profile: a.Profile, ID: a.ID, Name: a.Name,
		Version: a.Version, BuildNumber: a.VersionCode, Renderer: a.Renderer, HostTemplate: a.HostTemplate != "", Features: []string{}}
	if normalizePlatform(platform) == "android-emu" {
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
		{a.NetworkStatus, "network-status"}, {a.Push, "push"}, {a.ReceiveShares, "receive-shares"},
		{a.SecureStorage, "secure-storage"}, {a.Calendar, "calendar"}, {a.Location, "location"},
		{a.AndroidGeofences, "android-geofences"}, {a.AndroidBackgroundLocation, "android-background-location"},
		{a.Widgets, "widgets"}, {a.AppGroup != "", "app-group"}, {a.SignInWithApple, "sign-in-with-apple"},
		{a.BluetoothLE, "bluetooth-le"}, {a.AndroidNFC, "android-nfc"}, {a.AndroidSteps, "android-steps"},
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

func (rep *releaseReport) check(name string, err error, detail string) {
	c := reportCheck{Name: name, Status: "PASS", Detail: detail}
	if err != nil {
		c.Status, c.Detail = "FAIL", err.Error()
	}
	rep.Checks = append(rep.Checks, c)
}

func (rep *releaseReport) notRun(name, why string) {
	rep.Checks = append(rep.Checks, reportCheck{Name: name, Status: "NOT RUN", Detail: why})
}

func (rep *releaseReport) addArtifact(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	rep.Artifacts = append(rep.Artifacts, reportArtifact{Name: filepath.Base(path), SHA256: hex.EncodeToString(h.Sum(nil)), Bytes: n})
	return nil
}

func (rep *releaseReport) write(dir string, now time.Time) error {
	rep.GeneratedAt = now.UTC().Format(time.RFC3339)
	for _, c := range rep.Checks {
		if c.Status == "FAIL" {
			return fmt.Errorf("release check %q failed: %s", c.Name, c.Detail)
		}
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return writeOwnerOnly(filepath.Join(dir, reportName), append(b, '\n'))
}

func (rep *releaseReport) printChecks(w io.Writer) {
	fmt.Fprintln(w, "\nRelease checks:")
	for _, c := range rep.Checks {
		if c.Detail != "" {
			fmt.Fprintf(w, "  %s: %s (%s)\n", c.Status, c.Name, c.Detail)
		} else {
			fmt.Fprintf(w, "  %s: %s\n", c.Status, c.Name)
		}
	}
}

func removeStale(r *runner, dir string, names ...string) error {
	return r.do("remove previous release artifacts and report", func() error {
		for _, name := range append(names, reportName) {
			if err := removeIfExists(filepath.Join(dir, name)); err != nil {
				return err
			}
		}
		return nil
	})
}
