package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/inspectcmd"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/provision"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/redact"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/report"
	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
)

func newTestFlagSet() *flag.FlagSet {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func addReleaseFlagsForTest(t *testing.T, args ...string) *releaseFlags {
	t.Helper()
	fs := newTestFlagSet()
	f := addReleaseFlags(fs)
	must(t, fs.Parse(args))
	return f
}

func backdate(t *testing.T, path string) time.Time {
	t.Helper()
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	must(t, os.Chtimes(path, old, old))
	return old
}

func modTime(t *testing.T, path string) time.Time {
	t.Helper()
	return mustVal(os.Stat(path))(t).ModTime()
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestReleaseValidationMatrix(t *testing.T) {
	keystore := filepath.Join(t.TempDir(), "upload.jks")
	mustWrite(t, keystore, "not read in dry run")
	t.Setenv("GOFASTR_TEST_STORE_PASS", "unused-password")
	t.Setenv(report.BundletoolEnv, "")
	android := []string{"build", "--platform", "android", "--pkg", nativePkg, "--renderer", "native", "--dry-run"}
	signing := []string{"--profile", "release", "--build-number", "3", "--keystore", keystore, "--key-alias", "upload", "--keystore-pass-env", "GOFASTR_TEST_STORE_PASS"}
	ios := []string{"build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run"}
	iosSigning := []string{"--team-id", "ABCDE12345", "--sign-identity", strings.Repeat("a", 40), "--provisioning-profile", filepath.Join(t.TempDir(), "app.mobileprovision")}
	join := func(parts ...[]string) (out []string) {
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	without := func(args []string, fl string) (out []string) {
		for i := 0; i < len(args); i++ {
			if args[i] == fl {
				i++
				continue
			}
			out = append(out, args[i])
		}
		return out
	}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"unknown profile", join(android, []string{"--profile", "beta"}), "--profile must be debug or release"},
		{"simulator release", []string{"build", "--platform", "ios-sim", "--pkg", nativePkg, "--profile", "release", "--build-number", "2", "--dry-run"}, "simulator build is never a release artifact"},
		{"release needs build number", join(android, without(signing, "--build-number")), "requires --build-number"},
		{"build number zero", join(android, []string{"--build-number", "0"}), "--build-number must be an integer"},
		{"build number too large", join(android, []string{"--build-number", "2100000001"}), "--build-number must be an integer"},
		{"build number padded", join(android, []string{"--build-number", "007"}), "--build-number must be an integer"},
		{"32-bit abi", join(android, []string{"--abi", "armeabi-v7a"}), "not supported: 32-bit Go"},
		{"x86 abi", join(android, []string{"--abi", "x86"}), "not supported"},
		{"unknown abi", join(android, []string{"--abi", "mips"}), "want arm64-v8a, x86_64"},
		{"duplicate abi", join(android, []string{"--abi", "x86_64,x86_64"}), "twice"},
		{"bad package", join(android, []string{"--package", "zip"}), "--package must be apk, aab"},
		{"aab in debug", join(android, []string{"--package", "aab"}), "--package aab requires --profile release"},
		{"signing flag in debug", join(android, []string{"--keystore", keystore}), "requires --profile release"},
		{"missing keystore", join(android, without(signing, "--keystore")), "requires --keystore"},
		{"missing alias", join(android, without(signing, "--key-alias")), "requires --key-alias"},
		{"missing pass env", join(android, without(signing, "--keystore-pass-env")), "requires --keystore-pass-env"},
		{"password instead of env name", join(android, without(signing, "--keystore-pass-env"), []string{"--keystore-pass-env", "hunter2!"}), "want an environment variable name"},
		{"debug alias", join(android, without(signing, "--key-alias"), []string{"--key-alias", "androiddebugkey"}), "not androiddebugkey"},
		{"keystore inside out", join(android, signing, []string{"--out", filepath.Dir(keystore)}), "must not live inside --out"},
		{"aab without bundletool", join(android, signing, []string{"--package", "aab"}), "needs bundletool"},
		{"bundletool without aab", join(android, signing, []string{"--bundletool", "bt.jar"}), "--bundletool applies only with --package aab"},
		{"android flag on ios", join(ios, iosSigning, []string{"--abi", "x86_64"}), "applies only to --platform android-emu or android-device"},
		{"ios flag on android", join(android, []string{"--team-id", "ABCDE12345"}), "applies only to --platform ios-device"},
		{"ios flag on simulator", []string{"build", "--platform", "ios-sim", "--pkg", nativePkg, "--team-id", "ABCDE12345", "--dry-run"}, "applies only to --platform ios-device"},
		{"device needs team", join(ios, without(iosSigning, "--team-id")), "requires --team-id"},
		{"device bad team", join(ios, without(iosSigning, "--team-id"), []string{"--team-id", "abc"}), "requires --team-id"},
		{"device needs identity", join(ios, without(iosSigning, "--sign-identity")), "requires --sign-identity"},
		{"device needs profile", join(ios, without(iosSigning, "--provisioning-profile")), "requires --provisioning-profile"},
		{"device share needs group", join(ios, iosSigning, []string{"--receive-shares"}), "require --app-group"},
		{"device share needs profile", join(ios, iosSigning, []string{"--receive-shares", "--app-group", "group.dev.gofastr.x"}), "requires --share-provisioning-profile"},
		{"device widget needs profile", join(ios, iosSigning, []string{"--widgets", "--url-scheme", "notes-x", "--app-group", "group.dev.gofastr.x"}), "requires --widget-provisioning-profile"},
		{"share profile without shares", join(ios, iosSigning, []string{"--share-provisioning-profile", "x.mobileprovision"}), "requires --receive-shares"},
		{"device secure storage needs purpose", join(ios, iosSigning, []string{"--secure-storage"}), "requires --biometric-usage"},
		{"device run needs device", append([]string{"run"}, join(ios, iosSigning)[1:]...), "requires --device"},
		{"device screenshot", append(append([]string{"run"}, join(ios, iosSigning)[1:]...), "--device", "X", "--screenshot", "s.png"), "--screenshot is not supported"},
		{"release flags on doctor", []string{"doctor", "--platform", "android-emu", "--profile", "release"}, "applies only to build and run"},
	} {
		t.Run(tc.name, func(t *testing.T) { assertCLI(t, 2, tc.want, tc.args...) })
	}
}

func TestAndroidReleaseDryRunKeepsSecretsOut(t *testing.T) {
	const sentinel = "s3cr3t-sentinel-6d1f0a"
	t.Setenv("GOFASTR_TEST_PASS", sentinel)
	t.Setenv("GOFASTR_TEST_KEY_PASS", sentinel+"-key")
	out, keystore := t.TempDir(), filepath.Join(t.TempDir(), "upload.jks")
	stdout, stderr := assertCLI(t, 0, "", "run", "--platform", "android", "--pkg", nativePkg, "--renderer", "native",
		"--profile", "release", "--build-number", "42", "--abi", "x86_64", "--out", out,
		"--keystore", keystore, "--key-alias", "upload", "--keystore-pass-env", "GOFASTR_TEST_PASS", "--key-pass-env", "GOFASTR_TEST_KEY_PASS", "--dry-run")
	if strings.Contains(stdout+stderr, sentinel) {
		t.Fatalf("secret leaked:\n%s\n%s", stdout, stderr)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Fatalf("dry run wrote %d entries", len(entries))
	}
	plan := planText(stdout)
	if strings.Contains(strings.ReplaceAll(plan, "pass:env", ""), "pass:") {
		t.Fatalf("inline password in plan:\n%s", plan)
	}
	assertContainsAll(t, "release plan", plan, "-storepass:env GOFASTR_TEST_PASS", "--ks-pass env:GOFASTR_TEST_PASS --key-pass env:GOFASTR_TEST_KEY_PASS",
		"NOT CHECKED: signing secret presence", "bind -target=android/amd64 -ldflags=-s -w -extldflags=-Wl,-z,max-page-size=16384 -trimpath",
		"-tags=gofastr_release", "--version-code 42", "zipalign -c -P 16 -v 4", "apksigner verify --print-certs -Werr", "aapt2 dump badging", report.ReportName, "install -r")
	assertNotContainsAny(t, "release plan", plan, "android/arm64", "debug.keystore", "androiddebugkey")
	if strings.Index(plan, "-storepass:env") > strings.Index(plan, "gomobile bind") {
		t.Error("key preflight runs after gomobile bind")
	}
}

func TestAndroidBundleDryRunPlan(t *testing.T) {
	t.Setenv("GOFASTR_TEST_PASS", "unused-password")
	t.Setenv(report.BundletoolEnv, filepath.Join(t.TempDir(), "bundletool.jar"))
	out := t.TempDir()
	stdout, _ := assertCLI(t, 0, "", "build", "--platform", "android", "--pkg", nativePkg, "--renderer", "native",
		"--profile", "release", "--build-number", "5", "--package", "apk,aab", "--out", out,
		"--keystore", filepath.Join(t.TempDir(), "k.jks"), "--key-alias", "upload", "--keystore-pass-env", "GOFASTR_TEST_PASS", "--dry-run")
	plan := planText(stdout)
	assertContainsAll(t, "bundle plan", plan, "link --proto-format", "assemble the base bundle module", "BundleConfig.json", "build-bundle --modules=",
		"jarsigner -keystore", "-storepass:env GOFASTR_TEST_PASS -keypass:env GOFASTR_TEST_PASS", "jarsigner -verify", "validate --bundle=", "dump config --bundle=", "Notesnative.aab", "Notesnative.apk")
	if strings.Contains(strings.ReplaceAll(plan, "pass:env", ""), "pass:") || strings.Contains(plan, "-sigalg") {
		t.Errorf("bundle plan has inline password or fixed sigalg:\n%s", plan)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Fatalf("dry run wrote %d entries", len(entries))
	}
}

func TestDebugProfileKeepsTodaysAndroidPlan(t *testing.T) {
	stdout, _ := assertCLI(t, 0, "", "build", "--platform", "android-emu", "--pkg", notesPkg, "--out", t.TempDir(), "--dry-run")
	plan := planText(stdout)
	assertContainsAll(t, "debug plan", plan, "bind -target=android/arm64,android/amd64 -ldflags=-extldflags=-Wl,-z,max-page-size=16384 -androidapi 24",
		"zipalign -p -f 4", "--ks-pass pass:android", "androiddebugkey", "--version-code 1 ")
	assertNotContainsAny(t, "debug plan", plan, "-trimpath", "-s -w", report.ReportName, "verify --print-certs")
}

func TestDefaultReleaseOutputIsSeparate(t *testing.T) {
	a := notesApp(t)
	f := addReleaseFlagsForTest(t, "--profile", "release", "--build-number", "9", "--keystore", "k.jks", "--key-alias", "upload", "--keystore-pass-env", "X_PASS")
	_, dir, err := f.resolve(releaseContext{sub: "build", platform: "android-emu", dryRun: true}, &a)
	if err != nil || filepath.Base(dir) != "android-emu-release" || a.VersionCode != 9 || a.Build != "9" || a.Debuggable || a.Profile != report.ProfileRelease {
		t.Fatalf("release resolve: dir=%s a=%+v err=%v", dir, a, err)
	}
	a = notesApp(t)
	_, dir, err = addReleaseFlagsForTest(t).resolve(releaseContext{sub: "build", platform: "android-emu", dryRun: true}, &a)
	if err != nil || filepath.Base(dir) != "android-emu" || !a.Debuggable || a.VersionCode != 1 {
		t.Fatalf("debug resolve: dir=%s a=%+v err=%v", dir, a, err)
	}
}

func TestReleaseRendersOmitDebugHooks(t *testing.T) {
	debug := notesApp(t)
	release := debug
	release.Debuggable = false
	for _, tc := range []struct {
		tmpl, hook string
		prep       func(app) app
	}{
		{"templates/android/MainActivity.java.tmpl", "setWebContentsDebuggingEnabled", func(a app) app { return a.forAndroid(36) }},
		{"templates/ios/App.swift.tmpl", "isInspectable", func(a app) app { return a.forIOS() }},
	} {
		d, r := mustVal(render(tc.tmpl, tc.prep(debug)))(t), mustVal(render(tc.tmpl, tc.prep(release)))(t)
		if !bytes.Contains(d, []byte(tc.hook)) || bytes.Contains(r, []byte(tc.hook)) {
			t.Errorf("%s hook mismatch", tc.tmpl)
		}
	}
	if r, _ := render("templates/ios/App.swift.tmpl", release.forIOS()); !bytes.Contains(r, []byte("#if targetEnvironment(simulator)")) {
		t.Error("simulator eval guard missing")
	}
}

func TestDeviceInfoPlistTargetsIPhoneOS(t *testing.T) {
	a := notesApp(t)
	a.applyProfile(debugOptions(), "ios-device")
	for _, tmpl := range []string{"templates/ios/Info.plist.tmpl", "templates/ios/ShareExtension.plist.tmpl", "templates/ios/WidgetExtension.plist.tmpl"} {
		b := mustVal(render(tmpl, a.forIOS()))(t)
		wellFormed(t, tmpl, b)
		if !bytes.Contains(b, []byte("<string>iPhoneOS</string>")) || bytes.Contains(b, []byte("iPhoneSimulator")) {
			t.Errorf("%s does not target iPhoneOS:\n%s", tmpl, b)
		}
	}
	b, _ := render("templates/ios/Info.plist.tmpl", a.forIOS())
	assertContainsAll(t, "device Info.plist", string(b), "<string>iphoneos</string>", "UIRequiredDeviceCapabilities", "<string>arm64</string>")
	if sim, _ := render("templates/ios/Info.plist.tmpl", notesApp(t).forIOS()); bytes.Contains(sim, []byte("UIRequiredDeviceCapabilities")) || !bytes.Contains(sim, []byte("<string>iphonesimulator</string>")) {
		t.Error("simulator Info.plist changed")
	}
}

func TestGomobileFlagsPerProfile(t *testing.T) {
	if gomobileAndroidTarget([]string{"arm64-v8a", "x86_64"}) != "-target=android/arm64,android/amd64" ||
		strings.Join(goLDFlags(false, true), " ") != "-ldflags=-extldflags=-Wl,-z,max-page-size=16384" ||
		strings.Join(goLDFlags(true, false), " ") != "-ldflags=-s -w -trimpath" || len(goLDFlags(false, false)) != 0 {
		t.Fatal("gomobile flags mismatch")
	}
}

func TestInsideAndDebugKeystore(t *testing.T) {
	dir := t.TempDir()
	if !projectfs.Inside(dir, filepath.Join(dir, "a", "k.jks")) || !projectfs.Inside(dir, dir) || projectfs.Inside(dir, filepath.Join(filepath.Dir(dir), "other.jks")) {
		t.Fatal("inside")
	}
	if home, err := os.UserHomeDir(); err == nil && !isDebugKeystore(filepath.Join(home, ".android", "debug.keystore")) {
		t.Fatal("SDK debug keystore not recognized")
	}
}

func redactAll(t *testing.T, secrets []string, chunks ...string) string {
	t.Helper()
	var b bytes.Buffer
	w := redact.NewRedactWriter(&b, secrets)
	for _, c := range chunks {
		if n, err := w.Write([]byte(c)); err != nil || n != len(c) {
			t.Fatalf("Write(%q) = %d, %v", c, n, err)
		}
	}
	must(t, w.Flush())
	return b.String()
}

func byteChunks(s string) []string {
	out := make([]string, len(s))
	for i := range len(s) {
		out[i] = s[i : i+1]
	}
	return out
}

func TestRedactWriterEverySplit(t *testing.T) {
	secrets := []string{"hunter22", "pässwörd\nline2"}
	input := "keytool: bad password hunter22 for key; retry pässwörd\nline2 done\n"
	want := "keytool: bad password [redacted] for key; retry [redacted] done\n"
	if got := redactAll(t, secrets, input); got != want {
		t.Fatalf("one write: %q", got)
	}
	for i := 0; i <= len(input); i++ {
		if got := redactAll(t, secrets, input[:i], input[i:]); got != want {
			t.Fatalf("split %d: %q", i, got)
		}
		for j := i; j <= len(input); j++ {
			if got := redactAll(t, secrets, input[:i], input[i:j], input[j:]); got != want {
				t.Fatalf("split %d,%d: %q", i, j, got)
			}
		}
	}
	if got := redactAll(t, secrets, byteChunks(input)...); got != want {
		t.Fatalf("byte-by-byte: %q", got)
	}
}

func TestRedactWriterOverlapsAndRepeats(t *testing.T) {
	for _, c := range []struct {
		secrets  []string
		in, want string
	}{
		{[]string{"abcd", "abcdefgh"}, "x abcdefgh y abcd z", "x [redacted] y [redacted] z"},
		{[]string{"ab", "bcdef"}, "-abcdef-", "-[redacted]-"},
		{[]string{"xyz1", "z123"}, "<xyz123>", "<[redacted]>"},
		{[]string{"aab"}, "aaab aab", "a[redacted] [redacted]"},
		{[]string{"abab"}, "ababab", "[redacted]"},
		{[]string{"", "s3cr3t", "s3cr3t"}, "s3cr3ts3cr3t!", "[redacted]!"},
		{[]string{"hunter22"}, "almost hunter2", "almost hunter2"},
		{[]string{"hunter22"}, "end hunter22", "end [redacted]"},
	} {
		if got := redactAll(t, c.secrets, c.in); got != c.want {
			t.Errorf("%v %q: %q", c.secrets, c.in, got)
		}
		if got := redactAll(t, c.secrets, byteChunks(c.in)...); got != c.want {
			t.Errorf("%v byte: %q", c.secrets, got)
		}
		for i := 0; i <= len(c.in); i++ {
			if got := redactAll(t, c.secrets, c.in[:i], c.in[i:]); got != c.want {
				t.Errorf("%v split %d: %q", c.secrets, i, got)
			}
		}
	}
}

func TestRedactWriterShortSecrets(t *testing.T) {
	if redactAll(t, []string{"q"}, byteChunks("a q b")...) != "a [redacted] b" || redactAll(t, []string{"ab"}, "ab", "c", "a", "b") != "[redacted]c[redacted]" {
		t.Fatal("short secret redaction failed")
	}
	t.Setenv("GOFASTR_TEST_SHORT", "abc")
	t.Setenv("GOFASTR_TEST_ONE", "z")
	t.Setenv("GOFASTR_TEST_EMPTY", "")
	if got := redact.SecretValues("GOFASTR_TEST_SHORT", "GOFASTR_TEST_ONE", "GOFASTR_TEST_EMPTY", "GOFASTR_TEST_SHORT"); strings.Join(got, ",") != "abc,z" {
		t.Fatalf("secretValues = %q", got)
	}
}

func TestRedactWriterHoldsOnlyAPossibleSecret(t *testing.T) {
	var b bytes.Buffer
	w := redact.NewRedactWriter(&b, []string{"hunter22"})
	_, _ = w.Write([]byte("progress 50%\n"))
	if b.String() != "progress 50%\n" {
		t.Fatalf("plain output held: %q", b.String())
	}
	_, _ = w.Write([]byte("pass: hunt"))
	if b.String() != "progress 50%\npass: " {
		t.Fatalf("held %q", b.String())
	}
	_, _ = w.Write([]byte(strings.Repeat("x", 1<<16)))
	if len(w.Buf) >= 2*len("hunter22") {
		t.Fatalf("buffer kept %d bytes", len(w.Buf))
	}
	if err := w.Flush(); err != nil || !strings.HasSuffix(b.String(), "pass: hunt"+strings.Repeat("x", 1<<16)) {
		t.Fatalf("flush: %v", err)
	}
}

func TestRedactWriterConcurrentWriters(t *testing.T) {
	var b bytes.Buffer
	w := redact.NewRedactWriter(&b, []string{"hunter22"})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				_, _ = w.Write([]byte("line hunter22\n"))
			}
		}()
	}
	wg.Wait()
	if err := w.Flush(); err != nil || strings.Contains(b.String(), "hunter") || strings.Count(b.String(), "[redacted]") != 1600 {
		t.Fatalf("concurrent write failure: %v", err)
	}
}

type failWriter struct{ err error }

func (f failWriter) Write([]byte) (int, error) { return 0, f.err }

func TestRedactWriterPropagatesWriteAndFlushErrors(t *testing.T) {
	boom := errors.New("disk full")
	if _, err := redact.NewRedactWriter(failWriter{boom}, []string{"hunter22"}).Write([]byte("plain\n")); !errors.Is(err, boom) {
		t.Fatalf("write error %v", err)
	}
	w := redact.NewRedactWriter(failWriter{boom}, []string{"hunter22"})
	if _, err := w.Write([]byte("hunt")); err != nil {
		t.Fatalf("held prefix wrote early: %v", err)
	}
	if err := w.Flush(); !errors.Is(err, boom) {
		t.Fatalf("flush error %v", err)
	}
}

func TestRedactError(t *testing.T) {
	secrets := []string{"hunter22"}
	if redact.RedactError(os.ErrNotExist, secrets) != os.ErrNotExist || redact.RedactError(nil, secrets) != nil {
		t.Fatal("unrelated/nil error changed")
	}
	err := redact.RedactError(fmt.Errorf("keytool said hunter22: %w", context.Canceled), secrets)
	var target *redact.RedactedError
	if strings.Contains(err.Error(), "hunter22") || !strings.Contains(err.Error(), "keytool said [redacted]") || !errors.Is(err, context.Canceled) || errors.Unwrap(err) != nil || !errors.As(err, &target) || target.Error() != err.Error() {
		t.Fatalf("redacted error: %v", err)
	}
}

func TestRedactOutputRestoresAndRedacts(t *testing.T) {
	var b bytes.Buffer
	r := &runner{ctx: context.Background(), out: &b}
	err := func() (err error) {
		defer redactOutput(r, []string{"hunter22"})(&err)
		if r.out == io.Writer(&b) {
			t.Fatal("r.out not wrapped")
		}
		fmt.Fprint(r.out, "tool: password hun")
		fmt.Fprint(r.out, "ter22 rejected, tail hunt")
		return fmt.Errorf("signing with hunter22 failed: %w", os.ErrPermission)
	}()
	if r.out != io.Writer(&b) || b.String() != "tool: password [redacted] rejected, tail hunt" || strings.Contains(err.Error(), "hunter22") || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("redact failure: out=%q err=%v", b.String(), err)
	}
	b.Reset()
	if err := func() (err error) {
		defer redactOutput(r, []string{"hunter22"})(&err)
		fmt.Fprint(r.out, "done")
		return os.ErrNotExist
	}(); err != os.ErrNotExist || r.out != io.Writer(&b) || b.String() != "done" {
		t.Fatalf("restore/identity: err=%v out=%q", err, b.String())
	}
	boom := errors.New("pipe closed")
	r.out = failWriter{boom}
	if err := func() (err error) {
		defer redactOutput(r, []string{"hunter22"})(&err)
		fmt.Fprint(r.out, "hunt")
		return nil
	}(); !errors.Is(err, boom) {
		t.Fatalf("flush error dropped: %v", err)
	}
}

func TestBuildAndroidReleaseRestoresOutputOnFailure(t *testing.T) {
	t.Setenv("ANDROID_HOME", t.TempDir())
	t.Setenv("ANDROID_NDK_HOME", "")
	t.Setenv("GOFASTR_TEST_FAIL_PASS", "pw")
	var b bytes.Buffer
	r := &runner{ctx: context.Background(), out: &b}
	o := releaseOptions{profile: report.ProfileRelease, buildNumber: 2, apk: true, android: androidSigning{storePassEnv: "GOFASTR_TEST_FAIL_PASS", keyPassEnv: "GOFASTR_TEST_FAIL_PASS"}}
	if _, err := buildAndroidProfile(r, app{}, t.TempDir(), o); err == nil || r.out != io.Writer(&b) {
		t.Fatalf("release failed check: err=%v restored=%v", err, r.out == io.Writer(&b))
	}
	if _, err := buildAndroidProfile(r, app{}, t.TempDir(), debugOptions()); err == nil || r.out != io.Writer(&b) {
		t.Fatalf("debug failed check: err=%v restored=%v", err, r.out == io.Writer(&b))
	}
}

func TestReleaseInputContainment(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"key.jks", ".keys/upload.jks", "..keys/upload.jks"} {
		if !projectfs.Inside(dir, filepath.Join(dir, filepath.FromSlash(name))) {
			t.Errorf("inside failed for %s", name)
		}
	}
	if projectfs.Inside(dir, filepath.Join(filepath.Dir(dir), "outside.jks")) {
		t.Fatal("outside classified as inside")
	}
}

func TestReleaseInputContainmentResolvesLinks(t *testing.T) {
	root := t.TempDir()
	out := filepath.Join(root, "output")
	key := filepath.Join(out, "upload.jks")
	mustWrite(t, key, "test fixture")
	link := filepath.Join(root, "linked.jks")
	if err := os.Symlink(key, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if !projectfs.Inside(out, link) {
		t.Fatal("linked input inside output allowed")
	}
}

func TestReleaseInputContainmentWithMissingPathsAndAliases(t *testing.T) {
	root := t.TempDir()
	out, alias, outside := filepath.Join(root, "output"), filepath.Join(root, "alias"), filepath.Join(root, "outside.jks")
	mustMkdir(t, out)
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	mustWrite(t, outside, "test fixture")
	outwardLink, danglingLink := filepath.Join(out, "outward.jks"), filepath.Join(root, "dangling.jks")
	must(t, os.Symlink(outside, outwardLink))
	must(t, os.Symlink(filepath.Join(out, "missing.jks"), danglingLink))
	for _, tc := range []struct {
		name, dir, input string
		want             bool
	}{
		{"missing input via alias", out, filepath.Join(alias, "output", ".keys", "upload.jks"), true},
		{"output via alias", filepath.Join(alias, "output"), filepath.Join(out, "..keys", "upload.jks"), true},
		{"missing output", filepath.Join(alias, "new", "output"), filepath.Join(root, "new", "output", "key.jks"), true},
		{"lexically inside with outward link", out, outwardLink, true},
		{"dangling input fails closed", out, danglingLink, true},
		{"outside via alias", out, filepath.Join(alias, "outside.jks"), false},
		{"missing outside via alias", out, filepath.Join(alias, "other", "key.jks"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := projectfs.Inside(tc.dir, tc.input); got != tc.want {
				t.Fatalf("inside(%q, %q) = %v, want %v", tc.dir, tc.input, got, tc.want)
			}
		})
	}
}

var toolEnv = []string{"go1.27.4", "darwin", "arm64", "", "", "1"}

var toolModules = []string{
	"golang.org/x/mobile\tv0.0.0-20261011034528-197770444867\th1:mobile=\tfalse",
	"golang.org/x/tools\tv0.53.0\th1:tools=\tfalse",
	"golang.org/x/mobile\tv0.0.0-20261011034528-197770444867\th1:mobile=\tfalse", "",
}

func TestToolCacheKeyFollowsVersionsAndToolchain(t *testing.T) {
	key, reason := toolCacheKey(toolEnv, toolModules)
	if key == "" {
		t.Fatalf("no key: %s", reason)
	}
	if again, _ := toolCacheKey(toolEnv, []string{toolModules[1], toolModules[0]}); again != key {
		t.Fatalf("module order changed key")
	}
	for name, in := range map[string][2][]string{
		"Go version":    {{"go1.27.5", "darwin", "arm64", "", "", "1"}, toolModules},
		"host arch":     {{"go1.27.4", "darwin", "amd64", "", "", "1"}, toolModules},
		"GOFLAGS":       {{"go1.27.4", "darwin", "arm64", "-trimpath", "", "1"}, toolModules},
		"mobile module": {toolEnv, {"golang.org/x/mobile\tv0.0.0-20261111000000-aaaaaaaaaaaa\th1:other=\tfalse", toolModules[1]}},
		"dependency":    {toolEnv, {toolModules[0], "golang.org/x/tools\tv0.54.0\th1:newer=\tfalse"}},
	} {
		if other, _ := toolCacheKey(in[0], in[1]); other == "" || other == key {
			t.Errorf("%s: key %q unchanged", name, other)
		}
	}
	for name, mods := range map[string][]string{
		"local replace": {"golang.org/x/mobile\tv0.0.0-20261011034528-197770444867\th1:mobile=\tfalse\t../mobile\t"},
		"main module":   {"golang.org/x/mobile\t\t\ttrue"},
		"no checksum":   {"golang.org/x/mobile\tv0.1.0\t\tfalse"},
		"no modules":    {""},
	} {
		if other, r := toolCacheKey(toolEnv, mods); other != "" || r == "" {
			t.Errorf("%s: key %q reason %q", name, other, r)
		}
	}
	if replaced, _ := toolCacheKey(toolEnv, []string{"golang.org/x/mobile\tv0.1.0\th1:x=\tfalse\texample.com/fork\tv0.1.1"}); replaced == "" {
		t.Error("module-version replacement must stay cacheable")
	}
}

func fakeToolBuilds(t *testing.T, root string, key, content *string) *int {
	t.Helper()
	builds := 0
	oldRoot, oldKey, oldBuild := toolCacheRoot, gomobileToolKeyFunc, buildGoTool
	t.Cleanup(func() { toolCacheRoot, gomobileToolKeyFunc, buildGoTool = oldRoot, oldKey, oldBuild })
	toolCacheRoot = func(*runner) string { return root }
	gomobileToolKeyFunc = func(*runner) (string, string) {
		if *key == "" {
			return "", "golang.org/x/mobile is replaced by a local directory"
		}
		return *key, ""
	}
	buildGoTool = func(r *runner, desc, out, pkg string) error {
		r.header(desc)
		builds++
		return os.WriteFile(out, []byte(*content+" "+filepath.Base(pkg)), 0o700)
	}
	return &builds
}

func TestBootstrapGomobileReusesCachedTools(t *testing.T) {
	root, bin := filepath.Join(t.TempDir(), "cache"), filepath.Join(t.TempDir(), "bin")
	key, content := strings.Repeat("a", 32), "v1"
	builds := fakeToolBuilds(t, root, &key, &content)
	var out bytes.Buffer
	r := &runner{ctx: context.Background(), out: &out}
	if err := bootstrapGomobile(r, bin); err != nil || *builds != 2 || !toolsPresent(filepath.Join(root, key)) || !strings.Contains(r.env[len(r.env)-1], "PATH="+bin) {
		t.Fatalf("first bootstrap: err=%v builds=%d", err, *builds)
	}
	gomobile := filepath.Join(bin, projectfs.ExecutableName("gomobile"))
	if got := mustReadStr(t, gomobile); got != "v1 gomobile" {
		t.Fatalf("bin gomobile = %q", got)
	}
	old := backdate(t, gomobile)
	if err := bootstrapGomobile(&runner{ctx: context.Background(), out: &out}, bin); err != nil || *builds != 2 || !modTime(t, gomobile).Equal(old) || !strings.Contains(out.String(), "reuse gomobile and gobind from the tool cache") {
		t.Fatalf("cache hit failed: err=%v builds=%d", err, *builds)
	}
	if err := bootstrapGomobile(&runner{ctx: context.Background(), out: &out}, filepath.Join(t.TempDir(), "bin")); err != nil || *builds != 2 {
		t.Fatalf("second bin rebuilt: err=%v builds=%d", err, *builds)
	}
	key, content = strings.Repeat("b", 32), "v2"
	if err := bootstrapGomobile(&runner{ctx: context.Background(), out: &out}, bin); err != nil || *builds != 4 {
		t.Fatalf("new key: err=%v builds=%d", err, *builds)
	}
	if got := mustReadStr(t, gomobile); got != "v2 gomobile" {
		t.Fatalf("updated gomobile = %q", got)
	}
	for _, entry := range mustVal(os.ReadDir(root))(t) {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("staging dir left: %s", entry.Name())
		}
	}
}

func TestBootstrapGomobileWithoutCacheBuildsIntoBin(t *testing.T) {
	root, bin := filepath.Join(t.TempDir(), "cache"), filepath.Join(t.TempDir(), "bin")
	key, content := "", "local"
	builds := fakeToolBuilds(t, root, &key, &content)
	var out bytes.Buffer
	for range 2 {
		must(t, bootstrapGomobile(&runner{ctx: context.Background(), out: &out}, bin))
	}
	if *builds != 4 || !strings.Contains(out.String(), "not cached: golang.org/x/mobile is replaced by a local directory") {
		t.Fatalf("builds=%d\n%s", *builds, out.String())
	}
	assertNotExists(t, root)
}

func TestBootstrapGomobileDryRunPrintsBuildsOnly(t *testing.T) {
	root, bin := filepath.Join(t.TempDir(), "cache"), filepath.Join(t.TempDir(), "bin")
	key, content := strings.Repeat("c", 32), "v1"
	builds := fakeToolBuilds(t, root, &key, &content)
	buildGoTool = func(r *runner, desc, out, pkg string) error { return r.run(desc, "go", "build", "-o", out, pkg) }
	var out bytes.Buffer
	if err := bootstrapGomobile(&runner{ctx: context.Background(), out: &out, dryRun: true}, bin); err != nil || *builds != 0 || !strings.Contains(out.String(), "build gomobile at the version go.mod pins") {
		t.Fatalf("dry run: err=%v builds=%d\n%s", err, *builds, out.String())
	}
	assertNotExists(t, root)
}

func TestToolCacheRootHonorsEnvironment(t *testing.T) {
	dir := t.TempDir()
	env := func(val string) func(string) string {
		return func(k string) string {
			if k == toolCacheEnv {
				return val
			}
			return ""
		}
	}
	if got := toolCacheRoot(&runner{getenv: env(dir)}); got != dir {
		t.Fatalf("root = %q", got)
	}
	if got := toolCacheRoot(&runner{getenv: env("OFF")}); got != "" {
		t.Fatalf("root off = %q", got)
	}
}

func TestGomobileToolKeyForThisModule(t *testing.T) {
	r := &runner{ctx: context.Background(), out: &bytes.Buffer{}}
	key, reason := gomobileToolKey(r)
	if again, _ := gomobileToolKey(r); key == "" || again != key {
		t.Fatalf("key=%q again=%q reason=%s", key, again, reason)
	}
}

func TestWriteFileIfChangedKeepsUnchangedFiles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "App.swift")
	if changed, err := projectfs.WriteFileIfChanged(p, []byte("struct App {}\n"), 0o600); err != nil || !changed {
		t.Fatalf("first: %v %v", changed, err)
	}
	old := backdate(t, p)
	if changed, err := projectfs.WriteFileIfChanged(p, []byte("struct App {}\n"), 0o600); err != nil || changed || !modTime(t, p).Equal(old) {
		t.Fatalf("identical: %v %v", changed, err)
	}
	if changed, err := projectfs.WriteFileIfChanged(p, []byte("struct App { var x = 1 }\n"), 0o600); err != nil || !changed || !modTime(t, p).After(old) {
		t.Fatalf("changed: %v %v", changed, err)
	}
	if content := mustReadStr(t, p); content != "struct App { var x = 1 }\n" {
		t.Fatalf("content = %q", content)
	}
	if changed, err := projectfs.WriteFileIfChanged(p, []byte("struct App { var y = 1 }\n"), 0o600); err != nil || !changed {
		t.Fatalf("same-size: %v %v", changed, err)
	}
}

func TestWriteOwnerOnlyNarrowsModeWithoutRewriting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permission bits")
	}
	p := filepath.Join(t.TempDir(), "Info.plist")
	testWriteFile(t, p, []byte("<plist/>"), 0o644)
	must(t, os.Chmod(p, 0o644))
	old := backdate(t, p)
	must(t, projectfs.WriteOwnerOnly(p, []byte("<plist/>")))
	if info := mustVal(os.Stat(p))(t); info.Mode().Perm() != 0o600 || !info.ModTime().Equal(old) {
		t.Fatalf("stat: %v", info)
	}
}

func TestPruneGeneratedRemovesOnlyStaleFiles(t *testing.T) {
	dir := t.TempDir()
	w := func(rel string) string {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		mustWrite(t, p, rel)
		return p
	}
	kept := []string{w("renderer/A.swift"), w("renderer/fcm/Push.java")}
	keptTime := backdate(t, kept[0])
	stale := []string{w("renderer/Removed.swift"), w("renderer/old/Gone.java"), w("extension-1/Adapter.java")}
	outside := w("Info.plist")
	removed, err := projectfs.PruneGenerated([]string{filepath.Join(dir, "renderer"), filepath.Join(dir, "extension-1"), filepath.Join(dir, "missing")}, kept)
	want := slices.Clone(stale)
	slices.Sort(want)
	if err != nil || !slices.Equal(removed, want) || !modTime(t, kept[0]).Equal(keptTime) {
		t.Fatalf("removed=%v want=%v err=%v", removed, want, err)
	}
	for _, p := range append(kept, outside) {
		mustVal(os.Stat(p))(t)
	}
	for _, d := range []string{filepath.Join(dir, "renderer", "old"), filepath.Join(dir, "extension-1")} {
		assertNotExists(t, d)
	}
	mustVal(os.Stat(filepath.Join(dir, "renderer", "fcm")))(t)
}

func TestPruneGeneratedSourcesLeavesDryRunsAlone(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "renderer", "Stale.swift")
	testWriteFile(t, stale, nil, 0o600)
	var out bytes.Buffer
	if err := pruneGeneratedSources(&runner{ctx: context.Background(), out: &out, dryRun: true}, []string{filepath.Join(dir, "renderer")}, nil); err != nil || out.Len() != 0 {
		t.Fatalf("dry run: %v %q", err, out.String())
	}
	mustVal(os.Stat(stale))(t)
	if err := pruneGeneratedSources(&runner{ctx: context.Background(), out: &out}, []string{filepath.Join(dir, "renderer")}, nil); err != nil || !bytes.Contains(out.Bytes(), []byte("Stale.swift")) {
		t.Fatalf("prune: %v %q", err, out.String())
	}
	assertNotExists(t, stale)
}

func TestPrepareIOSHostTwiceKeepsTimestamps(t *testing.T) {
	dir, r, a := t.TempDir(), &runner{ctx: context.Background(), out: io.Discard}, nativeApp(t)
	sources := mustVal(prepareIOSHost(r, a, dir))(t)
	times := map[string]time.Time{}
	for _, s := range sources {
		times[s] = backdate(t, s)
	}
	if again, err := prepareIOSHost(r, a, dir); err != nil || !slices.Equal(again, sources) {
		t.Fatalf("second prepare: %v", err)
	}
	for s, old := range times {
		if !modTime(t, s).Equal(old) {
			t.Errorf("%s rewritten", filepath.Base(s))
		}
	}
}

func TestHistoryRecordHashesArtifact(t *testing.T) {
	apk := filepath.Join(t.TempDir(), "notes.apk")
	testWriteFile(t, apk, []byte("apk"), 0o644)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.FixedZone("x", 3600))
	rec, err := historyRecord("run", "android-device", app{ID: "dev.example.notes", Name: "Notes", Version: "1.2", VersionCode: 3}, apk, "R5CT", now)
	if err != nil || rec.SHA256 != sha256Hex("apk") || rec.Bytes != 3 || rec.Profile != "debug" || rec.Build != 3 || rec.Device != "R5CT" ||
		!rec.Time.Equal(now) || rec.Time.Location() != time.UTC || rec.Installable() != apk || rec.Signing != nil {
		t.Fatalf("rec=%+v err=%v", rec, err)
	}
	if info, _ := os.Stat(apk); !rec.Stamp.Equal(info.ModTime()) {
		t.Fatalf("stamp mismatch")
	}
}

func TestHistoryRecordIOSDeviceApp(t *testing.T) {
	dir := t.TempDir()
	ipa := filepath.Join(dir, "Notes.ipa")
	testWriteFile(t, ipa, []byte("ipa"), 0o644)
	rec, err := historyRecord("build", "ios-device", app{ID: "dev.example.notes", Name: "Notes", Exe: "Notes", Profile: "release"}, ipa, "", time.Now())
	if err != nil || rec.App != filepath.Join(dir, "Notes.app") || rec.Installable() != rec.App || rec.Profile != "release" {
		t.Fatalf("rec=%+v err=%v", rec, err)
	}
}

func TestSigningFromProfile(t *testing.T) {
	p := newFakeProfile("dev.example.notes")
	s := signingFromProfile(p.xml())
	if s == nil || s.Team != testTeam || s.ProfileName != p.name || s.ProfileKind == "" || !s.Covers(p.devices[0]) || s.Covers("other") || !s.Expiry.Equal(p.expiry.UTC().Truncate(time.Second)) {
		t.Fatalf("signing = %+v", s)
	}
	if signingFromProfile([]byte("not a plist")) != nil {
		t.Fatal("garbage profile returned signing")
	}
}

func TestRecordBuildAppendsAndWarns(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "builds.jsonl")
	t.Setenv(buildhistory.Env, p)
	var warn strings.Builder
	recordBuild("build", "ios-sim", app{ID: "dev.example.notes", Exe: "Notes"}, filepath.Join(dir, "Notes.app"), "", &warn)
	if recs, err := buildhistory.Load(p); err != nil || len(recs) != 1 || recs[0].ID != "dev.example.notes" || warn.Len() != 0 {
		t.Fatalf("recs=%+v err=%v warn=%q", recs, err, warn.String())
	}
	t.Setenv(buildhistory.Env, filepath.Join(p, "nested", "builds.jsonl"))
	recordBuild("build", "ios-sim", app{ID: "x"}, dir, "", &warn)
	if !strings.Contains(warn.String(), "build history not updated") {
		t.Fatalf("warn=%q", warn.String())
	}
	t.Setenv(buildhistory.Env, "off")
	warn.Reset()
	recordBuild("build", "ios-sim", app{ID: "x"}, dir, "", &warn)
	if warn.Len() != 0 {
		t.Fatalf("off wrote: %q", warn.String())
	}
}

func TestDebugTraceBindFlags(t *testing.T) {
	if flags, err := debugTraceBindFlags(false, true, "webview"); err != nil || flags != nil {
		t.Fatalf("disabled: %v %v", flags, err)
	}
	if _, err := debugTraceBindFlags(true, true, "native"); !errors.Is(err, errDebugTraceRelease) {
		t.Fatalf("release: %v", err)
	}
	if _, err := debugTraceBindFlags(true, false, "webview"); !errors.Is(err, errDebugTraceRenderer) {
		t.Fatalf("webview: %v", err)
	}
	if flags, err := debugTraceBindFlags(true, false, "native"); err != nil || !slices.Equal(flags, []string{"-tags=gofastr_debugtrace"}) {
		t.Fatalf("native debug: %v %v", flags, err)
	}
}

func TestReleaseBuildTagExcludesDiagnosticExports(t *testing.T) {
	t.Setenv("GOFLAGS", "-tags="+debugTraceTag+","+inspectcmd.InspectTag)
	files := string(mustVal(exec.Command("go", "list", "-f", `{{join .GoFiles "\n"}}`, "-tags="+releaseTag, "../../examples/gallery/gallerynative").CombinedOutput())(t))
	if !strings.Contains(files, "debugtrace_off.go") || strings.Contains(files, "debugtrace_on.go") || strings.Contains(files, "inspect_on.go") {
		t.Fatalf("release files: %s", files)
	}
}

func TestDebugTraceCLIBindPlans(t *testing.T) {
	for _, p := range []string{"android", "ios-sim"} {
		t.Run(p, func(t *testing.T) {
			out, _ := assertCLI(t, 0, "", "build", "--platform", p, "--pkg", starterPkg, "--renderer", "native", "--debug-trace", "--dry-run")
			assertContainsAll(t, p, out, "-tags="+debugTraceTag)
		})
	}
}

func TestDebugTraceCLIRefusesReleaseBeforeWriting(t *testing.T) {
	dir, key := filepath.Join(t.TempDir(), "output"), filepath.Join(t.TempDir(), "upload.jks")
	assertCLI(t, 2, "--profile debug", "build", "--platform", "android", "--pkg", starterPkg, "--renderer", "native", "--debug-trace", "--dry-run", "--profile", "release", "--build-number", "2", "--keystore", key, "--key-alias", "upload", "--keystore-pass-env", "GOFASTR_TEST_TRACE_PASSWORD", "--out", dir)
	assertNotExists(t, dir)
}

func TestDebugTraceDevGoChecksUseTag(t *testing.T) {
	if out, _ := assertCLI(t, 0, "", "dev", "--platform", "go", "--pkg", starterPkg, "--renderer", "native", "--debug-trace", "--test", "--dry-run"); strings.Count(out, "-tags="+debugTraceTag) != 3 {
		t.Fatalf("%s", out)
	}
}

func TestCombinedOutputBytesIncludesStderr(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	got, err := (&runner{ctx: context.Background(), out: io.Discard}).combinedOutputBytes("report on stderr", "sh", "-c", "echo Identifier=x; echo TeamIdentifier=ABCDE12345 >&2")
	if err != nil || provision.SignatureTeam(string(got)) != "ABCDE12345" || !strings.HasPrefix(string(got), "Identifier=x\n") {
		t.Fatalf("got=%q err=%v", got, err)
	}
	if got, err := (&runner{ctx: context.Background(), out: io.Discard, dryRun: true}).combinedOutputBytes("dry", "false"); err != nil || got != nil {
		t.Fatalf("dry=%q err=%v", got, err)
	}
}
